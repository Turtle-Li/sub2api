//go:build integration

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestWorkBuddyVideoOpsReviewReleasesOnlyProvenFailures(t *testing.T) {
	for _, tc := range []struct {
		name, native, reviewReason string
		outcome                    service.WorkBuddyVideoReviewOutcome
		wantCode                   int
	}{
		{name: "positive pre-dispatch rejection after lost receipt", outcome: service.WorkBuddyVideoNotDispatched, wantCode: 200},
		{name: "positive terminal failure after expiry", native: "expired-failed-receipt", reviewReason: service.GoodPutReviewReceiptExpired, outcome: service.WorkBuddyVideoFailed, wantCode: 200},
		{name: "cannot release a completed video with unverified usage", native: "expired-completed-receipt", reviewReason: service.GoodPutReviewUsageUnverified, outcome: service.WorkBuddyVideoFailed, wantCode: 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f := newWorkBuddyOpsFixture(t, nil)
			key := f.key(t)
			job := service.DurableVideoJob{ID: uuid.NewString(), UserID: f.owner.ID, APIKeyID: key.ID, GroupID: f.group.ID, AccountID: f.account.ID,
				Model: service.GoodPutH3Model, Seconds: 5, HoldAmount: .75, ReferenceAmount: .75, Multiplier: 1,
				Currency: "USD", Resolution: "720p", RelayOrigin: testWorkBuddyRelayOrigin}
			require.NoError(t, f.ledger.ReserveVideoJob(ctx, job, false))
			if tc.native != "" {
				require.NoError(t, f.ledger.AttachVideoReceipt(ctx, job.ID, "vjob_"+job.ID, tc.native))
				changed, err := f.ledger.ReviewWorkBuddyVideoJob(ctx, job.ID, tc.reviewReason)
				require.NoError(t, err)
				require.True(t, changed)
			}
			_, err := integrationDB.ExecContext(ctx, `UPDATE workbuddy_video_jobs SET state='review', created_at=NOW()-INTERVAL '13 hours' WHERE id=$1`, job.ID)
			require.NoError(t, err)
			proof := service.WorkBuddyVideoReviewEvidence{Outcome: tc.outcome, AccountID: f.account.ID, RelayOrigin: job.RelayOrigin,
				NativeID: tc.native, Reference: "OPS-archived-outcome"}
			if tc.outcome == service.WorkBuddyVideoNotDispatched {
				assumedReceipt := proof
				assumedReceipt.Outcome, assumedReceipt.NativeID = service.WorkBuddyVideoAccepted, "cannot-reopen-expired-delivery"
				require.Equal(t, 409, f.request(job.ID, f.staffJWT, assumedReceipt).Code)
				require.Equal(t, 400, f.request(job.ID, f.staffJWT, proof).Code, "a hold with no acknowledgement is not proven rejected")
				proof.RejectionCode = "model_unavailable"
			}
			assertWorkBuddyTestWallet(t, f.owner.ID, 4.25, .75)
			if tc.wantCode == 200 {
				f.resolve(t, job.ID, proof, true, "failed")
				f.resolve(t, job.ID, proof, false, "failed")
				assertWorkBuddyTestWallet(t, f.owner.ID, 5, 0)
			} else {
				w := f.request(job.ID, f.staffJWT, proof)
				require.Equal(t, tc.wantCode, w.Code, w.Body.String())
				assertWorkBuddyTestWallet(t, f.owner.ID, 4.25, .75)
			}
			var audits, charges int
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM workbuddy_video_review_actions WHERE job_id=$1),
				(SELECT count(*) FROM usage_logs WHERE api_key_id=$2)`, job.ID, key.ID).Scan(&audits, &charges))
			require.Zero(t, charges)
			if tc.wantCode == 200 {
				require.Equal(t, 1, audits)
			} else {
				require.Zero(t, audits)
			}
		})
	}
}

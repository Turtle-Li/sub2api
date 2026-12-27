package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDigitalHumanReconcilerSegmentedRefundRequiresConfirmedFailureAndNoExposure(t *testing.T) {
	failed := DigitalHumanSegment{State: "failed", Provider: "modal", FailureCode: "JOB_ERROR"}
	planned := DigitalHumanSegment{State: "planned"}
	for _, tc := range []struct {
		name          string
		first, second DigitalHumanSegment
		refund        bool
	}{
		{"failed then untouched", failed, planned, true},
		{"untouched then failed", planned, failed, true},
		{"all failed", failed, failed, true},
		{"no confirmed failure", planned, planned, false},
		{"provider fenced", failed, DigitalHumanSegment{State: "planned", Provider: "modal"}, false},
		{"receipt present", failed, DigitalHumanSegment{State: "planned", NativeID: "receipt"}, false},
		{"billed seconds", failed, DigitalHumanSegment{State: "planned", BilledSec: 1}, false},
		{"estimated cost", failed, DigitalHumanSegment{State: "planned", EstimatedCostUSD: 0.01}, false},
		{"generated", failed, DigitalHumanSegment{State: "generated"}, false},
		{"staged", failed, DigitalHumanSegment{State: "staged"}, false},
		{"submitting", failed, DigitalHumanSegment{State: "submitting"}, false},
		{"submitted", failed, DigitalHumanSegment{State: "submitted"}, false},
		{"pending", failed, DigitalHumanSegment{State: "pending"}, false},
		{"review", failed, DigitalHumanSegment{State: "review"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gw := &OpenAIGatewayService{mediaCloud: NewMediaCloudService(&dhTestMediaCloudStore{}, newFakeDHObjectStore(), nil, nil)}
			alerts := &viduAlertSink{}
			gw.SetDigitalHumanAlertSender(alerts)
			repo := newFakeDHJobRepo()
			job := &DigitalHumanVideoJob{
				DurableVideoJob: DurableVideoJob{ID: "parent", PublicID: "dhv_test", UserID: 42, State: "review"},
				IsSegmented:     true, MasterDurationMS: 90000,
			}
			repo.jobs[job.ID] = job
			tc.second.Index = 1
			repo.segments = map[string][]DigitalHumanSegment{job.ID: {tc.first, tc.second}}
			var summary DigitalHumanReconcileSummary
			gw.reconcileDHSegments(t.Context(), repo, nil, job, &summary)
			if tc.refund {
				require.Equal(t, 1, summary.Refunded)
				require.Equal(t, "failed", job.State)
				require.Equal(t, "segmented", job.Provider)
				require.Empty(t, alerts.messages)
			} else {
				require.Zero(t, summary.Refunded)
				require.Equal(t, "review", job.State)
				require.Empty(t, repo.doneCh)
				require.Equal(t, 1, summary.AlertsSent)
				require.Len(t, alerts.messages, 1)
			}
		})
	}
}

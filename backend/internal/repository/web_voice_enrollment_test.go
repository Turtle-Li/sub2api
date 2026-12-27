package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestWebVoiceClaimNeverReclaimsOrCrossesUsers(t *testing.T) {
	r := newCLIReceiptTestRepo(t)
	ctx := t.Context()
	_, err := r.db.ExecContext(ctx, `CREATE TABLE idempotency_records(scope TEXT,idempotency_key_hash TEXT,request_fingerprint TEXT,status TEXT,response_status INTEGER,response_body TEXT,updated_at TIMESTAMP,expires_at TIMESTAMP,UNIQUE(scope,idempotency_key_hash))`)
	require.NoError(t, err)
	k := service.CLIPaidKey{UserID: 1, Operation: service.WebVoiceEnrollOperation, KeyHash: "same", RequestHash: "A"}
	_, owned, err := r.ClaimCLI(ctx, k, "cv1")
	require.NoError(t, err)
	require.True(t, owned)
	other := k
	other.UserID++
	require.NotEqual(t, k.OperationID(), other.OperationID())
	_, owned, err = r.ClaimCLI(ctx, other, "cv2")
	require.NoError(t, err)
	require.True(t, owned)
	changed := k
	changed.RequestHash = "B"
	got, owned, err := r.ClaimCLI(ctx, changed, "cv3")
	require.NoError(t, err)
	require.False(t, owned)
	require.Equal(t, "A", got.RequestHash)
	require.Equal(t, "cv1", got.Resource)
	v := service.CLIPaidReceipt{State: "pending_reconcile", Resource: "cv1", Code: 503, Body: []byte(`{"retry_policy":"poll_only"}`)}
	require.Error(t, r.FinishCLI(ctx, changed, v))
	require.NoError(t, r.FinishCLI(ctx, k, v))
	require.Error(t, r.FinishCLI(ctx, k, v))
	got, owned, err = r.ClaimCLI(ctx, k, "cv4")
	require.NoError(t, err)
	require.False(t, owned)
	require.Equal(t, 503, got.Code)
	require.JSONEq(t, string(v.Body), string(got.Body))
}

package repository

import (
	"database/sql"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func newCLIReceiptTestRepo(t *testing.T) *cliOAuthRepository {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return &cliOAuthRepository{db: db}
}

func TestCLICompactExpiredOnlyBatchesLargeTerminalPayloads(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	r := &cliOAuthRepository{db: db}
	cutoff := time.Now().Add(-24 * time.Hour).UTC()
	n, err := r.CompactExpiredCLIIdempotencyPayloads(t.Context(), cutoff, 0)
	require.NoError(t, err)
	require.Zero(t, n)
	mock.ExpectExec(`WITH expired AS .*WHERE expires_at < \$1 AND expires_at < CURRENT_TIMESTAMP AND status IN \('completed', 'failed'\) AND response_body IS NOT NULL AND pg_column_size\(response_body\) >= 4096 ORDER BY expires_at LIMIT \$2 FOR UPDATE SKIP LOCKED .*UPDATE cli_idempotency_keys AS k SET response_body = jsonb_build_object\('payload_compacted', true, 'status', k.status, 'resource_id', k.resource_id\) FROM expired e WHERE \(k.user_id, k.grant_id, k.operation, k.key_hash\) = \(e.user_id, e.grant_id, e.operation, e.key_hash\)$`).
		WithArgs(cutoff, 1000).WillReturnResult(sqlmock.NewResult(0, 2))
	n, err = r.CompactExpiredCLIIdempotencyPayloads(t.Context(), cutoff, 10000)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCLICompactedTerminalClaimCannotReopen(t *testing.T) {
	r := newCLIReceiptTestRepo(t)
	_, err := r.db.Exec(`CREATE TABLE cli_idempotency_keys (
 user_id INTEGER, grant_id TEXT, operation TEXT, key_hash TEXT, request_hash TEXT,
 status TEXT, resource_id TEXT, response_status INTEGER, response_body TEXT,
 PRIMARY KEY(user_id,grant_id,operation,key_hash));
 INSERT INTO cli_idempotency_keys VALUES
 (42,'g','image:create','key','hash','completed','batch',200,'{"payload_compacted":true,"status":"completed","resource_id":"batch"}'),
 (42,'g','image:create','fail','hash','failed','batch',422,'{"payload_compacted":true,"status":"failed","resource_id":"batch"}'),
 (42,'g','image:create','fresh','hash','completed','batch',201,'{"original":"full"}')`)
	require.NoError(t, err)
	for _, tc := range []struct {
		key, state string
		code       int
		body       string
	}{
		{"key", "completed", 200, `{"payload_compacted":true,"status":"completed","resource_id":"batch"}`},
		{"fail", "failed", 422, `{"payload_compacted":true,"status":"failed","resource_id":"batch"}`},
		{"fresh", "completed", 201, `{"original":"full"}`},
	} {
		for _, hash := range []string{"hash", "conflict"} {
			k := service.CLIPaidKey{UserID: 42, GrantID: "g", Operation: "image:create", KeyHash: tc.key, RequestHash: hash}
			rec, owned, err := r.ClaimCLI(t.Context(), k, "new")
			require.NoError(t, err)
			require.False(t, owned)
			require.Equal(t, "hash", rec.RequestHash)
			require.Equal(t, tc.state, rec.State)
			require.Equal(t, "batch", rec.Resource)
			require.Equal(t, tc.code, rec.Code)
			require.JSONEq(t, tc.body, string(rec.Body))
		}
	}
}

func TestReconcileCLIConcurrentCAS(t *testing.T) {
	r := newCLIReceiptTestRepo(t)
	ctx := t.Context()
	_, err := r.db.ExecContext(ctx, `CREATE TABLE cli_idempotency_keys (
 user_id INTEGER, grant_id TEXT, operation TEXT, key_hash TEXT, request_hash TEXT,
 status TEXT, resource_id TEXT, response_status INTEGER, response_body TEXT, updated_at TIMESTAMP,
 PRIMARY KEY(user_id,grant_id,operation,key_hash));
 INSERT INTO cli_idempotency_keys VALUES (42,'g','image:create','key','hash','pending_reconcile','batch',409,'{}',NULL)`)
	require.NoError(t, err)
	k := service.CLIPaidKey{UserID: 42, GrantID: "g", Operation: "image:create", KeyHash: "key", RequestHash: "hash"}
	v := service.CLIPaidReceipt{State: "completed", Resource: "batch", Code: 200, Body: []byte(`{"id":"batch"}`)}
	for _, mutate := range []func(*service.CLIPaidKey){
		func(k *service.CLIPaidKey) { k.UserID++ },
		func(k *service.CLIPaidKey) { k.GrantID = "other" },
		func(k *service.CLIPaidKey) { k.Operation = "video:create" },
		func(k *service.CLIPaidKey) { k.KeyHash = "other" },
		func(k *service.CLIPaidKey) { k.RequestHash = "other" },
	} {
		other := k
		mutate(&other)
		ok, err := r.ReconcileCLI(ctx, other, v)
		require.NoError(t, err)
		require.False(t, ok)
	}
	other := v
	other.Resource = "another-batch"
	ok, err := r.ReconcileCLI(ctx, k, other)
	require.NoError(t, err)
	require.False(t, ok)
	for _, state := range []string{"in_progress", "pending_reconcile", "unknown"} {
		invalid := v
		invalid.State = state
		ok, err := r.ReconcileCLI(ctx, k, invalid)
		require.Error(t, err)
		require.False(t, ok)
	}
	type outcome struct {
		applied bool
		err     error
	}
	const writers = 12
	start := make(chan struct{})
	results := make(chan outcome, writers)
	for range writers {
		go func() {
			<-start
			ok, err := r.ReconcileCLI(ctx, k, v)
			results <- outcome{ok, err}
		}()
	}
	close(start)
	winners := 0
	for range writers {
		result := <-results
		require.NoError(t, result.err)
		if result.applied {
			winners++
		}
	}
	require.Equal(t, 1, winners)
	failed := v
	failed.State, failed.Code, failed.Body = "failed", 400, []byte(`{"error":"failed"}`)
	ok, err = r.ReconcileCLI(ctx, k, failed)
	require.NoError(t, err)
	require.False(t, ok)
	var stored service.CLIPaidReceipt
	var body string
	require.NoError(t, r.db.QueryRowContext(ctx, `SELECT status, resource_id, response_status, response_body FROM cli_idempotency_keys`).Scan(&stored.State, &stored.Resource, &stored.Code, &body))
	stored.Body = []byte(body)
	require.Equal(t, v, stored)
	for _, state := range []string{"in_progress", "failed", "pending_reconcile"} {
		_, err = r.db.ExecContext(ctx, `UPDATE cli_idempotency_keys SET status=?,resource_id=''`, state)
		require.NoError(t, err)
		ok, err = r.ReconcileCLI(ctx, k, failed)
		require.NoError(t, err)
		require.Equal(t, state == "pending_reconcile", ok)
	}
}

func TestCLIResourceStatusBoundToWalletAndRequest(t *testing.T) {
	r := newCLIReceiptTestRepo(t)
	ctx := t.Context()
	k := service.CLIPaidKey{UserID: 42, GrantID: "g", Operation: "image:create", KeyHash: "key", RequestHash: "hash"}
	_, err := r.db.ExecContext(ctx, `CREATE TABLE batch_image_jobs(user_id INTEGER,api_key_id INTEGER,entry_group_id INTEGER,batch_id TEXT,idempotency_key TEXT,status TEXT);
 CREATE TABLE video_studio_jobs(user_id INTEGER,api_key_id INTEGER,id TEXT,fingerprint TEXT,state TEXT,billing_review BOOLEAN,charged_amount NUMERIC);
 INSERT INTO video_studio_jobs VALUES (42,0,'paid','hash','completed',false,1),(42,0,'unpaid','hash','completed',false,NULL),
 (42,0,'review','hash','running',true,NULL),(42,1,'legacy','hash','queued',false,NULL),(42,0,'other','bad','running',false,NULL)`)
	require.NoError(t, err)
	_, err = r.db.ExecContext(ctx, `INSERT INTO batch_image_jobs VALUES (42,0,NULL,'batch',$1,'submitted'),(42,0,1,'group',$1,'running'),(42,1,NULL,'legacy',$1,'running')`, k.OperationID())
	require.NoError(t, err)
	status, review, err := r.CLIResourceStatus(ctx, k, "batch")
	require.NoError(t, err)
	require.Equal(t, "queued", status)
	require.False(t, review)
	for _, id := range []string{"group", "legacy", "unknown"} {
		_, _, err := r.CLIResourceStatus(ctx, k, id)
		require.ErrorIs(t, err, sql.ErrNoRows)
	}
	k.GrantID = "different"
	_, _, err = r.CLIResourceStatus(ctx, k, "batch")
	require.ErrorIs(t, err, sql.ErrNoRows)
	k.Operation = "video:create"
	for _, id := range []string{"paid", "unpaid", "review"} {
		_, review, err := r.CLIResourceStatus(ctx, k, id)
		require.NoError(t, err)
		require.Equal(t, id != "paid", review)
	}
	for _, id := range []string{"legacy", "other", "unknown"} {
		_, _, err := r.CLIResourceStatus(ctx, k, id)
		require.ErrorIs(t, err, sql.ErrNoRows)
	}
	k.UserID++
	_, _, err = r.CLIResourceStatus(ctx, k, "paid")
	require.ErrorIs(t, err, sql.ErrNoRows)
}

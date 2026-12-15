package repository

import (
	"database/sql"
	"testing"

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

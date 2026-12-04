package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/migrations"
	"github.com/Turtle-Li/sub2-ext/internal/testpg"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func TestClassifyAllOutcomes(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
		err    error
		age    time.Duration
		want   Status
		alert  bool
	}{
		{200, "", nil, 0, Committed, false},
		{409, "BONUS_BALANCE_CAP_REACHED", nil, 0, BusinessRejected, false}, {409, "BUCKET_CLOSED", nil, 0, BusinessRejected, false},
		{409, "IDEMPOTENCY_IN_PROGRESS", nil, 0, Pending, false}, {409, "IDEMPOTENCY_RETRY_BACKOFF", nil, 0, Pending, false},
		{401, "", nil, 0, Pending, true}, {403, "", nil, 0, Pending, true}, {429, "", nil, 0, Pending, true},
		{409, "IDEMPOTENCY_KEY_CONFLICT", nil, 0, DeadLetter, true}, {409, "UNKNOWN", nil, 0, DeadLetter, true}, {422, "", nil, 0, DeadLetter, true}, {400, "", nil, 0, DeadLetter, true},
		{500, "", nil, 0, Pending, false}, {504, "", nil, 0, Pending, false}, {0, "", errors.New("timeout"), 0, Pending, false},
		{503, "", nil, RetryWindow, DeadLetterExpired, true}, {0, "", errors.New("network"), RetryWindow, DeadLetterExpired, true},
		{403, "", nil, RetryWindow, DeadLetterExpired, true}, {409, "IDEMPOTENCY_IN_PROGRESS", nil, RetryWindow, DeadLetterExpired, true},
	} {
		want := Classify(Result{HTTPStatus: tc.status, Code: tc.code, TransportError: tc.err}, tc.age)
		require.Equal(t, tc.want, want.Status, tc)
		require.Equal(t, tc.alert, want.Alert, tc)
	}
	result := HTTPResult(409, []byte(`{"error":{"code":"IDEMPOTENCY_RETRY_BACKOFF"}}`))
	require.Equal(t, Pending, Classify(result, 0).Status)
	result = HTTPResult(409, []byte(`{"code":"IDEMPOTENCY_RETRY_BACKOFF"}`))
	require.Equal(t, DeadLetter, Classify(result, 0).Status)
	require.Equal(t, time.Second, Backoff(1))
	require.Equal(t, 4*time.Second, Backoff(3))
	require.Equal(t, 30*time.Minute, Backoff(100))
}

func TestOutboxLeasesAndManualActionsPG(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool := testpg.Open(t)
	require.NoError(t, migrations.Apply(ctx, pool))
	_, err := pool.Exec(ctx, `CREATE TABLE fixture_finalizations(id bigint PRIMARY KEY,status text NOT NULL)`)
	require.NoError(t, err)
	s := New(pool, map[string]Handler{"test": {
		Finalize: func(ctx context.Context, tx pgx.Tx, j Job, d Decision, _ *Result, _ bool) error {
			_, err := tx.Exec(ctx, `INSERT INTO fixture_finalizations VALUES($1,$2)`, j.ID, d.Status)
			return err
		},
		Compensate: func(ctx context.Context, tx pgx.Tx, j Job) error {
			_, err := tx.Exec(ctx, `INSERT INTO fixture_finalizations VALUES($1,'local_reversal')`, j.ID)
			return err
		},
	}}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	add := func(k string) int64 {
		t.Helper()
		id, err := s.Enqueue(ctx, "test", k, 42, json.RawMessage(`{"count":1}`))
		require.NoError(t, err)
		return id
	}
	id := add("one")
	require.Equal(t, id, add("one"))
	_, err = s.Enqueue(ctx, "test", "one", 42, json.RawMessage(`{"count":2}`))
	require.ErrorIs(t, err, ErrPayloadConflict)
	first, ok, err := s.claim(ctx, id, false)
	require.NoError(t, err)
	require.True(t, ok)
	_, ok, err = s.claim(ctx, 0, false)
	require.NoError(t, err)
	require.False(t, ok)
	_, ok, err = s.claim(ctx, id, false)
	require.NoError(t, err)
	require.False(t, ok)
	_, err = pool.Exec(ctx, `UPDATE ext_outbox_jobs SET lease_until=now()-interval '1 second' WHERE id=$1`, id)
	require.NoError(t, err)
	second, ok, err := s.claim(ctx, 0, false)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, id, second.ID)
	require.NotEqual(t, first.OwnerToken, second.OwnerToken)
	require.ErrorIs(t, s.finish(ctx, first, Decision{Status: Committed}, &Result{HTTPStatus: 200}, true), ErrLeaseLost)
	require.NoError(t, s.finish(ctx, second, Decision{Status: BusinessRejected}, &Result{HTTPStatus: 409, Code: "BUCKET_CLOSED"}, true))
	var state string
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM fixture_finalizations WHERE id=$1`, id).Scan(&state))
	require.Equal(t, "business_rejected", state)
	require.ErrorIs(t, s.Replay(ctx, id), ErrNotDeadLetter)
	dead := add("dead")
	j, ok, err := s.claim(ctx, dead, false)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, s.finish(ctx, j, Decision{Status: DeadLetter}, &Result{HTTPStatus: 422}, true))
	require.NoError(t, s.Replay(ctx, dead))
	require.ErrorIs(t, s.Replay(ctx, dead), ErrNotDeadLetter)
	replay, ok, err := s.claim(ctx, dead, false)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, j.OperationKey, replay.OperationKey)
	require.JSONEq(t, string(j.Payload), string(replay.Payload))
	require.NoError(t, s.finish(ctx, replay, Decision{Status: DeadLetterExpired}, &Result{}, true))
	require.NoError(t, s.Compensate(ctx, dead))
	require.ErrorIs(t, s.Compensate(ctx, dead), ErrNotDeadLetter)
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM fixture_finalizations WHERE id=$1`, dead).Scan(&state))
	require.Equal(t, "local_reversal", state)
}

func TestOutboxWorkerAndSyncCannotDoubleSendPG(t *testing.T) {
	pool := testpg.Open(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	require.NoError(t, migrations.Apply(ctx, pool))
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	s := New(pool, map[string]Handler{"test": {Send: func(ctx context.Context, j Job) Result {
		started <- struct{}{}
		select {
		case <-release:
			return Result{HTTPStatus: 200}
		case <-ctx.Done():
			return Result{TransportError: ctx.Err()}
		}
	}}}, nil, nil)
	id, err := s.Enqueue(ctx, "test", "same", 42, json.RawMessage(`{}`))
	require.NoError(t, err)
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx, 10*time.Millisecond) }()
	defer func() { cancel(); <-done }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("worker did not pick up job")
	}
	_, ok, err := s.Process(ctx, id)
	require.NoError(t, err)
	require.False(t, ok)
	require.Empty(t, started)
	close(release)
	require.Eventually(t, func() bool {
		var state string
		return pool.QueryRow(ctx, `SELECT status FROM ext_outbox_jobs WHERE id=$1`, id).Scan(&state) == nil && state == "committed"
	}, 5*time.Second, 20*time.Millisecond)
	require.Empty(t, started)
	// Publish the old row and its expiration together; the running worker
	// must not see it between enqueue and backdating.
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer rollback(ctx, tx)
	retry, err := s.EnqueueTx(ctx, tx, "test", "old", 43, json.RawMessage(`{}`))
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `UPDATE ext_outbox_jobs SET retry_started_at=now()-interval '73 hours' WHERE id=$1`, retry)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
	require.Eventually(t, func() bool {
		var state string
		return pool.QueryRow(ctx, `SELECT status FROM ext_outbox_jobs WHERE id=$1`, retry).Scan(&state) == nil && state == "dead_letter_expired"
	}, 5*time.Second, 20*time.Millisecond)
	require.Empty(t, started)
}

package outbox

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Status string

const (
	Pending           Status = "pending"
	Committed         Status = "committed"
	BusinessRejected  Status = "business_rejected"
	DeadLetter        Status = "dead_letter"
	DeadLetterExpired Status = "dead_letter_expired"
	Compensated       Status = "compensated"
	RetryWindow              = 72 * time.Hour
	leaseDuration            = 30 * time.Second
	attemptTimeout           = 10 * time.Second
)

var (
	ErrLeaseLost       = errors.New("outbox lease lost")
	ErrNotDeadLetter   = errors.New("outbox job is not a dead letter")
	ErrNoCompensator   = errors.New("outbox kind has no compensation handler")
	ErrPayloadConflict = errors.New("outbox operation key already exists with different content")
	validKind          = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	codePattern        = regexp.MustCompile(`^[A-Z0-9_]{1,128}$`)
)

type Result struct {
	HTTPStatus     int
	Code           string
	TransportError error
	Body           []byte
	Value          any
}
type Decision struct {
	Status Status
	Alert  bool
	Reason string
}

func HTTPResult(status int, body []byte) Result {
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)
	return Result{HTTPStatus: status, Code: envelope.Error.Code, Body: body}
}

func Classify(r Result, age time.Duration) Decision {
	retry := func(alert bool, reason string) Decision {
		if age >= RetryWindow {
			return Decision{DeadLetterExpired, true, "retry_window_expired"}
		}
		return Decision{Pending, alert, reason}
	}
	if r.TransportError != nil || r.HTTPStatus >= 500 || r.HTTPStatus == 0 {
		return retry(false, "upstream_unavailable")
	}
	switch r.HTTPStatus {
	case 200:
		return Decision{Status: Committed}
	case 401, 403, 429:
		return retry(true, "authorization_or_throttle")
	case 409:
		switch r.Code {
		case "BONUS_BALANCE_CAP_REACHED", "BUCKET_CLOSED":
			return Decision{BusinessRejected, false, r.Code}
		case "IDEMPOTENCY_IN_PROGRESS", "IDEMPOTENCY_RETRY_BACKOFF":
			return retry(false, r.Code)
		case "IDEMPOTENCY_KEY_CONFLICT":
			return Decision{DeadLetter, true, r.Code}
		}
	}
	return Decision{DeadLetter, true, "unexpected_http_response"}
}

type Job struct {
	ID                        int64
	Kind, OperationKey        string
	UserID                    int64
	Payload                   json.RawMessage
	Status                    Status
	Attempts                  int
	OwnerToken                string
	CreatedAt, RetryStartedAt time.Time
}

// Sender must honor cancellation and send the same OperationKey on every attempt.
// Remote idempotency is required even with a lease: a response can be lost after the remote commit.
type Handler struct {
	Send        func(context.Context, Job) Result
	Resolve     func(Job, Decision, Result, bool) Decision
	Finalize    func(context.Context, pgx.Tx, Job, Decision, *Result, bool) error
	AfterCommit func(context.Context, Job, Decision, *Result, bool)
	Compensate  func(context.Context, pgx.Tx, Job) error
}

type Observer interface {
	Alert(kind, reason string)
	DeadLetter(kind string)
	Compensation(kind, reason string)
	LateBucketClosed(kind string)
}

type Store struct {
	pool     *pgxpool.Pool
	handlers map[string]Handler
	metrics  Observer
	log      *slog.Logger
}

func New(pool *pgxpool.Pool, handlers map[string]Handler, metrics Observer, logger *slog.Logger) *Store {
	frozen := make(map[string]Handler, len(handlers))
	for kind, h := range handlers {
		frozen[kind] = h
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Store{pool: pool, handlers: frozen, metrics: metrics, log: logger}
}

type queryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (s *Store) Enqueue(ctx context.Context, kind, key string, userID int64, payload json.RawMessage) (int64, error) {
	return enqueue(ctx, s.pool, kind, key, userID, payload)
}
func (s *Store) EnqueueTx(ctx context.Context, tx pgx.Tx, kind, key string, userID int64, payload json.RawMessage) (int64, error) {
	return enqueue(ctx, tx, kind, key, userID, payload)
}
func enqueue(ctx context.Context, q queryRower, kind, key string, userID int64, payload json.RawMessage) (int64, error) {
	if !validKind.MatchString(kind) || key == "" || len(key) > 128 || userID <= 0 || !json.Valid(payload) {
		return 0, errors.New("invalid outbox job")
	}
	var id int64
	err := q.QueryRow(ctx, enqueueSQL, kind, key, userID, payload, int64(0)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrPayloadConflict
	}
	return id, err
}

// EnqueueSQLTx participates in the gameplay transaction. A brief worker delay gives the
// initiating request first use of the same lease; it does not delay crash recovery indefinitely.
func (s *Store) EnqueueSQLTx(ctx context.Context, tx *sql.Tx, kind, key string, userID int64, payload json.RawMessage) (int64, error) {
	if !validKind.MatchString(kind) || key == "" || len(key) > 128 || userID <= 0 || !json.Valid(payload) {
		return 0, errors.New("invalid outbox job")
	}
	var id int64
	err := tx.QueryRowContext(ctx, enqueueSQL, kind, key, userID, payload, GrantSyncHeadStart.Microseconds()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrPayloadConflict
	}
	return id, err
}

const GrantSyncHeadStart = 12 * time.Second
const enqueueSQL = `INSERT INTO ext_outbox_jobs(kind,operation_key,user_id,payload,next_attempt_at) VALUES($1,$2,$3,$4,clock_timestamp()+($5 * interval '1 microsecond'))
 ON CONFLICT(kind,operation_key) DO UPDATE SET operation_key=EXCLUDED.operation_key
 WHERE ext_outbox_jobs.user_id=EXCLUDED.user_id AND ext_outbox_jobs.payload=EXCLUDED.payload RETURNING id`

const returningJob = `j.id,j.kind,j.operation_key,j.user_id,j.payload,j.status,j.attempt_count,COALESCE(j.owner_token,''),j.created_at,j.retry_started_at`

func scanJob(row pgx.Row) (Job, error) {
	var j Job
	err := row.Scan(&j.ID, &j.Kind, &j.OperationKey, &j.UserID, &j.Payload, &j.Status, &j.Attempts, &j.OwnerToken, &j.CreatedAt, &j.RetryStartedAt)
	return j, err
}

// claim is shared by the synchronous Process path and the worker. Only rows past
// their backoff and without a live lease can acquire a new owner token.
func (s *Store) claim(ctx context.Context, id int64, syncFirst bool) (Job, bool, error) {
	var token [24]byte
	if _, err := rand.Read(token[:]); err != nil {
		return Job{}, false, err
	}
	j, err := scanJob(s.pool.QueryRow(ctx, `WITH candidate AS (
  SELECT id FROM ext_outbox_jobs WHERE status='pending' AND ($1::bigint=0 OR id=$1)
  AND (($4::bool AND attempt_count=0) OR next_attempt_at<=statement_timestamp() OR retry_started_at<=statement_timestamp()-interval '72 hours')
  AND (lease_until IS NULL OR lease_until<=statement_timestamp())
  ORDER BY next_attempt_at,id LIMIT 1 FOR UPDATE SKIP LOCKED
 ) UPDATE ext_outbox_jobs j SET owner_token=$2,lease_until=clock_timestamp()+($3 * interval '1 microsecond'),
 attempt_count=j.attempt_count+1,updated_at=clock_timestamp()
 FROM candidate WHERE j.id=candidate.id RETURNING `+returningJob, id, hex.EncodeToString(token[:]), leaseDuration.Microseconds(), syncFirst))
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, false, nil
	}
	return j, err == nil, err
}

func Backoff(attempt int) time.Duration {
	return min(30*time.Minute, time.Second*(1<<uint(clampAttempt(attempt))))
}
func clampAttempt(attempt int) int { return min(11, max(0, attempt-1)) }

func (s *Store) finish(ctx context.Context, j Job, d Decision, r *Result, isAsync bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	code := r.Code
	if !codePattern.MatchString(code) {
		code = ""
	}
	tag, err := tx.Exec(ctx, `UPDATE ext_outbox_jobs SET status=$3,owner_token=NULL,lease_until=NULL,
  next_attempt_at=clock_timestamp()+($4 * interval '1 microsecond'),last_http_status=$5,last_error_code=$6,updated_at=clock_timestamp()
  WHERE id=$1 AND owner_token=$2 AND status='pending' AND lease_until>clock_timestamp()`, j.ID, j.OwnerToken, d.Status, Backoff(j.Attempts).Microseconds(), r.HTTPStatus, code)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	if h := s.handlers[j.Kind]; h.Finalize != nil && (d.Status == Committed || d.Status == BusinessRejected) {
		if err = h.Finalize(ctx, tx, j, d, r, isAsync); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	if d.Alert {
		if s.metrics != nil {
			s.metrics.Alert(j.Kind, d.Reason)
		}
		s.log.Warn("outbox delivery requires attention", "kind", j.Kind, "user_id", j.UserID, "outbox_id", j.ID, "status", d.Status, "http_status", r.HTTPStatus, "code", code, "reason", d.Reason)
	}
	if s.metrics != nil {
		switch {
		case d.Status == DeadLetter || d.Status == DeadLetterExpired:
			s.metrics.DeadLetter(j.Kind)
		case d.Status == BusinessRejected:
			s.metrics.Compensation(j.Kind, d.Reason)
		case d.Status == Committed && d.Reason == "late_bucket_closed":
			s.metrics.LateBucketClosed(j.Kind)
		}
	}
	if h := s.handlers[j.Kind]; h.AfterCommit != nil && d.Status == Committed {
		h.AfterCommit(ctx, j, d, r, isAsync)
	}
	return nil
}

func rollback(ctx context.Context, tx pgx.Tx) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_ = tx.Rollback(c)
}

func (s *Store) Process(ctx context.Context, id int64) (Decision, bool, error) {
	d, _, ok, err := s.process(ctx, id, true)
	return d, ok, err
}

func (s *Store) ProcessSync(ctx context.Context, id int64) (Decision, Result, bool, error) {
	if id <= 0 {
		return Decision{}, Result{}, false, errors.New("sync process requires job ID")
	}
	return s.process(ctx, id, false)
}

func (s *Store) process(ctx context.Context, id int64, isAsync bool) (Decision, Result, bool, error) {
	j, ok, err := s.claim(ctx, id, !isAsync)
	if err != nil || !ok {
		return Decision{}, Result{}, ok, err
	}
	var r Result
	var d Decision
	if age := time.Since(j.RetryStartedAt); age >= RetryWindow {
		d = Decision{DeadLetterExpired, true, "retry_window_expired"}
	} else if h := s.handlers[j.Kind]; h.Send == nil {
		d = Decision{DeadLetter, true, "kind_not_registered"}
	} else {
		sendCtx, cancel := context.WithTimeout(ctx, min(attemptTimeout, RetryWindow-age))
		r = h.Send(sendCtx, j)
		cancel()
		d = Classify(r, time.Since(j.RetryStartedAt))
		if h.Resolve != nil {
			d = h.Resolve(j, d, r, isAsync)
		}
	}
	// A canceled caller must not abandon a completed remote transaction before persisting its result.
	finalizeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err = s.finish(finalizeCtx, j, d, &r, isAsync)
	return d, r, true, err
}

func (s *Store) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for ctx.Err() == nil {
			_, ok, err := s.Process(ctx, 0)
			if err != nil {
				if ctx.Err() == nil {
					s.log.Warn("outbox tick failed", "error_type", fmt.Sprintf("%T", err))
				}
				break
			}
			if !ok {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Replay starts a new retry window but reuses the original immutable operation key and payload.
func (s *Store) Replay(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `UPDATE ext_outbox_jobs SET status='pending',attempt_count=0,next_attempt_at=clock_timestamp(),
 retry_started_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1 AND status IN ('dead_letter','dead_letter_expired')`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrNotDeadLetter
	}
	return nil
}

// Compensate applies a kind-specific local reversal and the terminal update in one transaction.
// Call only after an operator confirms the remote ledger did not commit this operation.
func (s *Store) Compensate(ctx context.Context, id int64) error {
	ctx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	j, err := scanJob(tx.QueryRow(ctx, `SELECT `+returningJob+` FROM ext_outbox_jobs j WHERE id=$1 AND status IN ('dead_letter','dead_letter_expired') FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotDeadLetter
	}
	if err != nil {
		return err
	}
	h := s.handlers[j.Kind]
	if h.Compensate == nil {
		return ErrNoCompensator
	}
	if err = h.Compensate(ctx, tx, j); err != nil {
		return fmt.Errorf("outbox compensation: %w", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE ext_outbox_jobs SET status='compensated',updated_at=clock_timestamp() WHERE id=$1`, id); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	if s.metrics != nil {
		s.metrics.Compensation(j.Kind, "manual")
	}
	return nil
}

type PendingStat struct {
	Kind          string
	Count         int64
	OldestSeconds float64
}

func (s *Store) PendingStats(ctx context.Context) ([]PendingStat, error) {
	rows, err := s.pool.Query(ctx, `SELECT kind,count(*),GREATEST(0,extract(epoch from statement_timestamp()-min(created_at)))::double precision
 FROM ext_outbox_jobs WHERE status='pending' GROUP BY kind ORDER BY kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var stats []PendingStat
	for rows.Next() {
		var r PendingStat
		if err = rows.Scan(&r.Kind, &r.Count, &r.OldestSeconds); err != nil {
			return nil, err
		}
		stats = append(stats, r)
	}
	return stats, rows.Err()
}

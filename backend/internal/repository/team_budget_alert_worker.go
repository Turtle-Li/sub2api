package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type TeamBudgetAlertWorker struct {
	db     *sql.DB
	email  *service.EmailService
	cancel context.CancelFunc
	done   chan struct{}
}

func ProvideTeamBudgetAlertWorker(db *sql.DB, email *service.EmailService) *TeamBudgetAlertWorker {
	ctx, cancel := context.WithCancel(context.Background())
	w := &TeamBudgetAlertWorker{db: db, email: email, cancel: cancel, done: make(chan struct{})}
	go w.run(ctx)
	return w
}

func (w *TeamBudgetAlertWorker) Stop() {
	if w != nil {
		w.cancel()
		<-w.done
	}
}

func (w *TeamBudgetAlertWorker) run(ctx context.Context) {
	defer close(w.done)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	maintenance := time.NewTicker(time.Minute)
	defer maintenance.Stop()
	subscriptions := NewTeamWorkspaceRepository(w.db, nil, nil)
	for {
		select {
		case <-ctx.Done():
			return
		case <-maintenance.C:
			if err := subscriptions.maintainTeamSubscriptions(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("team subscription maintenance failed", "error", err)
			}
		case <-ticker.C:
			if !runtimegate.SharedWorkAllowed() {
				continue
			}
			if err := w.process(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("team budget alert delivery attempt failed", "error", err)
			}
		}
	}
}

type teamAlertClaim struct {
	id, teamID  int64
	attempt     int
	kind, scope string
}

func (w *TeamBudgetAlertWorker) claim(ctx context.Context) (teamAlertClaim, bool, error) {
	var a teamAlertClaim
	if !runtimegate.SharedWorkAllowed() {
		return a, false, nil
	}
	// The status update persists the lease alongside the attempt number; if the
	// process drains mid-send another worker can retry it after the lease.
	err := w.db.QueryRowContext(ctx, `WITH candidate AS (
		SELECT o.id FROM team_budget_alert_outbox o JOIN teams t ON t.id=o.team_id AND t.status='active'
		WHERE o.status IN ('pending','processing') AND o.next_attempt_at<=NOW() AND NOT EXISTS(
			SELECT 1 FROM team_budget_alert_outbox recent WHERE recent.team_id=o.team_id AND recent.id<>o.id AND
			((recent.status='sent' AND recent.updated_at>NOW()-interval '1 minute') OR (recent.status='processing' AND recent.next_attempt_at>NOW())))
		ORDER BY o.next_attempt_at,o.id LIMIT 1 FOR UPDATE OF o SKIP LOCKED)
		UPDATE team_budget_alert_outbox o SET status='processing',attempts=attempts+1,next_attempt_at=NOW()+interval '10 minutes',updated_at=NOW()
		FROM candidate WHERE o.id=candidate.id RETURNING o.id,o.team_id,o.attempts,o.alert_kind,o.scope_type`).Scan(&a.id, &a.teamID, &a.attempt, &a.kind, &a.scope)
	if errors.Is(err, sql.ErrNoRows) {
		return a, false, nil
	}
	return a, err == nil, err
}

func (w *TeamBudgetAlertWorker) process(ctx context.Context) error {
	a, ok, err := w.claim(ctx)
	if err != nil || !ok {
		return err
	}
	if !runtimegate.SharedWorkAllowed() {
		return nil
	}
	rows, err := w.db.QueryContext(ctx, `SELECT DISTINCT u.email FROM users u JOIN team_members m ON m.user_id=u.id
		JOIN teams t ON t.id=m.team_id AND t.status='active'
		WHERE m.team_id=$1 AND m.status='active' AND m.role IN ('owner','admin') AND u.status='active' AND u.deleted_at IS NULL`, a.teamID)
	if err != nil {
		return err
	}
	var recipients []string
	for rows.Next() {
		var address string
		if err = rows.Scan(&address); err != nil {
			_ = rows.Close()
			return err
		}
		if !service.IsInvalidMailDomain(address) {
			recipients = append(recipients, address)
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	var totalFailures int
	for _, address := range recipients {
		if !runtimegate.SharedWorkAllowed() || ctx.Err() != nil {
			return ctx.Err()
		}
		if err = w.email.SendEmail(ctx, address, "Team workspace budget alert", fmt.Sprintf("Team %d: %s (%s). Sign in to view the workspace report.", a.teamID, a.kind, a.scope)); err != nil {
			totalFailures++
		}
	}
	status, lastError := "sent", ""
	if totalFailures > 0 {
		status, lastError = "pending", "SMTP delivery failed"
		if a.attempt >= 5 {
			status = "failed"
		}
	}
	_, err = w.db.ExecContext(ctx, `UPDATE team_budget_alert_outbox SET status=$3,last_error=$4,next_attempt_at=NOW()+interval '10 minutes',updated_at=NOW()
		WHERE id=$1 AND attempts=$2 AND status='processing'`, a.id, a.attempt, status, lastError)
	return err
}

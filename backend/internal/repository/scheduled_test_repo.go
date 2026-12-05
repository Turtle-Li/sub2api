package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// --- Plan Repository ---

type scheduledTestPlanRepository struct {
	db *sql.DB
}

const scheduledTestActivitySQL = `GREATEST(a.created_at, a.last_used_at,
	(SELECT MAX(activity.last_success_at) FROM scheduled_test_plans activity WHERE activity.account_id = p.account_id))`

const scheduledTestPlanColumns = `p.id, p.account_id, p.model_id, p.cron_expression, p.enabled,
	p.max_results, p.auto_recover, p.idle_hours, p.last_success_at, ` + scheduledTestActivitySQL + `,
	p.last_run_at, p.next_run_at, p.created_at, p.updated_at`

func NewScheduledTestPlanRepository(db *sql.DB) service.ScheduledTestPlanRepository {
	return &scheduledTestPlanRepository{db: db}
}

func (r *scheduledTestPlanRepository) Create(ctx context.Context, plan *service.ScheduledTestPlan) (*service.ScheduledTestPlan, error) {
	row := r.db.QueryRowContext(ctx, `
		WITH changed AS (
			INSERT INTO scheduled_test_plans (account_id, model_id, cron_expression, enabled, max_results, auto_recover, idle_hours, next_run_at, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW(), NOW()) RETURNING *
		)
		SELECT `+scheduledTestPlanColumns+` FROM changed p JOIN accounts a ON a.id = p.account_id
	`, plan.AccountID, plan.ModelID, plan.CronExpression, plan.Enabled, plan.MaxResults, plan.AutoRecover, plan.IdleHours, plan.NextRunAt)
	return scanPlan(row)
}

func (r *scheduledTestPlanRepository) GetByID(ctx context.Context, id int64) (*service.ScheduledTestPlan, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT `+scheduledTestPlanColumns+`
		FROM scheduled_test_plans p JOIN accounts a ON a.id = p.account_id WHERE p.id = $1
	`, id)
	return scanPlan(row)
}

func (r *scheduledTestPlanRepository) ListByAccountID(ctx context.Context, accountID int64) ([]*service.ScheduledTestPlan, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+scheduledTestPlanColumns+`
		FROM scheduled_test_plans p JOIN accounts a ON a.id = p.account_id WHERE p.account_id = $1
		ORDER BY p.created_at DESC
	`, accountID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanPlans(rows)
}

func (r *scheduledTestPlanRepository) ListDue(ctx context.Context, now time.Time) ([]*service.ScheduledTestPlan, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+scheduledTestPlanColumns+`
		FROM scheduled_test_plans p JOIN accounts a ON a.id = p.account_id
		WHERE p.enabled = true AND p.next_run_at <= $1
		ORDER BY p.next_run_at ASC
	`, now)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanPlans(rows)
}

func (r *scheduledTestPlanRepository) Update(ctx context.Context, plan *service.ScheduledTestPlan) (*service.ScheduledTestPlan, error) {
	row := r.db.QueryRowContext(ctx, `
		WITH changed AS (
			UPDATE scheduled_test_plans SET model_id = $2, cron_expression = $3, enabled = $4,
			max_results = $5, auto_recover = $6, next_run_at = $7, idle_hours = $8, updated_at = NOW()
			WHERE id = $1 RETURNING *
		)
		SELECT `+scheduledTestPlanColumns+` FROM changed p JOIN accounts a ON a.id = p.account_id
	`, plan.ID, plan.ModelID, plan.CronExpression, plan.Enabled, plan.MaxResults, plan.AutoRecover, plan.NextRunAt, plan.IdleHours)
	return scanPlan(row)
}

func (r *scheduledTestPlanRepository) Delete(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM scheduled_test_plans WHERE id = $1`, id)
	return err
}

func (r *scheduledTestPlanRepository) UpdateAfterRun(ctx context.Context, plan *service.ScheduledTestPlan, lastRunAt time.Time, nextRunAt time.Time, successful bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var accountID int64
	err = tx.QueryRowContext(ctx, `UPDATE scheduled_test_plans
		SET last_run_at = $2, next_run_at = CASE WHEN updated_at = $5 THEN $3 ELSE next_run_at END,
		last_success_at = CASE WHEN $4 THEN $2 ELSE last_success_at END, updated_at = NOW()
		WHERE id = $1 AND (last_run_at IS NULL OR last_run_at <= $2)
		AND (NOT $4 OR last_success_at IS NULL OR last_success_at < $2)
		RETURNING account_id`, plan.ID, lastRunAt, nextRunAt, successful, plan.UpdatedAt).Scan(&accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	if successful && plan.IdleHours > 0 && !service.IsSyntheticProbe(ctx) {
		if err := incrementDailyRequestQuota(ctx, tx, accountID, 1); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *scheduledTestPlanRepository) AdvanceNextRun(ctx context.Context, id int64, expectedNextRunAt *time.Time, nextRunAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE scheduled_test_plans SET next_run_at = $3, updated_at = NOW()
		WHERE id = $1 AND next_run_at IS NOT DISTINCT FROM $2::timestamptz`, id, expectedNextRunAt, nextRunAt)
	return err
}

func (r *scheduledTestPlanRepository) ClaimIdleRun(ctx context.Context, plan *service.ScheduledTestPlan, startedAt time.Time, nextRunAt time.Time) (bool, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE scheduled_test_plans p
		SET last_run_at = $2, next_run_at = $3, updated_at = $2
		FROM accounts a
		WHERE p.id = $1 AND a.id = p.account_id AND p.enabled = true AND p.idle_hours > 0
		AND p.updated_at = $4
		AND p.next_run_at <= $2 AND a.deleted_at IS NULL AND a.status = 'active' AND a.schedulable = true
		AND (p.last_run_at IS NULL OR p.last_run_at <= $2::timestamptz - INTERVAL '6 hours')
		AND `+scheduledTestActivitySQL+` <= $2::timestamptz - p.idle_hours * INTERVAL '1 hour'`, plan.ID, startedAt, nextRunAt, plan.UpdatedAt)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

// --- Result Repository ---

type scheduledTestResultRepository struct {
	db *sql.DB
}

func NewScheduledTestResultRepository(db *sql.DB) service.ScheduledTestResultRepository {
	return &scheduledTestResultRepository{db: db}
}

func (r *scheduledTestResultRepository) Create(ctx context.Context, result *service.ScheduledTestResult) (*service.ScheduledTestResult, error) {
	row := r.db.QueryRowContext(ctx, `
		INSERT INTO scheduled_test_results (plan_id, status, response_text, error_message, latency_ms, started_at, finished_at, created_at, would_apply)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW(), $8)
		RETURNING id, plan_id, status, response_text, error_message, latency_ms, started_at, finished_at, created_at, would_apply
	`, result.PlanID, result.Status, result.ResponseText, result.ErrorMessage, result.LatencyMs, result.StartedAt, result.FinishedAt, pq.Array(append([]string{}, result.WouldApply...)))

	out := &service.ScheduledTestResult{}
	if err := row.Scan(
		&out.ID, &out.PlanID, &out.Status, &out.ResponseText, &out.ErrorMessage,
		&out.LatencyMs, &out.StartedAt, &out.FinishedAt, &out.CreatedAt, pq.Array(&out.WouldApply),
	); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *scheduledTestResultRepository) ListByPlanID(ctx context.Context, planID int64, limit int) ([]*service.ScheduledTestResult, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, plan_id, status, response_text, error_message, latency_ms, started_at, finished_at, created_at, would_apply
		FROM scheduled_test_results
		WHERE plan_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, planID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var results []*service.ScheduledTestResult
	for rows.Next() {
		r := &service.ScheduledTestResult{}
		if err := rows.Scan(
			&r.ID, &r.PlanID, &r.Status, &r.ResponseText, &r.ErrorMessage,
			&r.LatencyMs, &r.StartedAt, &r.FinishedAt, &r.CreatedAt, pq.Array(&r.WouldApply),
		); err != nil {
			return nil, err
		}
		results = append(results, r)
	}
	return results, rows.Err()
}

func (r *scheduledTestResultRepository) PruneOldResults(ctx context.Context, planID int64, keepCount int) error {
	_, err := r.db.ExecContext(ctx, `
		DELETE FROM scheduled_test_results
		WHERE id IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (PARTITION BY plan_id ORDER BY created_at DESC) AS rn
				FROM scheduled_test_results
				WHERE plan_id = $1
			) ranked
			WHERE rn > $2
		)
	`, planID, keepCount)
	return err
}

// --- scan helpers ---

type scannable interface {
	Scan(dest ...any) error
}

func scanPlan(row scannable) (*service.ScheduledTestPlan, error) {
	p := &service.ScheduledTestPlan{}
	if err := row.Scan(
		&p.ID, &p.AccountID, &p.ModelID, &p.CronExpression, &p.Enabled, &p.MaxResults, &p.AutoRecover,
		&p.IdleHours, &p.LastSuccessAt, &p.LastActivityAt,
		&p.LastRunAt, &p.NextRunAt, &p.CreatedAt, &p.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return p, nil
}

func scanPlans(rows *sql.Rows) ([]*service.ScheduledTestPlan, error) {
	var plans []*service.ScheduledTestPlan
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		plans = append(plans, p)
	}
	return plans, rows.Err()
}

package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/bonusbalance"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

type usageBillingRepository struct {
	db *sql.DB
}

func NewUsageBillingRepository(_ *dbent.Client, sqlDB *sql.DB) service.UsageBillingBatchRepository {
	return &usageBillingRepository{db: sqlDB}
}

func (r *usageBillingRepository) HasAppliedMuseImageUsage(ctx context.Context, requestID string, keyID int64) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM usage_billing_dedup WHERE request_id = $1 AND api_key_id = $2
		UNION ALL
		SELECT 1 FROM usage_billing_dedup_archive WHERE request_id = $1 AND api_key_id = $2
	)`, requestID, keyID).Scan(&exists)
	return exists, err
}

func (r *usageBillingRepository) Apply(ctx context.Context, cmd *service.UsageBillingCommand) (_ *service.UsageBillingApplyResult, err error) {
	if cmd == nil {
		return &service.UsageBillingApplyResult{}, nil
	}
	if r == nil || r.db == nil {
		return nil, errors.New("usage billing repository db is nil")
	}

	local := *cmd
	cmd = &local
	cmd.Normalize()
	if cmd.TeamBilling != nil {
		cmd.DisallowBonusBalance = true
	}
	if cmd.RequestID == "" {
		return nil, service.ErrUsageBillingRequestIDRequired
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	applied, err := r.claimUsageBillingKey(ctx, tx, cmd)
	if err != nil {
		return nil, err
	}
	if !applied {
		result := &service.UsageBillingApplyResult{Applied: false}
		if err := readTeamFundingReceipt(ctx, tx, cmd, result); err != nil {
			return nil, err
		}
		if cmd.BalanceCost > 0 && !cmd.DisallowBonusBalance {
			if err := readUsageBonusReceipt(ctx, tx, cmd, result); err != nil {
				return nil, err
			}
		}
		return result, nil
	}
	if err := validateTeamBillingOwnershipTx(ctx, tx, []*service.UsageBillingCommand{cmd}, []bool{true}); err != nil {
		return nil, err
	}

	result := &service.UsageBillingApplyResult{Applied: true}
	if cmd.TeamBilling != nil {
		if err = settleTeamUsageBatch(ctx, tx, []*service.UsageBillingCommand{cmd}, []bool{true}, []*service.UsageBillingApplyResult{result}); err != nil {
			return nil, err
		}
	}
	if err := r.applyUsageBillingEffects(ctx, tx, cmd, result); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	tx = nil
	return result, nil
}

func (r *usageBillingRepository) claimUsageBillingKey(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand) (bool, error) {
	return r.claimUsageBillingRequest(ctx, tx, cmd.RequestID, cmd.APIKeyID, cmd.RequestFingerprint)
}

func (r *usageBillingRepository) claimUsageBillingRequest(ctx context.Context, tx *sql.Tx, requestID string, apiKeyID int64, requestFingerprint string) (bool, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `
		INSERT INTO usage_billing_dedup (request_id, api_key_id, request_fingerprint)
		VALUES ($1, $2, $3)
		ON CONFLICT (request_id, api_key_id) DO NOTHING
		RETURNING id
	`, requestID, apiKeyID, requestFingerprint).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		var existingFingerprint string
		if err := tx.QueryRowContext(ctx, `
			SELECT request_fingerprint
			FROM usage_billing_dedup
			WHERE request_id = $1 AND api_key_id = $2
		`, requestID, apiKeyID).Scan(&existingFingerprint); err != nil {
			return false, err
		}
		if strings.TrimSpace(existingFingerprint) != strings.TrimSpace(requestFingerprint) {
			return false, service.ErrUsageBillingRequestConflict
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var archivedFingerprint string
	err = tx.QueryRowContext(ctx, `
		SELECT request_fingerprint
		FROM usage_billing_dedup_archive
		WHERE request_id = $1 AND api_key_id = $2
	`, requestID, apiKeyID).Scan(&archivedFingerprint)
	if err == nil {
		if strings.TrimSpace(archivedFingerprint) != strings.TrimSpace(requestFingerprint) {
			return false, service.ErrUsageBillingRequestConflict
		}
		return false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	return true, nil
}

func (r *usageBillingRepository) ReserveBatchImageBalance(ctx context.Context, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	return r.applyBatchImageBalanceHold(ctx, cmd, reserveUsageBillingBatchImageBalance)
}

func (r *usageBillingRepository) CaptureBatchImageBalance(ctx context.Context, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	return r.applyBatchImageBalanceHold(ctx, cmd, captureUsageBillingBatchImageBalance)
}

func (r *usageBillingRepository) ReleaseBatchImageBalance(ctx context.Context, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	return r.applyBatchImageBalanceHold(ctx, cmd, releaseUsageBillingBatchImageBalance)
}

var errBatchImageReleaseNoop = errors.New("batch image release noop: hold not reserved")

func (r *usageBillingRepository) applyBatchImageBalanceHold(
	ctx context.Context,
	cmd *service.BatchImageBalanceHoldCommand,
	apply func(context.Context, *sql.Tx, *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error),
) (_ *service.BatchImageBalanceHoldResult, err error) {
	if cmd == nil {
		return &service.BatchImageBalanceHoldResult{}, nil
	}
	if r == nil || r.db == nil {
		return nil, errors.New("usage billing repository db is nil")
	}
	cmd.Normalize()
	if cmd.RequestID == "" {
		return nil, service.ErrUsageBillingRequestIDRequired
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	applied, err := r.claimUsageBillingRequest(ctx, tx, cmd.RequestID, cmd.APIKeyID, cmd.RequestFingerprint)
	if err != nil {
		return nil, err
	}
	if !applied {
		result := &service.BatchImageBalanceHoldResult{}
		if cmd.RequestID == service.BatchImageCaptureRequestID(cmd.BatchID) {
			err := tx.QueryRowContext(ctx, `SELECT bonus_cost FROM batch_image_bonus_funding WHERE batch_id=$1 AND user_id=$2 AND api_key_id=$3 AND state='captured'`, cmd.BatchID, cmd.UserID, cmd.APIKeyID).Scan(&result.BonusDeducted)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
		return result, nil
	}

	result, err := apply(ctx, tx, cmd)
	if errors.Is(err, errBatchImageReleaseNoop) {
		// Roll back so an early Release before Reserve commits never persists a
		// dedup tombstone that would block a subsequent real refund.
		return &service.BatchImageBalanceHoldResult{Applied: false}, nil
	}
	if err != nil {
		return nil, err
	}
	if result == nil {
		result = &service.BatchImageBalanceHoldResult{}
	}
	result.Applied = true

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	tx = nil
	return result, nil
}

func recordCLIGatewayTeamAttributionTx(ctx context.Context, tx *sql.Tx, teamID int64, cmd *service.UsageBillingCommand) error {
	if teamID <= 0 || cmd == nil || strings.TrimSpace(cmd.RequestID) == "" {
		return nil
	}
	requestID, apiKeyID := cmd.RequestID, cmd.APIKeyID
	if apiKeyID <= 0 {
		if cmd.BalanceCost <= 0 {
			return nil
		}
		requestID, apiKeyID = cliTeamAttributionRequestID("cli_gateway", requestID), 0
	}
	billingMode := strings.TrimSpace(cmd.CLIBillingMode)
	if billingMode == "" {
		if strings.TrimSpace(cmd.MediaType) != "" {
			billingMode = strings.TrimSpace(cmd.MediaType)
		} else {
			billingMode = "per_request"
		}
	}
	if len(billingMode) > 20 {
		billingMode = billingMode[:20]
	}
	costDec := usageBillingAmount(cmd.BalanceCost)
	_, err := tx.ExecContext(ctx, `INSERT INTO team_usage_attributions (
		team_id, request_id, api_key_id, member_user_id,
		project_id, project_code, cost_center, group_id, platform,
		model, billing_mode,
		input_tokens, output_tokens, cache_creation_tokens, cache_read_tokens, image_count,
		total_cost, actual_cost, debited_amount, created_at,
		billable_amount, wallet_debited
	) VALUES (
		$1, $2, $3, $4,
		NULL, '', '', $5, $6,
		$7, $8,
		$9, $10, $11, $12, $13,
		$14, $14, $14, NOW(),
		$14, $14
	) ON CONFLICT (request_id, api_key_id) DO NOTHING`,
		teamID,
		requestID,
		apiKeyID,
		cmd.UserID,
		cmd.CLIGroupID,
		strings.TrimSpace(cmd.CLIPlatform),
		strings.TrimSpace(cmd.Model),
		billingMode,
		cmd.InputTokens,
		cmd.OutputTokens,
		cmd.CacheCreationTokens,
		cmd.CacheReadTokens,
		cmd.ImageCount,
		costDec,
	)
	return err
}

func (r *usageBillingRepository) applyUsageBillingEffects(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand, result *service.UsageBillingApplyResult) error {
	if cmd.SubscriptionCost > 0 && cmd.SubscriptionID != nil {
		if err := incrementUsageBillingSubscription(ctx, tx, *cmd.SubscriptionID, cmd.SubscriptionCost); err != nil {
			return err
		}
	}

	if cmd.TeamBilling == nil && (cmd.BalanceCost > 0 || cmd.CLITeamHoldRef != "") {
		if cmd.CLITeamID != nil && *cmd.CLITeamID > 0 && cmd.CLITeamBillingUserID > 0 && cmd.CLITeamBillingUserID != cmd.UserID {
			if cmd.CLITeamHoldRef != "" {
				afterBal, _, err := cliTeamCaptureHoldTx(
					ctx, tx, *cmd.CLITeamID, cmd.CLITeamBillingUserID, cmd.UserID,
					cmd.CLITeamHoldRef, cmd.CLITeamHoldAmount, cmd.BalanceCost,
					"cli_gateway", cmd.RequestID,
				)
				if err != nil {
					return err
				}
				result.NewBalance = &afterBal
				result.BalanceOverdrafted = afterBal < 0
				if err := storeUsageBonusReceipt(ctx, tx, cmd.RequestID, cmd.APIKeyID, decimal.Zero); err != nil {
					return err
				}
				if err := recordCLIGatewayTeamAttributionTx(ctx, tx, *cmd.CLITeamID, cmd); err != nil {
					return err
				}
			} else if cmd.BalanceCost > 0 {
				idemKey := fmt.Sprintf("cli_gw:%s:%d", cmd.RequestID, cmd.APIKeyID)
				afterBal, overdrafted, err := cliTeamDirectDebitTx(
					ctx, tx, *cmd.CLITeamID, cmd.CLITeamBillingUserID, cmd.UserID,
					cmd.BalanceCost, true, false, "cli_gateway", cmd.RequestID, idemKey, cmd.Model,
				)
				if err != nil {
					return err
				}
				result.NewBalance = &afterBal
				result.BalanceOverdrafted = overdrafted
				if err := storeUsageBonusReceipt(ctx, tx, cmd.RequestID, cmd.APIKeyID, decimal.Zero); err != nil {
					return err
				}
				if err := recordCLIGatewayTeamAttributionTx(ctx, tx, *cmd.CLITeamID, cmd); err != nil {
					return err
				}
			}
		} else if cmd.BalanceCost > 0 {
			after, sufficient, bonusChanged, bonusDeducted, err := bonusbalance.Deduct(ctx, tx, cmd.UserID, usageBillingAmount(cmd.BalanceCost), cmd.DisallowBonusBalance)
			if errors.Is(err, sql.ErrNoRows) {
				return service.ErrUserNotFound
			}
			if err != nil {
				return err
			}
			newBalance := after.InexactFloat64()
			result.NewBalance = &newBalance
			result.BonusBalanceChanged = bonusChanged
			result.BonusDeducted = bonusDeducted.InexactFloat64()
			result.BalanceOverdrafted = !sufficient
			if err := storeUsageBonusReceipt(ctx, tx, cmd.RequestID, cmd.APIKeyID, bonusDeducted); err != nil {
				return err
			}
		}
	}

	// Key 已不存在时跳过其自身的额度/限速计数，其余结算项不受影响。
	if cmd.APIKeyQuotaCost > 0 {
		exhausted, err := incrementUsageBillingAPIKeyQuota(ctx, tx, cmd.APIKeyID, cmd.APIKeyQuotaCost)
		if err != nil && !errors.Is(err, service.ErrAPIKeyNotFound) {
			return err
		}
		result.APIKeyQuotaExhausted = exhausted
	}

	if cmd.APIKeyRateLimitCost > 0 {
		if err := incrementUsageBillingAPIKeyRateLimit(ctx, tx, cmd.APIKeyID, cmd.APIKeyRateLimitCost); err != nil && !errors.Is(err, service.ErrAPIKeyNotFound) {
			return err
		}
	}

	// 账号已不存在时跳过其配额计数，其余结算项不受影响。
	if cmd.AccountQuotaCost > 0 && service.AccountTypeSupportsQuota(cmd.AccountType) {
		quotaState, err := incrementUsageBillingAccountQuota(ctx, tx, cmd.AccountID, cmd.AccountQuotaCost, cmd.AccountQuotaHasDailyLimit, cmd.AccountQuotaHasWeeklyLimit, cmd.AccountQuotaHasMonthlyLimit)
		if err != nil && !errors.Is(err, service.ErrAccountNotFound) {
			return err
		}
		result.QuotaState = quotaState
	}
	if err := incrementDailyRequestQuota(ctx, tx, cmd.AccountID, cmd.AccountRequestCount); err != nil {
		return err
	}

	return nil
}

func incrementUsageBillingSubscription(ctx context.Context, tx *sql.Tx, subscriptionID int64, costUSD float64) error {
	const updateSQL = `
		UPDATE user_subscriptions us
		SET
			daily_usage_usd = us.daily_usage_usd + $1,
			weekly_usage_usd = us.weekly_usage_usd + $1,
			monthly_usage_usd = us.monthly_usage_usd + $1,
			updated_at = NOW()
		FROM groups g
		WHERE us.id = $2
			AND us.deleted_at IS NULL
			AND us.group_id = g.id
			AND g.deleted_at IS NULL
	`
	res, err := tx.ExecContext(ctx, updateSQL, costUSD, subscriptionID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected > 0 {
		return nil
	}
	return service.ErrSubscriptionNotFound
}

func storeUsageBonusReceipt(ctx context.Context, tx *sql.Tx, requestID string, apiKeyID int64, amount decimal.Decimal) error {
	if !amount.IsPositive() {
		return nil
	}
	_, err := tx.ExecContext(ctx, `WITH receipt AS (
  INSERT INTO usage_bonus_receipts(request_id,api_key_id,bonus_cost) VALUES($1,$2,$3) RETURNING request_id,api_key_id,bonus_cost
) UPDATE usage_logs l SET bonus_cost=r.bonus_cost FROM receipt r WHERE l.request_id=r.request_id AND l.api_key_id=r.api_key_id`, requestID, apiKeyID, amount)
	return err
}

func readUsageBonusReceipt(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand, result *service.UsageBillingApplyResult) error {
	err := tx.QueryRowContext(ctx, `SELECT bonus_cost FROM usage_bonus_receipts WHERE request_id=$1 AND api_key_id=$2`, cmd.RequestID, cmd.APIKeyID).Scan(&result.BonusDeducted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func claimBatchImageHoldFinal(ctx context.Context, tx *sql.Tx, batchID string, apiKeyID int64, outcome string) error {
	if strings.TrimSpace(batchID) == "" {
		return nil
	}
	finalReqID := service.BatchImageHoldFinalRequestID(batchID)
	var id int64
	err := tx.QueryRowContext(ctx, `
		INSERT INTO usage_billing_dedup (request_id, api_key_id, request_fingerprint)
		VALUES ($1, $2, $3)
		ON CONFLICT (request_id, api_key_id) DO NOTHING
		RETURNING id
	`, finalReqID, apiKeyID, outcome).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrBatchImageHoldAlreadyFinalized
	}
	if err != nil {
		return err
	}
	var archived string
	err = tx.QueryRowContext(ctx, `
		SELECT request_fingerprint
		FROM usage_billing_dedup_archive
		WHERE request_id = $1 AND api_key_id = $2
	`, finalReqID, apiKeyID).Scan(&archived)
	if err == nil {
		return service.ErrBatchImageHoldAlreadyFinalized
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// Cross-version guard: legacy captures/releases created before batch_image_hold_final
	// existed only wrote batch_image_capture:<id> or batch_image_release:<id>. Reject if
	// the opposite terminal operation was already persisted in main or archive dedup.
	var oppositeReqID string
	switch outcome {
	case "released":
		oppositeReqID = service.BatchImageCaptureRequestID(batchID)
	case "captured":
		oppositeReqID = service.BatchImageReleaseRequestID(batchID)
	}
	if oppositeReqID != "" {
		exists, oppErr := batchImageHoldClaimExists(ctx, tx, oppositeReqID, apiKeyID)
		if oppErr != nil {
			return oppErr
		}
		if exists {
			return service.ErrBatchImageHoldAlreadyFinalized
		}
	}
	return nil
}

func reserveUsageBillingBatchImageBalance(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	if err := rejectTeamPrincipalTx(ctx, tx, cmd.UserID); err != nil {
		return nil, err
	}
	// Serialize Reserve against concurrent Cancel on the durable job row (lock order: batch_image_jobs -> users).
	if strings.TrimSpace(cmd.BatchID) != "" {
		var jobStatus string
		statusErr := tx.QueryRowContext(ctx, `
			SELECT status
			FROM batch_image_jobs
			WHERE batch_id = $1 AND user_id = $2
			FOR UPDATE
		`, cmd.BatchID, cmd.UserID).Scan(&jobStatus)
		if statusErr == nil && jobStatus != string(service.BatchImageJobStatusCreated) {
			return nil, service.ErrBatchImageInvalidTransition
		}
		if statusErr != nil && !errors.Is(statusErr, sql.ErrNoRows) {
			return nil, statusErr
		}
	}
	if decision, ok := service.BundleDecisionFromContext(ctx); ok {
		var owned bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM batch_image_jobs
			WHERE batch_id=$1 AND user_id=$2 AND api_key_id=$3 AND entry_group_id=$4 AND execution_group_id=$5
			AND model=$6 AND user_deleted_at IS NULL)`, cmd.BatchID, cmd.UserID, cmd.APIKeyID, decision.EntryGroupID, decision.LeafGroupID, decision.Model).Scan(&owned)
		if err != nil {
			return nil, err
		}
		if !owned {
			return nil, service.ErrBundleNoRoute
		}
		if err := lockBundleFunding(ctx, tx, cmd.APIKeyID, decision, false); err != nil {
			return nil, err
		}
	}
	billingUID := cmd.EffectiveBillingUserID()
	if cmd.HoldAmount <= 0 {
		return &service.BatchImageBalanceHoldResult{}, nil
	}
	if cmd.TeamID != nil && *cmd.TeamID > 0 && billingUID != cmd.UserID {
		balance, frozen, err := cliTeamReserveHoldTx(
			ctx, tx, *cmd.TeamID, billingUID, cmd.UserID,
			"batch_image:"+cmd.BatchID, cmd.HoldAmount, cmd.Model,
		)
		if err != nil {
			return nil, err
		}
		return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen}, nil
	}
	const updateCash = `
		UPDATE users
		SET balance = balance - $1,
			frozen_balance = COALESCE(frozen_balance, 0) + $1,
			updated_at = NOW()
		WHERE id = $2 AND deleted_at IS NULL AND balance >= $1
	`
	var balance, frozen float64
	err := tx.QueryRowContext(ctx, updateCash+` AND bonus_balance=0 RETURNING balance, frozen_balance`, cmd.HoldAmount, cmd.UserID).Scan(&balance, &frozen)
	if err == nil {
		return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	main, err := bonusbalance.LockUser(ctx, tx, cmd.UserID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	cash, err := reserveBatchImageBonus(ctx, tx, cmd, main)
	if err != nil {
		return nil, err
	}
	if cash.IsZero() {
		err = tx.QueryRowContext(ctx, `SELECT balance,frozen_balance FROM users WHERE id=$1`, cmd.UserID).Scan(&balance, &frozen)
	} else {
		err = tx.QueryRowContext(ctx, updateCash+` RETURNING balance, frozen_balance`, cash, cmd.UserID).Scan(&balance, &frozen)
	}
	return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen}, err
}

func captureUsageBillingBatchImageBalance(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	result, err := captureBatchImageWallet(ctx, tx, cmd)
	if err != nil {
		return nil, err
	}
	if cmd.AccountRequestCount > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE accounts SET last_used_at = GREATEST(last_used_at, NOW())
			WHERE id = $1 AND deleted_at IS NULL`, cmd.AccountID); err != nil {
			return nil, err
		}
	}
	if cmd.AccountID > 0 && cmd.AccountQuotaCost > 0 && service.AccountTypeSupportsQuota(cmd.AccountType) {
		quotaState, err := incrementUsageBillingAccountQuota(
			ctx, tx, cmd.AccountID, cmd.AccountQuotaCost,
			cmd.AccountQuotaHasDailyLimit, cmd.AccountQuotaHasWeeklyLimit, cmd.AccountQuotaHasMonthlyLimit,
		)
		if err != nil && !errors.Is(err, service.ErrAccountNotFound) {
			return nil, err
		}
		result.QuotaState = quotaState
	}
	if err := incrementDailyRequestQuota(ctx, tx, cmd.AccountID, cmd.AccountRequestCount); err != nil {
		return nil, err
	}
	return result, nil
}

func captureBatchImageWallet(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	if cmd.HoldAmount <= 0 && cmd.ActualAmount <= 0 {
		return &service.BatchImageBalanceHoldResult{}, nil
	}
	if cmd.ActualAmount-cmd.HoldAmount > 0.00000001 {
		return nil, service.ErrBatchImageSettlementCostExceedsHold
	}
	if err := claimBatchImageHoldFinal(ctx, tx, cmd.BatchID, cmd.APIKeyID, "captured"); err != nil {
		return nil, err
	}
	billingUID := cmd.EffectiveBillingUserID()
	if cmd.TeamID != nil && *cmd.TeamID > 0 && billingUID != cmd.UserID {
		balance, frozen, err := cliTeamCaptureHoldWithMetaTx(
			ctx, tx, *cmd.TeamID, billingUID, cmd.UserID,
			"batch_image:"+cmd.BatchID, cmd.HoldAmount, cmd.ActualAmount,
			"cli_batch_image", cmd.BatchID,
			&cliTeamAttributionMeta{GroupID: cmd.GroupID, Platform: cmd.Platform, Model: cmd.Model, BillingMode: "image", ImageCount: cmd.ImageCount},
		)
		if err != nil {
			return nil, err
		}
		return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen}, nil
	}
	var reserved, used decimal.Decimal
	var err error
	reserved, used, err = finishBatchImageBonus(ctx, tx, cmd, true)
	if err != nil {
		return nil, err
	}
	var balance, frozen float64
	cashHold := usageBillingAmount(cmd.HoldAmount).Sub(reserved).InexactFloat64()
	cashActual := usageBillingAmount(cmd.ActualAmount).Sub(used).InexactFloat64()
	if cashHold == 0 && cashActual == 0 {
		err = tx.QueryRowContext(ctx, `SELECT balance,frozen_balance FROM users WHERE id=$1`, billingUID).Scan(&balance, &frozen)
	} else {
		err = tx.QueryRowContext(ctx, `
		UPDATE users
		SET balance = balance
				+ CASE WHEN $1::numeric > $2::numeric THEN $1 - $2 ELSE 0 END
				- CASE WHEN $2 > $1 THEN $2 - $1 ELSE 0 END,
			frozen_balance = COALESCE(frozen_balance, 0) - $1,
			updated_at = NOW()
		WHERE id = $3 AND deleted_at IS NULL AND COALESCE(frozen_balance, 0) >= $1
		RETURNING balance, frozen_balance
	`, cashHold, cashActual, billingUID).Scan(&balance, &frozen)
	}
	if err == nil {
		return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen, BonusDeducted: used.InexactFloat64()}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if exists, existsErr := userExistsForBilling(ctx, tx, billingUID); existsErr != nil {
		return nil, existsErr
	} else if !exists {
		return nil, service.ErrUserNotFound
	}
	return nil, errors.New("batch image frozen balance is insufficient")
}

func releaseUsageBillingBatchImageBalance(ctx context.Context, tx *sql.Tx, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	if cmd.HoldAmount <= 0 {
		return &service.BatchImageBalanceHoldResult{}, nil
	}
	// 释放前校验该 job 确实预留过 hold（hold request id 已被 claim），
	// 防止从未成功冻结的 job 触发"幻影释放"，从其他用户的冻结资金池中凭空生成余额。
	held, heldErr := batchImageHoldClaimExists(ctx, tx, service.BatchImageHoldRequestID(cmd.BatchID), cmd.APIKeyID)
	if heldErr != nil {
		return nil, heldErr
	}
	if !held {
		logger.LegacyPrintf("repository.usage_billing", "[BatchImage] release skipped, hold was never reserved: batch=%s", cmd.BatchID)
		return nil, errBatchImageReleaseNoop
	}
	if err := claimBatchImageHoldFinal(ctx, tx, cmd.BatchID, cmd.APIKeyID, "released"); err != nil {
		return nil, err
	}
	billingUID := cmd.EffectiveBillingUserID()
	if cmd.TeamID != nil && *cmd.TeamID > 0 && billingUID != cmd.UserID {
		balance, frozen, err := cliTeamReleaseHoldTx(ctx, tx, *cmd.TeamID, billingUID, cmd.UserID, "batch_image:"+cmd.BatchID, cmd.HoldAmount)
		if err != nil {
			return nil, err
		}
		return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen}, nil
	}
	var reserved decimal.Decimal
	var err error
	reserved, _, err = finishBatchImageBonus(ctx, tx, cmd, false)
	if err != nil {
		return nil, err
	}
	cashHold := usageBillingAmount(cmd.HoldAmount).Sub(reserved).InexactFloat64()
	var balance, frozen float64
	if cashHold == 0 {
		err = tx.QueryRowContext(ctx, `SELECT balance,frozen_balance FROM users WHERE id=$1`, billingUID).Scan(&balance, &frozen)
	} else {
		err = tx.QueryRowContext(ctx, `
		UPDATE users
		SET balance = balance + $1,
			frozen_balance = COALESCE(frozen_balance, 0) - $1,
			updated_at = NOW()
		WHERE id = $2 AND deleted_at IS NULL AND COALESCE(frozen_balance, 0) >= $1
		RETURNING balance, frozen_balance
	`, cashHold, billingUID).Scan(&balance, &frozen)
	}
	if err == nil {
		return &service.BatchImageBalanceHoldResult{NewBalance: &balance, FrozenBalance: &frozen}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if exists, existsErr := userExistsForBilling(ctx, tx, billingUID); existsErr != nil {
		return nil, existsErr
	} else if !exists {
		return nil, service.ErrUserNotFound
	}
	return nil, errors.New("batch image frozen balance is insufficient")
}

// batchImageHoldClaimExists 检查 hold request id 是否已在 dedup（或归档）表中被 claim，
// 即该 batch 的冻结操作确实成功提交过。
func batchImageHoldClaimExists(ctx context.Context, tx *sql.Tx, holdRequestID string, apiKeyID int64) (bool, error) {
	var exists int
	err := tx.QueryRowContext(ctx, `
		SELECT 1
		FROM usage_billing_dedup
		WHERE request_id = $1 AND api_key_id = $2
	`, holdRequestID, apiKeyID).Scan(&exists)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	err = tx.QueryRowContext(ctx, `
		SELECT 1
		FROM usage_billing_dedup_archive
		WHERE request_id = $1 AND api_key_id = $2
	`, holdRequestID, apiKeyID).Scan(&exists)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return false, err
}

func userExistsForBilling(ctx context.Context, tx *sql.Tx, userID int64) (bool, error) {
	var exists int
	err := tx.QueryRowContext(ctx, `
		SELECT 1
		FROM users
		WHERE id = $1 AND deleted_at IS NULL
	`, userID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// usageBillingAPIKeyQuotaUpdate 累加 Key 已用额度（$1），本次累加从未达额度跨到达到额度时把 active 状态置为额度耗尽。
// 参数：$1=金额 $2=api_key_id $3=active 状态 $4=额度耗尽状态。
const usageBillingAPIKeyQuotaUpdate = `
		UPDATE api_keys
		SET quota_used = quota_used + $1,
			status = CASE
				WHEN quota > 0
					AND status = $3
					AND quota_used < quota
					AND quota_used + $1 >= quota
				THEN $4
				ELSE status
			END,
			updated_at = NOW()
		WHERE id = $2 AND deleted_at IS NULL`

func incrementUsageBillingAPIKeyQuota(ctx context.Context, tx *sql.Tx, apiKeyID int64, amount float64) (bool, error) {
	var exhausted bool
	err := tx.QueryRowContext(ctx, usageBillingAPIKeyQuotaUpdate+`
		RETURNING quota > 0 AND quota_used >= quota AND quota_used - $1 < quota
	`, amount, apiKeyID, service.StatusAPIKeyActive, service.StatusAPIKeyQuotaExhausted).Scan(&exhausted)
	if errors.Is(err, sql.ErrNoRows) {
		return false, service.ErrAPIKeyNotFound
	}
	if err != nil {
		return false, err
	}
	return exhausted, nil
}

func incrementUsageBillingAPIKeyRateLimit(ctx context.Context, tx *sql.Tx, apiKeyID int64, cost float64) error {
	res, err := tx.ExecContext(ctx, `
		UPDATE api_keys SET
			usage_5h = CASE WHEN window_5h_start IS NOT NULL AND window_5h_start + INTERVAL '5 hours' <= NOW() THEN $1 ELSE usage_5h + $1 END,
			usage_1d = CASE WHEN window_1d_start IS NOT NULL AND window_1d_start + INTERVAL '24 hours' <= NOW() THEN $1 ELSE usage_1d + $1 END,
			usage_7d = CASE WHEN window_7d_start IS NOT NULL AND window_7d_start + INTERVAL '7 days' <= NOW() THEN $1 ELSE usage_7d + $1 END,
			window_5h_start = CASE WHEN window_5h_start IS NULL OR window_5h_start + INTERVAL '5 hours' <= NOW() THEN NOW() ELSE window_5h_start END,
			window_1d_start = CASE WHEN window_1d_start IS NULL OR window_1d_start + INTERVAL '24 hours' <= NOW() THEN date_trunc('day', NOW()) ELSE window_1d_start END,
			window_7d_start = CASE WHEN window_7d_start IS NULL OR window_7d_start + INTERVAL '7 days' <= NOW() THEN date_trunc('day', NOW()) ELSE window_7d_start END,
			updated_at = NOW()
		WHERE id = $2 AND deleted_at IS NULL
	`, cost, apiKeyID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return service.ErrAPIKeyNotFound
	}
	return nil
}

// accountQuotaTotalIncrementExpr 累加总额度已用量。
const accountQuotaTotalIncrementExpr = `COALESCE(extra, '{}'::jsonb)
			|| jsonb_build_object('quota_used', COALESCE((extra->>'quota_used')::numeric, 0) + $1)`

// accountQuotaDailyIncrementExpr 在库中设置了日上限时累加日用量，周期过期时从本次金额重新计数。
const accountQuotaDailyIncrementExpr = `
			|| CASE WHEN COALESCE((extra->>'quota_daily_limit')::numeric, 0) > 0 THEN
				jsonb_build_object(
					'quota_daily_used',
					CASE WHEN ` + dailyExpiredExpr + `
					THEN $1
					ELSE COALESCE((extra->>'quota_daily_used')::numeric, 0) + $1 END,
					'quota_daily_start',
					CASE WHEN ` + dailyExpiredExpr + `
					THEN ` + nowUTC + `
					ELSE COALESCE(extra->>'quota_daily_start', ` + nowUTC + `) END
				)
				|| CASE WHEN ` + dailyExpiredExpr + ` AND ` + nextDailyResetAtExpr + ` IS NOT NULL
				   THEN jsonb_build_object('quota_daily_reset_at', ` + nextDailyResetAtExpr + `)
				   ELSE '{}'::jsonb END
			ELSE '{}'::jsonb END`

// accountQuotaWeeklyIncrementExpr 在库中设置了周上限时累加周用量，周期过期时从本次金额重新计数。
const accountQuotaWeeklyIncrementExpr = `
			|| CASE WHEN COALESCE((extra->>'quota_weekly_limit')::numeric, 0) > 0 THEN
				jsonb_build_object(
					'quota_weekly_used',
					CASE WHEN ` + weeklyExpiredExpr + `
					THEN $1
					ELSE COALESCE((extra->>'quota_weekly_used')::numeric, 0) + $1 END,
					'quota_weekly_start',
					CASE WHEN ` + weeklyExpiredExpr + `
					THEN ` + nowUTC + `
					ELSE COALESCE(extra->>'quota_weekly_start', ` + nowUTC + `) END
				)
				|| CASE WHEN ` + weeklyExpiredExpr + ` AND ` + nextWeeklyResetAtExpr + ` IS NOT NULL
				   THEN jsonb_build_object('quota_weekly_reset_at', ` + nextWeeklyResetAtExpr + `)
				   ELSE '{}'::jsonb END
			ELSE '{}'::jsonb END`

// accountQuotaMonthlyIncrementExpr 在库中设置了月上限时累加月用量，周期过期时从本次金额重新计数。
const accountQuotaMonthlyIncrementExpr = `
			|| CASE WHEN COALESCE((extra->>'quota_monthly_limit')::numeric, 0) > 0 THEN
				jsonb_build_object(
					'quota_monthly_used',
					CASE WHEN ` + monthlyExpiredExpr + `
					THEN $1
					ELSE COALESCE((extra->>'quota_monthly_used')::numeric, 0) + $1 END,
					'quota_monthly_start',
					CASE WHEN ` + monthlyExpiredExpr + `
					THEN ` + nowUTC + `
					ELSE COALESCE(extra->>'quota_monthly_start', ` + nowUTC + `) END
				)
				|| CASE WHEN ` + monthlyExpiredExpr + ` AND ` + nextMonthlyResetAtExpr + ` IS NOT NULL
				   THEN jsonb_build_object('quota_monthly_reset_at', ` + nextMonthlyResetAtExpr + `)
				   ELSE '{}'::jsonb END
			ELSE '{}'::jsonb END`

// accountQuotaExtraIsObjectCond 要求 extra 为 JSON 对象：省略某个维度的语句只在对象上与完整语句等价。
//
// accountQuotaDailyLimitUnsetCond / accountQuotaWeeklyLimitUnsetCond / accountQuotaMonthlyLimitUnsetCond
// 在库中未设置日/周/月上限时为真：键不存在、值为 JSON null 或不大于 0 的数字。
// 其他取值一律为假，交给包含该维度的语句处理。四个条件都只使用 ->、jsonb_typeof 与 jsonb 比较，对任何行求值都不会报错。
const (
	accountQuotaExtraIsObjectCond   = `jsonb_typeof(extra) = 'object'`
	accountQuotaDailyLimitUnsetCond = `(extra->'quota_daily_limit' IS NULL
			OR jsonb_typeof(extra->'quota_daily_limit') = 'null'
			OR (jsonb_typeof(extra->'quota_daily_limit') = 'number' AND extra->'quota_daily_limit' <= '0'::jsonb))`
	accountQuotaWeeklyLimitUnsetCond = `(extra->'quota_weekly_limit' IS NULL
			OR jsonb_typeof(extra->'quota_weekly_limit') = 'null'
			OR (jsonb_typeof(extra->'quota_weekly_limit') = 'number' AND extra->'quota_weekly_limit' <= '0'::jsonb))`
	accountQuotaMonthlyLimitUnsetCond = `(extra->'quota_monthly_limit' IS NULL
			OR jsonb_typeof(extra->'quota_monthly_limit') = 'null'
			OR (jsonb_typeof(extra->'quota_monthly_limit') = 'number' AND extra->'quota_monthly_limit' <= '0'::jsonb))`
)

const accountQuotaIncrementReturning = `
		RETURNING
			COALESCE((extra->>'quota_used')::numeric, 0),
			COALESCE((extra->>'quota_limit')::numeric, 0),
			COALESCE((extra->>'quota_daily_used')::numeric, 0),
			COALESCE((extra->>'quota_daily_limit')::numeric, 0),
			COALESCE((extra->>'quota_weekly_used')::numeric, 0),
			COALESCE((extra->>'quota_weekly_limit')::numeric, 0),
			COALESCE((extra->>'quota_monthly_used')::numeric, 0),
			COALESCE((extra->>'quota_monthly_limit')::numeric, 0)`

// accountQuotaIncrementSQLs 按 accountQuotaIncrementSQLIndex 存放账号配额累加语句。省略日/周/月维度的语句
// 在 WHERE 中附加 accountQuotaExtraIsObjectCond 与被省略维度的未设置条件，条件不成立时命中 0 行；
// 同时包含日、周、月维度的语句不附加这些条件，对任何账号配置都给出完整的累加结果。
var accountQuotaIncrementSQLs = buildAccountQuotaIncrementSQLs()

func accountQuotaIncrementSQLIndex(daily, weekly, monthly bool) int {
	index := 0
	if daily {
		index |= 1
	}
	if weekly {
		index |= 2
	}
	if monthly {
		index |= 4
	}
	return index
}

func buildAccountQuotaIncrementSQLs() [8]string {
	var sqls [8]string
	for _, daily := range []bool{false, true} {
		for _, weekly := range []bool{false, true} {
			for _, monthly := range []bool{false, true} {
				set := accountQuotaTotalIncrementExpr
				where := "id = $2 AND deleted_at IS NULL"
				if !daily || !weekly || !monthly {
					where += "\n\t\t\tAND " + accountQuotaExtraIsObjectCond
				}
				if daily {
					set += accountQuotaDailyIncrementExpr
				} else {
					where += "\n\t\t\tAND " + accountQuotaDailyLimitUnsetCond
				}
				if weekly {
					set += accountQuotaWeeklyIncrementExpr
				} else {
					where += "\n\t\t\tAND " + accountQuotaWeeklyLimitUnsetCond
				}
				if monthly {
					set += accountQuotaMonthlyIncrementExpr
				} else {
					where += "\n\t\t\tAND " + accountQuotaMonthlyLimitUnsetCond
				}
				sqls[accountQuotaIncrementSQLIndex(daily, weekly, monthly)] = "UPDATE accounts SET extra = (\n\t\t\t" + set +
					"\n\t\t), updated_at = NOW()\n\t\tWHERE " + where + accountQuotaIncrementReturning
			}
		}
	}
	return sqls
}

// incrementUsageBillingAccountQuota 累加账号配额并返回累加后的状态。hasDaily/hasWeekly/hasMonthly 是调用方所见的
// 账号日/周/月上限设置，只决定先执行哪条语句；该语句的附加条件不成立而命中 0 行时，再执行包含所有维度的语句。
func incrementUsageBillingAccountQuota(ctx context.Context, tx *sql.Tx, accountID int64, amount float64, hasDaily, hasWeekly, hasMonthly bool) (*service.AccountQuotaState, error) {
	index := accountQuotaIncrementSQLIndex(hasDaily, hasWeekly, hasMonthly)
	fullIndex := accountQuotaIncrementSQLIndex(true, true, true)
	state, err := execAccountQuotaIncrement(ctx, tx, accountQuotaIncrementSQLs[index], accountID, amount)
	if err != nil {
		return nil, err
	}
	if state == nil && index != fullIndex {
		state, err = execAccountQuotaIncrement(ctx, tx, accountQuotaIncrementSQLs[fullIndex], accountID, amount)
		if err != nil {
			return nil, err
		}
	}
	if state == nil {
		return nil, service.ErrAccountNotFound
	}
	// 任意维度额度在本次递增中从"未超"跨越到"已超"时，必须刷新调度快照，
	// 否则 Redis 中缓存的 Account 仍显示旧的 used 值，后续请求会继续选中本账号，
	// 最终观察到 daily_used / weekly_used / monthly_used 大幅超过配置的 limit。
	// 对于周期额度，即使本次触发了周期重置（pre=0、post=amount），
	// 判定式 (post-amount) < limit 同样成立，逻辑与总额度保持一致。
	crossedTotal := state.TotalLimit > 0 && state.TotalUsed >= state.TotalLimit && (state.TotalUsed-amount) < state.TotalLimit
	crossedDaily := state.DailyLimit > 0 && state.DailyUsed >= state.DailyLimit && (state.DailyUsed-amount) < state.DailyLimit
	crossedWeekly := state.WeeklyLimit > 0 && state.WeeklyUsed >= state.WeeklyLimit && (state.WeeklyUsed-amount) < state.WeeklyLimit
	crossedMonthly := state.MonthlyLimit > 0 && state.MonthlyUsed >= state.MonthlyLimit && (state.MonthlyUsed-amount) < state.MonthlyLimit
	if crossedTotal || crossedDaily || crossedWeekly || crossedMonthly {
		if err := enqueueSchedulerOutbox(ctx, tx, service.SchedulerOutboxEventAccountChanged, &accountID, nil, nil); err != nil {
			logger.LegacyPrintf("repository.usage_billing", "[SchedulerOutbox] enqueue quota exceeded failed: account=%d err=%v", accountID, err)
			return nil, err
		}
	}
	return state, nil
}

// execAccountQuotaIncrement 执行一条账号配额累加语句，未命中任何行时返回 nil 状态。
func execAccountQuotaIncrement(ctx context.Context, tx *sql.Tx, query string, accountID int64, amount float64) (*service.AccountQuotaState, error) {
	rows, err := tx.QueryContext(ctx, query, amount, accountID)
	if err != nil {
		return nil, err
	}

	var state *service.AccountQuotaState
	if rows.Next() {
		state = &service.AccountQuotaState{}
		if err := rows.Scan(
			&state.TotalUsed, &state.TotalLimit,
			&state.DailyUsed, &state.DailyLimit,
			&state.WeeklyUsed, &state.WeeklyLimit,
			&state.MonthlyUsed, &state.MonthlyLimit,
		); err != nil {
			_ = rows.Close()
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	// 必须在执行下一条 SQL 前显式关闭 rows：pq 驱动在同一连接上
	// 不允许前一条查询的结果集未耗尽时启动新查询，否则会返回
	// "unexpected Parse response" 错误。
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return state, nil
}

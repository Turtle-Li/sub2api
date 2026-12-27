package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

var _ service.UserFrozenHoldRepository = (*userRepository)(nil)

// stuckPendingVideoGrace protects in-flight video jobs from premature manual release.
const (
	stuckPendingVideoGrace    = 30 * time.Minute
	stuckCLITeamSyncHoldGrace = 10 * time.Minute
)

type frozenVideoTableSpec struct {
	source         string
	table          string
	readOnly       bool
	hasReviewCol   bool
	hasStudioReqID bool
	alertJobColumn string
}

var frozenVideoTables = []frozenVideoTableSpec{
	{source: service.FrozenHoldSourceCCVideo, table: "cc_video_jobs", alertJobColumn: "cc_video_job_id", hasReviewCol: true, hasStudioReqID: true},
	{source: service.FrozenHoldSourceGoodPutVideo, table: "goodput_video_jobs", hasReviewCol: true, hasStudioReqID: true, alertJobColumn: "goodput_video_job_id"},
	{source: service.FrozenHoldSourceWorkBuddyVideo, table: "workbuddy_video_jobs", hasReviewCol: true, hasStudioReqID: true, alertJobColumn: "workbuddy_video_job_id"},
	{source: service.FrozenHoldSourceHiAPIVideo, table: "hiapi_video_jobs", alertJobColumn: "hiapi_video_job_id", hasReviewCol: false, hasStudioReqID: false},
	{source: service.FrozenHoldSourceMuseVideo, table: "muse_studio_video_jobs", alertJobColumn: "muse_video_job_id", hasReviewCol: false, hasStudioReqID: true},
	// Team video: holds are mirrored in cli_team_budget_holds. Count them
	// once here by billing owner, leaving the sync query limited to TTS/voice.
	{source: digitalHumanVideoTable, table: digitalHumanVideoTable, readOnly: true, hasReviewCol: true, hasStudioReqID: true},
}

func frozenVideoSpecBySource(source string) (frozenVideoTableSpec, bool) {
	for _, spec := range frozenVideoTables {
		if spec.source == source && !spec.readOnly {
			return spec, true
		}
	}
	return frozenVideoTableSpec{}, false
}

func isUndefinedTableErr(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "42P01"
}

func quantizeFrozenMoney(d decimal.Decimal) float64 {
	return d.Round(8).InexactFloat64()
}

func (r *userRepository) GetUserFrozenHolds(ctx context.Context, userID int64) (*service.UserFrozenHoldsReport, error) {
	if r == nil || r.sql == nil {
		return nil, service.ErrFrozenHoldUnsupported
	}
	userRows, err := r.sql.QueryContext(ctx, `
		SELECT COALESCE(balance, 0)::text,
		       COALESCE(frozen_balance, 0)::text,
		       COALESCE(wallet_frozen_paid, 0)::text
		FROM users
		WHERE id = $1 AND deleted_at IS NULL
	`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = userRows.Close() }()
	if !userRows.Next() {
		if rowErr := userRows.Err(); rowErr != nil {
			return nil, rowErr
		}
		return nil, service.ErrUserNotFound
	}
	var balanceStr, frozenStr, walletFrozenPaidStr string
	if err := userRows.Scan(&balanceStr, &frozenStr, &walletFrozenPaidStr); err != nil {
		return nil, err
	}
	if err := userRows.Err(); err != nil {
		return nil, err
	}

	balanceDec, err := decimal.NewFromString(balanceStr)
	if err != nil {
		return nil, err
	}
	frozenDec, err := decimal.NewFromString(frozenStr)
	if err != nil {
		return nil, err
	}
	walletFrozenPaidDec, err := decimal.NewFromString(walletFrozenPaidStr)
	if err != nil {
		return nil, err
	}

	items := make([]service.FrozenHoldItem, 0)
	trackedNonRefund := decimal.Zero
	trackedTotal := decimal.Zero
	now := time.Now()

	// 1. Video ledgers
	for _, spec := range frozenVideoTables {
		vItems, vSum, qErr := queryVideoFrozenHolds(ctx, r.sql, spec, userID, now)
		if qErr != nil {
			if isUndefinedTableErr(qErr) {
				continue
			}
			return nil, qErr
		}
		items = append(items, vItems...)
		trackedNonRefund = trackedNonRefund.Add(vSum)
		trackedTotal = trackedTotal.Add(vSum)
	}

	// 2. Batch image jobs (read-only diagnostic; managed by batch lifecycle & recovery worker)
	if biItems, biSum, qErr := queryBatchImageFrozenHolds(ctx, r.sql, userID); qErr == nil {
		items = append(items, biItems...)
		trackedNonRefund = trackedNonRefund.Add(biSum)
		trackedTotal = trackedTotal.Add(biSum)
	} else if !isUndefinedTableErr(qErr) {
		return nil, qErr
	}

	// 3. Canvas BGM jobs
	if bgmItems, bgmSum, qErr := queryCanvasBGMFrozenHolds(ctx, r.sql, userID, now); qErr == nil {
		items = append(items, bgmItems...)
		trackedNonRefund = trackedNonRefund.Add(bgmSum)
		trackedTotal = trackedTotal.Add(bgmSum)
	} else if !isUndefinedTableErr(qErr) {
		return nil, qErr
	}

	// 3b. Synchronous CLI team holds (TTS / voice enrollment) — keeps display aggregation
	// 100% consistent with computeOrphanFrozenInTx and exposes stuck sync holds for reconciliation.
	if syncItems, syncSum, qErr := queryCLITeamSyncFrozenHoldItems(ctx, r.sql, userID, now); qErr == nil {
		items = append(items, syncItems...)
		trackedNonRefund = trackedNonRefund.Add(syncSum)
		trackedTotal = trackedTotal.Add(syncSum)
	} else if !isUndefinedTableErr(qErr) {
		return nil, qErr
	}

	// 4. Payment refund reservations (read-only protected)
	refundReserved := decimal.Zero
	if refItems, refSum, qErr := queryPaymentRefundFrozenHolds(ctx, r.sql, userID); qErr == nil {
		items = append(items, refItems...)
		refundReserved = refSum
		trackedTotal = trackedTotal.Add(refSum)
	} else if !isUndefinedTableErr(qErr) {
		return nil, qErr
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})

	protectedRefund := walletFrozenPaidDec
	if refundReserved.GreaterThan(protectedRefund) {
		protectedRefund = refundReserved
	}
	orphanDec := frozenDec.Sub(protectedRefund).Sub(trackedNonRefund)
	if orphanDec.LessThanOrEqual(decimal.NewFromFloat(1e-8)) {
		orphanDec = decimal.Zero
	}

	return &service.UserFrozenHoldsReport{
		UserID:              userID,
		Balance:             quantizeFrozenMoney(balanceDec),
		FrozenBalance:       quantizeFrozenMoney(frozenDec),
		WalletFrozenPaid:    quantizeFrozenMoney(walletFrozenPaidDec),
		TrackedHoldTotal:    quantizeFrozenMoney(trackedTotal),
		OrphanFrozenBalance: quantizeFrozenMoney(orphanDec),
		Items:               items,
	}, nil
}

func queryVideoFrozenHolds(ctx context.Context, exec interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}, spec frozenVideoTableSpec, userID int64, now time.Time) ([]service.FrozenHoldItem, decimal.Decimal, error) {
	reviewExpr := "''"
	if spec.hasReviewCol {
		reviewExpr = "COALESCE(review_reason, '')"
	}
	diagnostics := `'', '', 0, NULL::timestamptz, false`
	if spec.source == service.FrozenHoldSourceCCVideo {
		diagnostics = `delivery_phase,failure_code,archive_attempts,upstream_succeeded_at,(` + ccRequeueEligible + `)`
	}
	query := fmt.Sprintf(`
		SELECT id::text,
		       COALESCE(public_id, ''),
		       COALESCE(native_id, ''),
		       COALESCE(model, ''),
		       state,
		       %s,
		       hold_amount::text,
		       COALESCE(currency, ''),
		       created_at, %s
		FROM %s
		WHERE COALESCE(billing_user_id, user_id) = $1 AND state IN ('submitting', 'pending', 'review')
		ORDER BY created_at DESC
	`, reviewExpr, diagnostics, spec.table)

	rows, err := exec.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, decimal.Zero, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.FrozenHoldItem, 0)
	total := decimal.Zero
	for rows.Next() {
		var item service.FrozenHoldItem
		var holdStr string
		if err := rows.Scan(
			&item.RecordID,
			&item.PublicID,
			&item.NativeID,
			&item.Model,
			&item.State,
			&item.ReviewReason,
			&holdStr,
			&item.Currency,
			&item.CreatedAt, &item.DeliveryPhase, &item.FailureCode, &item.ArchiveAttempts, &item.UpstreamSucceededAt, &item.AllowRetryArchive,
		); err != nil {
			return nil, decimal.Zero, err
		}
		amt, err := decimal.NewFromString(holdStr)
		if err != nil {
			return nil, decimal.Zero, err
		}
		item.Source = spec.source
		item.HoldAmount = quantizeFrozenMoney(amt)
		if spec.readOnly {
			item.BlockReason = "数字人任务由专用对账流程处理，禁止手动解冻"
		} else if item.State == "review" || now.Sub(item.CreatedAt) >= stuckPendingVideoGrace {
			item.Releasable = true
		} else {
			item.Releasable = false
			item.BlockReason = "任务仍在 30 分钟正常处理保护窗口内"
		}
		if item.UpstreamSucceededAt != nil {
			item.Releasable = false
			item.BlockReason = "上游成本已发生，禁止普通退款；请先重试归档"
		}
		items = append(items, item)
		total = total.Add(amt)
	}
	return items, total, rows.Err()
}

func queryBatchImageFrozenHolds(ctx context.Context, exec interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}, userID int64) ([]service.FrozenHoldItem, decimal.Decimal, error) {
	rows, err := exec.QueryContext(ctx, `
		SELECT batch_id,
		       COALESCE(model, ''),
		       status,
		       COALESCE(hold_amount, 0)::text,
		       COALESCE(currency, ''),
		       created_at
		FROM batch_image_jobs
		WHERE COALESCE(billing_user_id, user_id) = $1
		  AND status NOT IN ('completed', 'failed', 'cancelled', 'output_deleted')
		  AND COALESCE(hold_amount, 0) > 0
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, decimal.Zero, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.FrozenHoldItem, 0)
	total := decimal.Zero
	for rows.Next() {
		var item service.FrozenHoldItem
		var holdStr string
		if err := rows.Scan(&item.RecordID, &item.Model, &item.State, &holdStr, &item.Currency, &item.CreatedAt); err != nil {
			return nil, decimal.Zero, err
		}
		amt, err := decimal.NewFromString(holdStr)
		if err != nil {
			return nil, decimal.Zero, err
		}
		item.Source = service.FrozenHoldSourceBatchImage
		item.PublicID = item.RecordID
		item.HoldAmount = quantizeFrozenMoney(amt)
		item.Releasable = false
		item.BlockReason = "批量生图任务由批处理状态机与自动回收器管理，请在任务列表取消或等待结算"
		items = append(items, item)
		total = total.Add(amt)
	}
	return items, total, rows.Err()
}

func queryCanvasBGMFrozenHolds(ctx context.Context, exec interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}, userID int64, now time.Time) ([]service.FrozenHoldItem, decimal.Decimal, error) {
	rows, err := exec.QueryContext(ctx, `
		SELECT asset_id::text,
		       request_id,
		       state,
		       hold_amount::text,
		       COALESCE(currency, ''),
		       created_at,
		       deadline_at
		FROM canvas_bgm_jobs
		WHERE COALESCE(billing_user_id, user_id) = $1
		  AND state IN ('submitting', 'processing', 'unknown')
		  AND hold_amount > 0
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, decimal.Zero, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.FrozenHoldItem, 0)
	total := decimal.Zero
	for rows.Next() {
		var item service.FrozenHoldItem
		var holdStr string
		var deadline time.Time
		if err := rows.Scan(&item.RecordID, &item.PublicID, &item.State, &holdStr, &item.Currency, &item.CreatedAt, &deadline); err != nil {
			return nil, decimal.Zero, err
		}
		amt, err := decimal.NewFromString(holdStr)
		if err != nil {
			return nil, decimal.Zero, err
		}
		item.Source = service.FrozenHoldSourceCanvasBGM
		item.Model = "canvas-bgm"
		item.HoldAmount = quantizeFrozenMoney(amt)
		if !deadline.After(now) {
			item.Releasable = true
		} else {
			item.Releasable = false
			item.BlockReason = "BGM 任务尚未到达截止超时时间"
		}
		items = append(items, item)
		total = total.Add(amt)
	}
	return items, total, rows.Err()
}

func queryPaymentRefundFrozenHolds(ctx context.Context, exec interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}, userID int64) ([]service.FrozenHoldItem, decimal.Decimal, error) {
	rows, err := exec.QueryContext(ctx, `
		SELECT f.payment_order_id::text,
		       COALESCE(o.out_trade_no, f.payment_order_id::text),
		       (COALESCE(f.reserved_paid_amount, 0) + COALESCE(f.reserved_gift_amount, 0))::text,
		       f.updated_at
		FROM payment_wallet_fundings f
		JOIN payment_orders o ON o.id = f.payment_order_id
		WHERE o.user_id = $1
		  AND (COALESCE(f.reserved_paid_amount, 0) + COALESCE(f.reserved_gift_amount, 0)) > 0
		ORDER BY f.updated_at DESC
	`, userID)
	if err != nil {
		return nil, decimal.Zero, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.FrozenHoldItem, 0)
	total := decimal.Zero
	for rows.Next() {
		var item service.FrozenHoldItem
		var holdStr string
		if err := rows.Scan(&item.RecordID, &item.PublicID, &holdStr, &item.CreatedAt); err != nil {
			return nil, decimal.Zero, err
		}
		amt, err := decimal.NewFromString(holdStr)
		if err != nil {
			return nil, decimal.Zero, err
		}
		item.Source = service.FrozenHoldSourceRefundFunding
		item.State = "refund_reserved"
		item.HoldAmount = quantizeFrozenMoney(amt)
		item.Releasable = false
		item.BlockReason = "支付退款预占资金受退款会计保护，请通过订单退款审核流程处理"
		items = append(items, item)
		total = total.Add(amt)
	}
	return items, total, rows.Err()
}

func (r *userRepository) ReleaseUserFrozenHold(ctx context.Context, userID int64, input service.ReleaseFrozenHoldInput) (*service.ReleaseFrozenHoldResult, error) {
	if r == nil || r.sql == nil {
		return nil, service.ErrFrozenHoldUnsupported
	}
	db, ok := r.sql.(*sql.DB)
	if !ok || db == nil {
		return nil, service.ErrFrozenHoldUnsupported
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if input.Source == service.FrozenHoldSourceCCVideo && input.Action == service.FrozenHoldActionConfirmCaptured {
		return captureCCFrozenHold(ctx, db, tx, userID, input)
	}
	var tr frozenHoldTransitionMeta
	var recordID, refType string
	var isTeamPrincipal bool

	// Lock order MUST match automatic media settlement to prevent circular deadlocks:
	//   - Specific video/BGM hold: media job row -> cli_team_budget_holds -> users -> team_budget_counters
	//   - Orphan residual only: users -> read-only aggregate scans (no FOR UPDATE on jobs) -> users
	switch input.Source {
	case service.FrozenHoldSourceOrphanResidual:
		var balanceStr, frozenStr, walletFrozenPaidStr string
		err = tx.QueryRowContext(ctx, `
			SELECT COALESCE(u.balance, 0)::text,
			       COALESCE(u.frozen_balance, 0)::text,
			       COALESCE(u.wallet_frozen_paid, 0)::text,
			       EXISTS(SELECT 1 FROM team_principals tp WHERE tp.user_id = u.id)
			FROM users u
			WHERE u.id = $1 AND u.deleted_at IS NULL
			FOR UPDATE OF u
		`, userID).Scan(&balanceStr, &frozenStr, &walletFrozenPaidStr, &isTeamPrincipal)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrUserNotFound
		}
		if err != nil {
			return nil, err
		}
		frozenDec, parseErr := decimal.NewFromString(frozenStr)
		if parseErr != nil {
			return nil, parseErr
		}
		walletFrozenPaidDec, parseErr := decimal.NewFromString(walletFrozenPaidStr)
		if parseErr != nil {
			return nil, parseErr
		}
		orphan, calcErr := computeOrphanFrozenInTx(ctx, tx, userID, frozenDec, walletFrozenPaidDec)
		if calcErr != nil {
			return nil, calcErr
		}
		if orphan.LessThanOrEqual(decimal.NewFromFloat(1e-8)) {
			return nil, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_NO_ORPHAN", "当前不存在可释放的历史残留差额（全部冻结金额均有对应任务或退款保护）")
		}
		tr.amount = orphan
		recordID = ""

	case service.FrozenHoldSourceCanvasBGM:
		res, bgmErr := transitionCanvasBGMInTx(ctx, tx, userID, input)
		if bgmErr != nil {
			return nil, bgmErr
		}
		recordID = res.canonicalID
		if recordID == "" {
			recordID = input.RecordID
		}
		tr, refType = res, "cli_bgm"

	case service.FrozenHoldSourceCLITeamSync:
		res, syncErr := releaseCLITeamSyncHoldInTx(ctx, tx, userID, input)
		if syncErr != nil {
			return nil, syncErr
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return res, nil

	default:
		spec, ok := frozenVideoSpecBySource(input.Source)
		if !ok {
			return nil, service.ErrFrozenHoldInvalid
		}
		res, vidErr := transitionVideoHoldInTx(ctx, tx, spec, userID, input)
		if vidErr != nil {
			return nil, vidErr
		}
		recordID = res.canonicalID
		if recordID == "" {
			recordID = input.RecordID
		}
		tr, refType = res, "cli_video"
	}

	releaseAmount := tr.amount
	var newBalFloat, newFrozenFloat float64
	if tr.isTeam {
		// Team principal wallet semantics: frozen_balance is a subset of balance.
		// Release only decrements frozen_balance (and marks cli_team_budget_holds released);
		// ConfirmCaptured decrements both balance and frozen_balance and records counters/ledger.
		if input.Action == service.FrozenHoldActionConfirmCaptured {
			newBalFloat, newFrozenFloat, err = cliTeamCaptureHoldWithMetaTx(
				ctx, tx, tr.teamID, userID, tr.actorUserID, tr.holdRef,
				releaseAmount.InexactFloat64(), releaseAmount.InexactFloat64(),
				refType, recordID, &tr.attribution,
			)
		} else {
			newBalFloat, newFrozenFloat, err = cliTeamReleaseHoldTx(
				ctx, tx, tr.teamID, userID, tr.actorUserID, tr.holdRef, releaseAmount.InexactFloat64(),
			)
		}
		if err != nil {
			return nil, err
		}
	} else {
		if input.Source != service.FrozenHoldSourceOrphanResidual {
			err = tx.QueryRowContext(ctx, `
				SELECT EXISTS(SELECT 1 FROM team_principals tp WHERE tp.user_id = u.id)
				FROM users u
				WHERE u.id = $1 AND u.deleted_at IS NULL
				FOR UPDATE OF u
			`, userID).Scan(&isTeamPrincipal)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, service.ErrUserNotFound
			}
			if err != nil {
				return nil, err
			}
		}
		refundToBalance := decimal.Zero
		if input.Action == service.FrozenHoldActionReleaseToBalance && !isTeamPrincipal {
			refundToBalance = releaseAmount
		}
		// Team principal orphan release only lowers frozen_balance (never inflates gross balance).
		var newBalanceStr, newFrozenStr string
		err = tx.QueryRowContext(ctx, `
		UPDATE users
		SET balance = balance + $2::numeric,
		    frozen_balance = COALESCE(frozen_balance, 0) - $3::numeric,
		    updated_at = NOW()
		WHERE id = $1
		  AND deleted_at IS NULL
		  AND COALESCE(frozen_balance, 0) >= $3::numeric
		RETURNING COALESCE(balance, 0)::text, COALESCE(frozen_balance, 0)::text
	`, userID, refundToBalance.String(), releaseAmount.String()).Scan(&newBalanceStr, &newFrozenStr)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, infraerrors.New(http.StatusConflict, "FROZEN_BALANCE_INSUFFICIENT", "用户冻结余额不足，无法完成释放")
		}
		if err != nil {
			return nil, err
		}
		newBalDec, parseErr := decimal.NewFromString(newBalanceStr)
		if parseErr != nil {
			return nil, parseErr
		}
		newFrozenDec, parseErr := decimal.NewFromString(newFrozenStr)
		if parseErr != nil {
			return nil, parseErr
		}
		newBalFloat = quantizeFrozenMoney(newBalDec)
		newFrozenFloat = quantizeFrozenMoney(newFrozenDec)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &service.ReleaseFrozenHoldResult{
		UserID:        userID,
		Source:        input.Source,
		RecordID:      recordID,
		Action:        input.Action,
		Amount:        quantizeFrozenMoney(releaseAmount),
		Balance:       newBalFloat,
		FrozenBalance: newFrozenFloat,
	}, nil
}

type frozenHoldTransitionMeta struct {
	attribution cliTeamAttributionMeta
	canonicalID string
	amount      decimal.Decimal
	actorUserID int64
	teamID      int64
	isTeam      bool
	holdRef     string
}

func transitionVideoHoldInTx(ctx context.Context, tx *sql.Tx, spec frozenVideoTableSpec, billingUserID int64, input service.ReleaseFrozenHoldInput) (frozenHoldTransitionMeta, error) {
	studioExpr := "''"
	if spec.hasStudioReqID {
		studioExpr = "COALESCE(studio_request_id::text, '')"
	}
	query := fmt.Sprintf(`
		SELECT id::text,
		       state,
		       COALESCE(public_id, ''),
		       COALESCE(native_id, ''),
		       hold_amount::text,
		       COALESCE(currency, ''),
		       api_key_id,
		       group_id,
		       COALESCE(model, ''),
		       %s,
		       created_at,
		       user_id,
		       COALESCE(team_id, 0)
		FROM %s
		WHERE id = $1::uuid AND COALESCE(billing_user_id, user_id) = $2
		FOR UPDATE
	`, studioExpr, spec.table)

	var canonicalID, state, publicID, nativeID, holdStr, currency, model, studioReqID string
	var apiKeyID, groupID, actorUID, teamID int64
	var createdAt time.Time
	err := tx.QueryRowContext(ctx, query, input.RecordID, billingUserID).Scan(
		&canonicalID, &state, &publicID, &nativeID, &holdStr, &currency, &apiKeyID, &groupID, &model, &studioReqID, &createdAt, &actorUID, &teamID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return frozenHoldTransitionMeta{}, service.ErrFrozenHoldNotFound
	}
	if err != nil {
		return frozenHoldTransitionMeta{}, err
	}

	if state != "review" && state != "submitting" && state != "pending" {
		return frozenHoldTransitionMeta{}, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_ALREADY_SETTLED", fmt.Sprintf("任务当前状态为 %s，已结算无需重复释放", state))
	}
	if state != "review" && time.Since(createdAt) < stuckPendingVideoGrace {
		return frozenHoldTransitionMeta{}, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_STILL_ACTIVE", "任务仍在 30 分钟正常处理保护窗口内，暂不允许手动释放")
	}

	targetState := "failed"
	if input.Action == service.FrozenHoldActionConfirmCaptured {
		if nativeID == "" {
			return frozenHoldTransitionMeta{}, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_NO_NATIVE_RECEIPT", "该任务缺少上游回执（native_id 为空），无法确认已消费，仅允许释放退回余额")
		}
		if spec.table == "cc_video_jobs" {
			return frozenHoldTransitionMeta{}, service.ErrFrozenHoldConflict
		}
		targetState = "completed"
	}

	holdDec, err := decimal.NewFromString(holdStr)
	if err != nil || holdDec.LessThanOrEqual(decimal.Zero) {
		return frozenHoldTransitionMeta{}, service.ErrFrozenHoldConflict
	}

	updateSQL := fmt.Sprintf(`UPDATE %s SET state = $2 WHERE id = $1::uuid AND COALESCE(billing_user_id, user_id) = $3 AND state = $4`, spec.table)
	args := []any{input.RecordID, targetState, billingUserID, state}
	if spec.table == "cc_video_jobs" {
		// A retry started just before the 30-minute cutoff can still be in
		// flight. Its one-shot POST lease must outlive the manual release gate.
		updateSQL = `UPDATE cc_video_jobs SET state = $2,retry_payload=NULL,archive_lease_token='',archive_lease_until=NULL,
 delivery_phase='delivery_failed',failure_code='admin_released',failure_message='管理员核实后已释放冻结金额'
 WHERE id=$1::uuid AND COALESCE(billing_user_id,user_id)=$3 AND state=$4 AND archived_at IS NULL
 AND NOT (state='submitting' AND overload_retry_count>0 AND review_reason='' AND next_poll_at>clock_timestamp())
 AND (archive_lease_until IS NULL OR archive_lease_until<=clock_timestamp())
 AND ((upstream_succeeded_at IS NULL AND delivery_phase='') OR
      (upstream_succeeded_at IS NOT NULL AND state='review' AND review_reason='archive_stalled'
       AND delivery_phase='delivery_failed' AND $5::boolean))`
		args = append(args, input.Action == service.FrozenHoldActionReleaseToBalance && input.ConfirmUnrecoverable && strings.TrimSpace(input.Reason) != "")
	}
	res, err := tx.ExecContext(ctx, updateSQL, args...)
	if err != nil {
		return frozenHoldTransitionMeta{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return frozenHoldTransitionMeta{}, service.ErrFrozenHoldConflict
	}

	// Sync studio display snapshot if this was a Web Studio wallet task (owned by actorUID).
	if apiKeyID == service.VideoStudioWalletSlot && studioReqID != "" {
		if targetState == "completed" {
			_, err = tx.ExecContext(ctx, `
				UPDATE video_studio_jobs
				SET state = 'completed',
				    billing_review = false,
				    charged_amount = $4::numeric,
				    charged_currency = NULLIF($5, '')
				WHERE user_id = $1 AND id = $2::uuid AND group_id = $3 AND api_key_id = 0 AND model = $6
			`, actorUID, studioReqID, groupID, holdDec.String(), currency, model)
		} else {
			_, err = tx.ExecContext(ctx, `
				UPDATE video_studio_jobs
				SET state = 'failed',
				    billing_review = false,
				    charged_amount = NULL,
				    charged_currency = NULL
				WHERE user_id = $1 AND id = $2::uuid AND group_id = $3 AND api_key_id = 0 AND model = $4
			`, actorUID, studioReqID, groupID, model)
		}
		if err != nil && !isUndefinedTableErr(err) {
			return frozenHoldTransitionMeta{}, err
		}
	}

	// Resolve any firing ops alert associated with this video job
	if spec.alertJobColumn != "" {
		alertSQL := fmt.Sprintf(`UPDATE ops_alert_events SET status = 'resolved', resolved_at = NOW() WHERE %s = $1::uuid AND status = 'firing'`, spec.alertJobColumn)
		if _, alertErr := tx.ExecContext(ctx, alertSQL, input.RecordID); alertErr != nil && !isUndefinedTableErr(alertErr) {
			return frozenHoldTransitionMeta{}, alertErr
		}
	}

	_ = publicID
	if canonicalID == "" {
		canonicalID = input.RecordID
	}
	return frozenHoldTransitionMeta{
		canonicalID: canonicalID,
		amount:      holdDec,
		actorUserID: actorUID,
		teamID:      teamID,
		isTeam:      teamID > 0 && billingUserID != actorUID,
		holdRef:     fmt.Sprintf("video:%s:%s", spec.table, canonicalID),
		attribution: cliTeamAttributionMeta{GroupID: &groupID, Model: model, BillingMode: "video"},
	}, nil
}

func transitionCanvasBGMInTx(ctx context.Context, tx *sql.Tx, billingUserID int64, input service.ReleaseFrozenHoldInput) (frozenHoldTransitionMeta, error) {
	var canonicalID, state, holdStr, model string
	var deadline time.Time
	var actorUID, teamID, groupID int64
	err := tx.QueryRowContext(ctx, `
		SELECT j.asset_id::text, j.state, j.hold_amount::text, j.deadline_at, j.user_id, COALESCE(j.team_id, 0),
		       j.group_id, COALESCE(a.model, '')
		FROM canvas_bgm_jobs j LEFT JOIN canvas_audio_assets a ON a.id = j.asset_id AND a.user_id = j.user_id
		WHERE j.asset_id = $1::uuid AND COALESCE(j.billing_user_id, j.user_id) = $2
		FOR UPDATE OF j
	`, input.RecordID, billingUserID).Scan(&canonicalID, &state, &holdStr, &deadline, &actorUID, &teamID, &groupID, &model)
	if errors.Is(err, sql.ErrNoRows) {
		return frozenHoldTransitionMeta{}, service.ErrFrozenHoldNotFound
	}
	if err != nil {
		return frozenHoldTransitionMeta{}, err
	}
	if state != "submitting" && state != "processing" && state != "unknown" {
		return frozenHoldTransitionMeta{}, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_ALREADY_SETTLED", fmt.Sprintf("BGM 任务状态为 %s，已结算无需重复释放", state))
	}
	if deadline.After(time.Now()) {
		return frozenHoldTransitionMeta{}, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_STILL_ACTIVE", "BGM 任务尚未超过截止时间，暂不允许手动释放")
	}

	holdDec, err := decimal.NewFromString(holdStr)
	if err != nil || holdDec.LessThanOrEqual(decimal.Zero) {
		return frozenHoldTransitionMeta{}, service.ErrFrozenHoldConflict
	}

	targetState := "failed"
	actualAmount := "0"
	if input.Action == service.FrozenHoldActionConfirmCaptured {
		targetState = "completed"
		actualAmount = holdDec.String()
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE canvas_bgm_jobs
		SET state = $3, actual_amount = $4::numeric, poll_token = NULL, updated_at = NOW()
		WHERE asset_id = $1::uuid AND COALESCE(billing_user_id, user_id) = $2 AND state = $5
	`, input.RecordID, billingUserID, targetState, actualAmount, state)
	if err != nil {
		return frozenHoldTransitionMeta{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return frozenHoldTransitionMeta{}, service.ErrFrozenHoldConflict
	}

	if targetState == "failed" {
		if _, err := tx.ExecContext(ctx, `
			UPDATE canvas_audio_assets
			SET status = 'failed',
			    error_message = COALESCE(NULLIF(error_message, ''), '管理员已手动释放超时冻结余额'),
			    updated_at = NOW()
			WHERE id = $1::uuid AND user_id = $2 AND status = 'processing'
		`, input.RecordID, actorUID); err != nil && !isUndefinedTableErr(err) {
			return frozenHoldTransitionMeta{}, err
		}
	}

	if canonicalID == "" {
		canonicalID = input.RecordID
	}
	return frozenHoldTransitionMeta{
		canonicalID: canonicalID,
		amount:      holdDec,
		actorUserID: actorUID,
		teamID:      teamID,
		isTeam:      teamID > 0 && billingUserID != actorUID,
		holdRef:     "bgm:" + canonicalID,
		attribution: cliTeamAttributionMeta{GroupID: &groupID, Model: model, BillingMode: "bgm"},
	}, nil
}

func queryCLITeamSyncFrozenHoldItems(ctx context.Context, exec interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}, principalUserID int64, now time.Time) ([]service.FrozenHoldItem, decimal.Decimal, error) {
	rows, err := exec.QueryContext(ctx, `
		SELECT h.hold_ref,
		       h.held_amount::text,
		       h.created_at,
		       (
		           EXISTS(
		               SELECT 1 FROM usage_billing_dedup ud
		               WHERE ud.request_id = CASE
		                   WHEN h.hold_ref LIKE 'tts:%' THEN substring(h.hold_ref FROM 5)
		                   WHEN h.hold_ref LIKE 'voice:%' THEN substring(h.hold_ref FROM 7)
		                   ELSE ''
		               END
		                 AND (COALESCE(lv.api_key_id, 0) <= 0 OR ud.api_key_id = lv.api_key_id)
		           )
		           OR EXISTS(
		               SELECT 1 FROM usage_billing_dedup_archive uda
		               WHERE uda.request_id = CASE
		                   WHEN h.hold_ref LIKE 'tts:%' THEN substring(h.hold_ref FROM 5)
		                   WHEN h.hold_ref LIKE 'voice:%' THEN substring(h.hold_ref FROM 7)
		                   ELSE ''
		               END
		                 AND (COALESCE(lv.api_key_id, 0) <= 0 OR uda.api_key_id = lv.api_key_id)
		           )
		       ) AS billed,
		       COALESCE(lv.status, '') AS voice_status,
		       COALESCE((
		           SELECT ik.status FROM cli_idempotency_keys ik
		           WHERE h.hold_ref LIKE 'tts:%'
		             AND ik.user_id = h.member_user_id
		             AND ik.operation = 'audio:tts'
		             AND encode(sha256((ik.grant_id || ':' || ik.operation || ':' || ik.key_hash)::bytea), 'hex') = substring(h.hold_ref FROM 5)
		           ORDER BY ik.updated_at DESC LIMIT 1
		       ), '') AS tts_idem_status,
		       COALESCE((
		           SELECT ik.status FROM cli_idempotency_keys ik
		           WHERE h.hold_ref LIKE 'voice:%'
		             AND ik.user_id = h.member_user_id
		             AND ik.operation = 'voice:enroll'
		             AND encode(sha256((ik.grant_id || ':' || ik.operation || ':' || ik.key_hash)::bytea), 'hex') = substring(h.hold_ref FROM 7)
		           ORDER BY ik.updated_at DESC LIMIT 1
		       ), '') AS voice_idem_status
		FROM cli_team_budget_holds h
		JOIN teams t ON t.id = h.team_id
		LEFT JOIN LATERAL (
		    SELECT v.status, COALESCE(v.api_key_id, 0) AS api_key_id
		    FROM user_custom_voices v
		    WHERE h.hold_ref LIKE 'voice:%'
		      AND v.enrollment_operation_id = substring(h.hold_ref FROM 7)
		    ORDER BY v.id DESC LIMIT 1
		) lv ON true
		WHERE t.principal_user_id = $1
		  AND h.status = 'held'
		  AND (h.hold_ref LIKE 'tts:%' OR h.hold_ref LIKE 'voice:%')
		ORDER BY h.created_at DESC
	`, principalUserID)
	if err != nil {
		return nil, decimal.Zero, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.FrozenHoldItem, 0)
	total := decimal.Zero
	for rows.Next() {
		var holdRef, amtStr, voiceStatus, ttsStatus, voiceIdemStatus string
		var createdAt time.Time
		var billed bool
		if err := rows.Scan(&holdRef, &amtStr, &createdAt, &billed, &voiceStatus, &ttsStatus, &voiceIdemStatus); err != nil {
			return nil, decimal.Zero, err
		}
		amt, err := decimal.NewFromString(amtStr)
		if err != nil {
			return nil, decimal.Zero, err
		}
		item := service.FrozenHoldItem{
			Source:     service.FrozenHoldSourceCLITeamSync,
			RecordID:   holdRef,
			HoldAmount: quantizeFrozenMoney(amt),
			CreatedAt:  createdAt,
		}
		isVoice := strings.HasPrefix(holdRef, "voice:")
		if isVoice {
			item.Model = "voice_enroll"
		} else {
			item.Model = "cli_tts"
		}
		age := now.Sub(createdAt)
		explicitVoiceFailed := voiceStatus == "failed" || voiceStatus == "disabled_locally" || (voiceStatus == "" && voiceIdemStatus == "failed")
		switch {
		case billed:
			item.State = "billed_hold_residual"
			item.ReviewReason = "账务已确认扣款但同步冻结残留，仅允许释放多余冻结（禁止重复扣款）"
			item.Releasable = true
			item.AllowConfirmCaptured = false
		case (!isVoice && ttsStatus == "failed") || (isVoice && explicitVoiceFailed):
			item.State = "failed_pending_release"
			item.ReviewReason = "调用已明确失败，仅允许释放冻结（禁止确认扣款）"
			item.Releasable = true
			item.AllowConfirmCaptured = false
		case (!isVoice && ttsStatus == "pending_reconcile") || (isVoice && voiceStatus == "pending_reconcile"):
			item.State = "pending_reconcile"
			if age >= stuckCLITeamSyncHoldGrace {
				item.ReviewReason = "上游结果待核实（无自动退款），请核对上游后选择确认扣款或释放冻结"
				item.Releasable = true
				item.AllowConfirmCaptured = true
			} else {
				item.Releasable = false
				item.AllowConfirmCaptured = false
				item.BlockReason = "任务处于正常结算/对账保护窗口（10 分钟内），暂不允许手动干预"
			}
		case age >= stuckCLITeamSyncHoldGrace:
			item.State = "stale_in_progress"
			item.ReviewReason = "同步任务超时未完结（疑似进程中断），请核对上游后选择确认扣款或释放冻结"
			item.Releasable = true
			item.AllowConfirmCaptured = true
		default:
			item.State = "in_progress"
			item.Releasable = false
			item.AllowConfirmCaptured = false
			item.BlockReason = "同步调用仍在 10 分钟处理保护窗口内，暂不允许手动释放"
		}
		items = append(items, item)
		total = total.Add(amt)
	}
	return items, total, rows.Err()
}

func releaseCLITeamSyncHoldInTx(
	ctx context.Context,
	tx *sql.Tx,
	principalUserID int64,
	input service.ReleaseFrozenHoldInput,
) (*service.ReleaseFrozenHoldResult, error) {
	holdRef := strings.TrimSpace(input.RecordID)
	isVoice := strings.HasPrefix(holdRef, "voice:")
	isTTS := strings.HasPrefix(holdRef, "tts:")
	if !isVoice && !isTTS {
		return nil, service.ErrFrozenHoldInvalid
	}
	op := strings.TrimPrefix(holdRef, "tts:")
	if isVoice {
		op = strings.TrimPrefix(holdRef, "voice:")
	}
	if op == "" {
		return nil, service.ErrFrozenHoldInvalid
	}

	// Step 1: Peek immutable routing keys (team_id, principal_user_id) only so we acquire locks
	// in canonical order: teams (if voice) -> user_custom_voices (if voice) -> cli_team_budget_holds (FOR UPDATE)
	// -> users -> team_budget_counters. All mutable state checks run AFTER acquiring row locks!
	var teamID, heldPrincipalUID int64
	err := tx.QueryRowContext(ctx, `
		SELECT h.team_id, t.principal_user_id
		FROM cli_team_budget_holds h
		JOIN teams t ON t.id = h.team_id
		WHERE h.hold_ref = $1
	`, holdRef).Scan(&teamID, &heldPrincipalUID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrFrozenHoldNotFound
	}
	if err != nil {
		return nil, err
	}
	if heldPrincipalUID != principalUserID {
		return nil, service.ErrFrozenHoldNotFound
	}

	// Step 2: Acquire canonical locks before reading/mutating any state.
	var teamActive bool
	var voiceRowID, voiceAPIKeyID int64
	var voicePublicID, voiceStatus, voiceUpstream string
	var voiceGrantID sql.NullInt64
	hasVoiceRow := false
	if isVoice {
		var tStatus string
		var tDeleted sql.NullTime
		if err := tx.QueryRowContext(ctx, `SELECT status, deleted_at FROM teams WHERE id = $1 FOR NO KEY UPDATE`, teamID).Scan(&tStatus, &tDeleted); err != nil {
			return nil, err
		}
		teamActive = tStatus == "active" && !tDeleted.Valid

		vErr := tx.QueryRowContext(ctx, `SELECT id, COALESCE(public_id, ''), status, COALESCE(upstream_voice_id, ''), team_voice_grant_id, COALESCE(api_key_id, 0)
			FROM user_custom_voices
			WHERE enrollment_operation_id = $1
			ORDER BY id DESC LIMIT 1
			FOR UPDATE`, op).Scan(&voiceRowID, &voicePublicID, &voiceStatus, &voiceUpstream, &voiceGrantID, &voiceAPIKeyID)
		if vErr == nil {
			hasVoiceRow = true
		} else if !errors.Is(vErr, sql.ErrNoRows) {
			return nil, vErr
		}
	}

	// Step 3: Lock the authoritative hold row BEFORE evaluating hold status, billing dedup, or grace window.
	var memberUID int64
	var holdStatus, heldStr string
	var createdAt time.Time
	err = tx.QueryRowContext(ctx, `
		SELECT h.member_user_id, h.status, h.held_amount::text, h.created_at
		FROM cli_team_budget_holds h
		WHERE h.hold_ref = $1
		FOR UPDATE OF h
	`, holdRef).Scan(&memberUID, &holdStatus, &heldStr, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrFrozenHoldNotFound
	}
	if err != nil {
		return nil, err
	}
	if holdStatus != "held" {
		return nil, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_ALREADY_SETTLED", fmt.Sprintf("该同步冻结当前状态为 %s，无需重复处置", holdStatus))
	}
	heldDec, parseErr := decimal.NewFromString(heldStr)
	if parseErr != nil || !heldDec.IsPositive() {
		return nil, service.ErrFrozenHoldConflict
	}

	// Step 4: Under the authoritative hold lock, re-check BOTH hot and archived billing dedup
	// tables (matching api_key_id when available) and enforce the strict state-action matrix.
	var billed bool
	if err := tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM usage_billing_dedup WHERE request_id = $1 AND ($2 <= 0 OR api_key_id = $2))
		OR EXISTS(SELECT 1 FROM usage_billing_dedup_archive WHERE request_id = $1 AND ($2 <= 0 OR api_key_id = $2))`,
		op, voiceAPIKeyID).Scan(&billed); err != nil {
		return nil, err
	}
	if billed && input.Action == service.FrozenHoldActionConfirmCaptured {
		return nil, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_ALREADY_BILLED", "该操作已存在账务扣费去重记录，禁止重复确认扣款；如需清理多余冻结请选择释放冻结")
	}

	var opState string
	if isVoice {
		opState = voiceStatus
		if !hasVoiceRow {
			// Voice row is not inserted until upstream enrollment returns; only allow immediate
			// release before the 10-minute grace window if the idempotency record is explicitly 'failed'.
			var ikStatus string
			ikErr := tx.QueryRowContext(ctx, `SELECT status FROM cli_idempotency_keys
				WHERE user_id = $1 AND operation = 'voice:enroll'
				  AND encode(sha256((grant_id || ':' || operation || ':' || key_hash)::bytea), 'hex') = $2
				ORDER BY updated_at DESC LIMIT 1`, memberUID, op).Scan(&ikStatus)
			if ikErr != nil && !errors.Is(ikErr, sql.ErrNoRows) {
				return nil, ikErr
			}
			opState = ikStatus
		}
	} else {
		var ikStatus string
		ikErr := tx.QueryRowContext(ctx, `SELECT status FROM cli_idempotency_keys
			WHERE user_id = $1 AND operation = 'audio:tts'
			  AND encode(sha256((grant_id || ':' || operation || ':' || key_hash)::bytea), 'hex') = $2
			ORDER BY updated_at DESC LIMIT 1`, memberUID, op).Scan(&ikStatus)
		if ikErr != nil && !errors.Is(ikErr, sql.ErrNoRows) {
			return nil, ikErr
		}
		opState = ikStatus
	}

	// Strict state-action matrix:
	// 1) Already billed: ConfirmCaptured blocked above; ReleaseToBalance cleans residual hold while preserving paid outcome.
	// 2) Explicitly failed/disabled_locally (and unbilled): ONLY ReleaseToBalance is permitted; ConfirmCaptured is forbidden.
	// 3) Uncertain / in-flight: must pass the 10-minute grace window before either action is permitted.
	explicitFailed := !billed && (opState == "failed" || opState == "disabled_locally")
	if explicitFailed && input.Action == service.FrozenHoldActionConfirmCaptured {
		return nil, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_ALREADY_FAILED", "该业务已明确失败，仅允许释放冻结，禁止确认扣款")
	}
	allowImmediate := billed || explicitFailed
	if !allowImmediate && time.Since(createdAt) < stuckCLITeamSyncHoldGrace {
		return nil, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_STILL_ACTIVE", "同步调用仍在 10 分钟处理/结算保护窗口内，暂不允许手动释放")
	}

	// Step 5: Execute the authoritative hold state transition FIRST. If anything conflicts, the
	// entire transaction rolls back and no voice state, grant refund, or receipt mutation commits.
	var newBal, newFrozen float64
	if input.Action == service.FrozenHoldActionConfirmCaptured {
		refType := "cli_tts_reconcile"
		if isVoice {
			refType = "cli_voice_reconcile"
		}
		newBal, newFrozen, err = cliTeamCaptureHoldWithMetaTx(
			ctx, tx, teamID, principalUserID, memberUID, holdRef,
			heldDec.InexactFloat64(), heldDec.InexactFloat64(),
			refType, op, &cliTeamAttributionMeta{BillingMode: cliTeamBillingMode(refType)},
		)
	} else {
		newBal, newFrozen, err = cliTeamReleaseHoldTx(
			ctx, tx, teamID, principalUserID, memberUID, holdRef, heldDec.InexactFloat64(),
		)
	}
	if err != nil {
		return nil, err
	}

	// Step 6: Hold transition succeeded (held -> settled/released). Synchronize voice status, grant,
	// and complete idempotency receipts (status + response_status + response_body + resource_id).
	// When billed==true and admin is releasing a residual hold, treat the business outcome as PAID
	// so active-team voices recover to 'ready' (never destroyed) and TTS receipts become 'completed'.
	effectivePaid := billed || input.Action == service.FrozenHoldActionConfirmCaptured
	finalVoiceStatus := voiceStatus
	if isVoice && hasVoiceRow && (voiceStatus == "pending" || voiceStatus == "pending_reconcile") {
		nextVoiceStatus := "failed"
		markDeleted := true
		if effectivePaid {
			if voiceUpstream != "" && teamActive {
				nextVoiceStatus = "ready"
				markDeleted = false
			} else if voiceUpstream != "" {
				nextVoiceStatus = "disabled_locally"
				markDeleted = true
			}
		} else if voiceUpstream != "" {
			// Unbilled release path with a known upstream voice ID MUST enter disabled_locally so VoiceUpstreamReaper deletes it.
			nextVoiceStatus = "disabled_locally"
			markDeleted = true
		}
		if _, err := tx.ExecContext(ctx, `UPDATE user_custom_voices
			SET status = $2,
			    deleted_at = CASE WHEN $3::boolean THEN COALESCE(deleted_at, NOW()) ELSE NULL END,
			    updated_at = NOW()
			WHERE id = $1`, voiceRowID, nextVoiceStatus, markDeleted); err != nil {
			return nil, err
		}
		finalVoiceStatus = nextVoiceStatus
	}

	// When releasing a voice enrollment hold (only when not already billed), reconcile the team voice grant
	// under the same lock without ever reviving a revoked or inactive-member grant.
	if isVoice && !billed && input.Action == service.FrozenHoldActionReleaseToBalance && voiceGrantID.Valid && voiceGrantID.Int64 > 0 {
		var gStatus string
		var gApproved, gConsumed int
		var gRevokedAt sql.NullTime
		var gRequester int64
		gErr := tx.QueryRowContext(ctx, `SELECT requester_user_id, status, approved_count, consumed_count, revoked_at
			FROM team_voice_quota_requests WHERE id = $1 FOR UPDATE`, voiceGrantID.Int64).Scan(&gRequester, &gStatus, &gApproved, &gConsumed, &gRevokedAt)
		if gErr == nil {
			memberActive := false
			if teamActive {
				_ = tx.QueryRowContext(ctx, `SELECT EXISTS(
					SELECT 1 FROM team_members m
					JOIN users u ON u.id = m.user_id
					WHERE m.team_id = $1 AND m.user_id = $2 AND m.status = 'active'
					  AND u.status = 'active' AND u.deleted_at IS NULL
				)`, teamID, gRequester).Scan(&memberActive)
			}
			nextConsumed := gConsumed - 1
			if nextConsumed < 0 {
				nextConsumed = 0
			}
			if !gRevokedAt.Valid && teamActive && memberActive && (gStatus == "approved" || gStatus == "consumed") && gApproved > nextConsumed {
				if _, err := tx.ExecContext(ctx, `UPDATE team_voice_quota_requests
					SET consumed_count = $2, status = 'approved', updated_at = NOW()
					WHERE id = $1`, voiceGrantID.Int64, nextConsumed); err != nil {
					return nil, err
				}
			} else if gStatus == "approved" || gStatus == "consumed" {
				nextApproved := gApproved
				if nextApproved > nextConsumed {
					nextApproved = nextConsumed
				}
				nextGrantStatus := "revoked"
				if nextConsumed > 0 {
					nextGrantStatus = "consumed"
				}
				if _, err := tx.ExecContext(ctx, `UPDATE team_voice_quota_requests
					SET consumed_count = $2, approved_count = $3, status = $4,
					    revoked_at = COALESCE(revoked_at, NOW()), updated_at = NOW()
					WHERE id = $1`, voiceGrantID.Int64, nextConsumed, nextApproved, nextGrantStatus); err != nil {
					return nil, err
				}
			}
		} else if !errors.Is(gErr, sql.ErrNoRows) {
			return nil, gErr
		}
	}

	// Atomically reconcile cli_idempotency_keys (status + response_status + response_body + resource_id)
	// so replaying the Idempotency-Key never replays a stale 503 or re-executes the operation.
	if isTTS {
		finalIdemStatus := "failed"
		respCode := http.StatusUnprocessableEntity
		respBody := fmt.Sprintf(`{"code":"TTS_RECONCILED_FAILED","message":"TTS hold released after reconciliation","operation_id":%q,"reconciled_by_admin":true}`, op)
		if effectivePaid {
			finalIdemStatus = "completed"
			respCode = http.StatusOK
			respBody = fmt.Sprintf(`{"message":"audio billing confirmed after reconciliation; binary is not replayable","data":{"operation_id":%q,"status":"completed","audio_replayable":false,"reconciled_by_admin":true}}`, op)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE cli_idempotency_keys
			SET status = $3,
			    resource_id = COALESCE(resource_id, ''),
			    response_status = $4,
			    response_body = $5::jsonb,
			    updated_at = NOW()
			WHERE user_id = $1 AND operation = 'audio:tts'
			  AND status IN ('in_progress', 'pending_reconcile')
			  AND encode(sha256((grant_id || ':' || operation || ':' || key_hash)::bytea), 'hex') = $2`,
			memberUID, op, finalIdemStatus, respCode, respBody); err != nil && !isUndefinedTableErr(err) {
			return nil, err
		}
	} else if isVoice {
		finalIdemStatus := "failed"
		respCode := http.StatusUnprocessableEntity
		respBody := fmt.Sprintf(`{"code":"VOICE_RECONCILED_FAILED","message":"Voice enrollment hold released after reconciliation","operation_id":%q,"status":%q,"reconciled_by_admin":true}`, op, finalVoiceStatus)
		if effectivePaid {
			finalIdemStatus = "completed"
			respCode = http.StatusOK
			if finalVoiceStatus == "ready" {
				respCode = http.StatusCreated
			}
			respBody = fmt.Sprintf(`{"message":"voice enrollment reconciled","data":{"voice_id":%q,"public_id":%q,"operation_id":%q,"status":%q,"reconciled_by_admin":true}}`, voicePublicID, voicePublicID, op, finalVoiceStatus)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE cli_idempotency_keys
			SET status = $3,
			    resource_id = CASE WHEN $4 <> '' THEN $4 ELSE resource_id END,
			    response_status = $5,
			    response_body = $6::jsonb,
			    updated_at = NOW()
			WHERE user_id = $1 AND operation = 'voice:enroll'
			  AND status IN ('in_progress', 'pending_reconcile')
			  AND encode(sha256((grant_id || ':' || operation || ':' || key_hash)::bytea), 'hex') = $2`,
			memberUID, op, finalIdemStatus, voicePublicID, respCode, respBody); err != nil && !isUndefinedTableErr(err) {
			return nil, err
		}
	}

	return &service.ReleaseFrozenHoldResult{
		UserID:        principalUserID,
		Source:        service.FrozenHoldSourceCLITeamSync,
		RecordID:      holdRef,
		Action:        input.Action,
		Amount:        quantizeFrozenMoney(heldDec),
		Balance:       newBal,
		FrozenBalance: newFrozen,
	}, nil
}

func queryCLITeamSyncFrozenHolds(ctx context.Context, tx *sql.Tx, principalUserID int64) (decimal.Decimal, error) {
	var sumStr string
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(h.held_amount), 0)::text
		FROM cli_team_budget_holds h
		JOIN teams t ON t.id = h.team_id
		WHERE t.principal_user_id = $1
		  AND h.status = 'held'
		  AND (h.hold_ref LIKE 'tts:%' OR h.hold_ref LIKE 'voice:%')
	`, principalUserID).Scan(&sumStr)
	if err != nil {
		return decimal.Zero, err
	}
	return decimal.NewFromString(sumStr)
}

func computeOrphanFrozenInTx(ctx context.Context, tx *sql.Tx, userID int64, frozenDec, walletFrozenPaidDec decimal.Decimal) (decimal.Decimal, error) {
	trackedNonRefund := decimal.Zero
	now := time.Now()

	for _, spec := range frozenVideoTables {
		if spec.table == digitalHumanVideoTable {
			// A missing table aborts a PostgreSQL transaction even if the
			// caller ignores 42P01. Probe before reading on older schemas.
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT to_regclass($1) IS NOT NULL`, spec.table).Scan(&exists); err != nil {
				return decimal.Zero, err
			}
			if !exists {
				continue
			}
		}
		_, sum, err := queryVideoFrozenHolds(ctx, tx, spec, userID, now)
		if err != nil {
			if isUndefinedTableErr(err) {
				continue
			}
			return decimal.Zero, err
		}
		trackedNonRefund = trackedNonRefund.Add(sum)
	}
	if _, sum, err := queryBatchImageFrozenHolds(ctx, tx, userID); err == nil {
		trackedNonRefund = trackedNonRefund.Add(sum)
	} else if !isUndefinedTableErr(err) {
		return decimal.Zero, err
	}
	if _, sum, err := queryCanvasBGMFrozenHolds(ctx, tx, userID, now); err == nil {
		trackedNonRefund = trackedNonRefund.Add(sum)
	} else if !isUndefinedTableErr(err) {
		return decimal.Zero, err
	}
	if sum, err := queryCLITeamSyncFrozenHolds(ctx, tx, userID); err == nil {
		trackedNonRefund = trackedNonRefund.Add(sum)
	} else if !isUndefinedTableErr(err) {
		return decimal.Zero, err
	}

	refundReserved := decimal.Zero
	if _, sum, err := queryPaymentRefundFrozenHolds(ctx, tx, userID); err == nil {
		refundReserved = sum
	} else if !isUndefinedTableErr(err) {
		return decimal.Zero, err
	}

	protectedRefund := walletFrozenPaidDec
	if refundReserved.GreaterThan(protectedRefund) {
		protectedRefund = refundReserved
	}
	orphan := frozenDec.Sub(protectedRefund).Sub(trackedNonRefund)
	if orphan.LessThanOrEqual(decimal.NewFromFloat(1e-8)) {
		return decimal.Zero, nil
	}
	return orphan, nil
}

const ccRequeueEligible = `upstream_succeeded_at IS NOT NULL AND native_id IS NOT NULL
 AND (archive_lease_until IS NULL OR archive_lease_until<=clock_timestamp())
 AND ((state='review' AND review_reason='archive_stalled' AND delivery_phase='delivery_failed' AND archived_at IS NULL)
      OR (state IN ('pending','review') AND ` + ccDeliveryProofSQL + `))`

// UPDATE locks and rechecks ownership and lease atomically. A receipt only needs settlement.
func (r *userRepository) RequeueCCArchive(ctx context.Context, userID int64, id string) error {
	res, err := r.sql.ExecContext(ctx, `UPDATE cc_video_jobs SET state='pending',review_reason='',
 delivery_phase=CASE WHEN delivery_phase='archived' THEN 'archived' ELSE 'archiving' END,
 archive_attempts=CASE WHEN delivery_phase='archived' THEN archive_attempts ELSE 0 END,
 archive_deadline_at=NOW()+INTERVAL '20 minutes',archive_next_attempt_at=NOW(),next_poll_at=NOW(),
 archive_lease_token='',archive_lease_until=NULL
 WHERE id=$1::uuid AND COALESCE(billing_user_id,user_id)=$2 AND `+ccRequeueEligible, id, userID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return service.ErrFrozenHoldConflict
	}
	return nil
}

func captureCCFrozenHold(ctx context.Context, db *sql.DB, tx *sql.Tx, userID int64, input service.ReleaseFrozenHoldInput) (*service.ReleaseFrozenHoldResult, error) {
	ledger := videoJobLedger{&usageBillingRepository{db: db}, ccVideoTable}
	job, err := ledger.scanJob(tx.QueryRowContext(ctx, `UPDATE cc_video_jobs SET state='completed',retry_payload=NULL,review_reason='',archive_lease_token='',archive_lease_until=NULL
 WHERE id=$1::uuid AND COALESCE(billing_user_id,user_id)=$2 AND native_id IS NOT NULL
 AND (state='review' OR (state='pending' AND created_at<=NOW()-INTERVAL '30 minutes')) AND `+ccDeliveryProofSQL+` RETURNING `+ledger.jobColumns(), input.RecordID, userID))
	if err != nil {
		return nil, err
	}
	if job == nil {
		return nil, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_NO_DELIVERY_ARCHIVE", "任务不能确认扣款，请核实可交付归档与结算状态")
	}
	if err := ledger.applyVideoJobSettlement(ctx, tx, *job, true); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ops_alert_events SET status='resolved',resolved_at=NOW() WHERE cc_video_job_id=$1 AND status='firing'`, job.ID); err != nil {
		return nil, err
	}
	result := &service.ReleaseFrozenHoldResult{UserID: userID, Source: input.Source, RecordID: job.ID, Action: input.Action, Amount: job.HoldAmount}
	if err := tx.QueryRowContext(ctx, `SELECT balance,frozen_balance FROM users WHERE id=$1`, userID).Scan(&result.Balance, &result.FrozenBalance); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}

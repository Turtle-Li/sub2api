package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

var _ service.UserFrozenHoldRepository = (*userRepository)(nil)

// stuckPendingVideoGrace protects in-flight video jobs from premature manual release.
const stuckPendingVideoGrace = 30 * time.Minute

type frozenVideoTableSpec struct {
	source         string
	table          string
	hasReviewCol   bool
	hasStudioReqID bool
	alertJobColumn string
}

var frozenVideoTables = []frozenVideoTableSpec{
	{source: service.FrozenHoldSourceCCVideo, table: "cc_video_jobs", hasReviewCol: true, hasStudioReqID: true},
	{source: service.FrozenHoldSourceGoodPutVideo, table: "goodput_video_jobs", hasReviewCol: true, hasStudioReqID: true, alertJobColumn: "goodput_video_job_id"},
	{source: service.FrozenHoldSourceWorkBuddyVideo, table: "workbuddy_video_jobs", hasReviewCol: true, hasStudioReqID: true, alertJobColumn: "workbuddy_video_job_id"},
	{source: service.FrozenHoldSourceHiAPIVideo, table: "hiapi_video_jobs", hasReviewCol: false, hasStudioReqID: false},
	{source: service.FrozenHoldSourceMuseVideo, table: "muse_studio_video_jobs", hasReviewCol: false, hasStudioReqID: true},
}

func frozenVideoSpecBySource(source string) (frozenVideoTableSpec, bool) {
	for _, spec := range frozenVideoTables {
		if spec.source == source {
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

	// 1. Five video ledgers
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
	query := fmt.Sprintf(`
		SELECT id::text,
		       COALESCE(public_id, ''),
		       COALESCE(native_id, ''),
		       COALESCE(model, ''),
		       state,
		       %s,
		       hold_amount::text,
		       COALESCE(currency, ''),
		       created_at
		FROM %s
		WHERE user_id = $1 AND state IN ('submitting', 'pending', 'review')
		ORDER BY created_at DESC
	`, reviewExpr, spec.table)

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
			&item.CreatedAt,
		); err != nil {
			return nil, decimal.Zero, err
		}
		amt, err := decimal.NewFromString(holdStr)
		if err != nil {
			return nil, decimal.Zero, err
		}
		item.Source = spec.source
		item.HoldAmount = quantizeFrozenMoney(amt)
		if item.State == "review" || now.Sub(item.CreatedAt) >= stuckPendingVideoGrace {
			item.Releasable = true
		} else {
			item.Releasable = false
			item.BlockReason = "任务仍在 30 分钟正常处理保护窗口内"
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
		WHERE user_id = $1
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
		WHERE user_id = $1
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

	var balanceStr, frozenStr, walletFrozenPaidStr string
	err = tx.QueryRowContext(ctx, `
		SELECT COALESCE(balance, 0)::text,
		       COALESCE(frozen_balance, 0)::text,
		       COALESCE(wallet_frozen_paid, 0)::text
		FROM users
		WHERE id = $1 AND deleted_at IS NULL
		FOR UPDATE
	`, userID).Scan(&balanceStr, &frozenStr, &walletFrozenPaidStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrUserNotFound
	}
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

	var releaseAmount decimal.Decimal
	var recordID string

	switch {
	case input.Source == service.FrozenHoldSourceOrphanResidual:
		orphan, calcErr := computeOrphanFrozenInTx(ctx, tx, userID, frozenDec, walletFrozenPaidDec)
		if calcErr != nil {
			return nil, calcErr
		}
		if orphan.LessThanOrEqual(decimal.NewFromFloat(1e-8)) {
			return nil, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_NO_ORPHAN", "当前不存在可释放的历史残留差额（全部冻结金额均有对应任务或退款保护）")
		}
		releaseAmount = orphan
		recordID = ""

	case input.Source == service.FrozenHoldSourceCanvasBGM:
		amt, bgmErr := transitionCanvasBGMInTx(ctx, tx, userID, input)
		if bgmErr != nil {
			return nil, bgmErr
		}
		releaseAmount = amt
		recordID = input.RecordID

	default:
		spec, ok := frozenVideoSpecBySource(input.Source)
		if !ok {
			return nil, service.ErrFrozenHoldInvalid
		}
		amt, vidErr := transitionVideoHoldInTx(ctx, tx, spec, userID, input)
		if vidErr != nil {
			return nil, vidErr
		}
		releaseAmount = amt
		recordID = input.RecordID
	}

	refundToBalance := decimal.Zero
	if input.Action == service.FrozenHoldActionReleaseToBalance {
		refundToBalance = releaseAmount
	}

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

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	newBalDec, err := decimal.NewFromString(newBalanceStr)
	if err != nil {
		return nil, err
	}
	newFrozenDec, err := decimal.NewFromString(newFrozenStr)
	if err != nil {
		return nil, err
	}

	return &service.ReleaseFrozenHoldResult{
		UserID:        userID,
		Source:        input.Source,
		RecordID:      recordID,
		Action:        input.Action,
		Amount:        quantizeFrozenMoney(releaseAmount),
		Balance:       quantizeFrozenMoney(newBalDec),
		FrozenBalance: quantizeFrozenMoney(newFrozenDec),
	}, nil
}

func transitionVideoHoldInTx(ctx context.Context, tx *sql.Tx, spec frozenVideoTableSpec, userID int64, input service.ReleaseFrozenHoldInput) (decimal.Decimal, error) {
	studioExpr := "''"
	if spec.hasStudioReqID {
		studioExpr = "COALESCE(studio_request_id::text, '')"
	}
	query := fmt.Sprintf(`
		SELECT state,
		       COALESCE(public_id, ''),
		       COALESCE(native_id, ''),
		       hold_amount::text,
		       COALESCE(currency, ''),
		       api_key_id,
		       group_id,
		       COALESCE(model, ''),
		       %s,
		       created_at
		FROM %s
		WHERE id = $1::uuid AND user_id = $2
		FOR UPDATE
	`, studioExpr, spec.table)

	var state, publicID, nativeID, holdStr, currency, model, studioReqID string
	var apiKeyID, groupID int64
	var createdAt time.Time
	err := tx.QueryRowContext(ctx, query, input.RecordID, userID).Scan(
		&state, &publicID, &nativeID, &holdStr, &currency, &apiKeyID, &groupID, &model, &studioReqID, &createdAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, service.ErrFrozenHoldNotFound
	}
	if err != nil {
		return decimal.Zero, err
	}

	if state != "review" && state != "submitting" && state != "pending" {
		return decimal.Zero, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_ALREADY_SETTLED", fmt.Sprintf("任务当前状态为 %s，已结算无需重复释放", state))
	}
	if state != "review" && time.Since(createdAt) < stuckPendingVideoGrace {
		return decimal.Zero, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_STILL_ACTIVE", "任务仍在 30 分钟正常处理保护窗口内，暂不允许手动释放")
	}

	targetState := "failed"
	if input.Action == service.FrozenHoldActionConfirmCaptured {
		if nativeID == "" {
			return decimal.Zero, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_NO_NATIVE_RECEIPT", "该任务缺少上游回执（native_id 为空），无法确认已消费，仅允许释放退回余额")
		}
		targetState = "completed"
	}

	holdDec, err := decimal.NewFromString(holdStr)
	if err != nil || holdDec.LessThanOrEqual(decimal.Zero) {
		return decimal.Zero, service.ErrFrozenHoldConflict
	}

	updateSQL := fmt.Sprintf(`UPDATE %s SET state = $2 WHERE id = $1::uuid AND user_id = $3 AND state = $4`, spec.table)
	res, err := tx.ExecContext(ctx, updateSQL, input.RecordID, targetState, userID, state)
	if err != nil {
		return decimal.Zero, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return decimal.Zero, service.ErrFrozenHoldConflict
	}

	// Sync studio display snapshot if this was a Web Studio wallet task
	if apiKeyID == service.VideoStudioWalletSlot && studioReqID != "" {
		if targetState == "completed" {
			_, err = tx.ExecContext(ctx, `
				UPDATE video_studio_jobs
				SET state = 'completed',
				    billing_review = false,
				    charged_amount = $4::numeric,
				    charged_currency = NULLIF($5, '')
				WHERE user_id = $1 AND id = $2::uuid AND group_id = $3 AND api_key_id = 0 AND model = $6
			`, userID, studioReqID, groupID, holdDec.String(), currency, model)
		} else {
			_, err = tx.ExecContext(ctx, `
				UPDATE video_studio_jobs
				SET state = 'failed',
				    billing_review = false,
				    charged_amount = NULL,
				    charged_currency = NULL
				WHERE user_id = $1 AND id = $2::uuid AND group_id = $3 AND api_key_id = 0 AND model = $4
			`, userID, studioReqID, groupID, model)
		}
		if err != nil && !isUndefinedTableErr(err) {
			return decimal.Zero, err
		}
	}

	// Resolve any firing ops alert associated with this video job
	if spec.alertJobColumn != "" {
		alertSQL := fmt.Sprintf(`UPDATE ops_alert_events SET status = 'resolved', resolved_at = NOW() WHERE %s = $1::uuid AND status = 'firing'`, spec.alertJobColumn)
		if _, alertErr := tx.ExecContext(ctx, alertSQL, input.RecordID); alertErr != nil && !isUndefinedTableErr(alertErr) {
			return decimal.Zero, alertErr
		}
	}

	_ = publicID
	return holdDec, nil
}

func transitionCanvasBGMInTx(ctx context.Context, tx *sql.Tx, userID int64, input service.ReleaseFrozenHoldInput) (decimal.Decimal, error) {
	var state, holdStr string
	var deadline time.Time
	err := tx.QueryRowContext(ctx, `
		SELECT state, hold_amount::text, deadline_at
		FROM canvas_bgm_jobs
		WHERE asset_id = $1::uuid AND user_id = $2
		FOR UPDATE
	`, input.RecordID, userID).Scan(&state, &holdStr, &deadline)
	if errors.Is(err, sql.ErrNoRows) {
		return decimal.Zero, service.ErrFrozenHoldNotFound
	}
	if err != nil {
		return decimal.Zero, err
	}
	if state != "submitting" && state != "processing" && state != "unknown" {
		return decimal.Zero, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_ALREADY_SETTLED", fmt.Sprintf("BGM 任务状态为 %s，已结算无需重复释放", state))
	}
	if deadline.After(time.Now()) {
		return decimal.Zero, infraerrors.New(http.StatusConflict, "FROZEN_HOLD_STILL_ACTIVE", "BGM 任务尚未超过截止时间，暂不允许手动释放")
	}

	holdDec, err := decimal.NewFromString(holdStr)
	if err != nil || holdDec.LessThanOrEqual(decimal.Zero) {
		return decimal.Zero, service.ErrFrozenHoldConflict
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
		WHERE asset_id = $1::uuid AND user_id = $2 AND state = $5
	`, input.RecordID, userID, targetState, actualAmount, state)
	if err != nil {
		return decimal.Zero, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return decimal.Zero, service.ErrFrozenHoldConflict
	}

	if targetState == "failed" {
		if _, err := tx.ExecContext(ctx, `
			UPDATE canvas_audio_assets
			SET status = 'failed',
			    error_message = COALESCE(NULLIF(error_message, ''), '管理员已手动释放超时冻结余额'),
			    updated_at = NOW()
			WHERE id = $1::uuid AND user_id = $2 AND status = 'processing'
		`, input.RecordID, userID); err != nil && !isUndefinedTableErr(err) {
			return decimal.Zero, err
		}
	}

	return holdDec, nil
}

func computeOrphanFrozenInTx(ctx context.Context, tx *sql.Tx, userID int64, frozenDec, walletFrozenPaidDec decimal.Decimal) (decimal.Decimal, error) {
	trackedNonRefund := decimal.Zero
	now := time.Now()

	for _, spec := range frozenVideoTables {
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

package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

type walletHoldRef struct {
	scope, key string
}

func batchImageWalletHold(id string) walletHoldRef {
	return walletHoldRef{"batch_image", "batch_image:" + id}
}

func videoWalletHold(table videoJobTable, id string) walletHoldRef {
	return walletHoldRef{string(table), "video:" + string(table) + ":" + id}
}

func digitalHumanWalletHold(id string) walletHoldRef {
	return walletHoldRef{digitalHumanVideoTable, "digital_human:" + id}
}

func bgmWalletHold(id string) walletHoldRef {
	return walletHoldRef{"canvas_bgm", "bgm:" + id}
}

// All writers take the business row (and any team hold) before users. Only
// after this lock may a transaction inspect or mutate wallet_hold_components.
// NO KEY UPDATE serializes money changes without conflicting with FK checks.
type lockedHoldWallet struct {
	balance, frozen, availablePaid, frozenPaid, bonus decimal.Decimal
	active, hasComponents, hasRollout                 bool
}

func lockHoldWalletTx(ctx context.Context, tx *sql.Tx, userID int64) (lockedHoldWallet, error) {
	var w lockedHoldWallet
	err := tx.QueryRowContext(ctx, `SELECT balance::text, COALESCE(frozen_balance,0)::text,
		wallet_available_paid::text, wallet_frozen_paid::text, bonus_balance::text, status='active',
		to_regclass('wallet_hold_components') IS NOT NULL,
		to_regclass('wallet_hold_component_rollout') IS NOT NULL
		FROM users WHERE id=$1 AND deleted_at IS NULL FOR NO KEY UPDATE`, userID).
		Scan(&w.balance, &w.frozen, &w.availablePaid, &w.frozenPaid, &w.bonus, &w.active, &w.hasComponents, &w.hasRollout)
	return w, err
}

func holdPersonalWalletWithComponentsTx(ctx context.Context, tx *sql.Tx, userID int64, ref walletHoldRef, cashHold, bonusHold decimal.Decimal) (float64, float64, error) {
	w, err := lockHoldWalletTx(ctx, tx, userID)
	if err != nil {
		return 0, 0, err
	}
	return w.holdTx(ctx, tx, userID, ref, cashHold, bonusHold)
}

// Batch images first reserve the expiring buckets under the same user lock.
func (w lockedHoldWallet) holdTx(ctx context.Context, tx *sql.Tx, userID int64, ref walletHoldRef, cash, bonus decimal.Decimal) (balance, frozen float64, err error) {
	cash, bonus = cash.Round(8), bonus.Round(8)
	if !w.active || cash.IsNegative() || bonus.IsNegative() || w.balance.LessThan(cash) {
		return 0, 0, sql.ErrNoRows
	}
	if cash.IsZero() && bonus.IsZero() {
		return w.balance.InexactFloat64(), w.frozen.InexactFloat64(), nil
	}
	var enabled bool
	if w.hasComponents && w.hasRollout {
		err = tx.QueryRowContext(ctx, `SELECT enabled FROM wallet_hold_component_rollout WHERE singleton`).Scan(&enabled)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, errors.New("wallet hold component rollout row missing")
		}
		if err != nil {
			return 0, 0, err
		}
	}
	if !enabled {
		if cash.IsZero() {
			return w.balance.InexactFloat64(), w.frozen.InexactFloat64(), nil
		}
		err = tx.QueryRowContext(ctx, `UPDATE users SET balance = balance - $2::numeric,
			frozen_balance = COALESCE(frozen_balance,0) + $2::numeric, updated_at = NOW()
			WHERE id=$1 AND status='active' AND deleted_at IS NULL AND balance >= $2::numeric
			RETURNING balance, frozen_balance`, userID, cash).Scan(&balance, &frozen)
		return
	}
	paid := decimal.Min(w.availablePaid, cash)
	err = tx.QueryRowContext(ctx, `UPDATE users SET balance = balance - $2::numeric,
		frozen_balance = COALESCE(frozen_balance,0) + $2::numeric,
		wallet_available_paid = wallet_available_paid - $3::numeric,
		wallet_frozen_paid = wallet_frozen_paid + $3::numeric,
		wallet_component_version = wallet_component_version + 1, updated_at = NOW()
		WHERE id=$1 AND status='active' AND deleted_at IS NULL AND balance >= $2::numeric
		RETURNING balance, frozen_balance`, userID, cash, paid).Scan(&balance, &frozen)
	if err != nil {
		return 0, 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO wallet_hold_components
		(user_id, hold_scope, hold_key, total_amount, paid_amount, unpaid_amount, bonus_amount, state)
		VALUES ($1,$2,$3,$4::numeric,$5::numeric,$6::numeric,$7::numeric,'held')`,
		userID, ref.scope, ref.key, cash, paid, cash.Sub(paid), bonus)
	return
}

type walletHoldAmounts struct {
	total, paid, unpaid, bonus decimal.Decimal
}

type walletHoldSettlement struct {
	captured, released walletHoldAmounts
	extra, extraPaid   decimal.Decimal
}

func (h walletHoldAmounts) split(cashActual, bonusActual, availablePaid decimal.Decimal) walletHoldSettlement {
	consumed := decimal.Min(cashActual, h.total)
	paid := decimal.Min(h.paid, consumed)
	unpaid := consumed.Sub(paid)
	extra := cashActual.Sub(consumed)
	return walletHoldSettlement{
		captured: walletHoldAmounts{consumed, paid, unpaid, bonusActual},
		released: walletHoldAmounts{h.total.Sub(consumed), h.paid.Sub(paid), h.unpaid.Sub(unpaid), h.bonus.Sub(bonusActual)},
		extra:    extra, extraPaid: decimal.Min(availablePaid, extra),
	}
}

type walletFrozenProtection struct {
	refundTotal, refundPaid, trackedPaid decimal.Decimal
}

func (p walletFrozenProtection) protectedPaid() decimal.Decimal {
	return p.refundPaid.Add(p.trackedPaid)
}

func (p walletFrozenProtection) legacyPaid(frozenPaid decimal.Decimal) decimal.Decimal {
	return decimal.Max(decimal.Zero, frozenPaid.Sub(p.protectedPaid()))
}

// Aggregate only after locking users. Refund writers serialize on that row,
// so there is no reason to take funding or business row locks in reverse order.
func walletFrozenProtectionTx(ctx context.Context, tx *sql.Tx, userID int64, hasComponents bool) (walletFrozenProtection, error) {
	var p walletFrozenProtection
	query := `SELECT COALESCE(SUM(reserved_paid_amount + reserved_gift_amount),0)::text,
		COALESCE(SUM(reserved_paid_amount),0)::text, `
	if hasComponents {
		query += `(SELECT COALESCE(SUM(paid_amount),0)::text FROM wallet_hold_components WHERE user_id=$1 AND state='held')`
	} else {
		query += `'0'`
	}
	err := tx.QueryRowContext(ctx, query+` FROM payment_wallet_fundings WHERE user_id=$1`, userID).
		Scan(&p.refundTotal, &p.refundPaid, &p.trackedPaid)
	return p, err
}

func settlePersonalWalletWithComponentsTx(ctx context.Context, tx *sql.Tx, userID int64, ref walletHoldRef, cashHold, cashActual, bonusActual decimal.Decimal) (balance, frozen float64, err error) {
	cashHold, cashActual, bonusActual = cashHold.Round(8), cashActual.Round(8), bonusActual.Round(8)
	if cashHold.IsNegative() || cashActual.IsNegative() || bonusActual.IsNegative() {
		return 0, 0, service.ErrFrozenHoldConflict
	}
	w, err := lockHoldWalletTx(ctx, tx, userID)
	if err != nil {
		return 0, 0, err
	}
	var h walletHoldAmounts
	var id, owner int64
	if w.hasComponents {
		// Include terminal keys in the lookup: a replay must never fall back
		// to withdrawing another job's legacy hold.
		var state string
		err = tx.QueryRowContext(ctx, `SELECT id, user_id, total_amount::text, paid_amount::text,
			unpaid_amount::text, bonus_amount::text, state FROM wallet_hold_components
			WHERE hold_scope=$1 AND hold_key=$2 FOR UPDATE`, ref.scope, ref.key).
			Scan(&id, &owner, &h.total, &h.paid, &h.unpaid, &h.bonus, &state)
		if err == nil {
			if owner != userID || state != "held" || !cashHold.Equal(h.total) || bonusActual.GreaterThan(h.bonus) {
				return 0, 0, service.ErrFrozenHoldConflict
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return 0, 0, err
		}
	}
	if id == 0 {
		if cashHold.IsZero() && cashActual.IsZero() {
			return w.balance.InexactFloat64(), w.frozen.InexactFloat64(), nil
		}
		p, err := walletFrozenProtectionTx(ctx, tx, userID, w.hasComponents)
		if err != nil {
			return 0, 0, err
		}
		// Assign at most this hold's cash from the legacy pool. Consuming
		// paid first then returning the remainder uses the same split as a
		// tracked hold without ever borrowing protected principal.
		paid := decimal.Min(cashHold, p.legacyPaid(w.frozenPaid))
		h = walletHoldAmounts{cashHold, paid, cashHold.Sub(paid), bonusActual}
		if _, err = tx.ExecContext(ctx, `SELECT set_config('sub2api.wallet_event_kind', 'legacy_hold_settle', true)`); err != nil {
			return 0, 0, err
		}
	}
	s := h.split(cashActual, bonusActual, w.availablePaid)
	err = tx.QueryRowContext(ctx, `UPDATE users SET balance = balance + $2::numeric - $3::numeric,
		frozen_balance = COALESCE(frozen_balance,0) - $4::numeric,
		wallet_available_paid = wallet_available_paid + $5::numeric - $6::numeric,
		wallet_frozen_paid = wallet_frozen_paid - $7::numeric,
		wallet_component_version = wallet_component_version + 1, updated_at = NOW()
		WHERE id=$1 AND deleted_at IS NULL AND COALESCE(frozen_balance,0) >= $4::numeric
			AND wallet_frozen_paid >= $7::numeric
		RETURNING balance, frozen_balance`, userID, s.released.total, s.extra, h.total,
		s.released.paid, s.extraPaid, h.paid).Scan(&balance, &frozen)
	if id == 0 {
		// A zero-row UPDATE leaves the transaction usable. Clear the event
		// before the caller can issue another wallet write in this transaction.
		_, clearErr := tx.ExecContext(ctx, `SELECT set_config('sub2api.wallet_event_kind', '', true)`)
		if err == nil {
			err = clearErr
		}
	}
	if err != nil {
		return 0, 0, err
	}
	if id == 0 {
		return
	}
	state := "released"
	if cashActual.IsPositive() || bonusActual.IsPositive() {
		state = "captured"
	}
	err = tx.QueryRowContext(ctx, `UPDATE wallet_hold_components SET state=$2,
		captured_total=$3::numeric, captured_paid=$4::numeric, captured_unpaid=$5::numeric, captured_bonus=$6::numeric,
		released_total=$7::numeric, released_paid=$8::numeric, released_unpaid=$9::numeric, released_bonus=$10::numeric,
		settled_at=NOW(), updated_at=NOW() WHERE id=$1 AND state='held' RETURNING id`,
		id, state, s.captured.total, s.captured.paid, s.captured.unpaid, s.captured.bonus,
		s.released.total, s.released.paid, s.released.unpaid, s.released.bonus).Scan(&id)
	return
}

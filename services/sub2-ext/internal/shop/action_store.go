package shop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	"github.com/jackc/pgx/v5"
	"math"
	"time"
)

const shopActionLease = 90 * time.Second

var errShopActionLeaseLost = errors.New("shop action lease lost")
var errShopActionCompensate = errors.New("shop action compensation persisted")

type actionRow struct {
	OrderID                                                                                          int64
	ActionKey, Snapshot, SnapshotHash, Status, ErrorKind, CompensationReason, ReceiptRef, ResultKind string
	Attempts, ClaimRevision                                                                          int
	DeadlineAt, NextAttemptAt                                                                        time.Time
	LeaseUntil                                                                                       *time.Time
}

const actionColumns = `a.order_id,a.action_key,a.snapshot,a.snapshot_hash,a.status,a.error_kind,a.compensation_reason,a.receipt_ref,a.result_kind,a.attempts,a.claim_revision,a.deadline_at,a.next_attempt_at,a.lease_until`

func scanAction(row scanner) (*actionRow, error) {
	var a actionRow
	err := row.Scan(&a.OrderID, &a.ActionKey, &a.Snapshot, &a.SnapshotHash, &a.Status, &a.ErrorKind, &a.CompensationReason, &a.ReceiptRef, &a.ResultKind, &a.Attempts, &a.ClaimRevision, &a.DeadlineAt, &a.NextAttemptAt, &a.LeaseUntil)
	return &a, err
}
func getAction(ctx context.Context, q querier, id int64, lock bool) (*actionRow, error) {
	sql := `SELECT ` + actionColumns + ` FROM shop_order_actions a WHERE order_id=$1`
	if lock {
		sql += " FOR UPDATE"
	}
	return scanAction(q.QueryRow(ctx, sql, id))
}

type shopOrderActionClaim struct {
	row      *actionRow
	snapshot shopaction.Snapshot
	pending  *pendingCompletion
}

func ownedShopAction(row *actionRow, c *shopOrderActionClaim) bool {
	return row.ClaimRevision == c.row.ClaimRevision && (row.Status == shopaction.Running || row.Status == shopaction.Compensating) && row.LeaseUntil != nil && row.LeaseUntil.After(time.Now())
}
func (s *ShopService) RefundReview(ctx context.Context, id int64) (bool, error) {
	a, err := getAction(ctx, s.db, id, false)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if a.Status == shopaction.Revoked || a.Status == shopaction.Cancelled {
		return false, nil
	}
	snapshot, err := decodeShopAction(a)
	return err == nil && snapshot.Binding.Adapter == shopaction.Native, nil
}
func decodeShopAction(row *actionRow) (shopaction.Snapshot, error) {
	var snapshot shopaction.Snapshot
	digest := sha256.Sum256([]byte(row.Snapshot))
	if row.SnapshotHash != hex.EncodeToString(digest[:]) || json.Unmarshal([]byte(row.Snapshot), &snapshot) != nil ||
		snapshot.Request.ActionID != row.ActionKey || snapshot.Request.Order.ID != row.OrderID || snapshot.Request.Source != shopDaypassInstance ||
		snapshot.Request.Event != shopaction.Paid || !validateActionSnapshot(snapshot.Binding) {
		return snapshot, &shopaction.Failure{Kind: "SNAPSHOT_INVALID"}
	}
	switch snapshot.Request.Version {
	case shopaction.PaidRequestVersion:
		if snapshot.DaypassBuyer == nil {
			return snapshot, nil
		}
	case shopaction.DaypassPaidRequestVersion, shopaction.DaypassCardRequestVersion:
		buyer := snapshot.DaypassBuyer
		if snapshot.Binding.Adapter == shopaction.Native && buyer != nil && buyer.UserID > 0 && buyer.UserID <= math.MaxInt32 &&
			buyer.PriorOrderID >= 0 && buyer.PriorOrderID < row.OrderID {
			switch snapshot.Request.Version {
			case shopaction.DaypassPaidRequestVersion:
				if buyer.Card == nil {
					return snapshot, nil
				}
			case shopaction.DaypassCardRequestVersion:
				if buyer.Card != nil && buyer.Card.Valid() && buyer.Card.CardID < row.OrderID &&
					(buyer.PriorOrderID == 0 || buyer.PriorOrderID == buyer.Card.CardID) {
					return snapshot, nil
				}
			}
		}
	}
	return snapshot, &shopaction.Failure{Kind: "SNAPSHOT_INVALID"}
}

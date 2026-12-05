package shop

import (
	"context"
	"errors"
	"fmt"
	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	infraerrors "github.com/Turtle-Li/sub2-ext/internal/shoperrors"
	"github.com/jackc/pgx/v5"
	"time"
)

type ShopAutomationStatus struct {
	Status         string     `json:"status"`
	ResultKind     string     `json:"result_kind"`
	ActionID       string     `json:"action_id,omitempty"`
	Attempts       int        `json:"attempts,omitempty"`
	ClaimRevision  int        `json:"claim_revision,omitempty"`
	NextAttemptAt  *time.Time `json:"next_attempt_at,omitempty"`
	ErrorKind      string     `json:"error_kind,omitempty"`
	CanRetry       bool       `json:"can_retry,omitempty"`
	CanRevoke      bool       `json:"can_revoke,omitempty"`
	RevokeRequired bool       `json:"revoke_required,omitempty"`
}

type ShopIntegrationOption struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Adapter string `json:"adapter"`
	Enabled bool   `json:"enabled"`
}

func (s *ShopService) ActionIntegrations() []ShopIntegrationOption {
	out := make([]ShopIntegrationOption, 0, len(s.actionsCfg.Integrations))
	for _, i := range s.actionsCfg.Integrations {
		out = append(out, ShopIntegrationOption{i.ID, i.Version, i.Adapter, s.actionsCfg.Enabled && i.Enabled})
	}
	return out
}

func (s *ShopService) attachShopAutomation(ctx context.Context, d *ShopOrderDetail, admin bool) error {
	d.DeliveryKind = "text"
	row, err := getAction(ctx, s.db, d.OrderID, false)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	d.CanStart, d.CanComplete, d.CanRevealInput = false, false, false
	d.Product.AutomaticFulfillment = true
	d.Automation = &ShopAutomationStatus{Status: row.Status, ResultKind: row.ResultKind}
	if row.Status == shopaction.Succeeded {
		d.DeliveryKind = row.ResultKind
	}
	if admin {
		a := d.Automation
		a.ActionID, a.Attempts, a.ClaimRevision, a.NextAttemptAt, a.ErrorKind = row.ActionKey, row.Attempts, row.ClaimRevision, &row.NextAttemptAt, row.ErrorKind
		snapshot, e := decodeShopAction(row)
		native := e == nil && snapshot.Binding.Adapter == shopaction.Native
		a.CanRetry = e == nil && (row.Status == shopaction.Review || row.Status == shopaction.Pending) &&
			(row.CompensationReason != "" && native || row.CompensationReason == "" && time.Now().Before(row.DeadlineAt))
		a.CanRevoke = native && row.Status != shopaction.Revoked && row.Status != shopaction.Compensating && row.Status != shopaction.Cancelled
		a.RevokeRequired = native && row.Status != shopaction.Revoked && row.Status != shopaction.Cancelled
	}
	return nil
}

type ShopAutomationInput struct {
	Action        string `json:"action"`
	ClaimRevision int    `json:"claim_revision"`
}

func (s *ShopService) ManageAutomation(ctx context.Context, id, adminID int64, in ShopAutomationInput) (*ShopOrderDetail, error) {
	o, err := s.liveState(ctx, id)
	if err != nil {
		return nil, publicCoreError(err)
	}
	_, err = transact(ctx, s, func(tx pgx.Tx) (bool, error) {
		if _, err := lockShopFulfillment(ctx, tx, id); err != nil {
			return false, err
		}
		row, err := getAction(ctx, tx, id, true)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, orderNotFound()
		}
		if err != nil {
			return false, err
		}
		if row.ClaimRevision != in.ClaimRevision {
			return false, shopConflict()
		}
		if err = checkNoCompletion(ctx, tx, id); err != nil {
			return false, err
		}
		// A live provider call must not be invalidated by a manual revoke racing it.
		if row.LeaseUntil != nil && row.LeaseUntil.After(time.Now()) {
			return false, shopConflict()
		}
		snapshot, err := decodeShopAction(row)
		if err != nil {
			return false, infraerrors.Conflict("SHOP_ACTION_REVIEW_REQUIRED", "原始交付配置异常，请核对售后，不能重新发货")
		}
		state, reason := shopaction.Pending, row.CompensationReason
		switch in.Action {
		case "retry":
			if row.Status != shopaction.Review && row.Status != shopaction.Pending {
				return false, shopConflict()
			}
			if reason != "" {
				if snapshot.Binding.Adapter != shopaction.Native {
					return false, infraerrors.Conflict("SHOP_ACTION_REVIEW_REQUIRED", "外部操作无法自动撤销，请联系服务方核对售后")
				}
				state = shopaction.Compensating
			} else {
				if !shopPaidActionAllowed(&o.ShopOrder) || !time.Now().Before(row.DeadlineAt) {
					return false, infraerrors.Conflict("SHOP_ACTION_NOT_ACTIONABLE", "当前资金状态或交付期限不允许重试")
				}
				if o.FinancialReviewHeld {
					return false, financeHeld()
				}
			}
		case "revoke":
			if snapshot.Binding.Adapter != shopaction.Native || row.Status == shopaction.Revoked || row.Status == shopaction.Cancelled {
				return false, infraerrors.Conflict("SHOP_REVOKE_UNSUPPORTED", "当前操作不支持自动撤销，请人工核对")
			}
			state, reason = shopaction.Compensating, "ADMIN_REVOKE"
		default:
			return false, infraerrors.BadRequest("SHOP_ACTION_INVALID", "请选择重试或撤销")
		}
		if _, err = s.actionAdapterFor(snapshot.Binding, state == shopaction.Compensating, snapshot.DaypassBuyer); err != nil {
			return false, infraerrors.Conflict("SHOP_INTEGRATION_UNAVAILABLE", "原集成配置不可用，请先恢复同一版本的集成")
		}
		_, err = tx.Exec(ctx, `UPDATE shop_order_actions SET status=$2,compensation_reason=$3,error_kind='',claim_revision=claim_revision+1,lease_until=NULL,next_attempt_at=now(),updated_at=now() WHERE order_id=$1`, id, state, reason)
		if err != nil {
			return false, err
		}
		return true, s.audit(ctx, id, fmt.Sprintf("SHOP_ACTION_%s_%d", in.Action, row.ClaimRevision+1), fmt.Sprintf("admin:%d", adminID), map[string]any{"action_id": row.ActionKey, "claim_revision": row.ClaimRevision + 1})
	})
	if err != nil {
		return nil, err
	}
	return s.Order(ctx, id, adminID, true)
}

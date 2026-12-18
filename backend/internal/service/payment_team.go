package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type teamRechargeOrder struct {
	teamID  int64
	actorID int64
}

func (s *PaymentService) CreateTeamRechargeOrder(ctx context.Context, teamID, actorID int64, req CreateOrderRequest) (*CreateOrderResponse, error) {
	if req.CouponCode != "" || req.CouponRevision != "" || req.OpenID != "" {
		return nil, infraerrors.BadRequest("INVALID_TEAM_RECHARGE", "team recharge does not accept coupons or personal payment credentials")
	}
	team := &teamRechargeOrder{teamID: teamID, actorID: actorID}
	principal, err := team.authorize(ctx, s.entClient, false)
	if err != nil {
		return nil, err
	}
	cfg, err := s.configService.GetPaymentConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, infraerrors.Forbidden("PAYMENT_DISABLED", "payment system is disabled")
	}
	req.UserID, req.OrderType, req.PlanID, req.SubscriptionID = principal, payment.OrderTypeBalance, 0, 0
	req.PaymentType = NormalizeVisibleMethod(req.PaymentType)
	return s.createOrderWithConfig(ctx, req, cfg, &createOrderOptions{team: team})
}

func (s *PaymentService) ListTeamRechargeOrders(ctx context.Context, teamID, actorID, after int64, limit int) ([]*dbent.PaymentOrder, error) {
	var principal int64
	err := scanTeamPaymentRow(ctx, s.entClient, &principal, `SELECT t.principal_user_id FROM teams t
	 JOIN team_members m ON m.team_id=t.id JOIN users u ON u.id=m.user_id
	 WHERE t.id=$1 AND m.user_id=$2 AND m.status='active' AND m.role IN ('owner','admin')
	 AND u.status='active' AND u.deleted_at IS NULL`, teamID, actorID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTeamForbidden
	}
	if err != nil {
		return nil, err
	}
	return s.entClient.PaymentOrder.Query().Where(paymentorder.UserIDEQ(principal), paymentorder.IDGT(after), func(q *entsql.Selector) {
		p := entsql.Table("team_payment_orders")
		q.Where(entsql.Exists(entsql.Select(p.C("order_id")).From(p).
			Where(entsql.ColumnsEQ(p.C("order_id"), q.C(paymentorder.FieldID))).Where(entsql.EQ(p.C("team_id"), teamID))))
	}).WithInvoiceRequest().Order(paymentorder.ByID()).Limit(limit).All(ctx)
}

func (o *teamRechargeOrder) authorize(ctx context.Context, client *dbent.Client, lock bool) (int64, error) {
	// Mutations of team status/roles serialize on this row. Check permissions
	// in a separate statement AFTER acquiring it, not in the lock snapshot.
	if lock {
		var id int64
		err := scanTeamPaymentRow(ctx, client, &id, `SELECT id FROM teams WHERE id=$1 FOR NO KEY UPDATE`, o.teamID)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrTeamForbidden
		}
		if err != nil {
			return 0, err
		}
	}
	var principal int64
	err := scanTeamPaymentRow(ctx, client, &principal, `SELECT t.principal_user_id FROM teams t
	 JOIN team_members m ON m.team_id=t.id JOIN users u ON u.id=m.user_id
	 WHERE t.id=$1 AND t.status='active' AND m.user_id=$2 AND m.status='active' AND m.role IN ('owner','admin')
	 AND u.status='active' AND u.deleted_at IS NULL`, o.teamID, o.actorID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrTeamForbidden
	}
	return principal, err
}

func validateTeamRechargeOption(cfg *PaymentConfig, amount float64) error {
	if cfg.RechargeOptionsInvalid {
		return ErrPurchaseRulesUnavailable
	}
	if len(EnabledRechargeOptionsForCheckout(cfg.RechargeOptions)) == 0 {
		return nil
	}
	option, found := rechargeOptionForAmount(cfg.RechargeOptions, amount)
	if !found {
		return infraerrors.BadRequest("INVALID_RECHARGE_OPTION", "team recharge requires an enabled public recharge option")
	}
	return validateTeamRechargeAudience(option.PurchaseRules)
}

func validateTeamRechargeAudience(rules *PurchaseRules) error {
	normalized, err := normalizePurchaseRules(rules)
	if err != nil {
		return ErrPurchaseRulesUnavailable
	}
	if normalized != nil && len(normalized.VisibleUserIDs) > 0 {
		return ErrPurchaseNotAllowed
	}
	return nil
}

func stripTeamRechargePersonalEntitlements(snapshot map[string]any) {
	entitlements, ok := snapshot["entitlements"].(map[string]any)
	if !ok {
		entitlements = make(map[string]any)
		snapshot["entitlements"] = entitlements
	}
	entitlements["concurrency"] = 0
	entitlements["reset_cards"] = 0
	entitlements["reset_card_count"] = 0
}

func scanTeamPaymentRow(ctx context.Context, client *dbent.Client, dest any, query string, args ...any) error {
	rows, err := client.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	return rows.Scan(dest)
}

func paymentOrderUsesTeamPrincipal(ctx context.Context, client *dbent.Client, userID int64) (bool, error) {
	// The alternate test-store dialect has no team schema.
	if client.Driver().Dialect() != dialect.Postgres {
		return false, nil
	}
	var found bool
	err := scanTeamPaymentRow(ctx, client, &found, `SELECT EXISTS(SELECT 1 FROM team_principals WHERE user_id=$1)`, userID)
	return found, err
}

func canAccessPaymentOrder(ctx context.Context, client *dbent.Client, order *dbent.PaymentOrder, actorID int64) (bool, bool, error) {
	return checkPaymentOrderAccess(ctx, client, order, actorID, false)
}

// Call with the payment order already locked. Team governance mutates under
// the team row lock; recheck membership after acquiring it in that lock order.
func checkLockedPaymentOrderAccess(ctx context.Context, client *dbent.Client, order *dbent.PaymentOrder, actorID int64) (bool, bool, error) {
	return checkPaymentOrderAccess(ctx, client, order, actorID, true)
}

func checkPaymentOrderAccess(ctx context.Context, client *dbent.Client, order *dbent.PaymentOrder, actorID int64, lockTeam bool) (allowed, team bool, err error) {
	team, err = paymentOrderUsesTeamPrincipal(ctx, client, order.UserID)
	if err != nil {
		return false, false, fmt.Errorf("classify payment order owner: %w", err)
	}
	if !team {
		return actorID > 0 && order.UserID == actorID, false, nil
	}
	if actorID <= 0 {
		return false, true, nil
	}
	if lockTeam {
		var id int64
		err = scanTeamPaymentRow(ctx, client, &id, `SELECT t.id FROM team_payment_orders p
		 JOIN teams t ON t.id=p.team_id AND t.principal_user_id=$2 WHERE p.order_id=$1 FOR NO KEY UPDATE OF t`, order.ID, order.UserID)
		if errors.Is(err, sql.ErrNoRows) {
			return false, true, nil
		}
		if err != nil {
			return false, true, err
		}
	}
	err = scanTeamPaymentRow(ctx, client, &allowed, `SELECT EXISTS(SELECT 1 FROM team_payment_orders p
	 JOIN teams t ON t.id=p.team_id JOIN team_members m ON m.team_id=t.id JOIN users u ON u.id=m.user_id
	 WHERE p.order_id=$1 AND t.principal_user_id=$2 AND m.user_id=$3 AND m.status='active' AND m.role IN ('owner','admin')
	 AND u.status='active' AND u.deleted_at IS NULL)`, order.ID, order.UserID, actorID)
	return allowed, true, err
}

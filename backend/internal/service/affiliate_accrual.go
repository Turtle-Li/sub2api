package service

import (
	"context"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"math"
	"time"
)

type AffiliateAccrual struct {
	InviterID, InviteeID        int64
	Amount, PerInviteeCap       float64
	FreezeHours                 int
	SourceType                  string
	SourceOrderID, SourceTeamID *int64
	InitiatorID                 int64
}

func (s *AffiliateService) freezeHours(ctx context.Context) int {
	if s.settingService == nil {
		return AffiliateRebateFreezeHoursDefault
	}
	return s.settingService.GetAffiliateRebateFreezeHours(ctx)
}

func (s *AffiliateService) AdminRebateEnabled(ctx context.Context) bool {
	return s != nil && s.settingService != nil && s.IsEnabled(ctx) && s.settingService.IsAffiliateAdminRechargeEnabled(ctx)
}

// PlanAffiliateAccrual shares attribution and pricing across Ent and team wallet transactions.
// The repository checks membership and caps the amount under lock.
func (s *AffiliateService) PlanAffiliateAccrual(ctx context.Context, invitee, inviter *AffiliateSummary, base float64, a AffiliateAccrual) (AffiliateAccrual, string) {
	a.InviterID, a.InviteeID = inviter.UserID, invitee.UserID
	if a.InviterID == a.InviteeID || a.InviterID == a.InitiatorID {
		return a, "self_invite"
	}
	if s.settingService != nil {
		if days := s.settingService.GetAffiliateRebateDurationDays(ctx); days > 0 && time.Now().After(invitee.CreatedAt.AddDate(0, 0, days)) {
			return a, "expired"
		}
		a.PerInviteeCap = s.settingService.GetAffiliateRebatePerInviteeCap(ctx)
	}
	a.FreezeHours = s.freezeHours(ctx)
	a.Amount = roundTo(base*(s.resolveRebateRatePercent(ctx, inviter)/100), 8)
	return a, ""
}

func (s *AffiliateService) AccruePersonalRebate(ctx context.Context, uid int64, base float64, source string) (float64, error) {
	amount, _, err := s.accrueRebate(ctx, uid, base, AffiliateAccrual{SourceType: source})
	return amount, err
}

func (s *AffiliateService) accrueRebate(ctx context.Context, uid int64, base float64, a AffiliateAccrual) (float64, string, error) {
	if s == nil || s.repo == nil || uid <= 0 || base <= 0 || math.IsNaN(base) || math.IsInf(base, 0) || !s.IsEnabled(ctx) {
		return 0, "disabled", nil
	}
	invitee, err := s.repo.EnsureUserAffiliate(ctx, uid)
	if err != nil {
		return 0, "", err
	}
	if invitee.InviterID == nil || *invitee.InviterID <= 0 {
		return 0, "no_inviter", nil
	}
	inviter, err := s.repo.EnsureUserAffiliate(ctx, *invitee.InviterID)
	if err != nil {
		return 0, "", err
	}
	a, reason := s.PlanAffiliateAccrual(ctx, invitee, inviter, base, a)
	if reason != "" || a.Amount <= 0 {
		return 0, reason, nil
	}
	amount, reason, err := s.repo.AccrueQuotaWithSource(ctx, a)
	if err == nil && amount > 0 && a.FreezeHours == 0 {
		s.AffiliateBalanceCredited(ctx, a.InviterID)
	}
	return amount, reason, err
}

// AffiliateBalanceCredited must run after a raw SQL commit. Ent callers register a commit hook.
func (s *AffiliateService) AffiliateBalanceCredited(ctx context.Context, uid int64) {
	invalidate := func() { s.invalidateAffiliateCaches(context.WithoutCancel(ctx), uid) }
	if tx := dbent.TxFromContext(ctx); tx != nil {
		tx.OnCommit(func(next dbent.Committer) dbent.Committer {
			return dbent.CommitFunc(func(ctx context.Context, tx *dbent.Tx) error {
				if err := next.Commit(ctx, tx); err != nil {
					return err
				}
				invalidate()
				return nil
			})
		})
	} else {
		invalidate()
	}
}

func (s *AffiliateService) settle(ctx context.Context, uid int64, limit int) (int, error) {
	n, ids, err := s.repo.SettleFrozenQuotas(ctx, uid, limit)
	if err == nil {
		for _, id := range ids {
			s.AffiliateBalanceCredited(ctx, id)
		}
	}
	return n, err
}
func (s *AffiliateService) SettleUserMaturedFrozenQuota(ctx context.Context, uid int64) error {
	if s == nil || s.repo == nil || uid <= 0 {
		return ErrAffiliateProfileNotFound
	}
	for {
		n, err := s.settle(ctx, uid, 200)
		if err != nil || n < 200 {
			return err
		}
	}
}
func (s *AffiliateService) SettleDueFrozenQuotasBatch(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	return s.settle(ctx, 0, limit)
}
func (s *AffiliateService) ClawbackFrozenRebateForOrderTx(ctx context.Context, orderID int64, total, paid float64, full bool) error {
	return s.repo.ClawbackFrozenRebateForOrderTx(ctx, orderID, total, paid, full)
}

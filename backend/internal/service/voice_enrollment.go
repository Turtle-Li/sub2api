package service

import (
	"context"
	"errors"
	"time"
)

type VoiceSlot struct {
	Description                                string
	MaxCustomVoices                            int // effective user entitlement at admission, not the wallet fallback
	UserID, BillingUserID, LedgerID            int64
	TeamID                                     *int64
	Wallet                                     AudioStudioWalletConfig
	Operation, PublicID, Model, Name, Language string
	EligibleIDs                                []int64
	SettlementCost                             float64
}

func (v VoiceSlot) EffectiveBillingUserID() int64 {
	if v.BillingUserID > 0 {
		return v.BillingUserID
	}
	return v.UserID
}

// APIKeyVoiceAdmission uses the same quota and store as the bound Web/CLI
// resolver. The existing handler wiring accepts a limit-only callback, so
// carry the optional store alongside that lookup for this request only.
type APIKeyVoiceAdmission struct {
	Limit        int
	Store        VoiceEnrollmentStore
	AccountLimit int
}

type voiceAdmissionKey struct{}

func ResolveAPIKeyVoiceAdmission(ctx context.Context, userID int64, resolve func(context.Context, int64) (int, error)) (APIKeyVoiceAdmission, error) {
	admission := APIKeyVoiceAdmission{Limit: -1, AccountLimit: VoiceAccountHardLimit}
	if resolve == nil {
		return admission, nil
	}
	limit, err := resolve(context.WithValue(ctx, voiceAdmissionKey{}, &admission), userID)
	admission.Limit = limit
	return admission, err
}

func (s *CreativeCapabilityService) MaxCustomVoices(ctx context.Context, userID int64, w AudioStudioWalletConfig) (int, error) {
	if admission, ok := ctx.Value(voiceAdmissionKey{}).(*APIKeyVoiceAdmission); ok && s != nil {
		admission.Store = s.voices
		if w.AccountVoiceSoftLimit > 0 {
			admission.AccountLimit = min(VoiceAccountHardLimit, w.AccountVoiceSoftLimit)
		}
	}
	if s == nil || s.membership == nil {
		return w.MaxVoicesPerUser, nil
	}
	m, err := s.membership.Get(ctx, userID)
	if err != nil {
		return 0, err
	}
	if m != nil {
		for _, tier := range m.Tiers {
			if tier.Level == m.Level {
				if tier.MaxCustomVoices != nil {
					return *tier.MaxCustomVoices, nil
				}
				return DefaultMaxCustomVoices(m.Level), nil
			}
		}
	}
	return 0, errors.New("current membership tier unavailable")
}

type MemberTeamVoiceStatus struct {
	InActiveTeam      bool
	TeamID            int64
	TeamName          string
	TeamRole          string
	TeamBaseMaxVoices int
	TeamMaxVoices     int
	TeamUsedVoices    int
	TeamReservedCount int
	ApprovedRemaining int
}

func (s *MemberTeamVoiceStatus) CanEnrollForTeam() bool {
	if s == nil || !s.InActiveTeam {
		return false
	}
	if s.ApprovedRemaining > 0 {
		return true
	}
	return (s.TeamRole == "owner" || s.TeamRole == "admin") && (s.TeamUsedVoices+s.TeamReservedCount < s.TeamMaxVoices)
}

type VoiceEnrollmentStore interface {
	VoiceCounts(context.Context, int64, []int64) (int, map[int64]int, error)
	ReserveVoice(context.Context, VoiceSlot) (int64, error)
	TransitionVoice(context.Context, int64, string, string, string, string) error
	DisableVoice(context.Context, int64, string, bool) error
}

// TeamVoiceEnrollmentLookup is an optional extension on VoiceEnrollmentStore for
// checking a member's active team voice quota & approved grant status.
type TeamVoiceEnrollmentLookup interface {
	TeamVoiceGrantStatus(ctx context.Context, userID int64) (*MemberTeamVoiceStatus, error)
}

// VoiceTransitionStatusStore is an optional extension on VoiceEnrollmentStore returning
// the actual persisted status (e.g. "disabled_locally" if the team was archived mid-flight).
type VoiceTransitionStatusStore interface {
	TransitionVoiceReturningStatus(ctx context.Context, user int64, op, from, to, upstream string) (string, error)
}

func (s *APIKeyService) AudioWalletIdentity(ctx context.Context, u *User, g *Group) (*APIKey, error) {
	if s == nil || u == nil || u.ID <= 0 || g == nil || !g.IsActive() || g.SubscriptionType != SubscriptionTypeStandard || !u.CanBindGroup(g.ID, g.IsExclusive) {
		return nil, ErrGroupNotAllowed
	}
	r, ok := s.apiKeyRepo.(interface {
		EnsureAudioLedgerID(context.Context, int64, int64) (int64, error)
	})
	if !ok {
		return nil, ErrAudioWalletUnavailable
	}
	id, err := r.EnsureAudioLedgerID(ctx, u.ID, g.ID)
	if err != nil {
		return nil, err
	}
	if id <= 0 {
		return nil, ErrAudioWalletUnavailable
	}
	return &APIKey{ID: id, UserID: u.ID, User: u, GroupID: &g.ID, Group: g, Status: StatusActive}, nil
}
func (s *OpenAIGatewayService) EnrollmentSettlement(w AudioStudioWalletConfig) (float64, string, error) {
	if s == nil || s.billingService == nil {
		return 0, "", ErrAudioWalletUnavailable
	}
	p := s.billingService.currentCurrencyPolicy()
	amount := w.VoiceEnrollmentPrice
	if p.SettlementCurrency != w.VoiceEnrollmentCurrency {
		if p.USDToCNYRate <= 0 {
			return 0, "", ErrAudioWalletUnavailable
		}
		if p.SettlementCurrency == "CNY" {
			amount *= p.USDToCNYRate
		} else {
			amount /= p.USDToCNYRate
		}
	}
	return amount, p.SettlementCurrency, nil
}

// ResolveVoiceEnrollmentCharge returns the current settlement charge and configured
// voice enrollment price for API-key enrollment endpoints. When settingService or
// billingService is unavailable (e.g. minimal unit tests), it returns zero charge.
func (s *OpenAIGatewayService) ResolveVoiceEnrollmentCharge(ctx context.Context) (settlementCost float64, settlementCurrency string, configuredPrice float64, configuredCurrency string, err error) {
	if s == nil || s.settingService == nil {
		return 0, "", 0, "", nil
	}
	w, err := s.settingService.AudioStudioWalletConfig(ctx)
	if err != nil {
		return 0, "", 0, "", err
	}
	configuredPrice = w.VoiceEnrollmentPrice
	configuredCurrency = w.VoiceEnrollmentCurrency
	if configuredPrice <= 0 {
		return 0, configuredCurrency, 0, configuredCurrency, nil
	}
	if s.billingService == nil {
		return configuredPrice, configuredCurrency, configuredPrice, configuredCurrency, nil
	}
	amt, cur, err := s.EnrollmentSettlement(w)
	if err != nil {
		return 0, "", 0, "", err
	}
	return amt, cur, configuredPrice, configuredCurrency, nil
}
func (s *OpenAIGatewayService) BillVoiceEnrollment(ctx context.Context, key *APIKey, a *Account, op string, amount float64, currency string) error {
	if key == nil || key.ID <= 0 || key.User == nil || key.GroupID == nil || a == nil || a.ID <= 0 || op == "" || s.usageBillingRepo == nil || s.usageLogRepo == nil {
		return errors.New("enrollment settlement unavailable")
	}
	mode := "voice_enrollment"
	log := &UsageLog{UserID: ResolveUsageLogActorUserID(key, key.User), GroupID: key.GroupID, APIKeyID: key.ID, AccountID: a.ID, RequestID: op, Model: mode, MediaType: &mode, BillingMode: &mode, Currency: currency, ActualCost: amount, TotalCost: amount, RateMultiplier: 1, CreatedAt: time.Now()}
	cost := &CostBreakdown{ActualCost: amount, TotalCost: amount, BillingMode: mode, settlementCurrency: currency}
	_, err := applyUsageBilling(WithPermanentMediaFunding(ctx), op, log, &postUsageBillingParams{APIKey: key, User: key.User, Account: a, Cost: cost, AccountRateMultiplier: a.BillingRateMultiplier(), Platform: a.Platform, DisallowBonusBalance: true}, s.billingDeps(), s.usageBillingRepo)
	if err != nil {
		return err
	}
	_, err = s.usageLogRepo.Create(ctx, log)
	return err
}

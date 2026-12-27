package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const audioStudioWalletSetting = "audio_studio_wallet"

var (
	ErrAudioWalletConfig       = infraerrors.BadRequest("AUDIO_STUDIO_WALLET_INVALID", "Invalid audio wallet configuration")
	ErrAudioWalletChanged      = infraerrors.Conflict("AUDIO_STUDIO_WALLET_CHANGED", "Audio wallet changed; reload before saving")
	ErrAudioWalletUnavailable  = infraerrors.New(503, "AUDIO_STUDIO_WALLET_UNAVAILABLE", "Audio wallet is unavailable")
	ErrVoiceAccountUnavailable = infraerrors.New(503, "CUSTOM_VOICE_ACCOUNT_UNAVAILABLE", "Bound voice account unavailable")
	ErrVoiceQuota              = infraerrors.New(422, "VOICE_QUOTA_EXCEEDED", "Active voice quota exceeded")
	ErrVoiceCapacity           = infraerrors.New(503, "VOICE_ACCOUNT_CAPACITY_EXHAUSTED", "No enrollment slots available")
	ErrVoiceRate               = infraerrors.New(429, "VOICE_ENROLL_RATE_LIMIT", "Enrollment rate limit exceeded")
)

type AudioStudioWalletConfig struct {
	GroupID                 int64    `json:"group_id"`
	AccountIDs              []int64  `json:"account_ids"`
	VoiceEnrollmentPrice    float64  `json:"voice_enrollment_price"`
	VoiceEnrollmentCurrency string   `json:"voice_enrollment_currency"`
	MaxVoicesPerUser        int      `json:"max_voices_per_user"`
	AccountVoiceSoftLimit   int      `json:"account_voice_soft_limit"`
	BGMAllowedModels        []string `json:"bgm_allowed_models,omitempty"`
}

func DefaultAudioWallet() AudioStudioWalletConfig {
	return AudioStudioWalletConfig{AccountIDs: []int64{}, VoiceEnrollmentCurrency: "USD", MaxVoicesPerUser: 1, AccountVoiceSoftLimit: 800}
}
func (w *AudioStudioWalletConfig) UnmarshalJSON(b []byte) error {
	type config AudioStudioWalletConfig
	c := config(DefaultAudioWallet())
	if err := json.Unmarshal(b, &c); err != nil {
		return err
	}
	*w = AudioStudioWalletConfig(c)
	return nil
}
func (w AudioStudioWalletConfig) normalized() (AudioStudioWalletConfig, error) {
	if w.GroupID < 0 || len(w.AccountIDs) > 32 || (w.GroupID == 0 && len(w.AccountIDs) > 0) || w.MaxVoicesPerUser < 1 || w.MaxVoicesPerUser > 100 || w.AccountVoiceSoftLimit < 1 || w.AccountVoiceSoftLimit > 1000 || (w.VoiceEnrollmentCurrency != "USD" && w.VoiceEnrollmentCurrency != "CNY") || math.IsNaN(w.VoiceEnrollmentPrice) || math.IsInf(w.VoiceEnrollmentPrice, 0) || w.VoiceEnrollmentPrice < 0 || w.VoiceEnrollmentPrice >= 1e12 || math.Round(w.VoiceEnrollmentPrice*1e6)/1e6 != w.VoiceEnrollmentPrice {
		return w, ErrAudioWalletConfig
	}
	w.AccountIDs = append([]int64{}, w.AccountIDs...)
	slices.Sort(w.AccountIDs)
	for i, id := range w.AccountIDs {
		if id <= 0 || i > 0 && id == w.AccountIDs[i-1] {
			return w, ErrAudioWalletConfig
		}
	}
	if len(w.BGMAllowedModels) > 32 {
		return w, ErrAudioWalletConfig
	}
	if len(w.BGMAllowedModels) > 0 {
		seen := make(map[string]struct{}, len(w.BGMAllowedModels))
		clean := make([]string, 0, len(w.BGMAllowedModels))
		for _, raw := range w.BGMAllowedModels {
			id := strings.ToLower(strings.TrimSpace(raw))
			if id == "" {
				continue
			}
			if !mediaStudioModelID.MatchString(id) {
				return w, ErrAudioWalletConfig
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			clean = append(clean, id)
		}
		if len(clean) == 0 {
			w.BGMAllowedModels = nil
		} else {
			w.BGMAllowedModels = clean
		}
	} else {
		w.BGMAllowedModels = nil
	}
	return w, nil
}
func (s *SettingService) audioWallet(ctx context.Context) (AudioStudioWalletConfig, string, error) {
	w := DefaultAudioWallet()
	raw, err := s.settingRepo.GetValue(ctx, audioStudioWalletSetting)
	if errors.Is(err, ErrSettingNotFound) {
		return w, "", nil
	}
	if err != nil {
		return w, "", err
	}
	if err = json.Unmarshal([]byte(raw), &w); err != nil {
		return w, "", err
	}
	w, err = w.normalized()
	return w, raw, err
}
func (s *SettingService) AudioStudioWalletConfig(ctx context.Context) (AudioStudioWalletConfig, error) {
	w, _, err := s.audioWallet(ctx)
	return w, err
}
func (s *SettingService) SetAudioStudioWalletConfig(ctx context.Context, expected, w AudioStudioWalletConfig) (AudioStudioWalletConfig, error) {
	w, err := w.normalized()
	if err != nil {
		return w, err
	}
	expected, err = expected.normalized()
	if err != nil {
		return w, err
	}
	current, raw, err := s.audioWallet(ctx)
	if err != nil {
		return w, err
	}
	if !reflect.DeepEqual(expected, current) {
		return w, ErrAudioWalletChanged
	}
	repo, ok := s.settingRepo.(interface {
		CompareAndSet(context.Context, string, string, string) (bool, error)
	})
	if !ok {
		return w, ErrAudioWalletUnavailable
	}
	b, err := json.Marshal(w)
	if err != nil {
		return w, err
	}
	ok, err = repo.CompareAndSet(ctx, audioStudioWalletSetting, raw, string(b))
	if err == nil && !ok {
		err = ErrAudioWalletChanged
	}
	return w, err
}

// Explicit account IDs replace (never extend) a group's schedulable pool.
func (s *OpenAIGatewayService) AudioWalletPool(ctx context.Context, keys *APIKeyService, w AudioStudioWalletConfig) (*Group, []*Account, error) {
	if w.GroupID <= 0 || keys == nil || keys.groupRepo == nil || s == nil || s.accountRepo == nil {
		return nil, nil, ErrAudioWalletUnavailable
	}
	g, err := keys.groupRepo.GetByID(ctx, w.GroupID)
	if err != nil {
		return nil, nil, err
	}
	if g == nil || !g.IsActive() || g.SubscriptionType != SubscriptionTypeStandard || !slices.Contains([]string{PlatformOpenAI, PlatformComposite, PlatformGemini, PlatformGrok}, g.Platform) {
		return nil, nil, ErrAudioWalletConfig
	}
	var pool []*Account
	if len(w.AccountIDs) > 0 {
		pool, err = s.accountRepo.GetByIDs(ctx, w.AccountIDs)
		if err == nil && len(pool) != len(w.AccountIDs) {
			return nil, nil, ErrAudioWalletConfig
		}
	} else {
		var accounts []Account
		accounts, err = s.accountRepo.ListSchedulableByGroupID(ctx, g.ID)
		for i := range accounts {
			pool = append(pool, &accounts[i])
		}
	}
	if err != nil {
		return nil, nil, err
	}
	healthy := make([]*Account, 0, len(pool))
	for _, a := range pool {
		if a == nil || a.IsPaidFallback() || !slices.Contains([]string{PlatformOpenAI, PlatformGemini, PlatformGrok}, a.Platform) || g.Platform != PlatformComposite && a.Platform != g.Platform {
			if len(w.AccountIDs) > 0 {
				return nil, nil, ErrAudioWalletConfig
			}
			continue
		}
		if a.IsSchedulable() {
			healthy = append(healthy, a)
		}
	}
	return g, healthy, nil
}

// Legacy key-owned voices remain governed by the caller's group. Wallet
// enrollments additionally require the original account in the current wallet.
func (s *OpenAIGatewayService) CheckWalletVoiceBinding(ctx context.Context, keys *APIKeyService, voice *UserCustomVoice) error {
	if voice == nil || !voice.WalletEnrollment {
		return nil
	}
	if s == nil || s.settingService == nil {
		return ErrVoiceAccountUnavailable
	}
	w, err := s.settingService.AudioStudioWalletConfig(ctx)
	if err != nil {
		return err
	}
	_, pool, err := s.AudioWalletPool(ctx, keys, w)
	if err != nil || !slices.ContainsFunc(pool, func(a *Account) bool { return a.ID == voice.AccountID }) {
		return ErrVoiceAccountUnavailable
	}
	return nil
}

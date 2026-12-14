package service

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
)

// IsAudioWalletTTSModel identifies batch speech synthesis; realtime and
// transcription have different metering units and cannot use this wallet.
func IsAudioWalletTTSModel(model string) bool {
	id := strings.ToLower(strings.TrimSpace(model))
	for _, other := range []string{"realtime", "transcribe", "whisper", "stt"} {
		if strings.Contains(id, other) {
			return false
		}
	}
	return mediaStudioModelID.MatchString(id) && (slices.Contains(strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == '/' }), "tts") || strings.Contains(id, "cosyvoice") || strings.HasPrefix(id, "speech-"))
}

func (s *OpenAIGatewayService) AudioModelPool(ctx context.Context, g *Group, as []*Account, model string, kind MediaStudioKind) []*Account {
	if g == nil || !IsAudioWalletTTSModel(model) || !mediaStudioModelID.MatchString(model) || !g.ModelAllowlist.Allows(model) {
		return nil
	}
	var out []*Account
	for _, a := range as {
		if a == nil || !slices.Contains([]string{PlatformOpenAI, PlatformGemini, PlatformGrok}, a.Platform) || a.IsPaidFallback() || !a.IsSchedulable() || g.Platform != PlatformComposite && g.Platform != a.Platform {
			continue
		}
		if !slices.Contains(audioWalletModelIDs(g, a), model) {
			continue
		}
		if kind == MediaStudioVoiceClone && (a.IsShadow() || !IsDashScopeTTSAccount(a, a.GetMappedModel(model))) {
			continue
		}
		if a.Platform == PlatformGemini && !IsGeminiInteractionsAccount(a) {
			continue
		}
		if s.CompositePoolAttemptChannelRestricted(WithResolvedTargetPlatform(ctx, a.Platform), &g.ID, a, model, false) {
			continue
		}
		out = append(out, a)
	}
	return out
}
func audioWalletModelIDs(g *Group, a *Account) []string {
	ids := []string{}
	for m := range a.GetModelMapping() {
		if IsAudioWalletTTSModel(m) && mediaStudioModelID.MatchString(m) && g.ModelAllowlist.Allows(m) {
			ids = append(ids, m)
		}
	}
	for _, m := range g.ModelAllowlist.Models {
		if IsAudioWalletTTSModel(m) && a.IsModelSupported(m) && mediaStudioModelID.MatchString(m) {
			ids = append(ids, m)
		}
	}
	if len(a.GetModelMapping()) == 0 {
		var defaults []string
		switch a.Platform {
		case PlatformOpenAI:
			if IsDashScopeTTSAccount(a, "qwen3-tts-flash") {
				defaults = []string{"qwen3-tts-flash", "qwen3-tts-vc", "qwen-audio-3.1-tts-plus"}
			} else {
				defaults = []string{"tts-1", "tts-1-hd", "gpt-4o-mini-tts"}
			}
		case PlatformGemini:
			defaults = []string{"gemini-3.8-flash-tts", "gemini-3.8-flash-lite-tts"}
		case PlatformGrok:
			defaults = []string{"grok-tts"}
		}
		for _, m := range defaults {
			if g.ModelAllowlist.Allows(m) {
				ids = append(ids, m)
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}
func (s *OpenAIGatewayService) AudioCharQuote(ctx context.Context, user *User, g *Group, account *Account, model, upstream string, mapping ChannelMappingResult, chars int) (float64, string, error) {
	if s == nil || s.billingService == nil || g == nil || user == nil || chars <= 0 {
		return 0, "", ErrAudioWalletUnavailable
	}
	key := &APIKey{User: user, UserID: user.ID, Group: g, GroupID: &g.ID}
	rate := s.ResolveUserGroupRateMultiplier(ctx, user.ID, g.ID, g.RateMultiplier)
	result := &OpenAIForwardResult{Model: model, UpstreamModel: upstream, AudioUsage: &AudioUsage{Mode: "tts", DurationOrUnits: float64(chars) / 1e6}}
	models := s.openAIUsagePricingModels(ctx, &OpenAIRecordUsageInput{Result: result, APIKey: key, Account: account, ChannelUsageFields: mapping.ToUsageFields(model, upstream)})
	cost, err := s.calculateOpenAIRecordUsageCost(ctx, result, key, models, rate, rate, rate, rate, UsageTokens{}, "", nil, false, time.Now())
	if err != nil {
		return 0, "", err
	}
	if cost == nil {
		return 0, "", ErrAudioWalletUnavailable
	}
	return cost.ActualCost, s.billingService.SettlementCurrency(), nil
}
func (s *CreativeCapabilityService) audioCapabilities(ctx context.Context, u *User, policy MediaStudioPolicy) (map[string]any, map[string]any, error) {
	w, err := s.settings.AudioStudioWalletConfig(ctx)
	if err != nil {
		return nil, nil, err
	}
	audio := map[string]any{"enabled": false, "delegable": false, "read_only_in_cli": false, "operations": []string{"quote", "create"}, "models": []CreativeCapabilityModel{}}
	limit, err := s.MaxCustomVoices(ctx, u.ID, w)
	if err != nil {
		return nil, nil, err
	}
	voice := map[string]any{"enabled": false, "delegable": false, "read_only_in_cli": false, "operations": []string{"list", "get", "quote", "enroll", "update", "delete"}, "max_voices_per_user": limit, "enrollment_price": w.VoiceEnrollmentPrice, "enrollment_currency": w.VoiceEnrollmentCurrency, "models": []CreativeCapabilityModel{}}
	if w.GroupID == 0 {
		return audio, voice, nil
	}
	g, pool, err := s.video.AudioWalletPool(ctx, s.keys, w)
	if errors.Is(err, ErrAudioWalletConfig) || errors.Is(err, ErrGroupNotFound) {
		return audio, voice, nil
	}
	if err != nil {
		return nil, nil, err
	}
	bound := u != nil && u.CanBindGroup(g.ID, g.IsExclusive)
	ids := []string{}
	for _, a := range pool {
		ids = append(ids, audioWalletModelIDs(g, a)...)
	}
	slices.Sort(ids)
	for _, m := range slices.Compact(ids) {
		for _, kind := range []MediaStudioKind{MediaStudioAudio, MediaStudioVoiceClone} {
			p := policy.Model(kind, m)
			matched := s.video.AudioModelPool(ctx, g, pool, m, kind)
			if p.Disabled || len(matched) == 0 {
				continue
			}
			module := audio
			if kind == MediaStudioVoiceClone {
				module = voice
			}
			module["enabled"] = true
			module["delegable"] = bound
			entry := CreativeCapabilityModel{
				ID:             strings.TrimSpace(m),
				Provider:       matched[0].Platform,
				OfficialPrices: p.OfficialPrices,
				Delegable:      bound,
			}
			if kind == MediaStudioAudio {
				upstream := matched[0].GetMappedModel(entry.ID)
				if strings.TrimSpace(upstream) == "" {
					upstream = entry.ID
				}
				mapping, _ := s.video.ResolveChannelMappingAndRestrict(ctx, &g.ID, entry.ID)
				if cost, currency, qErr := s.video.AudioCharQuote(ctx, u, g, matched[0], entry.ID, upstream, mapping, 10000); qErr == nil {
					v := math.Round(cost*1e6) / 1e6
					entry.UnitPrice = &v
					entry.Currency = currency
					entry.PriceUnit = "per_10k_chars"
				}
			} else {
				v := w.VoiceEnrollmentPrice
				entry.UnitPrice = &v
				entry.Currency = w.VoiceEnrollmentCurrency
				entry.PriceUnit = "per_voice"
			}
			enrichCapabilityModelGuide(kind, &entry)
			existing, _ := module["models"].([]CreativeCapabilityModel)
			module["models"] = append(existing, entry)
		}
	}
	if models, ok := audio["models"].([]CreativeCapabilityModel); ok {
		if def := selectDefaultCapabilityModel(models, ttsDefaultPriority); def != "" {
			audio["default_model"] = def
		}
	}
	if models, ok := voice["models"].([]CreativeCapabilityModel); ok {
		if def := selectDefaultCapabilityModel(models, voiceCloneDefaultPriority); def != "" {
			voice["default_model"] = def
		}
	}
	return audio, voice, nil
}

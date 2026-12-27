package service

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
)

// DefaultAudioTTSPricePerMillionChars returns the fallback USD/1M-chars TTS rate used by BillingService.
func DefaultAudioTTSPricePerMillionChars() float64 {
	return defaultAudioTTSPricePerMillionChars
}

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
	rate := s.ResolveUserGroupRateMultiplier(ctx, user.ID, g.ID, g.RateMultiplier)
	amount, currency, err := s.audioCharQuoteAtRate(ctx, user, g, account, model, upstream, mapping, chars, rate)
	if err != nil {
		return 0, "", err
	}
	return math.Round(amount*1e6) / 1e6, currency, nil
}

func (s *OpenAIGatewayService) audioCharQuoteAtRate(ctx context.Context, user *User, g *Group, account *Account, model, upstream string, mapping ChannelMappingResult, chars int, rate float64) (float64, string, error) {
	if s == nil || s.billingService == nil || g == nil || chars <= 0 {
		return 0, "", ErrAudioWalletUnavailable
	}
	key := &APIKey{Group: g, GroupID: &g.ID}
	if user != nil {
		key.User = user
		key.UserID = user.ID
	}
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
	audio := map[string]any{
		"enabled":          false,
		"delegable":        false,
		"read_only_in_cli": false,
		"operations":       []string{"voices", "quote", "create"},
		"system_voices":    AudioStudioSystemVoices(),
		"char_counting_rules": map[string]string{
			"qwen_han2_no_ssml": "千问 3.1 等 DashScope Qwen TTS 按汉字计 2 字符（不含 SSML 标签）",
			"unicode_rune":      "Gemini / 通用 TTS 按 Unicode 字符计 1 字符",
		},
		"models": []CreativeCapabilityModel{},
	}
	limit, err := s.MaxCustomVoices(ctx, u.ID, w)
	if err != nil {
		return nil, nil, err
	}
	used := 0
	if s.voices != nil && u != nil && u.ID > 0 {
		if cnt, _, countErr := s.voices.VoiceCounts(ctx, u.ID, nil); countErr == nil {
			used = cnt
		}
	}
	remaining := limit - used
	if remaining < 0 {
		remaining = 0
	}
	personalQuota := map[string]any{
		"max":       limit,
		"used":      used,
		"remaining": remaining,
	}
	quotas := map[string]any{
		"personal":             personalQuota,
		"default_enroll_scope": "personal",
		"supported_scopes":     []string{"auto", "team", "personal"},
	}
	defaultScope := "personal"
	if lookup, ok := s.voices.(TeamVoiceEnrollmentLookup); ok && u != nil && u.ID > 0 {
		if teamSt, tErr := lookup.TeamVoiceGrantStatus(ctx, u.ID); tErr == nil && teamSt != nil && teamSt.InActiveTeam {
			teamAvail := teamSt.TeamMaxVoices - teamSt.TeamUsedVoices - teamSt.TeamReservedCount
			if teamAvail < 0 {
				teamAvail = 0
			}
			canTeamEnroll := teamSt.CanEnrollForTeam()
			if canTeamEnroll {
				defaultScope = "team"
			}
			quotas["team"] = map[string]any{
				"team_id":            teamSt.TeamID,
				"team_name":          teamSt.TeamName,
				"role":               teamSt.TeamRole,
				"team_base_max":      teamSt.TeamBaseMaxVoices,
				"team_max":           teamSt.TeamMaxVoices,
				"team_used":          teamSt.TeamUsedVoices,
				"team_reserved":      teamSt.TeamReservedCount,
				"team_available":     teamAvail,
				"my_approved_grants": teamSt.ApprovedRemaining,
				"can_enroll":         canTeamEnroll,
			}
			quotas["default_enroll_scope"] = defaultScope
		}
	}
	voice := map[string]any{
		"enabled":              false,
		"delegable":            false,
		"read_only_in_cli":     false,
		"operations":           []string{"list", "get", "quote", "enroll", "update", "delete"},
		"max_voices_per_user":  limit,
		"max_voices":           limit,
		"used_voices":          used,
		"remaining_voices":     remaining,
		"personal_quota":       personalQuota,
		"quotas":               quotas,
		"default_enroll_scope": defaultScope,
		"supported_scopes":     []string{"auto", "team", "personal"},
		"enrollment_price":     w.VoiceEnrollmentPrice,
		"enrollment_currency":  w.VoiceEnrollmentCurrency,
		"models":               []CreativeCapabilityModel{},
	}
	if teamQuota, ok := quotas["team"]; ok {
		voice["team_quota"] = teamQuota
	}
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
				ID:        strings.TrimSpace(m),
				Provider:  matched[0].Platform,
				Delegable: bound,
			}
			if len(p.OfficialPrices) > 0 {
				entry.OfficialPrices = p.OfficialPrices
			}
			if kind == MediaStudioAudio {
				upstream := matched[0].GetMappedModel(entry.ID)
				if strings.TrimSpace(upstream) == "" {
					upstream = entry.ID
				}
				if IsDashScopeTTSAccount(matched[0], upstream) {
					entry.CharCountingRule = "qwen_han2_no_ssml"
				} else {
					entry.CharCountingRule = "unicode_rune"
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

// WalletVoiceCloneModels uses the same group, display policy and live provider
// checks as enrollment. An unavailable pool must not advertise stale models.
func (s *CreativeCapabilityService) WalletVoiceCloneModels(ctx context.Context, userID int64, w AudioStudioWalletConfig) ([]string, string) {
	ids := []string{}
	if s == nil || s.settings == nil || s.keys == nil || s.video == nil || w.GroupID <= 0 {
		return ids, ""
	}
	user, err := s.keys.GetActiveUserByID(ctx, userID)
	if err != nil {
		return ids, ""
	}
	g, pool, err := s.video.AudioWalletPool(ctx, s.keys, w)
	if err != nil || !user.CanBindGroup(g.ID, g.IsExclusive) {
		return ids, ""
	}
	snap, err := s.settings.CurrentMediaCatalogueDisplay(ctx)
	if err != nil {
		return ids, ""
	}
	var candidates []string
	for _, a := range pool {
		candidates = append(candidates, audioWalletModelIDs(g, a)...)
	}
	slices.Sort(candidates)
	var entries []CreativeCapabilityModel
	for _, id := range slices.Compact(candidates) {
		if !IsDashScopeQwenTTSModel(id) || snap.Models.Model(MediaStudioVoiceClone, id).Disabled || len(s.video.AudioModelPool(ctx, g, pool, id, MediaStudioVoiceClone)) == 0 {
			continue
		}
		ids = append(ids, id)
		entries = append(entries, CreativeCapabilityModel{ID: id, Delegable: true})
	}
	return ids, selectDefaultCapabilityModel(entries, voiceCloneDefaultPriority)
}

// WalletAudioStudioTTSModels returns the user's audio-wallet TTS models priced with
// the exact same AudioCharQuote pipeline used by /cli/v1/capabilities and /audio/tts/quote.
func (s *CreativeCapabilityService) WalletAudioStudioTTSModels(ctx context.Context, u *User) ([]AudioStudioModel, error) {
	if s == nil || s.settings == nil || s.video == nil || s.keys == nil || u == nil {
		return nil, nil
	}
	w, err := s.settings.AudioStudioWalletConfig(ctx)
	if err != nil || w.GroupID == 0 {
		return nil, err
	}
	policy, err := s.settings.MediaCatalogueDisplay(ctx)
	if err != nil {
		return nil, err
	}
	g, pool, err := s.video.AudioWalletPool(ctx, s.keys, w)
	if errors.Is(err, ErrAudioWalletConfig) || errors.Is(err, ErrGroupNotFound) || errors.Is(err, ErrAudioWalletUnavailable) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !u.CanBindGroup(g.ID, g.IsExclusive) {
		return nil, nil
	}
	ids := []string{}
	for _, a := range pool {
		ids = append(ids, audioWalletModelIDs(g, a)...)
	}
	slices.Sort(ids)
	out := make([]AudioStudioModel, 0, len(ids))
	for _, m := range slices.Compact(ids) {
		if policy.Models.Model(MediaStudioAudio, m).Disabled {
			continue
		}
		matched := s.video.AudioModelPool(ctx, g, pool, m, MediaStudioAudio)
		if len(matched) == 0 {
			continue
		}
		id := strings.TrimSpace(m)
		upstream := matched[0].GetMappedModel(id)
		if strings.TrimSpace(upstream) == "" {
			upstream = id
		}
		mapping, _ := s.video.ResolveChannelMappingAndRestrict(ctx, &g.ID, id)
		price1M, currency, qErr := s.video.AudioCharQuote(ctx, u, g, matched[0], id, upstream, mapping, 1_000_000)
		if qErr != nil {
			price1M = 0
		}
		provider := AudioStudioTTSProvider(id, matched[0].Platform)
		charMode := "unicode_rune"
		if IsDashScopeTTSAccount(matched[0], upstream) {
			charMode = "qwen_han2"
		}
		entry := AudioStudioModel{
			ID:                id,
			Name:              id,
			Provider:          provider,
			GroupID:           g.ID,
			GroupName:         g.Name,
			Platform:          g.Platform,
			PricePer1MChars:   math.Round(price1M*1e6) / 1e6,
			Currency:          currency,
			SupportsSpeed:     provider != "gemini",
			SupportsCustomVce: provider == "qwen" || provider == "grok",
			CharWeightMode:    charMode,
		}
		if entry.PricePer1MChars > 0 {
			per10k := math.Round((entry.PricePer1MChars/100.0)*1e6) / 1e6
			entry.UnitPrice = &per10k
			entry.PriceUnit = "per_10k_chars"
		}
		out = append(out, entry)
	}
	return out, nil
}

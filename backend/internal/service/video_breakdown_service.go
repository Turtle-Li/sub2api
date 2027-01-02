package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/google/uuid"
)

const breakdownMaxRunDuration = 30 * time.Minute

func (s *VideoBreakdownService) SetCharacterStore(store DigitalAssetStore) {
	s.characters = CharacterResolver{Store: store}
}

type VideoBreakdownService struct {
	characters        CharacterResolver
	cfg               config.VideoBreakdownConfig
	providers         []config.VideoBreakdownProviderConfig
	store             *breakdownStore
	media             *MediaToolsService
	admitted, running chan struct{}
	canvas            CreativeCanvasStore
	directory         func(context.Context, int64, *User) ([]VideoStudioModel, error)
	users             UserRepository
	accounts          AccountRepository
	billing           UsageBillingRepository
	billingCache      *BillingCacheService
}

func NewVideoBreakdownService(cfg *config.Config, rdb VideoBreakdownRedis, media *MediaToolsService, canvas CreativeCanvasStore, gateway *OpenAIGatewayService, keys *APIKeyService, settings *SettingService) *VideoBreakdownService {
	s := &VideoBreakdownService{cfg: cfg.VideoBreakdown, media: media}
	var err error
	s.providers, err = s.cfg.Resolve()
	s.cfg.ProvidersJSON = ""
	if err != nil {
		slog.Warn("video breakdown disabled: invalid configuration")
		s.cfg.Enabled = false
	}
	if !s.cfg.Enabled {
		return s
	}
	s.store = &breakdownStore{redis: rdb, ttl: time.Duration(s.cfg.JobTTLMinutes) * time.Minute, jobs: map[string]VideoBreakdownJob{}, receipts: map[string]string{}, counts: map[string]int{}}
	s.admitted = make(chan struct{}, s.cfg.MaxConcurrent+s.cfg.MaxQueue)
	s.running = make(chan struct{}, s.cfg.MaxConcurrent)
	if cfg.Gateway.CreativeCanvasEnabled {
		s.canvas = canvas
	}
	if cfg.Gateway.VideoStudioEnabled && gateway != nil && keys != nil && settings != nil {
		s.directory = func(ctx context.Context, uid int64, cliUser *User) ([]VideoStudioModel, error) {
			store := keys.VideoStudioStore()
			if store == nil {
				return nil, ErrBreakdownUnavailable
			}
			policy, e := settings.CurrentMediaCatalogueDisplay(ctx)
			if e != nil {
				return nil, e
			}
			var models []VideoStudioModel
			if cliUser != nil {
				if cliUser.ID != uid {
					return nil, ErrBreakdownUnavailable
				}
				models, e = gateway.CLIVideoDirectory(ctx, store, cliUser)
			} else {
				models, e = gateway.VideoStudioDirectory(ctx, store, uid, nil)
			}
			if e != nil {
				return nil, e
			}
			return policy.Models.VideoCatalogue(models), nil
		}
	}
	return s
}

func (s *VideoBreakdownService) SetBillingDeps(users UserRepository, accounts AccountRepository, billing UsageBillingRepository, cache *BillingCacheService) {
	if s == nil {
		return
	}
	s.users = users
	s.accounts = accounts
	s.billing = billing
	s.billingCache = cache
}

func (s *VideoBreakdownService) MaxBytes() int64 { return s.cfg.MaxVideoBytes }
func (s *VideoBreakdownService) Enabled() bool   { return s.cfg.Enabled }

var breakdownPrivate = regexp.MustCompile(`(?i)://|localhost|\.internal\b|\.local\b|\b(?:api[_-]?key|base_url|authorization|bearer|raw_response|upstream_response)\b|\[?::1\]?|(?:fc|fd|fe80)[0-9a-f]{0,2}:`)

func containsBreakdownSecret(text, key string) bool {
	if key == "" {
		return false
	}
	if strings.Contains(text, key) {
		return true
	}
	encoded, _ := json.Marshal(key)
	return strings.Contains(text, string(encoded[1:len(encoded)-1]))
}

func (s *VideoBreakdownService) private(text string) bool {
	return s.privateWith(text)
}

func (s *VideoBreakdownService) privateWith(text string, extraSecrets ...string) bool {
	if mediaIPv4.MatchString(text) || breakdownPrivate.MatchString(text) || containsBreakdownSecret(text, s.cfg.PreprocessAPIKey) {
		return true
	}
	for _, p := range s.providers {
		if containsBreakdownSecret(text, p.APIKey) {
			return true
		}
	}
	for _, secret := range extraSecrets {
		if containsBreakdownSecret(text, secret) {
			return true
		}
	}
	return false
}

func breakdownChargeCredits(ratePerMin, durationSeconds float64) float64 {
	if ratePerMin <= 0 || durationSeconds <= 0 || math.IsNaN(durationSeconds) {
		return 0
	}
	v := math.Ceil((ratePerMin*durationSeconds/60)*10000) / 10000
	if v < 0.01 {
		return 0.01
	}
	return v
}

func breakdownValidEndpoint(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.RawQuery == "" && u.Fragment == "" && u.User == nil
}

func (s *VideoBreakdownService) checkBalance(ctx context.Context, uid int64, minRequired float64) (float64, error) {
	if minRequired <= 0 {
		return 0, nil
	}
	if s.users == nil || s.billing == nil {
		return 0, ErrBreakdownUnavailable
	}
	u, err := s.users.GetByID(ctx, uid)
	if err != nil || u == nil || !u.IsActive() {
		return 0, ErrBreakdownUnavailable
	}
	if u.Balance < minRequired {
		return u.Balance, ErrBreakdownInsufficientBalance
	}
	return u.Balance, nil
}

func (s *VideoBreakdownService) resolveProvider(ctx context.Context, p config.VideoBreakdownProviderConfig) (config.VideoBreakdownProviderConfig, string, *breakdownFailure) {
	var accountType string
	if p.AccountID > 0 {
		if s.accounts == nil {
			return p, "", &breakdownFailure{"account_unavailable", true}
		}
		acc, err := s.accounts.GetByID(ctx, p.AccountID)
		if err != nil || acc == nil || !acc.IsActive() {
			return p, "", &breakdownFailure{"account_unavailable", true}
		}
		accountType = acc.Type
		if p.APIKey == "" {
			p.APIKey = strings.TrimSpace(acc.GetCredential("api_key"))
		}
		if p.APIKey == "" {
			return p, "", &breakdownFailure{"account_unavailable", true}
		}
		if p.BaseURL == "" {
			baseURL := strings.TrimRight(strings.TrimSpace(acc.GetCredential("base_url")), "/")
			if baseURL == "" && p.Driver == "gemini_native" {
				baseURL = "https://generativelanguage.googleapis.com"
			}
			if !breakdownValidEndpoint(baseURL) {
				return p, "", &breakdownFailure{"account_unavailable", true}
			}
			p.BaseURL = baseURL
		}
		if mapped := strings.TrimSpace(acc.GetMappedModel(p.Model)); mapped != "" {
			p.Model = mapped
		}
	}
	if p.AuthMode == "" {
		p.AuthMode = "bearer"
		if u, err := url.Parse(p.BaseURL); err == nil && p.Driver == "gemini_native" && strings.EqualFold(u.Hostname(), "generativelanguage.googleapis.com") {
			p.AuthMode = "x-goog-api-key"
		}
	}
	return p, accountType, nil
}
func (s *VideoBreakdownService) publicModel(p config.VideoBreakdownProviderConfig) bool {
	return !s.private(strings.Join(append([]string{p.ID, p.Label}, p.Tags...), " "))
}
func (s *VideoBreakdownService) Capabilities(ctx context.Context) map[string]any {
	return s.CapabilitiesForUser(ctx, 0)
}
func (s *VideoBreakdownService) CapabilitiesForUser(ctx context.Context, uid int64) map[string]any {
	models := []VideoBreakdownModel{}
	for _, p := range s.providers {
		if s.publicModel(p) {
			notes := p.Notes
			if s.private(notes) {
				notes = ""
			}
			models = append(models, VideoBreakdownModel{
				ID: p.ID, Label: p.Label, Driver: p.Driver, AdapterTier: p.AdapterTier,
				SupportsAudio: p.SupportsAudio, EstimatedCreditsPerMin: p.EstimatedCreditsPerMin,
				MaxDurationSeconds: p.MaxDurationSeconds, Priority: p.Priority,
				Tags: append([]string{}, p.Tags...), Notes: notes, Available: p.Enabled,
			})
		}
	}
	remaining := 0
	if s.cfg.DailyLimit > 0 {
		remaining = s.cfg.DailyLimit
		if uid > 0 && s.store != nil {
			if used, err := s.store.used(ctx, uid); err == nil {
				remaining = max(0, s.cfg.DailyLimit-used)
			}
		}
	}
	return map[string]any{
		"enabled":              s.cfg.Enabled,
		"models":               models,
		"default_model":        "auto",
		"max_video_bytes":      s.cfg.MaxVideoBytes,
		"max_duration_seconds": s.cfg.MaxDurationSeconds,
		"daily_limit":          s.cfg.DailyLimit,
		"remaining_today":      remaining,
		"per_minute_limit":     s.cfg.PerMinuteLimit,
		"max_concurrent":       s.cfg.MaxConcurrent,
		"max_queue":            s.cfg.MaxQueue,
		"job_ttl_minutes":      s.cfg.JobTTLMinutes,
		"use_media_tools_asr":  s.cfg.UseMediaToolsASR,
	}
}

// Only explicitly linked providers may receive a fallback upload. Priority selects
// the initial auto provider; an explicit model never silently switches on admission.
func (s *VideoBreakdownService) chain(model string, seconds float64) ([]config.VideoBreakdownProviderConfig, error) {
	if !s.cfg.Enabled {
		return nil, ErrBreakdownUnavailable
	}
	available := map[string]config.VideoBreakdownProviderConfig{}
	auto := ""
	for _, p := range s.providers {
		if !s.publicModel(p) {
			continue
		}
		if !p.Enabled {
			if p.ID == model {
				return nil, ErrBreakdownUnavailable
			}
			continue
		}
		if seconds <= float64(p.MaxDurationSeconds) {
			available[p.ID] = p
			if auto == "" {
				auto = p.ID
			}
		}
	}
	if model == "" || model == "auto" {
		model = auto
		if auto == "" {
			return nil, ErrBreakdownUnavailable
		}
	}
	var out []config.VideoBreakdownProviderConfig
	queue := []string{model}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if p, ok := available[id]; ok {
			delete(available, id)
			out = append(out, p)
			queue = append(queue, p.FallbackTo...)
		}
	}
	if len(out) == 0 {
		return nil, ErrBreakdownInput
	}
	return out, nil
}

func (s *VideoBreakdownService) Quote(ctx context.Context, uid int64, q VideoBreakdownQuoteRequest) (map[string]any, error) {
	if uid <= 0 || q.DurationSeconds <= 0 || math.IsNaN(q.DurationSeconds) || q.DurationSeconds > float64(s.cfg.MaxDurationSeconds) {
		return nil, ErrBreakdownInput
	}
	chain, e := s.chain(q.Model, q.DurationSeconds)
	if e != nil {
		return nil, e
	}
	remaining := 0
	if s.cfg.DailyLimit > 0 {
		used, e := s.store.used(ctx, uid)
		if e != nil {
			return nil, e
		}
		remaining = max(0, s.cfg.DailyLimit-used)
	}
	p := chain[0]
	low, high := p.EstimatedCreditsPerMin, p.EstimatedCreditsPerMin
	for _, alt := range chain[1:] {
		low = min(low, alt.EstimatedCreditsPerMin)
		high = math.Max(high, alt.EstimatedCreditsPerMin)
	}
	reqModel := strings.TrimSpace(q.Model)
	if reqModel == "" {
		reqModel = "auto"
	}
	estSec := int(math.Ceil(q.DurationSeconds)) + 15
	return map[string]any{
		"requested_model":        reqModel,
		"resolved_provider_id":   p.ID,
		"resolved_model_id":      p.ID,
		"resolved_label":         p.Label,
		"adapter_tier":           p.AdapterTier,
		"supports_audio":         p.SupportsAudio,
		"estimated_credits_min":  breakdownChargeCredits(low, q.DurationSeconds),
		"estimated_credits_max":  breakdownChargeCredits(high, q.DurationSeconds),
		"daily_remaining":        remaining,
		"remaining_today":        remaining,
		"estimated_seconds":      estSec,
		"estimated_seconds_hint": estSec,
		"charged":                false,
	}, nil
}

var breakdownIdempotency = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func (s *VideoBreakdownService) SubmitJob(ctx context.Context, uid int64, in VideoBreakdownInput) (*VideoBreakdownJob, error) {
	started, space := false, false
	defer func() {
		if !started {
			in.ReleaseFile()
			if space {
				<-s.admitted
			}
		}
	}()
	if in.FilePath != "" {
		if err := in.prepareFile(s.cfg.MaxVideoBytes); err != nil {
			return nil, err
		}
		in.File = nil
	}
	if !s.cfg.Enabled {
		return nil, ErrBreakdownUnavailable
	}
	if int64(len(in.File)) > s.cfg.MaxVideoBytes || in.FileSize > s.cfg.MaxVideoBytes {
		return nil, ErrBreakdownTooLarge
	}
	if in.FilePath == "" {
		in.extension = breakdownExtension(in.File)
		in.FileSHA256 = fmt.Sprintf("%x", sha256.Sum256(in.File))
	}
	if in.Model == "" {
		in.Model = "auto"
	}
	if in.Detector == "" {
		in.Detector = "histogram"
	}
	if in.IdempotencyKey == "" {
		in.IdempotencyKey = uuid.NewString()
	}
	if uid <= 0 || in.extension == "" || !breakdownIdempotency.MatchString(in.IdempotencyKey) || (in.Detector != "histogram" && in.Detector != "content") {
		return nil, ErrBreakdownInput
	}
	chain, e := s.chain(in.Model, 0)
	if e != nil {
		return nil, e
	}
	anyPaid := false
	for _, p := range chain {
		if p.EstimatedCreditsPerMin > 0 {
			anyPaid = true
			break
		}
	}
	if anyPaid && (s.users == nil || s.billing == nil) {
		return nil, ErrBreakdownUnavailable
	}
	if chain[0].EstimatedCreditsPerMin > 0 {
		minNeed := breakdownChargeCredits(chain[0].EstimatedCreditsPerMin, 10)
		if _, err := s.checkBalance(ctx, uid, minNeed); err != nil {
			return nil, err
		}
	}
	asr := s.cfg.UseMediaToolsASR && (in.Transcribe == nil || *in.Transcribe)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%t:%s", in.Model, in.Detector, asr, in.FileSHA256))))
	now := time.Now()
	j := VideoBreakdownJob{JobID: uuid.NewString(), UserID: uid, Title: breakdownFilenameTitle(in.Filename), RequestedModel: in.Model, Status: "queued", FailoverTrace: []VideoBreakdownTrace{}, CreatedAt: now, UpdatedAt: now}
	select {
	case s.admitted <- struct{}{}:
		space = true
	default:
	}
	id, e := s.reserve(ctx, j, fmt.Sprintf("%x", sha256.Sum256([]byte(in.IdempotencyKey))), digest, space)
	if e != nil || id != j.JobID {
		if e != nil {
			return nil, e
		}
		return s.GetJob(ctx, uid, id)
	}
	go s.run(j, in, asr)
	started = true
	return &j, nil
}

func (s *VideoBreakdownService) run(j VideoBreakdownJob, in VideoBreakdownInput, asr bool) {
	defer in.ReleaseFile()
	// Leave time to commit the failure and refund before the reservation expires,
	// while capping single-job runtime independently of long history retention TTLs.
	runBudget := s.store.ttl - breakdownSettlementWindow
	if runBudget > breakdownMaxRunDuration {
		runBudget = breakdownMaxRunDuration
	}
	ctx, cancel := context.WithDeadline(context.Background(), j.CreatedAt.Add(runBudget))
	defer cancel()
	defer func() {
		defer func() { <-s.admitted }()
		panicked := recover() != nil
		if j.Status == "completed" || j.Charged {
			if panicked {
				slog.Error("video breakdown publication interrupted", "job_id", j.JobID, "user_id", j.UserID, "request_id", "video_breakdown:"+j.JobID)
			}
			return
		}
		j.Status = "failed"
		if j.ErrorCode == "" {
			j.ErrorCode = "analysis_failed"
		}
		if j.ErrorMessage == "" {
			j.ErrorMessage = "视频拆解失败，请检查视频或稍后再试"
		}
		j.ProgressPct = 100
		if err := s.store.save(j); err != nil {
			slog.Warn("video breakdown failed state unavailable", "job_id", j.JobID, "user_id", j.UserID, "err", err)
		}
	}()
	select {
	case s.running <- struct{}{}:
		defer func() { <-s.running }()
	case <-ctx.Done():
		return
	}
	j.Status = "preprocessing"
	j.ProgressPct = 10
	if s.store.save(j) != nil {
		return
	}
	m, failure := s.preprocess(ctx, in)
	in.ReleaseFile()
	if failure != nil {
		j.ErrorCode = "preprocess_failed"
		return
	}
	j.SourceMeta = m.SourceMeta
	j.ThumbnailB64 = m.CoverThumb
	j.ShotCount = len(m.Shots)
	chain, e := s.chain(j.RequestedModel, float64(m.SourceMeta.DurationMS)/1000)
	if e != nil {
		j.ErrorCode = "model_unavailable"
		return
	}
	if asr && m.SourceMeta.HasAudio && s.media != nil && s.media.Availability() == nil {
		j.Status = "transcribing"
		j.ProgressPct = 35
		if s.store.save(j) != nil {
			return
		}
		if data, e := base64.StdEncoding.DecodeString(m.Analysis); e == nil {
			r, e := s.media.Run(ctx, j.UserID, MediaToolsInput{Tool: "transcribe", Engine: "sensevoice", Language: "auto", File: data})
			if e == nil && r != nil && !s.private(r.Transcript.Text) {
				m.Transcript = r.Transcript.Text
			}
		}
	}
	durationSec := float64(m.SourceMeta.DurationMS) / 1000
	for _, p := range chain {
		cost := breakdownChargeCredits(p.EstimatedCreditsPerMin, durationSec)
		if cost > 0 {
			bal, err := s.checkBalance(ctx, j.UserID, cost)
			if errors.Is(err, ErrBreakdownInsufficientBalance) {
				j.ErrorCode = "insufficient_balance"
				j.ErrorMessage = fmt.Sprintf("余额不足（本视频预计需要 %.2f 点，当前可用 %.2f 点），请先充值", cost, bal)
				return
			}
			if err != nil {
				j.ErrorCode = "billing_unavailable"
				j.ErrorMessage = "计费服务暂不可用，请稍后重试"
				return
			}
		}
		resolved, accountType, rfail := s.resolveProvider(ctx, p)
		if rfail != nil {
			if !rfail.RetryableFailover || ctx.Err() != nil {
				j.ErrorCode = rfail.Reason
				return
			}
			j.FailoverTrace = append(j.FailoverTrace, VideoBreakdownTrace{p.ID, rfail.Reason})
			continue
		}
		j.Status = "analyzing"
		j.ProgressPct = 60
		j.ResolvedProviderID = p.ID
		if s.store.save(j) != nil {
			return
		}
		result, fail := s.analyze(ctx, resolved, m)
		if fail == nil {
			completed := j
			completed.Breakdown = result
			completed.ContactSheetB64 = m.ContactSheet
			completed.ShotCount = len(result.Shots)
			completed.Title = resolveBreakdownTitle(result, j.Title)
			completed.renderMarkdown()
			if cost > 0 {
				completed.Status = "settling"
				completed.ProgressPct = 95
				if err := s.store.save(completed); err != nil {
					slog.Warn("video breakdown staging failed before charge", "job_id", j.JobID, "user_id", j.UserID, "err", err)
					j.ErrorCode = "storage_unavailable"
					return
				}
				if ctx.Err() != nil {
					return
				}
				cmd := &UsageBillingCommand{
					RequestID:            "video_breakdown:" + j.JobID,
					APIKeyID:             0,
					UserID:               j.UserID,
					AccountID:            resolved.AccountID,
					AccountType:          accountType,
					Model:                resolved.Model,
					MediaType:            "video_breakdown",
					DisallowBonusBalance: true,
					BalanceCost:          cost,
				}
				if _, err := s.billing.Apply(ctx, cmd); err != nil {
					slog.Error("video breakdown billing apply failed", "job_id", j.JobID, "user_id", j.UserID, "err", err)
					j.ErrorCode = "billing_failed"
					j.ErrorMessage = "余额扣费失败，请稍后重试"
					return
				}
				completed.Charged = true
				completed.ChargedCredits = cost
			}
			j = completed
			j.Status = "completed"
			j.ProgressPct = 100
			if err := s.store.save(j); err != nil {
				// Only retry the status publication. The analysis and debit are
				// already complete and must never be reissued here.
				slog.Error("video breakdown publish failed", "job_id", j.JobID, "user_id", j.UserID,
					"request_id", "video_breakdown:"+j.JobID, "charged_credits", j.ChargedCredits,
					"provider_id", j.ResolvedProviderID, "recovery", "publish_staged_result", "err", err)
				if !errors.Is(err, ErrVideoBreakdownJobExpired) {
					if retryErr := s.store.save(j); retryErr != nil {
						slog.Error("video breakdown publication requires recovery", "job_id", j.JobID, "user_id", j.UserID,
							"request_id", "video_breakdown:"+j.JobID, "err", retryErr)
					}
				}
			}
			if j.Charged && s.billingCache != nil {
				_ = s.billingCache.InvalidateUserBalance(ctx, j.UserID)
			}
			return
		}
		if !fail.RetryableFailover || ctx.Err() != nil {
			j.ErrorCode = fail.Reason
			return
		}
		j.FailoverTrace = append(j.FailoverTrace, VideoBreakdownTrace{p.ID, fail.Reason})
	}
	j.ErrorCode = "providers_exhausted"
}

func (s *VideoBreakdownService) analyze(ctx context.Context, p config.VideoBreakdownProviderConfig, m *breakdownMedia) (*VideoBreakdown, *breakdownFailure) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutSeconds)*time.Second)
	defer cancel()
	var result *VideoBreakdown
	var fail *breakdownFailure
	switch p.Driver {
	case "gemini_native":
		result, fail = geminiBreakdown(ctx, p, m)
	case "openai_compat":
		result, fail = openAIBreakdown(ctx, p, m)
	case "local_mlx":
		result, fail = mlxBreakdown(ctx, p, m)
	}
	if fail != nil {
		return nil, fail
	}
	if result == nil || result.SchemaVersion != VideoBreakdownSchema || result.GlobalProfile == nil || len(result.Shots) != len(m.Shots) {
		return nil, invalidBreakdownOutput
	}
	result.SourceMeta = m.SourceMeta
	for i, shot := range result.Shots {
		cut := m.Shots[i]
		if shot.ShotID != cut.ShotID || shot.StartMS != cut.StartMS || shot.EndMS != cut.EndMS || shot.DurationMS != cut.DurationMS || strings.TrimSpace(shot.CloneBlueprint.VideoPrompt) == "" || strings.TrimSpace(shot.CloneBlueprint.FirstFramePrompt) == "" {
			return nil, invalidBreakdownOutput
		}
	}
	raw, e := json.Marshal(result)
	if e != nil || s.privateWith(string(raw), p.APIKey) {
		return nil, invalidBreakdownOutput
	}
	return result, nil
}

func breakdownTruncateTitle(raw string, maxRunes int) string {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if cleaned == "" {
		return ""
	}
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

func breakdownFilenameTitle(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if i := strings.LastIndexAny(name, "/\\"); i >= 0 {
		name = name[i+1:]
	}
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		name = name[:dot]
	}
	return breakdownTruncateTitle(name, 24)
}

func resolveBreakdownTitle(result *VideoBreakdown, fallback string) string {
	if result != nil && result.GlobalProfile != nil {
		for _, key := range []string{"title", "category", "hook_0_3s"} {
			if raw, ok := result.GlobalProfile[key].(string); ok {
				if title := breakdownTruncateTitle(raw, 20); title != "" {
					return title
				}
			}
		}
	}
	return breakdownTruncateTitle(fallback, 24)
}

func (j *VideoBreakdownJob) renderMarkdown() {
	profile, _ := json.MarshalIndent(j.Breakdown.GlobalProfile, "", "  ")
	j.VideoMD = fmt.Sprintf("# 视频拆解\n\n%d × %d · %d ms · %d 镜\n\n```json\n%s\n```\n\n[分镜时间线](timeline.md)\n", j.SourceMeta.Width, j.SourceMeta.Height, j.SourceMeta.DurationMS, len(j.Breakdown.Shots), profile)
	var timeline strings.Builder
	_, _ = timeline.WriteString("# 分镜时间线\n\n")
	j.ShotMarkdowns = map[string]string{}
	for _, shot := range j.Breakdown.Shots {
		name := fmt.Sprintf("shot_%02d.md", shot.ShotID)
		fmt.Fprintf(&timeline, "- [%02d](shots/%s) %d–%d ms · %s · %s\n", shot.ShotID, name, shot.StartMS, shot.EndMS, shot.SubjectAction, shot.TransitionOut)
		j.ShotMarkdowns[name] = fmt.Sprintf("# 分镜 %02d · %d–%d ms\n\n%s · %s · %s · %s\n\n%s\n\n光色：%s\n\n字幕：%s\n\n旁白：%s\n\n音效：%s\n\n## 首帧\n%s\n\n## 视频\n%s\n", shot.ShotID, shot.StartMS, shot.EndMS, shot.SourceType, shot.ShotSize, shot.CameraAngle, shot.CameraMovement, shot.SubjectAction, shot.LightingColor, shot.OnScreenText, shot.Narration, shot.SFXCue, shot.CloneBlueprint.FirstFramePrompt, shot.CloneBlueprint.VideoPrompt)
	}
	j.TimelineMD = timeline.String()
}

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"runtime/debug"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	infra "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

var (
	ErrBGMIdempotencyConflict = infra.Conflict("BGM_IDEMPOTENCY_CONFLICT", "同一请求标识已用于另一份配乐参数")
	ErrBGMPending             = infra.Conflict("BGM_PENDING", "配乐正在生成，完成前不能删除")
)

// CanvasBGMStore keeps the wallet hold, asset, and one-use pool claim atomic.
// A durable poll token keeps slow storage/FFmpeg work outside transactions.
type CanvasBGMStore interface {
	BGMSpareTags(context.Context, string) (map[string]bool, error)
	PurgeExpiredBGMSpares(context.Context, time.Time, int) ([]BGMSpare, error)
	PendingBGMSpareBlobDeletes(context.Context, int) ([]BGMSpare, error)
	CompleteBGMSpareBlobDelete(context.Context, string) error
	FindBGMRequest(context.Context, int64, string, string) (*CanvasAudioAsset, error)
	ReserveBGM(context.Context, *CanvasAudioAsset, BGMReservation) (*CanvasAudioAsset, bool, error)
	TryBGMAccount(context.Context, string, int64, int) (bool, error)
	SetBGMSubmitted(context.Context, *CanvasAudioAsset, string, bool) error
	AcquireBGMPoll(context.Context, string, string) (*BGMJob, error)
	FinishBGM(context.Context, *CanvasAudioAsset, *CanvasAudioAsset, *BGMSpare, string) (bool, error)
	DeferBGMPoll(context.Context, string, string) error
	PendingBGMJobs(context.Context, int) ([]BGMJob, error)
}

type BGMReservation struct {
	RequestHash   string
	GroupID       int64
	BillingUserID int64
	TeamID        *int64
	FullCost      float64
	PoolCost      float64
	Currency      string
}

type BGMJob struct {
	AssetID    string
	UserID     int64
	AccountID  int64
	HoldAmount float64
	Currency   string
	State      string
	Deadline   time.Time
}

type BGMSpare struct {
	ID, PresetTag, Model, ProviderID, Title, Prompt, StorageKey, MimeType, UpstreamTask string
	ByteSize                                                                            int64
	DurationMS, IntroMS, BuildMS, ClimaxMS                                              int
	EnergyCurve                                                                         []float64
	MediaMetadata                                                                       *BGMSpareMediaMetadata
}

type BGMStudioQuote struct {
	Model               string  `json:"model"`
	Provider            string  `json:"provider"`
	Mode                string  `json:"mode"`
	PresetTag           string  `json:"preset_tag,omitempty"`
	SparePoolHit        bool    `json:"spare_pool_hit"`
	TakesCount          int     `json:"takes_count"`
	EstimatedCost       float64 `json:"estimated_cost"`
	PoolMissCost        float64 `json:"pool_miss_cost"`
	Currency            string  `json:"currency"`
	UserBalance         float64 `json:"user_balance"`
	CanFund             bool    `json:"can_fund"`
	FundingSource       string  `json:"funding_source"`
	BonusBalanceAllowed bool    `json:"bonus_balance_allowed"`
	DryRun              bool    `json:"dry_run"`
}

type bgmPricingService struct {
	kie      *KieSunoBGMProvider
	users    UserRepository
	groups   GroupRepository
	rates    UserGroupRateRepository
	channels *ChannelService
	billing  *BillingService
}

func (p *bgmPricingService) price(ctx context.Context, userID int64, model string) (*User, BGMReservation, []int64, error) {
	var out BGMReservation
	user, err := p.users.GetByID(ctx, userID)
	if err != nil {
		return nil, out, nil, err
	}
	if user == nil || !user.IsActive() {
		return nil, out, nil, ErrUserNotFound
	}
	accounts, err := p.kie.eligible(ctx)
	if err != nil {
		return nil, out, nil, err
	}
	var group *Group
	ids := make([]int64, 0, len(accounts))
	for i := range accounts {
		a := &accounts[i]
		if kieUpstreamModel(a, model) == "" {
			continue
		}
		gids := append([]int64(nil), a.GroupIDs...)
		if len(gids) == 0 {
			for _, ag := range a.AccountGroups {
				gids = append(gids, ag.GroupID)
			}
		}
		for _, gid := range gids {
			if group == nil {
				g, e := p.groups.GetByID(ctx, gid)
				if errors.Is(e, ErrGroupNotFound) {
					continue
				}
				if e != nil {
					return nil, out, nil, e
				}
				if g == nil || !g.IsActive() || !user.CanBindGroup(g.ID, g.IsExclusive) || !g.ModelAllowlist.Allows(model) {
					continue
				}
				group = g
			}
			if gid == group.ID {
				ids = append(ids, a.ID)
				break
			}
		}
	}
	if group == nil {
		return user, out, nil, ErrBGMProviderNotConfigured
	}
	rate := group.RateMultiplier
	if p.rates != nil {
		v, e := p.rates.GetByUserAndGroup(ctx, userID, group.ID)
		if e != nil {
			return nil, out, nil, e
		}
		if v != nil {
			rate = *v
		}
	}
	amount, currency := kieDefaultFallbackPriceUSD, "USD"
	if p.channels != nil {
		if card := p.channels.GetChannelModelPricing(ctx, group.ID, model); card != nil && card.PerRequestPrice != nil {
			amount = *card.PerRequestPrice
			currency = string(card.Currency)
		}
	}
	policy := p.billing.currentCurrencyPolicy()
	if currency == "CNY" && policy.SettlementCurrency == "USD" {
		amount /= policy.USDToCNYRate
	}
	if currency != "CNY" && policy.SettlementCurrency == "CNY" {
		amount *= policy.USDToCNYRate
	}
	actual := roundBGM(amount * rate)
	if math.IsNaN(actual) || math.IsInf(actual, 0) || actual < 0 || actual > 1e6 {
		return nil, out, nil, ErrAudioStorageUnavailable
	}
	billingUID, teamID := EffectiveCLIBillingUserID(ctx, userID)
	out = BGMReservation{GroupID: group.ID, BillingUserID: billingUID, TeamID: teamID, FullCost: actual, PoolCost: actual, Currency: policy.SettlementCurrency}
	return user, out, ids, nil
}

func roundBGM(n float64) float64 { return math.Round(n*1e8) / 1e8 }

func (s *AudioStudioService) BGMPresetTags(ctx context.Context) []AudioStudioBGMPresetTag {
	out := append([]AudioStudioBGMPresetTag(nil), audioBGMPresets...)
	if s == nil || s.bgmStore == nil {
		return out
	}
	tags, _ := s.bgmStore.BGMSpareTags(ctx, "")
	for i := range out {
		out[i].SparePoolAvailable = tags[out[i].ID]
	}
	return out
}

func (s *AudioStudioService) siteBGMAllowlist(ctx context.Context) []string {
	settings := s.effectiveSettings()
	if settings == nil {
		return nil
	}
	w, err := settings.AudioStudioWalletConfig(ctx)
	if err != nil || len(w.BGMAllowedModels) == 0 {
		return nil
	}
	return w.BGMAllowedModels
}

func (s *AudioStudioService) bgmModelAllowedBySite(ctx context.Context, model string) bool {
	target := strings.ToLower(strings.TrimSpace(model))
	allowlist := s.siteBGMAllowlist(ctx)
	if len(allowlist) == 0 {
		// Kie.ai has no separate reduced pricing tier for V6_MINI, so keep
		// suno-v6-mini delisted by default unless explicitly allowlisted by admin.
		return target != "suno-v6-mini"
	}
	for _, allowed := range allowlist {
		if strings.EqualFold(strings.TrimSpace(allowed), target) {
			return true
		}
	}
	return false
}

func (s *AudioStudioService) bgmCatalogModels(ctx context.Context) []AudioStudioModel {
	if s == nil || s.bgmRegistry == nil {
		return nil
	}
	allowlist := s.siteBGMAllowlist(ctx)
	s.bgmRegistry.mu.RLock()
	ordered := make([]BGMProvider, 0, len(s.bgmRegistry.order))
	for _, id := range s.bgmRegistry.order {
		if p := s.bgmRegistry.providers[id]; p != nil {
			ordered = append(ordered, p)
		}
	}
	s.bgmRegistry.mu.RUnlock()

	var out []AudioStudioModel
	for _, p := range ordered {
		var models []AudioStudioModel
		if kie, ok := p.(*KieSunoBGMProvider); ok {
			models = kie.CatalogModelsWithAllowlist(ctx, allowlist)
		} else {
			models = p.CatalogModels(ctx)
		}
		for _, m := range models {
			if strings.TrimSpace(m.Provider) == "" {
				m.Provider = p.ID()
			}
			if len(allowlist) > 0 && !s.bgmModelAllowedBySite(ctx, m.ID) {
				continue
			}
			out = append(out, m)
		}
	}
	return out
}

func (s *AudioStudioService) resolveBGMModelForUser(ctx context.Context, userID int64, rawModel string) string {
	trimmed := strings.ToLower(strings.TrimSpace(rawModel))
	if trimmed != "" {
		return trimmed
	}
	if def := selectDefaultBGMModel(s.BGMModelsForUser(ctx, userID)); def != "" {
		return def
	}
	return ""
}

func (s *AudioStudioService) QuoteBGM(ctx context.Context, userID int64, r BGMGenerationRequest) (BGMStudioQuote, error) {
	var q BGMStudioQuote
	if s == nil || s.bgmStore == nil || s.bgmPricing == nil {
		return q, ErrBGMProviderNotConfigured
	}
	if strings.TrimSpace(r.Model) == "" {
		r.Model = s.resolveBGMModelForUser(ctx, userID, r.Model)
	}
	normalized, err := normalizeBGMRequest(r)
	if err != nil {
		return q, err
	}
	r = normalized
	if !s.bgmModelAllowedBySite(ctx, r.Model) {
		return q, ErrBGMProviderNotConfigured
	}
	user, res, _, err := s.bgmPricing.price(ctx, userID, r.Model)
	if err != nil {
		return q, err
	}
	q = BGMStudioQuote{Model: r.Model, Provider: kieBGMProviderID, Mode: r.Mode, PresetTag: r.PresetTag, TakesCount: 1, EstimatedCost: res.FullCost, PoolMissCost: res.FullCost, Currency: res.Currency, UserBalance: user.Balance, FundingSource: "permanent_balance_only", DryRun: true}
	if r.Mode == BGMModeCustomDual {
		q.TakesCount = 2
	}
	if r.Mode == BGMModePresetPool {
		tags, err := s.bgmStore.BGMSpareTags(ctx, r.Model)
		if err != nil {
			return q, err
		}
		q.SparePoolHit = tags[r.PresetTag]
	}
	q.CanFund = user.Balance >= q.EstimatedCost
	return q, nil
}

func (s *AudioStudioService) submitManagedBGM(ctx context.Context, userID int64, boardID *string, title string, r BGMGenerationRequest) (*CanvasAudioAsset, error) {
	if userID <= 0 || (boardID != nil && !CanvasID(*boardID)) {
		return nil, ErrAudioAssetInvalid
	}
	r.Title = title
	original := r
	if strings.TrimSpace(r.Model) == "" {
		r.Model = s.resolveBGMModelForUser(ctx, userID, r.Model)
	}
	r, err := normalizeBGMRequest(r)
	if err != nil {
		return nil, err
	}
	reqID := strings.TrimSpace(r.RequestID)
	if reqID == "" {
		reqID = uuid.NewString()
	}
	if len(reqID) > 160 {
		return nil, ErrAudioAssetInvalid
	}
	// An auto request that now resolves to dual must not match an explicit
	// v2 dual order unless the original request also resolved to dual in v2.
	hash := "v3:" + bgmRequestDigest(r, boardID)
	// Replay before looking at mutable provider configuration or wallet balance.
	existing, lookupErr := s.bgmStore.FindBGMRequest(ctx, userID, reqID, hash)
	if errors.Is(lookupErr, ErrBGMIdempotencyConflict) {
		for _, prior := range bgmReplayHashes(original, boardID) {
			replay, err := s.bgmStore.FindBGMRequest(ctx, userID, reqID, prior)
			if replay != nil || (err != nil && !errors.Is(err, ErrBGMIdempotencyConflict)) {
				existing, lookupErr = replay, err
				break
			}
		}
	}
	if lookupErr != nil || existing != nil {
		if existing != nil {
			existing.HydrateMediaContract(time.Now().UTC())
		}
		return existing, lookupErr
	}
	if !s.bgmModelAllowedBySite(ctx, r.Model) {
		return nil, ErrBGMProviderNotConfigured
	}
	_, res, ids, err := s.bgmPricing.price(ctx, userID, r.Model)
	if err != nil {
		return nil, err
	}
	res.RequestHash = hash
	now := time.Now().UTC()
	expiry := now.Add(AudioStudioDefaultRetention)
	inst := r.Instrumental
	a := &CanvasAudioAsset{ID: uuid.NewString(), UserID: userID, BoardID: boardID, Kind: CanvasAudioKindBGM, Source: CanvasAudioSourceAIBGMGenerated, Title: r.Title, MimeType: "audio/mpeg", Model: r.Model, Status: CanvasAudioStatusProcessing, BillingRequestID: &reqID, CreatedAt: now, UpdatedAt: now, ExpiresAt: &expiry,
		Metadata: &CanvasAudioMetadata{Model: r.Model, Prompt: r.Prompt, Mood: r.Mood, Instrumental: &inst, Lyrics: r.Lyrics, VocalGender: r.VocalGender, ProviderID: kieBGMProviderID, PresetTag: r.PresetTag, BGMMode: r.Mode}}
	if r.Mode == BGMModeCustomDual {
		a.Metadata.BatchID = uuid.NewString()
		a.Metadata.TakeLabel = "A"
	}
	invalidateUID := userID
	if res.BillingUserID > 0 {
		invalidateUID = res.BillingUserID
	}
	a, dispatch, err := s.bgmStore.ReserveBGM(ctx, a, res)
	if err != nil || !dispatch {
		if err == nil {
			s.bgmInvalidate(ctx, invalidateUID)
			a.HydrateMediaContract(time.Now().UTC())
		}
		return a, err
	}
	s.bgmInvalidate(ctx, invalidateUID)
	r.UserID = userID
	r.assetID = a.ID
	r.accounts = ids
	// Once a durable hold exists we continue dispatch through a bounded client
	// disconnect. A retry of this request ID never sends another paid POST.
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 35*time.Second)
	defer cancel()
	ref, err := s.bgmPricing.kie.Submit(sendCtx, r)
	saveCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	if errors.Is(err, errKieBGMUnknown) || errors.Is(err, context.DeadlineExceeded) {
		a.ErrorMessage = errKieBGMUnknown.Error()
		if e := s.bgmStore.SetBGMSubmitted(saveCtx, a, "", true); e != nil {
			return nil, e
		}
		a.HydrateMediaContract(time.Now().UTC())
		return a, nil
	}
	if err != nil {
		a.Status = CanvasAudioStatusFailed
		a.ErrorMessage = "未能提交 BGM；已退回冻结余额"
		if errors.Is(err, errKieBGMBusy) {
			a.ErrorMessage = "Kie.ai BGM 暂无可用账号或余额不足；已退回冻结余额"
		}
		if _, e := s.bgmStore.FinishBGM(saveCtx, a, nil, nil, ""); e != nil {
			return nil, e
		}
		s.bgmInvalidate(saveCtx, invalidateUID)
		a.HydrateMediaContract(time.Now().UTC())
		return a, nil
	}
	_, task, _ := strings.Cut(ref, ":")
	a.Metadata.UpstreamTask = task
	if err := s.bgmStore.SetBGMSubmitted(saveCtx, a, task, false); err != nil {
		return nil, err
	}
	a.HydrateMediaContract(time.Now().UTC())
	return a, nil
}

// bgmReplayHashes is only used after a request-ID conflict. The historical
// keyword classifier must never influence pricing, stock or a new reservation.
func bgmReplayHashes(original BGMGenerationRequest, boardID *string) []string {
	var hashes []string
	v2 := original
	// Reuse field validation/defaults without running today's routing rules.
	v2.Mode = BGMModeCustomDual
	mode := BGMModeCustomDual
	if strings.TrimSpace(original.Mode) != BGMModeCustomDual {
		mode = BGMModeCustomSingle
		if original.Instrumental && strings.TrimSpace(original.Lyrics) == "" {
			if strings.TrimSpace(v2.PresetTag) == "" {
				v2.PresetTag, _ = ClassifyBGMPresetTag(original.Prompt, original.Mood)
			}
			if v2.PresetTag != "" {
				mode = BGMModePresetPool
			}
		}
	}
	if prior, err := normalizeBGMRequestForReplay(v2, true); err == nil {
		prior.Mode = mode
		hashes = append(hashes, "v2:"+bgmRequestDigest(prior, boardID))
	}
	if prior, err := normalizeBGMRequestForReplay(original, true); err == nil {
		hashes = append(hashes, bgmRequestDigest(prior, boardID))
	}
	return hashes
}

func bgmRequestDigest(r BGMGenerationRequest, boardID *string) string {
	encoded, _ := json.Marshal(struct {
		Request BGMGenerationRequest
		Board   *string
	}{r, boardID})
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (s *AudioStudioService) bgmInvalidate(ctx context.Context, userID int64) {
	if s.invalidateBalance != nil {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = s.invalidateBalance(c, userID)
	}
}

func (s *AudioStudioService) pollManagedBGM(ctx context.Context, a *CanvasAudioAsset) (*CanvasAudioAsset, error) {
	if a == nil {
		return nil, ErrAudioAssetNotFound
	}
	assetID := a.ID
	ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	token := uuid.NewString()
	j, err := s.bgmStore.AcquireBGMPoll(ctx, assetID, token)
	if err != nil || j == nil {
		return a, err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = s.bgmStore.DeferBGMPoll(ctx, assetID, token)
	}()
	var b *CanvasAudioAsset
	var spare *BGMSpare
	if time.Now().After(j.Deadline) {
		a.Status = CanvasAudioStatusFailed
		a.ErrorMessage = "BGM 任务超时或未确认；已退回冻结余额，未自动重新生成"
	} else {
		// The persisted task belongs to the original provider account even after
		// priority changes; never fall back to a different account while polling.
		fresh, err := s.store.GetByIDForUser(ctx, j.UserID, j.AssetID)
		if err != nil || fresh == nil {
			return fresh, err
		}
		a = fresh
		if a.Metadata == nil || a.Metadata.UpstreamTask == "" || j.AccountID <= 0 {
			return a, nil
		}
		// Never let non-instrumental, lyrical, or untagged jobs enter the shared spare pool.
		preset, _ := bgmPreset(a.Metadata.PresetTag)
		if m := a.Metadata; m.BGMMode == BGMModePresetPool && (m.Instrumental == nil || !*m.Instrumental || m.Lyrics != "" || preset.ID == "") {
			m.BGMMode, m.BatchID, m.TakeLabel = BGMModeCustomDual, uuid.NewString(), "A"
		}
		keepSecond := a.Metadata.BGMMode == BGMModePresetPool || a.Metadata.BGMMode == BGMModeCustomDual
		takeLimit := 1
		if keepSecond {
			takeLimit = 2
		}
		result, e := s.bgmPricing.kie.pollTakes(ctx, fmt.Sprintf("%d:%s", j.AccountID, a.Metadata.UpstreamTask), takeLimit)
		if errors.Is(e, errKieTakeUnavailable) && a.Metadata.BGMMode == BGMModeCustomDual {
			if time.Until(j.Deadline) > 30*time.Second {
				return a, nil
			}
			a.Status = CanvasAudioStatusFailed
			a.ErrorMessage = "BGM 双版本未能完整交付；已退回冻结余额，未自动重新生成"
		} else if e != nil || result.Status == CanvasAudioStatusProcessing {
			return a, nil
		} else if result.Status == CanvasAudioStatusFailed {
			a.Status = CanvasAudioStatusFailed
			a.ErrorMessage = result.ErrorMessage
		} else if result.Status == CanvasAudioStatusCompleted && a.Metadata.BGMMode == BGMModeCustomDual && len(result.Takes) < 2 {
			// Suno may report success before both takes are available (0 or 1 take).
			// FinishBGM charges the entire hold on success, so stage neither until we have both.
			if time.Until(j.Deadline) > 30*time.Second {
				return a, nil
			}
			a.Status = CanvasAudioStatusFailed
			a.ErrorMessage = "BGM 双版本未能完整交付；已退回冻结余额，未自动重新生成"
		} else if result.Status == CanvasAudioStatusCompleted && len(result.Takes) == 0 {
			a.Status = CanvasAudioStatusFailed
			a.ErrorMessage = "Kie.ai 没有返回可用的 MP3"
		} else if result.Status == CanvasAudioStatusCompleted && len(result.Takes) > 0 {
			keys := make([]string, 0, 2)
			cleanup := true
			defer func() {
				if cleanup {
					c, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
					defer stop()
					for _, k := range keys {
						_ = s.blobs.Delete(c, k)
					}
				}
			}()
			if err = s.stageBGMTake(ctx, a, result.Takes[0]); err != nil {
				return nil, err
			}
			keys = append(keys, a.StorageKey)
			if keepSecond && len(result.Takes) > 1 {
				other := *a
				other.ID = uuid.NewString()
				other.BillingRequestID = nil
				other.ContentSHA256 = ""
				other.MediaProbe = nil
				other.TTSTiming = nil
				other.MediaRef = nil
				m := *a.Metadata
				m.ContentSHA256 = ""
				m.MediaProbe = nil
				m.TTSTiming = nil
				m.EnergyCurve = nil
				m.IntroMS = 0
				m.BuildMS = 0
				m.ClimaxMS = 0
				other.Metadata = &m
				if a.Metadata.BGMMode == BGMModeCustomDual {
					other.Title = firstBGMRuneString(a.Title, AudioStudioMaxTitleRunes-7) + " · 版本 B"
					other.Metadata.TakeLabel = "B"
					other.Metadata.SiblingAssetID = a.ID
					a.Metadata.SiblingAssetID = other.ID
				}
				if err = s.stageBGMTake(ctx, &other, result.Takes[1]); err != nil {
					return nil, err
				}
				keys = append(keys, other.StorageKey)
				if a.Metadata.BGMMode == BGMModeCustomDual {
					b = &other
				} else {
					var spareMeta *BGMSpareMediaMetadata
					if other.Metadata != nil && (other.Metadata.ContentSHA256 != "" || other.Metadata.MediaProbe != nil) {
						spareMeta = (&BGMSpareMediaMetadata{
							ContentSHA256: other.Metadata.ContentSHA256,
							MediaProbe:    other.Metadata.MediaProbe,
						}).Clone()
					}
					spare = &BGMSpare{ID: other.ID, PresetTag: preset.ID, Model: other.Model, ProviderID: m.ProviderID,
						Title: preset.Label, Prompt: preset.DefaultPrompt, StorageKey: other.StorageKey, MimeType: other.MimeType,
						ByteSize: other.ByteSize, DurationMS: other.DurationMS, IntroMS: m.IntroMS, BuildMS: m.BuildMS,
						ClimaxMS: m.ClimaxMS, EnergyCurve: m.EnergyCurve, MediaMetadata: spareMeta}
				}
			}
			// A connection error around COMMIT cannot distinguish success from rollback.
			// Leave objects on uncertain commit rather than deleting a published asset.
			cleanup = false
			applied, e := s.bgmStore.FinishBGM(ctx, a, b, spare, token)
			if e != nil {
				return nil, e
			}
			if !applied {
				cleanup = true
				return s.store.GetByIDForUser(ctx, j.UserID, j.AssetID)
			}
			s.bgmInvalidate(ctx, a.UserID)
			if rec := GlobalMediaActivityRecorder(); rec != nil {
				var chargedPtr *float64
				if j.HoldAmount > 0 || strings.TrimSpace(j.Currency) != "" {
					charged := j.HoldAmount
					chargedPtr = &charged
				}
				rec.RecordTerminal(MediaActivityTerminalUpdate{
					ResourceID:    a.ID,
					Operation:     MediaActivityOpBGM,
					Source:        MediaActivitySourceCLI,
					UserID:        a.UserID,
					CreatedHint:   a.CreatedAt,
					Status:        MediaActivityStatusSucceeded,
					ChargedAmount: chargedPtr,
					Currency:      strings.TrimSpace(j.Currency),
					RefundState:   MediaActivityRefundNone,
					FinishedAt:    time.Now().UTC(),
				})
			}
			return a, nil
		} else {
			return a, nil
		}
	}
	applied, err := s.bgmStore.FinishBGM(ctx, a, nil, nil, token)
	if err != nil {
		return nil, err
	}
	if !applied {
		return s.store.GetByIDForUser(ctx, j.UserID, j.AssetID)
	}
	s.bgmInvalidate(ctx, a.UserID)
	if rec := GlobalMediaActivityRecorder(); rec != nil {
		st := MediaActivityStatusFailed
		refund := MediaActivityRefundFull
		errCode := "JOB_FAILED"
		zero := 0.0
		chargedPtr := &zero
		if a.Status == CanvasAudioStatusCompleted {
			st = MediaActivityStatusSucceeded
			refund = MediaActivityRefundNone
			errCode = ""
			if j.HoldAmount > 0 || strings.TrimSpace(j.Currency) != "" {
				charged := j.HoldAmount
				chargedPtr = &charged
			} else {
				chargedPtr = nil
			}
		}
		rec.RecordTerminal(MediaActivityTerminalUpdate{
			ResourceID:    a.ID,
			Operation:     MediaActivityOpBGM,
			Source:        MediaActivitySourceCLI,
			UserID:        a.UserID,
			CreatedHint:   a.CreatedAt,
			Status:        st,
			ErrorCode:     errCode,
			ErrorDetail:   a.ErrorMessage,
			ChargedAmount: chargedPtr,
			Currency:      strings.TrimSpace(j.Currency),
			RefundState:   refund,
			FinishedAt:    time.Now().UTC(),
		})
	}
	return a, nil
}

func (s *AudioStudioService) stageBGMTake(ctx context.Context, a *CanvasAudioAsset, t BGMTake) error {
	if len(t.AudioBytes) > AudioStudioMaxGeneratedBytes {
		return ErrAudioAssetTooLarge
	}
	mime, ext, ok := SniffAudioMIME(t.AudioBytes, "")
	if !ok {
		return ErrAudioAssetUnsupportedMedia
	}
	if a.Metadata == nil {
		a.Metadata = &CanvasAudioMetadata{}
	}
	// Reset per-take derived attributes so a copied take can never inherit a sibling's digest/probe.
	a.Metadata.ContentSHA256 = ""
	a.Metadata.MediaProbe = nil
	a.Metadata.EnergyCurve = nil
	a.Metadata.IntroMS = 0
	a.Metadata.BuildMS = 0
	a.Metadata.ClimaxMS = 0

	key := buildCanvasAudioStorageKey(a.UserID, uuid.NewString(), ext)
	if a.Metadata.BGMMode == BGMModePresetPool && a.BillingRequestID == nil {
		key = "canvas-bgm-spare/" + a.Metadata.PresetTag + "/" + uuid.NewString() + "." + ext
	}
	sha, probe, fallbackDur := ProbeAudioMedia(ctx, t.AudioBytes, mime)
	a.Metadata.ContentSHA256 = sha
	a.Metadata.MediaProbe = probe.Clone()
	a.DurationMS = s.analyzeBGM(ctx, a.Metadata, t.AudioBytes, ext, t.DurationMS)
	if a.DurationMS == 0 {
		if ms := probe.EffectiveDurationMS(); ms > 0 {
			a.DurationMS = int(ms)
		} else {
			a.DurationMS = fallbackDur
		}
	}
	if err := s.blobs.Put(ctx, key, mime, t.AudioBytes); err != nil {
		return err
	}
	a.StorageKey = key
	a.ByteSize = int64(len(t.AudioBytes))
	a.MimeType = mime
	a.Status = CanvasAudioStatusCompleted
	a.ErrorMessage = ""
	a.UpdatedAt = time.Now().UTC()
	a.HydrateMediaContract(a.UpdatedAt)
	return nil
}

// PurgeExpiredBGMSpares removes expired inventory and its blobs. Pending keys
// survive process restarts or a storage outage; a claimed key is never queued.
func (s *AudioStudioService) PurgeExpiredBGMSpares(ctx context.Context) (int, error) {
	if s == nil || s.bgmStore == nil || s.blobs == nil {
		return 0, nil
	}
	const batch = 100
	pending, err := s.bgmStore.PendingBGMSpareBlobDeletes(ctx, batch)
	if err != nil {
		return 0, err
	}
	expired, err := s.bgmStore.PurgeExpiredBGMSpares(ctx, time.Now().UTC().Add(-BGMSparePoolRetention), batch)
	var deleted int
	for _, spare := range append(pending, expired...) {
		if ctx.Err() != nil {
			return deleted, errors.Join(err, ctx.Err())
		}
		deleteCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		deleteErr := s.blobs.Delete(deleteCtx, spare.StorageKey)
		cancel()
		if deleteErr == nil {
			deleteErr = s.bgmStore.CompleteBGMSpareBlobDelete(ctx, spare.ID)
		}
		if deleteErr != nil {
			err = errors.Join(err, fmt.Errorf("delete expired BGM spare %s: %w", spare.ID, deleteErr))
			continue
		}
		deleted++
	}
	return deleted, err
}

func (s *AudioStudioService) RunBGMWorker(ctx context.Context) {
	if s.bgmStore == nil {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	var nextPurge time.Time
	for {
		if ctx.Err() == nil && !time.Now().Before(nextPurge) {
			nextPurge = time.Now().Add(time.Hour)
			purgeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			_, err := s.PurgeExpiredBGMSpares(purgeCtx)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Warn("BGM spare pool cleanup incomplete", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		jobs, err := s.bgmStore.PendingBGMJobs(ctx, 6)
		if err != nil {
			continue
		}
		for _, j := range jobs {
			if ctx.Err() != nil {
				return
			}
			s.pollBGMWorkerJob(ctx, j)
		}
	}
}

func (s *AudioStudioService) pollBGMWorkerJob(ctx context.Context, j BGMJob) {
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("bgm.worker_poll_panic", "asset_id", j.AssetID, "panic_type", fmt.Sprintf("%T", recovered), "stack", string(debug.Stack()))
		}
	}()
	_, _ = s.GetAssetForUser(ctx, j.UserID, j.AssetID)
}

func (s *AudioStudioService) StopBGMWorker(ctx context.Context) error {
	if s == nil || s.stopBGM == nil {
		return nil
	}
	s.stopBGM()
	select {
	case <-s.bgmDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *AudioStudioService) BGMModelsForUser(ctx context.Context, userID int64) []AudioStudioModel {
	out := []AudioStudioModel{}
	if s == nil || s.bgmRegistry == nil {
		return out
	}
	for _, m := range s.bgmCatalogModels(ctx) {
		if s.bgmPricing != nil && m.Provider == kieBGMProviderID {
			_, price, _, err := s.bgmPricing.price(ctx, userID, m.ID)
			if err != nil {
				continue
			}
			m.PricePerRequest = price.FullCost
			m.Currency = price.Currency
		}
		enrichBGMModelGuide(&m)
		out = append(out, m)
	}
	sortByPriority(out, bgmDefaultPriority, func(m AudioStudioModel) string { return m.ID }, func(m AudioStudioModel) bool { return m.Recommended })
	return out
}

func hasBGMEnergy(m *CanvasAudioMetadata) bool {
	if m == nil || len(m.EnergyCurve) != 96 {
		return false
	}
	for _, v := range m.EnergyCurve {
		if v > 0 {
			return true
		}
	}
	return false
}

func ComputeBGMClimaxStartOffsetMS(bgmDurationMS, bgmClimaxMS, videoTotalMS, videoClimaxOffsetMS int) int {
	return canvasrender.ComputeBGMClimaxStartOffsetMS(bgmDurationMS, bgmClimaxMS, videoTotalMS, videoClimaxOffsetMS)
}

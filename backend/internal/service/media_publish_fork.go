package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const mediaPublishConsoleEnabledSetting = "media_publish_console_enabled"

const (
	MediaPublishPhaseStage  = "stage"
	MediaPublishPhaseLive   = "live"
	MediaPublishPhaseUnlist = "unlist"

	MediaPublishAllowlistAdd    = "add"
	MediaPublishAllowlistKeep   = "keep"
	MediaPublishAllowlistRemove = "remove"

	MediaPublishUpstreamSyncExplicit = "sync_explicit"
	MediaPublishUpstreamKeep         = "keep"
	MediaPublishUpstreamAutoAll      = "auto_all"
)

var (
	ErrMediaPublishDisabled = infraerrors.Forbidden("MEDIA_PUBLISH_CONSOLE_DISABLED", "Media publish console write endpoints are disabled")
	ErrMediaPublishInvalid  = infraerrors.BadRequest("MEDIA_PUBLISH_INVALID", "Invalid media publish request")
	ErrMediaPublishBlocked  = infraerrors.New(422, "MEDIA_PUBLISH_BLOCKED", "Publish plan has unresolved blockers")
	ErrMediaPublishConflict = infraerrors.Conflict("MEDIA_PUBLISH_CONFLICT", "Target group, account, or policy changed since plan generation; regenerate plan and retry")
)

// MediaPublishConsoleEnabled reports whether settings.media_publish_console_enabled allows write operations.
// Fails closed (false) when absent, unreadable, or malformed.
func (s *SettingService) MediaPublishConsoleEnabled(ctx context.Context) bool {
	if s == nil || s.settingRepo == nil {
		return false
	}
	raw, err := s.settingRepo.GetValue(ctx, mediaPublishConsoleEnabledSetting)
	if err != nil {
		return false
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	if strings.EqualFold(trimmed, "true") || trimmed == "1" {
		return true
	}
	var obj struct {
		Enabled bool `json:"enabled"`
	}
	if json.Unmarshal([]byte(trimmed), &obj) == nil {
		return obj.Enabled
	}
	return false
}

// publishMediaCatalogueDisplayRaw refreshes the in-process media studio policy cache
// strictly after the database transaction has committed.
func (s *SettingService) publishMediaCatalogueDisplayRaw(raw string) {
	if s == nil {
		return
	}
	display, err := decodeMediaStudioPolicy(raw)
	if err != nil {
		return
	}
	display.Models.applyDefaults()
	s.mediaCatalogueMu.Lock()
	s.mediaCatalogueDisplay = display
	s.mediaCatalogueUntil = time.Now().Add(time.Minute)
	s.mediaCatalogueMu.Unlock()
}

// --- Repository contract ---

type MediaPublishDBConstraintCheck struct {
	Supported   bool   `json:"supported"`
	VideoJobsOK bool   `json:"video_jobs_ok"`
	CCJobsOK    bool   `json:"cc_jobs_ok"`
	Detail      string `json:"detail,omitempty"`
}

// MediaPublishAccountPatch updates only credentials.model_mapping via jsonb_set / key deletion,
// never overwriting unrelated credential fields (such as concurrently refreshed tokens).
type MediaPublishAccountPatch struct {
	AccountID          int64
	ExpectedUpdatedAt  time.Time
	DeleteModelMapping bool
	NewModelMapping    map[string]any
}

type MediaPublishGroupPatch struct {
	GroupID                int64
	ExpectedUpdatedAt      time.Time
	UpdateAllowlist        bool
	NewAllowlist           GroupModelAllowlist
	UpdateModelPricing     bool
	NewModelPricing        []ChannelModelPricing
	UpdateVideoModelPrices bool
	NewVideoModelPrices    map[string]map[string]float64
	UpdateImagePrices      bool
	NewImagePrice1K        *float64
	NewImagePrice2K        *float64
	NewImagePrice4K        *float64
}

type MediaPublishPolicyPatch struct {
	ExpectedRaw string
	NewRaw      string
}

type MediaPublishApplyTxInput struct {
	Group    *MediaPublishGroupPatch
	Accounts []MediaPublishAccountPatch
	Policy   *MediaPublishPolicyPatch
}

type MediaPublishRepository interface {
	CheckVideoDBConstraints(ctx context.Context, model string) (MediaPublishDBConstraintCheck, error)
	MinUserGroupRate(ctx context.Context, groupID int64) (*float64, error)
	ListGroupAccountIDs(ctx context.Context, groupID int64) ([]int64, error)
	ApplyPublishAtomic(ctx context.Context, in MediaPublishApplyTxInput) error
}

// --- Readiness DTOs ---

type MediaPublishRevisions struct {
	RegistryRevision string            `json:"registry_revision,omitempty"`
	PricingRevision  int64             `json:"pricing_revision,omitempty"`
	Policy           string            `json:"policy"`
	GroupUpdatedAt   string            `json:"group_updated_at"`
	Accounts         map[string]string `json:"accounts"`
}

type MediaPublishCodeCheck struct {
	Status       string `json:"status"` // ok | missing | unknown
	Spec         bool   `json:"spec"`
	Catalogue    bool   `json:"catalogue"`
	DBConstraint string `json:"db_constraint"` // ok | missing | n/a | unknown
}

type MediaPublishPricingCheck struct {
	Status        string             `json:"status"` // ok | missing | invalid
	Storage       string             `json:"storage"`
	Currency      string             `json:"currency"`
	RequiredTiers []string           `json:"required_tiers"`
	Present       []string           `json:"present"`
	Invalid       []string           `json:"invalid"`
	CurrentTiers  map[string]float64 `json:"current_tiers"`
}

type MediaPublishAllowlistCheck struct {
	Status           string `json:"status"` // ok | missing | disabled
	InAllowlist      bool   `json:"in_allowlist"`
	AllowlistEnabled bool   `json:"allowlist_enabled"`
	GroupShapeAfter  string `json:"group_shape_after"`
}

type MediaPublishAccountReadiness struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	Platform     string   `json:"platform"`
	Mode         string   `json:"mode"` // explicit | auto_all | none
	Schedulable  bool     `json:"schedulable"`
	SharedGroups bool     `json:"shared_groups,omitempty"`
	MissingSKUs  []string `json:"missing_skus"`
	ExtraSKUs    []string `json:"extra_skus"`
	DelistedSKUs []string `json:"delisted_skus"`
	CurrentSKUs  []string `json:"current_skus"`
}

type MediaPublishUpstreamCheck struct {
	Status              string                         `json:"status"` // ok | partial | missing
	Accounts            []MediaPublishAccountReadiness `json:"accounts"`
	LiveCatalogSyncedAt string                         `json:"live_catalog_synced_at,omitempty"`
}

type MediaPublishPolicyCheck struct {
	Status         string                              `json:"status"` // ok | paused
	Disabled       bool                                `json:"disabled"`
	OfficialTiers  []string                            `json:"official_tiers"`
	OfficialPrices map[string]MediaStudioOfficialPrice `json:"official_prices,omitempty"`
}

type MediaPublishMarginWorst struct {
	Model             string  `json:"model,omitempty"`
	Tier              string  `json:"tier"`
	Seconds           int     `json:"seconds"`
	Rate              float64 `json:"rate"`
	User              float64 `json:"user"`
	UpstreamMax       float64 `json:"upstream_max"`
	HasVideo          bool    `json:"has_video"`
	PrimarySKU        string  `json:"primary_sku"`
	ActualMarkup      float64 `json:"actual_markup"`
	ActualGrossMargin float64 `json:"actual_gross_margin"`
}

type MediaPublishFallbackWindow struct {
	Model                string  `json:"model"`
	Tier                 string  `json:"tier"`
	HasVideo             bool    `json:"has_video"`
	SKU                  string  `json:"sku"`
	Rate                 float64 `json:"rate"`
	MinProfitableSeconds int     `json:"min_profitable_seconds,omitempty"`
	MaxProfitableSeconds int     `json:"max_profitable_seconds,omitempty"`
	AlwaysBlocked        bool    `json:"always_blocked"`
}

type MediaPublishMarginCheck struct {
	Status          string                       `json:"status"` // ok | blocker | n/a
	Worst           *MediaPublishMarginWorst     `json:"worst,omitempty"`
	FloorMarkup     float64                      `json:"floor_markup,omitempty"`
	FallbackWindows []MediaPublishFallbackWindow `json:"fallback_windows,omitempty"`
}

type MediaPublishBundleSurface struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Slot      string `json:"slot"`
	Reachable bool   `json:"reachable"`
	Reason    string `json:"reason,omitempty"`
}

type MediaPublishSurfacesCheck struct {
	APIGateway bool                        `json:"api_gateway"`
	WebStudio  bool                        `json:"web_studio"`
	CLI        bool                        `json:"cli"`
	ModelPlaza bool                        `json:"model_plaza"`
	Bundles    []MediaPublishBundleSurface `json:"bundles"`
}

type MediaPublishChecks struct {
	Code      MediaPublishCodeCheck      `json:"code"`
	Pricing   MediaPublishPricingCheck   `json:"pricing"`
	Allowlist MediaPublishAllowlistCheck `json:"allowlist"`
	Upstream  MediaPublishUpstreamCheck  `json:"upstream"`
	Policy    MediaPublishPolicyCheck    `json:"policy"`
	Margin    MediaPublishMarginCheck    `json:"margin"`
	Surfaces  MediaPublishSurfacesCheck  `json:"surfaces"`
}

type MediaPublishReadinessItem struct {
	RegistryStatus string                `json:"registry_status,omitempty"`
	Model          string                `json:"model"`
	Label          string                `json:"label"`
	Kind           string                `json:"kind"` // image | video | tts
	Provider       string                `json:"provider"`
	GroupID        int64                 `json:"group_id"`
	GroupName      string                `json:"group_name"`
	Revisions      MediaPublishRevisions `json:"revisions"`
	Checks         MediaPublishChecks    `json:"checks"`
	Blockers       []string              `json:"blockers"`
	Warnings       []string              `json:"warnings"`
}

type MediaPublishReadinessResponse struct {
	WriteEnabled bool                        `json:"write_enabled"`
	Items        []MediaPublishReadinessItem `json:"items"`
}

// --- Plan & Apply DTOs ---

type MediaPublishPricingInput struct {
	Currency string             `json:"currency,omitempty"`
	Tiers    map[string]float64 `json:"tiers"`
}

type MediaPublishUpstreamInput struct {
	AccountIDs             []int64 `json:"account_ids"`
	Mode                   string  `json:"mode"` // sync_explicit | keep | auto_all
	ConvertEmptyToExplicit bool    `json:"convert_empty_to_explicit,omitempty"`
}

type MediaPublishPolicyInput struct {
	Disabled       *bool                               `json:"disabled,omitempty"`
	OfficialPrices map[string]MediaStudioOfficialPrice `json:"official_prices,omitempty"`
}

type MediaPublishPlanRequest struct {
	Kind      string                     `json:"kind"`
	Model     string                     `json:"model"`
	GroupID   int64                      `json:"group_id"`
	Phase     string                     `json:"phase"` // stage | live | unlist
	Pricing   *MediaPublishPricingInput  `json:"pricing,omitempty"`
	Allowlist string                     `json:"allowlist,omitempty"` // add | keep | remove
	Upstream  *MediaPublishUpstreamInput `json:"upstream,omitempty"`
	Policy    *MediaPublishPolicyInput   `json:"policy,omitempty"`
}

type MediaPublishEntityDiff struct {
	Entity   string `json:"entity"` // group | account | policy
	EntityID string `json:"entity_id"`
	Field    string `json:"field"`
	Before   any    `json:"before"`
	After    any    `json:"after"`
}

type MediaPublishPlanResponse struct {
	PlanID       string                    `json:"plan_id"`
	WriteEnabled bool                      `json:"write_enabled"`
	Phase        string                    `json:"phase"`
	Kind         string                    `json:"kind"`
	Model        string                    `json:"model"`
	GroupID      int64                     `json:"group_id"`
	Revisions    MediaPublishRevisions     `json:"revisions"`
	Diffs        []MediaPublishEntityDiff  `json:"diffs"`
	Blockers     []string                  `json:"blockers"`
	Warnings     []string                  `json:"warnings"`
	Margin       MediaPublishMarginCheck   `json:"margin"`
	Surfaces     MediaPublishSurfacesCheck `json:"surfaces"`
}

type MediaPublishApplyRequest struct {
	MediaPublishPlanRequest
	PlanID  string `json:"plan_id"`
	Confirm bool   `json:"confirm"`
}

type MediaPublishApplyResponse struct {
	Applied     bool                      `json:"applied"`
	Noop        bool                      `json:"noop"`
	Idempotent  bool                      `json:"idempotent,omitempty"`
	PlanID      string                    `json:"plan_id"`
	GroupID     int64                     `json:"group_id"`
	Model       string                    `json:"model"`
	Phase       string                    `json:"phase"`
	Invalidated []int64                   `json:"invalidated_group_ids"`
	Surfaces    MediaPublishSurfacesCheck `json:"surfaces"`
	Warnings    []string                  `json:"warnings"`
}

// MediaPublishService orchestrates readiness diagnostics, stateless dry-run plans,
// guard validation, atomic transaction writes, and post-commit cache invalidation.
type MediaPublishService struct {
	repo             MediaPublishRepository
	groupRepo        GroupRepository
	accountRepo      AccountRepository
	settingService   *SettingService
	apiKeyService    *APIKeyService
	openAIGateway    *OpenAIGatewayService
	batchImage       *BatchImagePublicService
	authCache        APIKeyAuthCacheInvalidator
	schedulerCache   SchedulerCache
	plazaMediaCache  *ModelPlazaMediaService
	forkCatalogCache interface{ InvalidateCache() }
	cfg              *config.Config
}

func NewMediaPublishService(
	repo MediaPublishRepository,
	groupRepo GroupRepository,
	accountRepo AccountRepository,
	settingService *SettingService,
	apiKeyService *APIKeyService,
	openAIGateway *OpenAIGatewayService,
	batchImage *BatchImagePublicService,
	authCache APIKeyAuthCacheInvalidator,
	schedulerCache SchedulerCache,
	plazaMediaCache *ModelPlazaMediaService,
	cfg *config.Config,
) *MediaPublishService {
	return &MediaPublishService{
		repo:            repo,
		groupRepo:       groupRepo,
		accountRepo:     accountRepo,
		settingService:  settingService,
		apiKeyService:   apiKeyService,
		openAIGateway:   openAIGateway,
		batchImage:      batchImage,
		authCache:       authCache,
		schedulerCache:  schedulerCache,
		plazaMediaCache: plazaMediaCache,
		cfg:             cfg,
	}
}

func (s *MediaPublishService) SetForkCatalogCache(c interface{ InvalidateCache() }) {
	s.forkCatalogCache = c
}

func (s *MediaPublishService) invalidatePlazaCaches() {
	if s.plazaMediaCache != nil {
		s.plazaMediaCache.InvalidateCache()
	}
	if s.forkCatalogCache != nil {
		s.forkCatalogCache.InvalidateCache()
	}
}

func normalizePublishKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "image":
		return MediaPlazaKindImage
	case "video":
		return MediaPlazaKindVideo
	case "tts", "audio":
		return MediaPlazaKindTTS
	default:
		return ""
	}
}

func publishPolicyKind(kind string) MediaStudioKind {
	switch kind {
	case MediaPlazaKindImage:
		return MediaStudioImage
	case MediaPlazaKindVideo:
		return MediaStudioVideo
	case MediaPlazaKindTTS:
		return MediaStudioAudio
	default:
		return ""
	}
}

func formatRevisionTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
}

// rawAccountModelMapping reads the raw persisted credentials["model_mapping"] map directly,
// never calling Account.GetModelMapping() so platform-derived defaults are never materialized
// back into the database and non-string map entries are preserved intact.
func rawAccountModelMapping(a *Account) (map[string]any, bool) {
	if a == nil || a.Credentials == nil {
		return nil, false
	}
	raw, exists := a.Credentials["model_mapping"]
	if !exists || raw == nil {
		return nil, false
	}
	switch m := raw.(type) {
	case map[string]any:
		if len(m) == 0 {
			return nil, false
		}
		out := make(map[string]any, len(m))
		for k, v := range m {
			out[k] = v
		}
		return out, true
	case map[string]string:
		if len(m) == 0 {
			return nil, false
		}
		out := make(map[string]any, len(m))
		for k, v := range m {
			out[k] = v
		}
		return out, true
	default:
		return nil, false
	}
}

// Readiness returns multi-dimension diagnostics and 5-surface reachability for one or all media models.
func (s *MediaPublishService) Readiness(ctx context.Context, kindFilter, modelFilter string) (*MediaPublishReadinessResponse, error) {
	if s == nil || s.settingService == nil || s.groupRepo == nil {
		return &MediaPublishReadinessResponse{WriteEnabled: false, Items: []MediaPublishReadinessItem{}}, nil
	}
	kind := ""
	if strings.TrimSpace(kindFilter) != "" {
		kind = normalizePublishKind(kindFilter)
		if kind == "" {
			return nil, ErrMediaPublishInvalid
		}
	}
	model := normalizeChannelPricingModelName(modelFilter)

	policySnap, _, err := s.settingService.readMediaStudioPolicy(ctx)
	if err != nil {
		return nil, err
	}
	policyDisplay := cloneMediaStudioPolicy(policySnap.Models)
	policyDisplay.applyDefaults()
	policyDisplaySnap := MediaStudioPolicySnapshot{Revision: policySnap.Revision, Models: policyDisplay}

	imageWallet, _ := s.settingService.ImageStudioWalletConfig(ctx)
	audioWallet, _ := s.settingService.AudioStudioWalletConfig(ctx)
	plazaCfg := s.settingService.ModelPlazaMediaProjectionConfig(ctx)

	var graph BundleGraph
	var hasGraph bool
	if s.apiKeyService != nil {
		if store := s.apiKeyService.VirtualBundles(); store != nil {
			if g, gErr := store.ReadBundleGraph(ctx, 0, false); gErr == nil {
				graph = g
				hasGraph = true
			}
		}
	}

	type target struct {
		kind    string
		model   string
		groupID int64
	}
	var targets []target
	if model != "" && kind != "" {
		targets = append(targets, target{
			kind:    kind,
			model:   model,
			groupID: s.defaultGroupIDFor(kind, model, imageWallet, audioWallet),
		})
	} else {
		if kind == "" || kind == MediaPlazaKindVideo {
			vidCfg := MediaStudioVideoAdminConfig(s.cfg)
			for _, vm := range vidCfg.Models {
				if model != "" && vm.ID != model {
					continue
				}
				targets = append(targets, target{kind: MediaPlazaKindVideo, model: vm.ID, groupID: vm.GroupID})
			}
		}
		if kind == "" || kind == MediaPlazaKindImage {
			imgModels := s.collectImageCatalogModelIDs(ctx, imageWallet, policyDisplaySnap.Models)
			for _, id := range imgModels {
				if model != "" && id != model {
					continue
				}
				targets = append(targets, target{kind: MediaPlazaKindImage, model: id, groupID: imageWallet.GroupID})
			}
		}
		if kind == "" || kind == MediaPlazaKindTTS {
			ttsModels := s.collectTTSCatalogModelIDs(ctx, audioWallet, policyDisplaySnap.Models)
			for _, id := range ttsModels {
				if model != "" && id != model {
					continue
				}
				targets = append(targets, target{kind: MediaPlazaKindTTS, model: id, groupID: audioWallet.GroupID})
			}
		}
	}

	groupCache := map[int64]*Group{}
	accountCache := map[int64][]*Account{}
	minRateCache := map[int64]*float64{}

	items := make([]MediaPublishReadinessItem, 0, len(targets))
	for _, tgt := range targets {
		item, err := s.diagnoseTarget(ctx, tgt.kind, tgt.model, tgt.groupID, policyDisplaySnap, imageWallet, audioWallet, plazaCfg, graph, hasGraph, groupCache, accountCache, minRateCache)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return &MediaPublishReadinessResponse{
		WriteEnabled: s.settingService.MediaPublishConsoleEnabled(ctx),
		Items:        items,
	}, nil
}

func (s *MediaPublishService) defaultGroupIDFor(kind, model string, imageWallet ImageStudioWalletConfig, audioWallet AudioStudioWalletConfig) int64 {
	switch kind {
	case MediaPlazaKindImage:
		return imageWallet.GroupID
	case MediaPlazaKindTTS:
		return audioWallet.GroupID
	case MediaPlazaKindVideo:
		if s.cfg != nil && s.cfg.Gateway.VideoStudioUnifiedGroupID > 0 {
			return s.cfg.Gateway.VideoStudioUnifiedGroupID
		}
		for _, m := range MediaStudioVideoAdminConfig(s.cfg).Models {
			if m.ID == model {
				return m.GroupID
			}
		}
		if s.cfg != nil {
			return s.cfg.Gateway.CCVideoGroupID
		}
	}
	return 0
}

func (s *MediaPublishService) collectImageCatalogModelIDs(ctx context.Context, wallet ImageStudioWalletConfig, policy MediaStudioPolicy) []string {
	set := map[string]struct{}{}
	for _, id := range openAIImageBatchModels {
		set[id] = struct{}{}
	}
	for id := range policy.Image {
		if _, ok := batchImageModelPlatform(id); ok {
			set[id] = struct{}{}
		}
	}
	if wallet.GroupID > 0 && s.groupRepo != nil {
		if g, err := s.groupRepo.GetByIDLite(ctx, wallet.GroupID); err == nil && g != nil {
			for _, m := range g.ModelAllowlist.Models {
				if _, ok := batchImageModelPlatform(m); ok {
					set[normalizeChannelPricingModelName(m)] = struct{}{}
				}
			}
		}
	}
	if len(wallet.AccountIDs) > 0 && s.accountRepo != nil {
		if accts, err := s.accountRepo.GetByIDs(ctx, wallet.AccountIDs); err == nil {
			for _, a := range accts {
				for _, m := range batchImageModelsFromAccountMapping(a) {
					if _, ok := batchImageModelPlatform(m); ok {
						set[normalizeChannelPricingModelName(m)] = struct{}{}
					}
				}
			}
		}
	}
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (s *MediaPublishService) collectTTSCatalogModelIDs(ctx context.Context, wallet AudioStudioWalletConfig, policy MediaStudioPolicy) []string {
	set := map[string]struct{}{}
	for id := range policy.Audio {
		if IsAudioWalletTTSModel(id) {
			set[id] = struct{}{}
		}
	}
	if wallet.GroupID > 0 && s.groupRepo != nil {
		if g, err := s.groupRepo.GetByIDLite(ctx, wallet.GroupID); err == nil && g != nil {
			for _, m := range g.ModelAllowlist.Models {
				if IsAudioWalletTTSModel(m) {
					set[normalizeChannelPricingModelName(m)] = struct{}{}
				}
			}
			accounts := s.loadGroupAccounts(ctx, MediaPlazaKindTTS, g.ID, ImageStudioWalletConfig{}, wallet)
			for _, a := range accounts {
				for _, m := range audioWalletModelIDs(g, a) {
					set[normalizeChannelPricingModelName(m)] = struct{}{}
				}
			}
		}
	}
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// loadGroupAccounts loads ALL non-deleted accounts bound to groupID (including temporarily
// rate-limited / unschedulable accounts) plus explicit wallet accounts, so readiness and SKU
// sync never miss temporarily unschedulable accounts.
func (s *MediaPublishService) loadGroupAccounts(ctx context.Context, kind string, groupID int64, imageWallet ImageStudioWalletConfig, audioWallet AudioStudioWalletConfig) []*Account {
	if s.accountRepo == nil || groupID <= 0 {
		return nil
	}
	byID := map[int64]*Account{}
	add := func(a *Account) {
		if a == nil || a.ID <= 0 {
			return
		}
		if _, exists := byID[a.ID]; !exists {
			clone := *a
			byID[a.ID] = &clone
		}
	}
	if kind == MediaPlazaKindImage && imageWallet.GroupID == groupID && len(imageWallet.AccountIDs) > 0 {
		if accts, err := s.accountRepo.GetByIDs(ctx, imageWallet.AccountIDs); err == nil {
			for _, a := range accts {
				add(a)
			}
		}
	}
	if kind == MediaPlazaKindTTS && audioWallet.GroupID == groupID && len(audioWallet.AccountIDs) > 0 {
		if accts, err := s.accountRepo.GetByIDs(ctx, audioWallet.AccountIDs); err == nil {
			for _, a := range accts {
				add(a)
			}
		}
	}
	loadedAll := false
	if s.repo != nil {
		if ids, err := s.repo.ListGroupAccountIDs(ctx, groupID); err == nil && len(ids) > 0 {
			if accts, gErr := s.accountRepo.GetByIDs(ctx, ids); gErr == nil {
				for _, a := range accts {
					add(a)
				}
				loadedAll = true
			}
		}
	}
	if !loadedAll {
		if list, err := s.accountRepo.ListSchedulableByGroupID(ctx, groupID); err == nil {
			for i := range list {
				add(&list[i])
			}
		}
	}
	out := make([]*Account, 0, len(byID))
	for _, a := range byID {
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b *Account) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out
}

func (s *MediaPublishService) diagnoseTarget(
	ctx context.Context,
	kind, model string,
	groupID int64,
	policySnap MediaStudioPolicySnapshot,
	imageWallet ImageStudioWalletConfig,
	audioWallet AudioStudioWalletConfig,
	plazaCfg ModelPlazaMediaProjectionConfig,
	graph BundleGraph,
	hasGraph bool,
	groupCache map[int64]*Group,
	accountCache map[int64][]*Account,
	minRateCache map[int64]*float64,
) (MediaPublishReadinessItem, error) {
	var g *Group
	if groupID > 0 {
		var ok bool
		g, ok = groupCache[groupID]
		if !ok {
			loaded, err := s.groupRepo.GetByIDLite(ctx, groupID)
			if err == nil {
				g = loaded
			} else if !errors.Is(err, ErrGroupNotFound) {
				return MediaPublishReadinessItem{}, err
			}
			groupCache[groupID] = g
		}
	}

	var accounts []*Account
	if g != nil {
		var ok bool
		accounts, ok = accountCache[g.ID]
		if !ok {
			accounts = s.loadGroupAccounts(ctx, kind, g.ID, imageWallet, audioWallet)
			accountCache[g.ID] = accounts
		}
	}

	var minUserRate *float64
	if g != nil && s.repo != nil {
		if cached, ok := minRateCache[g.ID]; ok {
			minUserRate = cached
		} else {
			r, err := s.repo.MinUserGroupRate(ctx, g.ID)
			if err == nil {
				minUserRate = r
			}
			minRateCache[g.ID] = minUserRate
		}
	}

	codeCheck := s.evaluateCodeCheck(ctx, kind, model)
	pricingCheck := s.evaluatePricingCheck(kind, model, g)
	allowCheck := s.evaluateAllowlistCheck(kind, model, g, imageWallet, audioWallet)
	upstreamCheck := s.evaluateUpstreamCheck(kind, model, g, accounts)
	policyCheck := evaluatePolicyCheck(kind, model, policySnap.Models)
	marginCheck := s.evaluateMarginCheck(kind, model, g, accounts, minUserRate, false)
	surfaces := s.evaluateSurfaces(kind, model, g, codeCheck, pricingCheck, allowCheck, upstreamCheck, policyCheck, plazaCfg, graph, hasGraph)

	var blockers []string
	var warnings []string

	if codeCheck.Status != "ok" {
		if !codeCheck.Spec || !codeCheck.Catalogue {
			blockers = append(blockers, "CODE_CAPABILITY_MISSING")
		}
		if codeCheck.DBConstraint == "missing" {
			blockers = append(blockers, "MIGRATION_MISSING")
		}
	}
	if g == nil {
		blockers = append(blockers, "GROUP_NOT_FOUND")
	}
	switch pricingCheck.Status {
	case "missing":
		blockers = append(blockers, "PRICING_MISSING")
	case "invalid":
		blockers = append(blockers, "PRICING_INVALID")
	}
	if !allowCheck.InAllowlist {
		blockers = append(blockers, "ALLOWLIST_MISSING")
	}
	switch upstreamCheck.Status {
	case "missing":
		blockers = append(blockers, "UPSTREAM_UNAVAILABLE")
	case "partial":
		warnings = append(warnings, "UPSTREAM_SKUS_PARTIAL")
	}
	for _, a := range upstreamCheck.Accounts {
		if len(a.DelistedSKUs) > 0 {
			warnings = append(warnings, "EXTRA_DELISTED_SKUS")
			break
		}
	}
	if marginCheck.Status == "blocker" {
		blockers = append(blockers, "NEGATIVE_MARGIN")
	}
	if !plazaCfg.Enabled {
		warnings = append(warnings, "PLAZA_PROJECTION_DISABLED")
	}

	revs := MediaPublishRevisions{
		Policy:   policySnap.Revision,
		Accounts: make(map[string]string, len(accounts)),
	}
	groupName := ""
	if g != nil {
		groupName = g.Name
		revs.GroupUpdatedAt = formatRevisionTime(g.UpdatedAt)
	}
	for _, a := range accounts {
		revs.Accounts[strconv.FormatInt(a.ID, 10)] = formatRevisionTime(a.UpdatedAt)
	}

	label, provider := mediaModelLabelAndProvider(kind, model, accounts)
	if blockers == nil {
		blockers = []string{}
	}
	if warnings == nil {
		warnings = []string{}
	}

	var registryStatus string
	if kind == MediaPlazaKindVideo {
		registryStatus = currentRegistry().models[model].Status
	}
	return MediaPublishReadinessItem{
		RegistryStatus: registryStatus,
		Model:          model,
		Label:          label,
		Kind:           kind,
		Provider:       provider,
		GroupID:        groupID,
		GroupName:      groupName,
		Revisions:      revs,
		Checks: MediaPublishChecks{
			Code:      codeCheck,
			Pricing:   pricingCheck,
			Allowlist: allowCheck,
			Upstream:  upstreamCheck,
			Policy:    policyCheck,
			Margin:    marginCheck,
			Surfaces:  surfaces,
		},
		Blockers: blockers,
		Warnings: warnings,
	}, nil
}

func mediaModelLabelAndProvider(kind, model string, accounts []*Account) (string, string) {
	if kind == MediaPlazaKindVideo {
		sm := studioModel(model)
		lbl := sm.Label
		if lbl == "" {
			lbl = model
		}
		prov := sm.Provider
		if prov == "" {
			prov = videoStudioModelFamily(model)
		}
		return lbl, prov
	}
	if kind == MediaPlazaKindImage {
		if p, ok := batchImageModelPlatform(model); ok {
			return model, p
		}
	}
	if kind == MediaPlazaKindTTS && len(accounts) > 0 {
		return model, accounts[0].Platform
	}
	return model, ""
}

func (s *MediaPublishService) evaluateCodeCheck(ctx context.Context, kind, model string) MediaPublishCodeCheck {
	check := MediaPublishCodeCheck{Status: "missing", DBConstraint: "n/a"}
	switch kind {
	case MediaPlazaKindVideo:
		check.Catalogue = isVideoStudioCatalogueModel(model)
		_, isCC := ccModelSpecFor(model)
		_, isWan := goodPutWanSpec(model)
		check.Spec = isCC || isWan || model == MuseVideoModel || model == GoodPutH3Model || model == KlingVideoModel
		if isCC {
			if s.repo != nil {
				dbRes, err := s.repo.CheckVideoDBConstraints(ctx, model)
				if err != nil {
					check.DBConstraint = "unknown"
				} else if dbRes.Supported {
					check.DBConstraint = "ok"
				} else {
					check.DBConstraint = "missing"
				}
			} else {
				check.DBConstraint = "ok"
			}
		}
		if check.Spec && check.Catalogue && check.DBConstraint != "missing" {
			check.Status = "ok"
		}
	case MediaPlazaKindImage:
		_, ok := batchImageModelPlatform(model)
		check.Spec = ok
		check.Catalogue = ok
		if ok {
			check.Status = "ok"
		}
	case MediaPlazaKindTTS:
		ok := IsAudioWalletTTSModel(model)
		check.Spec = ok
		check.Catalogue = ok
		if ok {
			check.Status = "ok"
		}
	}
	return check
}

func (s *MediaPublishService) evaluatePricingCheck(kind, model string, g *Group) MediaPublishPricingCheck {
	out := MediaPublishPricingCheck{
		Status:        "missing",
		Currency:      PricingCurrencyCNY,
		RequiredTiers: []string{},
		Present:       []string{},
		Invalid:       []string{},
		CurrentTiers:  map[string]float64{},
	}
	if g == nil {
		return out
	}

	switch kind {
	case MediaPlazaKindVideo:
		if IsCCVideoModel(model) {
			out.Storage = "model_pricing"
			out.RequiredTiers = CCVideoAdminPriceTiers(model)
			card := matchGroupModelPricing(g, model)
			if card == nil {
				return out
			}
			if card.BillingMode != BillingModeVideo || card.Currency != PricingCurrencyCNY || !slices.Equal(card.Models, []string{model}) {
				out.Status = "invalid"
				out.Invalid = append(out.Invalid, "card_metadata")
				return out
			}
			spec, _ := ccModelSpecFor(model)
			seen := map[string]bool{}
			for _, iv := range card.Intervals {
				if spec.archivedPrice(iv.TierLabel) {
					continue
				}
				if seen[iv.TierLabel] {
					out.Invalid = append(out.Invalid, "duplicate:"+iv.TierLabel)
					continue
				}
				seen[iv.TierLabel] = true
				if iv.PerRequestPrice != nil && finitePositiveVideoCost(*iv.PerRequestPrice) {
					out.CurrentTiers[iv.TierLabel] = *iv.PerRequestPrice
					out.Present = append(out.Present, iv.TierLabel)
				} else {
					out.Invalid = append(out.Invalid, iv.TierLabel)
				}
			}
			if len(out.Present) == 0 && len(spec.Resolutions) == 1 && card.PerRequestPrice != nil && finitePositiveVideoCost(*card.PerRequestPrice) {
				out.CurrentTiers[spec.Resolutions[0]] = *card.PerRequestPrice
				out.Present = append(out.Present, spec.Resolutions[0])
			}
			slices.Sort(out.Present)

			for _, res := range spec.Resolutions {
				_, hasBase := out.CurrentTiers[res+":base"]
				_, hasStep := out.CurrentTiers[res+":step"]
				if hasBase != hasStep {
					out.Invalid = append(out.Invalid, res+":unpaired_base_step")
					continue
				}
				if _, _, ok := validCCTierTariffKeys(out.CurrentTiers, res); ok {
					continue
				}
				// Allow legacy per-second tier keys (e.g. "720p:nv:second") during migration.
				t := ccTariff{model: model, factor: 1, userPrices: out.CurrentTiers}
				if !hasBase && finitePositiveVideoCost(t.userSecondPrice(res, false)) {
					continue
				}
				if CCVideoUsesBasePlusStep(model) {
					out.Invalid = append(out.Invalid, res+":missing_base_step")
				} else {
					out.Invalid = append(out.Invalid, res+":missing")
				}
			}
			tariff := ccPriceTable(g, model, 1, nil)
			for _, res := range spec.Resolutions {
				for _, sec := range []int{spec.MinSeconds, spec.MaxSeconds} {
					_, _, _, amt, _, ok := tariff.resolveUserCharge(res, sec, spec.MinSeconds, false)
					if !ok || !finitePositiveVideoCost(amt) {
						out.Invalid = append(out.Invalid, fmt.Sprintf("%s@%ds", res, sec))
					}
				}
			}
			slices.Sort(out.Invalid)
			out.Invalid = slices.Compact(out.Invalid)
			if len(out.Invalid) > 0 {
				out.Status = "invalid"
			} else {
				out.Status = "ok"
			}
			return out
		}

		if spec, ok := goodPutWanSpec(model); ok {
			// VideoModelPrices / VideoPrice* are settled via settleCostWithPolicy (USD native).
			out.Storage = "video_model_prices"
			out.Currency = PricingCurrencyUSD
			for _, t := range spec.tiers {
				out.RequiredTiers = append(out.RequiredTiers, t.resolution)
				if v := g.GetVideoPriceForModel(model, t.resolution); v != nil && finitePositiveVideoCost(*v) {
					out.CurrentTiers[t.resolution] = *v
					out.Present = append(out.Present, t.resolution)
				} else {
					out.Invalid = append(out.Invalid, t.resolution)
				}
			}
			if len(out.Present) == 0 {
				out.Status = "missing"
			} else if len(out.Invalid) > 0 {
				out.Status = "invalid"
			} else {
				out.Status = "ok"
			}
			return out
		}

		// Muse / H3 / Kling v3
		out.Storage = "model_pricing"
		out.Currency = PricingCurrencyUSD
		out.RequiredTiers = []string{VideoBillingResolution720P}
		if card := matchGroupModelPricing(g, model); card != nil && card.BillingMode == BillingModeVideo {
			if cur := strings.ToUpper(strings.TrimSpace(card.Currency)); cur == PricingCurrencyCNY || cur == PricingCurrencyUSD {
				out.Currency = cur
			}
			for _, iv := range card.Intervals {
				if iv.PerRequestPrice != nil && finitePositiveVideoCost(*iv.PerRequestPrice) {
					out.CurrentTiers[iv.TierLabel] = *iv.PerRequestPrice
					out.Present = append(out.Present, iv.TierLabel)
				}
			}
			if len(out.Present) == 0 && card.PerRequestPrice != nil && finitePositiveVideoCost(*card.PerRequestPrice) {
				out.CurrentTiers[VideoBillingResolution720P] = *card.PerRequestPrice
				out.Present = append(out.Present, VideoBillingResolution720P)
			}
		} else if v := g.GetVideoPriceForModel(model, VideoBillingResolution720P); v != nil && finitePositiveVideoCost(*v) {
			out.Storage = "video_model_prices"
			out.Currency = PricingCurrencyUSD
			out.CurrentTiers[VideoBillingResolution720P] = *v
			out.Present = append(out.Present, VideoBillingResolution720P)
		}
		if len(out.Present) > 0 {
			out.Status = "ok"
		}
		return out

	case MediaPlazaKindImage:
		out.Storage = "model_pricing"
		out.Currency = PricingCurrencyCNY
		out.RequiredTiers = []string{"1K"}
		if matchGroupModelPricing(g, model) == nil {
			out.Storage = "image_price_fallback"
		}
		for _, sz := range []string{"1K", "2K", "4K"} {
			if unit, err := imageStudioWalletUnitPrice(g, model, sz); err == nil && finitePositiveVideoCost(unit) {
				out.CurrentTiers[sz] = unit
				out.Present = append(out.Present, sz)
			}
		}
		if len(out.Present) > 0 {
			out.Status = "ok"
		}
		return out

	case MediaPlazaKindTTS:
		// Per-model card takes precedence over shared group-level TTS rate (H5).
		// Both legacy ChannelModelPricing (empty currency) and AudioTTSPricePerMillionChars default to USD (H-NEW-1).
		out.Storage = "model_pricing"
		out.Currency = PricingCurrencyUSD
		out.RequiredTiers = []string{"default"}
		if card := matchGroupModelPricing(g, model); card != nil && card.BillingMode == BillingModePerRequest {
			price := card.PerRequestPrice
			for _, iv := range card.Intervals {
				if (iv.TierLabel == "tts" || iv.TierLabel == "default") && iv.PerRequestPrice != nil {
					price = iv.PerRequestPrice
					break
				}
			}
			if price != nil && finitePositiveVideoCost(*price) {
				if cur := strings.ToUpper(strings.TrimSpace(card.Currency)); cur == PricingCurrencyCNY || cur == PricingCurrencyUSD {
					out.Currency = cur
				}
				out.CurrentTiers["default"] = *price
				out.Present = append(out.Present, "default")
				out.Status = "ok"
				return out
			}
		}
		if g.AudioTTSPricePerMillionChars != nil && finitePositiveVideoCost(*g.AudioTTSPricePerMillionChars) {
			out.Storage = "audio_tts_price_per_million_chars"
			out.Currency = PricingCurrencyUSD
			out.CurrentTiers["default"] = *g.AudioTTSPricePerMillionChars
			out.Present = append(out.Present, "default")
			out.Status = "ok"
		}
		return out
	}
	return out
}

func (s *MediaPublishService) evaluateAllowlistCheck(kind, model string, g *Group, imageWallet ImageStudioWalletConfig, audioWallet AudioStudioWalletConfig) MediaPublishAllowlistCheck {
	out := MediaPublishAllowlistCheck{Status: "missing"}
	if g == nil {
		return out
	}
	out.AllowlistEnabled = g.ModelAllowlist.Enabled
	out.InAllowlist = g.ModelAllowlist.Allows(model)
	out.GroupShapeAfter = describeGroupShape(s.cfg, g, imageWallet, audioWallet)
	if !g.ModelAllowlist.Enabled {
		out.Status = "disabled"
		out.InAllowlist = true
	} else if out.InAllowlist {
		out.Status = "ok"
	} else {
		out.Status = "missing"
	}
	return out
}

func describeGroupShape(cfg *config.Config, g *Group, imageWallet ImageStudioWalletConfig, audioWallet AudioStudioWalletConfig) string {
	if g == nil {
		return "missing"
	}
	if isConfiguredUnifiedVideoGroup(cfg, g) {
		return "unified_video"
	}
	if imageWallet.GroupID > 0 && g.ID == imageWallet.GroupID {
		if IsPlaygroundGroupBlocked(cfg, g) {
			return "image_wallet_isolated"
		}
		return "image_wallet_leaked_text"
	}
	if audioWallet.GroupID > 0 && g.ID == audioWallet.GroupID {
		if allAllowlistModelsAreTTS(g) {
			return "tts_wallet_isolated"
		}
		return "tts_wallet_mixed"
	}
	if isVideoStudioModelOnly(g) {
		return "video_only"
	}
	return "general"
}

func allAllowlistModelsAreTTS(g *Group) bool {
	if g == nil || !g.ModelAllowlist.Enabled || len(g.ModelAllowlist.Models) == 0 {
		return false
	}
	for _, m := range g.ModelAllowlist.Models {
		if !IsAudioWalletTTSModel(m) {
			return false
		}
	}
	return true
}

func (s *MediaPublishService) evaluateUpstreamCheck(kind, model string, g *Group, accounts []*Account) MediaPublishUpstreamCheck {
	out := MediaPublishUpstreamCheck{
		Status:   "missing",
		Accounts: []MediaPublishAccountReadiness{},
	}
	if g == nil || len(accounts) == 0 {
		return out
	}

	if kind == MediaPlazaKindVideo && IsCCVideoModel(model) {
		snap, _ := currentCCVideoCatalog()
		if snap != nil && !snap.SyncedAt.IsZero() {
			out.LiveCatalogSyncedAt = snap.SyncedAt.UTC().Format(time.RFC3339)
		}
		activeSKUs := ccActiveSKUs(model)
		activeIDs := make([]string, 0, len(activeSKUs))
		for _, sku := range activeSKUs {
			activeIDs = append(activeIDs, sku.ID)
		}
		slices.Sort(activeIDs)
		removedSet := map[string]bool{}
		if snap != nil {
			for _, id := range snap.RemovedSKUs[model] {
				removedSet[id] = true
			}
		}

		anyReady := false
		anyPartial := false
		for _, a := range accounts {
			if !a.supportsCCVideo() {
				continue
			}
			rawMap, hasExplicit := rawAccountModelMapping(a)
			mode := "explicit"
			if !hasExplicit {
				mode = "auto_all"
			}
			var missing, delisted, current []string
			for _, id := range activeIDs {
				if currentRegistry().allowsSKU(a, model, id) {
					current = append(current, id)
				} else {
					missing = append(missing, id)
				}
			}
			for k := range rawMap {
				if removedSet[k] {
					delisted = append(delisted, k)
				}
			}
			slices.Sort(missing)
			slices.Sort(delisted)
			slices.Sort(current)
			if missing == nil {
				missing = []string{}
			}
			if delisted == nil {
				delisted = []string{}
			}
			if current == nil {
				current = []string{}
			}
			out.Accounts = append(out.Accounts, MediaPublishAccountReadiness{
				ID:           a.ID,
				Name:         a.Name,
				Platform:     a.Platform,
				Mode:         mode,
				Schedulable:  a.IsSchedulable(),
				SharedGroups: len(a.GroupIDs) > 1,
				MissingSKUs:  missing,
				ExtraSKUs:    []string{},
				DelistedSKUs: delisted,
				CurrentSKUs:  current,
			})
			if a.IsSchedulable() && len(activeIDs) > 0 {
				if len(missing) == 0 {
					anyReady = true
				} else if len(current) > 0 {
					anyPartial = true
				}
			}
		}
		if anyReady {
			out.Status = "ok"
		} else if anyPartial {
			out.Status = "partial"
		}
		return out
	}

	// Non-CC Video / Image / TTS domain adapters.
	anyReady := false
	for _, a := range accounts {
		relevant, supported := accountSupportsMediaModel(kind, model, g, a, s.cfg)
		if !relevant {
			continue
		}
		_, hasExplicit := rawAccountModelMapping(a)
		mode := "explicit"
		if !hasExplicit {
			mode = "auto_all"
		}
		missing := []string{}
		current := []string{}
		if supported {
			current = append(current, model)
			if a.IsSchedulable() {
				anyReady = true
			}
		} else {
			missing = append(missing, model)
		}
		out.Accounts = append(out.Accounts, MediaPublishAccountReadiness{
			ID:           a.ID,
			Name:         a.Name,
			Platform:     a.Platform,
			Mode:         mode,
			Schedulable:  a.IsSchedulable(),
			SharedGroups: len(a.GroupIDs) > 1,
			MissingSKUs:  missing,
			ExtraSKUs:    []string{},
			DelistedSKUs: []string{},
			CurrentSKUs:  current,
		})
	}
	if anyReady {
		out.Status = "ok"
	} else if len(out.Accounts) > 0 {
		out.Status = "missing"
	}
	return out
}

func accountSupportsMediaModel(kind, model string, g *Group, a *Account, cfg *config.Config) (relevant bool, supported bool) {
	if a == nil || a.IsPaidFallback() {
		return false, false
	}
	switch kind {
	case MediaPlazaKindVideo:
		switch {
		case model == MuseVideoModel:
			if !a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityMuseVideo) {
				return false, false
			}
			return true, a.GetModelMapping()[model] == model
		case model == GoodPutH3Model || IsGoodPutWanVideoModel(model):
			if !a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityGoodPutVideo) {
				return false, false
			}
			return true, a.GetModelMapping()[model] == model
		case model == KlingVideoModel:
			if cfg == nil || !cfg.Gateway.WorkBuddyVideoKlingEnabled {
				return false, false
			}
			return true, a.GetModelMapping()[model] == model
		}
	case MediaPlazaKindImage:
		modelPlat, ok := batchImageModelPlatform(model)
		if !ok || a.Platform != modelPlat {
			return false, false
		}
		return true, slices.Contains(batchImageModelsFromAccountMapping(a), model)
	case MediaPlazaKindTTS:
		if !slices.Contains([]string{PlatformOpenAI, PlatformGemini, PlatformGrok}, a.Platform) {
			return false, false
		}
		if g != nil && g.Platform != PlatformComposite && g.Platform != a.Platform {
			return false, false
		}
		if a.Platform == PlatformGemini && !IsGeminiInteractionsAccount(a) {
			return false, false
		}
		return true, slices.Contains(audioWalletModelIDs(g, a), model) || a.GetModelMapping()[model] != ""
	}
	return false, false
}

func evaluatePolicyCheck(kind, model string, policy MediaStudioPolicy) MediaPublishPolicyCheck {
	mp := policy.Model(publishPolicyKind(kind), model)
	tiers := make([]string, 0, len(mp.OfficialPrices))
	for t := range mp.OfficialPrices {
		tiers = append(tiers, t)
	}
	sort.Strings(tiers)
	status := "ok"
	if mp.IsPaused() {
		status = "paused"
	}
	return MediaPublishPolicyCheck{
		Status:         status,
		Disabled:       mp.IsPaused(),
		OfficialTiers:  tiers,
		OfficialPrices: mp.OfficialPrices,
	}
}

// Audit the primary across every duration. A fallback's availability is a
// runtime decision, not a requirement to price every duration for that SKU.
// When autoAllMode is true, every CC model configured in the group (plus target) is audited
// because clearing model_mapping enables all code SKUs across every CC model (M2).
func (s *MediaPublishService) evaluateMarginCheck(
	kind, model string,
	g *Group,
	accounts []*Account,
	minUserRate *float64,
	autoAllMode bool,
) MediaPublishMarginCheck {
	if kind != MediaPlazaKindVideo || !IsCCVideoModel(model) || g == nil {
		return MediaPublishMarginCheck{Status: "n/a"}
	}
	if _, known := ccModelSpecFor(model); !known {
		return MediaPublishMarginCheck{Status: "n/a"}
	}

	modelsToCheck := []string{model}
	if autoAllMode {
		seen := map[string]bool{model: true}
		for _, id := range studioCatalogue() {
			if !IsCCVideoModel(id) || seen[id] {
				continue
			}
			if g.ModelAllowlist.Allows(id) || matchGroupModelPricing(g, id) != nil {
				modelsToCheck = append(modelsToCheck, id)
				seen[id] = true
			}
		}
		slices.Sort(modelsToCheck)
	}

	rates := []float64{resolveVideoRateMultiplier(&APIKey{Group: g}, g.RateMultiplier)}
	if !g.VideoRateIndependent && minUserRate != nil && finitePositiveVideoCost(*minUserRate) && *minUserRate < rates[0] {
		rates = append(rates, *minUserRate)
	}

	check := MediaPublishMarginCheck{Status: "ok", FloorMarkup: CCVideoMinMarkupFloor}
	var worstDeficit big.Rat
	// A temporary cooldown must not redefine the primary at publish time.
	snapshot, _ := currentCCVideoCatalog()
	for _, target := range modelsToCheck {
		spec, known := ccModelSpecFor(target)
		if !known {
			continue
		}
		// Prefer runtime-filtered live SKUs (excludes disabled, conflict, and price_anomaly SKUs);
		// fall back to registry active/canary SKUs only when no live catalog snapshot is fresh.
		skus := currentRegistry().available(target, false)
		if len(skus) == 0 && (snapshot == nil || snapshot.state("") != "fresh") {
			for _, s := range currentRegistry().skus[target] {
				if s.Status == "active" || s.Status == "canary" {
					skus = append(skus, s)
				}
			}
		}
		if !autoAllMode && len(accounts) > 0 {
			skus = slices.DeleteFunc(slices.Clone(skus), func(sku ccSKU) bool {
				return !slices.ContainsFunc(accounts, func(a *Account) bool {
					return a.IsSchedulable() && currentRegistry().allowsSKU(a, target, sku.ID)
				})
			})
		}
		for i, rate := range rates {
			tariff := ccPriceTableForSKUs(g, target, rate, nil, nil)
			for _, res := range spec.Resolutions {
				for _, video := range []bool{false, true} {
					if video && spec.MaxReferenceVideos == 0 {
						continue
					}
					if video && legacyNVOnlyTier(currentRegistry(), target, res) {
						continue
					}
					check.auditCCTier(tariff, spec, res, video, skus, i == len(rates)-1, &worstDeficit)
				}
			}
		}
	}
	return check
}

// Audit every (ratio, duration) cell against the cheapest active, non-quarantined
// candidate SKU covering that cell (matching runtime least-cost routing for pure
// per-second, pure per-request, and hybrid per-second+ramp tiers).
func (check *MediaPublishMarginCheck) auditCCTier(t ccTariff, spec ccModelSpec, res string, video bool, skus []ccSKU, reportWindows bool, worstDeficit *big.Rat) {
	if len(skus) == 0 {
		return // Account/upstream availability blockers are evaluated separately by evaluateUpstream.
	}
	var candidates []ccSKU
	for _, sku := range skus {
		if sku.matchesMaterial(res, video) {
			candidates = append(candidates, sku)
		}
	}
	if len(candidates) == 0 {
		// Model has active SKUs overall, yet this declared (resolution, material) pair has zero routable candidates.
		check.Status = "blocker"
		if check.Worst == nil {
			_, _, _, amt, _, _ := t.resolveUserCharge(res, spec.MinSeconds, spec.MinSeconds, video)
			check.Worst = &MediaPublishMarginWorst{Model: t.model, Tier: res, Seconds: spec.MinSeconds, Rate: t.factor,
				User: amt, HasVideo: video, PrimarySKU: "unavailable"}
		}
		return
	}
	ratios := spec.Ratios
	if len(ratios) == 0 {
		ratios = []string{""}
	}
	slices.SortStableFunc(candidates, func(a, b ccSKU) int {
		if a.UpstreamUnit != b.UpstreamUnit {
			if a.UpstreamUnit == "second" {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.UpstreamCost, b.UpstreamCost)
	})
	var windows []MediaPublishFallbackWindow
	if reportWindows && len(candidates) > 1 {
		for _, sku := range candidates[1:] {
			windows = append(windows, MediaPublishFallbackWindow{Model: t.model, Tier: res, HasVideo: video, SKU: sku.ID, Rate: t.factor, AlwaysBlocked: true})
		}
	}
	priced := false
	for sec := spec.MinSeconds; sec <= spec.MaxSeconds; sec++ {
		_, _, _, amt, units, ok := t.resolveUserCharge(res, sec, spec.MinSeconds, video)
		if !ok {
			continue // Missing tariffs are handled by the pricing checks.
		}
		priced = true
		for _, ratio := range ratios {
			var bestSKU ccSKU
			var bestCost int64
			for _, sku := range candidates {
				if ratio != "" && !sku.matchesCanvas(res, ratio, video) {
					continue
				}
				c := sku.costUnits(sec)
				if c > 0 && (bestCost <= 0 || c < bestCost) {
					bestSKU, bestCost = sku, c
				}
			}
			if bestCost <= 0 {
				// No routable candidate covers this (ratio, duration) cell.
				if check.Worst == nil {
					check.Status = "blocker"
					check.Worst = &MediaPublishMarginWorst{Model: t.model, Tier: res, Seconds: sec, Rate: t.factor,
						User: amt, HasVideo: video, PrimarySKU: "unavailable"}
				} else {
					check.Status = "blocker"
				}
				continue
			}
			if !meetsCCMarginFloor(bestCost, units, CCVideoMinMarkupFloor) {
				deficit := new(big.Rat).Mul(big.NewRat(bestCost, 1), ccDecimal(CCVideoMinMarkupFloor))
				deficit.Add(deficit, big.NewRat(bestCost-units, 1))
				if check.Worst == nil || deficit.Cmp(worstDeficit) > 0 {
					worstDeficit.Set(deficit)
					markup, gross := ccMarkupAndGrossMargin(bestCost, units)
					check.Status = "blocker"
					check.Worst = &MediaPublishMarginWorst{Model: t.model, Tier: res, Seconds: sec, Rate: t.factor,
						User: amt, UpstreamMax: float64(bestCost) / 1e8, HasVideo: video, PrimarySKU: bestSKU.ID,
						ActualMarkup: markup, ActualGrossMargin: gross}
				}
			}
		}
		for j := range windows {
			if !meetsCCMarginFloor(candidates[j+1].costUnits(sec), units, CCVideoMinMarkupFloor) {
				continue
			}
			w := &windows[j]
			if w.AlwaysBlocked {
				w.MinProfitableSeconds, w.AlwaysBlocked = sec, false
			}
			w.MaxProfitableSeconds = sec
		}
	}
	if priced {
		check.FallbackWindows = append(check.FallbackWindows, windows...)
	}
}

func (s *MediaPublishService) evaluateSurfaces(
	kind, model string,
	g *Group,
	code MediaPublishCodeCheck,
	pricing MediaPublishPricingCheck,
	allow MediaPublishAllowlistCheck,
	upstream MediaPublishUpstreamCheck,
	policy MediaPublishPolicyCheck,
	plazaCfg ModelPlazaMediaProjectionConfig,
	graph BundleGraph,
	hasGraph bool,
) MediaPublishSurfacesCheck {
	apiGW := g != nil && g.IsActive() && code.Status == "ok" && pricing.Status == "ok" && allow.InAllowlist && upstream.Status != "missing"
	studio := apiGW && !policy.Disabled
	cli := studio
	plaza := studio && plazaCfg.Enabled

	bundles := []MediaPublishBundleSurface{}
	if hasGraph && g != nil {
		epScope := ""
		switch kind {
		case MediaPlazaKindImage:
			epScope = "images_batch"
		case MediaPlazaKindVideo:
			epScope = "videos"
		case MediaPlazaKindTTS:
			epScope = "audio_speech"
		}
		ep := bundleEndpoints[epScope]
		for _, b := range graph.Bundles {
			if b == nil || b.State != "published" {
				continue
			}
			for _, r := range b.Published {
				if !r.Enabled || r.TargetID != g.ID || r.Capability != ep.Capability {
					continue
				}
				entry := graph.Groups[b.GroupID]
				name := b.Name
				if entry != nil && entry.Name != "" {
					name = entry.Name
				}
				reachable := false
				reason := ""
				switch {
				case !graph.Enabled:
					reason = "bundles_disabled"
				case !allow.InAllowlist:
					reason = "leaf_allowlist"
				case policy.Disabled:
					reason = "policy_disabled"
				case pricing.Status != "ok":
					reason = "pricing_missing"
				case upstream.Status == "missing":
					reason = "upstream_unavailable"
				default:
					reachable = true
				}
				slotName := r.SlotKey
				if slotName == "" {
					slotName = r.Capability
				}
				bundles = append(bundles, MediaPublishBundleSurface{
					ID:        b.GroupID,
					Name:      name,
					Slot:      slotName,
					Reachable: reachable,
					Reason:    reason,
				})
				break
			}
		}
		slices.SortFunc(bundles, func(a, b MediaPublishBundleSurface) int {
			if a.ID < b.ID {
				return -1
			}
			if a.ID > b.ID {
				return 1
			}
			return 0
		})
	}

	return MediaPublishSurfacesCheck{
		APIGateway: apiGW,
		WebStudio:  studio,
		CLI:        cli,
		ModelPlaza: plaza,
		Bundles:    bundles,
	}
}

// --- Stateless Plan & Single-Transaction Apply ---

type computedPublishPlan struct {
	response   MediaPublishPlanResponse
	txInput    MediaPublishApplyTxInput
	newRawJSON string
}

func (s *MediaPublishService) Plan(ctx context.Context, req MediaPublishPlanRequest) (*MediaPublishPlanResponse, error) {
	computed, err := s.computePlan(ctx, req)
	if err != nil {
		return nil, err
	}
	return &computed.response, nil
}

// Apply recomputes the plan from live DB state, verifies stateless plan_id + CAS,
// executes one atomic PG transaction with outbox events, and invalidates caches AFTER commit.
func (s *MediaPublishService) Apply(ctx context.Context, req MediaPublishApplyRequest) (*MediaPublishApplyResponse, error) {
	if s == nil || s.settingService == nil || s.repo == nil {
		return nil, ErrMediaPublishDisabled
	}
	if !s.settingService.MediaPublishConsoleEnabled(ctx) {
		return nil, ErrMediaPublishDisabled
	}
	if !req.Confirm || strings.TrimSpace(req.PlanID) == "" {
		return nil, ErrMediaPublishInvalid
	}

	computed, err := s.computePlan(ctx, req.MediaPublishPlanRequest)
	if err != nil {
		return nil, err
	}

	if computed.response.PlanID != req.PlanID {
		// Idempotent retry check: if live DB already matches the exact desired post-state
		// (zero diffs and zero blockers), return an idempotent no-op instead of 409.
		if len(computed.response.Diffs) == 0 && len(computed.response.Blockers) == 0 {
			return &MediaPublishApplyResponse{
				Applied:     false,
				Noop:        true,
				Idempotent:  true,
				PlanID:      computed.response.PlanID,
				GroupID:     computed.response.GroupID,
				Model:       computed.response.Model,
				Phase:       computed.response.Phase,
				Invalidated: []int64{},
				Surfaces:    computed.response.Surfaces,
				Warnings:    computed.response.Warnings,
			}, nil
		}
		return nil, ErrMediaPublishConflict
	}

	if len(computed.response.Blockers) > 0 {
		return nil, ErrMediaPublishBlocked.WithMetadata(map[string]string{
			"blockers": strings.Join(computed.response.Blockers, ","),
		})
	}

	if len(computed.response.Diffs) == 0 {
		return &MediaPublishApplyResponse{
			Applied:     false,
			Noop:        true,
			PlanID:      computed.response.PlanID,
			GroupID:     computed.response.GroupID,
			Model:       computed.response.Model,
			Phase:       computed.response.Phase,
			Invalidated: []int64{},
			Surfaces:    computed.response.Surfaces,
			Warnings:    computed.response.Warnings,
		}, nil
	}

	// Single PG transaction: FOR UPDATE CAS + minimal JSON patches + scheduler_outbox.
	// Caches are NEVER touched before Commit returns nil.
	if err := s.repo.ApplyPublishAtomic(ctx, computed.txInput); err != nil {
		return nil, err
	}

	// Post-commit cache invalidation uses WithoutCancel so client disconnect cannot skip invalidation (L6).
	patchedAccountIDs := make([]int64, 0, len(computed.txInput.Accounts))
	for _, ap := range computed.txInput.Accounts {
		patchedAccountIDs = append(patchedAccountIDs, ap.AccountID)
	}
	invalidated := s.invalidatePostCommitCaches(ctx, computed.response.GroupID, patchedAccountIDs, computed.newRawJSON)

	return &MediaPublishApplyResponse{
		Applied:     true,
		Noop:        false,
		PlanID:      computed.response.PlanID,
		GroupID:     computed.response.GroupID,
		Model:       computed.response.Model,
		Phase:       computed.response.Phase,
		Invalidated: invalidated,
		Surfaces:    computed.response.Surfaces,
		Warnings:    computed.response.Warnings,
	}, nil
}

func (s *MediaPublishService) invalidatePostCommitCaches(ctx context.Context, groupID int64, patchedAccountIDs []int64, newPolicyRaw string) []int64 {
	invCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	// Synchronously refresh scheduler snapshots for patched accounts so scheduling
	// observes updated model_mapping immediately without waiting for async outbox polling.
	if s.schedulerCache != nil && s.accountRepo != nil && len(patchedAccountIDs) > 0 {
		if accounts, err := s.accountRepo.GetByIDs(invCtx, patchedAccountIDs); err == nil {
			for _, acc := range accounts {
				if acc != nil {
					_ = PublishSchedulerAccountSnapshot(invCtx, s.schedulerCache, acc)
				}
			}
		}
	}

	invalidated := []int64{}
	if s.authCache != nil && groupID > 0 {
		s.authCache.InvalidateAuthCacheByGroupID(invCtx, groupID)
		invalidated = append(invalidated, groupID)

		if s.apiKeyService != nil {
			if store := s.apiKeyService.VirtualBundles(); store != nil {
				if graph, err := store.ReadBundleGraph(invCtx, 0, false); err == nil {
					for _, ancID := range graph.Ancestors(groupID) {
						s.authCache.InvalidateAuthCacheByGroupID(invCtx, ancID)
						invalidated = append(invalidated, ancID)
					}
				}
			}
		}
	}
	if newPolicyRaw != "" && s.settingService != nil {
		s.settingService.publishMediaCatalogueDisplayRaw(newPolicyRaw)
	}
	s.invalidatePlazaCaches()
	return invalidated
}

func (s *MediaPublishService) computePlan(ctx context.Context, req MediaPublishPlanRequest) (*computedPublishPlan, error) {
	if s == nil || s.settingService == nil || s.groupRepo == nil {
		return nil, ErrMediaPublishInvalid
	}
	kind := normalizePublishKind(req.Kind)
	model := normalizeChannelPricingModelName(req.Model)
	phase := strings.ToLower(strings.TrimSpace(req.Phase))
	if phase == "" {
		phase = MediaPublishPhaseLive
	}
	if kind == "" || model == "" || !mediaStudioModelID.MatchString(model) ||
		(phase != MediaPublishPhaseStage && phase != MediaPublishPhaseLive && phase != MediaPublishPhaseUnlist) {
		return nil, ErrMediaPublishInvalid
	}

	imageWallet, _ := s.settingService.ImageStudioWalletConfig(ctx)
	audioWallet, _ := s.settingService.AudioStudioWalletConfig(ctx)
	plazaCfg := s.settingService.ModelPlazaMediaProjectionConfig(ctx)

	groupID := req.GroupID
	if groupID <= 0 {
		groupID = s.defaultGroupIDFor(kind, model, imageWallet, audioWallet)
	}
	if groupID <= 0 {
		return nil, ErrMediaPublishInvalid
	}

	groupBefore, err := s.groupRepo.GetByIDLite(ctx, groupID)
	if err != nil {
		return nil, err
	}
	// IMPORTANT (H1): Never call applyDefaults() on policySnap.Models before cloning for write,
	// otherwise code-seeded official prices would be permanently materialized into settings!
	policySnap, policyRawBefore, err := s.settingService.readMediaStudioPolicy(ctx)
	if err != nil {
		return nil, err
	}

	accountsBefore := s.loadGroupAccounts(ctx, kind, groupID, imageWallet, audioWallet)
	accountsByID := make(map[int64]*Account, len(accountsBefore))
	allowedGroupMemberIDs := make(map[int64]bool, len(accountsBefore))
	for _, a := range accountsBefore {
		accountsByID[a.ID] = a
		allowedGroupMemberIDs[a.ID] = true
	}
	if kind == MediaPlazaKindImage && imageWallet.GroupID == groupID {
		for _, id := range imageWallet.AccountIDs {
			allowedGroupMemberIDs[id] = true
		}
	}
	if kind == MediaPlazaKindTTS && audioWallet.GroupID == groupID {
		for _, id := range audioWallet.AccountIDs {
			allowedGroupMemberIDs[id] = true
		}
	}

	var graph BundleGraph
	var hasGraph bool
	if s.apiKeyService != nil {
		if store := s.apiKeyService.VirtualBundles(); store != nil {
			if g, gErr := store.ReadBundleGraph(ctx, 0, false); gErr == nil {
				graph = g
				hasGraph = true
			}
		}
	}

	allowAction := strings.ToLower(strings.TrimSpace(req.Allowlist))
	if allowAction == "" {
		switch phase {
		case MediaPublishPhaseStage:
			allowAction = MediaPublishAllowlistKeep
		case MediaPublishPhaseLive:
			allowAction = MediaPublishAllowlistAdd
		case MediaPublishPhaseUnlist:
			allowAction = MediaPublishAllowlistRemove
		}
	}
	if allowAction != MediaPublishAllowlistAdd && allowAction != MediaPublishAllowlistKeep && allowAction != MediaPublishAllowlistRemove {
		return nil, ErrMediaPublishInvalid
	}

	var blockers []string
	var warnings []string
	diffs := []MediaPublishEntityDiff{}

	// M1: Stage phase MUST NOT add the model to allowlist (direct API keys bypass policy.disabled).
	if phase == MediaPublishPhaseStage && allowAction == MediaPublishAllowlistAdd {
		blockers = append(blockers, "STAGE_CANNOT_ALLOWLIST")
		allowAction = MediaPublishAllowlistKeep
	}

	// 1. Code & DB constraint guard (mandatory except unlist).
	codeCheck := s.evaluateCodeCheck(ctx, kind, model)
	if phase != MediaPublishPhaseUnlist {
		if !codeCheck.Spec || !codeCheck.Catalogue {
			blockers = append(blockers, "CODE_CAPABILITY_MISSING")
		}
		if codeCheck.DBConstraint == "missing" {
			blockers = append(blockers, "MIGRATION_MISSING")
		}
	}

	// 2. Simulate Group patch (pricing + allowlist).
	groupAfter := cloneGroupForSimulation(groupBefore)
	groupPatch := &MediaPublishGroupPatch{
		GroupID:           groupBefore.ID,
		ExpectedUpdatedAt: groupBefore.UpdatedAt,
	}
	groupDirty := false

	// Allowlist simulation (H3 & H4 hardened).
	switch allowAction {
	case MediaPublishAllowlistAdd:
		if !groupAfter.ModelAllowlist.Enabled {
			// H3: Never flip a disabled (allow-all) allowlist to enabled with only one model.
			warnings = append(warnings, "ALLOWLIST_DISABLED_ALL_ALLOWED")
		} else {
			alreadyPresent := slices.ContainsFunc(groupAfter.ModelAllowlist.Models, func(m string) bool {
				return normalizeChannelPricingModelName(m) == model
			})
			if !alreadyPresent {
				next := append(slices.Clone(groupAfter.ModelAllowlist.Models), model)
				groupAfter.ModelAllowlist.Models = next
				groupPatch.UpdateAllowlist = true
				groupPatch.NewAllowlist = groupAfter.ModelAllowlist
				groupDirty = true
				diffs = append(diffs, MediaPublishEntityDiff{
					Entity:   "group",
					EntityID: strconv.FormatInt(groupBefore.ID, 10),
					Field:    "models_list_config",
					Before:   groupBefore.ModelAllowlist,
					After:    groupAfter.ModelAllowlist,
				})
			}
		}
	case MediaPublishAllowlistRemove:
		// H4: Remove all case-insensitive normalized matches, then assert Allows(model) is false.
		if groupAfter.ModelAllowlist.Enabled {
			next := make([]string, 0, len(groupAfter.ModelAllowlist.Models))
			removedAny := false
			for _, m := range groupAfter.ModelAllowlist.Models {
				if normalizeChannelPricingModelName(m) == model {
					removedAny = true
					continue
				}
				next = append(next, m)
			}
			if removedAny {
				groupAfter.ModelAllowlist.Models = next
				groupPatch.UpdateAllowlist = true
				groupPatch.NewAllowlist = groupAfter.ModelAllowlist
				groupDirty = true
				diffs = append(diffs, MediaPublishEntityDiff{
					Entity:   "group",
					EntityID: strconv.FormatInt(groupBefore.ID, 10),
					Field:    "models_list_config",
					Before:   groupBefore.ModelAllowlist,
					After:    groupAfter.ModelAllowlist,
				})
			}
		}
		if groupAfter.ModelAllowlist.Allows(model) {
			blockers = append(blockers, "ALLOWLIST_PATTERN_RETAINS_MODEL")
		}
	}

	// Pricing simulation (minimal patch: only touch target model's card/entry; H5 & M6 hardened).
	if req.Pricing != nil && len(req.Pricing.Tiers) > 0 && phase != MediaPublishPhaseUnlist {
		if err := applyMinimalPricingPatch(kind, model, groupBefore, groupAfter, req.Pricing, groupPatch, &diffs); err != nil {
			blockers = append(blockers, "PRICING_INVALID")
		} else if groupPatch.UpdateModelPricing || groupPatch.UpdateVideoModelPrices || groupPatch.UpdateImagePrices {
			groupDirty = true
		}
	}

	// Guard 1: Group shape invariant AFTER simulated write.
	if !groupShapeValidAfterWrite(s.cfg, kind, groupBefore, groupAfter, imageWallet, audioWallet) {
		blockers = append(blockers, "GROUP_SHAPE_BROKEN")
	}

	// Guard 2: Pricing guard AFTER simulated write (mandatory for stage/live).
	pricingCheck := s.evaluatePricingCheck(kind, model, groupAfter)
	if phase != MediaPublishPhaseUnlist {
		switch pricingCheck.Status {
		case "missing":
			blockers = append(blockers, "PRICING_MISSING")
		case "invalid":
			blockers = append(blockers, "PRICING_INVALID")
		}
		// Never allow manual media publish to introduce v4-only tariff semantics
		// (3-key hybrid ramp or per-second override on a base_plus_second model)
		// before the active registry has persisted capability v4 across the cluster.
		if kind == MediaPlazaKindVideo && groupAfter != nil {
			if spec, known := ccModelSpecFor(model); known {
				tariff := ccPriceTableForSKUs(groupAfter, model, 1, nil, nil)
				if ccTariffRequiresV4(spec, tariff.userPrices) && currentRegistry().payload.RequiredCapability < 4 {
					blockers = append(blockers, "CAPABILITY_GATE_BLOCKED")
				}
			}
		}
	}

	// 3. Simulate Account upstream SKU patches (B1, H2, M3, M4, M5, L7 hardened).
	autoAllMode := false
	accountPatches := []MediaPublishAccountPatch{}
	planTargetAccountRevs := map[string]string{}
	simulatedAccounts := make([]*Account, 0, len(accountsBefore))
	for _, a := range accountsBefore {
		simulatedAccounts = append(simulatedAccounts, cloneAccountForSimulation(a))
	}
	simByID := make(map[int64]*Account, len(simulatedAccounts))
	for _, a := range simulatedAccounts {
		simByID[a.ID] = a
	}

	upstreamMode := ""
	if req.Upstream != nil {
		upstreamMode = strings.ToLower(strings.TrimSpace(req.Upstream.Mode))
	}
	if upstreamMode != "" && upstreamMode != MediaPublishUpstreamKeep && phase != MediaPublishPhaseUnlist {
		if upstreamMode != MediaPublishUpstreamSyncExplicit && upstreamMode != MediaPublishUpstreamAutoAll {
			return nil, ErrMediaPublishInvalid
		}
		if upstreamMode == MediaPublishUpstreamAutoAll {
			autoAllMode = true
		}
		targetIDs := slices.Clone(req.Upstream.AccountIDs)
		slices.Sort(targetIDs)
		targetIDs = slices.Compact(targetIDs)

		if len(targetIDs) == 0 {
			blockers = append(blockers, "UPSTREAM_ACCOUNTS_REQUIRED")
		}

		for _, aid := range targetIDs {
			orig := accountsByID[aid]
			sim := simByID[aid]
			if orig == nil {
				if s.accountRepo != nil {
					if fetched, fErr := s.accountRepo.GetByIDs(ctx, []int64{aid}); fErr == nil && len(fetched) == 1 {
						orig = fetched[0]
					}
				}
			}
			// M4: Account MUST belong to target group or configured wallet pool.
			if orig == nil || (!allowedGroupMemberIDs[aid] && !slices.Contains(orig.GroupIDs, groupID)) {
				blockers = append(blockers, "ACCOUNT_NOT_IN_GROUP")
				continue
			}
			if sim == nil {
				sim = cloneAccountForSimulation(orig)
				simByID[aid] = sim
				simulatedAccounts = append(simulatedAccounts, sim)
			}
			// Record revision ONLY for targeted accounts (M3).
			planTargetAccountRevs[strconv.FormatInt(orig.ID, 10)] = formatRevisionTime(orig.UpdatedAt)

			patch, skuBlocker := buildMinimalAccountMappingPatch(
				kind, model, groupAfter, orig, sim, upstreamMode, req.Upstream.ConvertEmptyToExplicit, s.cfg, &diffs,
			)
			if skuBlocker != "" {
				blockers = append(blockers, skuBlocker)
				continue
			}
			if patch != nil {
				accountPatches = append(accountPatches, *patch)
			}
		}
	}

	// Guard 3: Upstream readiness check AFTER simulated patches.
	upstreamCheck := s.evaluateUpstreamCheck(kind, model, groupAfter, simulatedAccounts)
	if phase == MediaPublishPhaseLive && upstreamCheck.Status == "missing" {
		blockers = append(blockers, "UPSTREAM_UNAVAILABLE")
	}

	// 4. Simulate Policy patch (settings.media_studio_model_policy) on clean un-defaulted policySnap (H1).
	policyAfter := cloneMediaStudioPolicy(policySnap.Models)
	pKind := publishPolicyKind(kind)
	currentModelPolicy := policyAfter.Model(pKind, model)
	nextModelPolicy := currentModelPolicy
	nextModelPolicy.OfficialPrices = maps.Clone(currentModelPolicy.OfficialPrices)
	if nextModelPolicy.OfficialPrices == nil {
		nextModelPolicy.OfficialPrices = map[string]MediaStudioOfficialPrice{}
	}

	if req.Policy != nil && req.Policy.Disabled != nil {
		nextModelPolicy.Disabled = *req.Policy.Disabled
	} else {
		switch phase {
		case MediaPublishPhaseLive:
			nextModelPolicy.Disabled = false
		case MediaPublishPhaseUnlist:
			nextModelPolicy.Disabled = true
		case MediaPublishPhaseStage:
			// M-NEW-1: Stage writes pricing/SKU while keeping unlaunched models hidden even when
			// allowlist is disabled or covered by a wildcard pattern; already-live models with an
			// explicit enabled policy entry remain enabled when staged for price adjustments.
			if !hasExplicitEnabledPolicy(policySnap.Models, pKind, model) {
				nextModelPolicy.Disabled = true
			}
		}
	}
	if req.Policy != nil && req.Policy.OfficialPrices != nil {
		nextModelPolicy.OfficialPrices = maps.Clone(req.Policy.OfficialPrices)
	}

	policyChanged := nextModelPolicy.Disabled != currentModelPolicy.Disabled || !officialPricesEqual(currentModelPolicy.OfficialPrices, nextModelPolicy.OfficialPrices)
	var policyPatch *MediaPublishPolicyPatch
	newPolicyRaw := ""
	if policyChanged {
		change := MediaStudioPolicyChange{
			ExpectedRevision: policySnap.Revision,
			Kind:             pKind,
			Model:            model,
			Policy:           nextModelPolicy,
		}
		if policyExceedsDomainLimit(policySnap.Models, pKind, model, 128) {
			blockers = append(blockers, "POLICY_LIMIT_EXCEEDED")
		} else if phase != MediaPublishPhaseUnlist && !change.valid() {
			blockers = append(blockers, "POLICY_INVALID")
		} else {
			setMediaStudioPolicyEntry(&policyAfter, pKind, model, nextModelPolicy)
			encoded, mErr := json.Marshal(policyAfter)
			if mErr != nil {
				return nil, mErr
			}
			newPolicyRaw = string(encoded)
			policyPatch = &MediaPublishPolicyPatch{
				ExpectedRaw: policyRawBefore,
				NewRaw:      newPolicyRaw,
			}
			diffs = append(diffs, MediaPublishEntityDiff{
				Entity:   "policy",
				EntityID: string(pKind) + ":" + model,
				Field:    "media_studio_model_policy",
				Before:   currentModelPolicy,
				After:    nextModelPolicy,
			})
		}
	}

	// Guard 4: Margin check AFTER simulated patches (M2: checks all group CC models on auto_all).
	var minUserRate *float64
	if s.repo != nil {
		minUserRate, _ = s.repo.MinUserGroupRate(ctx, groupBefore.ID)
	}
	marginCheck := s.evaluateMarginCheck(kind, model, groupAfter, simulatedAccounts, minUserRate, autoAllMode)
	if marginCheck.Status == "blocker" {
		code := "NEGATIVE_MARGIN"
		if autoAllMode {
			code = "NEGATIVE_MARGIN_AUTO_ALL"
		}
		blockers = append(blockers, code)
	}

	// Read-only display clone with defaults for surfaces check only.
	policyAfterDisplay := cloneMediaStudioPolicy(policyAfter)
	policyAfterDisplay.applyDefaults()
	allowCheckAfter := s.evaluateAllowlistCheck(kind, model, groupAfter, imageWallet, audioWallet)
	policyCheckAfter := evaluatePolicyCheck(kind, model, policyAfterDisplay)
	surfacesAfter := s.evaluateSurfaces(kind, model, groupAfter, codeCheck, pricingCheck, allowCheckAfter, upstreamCheck, policyCheckAfter, plazaCfg, graph, hasGraph)

	// Build deterministic stateless plan_id binding ONLY to the entities participating in this plan (M3).
	revs := MediaPublishRevisions{
		Policy:         policySnap.Revision,
		GroupUpdatedAt: formatRevisionTime(groupBefore.UpdatedAt),
		Accounts:       planTargetAccountRevs,
	}

	normalizedReq := req
	normalizedReq.Kind = kind
	normalizedReq.Model = model
	normalizedReq.GroupID = groupID
	normalizedReq.Phase = phase
	normalizedReq.Allowlist = allowAction
	if normalizedReq.Upstream != nil {
		uCopy := *normalizedReq.Upstream
		uCopy.Mode = upstreamMode
		normalizedReq.Upstream = &uCopy
	}
	planID := computePublishPlanID(normalizedReq, revs)

	slices.Sort(blockers)
	blockers = slices.Compact(blockers)
	slices.Sort(warnings)
	warnings = slices.Compact(warnings)
	if blockers == nil {
		blockers = []string{}
	}
	if warnings == nil {
		warnings = []string{}
	}

	txInput := MediaPublishApplyTxInput{
		Accounts: accountPatches,
		Policy:   policyPatch,
	}
	if groupDirty {
		txInput.Group = groupPatch
	}

	return &computedPublishPlan{
		response: MediaPublishPlanResponse{
			PlanID:       planID,
			WriteEnabled: s.settingService.MediaPublishConsoleEnabled(ctx),
			Phase:        phase,
			Kind:         kind,
			Model:        model,
			GroupID:      groupID,
			Revisions:    revs,
			Diffs:        diffs,
			Blockers:     blockers,
			Warnings:     warnings,
			Margin:       marginCheck,
			Surfaces:     surfacesAfter,
		},
		txInput:    txInput,
		newRawJSON: newPolicyRaw,
	}, nil
}

func computePublishPlanID(req MediaPublishPlanRequest, revs MediaPublishRevisions) string {
	b, _ := json.Marshal([]any{"media-publish-plan-v2", req, revs})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func groupShapeValidAfterWrite(cfg *config.Config, kind string, before, after *Group, imageWallet ImageStudioWalletConfig, audioWallet AudioStudioWalletConfig) bool {
	if before == nil || after == nil {
		return false
	}
	if cfg != nil && cfg.Gateway.VideoStudioUnifiedGroupID > 0 && before.ID == cfg.Gateway.VideoStudioUnifiedGroupID {
		return isConfiguredUnifiedVideoGroup(cfg, after)
	}
	if (imageWallet.GroupID > 0 && before.ID == imageWallet.GroupID) ||
		(kind == MediaPlazaKindImage && IsPlaygroundGroupBlocked(cfg, before)) {
		return IsPlaygroundGroupBlocked(cfg, after)
	}
	if (audioWallet.GroupID > 0 && before.ID == audioWallet.GroupID) ||
		(kind == MediaPlazaKindTTS && allAllowlistModelsAreTTS(before)) {
		return allAllowlistModelsAreTTS(after)
	}
	return true
}

func applyMinimalPricingPatch(
	kind, model string,
	before, after *Group,
	input *MediaPublishPricingInput,
	patch *MediaPublishGroupPatch,
	diffs *[]MediaPublishEntityDiff,
) error {
	for tier, price := range input.Tiers {
		if strings.TrimSpace(tier) == "" || !finitePositiveVideoCost(price) {
			return ErrMediaPublishInvalid
		}
	}
	reqCurrency := strings.ToUpper(strings.TrimSpace(input.Currency))
	if reqCurrency != "" && reqCurrency != PricingCurrencyCNY && reqCurrency != PricingCurrencyUSD {
		return ErrMediaPublishInvalid
	}

	switch kind {
	case MediaPlazaKindVideo:
		if _, isWan := goodPutWanSpec(model); isWan {
			// VideoModelPrices are USD native; reject CNY to prevent ~7x mispricing.
			if reqCurrency == PricingCurrencyCNY {
				return ErrMediaPublishInvalid
			}
			nextMap := make(map[string]map[string]float64, len(after.VideoModelPrices)+1)
			for k, v := range after.VideoModelPrices {
				nextMap[k] = maps.Clone(v)
			}
			beforeRow := maps.Clone(before.VideoModelPrices[model])
			row := maps.Clone(nextMap[model])
			if row == nil {
				row = map[string]float64{}
			}
			for tier, price := range input.Tiers {
				row[tier] = price
			}
			nextMap[model] = row
			after.VideoModelPrices = NormalizeVideoModelPrices(nextMap)
			if !mapsEqualJSON(beforeRow, after.VideoModelPrices[model]) {
				patch.UpdateVideoModelPrices = true
				patch.NewVideoModelPrices = after.VideoModelPrices
				*diffs = append(*diffs, MediaPublishEntityDiff{
					Entity:   "group",
					EntityID: strconv.FormatInt(before.ID, 10),
					Field:    "video_model_prices." + model,
					Before:   beforeRow,
					After:    after.VideoModelPrices[model],
				})
			}
			return nil
		}

		// CC or Muse/H3/Kling single-model video card in group.ModelPricing (M6: clone prevCard).
		isCC := IsCCVideoModel(model)
		if isCC && reqCurrency == PricingCurrencyUSD {
			return ErrMediaPublishInvalid
		}
		if !isCC && reqCurrency == "" {
			// Require explicit USD/CNY on non-CC video model_pricing writes to avoid currency confusion.
			return ErrMediaPublishInvalid
		}
		prevCard := matchGroupModelPricing(before, model)
		spec, _ := ccModelSpecFor(model)
		for key := range input.Tiers {
			if spec.archivedPrice(key) {
				return ErrMediaPublishInvalid
			}
		}
		// If non-CC video currently uses USD fallback in VideoModelPrices/VideoPrice720P and the caller
		// submits the exact same 720p USD value, keep it as no-op instead of shadowing the fallback.
		if !isCC && prevCard == nil && reqCurrency == PricingCurrencyUSD && len(input.Tiers) == 1 {
			if submitted, ok := input.Tiers[VideoBillingResolution720P]; ok {
				if fb := before.GetVideoPriceForModel(model, VideoBillingResolution720P); fb != nil && math.Abs(submitted-*fb) < 1e-12 {
					return nil
				}
			}
		}

		tierKeys := make([]string, 0, len(input.Tiers))
		for k := range input.Tiers {
			tierKeys = append(tierKeys, k)
		}
		sort.Strings(tierKeys)
		intervals := make([]PricingInterval, 0, len(tierKeys))
		for _, k := range tierKeys {
			p := input.Tiers[k]
			intervals = append(intervals, PricingInterval{TierLabel: k, PerRequestPrice: &p})
		}
		targetCurrency := PricingCurrencyCNY
		if !isCC {
			targetCurrency = reqCurrency
		}
		newCard := cloneOrInitModelCard(prevCard, PlatformOpenAI, model, BillingModeVideo, targetCurrency)
		// The editing form exposes active tiers only. A manual repricing must
		// not accidentally delete the archived prices needed for restoration.
		if prevCard != nil {
			for _, iv := range prevCard.Intervals {
				if spec.archivedPrice(iv.TierLabel) {
					intervals = append(intervals, iv)
				}
			}
		}
		newCard.Currency = targetCurrency
		newCard.Intervals = intervals

		nextPricing := replaceOrAppendModelPricingCard(after.ModelPricing, model, newCard)
		after.ModelPricing = nextPricing
		if !mapsEqualJSON(prevCard, &newCard) {
			patch.UpdateModelPricing = true
			patch.NewModelPricing = nextPricing
			*diffs = append(*diffs, MediaPublishEntityDiff{
				Entity:   "group",
				EntityID: strconv.FormatInt(before.ID, 10),
				Field:    "model_pricing." + model,
				Before:   prevCard,
				After:    newCard,
			})
		}
		return nil

	case MediaPlazaKindImage:
		if reqCurrency == PricingCurrencyUSD {
			return ErrMediaPublishInvalid
		}
		// L7: Normalize tier keys to uppercase and reject case-colliding duplicates (e.g. "1k" + "1K").
		normalizedTiers := make(map[string]float64, len(input.Tiers))
		tierKeys := make([]string, 0, len(input.Tiers))
		for k, v := range input.Tiers {
			upper := strings.ToUpper(strings.TrimSpace(k))
			if upper != "1K" && upper != "2K" && upper != "4K" {
				return ErrMediaPublishInvalid
			}
			if _, dup := normalizedTiers[upper]; dup {
				return ErrMediaPublishInvalid
			}
			normalizedTiers[upper] = v
			tierKeys = append(tierKeys, upper)
		}
		sort.Strings(tierKeys)
		prevCard := matchGroupModelPricing(before, model)
		if prevCard == nil && len(normalizedTiers) > 0 {
			sameAsFallback := true
			for _, k := range tierKeys {
				cur, err := imageStudioWalletUnitPrice(before, model, k)
				if err != nil || math.Abs(cur-normalizedTiers[k]) >= 1e-12 {
					sameAsFallback = false
					break
				}
			}
			if sameAsFallback {
				return nil
			}
		}
		intervals := make([]PricingInterval, 0, len(tierKeys))
		for _, k := range tierKeys {
			val := normalizedTiers[k]
			intervals = append(intervals, PricingInterval{TierLabel: k, PerRequestPrice: &val})
		}
		plat := PlatformOpenAI
		if p, ok := batchImageModelPlatform(model); ok && p != "" {
			plat = p
		}
		newCard := cloneOrInitModelCard(prevCard, plat, model, BillingModeImage, PricingCurrencyCNY)
		newCard.Currency = PricingCurrencyCNY
		newCard.Intervals = intervals

		nextPricing := replaceOrAppendModelPricingCard(after.ModelPricing, model, newCard)
		after.ModelPricing = nextPricing
		if !mapsEqualJSON(prevCard, &newCard) {
			patch.UpdateModelPricing = true
			patch.NewModelPricing = nextPricing
			*diffs = append(*diffs, MediaPublishEntityDiff{
				Entity:   "group",
				EntityID: strconv.FormatInt(before.ID, 10),
				Field:    "model_pricing." + model,
				Before:   prevCard,
				After:    newCard,
			})
		}
		return nil

	case MediaPlazaKindTTS:
		// H5 + H-NEW-1: Write a model-scoped per_request card with an EXPLICIT currency (USD or CNY)
		// so a USD group fallback rate (AudioTTSPricePerMillionChars) is never silently rewritten as CNY.
		if reqCurrency != PricingCurrencyUSD && reqCurrency != PricingCurrencyCNY {
			return ErrMediaPublishInvalid
		}
		rate, ok := input.Tiers["default"]
		if !ok || !finitePositiveVideoCost(rate) {
			return ErrMediaPublishInvalid
		}
		prevCard := matchGroupModelPricing(before, model)
		if prevCard == nil && reqCurrency == PricingCurrencyUSD && before.AudioTTSPricePerMillionChars != nil && math.Abs(rate-*before.AudioTTSPricePerMillionChars) < 1e-12 {
			// Matches existing USD group shared rate; avoid creating a redundant shadowing card.
			return nil
		}
		val := rate
		plat := before.Platform
		if plat == "" || plat == PlatformComposite {
			plat = PlatformOpenAI
		}
		newCard := cloneOrInitModelCard(prevCard, plat, model, BillingModePerRequest, reqCurrency)
		newCard.Currency = reqCurrency
		newCard.PerRequestPrice = &val
		newCard.Intervals = nil

		nextPricing := replaceOrAppendModelPricingCard(after.ModelPricing, model, newCard)
		after.ModelPricing = nextPricing
		if !mapsEqualJSON(prevCard, &newCard) {
			patch.UpdateModelPricing = true
			patch.NewModelPricing = nextPricing
			*diffs = append(*diffs, MediaPublishEntityDiff{
				Entity:   "group",
				EntityID: strconv.FormatInt(before.ID, 10),
				Field:    "model_pricing." + model,
				Before:   prevCard,
				After:    newCard,
			})
		}
		return nil
	}
	return ErrMediaPublishInvalid
}

func hasExplicitEnabledPolicy(p MediaStudioPolicy, kind MediaStudioKind, model string) bool {
	m := policyDomainMap(p, kind)
	if m == nil {
		return false
	}
	entry, exists := m[model]
	return exists && !entry.IsPaused()
}

func policyExceedsDomainLimit(p MediaStudioPolicy, kind MediaStudioKind, model string, limit int) bool {
	m := policyDomainMap(p, kind)
	if m == nil {
		return false
	}
	if _, exists := m[model]; exists {
		return false
	}
	return len(m) >= limit
}

func policyDomainMap(p MediaStudioPolicy, kind MediaStudioKind) map[string]MediaStudioModelPolicy {
	switch kind {
	case MediaStudioImage:
		return p.Image
	case MediaStudioVideo:
		return p.Video
	case MediaStudioAudio:
		return p.Audio
	case MediaStudioVoiceClone:
		return p.VoiceClone
	default:
		return nil
	}
}

func cloneOrInitModelCard(prev *ChannelModelPricing, defaultPlatform, model string, mode BillingMode, defaultCurrency string) ChannelModelPricing {
	if prev != nil {
		b, _ := json.Marshal(*prev)
		var cloned ChannelModelPricing
		if json.Unmarshal(b, &cloned) == nil {
			cloned.Models = []string{model}
			cloned.BillingMode = mode
			if cloned.Platform == "" {
				cloned.Platform = defaultPlatform
			}
			if cloned.Currency == "" {
				cloned.Currency = defaultCurrency
			}
			return cloned
		}
	}
	return ChannelModelPricing{
		Platform:    defaultPlatform,
		Models:      []string{model},
		BillingMode: mode,
		Currency:    defaultCurrency,
	}
}

func replaceOrAppendModelPricingCard(existing []ChannelModelPricing, model string, card ChannelModelPricing) []ChannelModelPricing {
	out := make([]ChannelModelPricing, 0, len(existing)+1)
	replaced := false
	for _, c := range existing {
		if len(c.Models) == 1 && normalizeChannelPricingModelName(c.Models[0]) == model {
			if !replaced {
				out = append(out, card)
				replaced = true
			}
			continue
		}
		if slices.ContainsFunc(c.Models, func(m string) bool { return normalizeChannelPricingModelName(m) == model }) {
			filtered := make([]string, 0, len(c.Models))
			for _, m := range c.Models {
				if normalizeChannelPricingModelName(m) != model {
					filtered = append(filtered, m)
				}
			}
			if len(filtered) > 0 {
				cloned := c
				cloned.Models = filtered
				out = append(out, cloned)
			}
			continue
		}
		out = append(out, c)
	}
	if !replaced {
		out = append(out, card)
	}
	return out
}

// buildMinimalAccountMappingPatch mutates ONLY the raw credentials["model_mapping"] map (H2, M5),
// blocks accidental narrowing of empty (allow-all) or multi-group shared accounts (B1),
// and preserves all unrelated keys and non-string values.
func buildMinimalAccountMappingPatch(
	kind, model string,
	g *Group,
	orig, sim *Account,
	mode string,
	convertEmptyToExplicit bool,
	cfg *config.Config,
	diffs *[]MediaPublishEntityDiff,
) (*MediaPublishAccountPatch, string) {
	if sim.Credentials == nil {
		sim.Credentials = map[string]any{}
	}
	rawBefore, hasExplicit := rawAccountModelMapping(orig)
	sharedAcrossGroups := len(orig.GroupIDs) > 1

	if kind == MediaPlazaKindVideo && IsCCVideoModel(model) {
		if !orig.supportsCCVideo() {
			return nil, "UPSTREAM_UNAVAILABLE"
		}
		if mode == MediaPublishUpstreamAutoAll {
			if sharedAcrossGroups {
				return nil, "ACCOUNT_SHARED_ACROSS_GROUPS"
			}
			if !hasExplicit {
				return nil, ""
			}
			delete(sim.Credentials, "model_mapping")
			*diffs = append(*diffs, MediaPublishEntityDiff{
				Entity:   "account",
				EntityID: strconv.FormatInt(orig.ID, 10),
				Field:    "credentials.model_mapping",
				Before:   rawBefore,
				After:    map[string]any{},
			})
			return &MediaPublishAccountPatch{
				AccountID:          orig.ID,
				ExpectedUpdatedAt:  orig.UpdatedAt,
				DeleteModelMapping: true,
			}, ""
		}

		// sync_explicit for CC video
		active := ccActiveSKUs(model)
		if len(active) == 0 {
			return nil, "SKU_DELISTED"
		}
		snap, _ := currentCCVideoCatalog()
		removedSet := map[string]bool{}
		if snap != nil {
			for _, id := range snap.RemovedSKUs[model] {
				removedSet[id] = true
			}
		}

		// B1: Protect empty (allow-all) CC accounts from silently narrowing to a single model!
		if !hasExplicit {
			if sharedAcrossGroups {
				return nil, "ACCOUNT_SHARED_ACROSS_GROUPS"
			}
			if !convertEmptyToExplicit {
				return nil, "UPSTREAM_MODE_SWITCH_REQUIRED"
			}
			// Explicit conversion: seed ALL currently active SKUs across ALL CC logical models
			// so existing Seedance / Kling models on this account keep routing seamlessly.
			nextMap := map[string]any{}
			for _, ccModel := range studioCatalogue() {
				if !IsCCVideoModel(ccModel) {
					continue
				}
				for _, sku := range ccActiveSKUs(ccModel) {
					nextMap[sku.ID] = sku.ID
				}
			}
			sim.Credentials["model_mapping"] = nextMap
			*diffs = append(*diffs, MediaPublishEntityDiff{
				Entity:   "account",
				EntityID: strconv.FormatInt(orig.ID, 10),
				Field:    "credentials.model_mapping",
				Before:   map[string]any{},
				After:    nextMap,
			})
			return &MediaPublishAccountPatch{
				AccountID:         orig.ID,
				ExpectedUpdatedAt: orig.UpdatedAt,
				NewModelMapping:   nextMap,
			}, ""
		}

		if sharedAcrossGroups {
			return nil, "ACCOUNT_SHARED_ACROSS_GROUPS"
		}

		nextMap := maps.Clone(rawBefore)
		for _, sku := range currentRegistry().skus[model] {
			if removedSet[sku.ID] {
				delete(nextMap, sku.ID)
			}
		}
		for _, sku := range active {
			if removedSet[sku.ID] {
				return nil, "SKU_DELISTED"
			}
			nextMap[sku.ID] = sku.ID
		}
		sim.Credentials["model_mapping"] = nextMap
		if mapsEqualJSON(rawBefore, nextMap) {
			return nil, ""
		}
		*diffs = append(*diffs, MediaPublishEntityDiff{
			Entity:   "account",
			EntityID: strconv.FormatInt(orig.ID, 10),
			Field:    "credentials.model_mapping",
			Before:   rawBefore,
			After:    nextMap,
		})
		return &MediaPublishAccountPatch{
			AccountID:         orig.ID,
			ExpectedUpdatedAt: orig.UpdatedAt,
			NewModelMapping:   nextMap,
		}, ""
	}

	// Non-CC domains (Wan / H3 / Muse / Kling / Image / TTS)
	if mode == MediaPublishUpstreamAutoAll {
		return nil, "UPSTREAM_UNAVAILABLE"
	}
	rel, supported := accountSupportsMediaModel(kind, model, g, orig, cfg)
	if !rel {
		return nil, "UPSTREAM_UNAVAILABLE"
	}
	if sharedAcrossGroups {
		return nil, "ACCOUNT_SHARED_ACROSS_GROUPS"
	}

	// B1: Empty mapping on non-CC accounts already allows default/all models — NEVER narrow to 1 model!
	if !hasExplicit {
		if supported || orig.IsModelSupported(model) {
			return nil, ""
		}
		return nil, "UPSTREAM_MODE_SWITCH_REQUIRED"
	}

	nextMap := maps.Clone(rawBefore)
	nextMap[model] = model
	sim.Credentials["model_mapping"] = nextMap
	if mapsEqualJSON(rawBefore, nextMap) {
		return nil, ""
	}
	*diffs = append(*diffs, MediaPublishEntityDiff{
		Entity:   "account",
		EntityID: strconv.FormatInt(orig.ID, 10),
		Field:    "credentials.model_mapping",
		Before:   rawBefore,
		After:    nextMap,
	})
	return &MediaPublishAccountPatch{
		AccountID:         orig.ID,
		ExpectedUpdatedAt: orig.UpdatedAt,
		NewModelMapping:   nextMap,
	}, ""
}

func cloneGroupForSimulation(g *Group) *Group {
	if g == nil {
		return nil
	}
	c := *g
	c.ModelAllowlist.Models = slices.Clone(g.ModelAllowlist.Models)
	c.ModelPricing = nil
	if len(g.ModelPricing) > 0 {
		b, _ := json.Marshal(g.ModelPricing)
		_ = json.Unmarshal(b, &c.ModelPricing)
	}
	if g.VideoModelPrices != nil {
		c.VideoModelPrices = make(map[string]map[string]float64, len(g.VideoModelPrices))
		for k, v := range g.VideoModelPrices {
			c.VideoModelPrices[k] = maps.Clone(v)
		}
	}
	return &c
}

func cloneAccountForSimulation(a *Account) *Account {
	if a == nil {
		return nil
	}
	c := *a
	c.Credentials = nil
	if a.Credentials != nil {
		b, _ := json.Marshal(a.Credentials)
		_ = json.Unmarshal(b, &c.Credentials)
	}
	c.Extra = nil
	if a.Extra != nil {
		b, _ := json.Marshal(a.Extra)
		_ = json.Unmarshal(b, &c.Extra)
	}
	c.GroupIDs = slices.Clone(a.GroupIDs)
	return &c
}

func cloneMediaStudioPolicy(p MediaStudioPolicy) MediaStudioPolicy {
	out := MediaStudioPolicy{
		Image:      make(map[string]MediaStudioModelPolicy, len(p.Image)),
		Video:      make(map[string]MediaStudioModelPolicy, len(p.Video)),
		Audio:      make(map[string]MediaStudioModelPolicy, len(p.Audio)),
		VoiceClone: make(map[string]MediaStudioModelPolicy, len(p.VoiceClone)),
	}
	copyMap := func(dst, src map[string]MediaStudioModelPolicy) {
		for k, v := range src {
			v.OfficialPrices = maps.Clone(v.OfficialPrices)
			dst[k] = v
		}
	}
	copyMap(out.Image, p.Image)
	copyMap(out.Video, p.Video)
	copyMap(out.Audio, p.Audio)
	copyMap(out.VoiceClone, p.VoiceClone)
	return out
}

func setMediaStudioPolicyEntry(p *MediaStudioPolicy, kind MediaStudioKind, model string, entry MediaStudioModelPolicy) {
	switch kind {
	case MediaStudioImage:
		if p.Image == nil {
			p.Image = map[string]MediaStudioModelPolicy{}
		}
		p.Image[model] = entry
	case MediaStudioVideo:
		if p.Video == nil {
			p.Video = map[string]MediaStudioModelPolicy{}
		}
		p.Video[model] = entry
	case MediaStudioAudio:
		if p.Audio == nil {
			p.Audio = map[string]MediaStudioModelPolicy{}
		}
		p.Audio[model] = entry
	case MediaStudioVoiceClone:
		if p.VoiceClone == nil {
			p.VoiceClone = map[string]MediaStudioModelPolicy{}
		}
		p.VoiceClone[model] = entry
	}
}

func officialPricesEqual(a, b map[string]MediaStudioOfficialPrice) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func mapsEqualJSON(a, b any) bool {
	ba, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return string(ba) == string(bb)
}

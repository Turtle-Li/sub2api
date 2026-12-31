package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const studioPreparedKey = "video_studio_dispatch"
const ccVideoLimitMessage = "CC 模型每组或每个 API Key 最多同时生成 5 个视频，请等待已有任务完成"

type studioDispatch struct {
	job          service.VideoStudioJob
	body         []byte
	hybrid       *service.CCVideoRequest
	fallbackBody []byte
	duplicate    bool
	price        float64
	currency     string
}

func studioStop(c *gin.Context, status int, msg string) { c.Abort(); response.Error(c, status, msg) }
func (h *OpenAIGatewayHandler) studioAccess(c *gin.Context) (service.VideoStudioStore, int64) {
	s, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || s.UserID <= 0 {
		studioStop(c, 401, "请先登录")
		return nil, 0
	}
	store := h.apiKeyService.VideoStudioStore()
	if store == nil {
		studioStop(c, 503, "视频工作台暂不可用")
		return nil, 0
	}
	c.Header("Cache-Control", "private, no-store")
	return store, s.UserID
}
func (h *OpenAIGatewayHandler) studioModels(c *gin.Context, store service.VideoStudioStore, user int64) ([]service.VideoStudioModel, error) {
	ctx := c.Request.Context()
	policy, err := loadVideoStudioPolicy(c)
	if err != nil {
		return nil, err
	}
	var agent *service.APIKey
	// GET exposes only catalogue metadata, just like /capabilities. Paid
	// preparation separately requires a delegable group, never a panel grant.
	if p := middleware.GetCLIPrincipal(c); p != nil && c.Request.Method == http.MethodPost {
		models, err := h.gatewayService.CLIVideoDirectory(ctx, store, p.User)
		return policy.VideoCatalogue(models), err
	}
	if c.GetString(middleware.StudioAgentKindKey) == "video" {
		key, ok := middleware.GetAPIKeyFromContext(c)
		if !ok || key == nil || key.UserID != user || key.ID <= 0 || key.GroupID == nil {
			return nil, service.ErrStudioAgentInvalid
		}
		agent = key
	}
	if c.Request.Method == http.MethodGet {
		models, err := h.gatewayService.VideoStudioDirectory(ctx, store, user, agent)
		return policy.VideoCatalogue(models), err
	}
	if agent != nil {
		models, err := h.gatewayService.VideoStudioModels(ctx, []*service.APIKey{agent})
		if err != nil {
			return nil, err
		}
		return policy.VideoCatalogue(models), nil
	}
	ids, err := store.VideoStudioGroupIDs(ctx, user)
	if err != nil {
		return nil, err
	}
	if h.cfg != nil && h.cfg.Gateway.VideoStudioShareConfiguredGroups {
		for _, id := range []int64{h.cfg.Gateway.VideoStudioUnifiedGroupID, h.cfg.Gateway.VideoStudioMuseGroupID, h.cfg.Gateway.VideoStudioH3GroupID, h.cfg.Gateway.VideoStudioKlingGroupID, h.cfg.Gateway.CCVideoGroupID, h.cfg.Gateway.DigitalHumanGroupID} {
			if id > 0 && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if h.cfg != nil && h.cfg.Gateway.VideoStudioUnifiedGroupID > 0 && len(ids) > 1 {
		unifiedID := h.cfg.Gateway.VideoStudioUnifiedGroupID
		slices.SortStableFunc(ids, func(a, b int64) int {
			if (a == unifiedID) == (b == unifiedID) {
				return 0
			}
			if a == unifiedID {
				return -1
			}
			return 1
		})
	}
	keys, err := h.apiKeyService.VideoStudioWalletGrants(ctx, user, ids)
	if err != nil {
		return nil, err
	}
	models, err := h.gatewayService.VideoStudioModels(ctx, keys)
	if err != nil {
		return nil, err
	}
	return policy.VideoCatalogue(models), nil
}
func (h *OpenAIGatewayHandler) VideoStudioModels(c *gin.Context) {
	store, user := h.studioAccess(c)
	if store == nil {
		return
	}
	enabled := h.cfg != nil && h.cfg.Gateway.VideoStudioEnabled
	items := []service.VideoStudioModel{}
	if enabled {
		var err error
		items, err = h.studioModels(c, store, user)
		if err != nil {
			studioStop(c, 503, "视频模型目录暂不可用")
			return
		}
	}
	if middleware.GetCLIPrincipal(c) != nil {
		// CLI caches only validation limits, never quotes or pricing grids.
		limits := make([]gin.H, 0, len(items))
		for _, m := range items {
			limits = append(limits, cliVideoLimits(m))
		}
		response.Success(c, gin.H{"enabled": enabled, "items": limits})
		return
	}
	response.Success(c, gin.H{"enabled": enabled, "items": items})
}

func cliVideoLimits(m service.VideoStudioModel) gin.H {
	return gin.H{
		"id": m.ID, "provider": m.Provider, "min_seconds": m.MinSeconds, "max_seconds": m.MaxSeconds,
		"supports_media": m.SupportsMedia, "supports_frames": m.SupportsFrames,
		"supports_combined_frames_and_references": m.SupportsCombinedFramesAndReferences,
		"supports_combined":                       m.SupportsCombinedFramesAndReferences, "frame_ref_exclusive": m.FrameRefExclusive,
		"max_reference_images": m.MaxReferenceImages, "max_reference_audios": m.MaxReferenceAudios,
		"max_reference_videos": m.MaxReferenceVideos, "max_references": m.MaxReferences, "max_prompt_chars": m.MaxPromptChars,
	}
}
func (h *OpenAIGatewayHandler) VideoStudioList(c *gin.Context) {
	store, user := h.studioAccess(c)
	if store == nil {
		return
	}
	cursor := c.Query("cursor")
	if cursor != "" && !validStudioID(cursor) {
		studioStop(c, 400, "无效的历史记录游标")
		return
	}
	statusFilter := strings.TrimSpace(c.Query("status"))
	if statusFilter != "" && statusFilter != "all" && statusFilter != "current" && statusFilter != "expired" {
		studioStop(c, 400, "无效的视频状态筛选")
		return
	}
	scopeFilter := strings.TrimSpace(c.Query("scope"))
	if scopeFilter != "" && scopeFilter != "all" && scopeFilter != "wallet" {
		studioStop(c, 400, "无效的视频来源筛选")
		return
	}
	walletOnly := scopeFilter == "wallet" && c.GetString(middleware.StudioAgentKindKey) != "video"
	const page = 24
	var listPage func(string, int) ([]service.VideoStudioJob, error)
	if c.GetString(middleware.StudioAgentKindKey) == "video" {
		key, ok := middleware.GetAPIKeyFromContext(c)
		bound, supported := store.(service.VideoStudioBoundLister)
		if !ok || key == nil || key.UserID != user || key.ID <= 0 || key.GroupID == nil || !supported {
			studioStop(c, 503, "无法核对当前 Key 的视频历史")
			return
		}
		keyID, groupID := key.ID, *key.GroupID
		listPage = func(cur string, limit int) ([]service.VideoStudioJob, error) {
			return bound.ListBoundVideoStudioJobs(c.Request.Context(), user, keyID, groupID, cur, limit)
		}
	} else {
		listPage = func(cur string, limit int) ([]service.VideoStudioJob, error) {
			return store.ListVideoStudioJobs(c.Request.Context(), user, cur, limit)
		}
	}
	now := time.Now()
	if (statusFilter == "" || statusFilter == "all") && !walletOnly {
		items, err := listPage(cursor, page+1)
		if err != nil {
			studioStop(c, 503, "暂时无法读取视频历史")
			return
		}
		next := ""
		if len(items) > page {
			items = items[:page]
			next = items[page-1].ID
		}
		for i := range items {
			items[i] = items[i].Visible(now)
		}
		h.gatewayService.MarkVideoStudioPosters(c.Request.Context(), items)
		response.Success(c, gin.H{"items": items, "next_cursor": next})
		return
	}

	filterByStatus := statusFilter == "current" || statusFilter == "expired"
	wantExpired := statusFilter == "expired"
	const (
		scanBatch  = page * 2
		maxBatches = 10
	)
	matched := make([]service.VideoStudioJob, 0, page)
	scanCursor := cursor
	lastScannedID := ""
	hasMore := false
	for batch := 0; batch < maxBatches; batch++ {
		rawItems, err := listPage(scanCursor, scanBatch)
		if err != nil {
			studioStop(c, 503, "暂时无法读取视频历史")
			return
		}
		if len(rawItems) == 0 {
			hasMore = false
			break
		}
		stoppedEarly := false
		for _, raw := range rawItems {
			if walletOnly && raw.KeyID != service.VideoStudioWalletSlot {
				lastScannedID = raw.ID
				continue
			}
			vis := raw.Visible(now)
			if !filterByStatus || (vis.Status == "expired") == wantExpired {
				if len(matched) < page {
					matched = append(matched, vis)
					lastScannedID = raw.ID
				} else {
					hasMore = true
					stoppedEarly = true
					break
				}
			} else {
				lastScannedID = raw.ID
			}
		}
		if stoppedEarly {
			break
		}
		if len(rawItems) < scanBatch {
			hasMore = false
			break
		}
		scanCursor = lastScannedID
		if batch == maxBatches-1 {
			hasMore = true
		}
	}
	next := ""
	if hasMore && lastScannedID != "" {
		next = lastScannedID
	}
	h.gatewayService.MarkVideoStudioPosters(c.Request.Context(), matched)
	response.Success(c, gin.H{"items": matched, "next_cursor": next})
}
func (h *OpenAIGatewayHandler) PrepareVideoStudioSubmit(c *gin.Context) {
	store, user := h.studioAccess(c)
	if store == nil {
		return
	}
	typ, _, err := mime.ParseMediaType(c.ContentType())
	if err != nil || typ != "application/json" || c.GetHeader("Content-Encoding") != "" {
		studioStop(c, 415, "请提交 JSON 视频请求")
		return
	}
	ctx := c.Request.Context()
	raw, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
	if errors.Is(err, httputil.ErrRequestBodyMemoryBudget) {
		studioStop(c, 429, "参考图处理繁忙，本次未提交")
		return
	}
	if err != nil || len(raw) > VideoStudioMuseBodyLimit {
		studioStop(c, 413, "视频请求过大或读取失败")
		return
	}
	// Reserve room for JSON fields, fingerprinting and the normalized provider request
	// before parsing. Keep it through dispatch, including any wait for a gateway slot.
	if err := httputil.ReserveRequestBodyMemory(ctx, int64(len(raw))*6); err != nil {
		studioStop(c, 429, "参考图处理繁忙，本次未提交")
		return
	}
	quoteOnly := c.GetBool(cliQuoteOnly)
	q, err := decodeStudioSubmissionMode(raw, quoteOnly)
	if err != nil {
		if errors.Is(err, errStudioBodyTooLarge) {
			studioStop(c, 413, err.Error())
			return
		}
		studioStop(c, 400, err.Error())
		return
	}
	if err := q.prepareDigitalHuman(ctx, c.GetInt(resolvedAssetAudioDurationMSKey), quoteOnly); err != nil {
		studioStop(c, 400, err.Error())
		return
	}
	fingerprint := q.fingerprintForContext(ctx)
	var existing service.VideoStudioJob
	err = service.ErrVideoStudioNotFound
	if !quoteOnly {
		existing, err = findStudioJob(c, store, ctx, user, q.ID)
	}
	if err == nil {
		if middleware.GetCLIPrincipal(c) != nil {
			c.Set(cliPollOnly, true)
			middleware.AbortWithError(c, 409, "VIDEO_REQUEST_ID_EXISTS", "提交结果待核实，请查询原任务状态，切勿重复生成")
			return
		}
		if !studioAgentOwnsJob(c, existing) {
			studioStop(c, 404, "视频任务不存在")
			return
		}
		// A pre-cutover request hashed its original model spelling. Verify the
		// complete old payload too; never replay an already claimed submission.
		if existing.Fingerprint != fingerprint && service.IsDigitalHumanVideoModel(q.Model) && service.CanonicalDigitalHumanModel(existing.Model) == q.Model {
			q.Model = existing.Model
			fingerprint = q.fingerprintForContext(ctx)
		}
		if existing.Fingerprint != fingerprint {
			studioStop(c, 409, "同一任务标识不能用于不同的请求")
			return
		}
		c.Set(studioPreparedKey, studioDispatch{job: existing, duplicate: true})
		c.Set(middleware.VideoStudioBoundReadKey, existing.KeyID)
		c.Set(middleware.VideoStudioBoundCCRead, existing.IsCCLane())
		return
	}
	if !errors.Is(err, service.ErrVideoStudioNotFound) {
		if middleware.GetCLIPrincipal(c) != nil {
			c.Set(cliPollOnly, true)
		}
		studioStop(c, 503, "暂时无法核对本次提交，请勿重复生成")
		return
	}
	if h.cfg == nil || !h.cfg.Gateway.VideoStudioEnabled {
		if middleware.GetCLIPrincipal(c) != nil {
			middleware.AbortWithError(c, 403, "VIDEO_STUDIO_DISABLED", "Video studio is paused")
			return
		}
		studioStop(c, 403, "视频工作台已暂停新建任务")
		return
	}
	if middleware.GetCLIPrincipal(c) != nil {
		policy, e := loadVideoStudioPolicy(c)
		if e != nil {
			middleware.AbortWithError(c, 503, "MEDIA_STUDIO_POLICY_UNAVAILABLE", "Cannot read video policy")
			return
		}
		if policy.Model(service.MediaStudioVideo, q.Model).IsPaused() {
			middleware.AbortWithError(c, 403, "MEDIA_STUDIO_MODEL_DISABLED", "Video model is paused")
			return
		}
	}
	hasVideo := q.Media.HasVideo() || slices.ContainsFunc(q.References, func(value string) bool { return studioReferenceKind(ctx, q.Model, value) == "video" })
	if service.CCVideoCatalogUnavailable(q.Model, q.Size, hasVideo) {
		studioStop(c, http.StatusServiceUnavailable, service.ErrCCCatalogUnavailable.Error())
		return
	}
	var marginBlocked func() bool
	if !quoteOnly && service.IsCCVideoModel(q.Model) {
		var watch context.Context
		watch, marginBlocked = h.gatewayService.WatchCCSubmission(ctx, q.Model, q.Size, q.Seconds, hasVideo)
		c.Request = c.Request.WithContext(watch)
	}
	models, err := h.studioModels(c, store, user)
	if err != nil {
		studioStop(c, 503, "无法确认视频模型或价格")
		return
	}
	if marginBlocked != nil && marginBlocked() {
		studioStop(c, http.StatusServiceUnavailable, service.ErrCCMarginFloorBlocked.Error())
		return
	}
	for _, m := range models {
		if m.ID != q.Model {
			continue
		}
		if tier, sizes, unavailable := service.CCVideoTierUpstreamDelisted(q.Model, q.Size); unavailable {
			ccTierUnavailable(c, q.Model, models, tier, sizes)
			return
		}
		m = m.ForReferenceVideo(hasVideo)
		if !quoteOnly && !m.AcceptsQuote(q.Quote, hasVideo) {
			if middleware.GetCLIPrincipal(c) != nil {
				middleware.AbortWithError(c, 409, "VIDEO_QUOTE_CHANGED", "Refresh the quote and confirm again")
				return
			}
			studioStop(c, 409, "视频报价或授权已变化，请刷新并重新确认")
			return
		}
		body, err := q.providerBody(ctx, m)
		if errors.Is(err, httputil.ErrRequestBodyMemoryBudget) {
			studioStop(c, 429, "参考图处理繁忙，本次未提交")
			return
		}
		if err != nil {
			studioStop(c, 400, err.Error())
			return
		}
		price, priced := m.QuoteFor(q.Size, q.Seconds)
		if !priced {
			studioStop(c, 400, formatVideoModelConstraintError(m, q.Seconds, q.Size).Error())
			return
		}
		if middleware.GetCLIPrincipal(c) != nil {
			if quoteOnly {
				eval, qErr := evaluateCLIQuoteFunding(c.Request.Context(), cliQuoteStore(c), user, price, false, q.Model)
				if qErr != nil {
					middleware.AbortWithError(c, http.StatusServiceUnavailable, "CLI_FUNDING_UNAVAILABLE", qErr.Error())
					return
				}
				resolution := q.Resolution
				if resolution == "" {
					resolution = q.Size
				}
				if resolution == "" {
					resolution = "default"
				}
				quotePayload := gin.H{
					"model":                 m.ID,
					"resolution":            resolution,
					"duration_seconds":      q.Seconds,
					"estimated_max_cost":    price,
					"currency":              m.Currency,
					"pricing_revision":      m.QuoteID,
					"funding_source":        "permanent_balance_only",
					"bonus_balance_allowed": false,
					"dry_run":               true,
					"billing":               buildCLIQuoteBillingPayload(eval, "permanent_balance_only"),
				}
				if service.IsDigitalHumanVideoModel(m.ID) {
					quotePayload["size"] = q.Size
					quotePayload["crop_mode"] = q.CropMode
					if params := q.parameters(); params != nil && params.InputKind != "" {
						quotePayload["input_kind"] = params.InputKind
					}
				}
				response.Success(c, characterQuote(c, quotePayload))
				c.Abort()
				return
			}
			if !cliFunding(c, user, price, false, q.Model) {
				return
			}
			SetCLIActivityMeta(c, func(am *CLIActivityMeta) {
				if q.Model != "" {
					am.Model = q.Model
				}
				// Funding only checks eligibility. Promote the quote to a hold
				// after dispatch, never on a synchronous rejection.
				am.videoQuote = price
				if m.Currency != "" {
					am.Currency = m.Currency
				}
			})
		}
		j := service.VideoStudioJob{ID: q.ID, UserID: user, KeyID: m.KeyID, GroupID: m.GroupID, Model: q.Model, Seconds: q.Seconds, Size: q.Size, Fingerprint: fingerprint, PromptSummary: service.TrimVideoPromptSummary(q.Prompt), Parameters: q.parametersForContext(ctx)}
		if service.IsCCVideoModel(q.Model) {
			j.Lane = service.VideoLaneCC
		} else if service.IsDigitalHumanVideoModel(q.Model) {
			j.Lane = service.VideoLaneDigitalHuman
		}
		prepared := studioDispatch{job: j, body: body, price: price, currency: m.Currency}
		if !quoteOnly && h.cfg.Gateway.CCVideoEnabled && service.IsHybridCCBackedModel(q.Model) && q.hybridCompatible() {
			key, _ := middleware.GetAPIKeyFromContext(c)
			if j.KeyID == service.VideoStudioWalletSlot {
				key = nil
				if grants, e := h.apiKeyService.VideoStudioWalletGrants(ctx, user, []int64{j.GroupID}); e == nil && len(grants) == 1 {
					key = grants[0]
				}
			}
			var r service.CCVideoRequest
			if studioGrantOwner(key, j) && json.Unmarshal(body, &r) == nil && h.gatewayService.PrepareHybridCC(ctx, key, &r, price, m.Currency) {
				if data, e := json.Marshal(r); e == nil {
					prepared.hybrid = &r
					prepared.fallbackBody = body
					prepared.body = data
					prepared.job.Lane = service.VideoLaneCC
				}
			}
		}
		c.Set(studioPreparedKey, prepared)
		return
	}
	if delisted, cooling := service.CCVideoUpstreamStatus(q.Model); delisted || cooling {
		ccModelUnavailable(c, q.Model, models, cooling)
		return
	}
	if !quoteOnly && service.IsCCVideoModel(q.Model) {
		studioStop(c, 409, "视频报价或授权已变化，请刷新并重新确认")
		return
	}
	if middleware.GetCLIPrincipal(c) != nil {
		middleware.AbortWithError(c, 403, "CLI_GROUP_NOT_DELEGABLE", "No eligible delegated video route")
		return
	}
	studioStop(c, 403, "当前没有此视频模型的可用授权")
}
func (h *OpenAIGatewayHandler) PrepareVideoStudioRead(c *gin.Context) {
	store, user := h.studioAccess(c)
	if store == nil {
		return
	}
	id := c.Param("id")
	if !validStudioID(id) {
		studioStop(c, 404, "视频任务不存在")
		return
	}
	job, err := findStudioJob(c, store, c.Request.Context(), user, id)
	if errors.Is(err, service.ErrVideoStudioNotFound) {
		studioStop(c, 404, "视频任务不存在")
		return
	}
	if err != nil {
		studioStop(c, 503, "暂时无法读取视频任务")
		return
	}
	if !studioAgentOwnsJob(c, job) {
		studioStop(c, 404, "视频任务不存在")
		return
	}
	c.Set(studioPreparedKey, studioDispatch{job: job})
	c.Set(middleware.VideoStudioBoundReadKey, job.KeyID)
	c.Set(middleware.VideoStudioBoundCCRead, job.IsCCLane())
}

// VideoStudioBind selects credentials only from the server-resolved job. Never fall back
// from a legacy key to a wallet, or from a revoked wallet to a different group.
func (h *OpenAIGatewayHandler) VideoStudioBind(legacy gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		v, _ := c.Get(studioPreparedKey)
		p, ok := v.(studioDispatch)
		if !ok || p.job.KeyID != service.VideoStudioWalletSlot {
			legacy(c)
			return
		}
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID != p.job.UserID || p.job.GroupID <= 0 {
			studioStop(c, 404, "视频任务或原授权不可用")
			return
		}
		submit := c.Request.Method == http.MethodPost && !p.duplicate
		var grants []*service.APIKey
		var err error
		if submit {
			grants, err = h.apiKeyService.VideoStudioWalletGrants(c.Request.Context(), subject.UserID, []int64{p.job.GroupID})
		} else {
			grants, err = h.apiKeyService.VideoStudioReadWalletGrants(c.Request.Context(), subject.UserID, []int64{p.job.GroupID}, map[int64]bool{p.job.GroupID: p.job.IsCCLane()})
		}
		if err != nil {
			studioStop(c, 503, "无法核对视频授权")
			return
		}
		groupAllowed := false
		if len(grants) == 1 {
			if submit {
				groupAllowed = h.gatewayService.StudioModelGroup(grants[0].Group, p.job.Model)
			} else {
				groupAllowed = p.job.IsCCLane() || h.gatewayService.StudioModelGroupForRead(grants[0].Group, p.job.Model)
			}
		}
		if !groupAllowed {
			studioStop(c, 404, "视频任务或原授权不可用")
			return
		}
		if principal := middleware.GetCLIPrincipal(c); principal != nil && c.Request.Method == http.MethodPost && !service.CanDelegateStudioGroup(h.cfg, "video", grants[0].User, grants[0].Group) {
			middleware.AbortWithError(c, 403, "CLI_GROUP_NOT_DELEGABLE", "Video group is not delegable")
			return
		}
		middleware.BindVideoStudioWallet(c, grants[0])
	}
}
func VideoStudioKeyID(c *gin.Context) (int64, error) {
	v, _ := c.Get(studioPreparedKey)
	p, ok := v.(studioDispatch)
	if !ok || p.job.KeyID <= 0 {
		return 0, errors.New("missing studio owner")
	}
	return p.job.KeyID, nil
}
func studioAuthorized(c *gin.Context) (studioDispatch, bool) {
	v, _ := c.Get(studioPreparedKey)
	p, ready := v.(studioDispatch)
	key, ok := middleware.GetAPIKeyFromContext(c)
	check := matchesStudioReadGrant
	if c.Request.Method == http.MethodPost && !p.duplicate {
		check = matchesStudioGrant
	}
	if !ready || !ok || !check(key, p.job) {
		studioStop(c, 404, "视频任务或原授权不可用")
		return p, false
	}
	return p, true
}

func matchesStudioReadGrant(key *service.APIKey, job service.VideoStudioJob) bool {
	if !job.IsCCLane() {
		return matchesStudioGrant(key, job)
	}
	return studioGrantOwner(key, job) && key.Group.Platform == service.PlatformOpenAI
}

func studioGrantOwner(key *service.APIKey, job service.VideoStudioJob) bool {
	if key == nil || key.GroupID == nil || key.Group == nil || key.ID != job.KeyID || key.UserID != job.UserID ||
		*key.GroupID != job.GroupID || key.Group.ID != job.GroupID {
		return false
	}
	return !key.Group.IsSubscriptionType() && service.GroupAllowsImageGeneration(key.Group)
}

func matchesStudioGrant(key *service.APIKey, job service.VideoStudioJob) bool {
	if !studioGrantOwner(key, job) {
		return false
	}
	g := key.Group
	if service.IsDigitalHumanVideoModel(job.Model) {
		return service.DigitalHumanGroupAllowsModel(g, job.Model) && (service.IsDigitalHumanVideoGroup(g) || service.IsUnifiedVideoGroup(g))
	}
	if !slices.Contains(g.ModelAllowlist.Models, job.Model) {
		return false
	}
	if job.Model == service.MuseVideoModel {
		return (key.ID == service.VideoStudioWalletSlot || g.IsExclusive || (key.User != nil && key.User.CanBindGroup(g.ID, g.IsExclusive))) &&
			(g.IsMuseMediaOnly() || service.IsUnifiedVideoGroup(g))
	}
	if service.IsCCVideoModel(job.Model) {
		return service.IsCCVideoGroup(g) || service.IsUnifiedVideoGroup(g)
	}
	if job.Model == service.KlingVideoModel {
		return service.IsKlingVideoGroup(g) || service.IsUnifiedVideoGroup(g)
	}
	if service.IsGoodPutWanVideoModel(job.Model) {
		return service.IsGoodPutWanVideoGroup(g) || service.IsUnifiedVideoGroup(g)
	}
	return service.IsGoodPutVideoModel(job.Model) && (service.IsGoodPutVideoGroup(g) || service.IsUnifiedVideoGroup(g))
}

func studioAgentOwnsJob(c *gin.Context, j service.VideoStudioJob) bool {
	if c.GetString(middleware.StudioAgentKindKey) != "video" {
		return true
	}
	key, ok := middleware.GetAPIKeyFromContext(c)
	return ok && key != nil && key.ID > 0 && key.ID == j.KeyID && key.UserID == j.UserID && key.GroupID != nil && *key.GroupID == j.GroupID
}

func findStudioJob(c *gin.Context, store service.VideoStudioStore, ctx context.Context, user int64, id string) (service.VideoStudioJob, error) {
	if c.GetString(middleware.StudioAgentKindKey) != "video" {
		return store.FindVideoStudioJob(ctx, user, id)
	}
	k, ok := middleware.GetAPIKeyFromContext(c)
	r, supported := store.(service.VideoStudioBoundLister)
	if !ok || !supported || k == nil || k.UserID != user || k.ID <= 0 || k.GroupID == nil {
		return service.VideoStudioJob{}, service.ErrVideoStudioNotFound
	}
	return r.FindBoundVideoStudioJob(ctx, user, k.ID, *k.GroupID, id)
}

// VideoStudioJobReader exposes pure read-only video studio job lookup for
// idempotency replay projection without exposing mutating store methods.
func (h *OpenAIGatewayHandler) VideoStudioJobReader() CLIVideoJobReader {
	if h == nil || h.apiKeyService == nil {
		return nil
	}
	return h.apiKeyService.VideoStudioStore()
}

func UnsupportedVideoLane(c *gin.Context) {
	videoError(c, http.StatusBadRequest, "unsupported_video_lane", "不支持该视频模型或通道，请刷新模型列表")
	c.Abort()
}

func studioCreateEndpoint(j service.VideoStudioJob) (service.GrokMediaEndpoint, bool) {
	switch {
	case j.Lane == service.VideoLaneDigitalHuman && service.IsDigitalHumanVideoModel(j.Model):
		return "", true // Digital human has its own dispatcher.
	case j.Lane == service.VideoLaneCC && (service.IsCCVideoModel(j.Model) || service.IsHybridCCBackedModel(j.Model)):
		return service.CCVideoCreate, true
	case j.Lane != "":
		return "", false
	case service.IsGoodPutVideoModel(j.Model):
		return service.GoodPutVideoCreate, true
	case j.Model == service.KlingVideoModel:
		return service.KlingVideoCreate, true
	case j.Model == service.MuseVideoModel:
		return service.MuseVideoCreate, true
	default:
		return "", false
	}
}

// Only the legacy providers use the generic status/content handler. Match
// both the stored model and the receipt, not just a default provider.
func studioReadEndpoints(j service.VideoStudioJob) (service.GrokMediaEndpoint, service.GrokMediaEndpoint) {
	if j.Lane != "" {
		return "", ""
	}
	switch {
	case service.IsWorkBuddyVideoTaskID(j.Receipt) && (j.Model == service.KlingVideoModel || j.Model == service.GoodPutH3Model):
		return service.WorkBuddyVideoStatus, service.WorkBuddyVideoContent
	case service.IsGoodPutVideoTaskID(j.Receipt) && service.IsGoodPutVideoModel(j.Model):
		return service.GoodPutVideoStatus, service.GoodPutVideoContent
	case service.IsMuseVideoTaskID(j.Receipt) && j.Model == service.MuseVideoModel:
		return service.MuseVideoStatus, service.MuseVideoContent
	default:
		return "", ""
	}
}

func (h *OpenAIGatewayHandler) VideoStudioSubmit(c *gin.Context) {
	p, ok := studioAuthorized(c)
	if !ok {
		return
	}
	store := h.apiKeyService.VideoStudioStore()
	ctx := c.Request.Context()
	if p.duplicate {
		response.Success(c, h.studioView(c, p.job))
		return
	}
	ep, supported := studioCreateEndpoint(p.job)
	// A prepared hybrid request can lose its backing before claim. Revalidate
	// through SubmitCCVideoJob so only a proven pre-send rejection can reroute it.
	if p.hybrid != nil && p.job.Lane == service.VideoLaneCC && p.hybrid.Model == p.job.Model && service.IsGoodPutWanVideoModel(p.job.Model) {
		ep, supported = service.CCVideoCreate, true
	}
	if !supported {
		UnsupportedVideoLane(c)
		return
	}
	claimed, err := store.ClaimVideoStudioJob(ctx, p.job)
	if err != nil {
		studioStop(c, 503, "未能确认任务记录，请先查询本次任务")
		return
	}
	if !claimed {
		current, err := findStudioJob(c, store, ctx, p.job.UserID, p.job.ID)
		if err != nil || !studioAgentOwnsJob(c, current) || current.Fingerprint != p.job.Fingerprint {
			studioStop(c, 409, "提交标识冲突，请核对任务")
			return
		}
		response.Success(c, h.studioView(c, current))
		return
	}
	if service.IsDigitalHumanVideoModel(p.job.Model) {
		// Only the first claim creates an activity. CLI has its own capture middleware.
		if middleware.GetCLIPrincipal(c) != nil {
			SetCLIActivityMeta(c, func(am *CLIActivityMeta) { am.ResourceID = p.job.ID })
		} else if rec := service.GlobalMediaActivityRecorder(); rec != nil {
			rec.Record(service.MediaActivityEntry{UserID: p.job.UserID, ResourceID: p.job.ID,
				Source: service.MediaActivitySourceWebStudio, Operation: service.MediaActivityOpDigitalHuman,
				Model: p.job.Model, Status: service.MediaActivityStatusInProgress, Currency: p.currency,
				Meta: &service.MediaActivityMeta{DurationSec: p.job.Seconds, Resolution: p.job.Size}})
		}
	}
	requestmodel.ResetRequestBody(c.Request, p.body)
	posterCtx, source := service.WatchStudioPosterSource(service.WithVideoStudioSubmission(ctx, p.job.ID, p.price, p.currency))
	c.Request = c.Request.WithContext(posterCtx)
	setActualUpstreamEndpoint(c, EndpointVideos)
	var r studioResult
	if p.job.IsDigitalHumanLane() {
		r = studioJSON(c, func() { h.DigitalHumanVideoGeneration(c, p.body) })
	} else {
		r = studioJSON(c, func() { h.handleGrokMedia(c, ep, "") })
	}
	receipt, state, review := p.createOutcome(r)
	if p.allowGoodPutFallback(r, receipt, review, c.GetBool(hybridNotSentKey)) {
		switcher, ok := store.(interface {
			ResetHybridVideoLane(context.Context, service.VideoStudioJob) (bool, error)
		})
		if !ok {
			studioStop(c, 503, service.VideoReviewMessage)
			return
		}
		changed, e := switcher.ResetHybridVideoLane(ctx, p.job)
		if e != nil || !changed {
			studioStop(c, 503, service.VideoReviewMessage)
			return
		}
		p.job.Lane = ""
		p.body = p.fallbackBody
		p.fallbackBody = nil
		p.hybrid = nil
		c.Set(studioPreparedKey, p)
		requestmodel.ResetRequestBody(c.Request, p.body)
		r = studioJSON(c, func() { h.handleGrokMedia(c, service.GoodPutVideoCreate, "") })
		receipt, state, review = p.createOutcome(r)
	}
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := store.UpdateVideoStudioJob(save, p.job.UserID, p.job.ID, receipt, state, review); err != nil {
		studioStop(c, 503, "生成结果待核对，请查询原任务，不要重新提交")
		return
	}
	j, err := findStudioJob(c, store, save, p.job.UserID, p.job.ID)
	if err != nil {
		studioStop(c, 503, "请查询原任务，不要重新提交")
		return
	}
	if state == "failed" && r.status >= 400 {
		if middleware.GetCLIPrincipal(c) != nil && !review {
			c.Set(cliRejected, true)
		}
		if r.status == 429 && p.job.IsCCLane() && r.errorKind() == "video_limit" {
			studioStop(c, 429, ccVideoLimitMessage)
			return
		}
		if code := r.errorKind(); code == "video_unavailable" || code == "video_input_upload_failed" || code == "video_catalog_unavailable" || code == "rate_limit_error" || strings.HasSuffix(code, "_video_no_eligible_account") || code == "video_no_eligible_account" {
			msg := service.VideoUnavailableMessage
			switch code {
			case "rate_limit_error":
				msg = service.VideoBusyMessage
			case "video_input_upload_failed":
				msg = service.ErrCCInputUpload.Error()
				if p.job.IsDigitalHumanLane() {
					msg = service.ErrDigitalHumanInputUpload.Error()
				}
			case "video_catalog_unavailable":
				msg = service.ErrCCCatalogUnavailable.Error()
			case "video_unavailable":
				if r.payload.Error.Message == service.ErrDigitalHumanUnavailable.Error() {
					msg = r.payload.Error.Message
				}
			}
			c.AbortWithStatusJSON(r.status, gin.H{"code": r.status, "reason": code, "message": msg, "retry_policy": "retry_after_delay", "charged": false})
			return
		}
		studioStop(c, r.status, studioFailureMessage(r))
		return
	}
	applyCCReceiptDetail(&j, r)
	h.gatewayService.CaptureVideoStudioMedia(ctx, &j, source, store)
	response.Accepted(c, h.studioView(c, j))
}
func studioFailureMessage(r studioResult) string {
	// Pass through only reviewed local messages. Arbitrary upstream error
	// strings can contain prompts, credentials or private object URLs.
	switch msg := r.payload.Error.Message; msg {
	case service.ErrCCFramesAndReferencesConflict.Error(), service.ErrDigitalHumanInputStage.Error(), service.ErrDigitalHumanInvalid.Error(), service.VideoPreparationMessage, service.VideoPriceMessage:
		return msg
	}
	status, code := r.status, r.errorKind()
	switch {
	case code == "video_tier_temporarily_unavailable":
		return service.ErrCCMarginFloorBlocked.Error()
	case code == "studio_quote_changed" || code == "video_quote_changed":
		return "报价已变化，请刷新模型后重新确认"
	case code == "video_input_unavailable":
		return service.ErrCCInputUnavailable.Error()
	case code == "goodput_video_price_unavailable" || code == "muse_video_price_unavailable" || code == "video_price_unavailable":
		return "通道暂时无法确认视频价格，未向渠道生成视频"
	case status == 429:
		return "当前通道已达到限额或已有进行中的任务，请查看原任务"
	case status == 402:
		return "余额或额度不足，未能开始本次生成"
	case status == 403:
		return "本次生成未通过权限或内容校验"
	default:
		return "本次生成请求被拒绝，请核对参数或权限"
	}
}
func (h *OpenAIGatewayHandler) VideoStudioGet(c *gin.Context) {
	p, ok := studioAuthorized(c)
	if !ok {
		return
	}
	j := p.job.Visible(time.Now())
	if j.Status == "failed" && j.Receipt != "" && j.IsCCLane() {
		key, _ := middleware.GetAPIKeyFromContext(c)
		if job, err := h.gatewayService.FindCCVideoJob(c.Request.Context(), key, j.Receipt); err == nil && job != nil && job.State == "failed" && job.FailureCode != "" {
			j.Error = &service.VideoStudioJobError{Code: job.FailureCode, Message: job.FailureMessage}
		}
	}
	if j.Status == "failed" && j.Receipt != "" && j.IsDigitalHumanLane() {
		key, _ := middleware.GetAPIKeyFromContext(c)
		if job, err := h.gatewayService.FindDigitalHumanVideoJob(c.Request.Context(), key, j.Receipt); err == nil && job != nil && job.State == "failed" && job.FailureCode != "" {
			j.Error = job.PublicFailure()
		}
	}
	if j.Receipt == "" || j.Status == "expired" || j.Status == "failed" || (j.Status == "completed" && !j.BillingReview && (j.Model != service.MuseVideoModel || j.MediaObjectKey != "")) {
		response.Success(c, h.studioView(c, j))
		return
	}
	posterCtx, source := service.WatchStudioPosterSource(c.Request.Context())
	c.Request = c.Request.WithContext(posterCtx)
	ep, _ := studioReadEndpoints(j)
	if ep == "" && !j.IsCCLane() && !j.IsDigitalHumanLane() {
		UnsupportedVideoLane(c)
		return
	}
	setActualUpstreamEndpoint(c, EndpointVideos)
	r := studioJSON(c, func() {
		if j.IsCCLane() {
			h.readCCVideo(c, j.Receipt, false)
			return
		}
		if j.IsDigitalHumanLane() {
			h.readDigitalHumanVideo(c, j.Receipt)
			return
		}
		h.handleGrokMedia(c, ep, j.Receipt)
	})
	state, review := studioReceiptState(j.Model, j.Receipt, r)
	if state == "" {
		if r.status == 404 && !j.IsCCLane() && time.Since(j.CreatedAt) >= 24*time.Hour {
			state = "expired"
		} else {
			if r.status < 400 {
				r.status = 502
			}
			studioStop(c, r.status, "暂时无法读取原视频任务，请勿重新提交")
			return
		}
	}
	store := h.apiKeyService.VideoStudioStore()
	if err := store.UpdateVideoStudioJob(c.Request.Context(), j.UserID, j.ID, j.Receipt, state, review); err != nil {
		studioStop(c, 503, "暂时无法更新视频记录")
		return
	}
	current, err := findStudioJob(c, store, c.Request.Context(), j.UserID, j.ID)
	if err != nil {
		studioStop(c, 503, "暂时无法读取视频记录")
		return
	}
	applyCCReceiptDetail(&current, r)
	h.gatewayService.CaptureVideoStudioMedia(c.Request.Context(), &current, source, store)
	response.Success(c, h.studioView(c, current))
}
func videoStudioCredentialExpiry(c *gin.Context, j service.VideoStudioJob) *time.Time {
	if j.KeyID == service.VideoStudioWalletSlot {
		return nil
	}
	var expiry *time.Time
	if apiKey, exists := middleware.GetAPIKeyFromContext(c); exists && apiKey != nil && apiKey.ExpiresAt != nil {
		exp := *apiKey.ExpiresAt
		expiry = &exp
	}
	if sub, exists := middleware.GetSubscriptionFromContext(c); exists && sub != nil && !sub.ExpiresAt.IsZero() {
		if expiry == nil || sub.ExpiresAt.Before(*expiry) {
			exp := sub.ExpiresAt
			expiry = &exp
		}
	}
	return expiry
}

func studioContentGone(j service.VideoStudioJob) bool {
	return j.Status == "expired" || (j.Status == "failed" && (j.IsCCLane() || j.IsDigitalHumanLane()))
}

func (h *OpenAIGatewayHandler) VideoStudioContentURL(c *gin.Context) {
	p, ok := studioAuthorized(c)
	if !ok {
		return
	}
	now := time.Now()
	j := p.job.Visible(now)
	if studioContentGone(j) {
		studioStop(c, 410, "视频已过期或任务已失败")
		return
	}
	if j.Status != "completed" {
		if h.ccStudioDelayed(c, j) {
			videoDeliveryDelayed(c, j.ID)
			return
		}
		studioStop(c, 409, "视频尚不可读取")
		return
	}
	result, err := h.gatewayService.PresignArchivedVideoStudioContent(c.Request.Context(), j, videoStudioCredentialExpiry(c, j))
	if err != nil {
		studioStop(c, 503, "视频暂时无法读取")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Content-Type-Options", "nosniff")
	c.JSON(http.StatusOK, result)
}

func (h *OpenAIGatewayHandler) CLIVideoStudioContent(c *gin.Context) {
	p, ok := studioAuthorized(c)
	if !ok {
		return
	}
	now := time.Now()
	j := p.job.Visible(now)
	if studioContentGone(j) {
		studioStop(c, 410, "视频已过期或任务已失败")
		return
	}
	if j.Status != "completed" {
		if h.ccStudioDelayed(c, j) {
			videoDeliveryDelayed(c, j.ID)
			return
		}
		studioContentPending(c, j.ID, true)
		return
	}
	if j.MediaObjectKey != "" && j.MediaDeletedAt == nil && h.gatewayService.MediaCloudArchiveEnabled() {
		if result, err := h.gatewayService.PresignArchivedVideoStudioContent(c.Request.Context(), j, videoStudioCredentialExpiry(c, j)); err == nil && result != nil && result.Direct && result.URL != "" {
			c.Header("Cache-Control", "private, no-store")
			c.Header("Referrer-Policy", "no-referrer")
			if sha := service.NormalizeSHA256Hex(j.MediaSHA256); sha != "" {
				c.Header(service.MediaHeaderContentSHA256, sha)
			}
			c.Redirect(http.StatusFound, result.URL)
			return
		}
	}
	h.videoStudioContent(c, j, true)
}

func (h *OpenAIGatewayHandler) ccStudioDelayed(c *gin.Context, j service.VideoStudioJob) bool {
	if !j.IsCCLane() {
		return false
	}
	if j.Phase == "delivery_delayed" {
		return true
	}
	if h.gatewayService == nil || j.Receipt == "" {
		return false
	}
	key, _ := middleware.GetAPIKeyFromContext(c)
	job, _ := h.gatewayService.FindCCVideoJob(c.Request.Context(), key, j.Receipt)
	return job.CCDeliveryDelayed()
}

func studioContentPending(c *gin.Context, id string, cli bool) {
	const message = "视频尚未就绪，请勿重复生成，请稍后重试下载原任务"
	c.Header("Retry-After", "5")
	if cli {
		c.AbortWithStatusJSON(409, gin.H{"code": 409, "reason": "video_not_ready", "resource_id": id, "retry_policy": "poll_only", "resubmit_allowed": false, "message": message})
		return
	}
	studioStop(c, 409, message)
}

func (h *OpenAIGatewayHandler) VideoStudioContent(c *gin.Context) {
	p, ok := studioAuthorized(c)
	if !ok {
		return
	}
	h.videoStudioContent(c, p.job.Visible(time.Now()), false)
}

func (h *OpenAIGatewayHandler) videoStudioContent(c *gin.Context, j service.VideoStudioJob, cli bool) {
	if studioContentGone(j) {
		studioStop(c, 410, "视频已过期或任务已失败")
		return
	}
	if j.Status != "completed" {
		if h.ccStudioDelayed(c, j) {
			videoDeliveryDelayed(c, j.ID)
			return
		}
		studioContentPending(c, j.ID, cli)
		return
	}
	if j.MediaObjectKey != "" && j.MediaDeletedAt == nil && h.gatewayService.MediaCloudArchiveEnabled() {
		reader, size, ct, err := h.gatewayService.OpenArchivedVideoStudioContent(c.Request.Context(), j)
		if err == nil {
			defer func() { _ = reader.Close() }()
			contentType := strings.TrimSpace(j.MediaContentType)
			if contentType == "" {
				contentType = strings.TrimSpace(ct)
			}
			if contentType == "" {
				contentType = "video/mp4"
			}
			if size <= 0 {
				size = -1
			}
			headers := map[string]string{
				"X-Content-Type-Options": "nosniff",
			}
			if sha := service.NormalizeSHA256Hex(j.MediaSHA256); sha != "" {
				headers[service.MediaHeaderContentSHA256] = sha
			}
			c.DataFromReader(http.StatusOK, size, contentType, reader, headers)
			return
		}
		if !videoObjectMissing(err) {
			studioStop(c, 503, "视频暂时无法读取")
			return
		}
		if j.IsCCLane() || j.IsDigitalHumanLane() {
			studioStop(c, 410, "视频已过期或已删除")
			return
		}
		// Archived object was removed externally; only fall back to upstream if still inside its window.
		fallbackJob := j
		fallbackJob.MediaObjectKey = ""
		if fallbackJob.Visible(time.Now()).Status == "expired" {
			studioStop(c, 410, "视频已过期")
			return
		}
	}
	if j.IsCCLane() {
		// Non-COS installations may have a durable DB delivery instead.
		key, _ := middleware.GetAPIKeyFromContext(c)
		job, err := h.gatewayService.FindCCVideoJob(c.Request.Context(), key, j.Receipt)
		if err != nil {
			studioStop(c, 503, "视频暂时无法读取")
			return
		}
		if job != nil && job.CCDeliveryType == "studio" && j.MediaObjectKey == "" {
			studioStop(c, 410, "视频已过期或已删除")
			return
		}
		body, n, ct, err := h.gatewayService.OpenCCVideo(c.Request.Context(), job)
		if err != nil {
			switch {
			case errors.Is(err, service.ErrVideoContentPending):
				studioContentPending(c, j.ID, cli)
			case videoObjectMissing(err):
				studioStop(c, 410, "视频已过期或已删除")
			default:
				studioStop(c, 503, "视频暂时无法读取")
			}
			return
		}
		defer func() { _ = body.Close() }()
		c.DataFromReader(200, n, ct, body, map[string]string{"X-Content-Type-Options": "nosniff", "Cache-Control": "private, no-store"})
		return
	}
	if j.IsDigitalHumanLane() {
		// Digital human outputs are archived into MediaCloudService before completion.
		if j.MediaObjectKey == "" || j.MediaDeletedAt != nil {
			studioStop(c, 410, "视频已过期或已删除")
		} else {
			studioStop(c, 503, "视频暂时无法读取")
		}
		return
	}
	if j.Receipt == "" {
		studioContentPending(c, j.ID, cli)
		return
	}
	_, ep := studioReadEndpoints(j)
	if ep == "" {
		UnsupportedVideoLane(c)
		return
	}
	setActualUpstreamEndpoint(c, EndpointVideos)
	h.handleGrokMedia(c, ep, j.Receipt)
}

// Only create/status return small JSON receipts. Content always streams through the original writer.
type studioBuffer struct {
	gin.ResponseWriter
	header   http.Header
	buf      bytes.Buffer
	status   int
	overflow bool
}

func (w *studioBuffer) Header() http.Header  { return w.header }
func (w *studioBuffer) WriteHeader(code int) { w.status = code }
func (w *studioBuffer) WriteHeaderNow()      {}
func (w *studioBuffer) Write(b []byte) (int, error) {
	if len(b) > 64<<10-w.buf.Len() {
		w.overflow = true
		return len(b), nil
	}
	return w.buf.Write(b)
}
func (w *studioBuffer) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *studioBuffer) Size() int                         { return w.buf.Len() }
func (w *studioBuffer) Status() int                       { return w.status }
func (w *studioBuffer) Written() bool                     { return w.buf.Len() > 0 }
func (w *studioBuffer) Flush()                            {}

type studioResult struct {
	status  int
	payload struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Phase  string `json:"phase"`
		Usage  struct {
			Seconds int `json:"duration_seconds"`
		} `json:"usage"`
		Error struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
}

func applyCCReceiptDetail(j *service.VideoStudioJob, r studioResult) {
	if !j.IsCCLane() && !j.IsDigitalHumanLane() {
		return
	}
	if j.Status == "running" {
		j.Phase = r.payload.Phase
	}
	if j.Status == "failed" && r.payload.Error.Code != "" {
		j.Error = &service.VideoStudioJobError{Code: r.payload.Error.Code, Message: r.payload.Error.Message}
	}
}

func (r studioResult) errorKind() string {
	if r.payload.Error.Type != "" {
		return r.payload.Error.Type
	}
	return r.payload.Error.Code
}

func studioJSON(c *gin.Context, run func()) studioResult {
	orig := c.Writer
	w := &studioBuffer{ResponseWriter: orig, header: make(http.Header), status: 200}
	c.Writer = w
	defer func() { c.Writer = orig }()
	run()
	r := studioResult{status: w.status}
	if !w.overflow {
		_ = json.Unmarshal(w.buf.Bytes(), &r.payload)
	}
	return r
}
func studioReceiptState(model, id string, r studioResult) (string, bool) {
	var matches bool
	switch model {
	case service.MuseVideoModel:
		matches = service.IsMuseVideoTaskID(id)
	case service.GoodPutH3Model:
		matches = service.IsGoodPutVideoTaskID(id) || service.IsWorkBuddyVideoTaskID(id)
	case service.GoodPutH3FastModel:
		matches = service.IsGoodPutVideoTaskID(id)
	case service.KlingVideoModel:
		matches = service.IsWorkBuddyVideoTaskID(id)
	default:
		if service.IsDigitalHumanVideoModel(model) {
			matches = service.IsDigitalHumanVideoTaskID(id)
		} else if service.IsGoodPutWanVideoModel(model) {
			matches = service.IsGoodPutVideoTaskID(id) || service.IsCCVideoTaskID(id)
		} else {
			matches = service.IsCCVideoTaskID(id)
		}
	}
	if r.status < 200 || r.status >= 300 || r.payload.ID != id || !matches {
		return "", false
	}
	switch r.payload.Status {
	case "queued":
		return "queued", false
	case "processing", "in_progress", "running":
		return "running", false
	case "completed":
		return "completed", service.IsGoodPutVideoTaskID(id) && r.payload.Usage.Seconds <= 0
	case "failed":
		return "failed", false
	case "review":
		if service.IsWorkBuddyVideoTaskID(id) || service.IsCCVideoTaskID(id) || service.IsDigitalHumanVideoTaskID(id) {
			return "uncertain", false
		}
	}
	return "", false
}
func (p studioDispatch) createOutcome(r studioResult) (string, string, bool) {
	if service.IsGoodPutWanVideoModel(p.job.Model) && r.payload.ID != "" {
		valid := p.job.Lane == service.VideoLaneCC && service.IsCCVideoTaskID(r.payload.ID) || p.job.Lane == "" && service.IsGoodPutVideoTaskID(r.payload.ID)
		if !valid {
			return "", "uncertain", false
		}
	}
	return studioCreateOutcome(p.job.Model, r)
}

func studioCreateOutcome(model string, r studioResult) (string, string, bool) {
	// Unlike polling a stored receipt, creation must match a live CC model.
	if service.IsCCVideoTaskID(r.payload.ID) && !service.IsCCVideoModel(model) && !service.IsGoodPutWanVideoModel(model) {
		return "", "uncertain", false
	}
	if state, review := studioReceiptState(model, r.payload.ID, r); state != "" {
		if model == service.MuseVideoModel && state == "completed" {
			state = "queued"
		}
		return r.payload.ID, state, review
	}
	// These errors are issued locally before the generation POST. Never infer
	// rejection from a generic upstream 5xx, malformed receipt, or timeout.
	switch r.errorKind() {
	case "video_input_upload_failed", "video_input_unavailable", "video_catalog_unavailable":
		if (service.IsCCVideoModel(model) || service.IsGoodPutWanVideoModel(model)) && service.IsCCVideoTaskID(r.payload.ID) {
			return r.payload.ID, "failed", false
		}
		return "", "failed", false
	case "video_tier_temporarily_unavailable":
		return "", "failed", false
	case "studio_wallet_unavailable", "goodput_video_price_unavailable", "goodput_video_unavailable", "goodput_video_no_eligible_account", "muse_video_price_unavailable", "muse_video_no_eligible_account", "video_price_unavailable", "video_unavailable", "video_no_eligible_account":
		return "", "failed", false
	}
	switch r.status {
	case 400, 401, 402, 403, 404, 409, 413, 415, 422, 429:
		return "", "failed", false
	}
	return "", "uncertain", false
}

const hybridNotSentKey = "studio.hybrid.cc_not_sent"

func (p studioDispatch) allowGoodPutFallback(r studioResult, receipt string, review, notSent bool) bool {
	if !notSent || p.job.Lane != service.VideoLaneCC || len(p.fallbackBody) == 0 || !service.IsGoodPutWanVideoModel(p.job.Model) || receipt != "" || r.payload.ID != "" || review || r.payload.Status == "review" || r.status == 502 || r.status < 400 {
		return false
	}
	switch r.errorKind() {
	case "video_unavailable", "video_catalog_unavailable", "video_no_eligible_account", "cc_video_no_eligible_account", "video_input_unavailable", "video_input_upload_failed", "quote_changed", "video_quote_changed", "margin_floor_blocked", "video_tier_temporarily_unavailable":
		return true
	}
	return false
}

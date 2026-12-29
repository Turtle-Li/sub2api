package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type LibraryHandler struct{ svc *service.LibraryService }

func NewLibraryHandler(svc *service.LibraryService) *LibraryHandler { return &LibraryHandler{svc: svc} }

func (h *LibraryHandler) PublicPreview(c *gin.Context) {
	p, err := h.svc.PublicPreview(c.Request.Context())
	if response.ErrorFrom(c, err) {
		return
	}
	if p.Enabled {
		c.Header("Cache-Control", "public, max-age=120, stale-while-revalidate=600")
	}
	response.Success(c, p)
}

func (h *LibraryHandler) ShowcaseThumb(c *gin.Context) {
	data, contentType, err := h.svc.ShowcaseThumb(c.Request.Context(), c.Param("token"))
	if response.ErrorFrom(c, err) {
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "public, max-age=86400, immutable")
	c.Data(http.StatusOK, contentType, data)
}

func (h *LibraryHandler) WarmupPreview() {
	if h == nil || h.svc == nil {
		return
	}
	h.svc.WarmupPublicPreview()
}

func (h *LibraryHandler) Recommend(c *gin.Context) {
	h.recommend(c, nil, nil)
}

func (h *LibraryHandler) RecommendWithDirector(gw *OpenAIGatewayHandler, settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) { h.recommend(c, gw, settings) }
}

func (h *LibraryHandler) recommend(c *gin.Context, gw *OpenAIGatewayHandler, settings *service.SettingService) {
	user, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || user.UserID <= 0 {
		response.Unauthorized(c, "请先登录")
		return
	}
	// Read the complete, middleware-limited body, including trailing bytes.
	b, err := io.ReadAll(c.Request.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		response.Error(c, http.StatusRequestEntityTooLarge, "推荐请求过大")
		return
	}
	var req service.LibraryRecommendRequest
	if err != nil || json.Unmarshal(b, &req) != nil {
		response.BadRequest(c, "无效的推荐请求")
		return
	}
	// Preserve the unavailable (404) paid route for read-only CLI grants.
	// Free matching needs only account:read. A wallet call also needs canvas:director.
	if principal := middleware.GetCLIPrincipal(c); req.UseAI && principal != nil && (principal.Grant == nil || !slices.Contains(principal.Grant.Scopes, useraccess.CanvasDirector)) {
		middleware.AbortWithError(c, http.StatusNotFound, "CLI_SCOPE_REQUIRED", "Missing required CLI scope: "+useraccess.CanvasDirector)
		return
	}
	var reranker service.LibraryAIRerankFunc
	if req.UseAI && gw != nil && settings != nil {
		reranker = func(ctx context.Context, in service.LibraryAIRerankInput) (*service.LibraryAIRerankOutput, string, error) {
			ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			wallet, active, err := resolveLibraryDirector(ctx, gw, settings, user.UserID)
			if err != nil {
				return nil, "ai_unavailable", err
			}
			if wallet == nil {
				if external := h.svc.ExternalRecommendReranker(); external != nil {
					return external(ctx, in)
				}
				return nil, "ai_unavailable", nil
			}
			sub := c.Copy()
			sub.Request = c.Request.Clone(ctx)
			return gw.rerankLibrary(sub, wallet, active, in)
		}
	}
	result, err := h.svc.RecommendWithReranker(c.Request.Context(), user.UserID, req, reranker)
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

const libraryDirectorFunding = "permanent_balance_only"

// SelectLibraryAISearchModel picks the strongest cost-performance text model
// in the resolved director wallet pool:
// gpt-6-luna ($0.10/$0.50 per 1M) -> gpt-6.1-terra ($1/$5, visual/creative)
// -> other luna/terra -> mini -> sol -> wallet default -> first available.
func SelectLibraryAISearchModel(wallet *service.CanvasDirectorResolvedWallet) service.CanvasDirectorWalletModel {
	if wallet == nil || len(wallet.Models) == 0 {
		return service.CanvasDirectorWalletModel{}
	}
	for _, matcher := range []func(string) bool{
		func(id string) bool { return strings.HasPrefix(id, "gpt-6") && strings.Contains(id, "luna") },
		func(id string) bool { return strings.HasPrefix(id, "gpt-6") && strings.Contains(id, "terra") },
		func(id string) bool { return strings.Contains(id, "luna") },
		func(id string) bool { return strings.Contains(id, "terra") },
		func(id string) bool { return strings.Contains(id, "mini") },
		func(id string) bool { return strings.Contains(id, "sol") },
	} {
		for _, model := range wallet.Models {
			if matcher(strings.ToLower(strings.TrimSpace(model.ID))) {
				return model
			}
		}
	}
	if model, ok := wallet.FindModel(wallet.DefaultModel); ok {
		return model
	}
	return wallet.Models[0]
}

// Only read configuration, user and pool state here. Ledger provisioning and
// billing are reserved for executeDirectorWalletResponses after explicit opt-in.
func resolveLibraryDirector(ctx context.Context, gw *OpenAIGatewayHandler, settings *service.SettingService, userID int64) (*service.CanvasDirectorResolvedWallet, *service.User, error) {
	if settings == nil || gw == nil || gw.gatewayService == nil || gw.apiKeyService == nil || userID <= 0 {
		return nil, nil, nil
	}
	cfg, err := settings.CanvasDirectorWalletConfig(ctx)
	if err != nil || !cfg.Enabled {
		return nil, nil, err
	}
	user, err := gw.apiKeyService.GetActiveUserByID(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	wallet, err := gw.gatewayService.ResolveDirectorWallet(ctx, gw.apiKeyService, cfg, user)
	if err != nil || wallet == nil || len(wallet.Models) == 0 {
		return nil, nil, err
	}
	return wallet, user, nil
}

func libraryDirectorFailure(err error) string {
	var upstream *service.UpstreamFailoverError
	if errors.Is(err, service.ErrInsufficientBalance) || infraerrors.Code(err) == http.StatusPaymentRequired ||
		infraerrors.Reason(err) == "INSUFFICIENT_BALANCE" || (errors.As(err, &upstream) && upstream.StatusCode == http.StatusPaymentRequired) {
		return "insufficient_balance"
	}
	return "ai_failed"
}

func (gw *OpenAIGatewayHandler) rerankLibrary(c *gin.Context, wallet *service.CanvasDirectorResolvedWallet, user *service.User, in service.LibraryAIRerankInput) (*service.LibraryAIRerankOutput, string, error) {
	model := SelectLibraryAISearchModel(wallet)
	body, err := json.Marshal(map[string]any{
		"model":        model.ID,
		"instructions": in.Instructions,
		"input": []map[string]any{{
			"role":    "user",
			"content": []map[string]any{{"type": "input_text", "text": in.UserPayload}},
		}},
		"max_output_tokens": in.MaxOutTokens,
		"stream":            false,
	})
	if err != nil {
		return nil, "ai_failed", err
	}
	execRes, err := gw.executeDirectorWalletResponses(c, wallet, user, model.ID, body, "/api/v1/library/recommend", false)
	if err != nil {
		return nil, libraryDirectorFailure(err), err
	}
	if execRes.BillingErr != nil {
		return nil, libraryDirectorFailure(execRes.BillingErr), execRes.BillingErr
	}
	text, _, err := service.ExtractOpenAIResponsesText(execRes.Body)
	if err != nil {
		return nil, "ai_failed", err
	}
	out := &service.LibraryAIRerankOutput{
		Text: text, Model: model.ID, ActualCost: execRes.ActualCost,
		Currency: wallet.Currency, FundingSource: libraryDirectorFunding,
	}
	if execRes.ForwardResult != nil {
		u := execRes.ForwardResult.Usage
		out.Usage = &service.LibraryRecommendUsage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.CacheReadInputTokens}
	}
	return out, "", nil
}

func (h *LibraryHandler) Meta(c *gin.Context) {
	meta, err := h.svc.Meta(c.Request.Context())
	if !response.ErrorFrom(c, err) {
		response.Success(c, meta)
	}
}

func (h *LibraryHandler) MetaWithDirector(gw *OpenAIGatewayHandler, settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		meta, err := h.svc.Meta(ctx)
		if response.ErrorFrom(c, err) {
			return
		}
		view := *meta
		ai := &service.LibraryAISearchMeta{FundingSource: libraryDirectorFunding}
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if meta.Enabled && ok && subject.UserID > 0 {
			wallet, _, _ := resolveLibraryDirector(ctx, gw, settings, subject.UserID)
			if wallet != nil {
				ai.Available, ai.Model, ai.Currency = true, SelectLibraryAISearchModel(wallet).ID, wallet.Currency
			} else if h.svc.ExternalRecommendConfigured() {
				ai.Available, ai.Model, ai.FundingSource = true, h.svc.ExternalRecommendModel(), ""
			}
		}
		view.AISearch = ai
		response.Success(c, &view)
	}
}

func (h *LibraryHandler) ListItems(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("page_size"))
	ab := c.Query("ab_only")
	video := c.Query("has_video")
	result, err := h.svc.ListItems(c.Request.Context(), service.LibraryQuery{
		Stack: c.Query("stack"), CardTier: c.Query("card_tier"), ExcludeFlag: c.Query("exclude_flag"),
		Tab: c.Query("tab"), Q: c.Query("q"), Cat: c.Query("cat"), Tier: c.Query("tier"),
		Badge: c.Query("badge"), Tag: c.Query("tag"), Kind: c.Query("kind"),
		Platform: c.Query("platform"), Track: c.Query("track"), Tone: c.Query("tone"), Sort: c.Query("sort"),
		HasVideo: video == "1" || strings.EqualFold(video, "true"),
		ABOnly:   ab == "1" || strings.EqualFold(ab, "true"), Page: page, PageSize: size,
	})
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

func (h *LibraryHandler) BatchGetItems(c *gin.Context) {
	result, err := h.svc.GetItemsByIDs(c.Request.Context(), strings.SplitN(c.Query("ids"), ",", 13))
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
}

func (h *LibraryHandler) ListExcludedSkills(c *gin.Context) {
	items, err := h.svc.ExcludedSkills(c.Request.Context())
	if response.ErrorFrom(c, err) {
		return
	}
	if q := strings.ToLower(strings.TrimSpace(c.Query("q"))); q != "" {
		filtered := make([]service.LibraryExcludedSkill, 0)
		for _, item := range items {
			if slices.ContainsFunc([]string{item.Slug, item.Name, item.Repo, item.Category, item.ExcludeReason}, func(value string) bool { return strings.Contains(strings.ToLower(value), q) }) {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	response.Success(c, gin.H{"enabled": h.svc.Enabled(), "count": len(items), "items": items})
}

func (h *LibraryHandler) GetItem(c *gin.Context) {
	detail, err := h.svc.GetItem(c.Request.Context(), c.Param("id"))
	if !response.ErrorFrom(c, err) {
		response.Success(c, detail)
	}
}

func (h *LibraryHandler) LocalMode() bool { return h.svc.LocalMode() }

func (h *LibraryHandler) Media(c *gin.Context) {
	f, err := h.svc.OpenMedia(strings.TrimPrefix(c.Param("filepath"), "/"))
	if err != nil {
		response.NotFound(c, "未找到参考素材")
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		response.NotFound(c, "未找到参考素材")
		return
	}
	// Reports and demos can contain untrusted active content. Never give them
	// the privileges of an authenticated application document.
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'")
	c.Header("X-Content-Type-Options", "nosniff")
	switch strings.ToLower(filepath.Ext(info.Name())) {
	case ".jpg", ".jpeg", ".png", ".webp", ".avif", ".gif", ".mp4", ".webm", ".m4a", ".mp3":
		c.Header("Cache-Control", "private, max-age=300")
		c.Writer.Header().Add("Vary", "Authorization")
	default:
		c.Header("Cache-Control", "private, no-store")
	}
	http.ServeContent(c.Writer, c.Request, info.Name(), info.ModTime(), f)
}

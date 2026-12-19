package handler

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	supportGapIngestTokenEnv         = "SUPPORT_KB_INGEST_TOKEN"
	supportGapIngestTokenFileEnv     = "SUPPORT_KB_INGEST_TOKEN_FILE"
	defaultSupportGapIngestTokenFile = "/app/data/support-kb-ingest-token"
)

func resolveSupportGapIngestToken() string {
	if token := strings.TrimSpace(os.Getenv(supportGapIngestTokenEnv)); token != "" {
		return token
	}
	tokenFile := strings.TrimSpace(os.Getenv(supportGapIngestTokenFileEnv))
	if tokenFile == "" {
		tokenFile = defaultSupportGapIngestTokenFile
	}
	cleanPath := filepath.Clean(tokenFile)
	if !filepath.IsAbs(cleanPath) {
		return ""
	}
	raw, err := os.ReadFile(cleanPath) //nolint:gosec // G703,G304: path comes exclusively from operator deployment config or fixed default, never request input.
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func (h *TeamWorkspaceHandler) supportGapStore() (service.SupportKBGapStore, bool) {
	if h == nil || h.repo == nil {
		return nil, false
	}
	store, ok := h.repo.(service.SupportKBGapStore)
	return store, ok
}

// IngestSupportKBGap receives redacted unanswered / thumbs-down events from the docs-site AI support edge gateway.
// Protected by constant-time comparison against SUPPORT_KB_INGEST_TOKEN or SUPPORT_KB_INGEST_TOKEN_FILE (closed by default if unset).
func (h *TeamWorkspaceHandler) IngestSupportKBGap(c *gin.Context) {
	expected := resolveSupportGapIngestToken()
	if expected == "" {
		response.Error(c, http.StatusServiceUnavailable, "Support KB gap ingest is not configured")
		return
	}
	provided := strings.TrimSpace(c.GetHeader("X-Support-Ingest-Token"))
	if len(provided) != len(expected) || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		response.Error(c, http.StatusUnauthorized, "Invalid support ingest token")
		return
	}

	store, ok := h.supportGapStore()
	if !ok {
		response.Error(c, http.StatusServiceUnavailable, "Support KB gap store unavailable")
		return
	}

	var req service.SupportKBGapIngestInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid support gap payload")
		return
	}

	gap, created, err := store.IngestSupportKBGap(c.Request.Context(), req)
	if err != nil {
		if errors.Is(err, service.ErrSupportGapInvalid) {
			response.BadRequest(c, err.Error())
			return
		}
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, gin.H{
		"item":    gap,
		"created": created,
	})
}

func (h *TeamWorkspaceHandler) AdminListSupportKBGaps(c *gin.Context) {
	store, ok := h.supportGapStore()
	if !ok {
		response.Success(c, &service.SupportKBGapListResult{Items: []service.SupportKBGap{}, Page: 1, PageSize: 20})
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	res, err := store.ListSupportKBGaps(c.Request.Context(), service.SupportKBGapListFilter{
		KBID:     c.Query("kb_id"),
		Status:   c.Query("status"),
		GapType:  c.Query("gap_type"),
		Search:   c.Query("search"),
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, res)
}

func (h *TeamWorkspaceHandler) AdminCreateSupportKBGap(c *gin.Context) {
	store, ok := h.supportGapStore()
	if !ok {
		response.Error(c, http.StatusServiceUnavailable, "Support KB gap store unavailable")
		return
	}

	var req service.SupportKBGapIngestInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid support gap payload")
		return
	}
	if strings.TrimSpace(req.GapType) == "" {
		req.GapType = service.SupportGapTypeManual
	}
	if strings.TrimSpace(req.RetrievalSource) == "" {
		req.RetrievalSource = "manual"
	}

	gap, created, err := store.IngestSupportKBGap(c.Request.Context(), req)
	if err != nil {
		if errors.Is(err, service.ErrSupportGapInvalid) {
			response.BadRequest(c, err.Error())
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{
		"item":    gap,
		"created": created,
	})
}

func (h *TeamWorkspaceHandler) AdminReviewSupportKBGap(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	store, ok := h.supportGapStore()
	if !ok {
		response.Error(c, http.StatusServiceUnavailable, "Support KB gap store unavailable")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid gap id")
		return
	}

	var req service.SupportKBGapReviewInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid review payload")
		return
	}

	gap, err := store.ReviewSupportKBGap(c.Request.Context(), id, actor, req)
	if err != nil {
		if errors.Is(err, service.ErrSupportGapInvalid) {
			response.BadRequest(c, err.Error())
			return
		}
		if errors.Is(err, service.ErrSupportGapNotFound) {
			response.NotFound(c, "Support KB gap not found")
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gap)
}

func (h *TeamWorkspaceHandler) AdminDeleteSupportKBGap(c *gin.Context) {
	store, ok := h.supportGapStore()
	if !ok {
		response.Error(c, http.StatusServiceUnavailable, "Support KB gap store unavailable")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid gap id")
		return
	}
	if err := store.DeleteSupportKBGap(c.Request.Context(), id); err != nil {
		if errors.Is(err, service.ErrSupportGapNotFound) {
			response.NotFound(c, "Support KB gap not found")
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": true})
}

package handler

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *GalleryHandler) SeedLikeCandidates(c *gin.Context) {
	limit, e1 := strconv.Atoi(c.DefaultQuery("limit", "60"))
	offset, e2 := strconv.Atoi(c.DefaultQuery("offset", "0"))
	maxAgeDays, e3 := strconv.Atoi(c.DefaultQuery("max_age_days", "0"))
	if e1 != nil || e2 != nil || e3 != nil {
		response.ErrorFrom(c, service.ErrGalleryInvalid)
		return
	}
	data, err := h.svc.ListSeedLikeCandidates(c.Request.Context(), service.GallerySeedLikeCandidateQuery{
		Limit:      limit,
		Offset:     offset,
		MaxAgeDays: maxAgeDays,
	})
	galleryAnswer(c, data, err)
}

func (h *GalleryHandler) ApplySeedLike(c *gin.Context) {
	var body service.GallerySeedLikeInput
	if c.ShouldBindJSON(&body) != nil {
		response.ErrorFrom(c, service.ErrGalleryInvalid)
		return
	}
	data, err := h.svc.ApplySeedLike(c.Request.Context(), c.Param("public_id"), body)
	galleryAnswer(c, data, err)
}

func (h *GalleryHandler) ResetSeedLike(c *gin.Context) {
	var body struct {
		Reason   string `json:"reason"`
		BotActor string `json:"bot_actor"`
	}
	if c.Request.ContentLength > 0 && c.ShouldBindJSON(&body) != nil {
		response.ErrorFrom(c, service.ErrGalleryInvalid)
		return
	}
	if body.Reason == "" {
		body.Reason = c.Query("reason")
	}
	if body.BotActor == "" {
		body.BotActor = c.Query("bot_actor")
	}
	data, err := h.svc.ResetSeedLike(c.Request.Context(), c.Param("public_id"), body.Reason, body.BotActor)
	galleryAnswer(c, data, err)
}

func (h *GalleryHandler) SeedLikeSummary(c *gin.Context) {
	recentLimit, err := strconv.Atoi(c.DefaultQuery("recent_limit", "20"))
	if err != nil {
		response.ErrorFrom(c, service.ErrGalleryInvalid)
		return
	}
	data, err := h.svc.SeedLikeSummary(c.Request.Context(), recentLimit)
	galleryAnswer(c, data, err)
}

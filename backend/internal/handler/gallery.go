package handler

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type GalleryHandler struct{ svc *service.GalleryService }

func NewGalleryHandler(s *service.GalleryService) *GalleryHandler { return &GalleryHandler{s} }

func galleryUser(c *gin.Context) int64 {
	user, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || user.UserID <= 0 {
		response.Unauthorized(c, "请先登录")
		return 0
	}
	return user.UserID
}

func galleryAnswer(c *gin.Context, data any, err error) {
	if !response.ErrorFrom(c, err) {
		response.Success(c, data)
	}
}

func (h *GalleryHandler) list(c *gin.Context, owner int64, admin bool) {
	viewer, _ := middleware.GetAuthSubjectFromContext(c)
	limit, e1 := strconv.Atoi(c.DefaultQuery("limit", "24"))
	offset, e2 := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if e1 != nil || e2 != nil {
		response.ErrorFrom(c, service.ErrGalleryInvalid)
		return
	}
	q := service.GalleryQuery{Channel: c.Query("channel"), Tag: c.Query("tag"), Ratio: c.Query("ratio"), Search: c.Query("q"), Sort: c.Query("sort"), Status: c.Query("status"), Viewer: viewer.UserID, Owner: owner, Admin: admin, Limit: limit, Offset: offset}
	data, err := h.svc.List(c.Request.Context(), q)
	galleryAnswer(c, data, err)
}

func (h *GalleryHandler) List(c *gin.Context) { h.list(c, 0, false) }

func (h *GalleryHandler) Mine(c *gin.Context) {
	if u := galleryUser(c); u > 0 {
		h.list(c, u, false)
	}
}

func (h *GalleryHandler) AdminList(c *gin.Context) { h.list(c, 0, true) }

func (h *GalleryHandler) Detail(c *gin.Context) {
	user, _ := middleware.GetAuthSubjectFromContext(c)
	data, err := h.svc.Detail(c.Request.Context(), c.Param("public_id"), user.UserID)
	galleryAnswer(c, data, err)
}

func galleryEngagementDedupeKey(c *gin.Context) string {
	if user, ok := middleware.GetAuthSubjectFromContext(c); ok && user.UserID > 0 {
		return "u:" + strconv.FormatInt(user.UserID, 10)
	}
	if ip := c.ClientIP(); ip != "" {
		return "ip:" + ip
	}
	return ""
}

func (h *GalleryHandler) Download(c *gin.Context) {
	user, _ := middleware.GetAuthSubjectFromContext(c)
	publicID := c.Param("public_id")
	body, contentType, filename, size, err := h.svc.OpenDownload(c.Request.Context(), publicID, user.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	defer func() { _ = body.Close() }()
	_, _, _ = h.svc.RecordDownload(c.Request.Context(), publicID, galleryEngagementDedupeKey(c))
	asciiName := "ttapi-gallery"
	if idx := len(filename) - 5; idx >= 0 && filename[idx:] == ".webp" {
		asciiName += ".webp"
	} else {
		asciiName += ".mp4"
	}
	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiName, url.PathEscape(filename)))
	c.Header("X-Content-Type-Options", "nosniff")
	if user.UserID > 0 {
		c.Header("Cache-Control", "private, max-age=300")
	} else {
		c.Header("Cache-Control", "public, max-age=3600")
	}
	if size > 0 {
		c.Header("Content-Length", strconv.FormatInt(size, 10))
	}
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, body)
}

func (h *GalleryHandler) Media(c *gin.Context) {
	f, mime, err := h.svc.LocalMedia(c.Request.Context(), c.Param("public_id"), c.Param("file"))
	if err != nil {
		response.ErrorFrom(c, service.ErrGalleryNotFound)
		return
	}
	defer func() { _ = f.Close() }()
	c.Header("Content-Type", mime)
	c.Header("Cache-Control", "public, max-age=3600")
	http.ServeContent(c.Writer, c.Request, c.Param("file"), time.Time{}, f)
}

func (h *GalleryHandler) Status(c *gin.Context) {
	u := galleryUser(c)
	if u == 0 {
		return
	}
	data, err := h.svc.Status(c.Request.Context(), u)
	galleryAnswer(c, data, err)
}

func (h *GalleryHandler) Publish(c *gin.Context) {
	u := galleryUser(c)
	if u == 0 {
		return
	}
	var p service.GalleryPublish
	if c.ShouldBindJSON(&p) != nil {
		response.ErrorFrom(c, service.ErrGalleryInvalid)
		return
	}
	data, err := h.svc.Publish(c.Request.Context(), u, p)
	galleryAnswer(c, data, err)
}

func (h *GalleryHandler) mutation(c *gin.Context, action string) {
	m := service.GalleryMutation{Action: action}
	if action == "remix" {
		m.DedupeKey = galleryEngagementDedupeKey(c)
		if user, ok := middleware.GetAuthSubjectFromContext(c); ok && user.UserID > 0 {
			m.Actor = user.UserID
		}
	} else {
		m.Actor = galleryUser(c)
		if m.Actor == 0 {
			return
		}
	}
	switch action {
	case "report":
		var body struct {
			Reason string `json:"reason"`
			Detail string `json:"detail"`
		}
		if c.ShouldBindJSON(&body) != nil {
			response.ErrorFrom(c, service.ErrGalleryInvalid)
			return
		}
		m.Reason, m.Detail = body.Reason, body.Detail
	case "moderate":
		var body struct {
			Status   string    `json:"status"`
			Featured *bool     `json:"is_featured"`
			Channel  string    `json:"channel"`
			Tags     *[]string `json:"tags"`
		}
		if c.ShouldBindJSON(&body) != nil {
			response.ErrorFrom(c, service.ErrGalleryInvalid)
			return
		}
		m.Status, m.Featured, m.Channel, m.Tags = body.Status, body.Featured, body.Channel, body.Tags
	}
	item, err := h.svc.Mutate(c.Request.Context(), c.Param("public_id"), m)
	if response.ErrorFrom(c, err) {
		return
	}
	switch action {
	case "like":
		response.Success(c, gin.H{"liked": item.Liked, "like_count": item.Likes})
	case "remix":
		response.Success(c, gin.H{"remix_count": item.Remixes})
	case "report":
		response.Success(c, gin.H{"reported": true, "hidden": item.Status == "hidden_reported"})
	case "withdraw":
		response.Success(c, gin.H{"status": item.Status})
	case "moderate":
		response.Success(c, gin.H{"status": item.Status, "is_featured": item.Featured, "channel": item.Channel, "tags": item.Tags})
	}
}

func (h *GalleryHandler) View(c *gin.Context) {
	views, recorded, err := h.svc.RecordView(c.Request.Context(), c.Param("public_id"), galleryEngagementDedupeKey(c))
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, gin.H{"view_count": views, "recorded": recorded})
}

func (h *GalleryHandler) Like(c *gin.Context) { h.mutation(c, "like") }

func (h *GalleryHandler) Remix(c *gin.Context) { h.mutation(c, "remix") }

func (h *GalleryHandler) Report(c *gin.Context) { h.mutation(c, "report") }

func (h *GalleryHandler) Withdraw(c *gin.Context) { h.mutation(c, "withdraw") }

func (h *GalleryHandler) Moderate(c *gin.Context) { h.mutation(c, "moderate") }

func (h *GalleryHandler) Ban(c *gin.Context) {
	actor := galleryUser(c)
	if actor == 0 {
		return
	}
	id, err := strconv.ParseInt(c.Param("user_id"), 10, 64)
	ban := c.Request.Method == http.MethodPost
	var body struct {
		Reason string `json:"reason"`
	}
	if err != nil || id <= 0 || ban && c.Request.ContentLength > 0 && c.ShouldBindJSON(&body) != nil {
		response.ErrorFrom(c, service.ErrGalleryInvalid)
		return
	}
	err = h.svc.Ban(c.Request.Context(), id, actor, body.Reason, ban)
	galleryAnswer(c, gin.H{"banned": ban}, err)
}

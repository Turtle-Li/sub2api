package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type LibraryHandler struct{ svc *service.LibraryService }

func NewLibraryHandler(svc *service.LibraryService) *LibraryHandler { return &LibraryHandler{svc: svc} }

func (h *LibraryHandler) Meta(c *gin.Context) {
	meta, err := h.svc.Meta(c.Request.Context())
	if !response.ErrorFrom(c, err) {
		response.Success(c, meta)
	}
}

func (h *LibraryHandler) ListItems(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("page_size"))
	ab := c.Query("ab_only")
	result, err := h.svc.ListItems(c.Request.Context(), service.LibraryQuery{
		Tab: c.Query("tab"), Q: c.Query("q"), Cat: c.Query("cat"), Tier: c.Query("tier"),
		Badge: c.Query("badge"), Tag: c.Query("tag"), Kind: c.Query("kind"),
		ABOnly: ab == "1" || strings.EqualFold(ab, "true"), Page: page, PageSize: size,
	})
	if !response.ErrorFrom(c, err) {
		response.Success(c, result)
	}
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
	c.Header("Cache-Control", "private, no-store")
	http.ServeContent(c.Writer, c.Request, info.Name(), info.ModTime(), f)
}

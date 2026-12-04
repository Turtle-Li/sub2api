package monitorv3

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
	"github.com/gin-gonic/gin"
)

type ChannelMonitorV3Handler struct{ service *ChannelMonitorV3Service }

func (e *Extension) Register(r *gin.Engine, verify hmacauth.Verifier) {
	h := &ChannelMonitorV3Handler{service: e.service}
	signed := verify.Authenticate(hmacauth.Policy{Service: config.BridgeService, Scope: "monitor:proxy", RequireAssertion: true})
	noStore := func(c *gin.Context) { c.Header("Cache-Control", "no-store"); c.Next() }
	mode := func(c *gin.Context) {
		active, err := e.repo.v3Active(c.Request.Context())
		if err != nil {
			respondError(c, err)
			c.Abort()
			return
		}
		if !active {
			respondError(c, &monitorError{http.StatusForbidden, "CHANNEL_MONITOR_DISABLED", "channel monitor feature is disabled"})
			c.Abort()
			return
		}
		c.Next()
	}
	writes := func(c *gin.Context) {
		if c.Request.Method == http.MethodGet {
			c.Next()
			return
		}
		if e.paused {
			respondError(c, &monitorError{http.StatusServiceUnavailable, "MAINTENANCE_WINDOW", "Extension monitor writes are paused"})
			c.Abort()
			return
		}
		c.Next()
		if code := c.Writer.Status(); code >= 200 && code < 300 {
			signal(e.changes)
		}
	}
	public := r.Group("/api/v1/public/channel-monitor-v3", noStore, signed, mode)
	user := r.Group("/api/v1/channel-monitor-v3", noStore, signed, assertion.RequireUser(), mode)
	admin := r.Group("/api/v1/admin/channel-monitor-v3", noStore, signed, assertion.RequireFullAdmin(), writes)
	for _, g := range []*gin.RouterGroup{public, user, admin} {
		g.GET("/status", h.Status)
		g.GET("/incidents", h.Incidents)
	}
	admin.GET("/settings", h.GetSettings)
	admin.PUT("/config", h.UpdateConfig)
	admin.POST("/categories", h.CreateCategory)
	admin.PUT("/categories/:id", h.UpdateCategory)
	admin.DELETE("/categories/:id", h.DeleteCategory)
	admin.POST("/components", h.CreateComponent)
	admin.PUT("/components/:id", h.UpdateComponent)
	admin.DELETE("/components/:id", h.DeleteComponent)
	admin.POST("/reorder", h.Reorder)
}

func viewer(c *gin.Context) (ChannelMonitorV3Viewer, bool) {
	if strings.HasPrefix(c.FullPath(), "/api/v1/public/") {
		return ChannelMonitorV3Viewer{Anonymous: true}, true
	}
	a, ok := assertion.Get(c)
	if !ok || !a.Authed {
		respondError(c, &monitorError{http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required"})
		return ChannelMonitorV3Viewer{}, false
	}
	if a.Role == "admin" && !a.RestrictedAdmin {
		return ChannelMonitorV3Viewer{Admin: true}, true
	}
	v := ChannelMonitorV3Viewer{AllowedGroups: map[int64]bool{}, GroupRates: a.GroupRates}
	for _, id := range a.AllowedGroupIDs {
		v.AllowedGroups[id] = true
	}
	return v, true
}

func respond(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
}
func invalidRequest(c *gin.Context, message string) {
	respondError(c, badRequest("BAD_REQUEST", message))
}
func respondError(c *gin.Context, err error) {
	var known *monitorError
	if !errors.As(err, &known) {
		known = &monitorError{http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error"}
	}
	c.JSON(known.status, gin.H{"code": known.status, "reason": known.reason, "message": known.message})
}

// Status serves the status page; end (unix seconds) pages back to an older window.
func (h *ChannelMonitorV3Handler) Status(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var end *time.Time
	if raw := c.Query("end"); raw != "" {
		seconds, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || seconds <= 0 {
			invalidRequest(c, "invalid end")
			return
		}
		value := time.Unix(seconds, 0)
		end = &value
	}
	viewer, ok := viewer(c)
	if !ok {
		return
	}
	status, err := h.service.Status(c.Request.Context(), viewer, end)
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, status)
}

func (h *ChannelMonitorV3Handler) Incidents(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	viewer, ok := viewer(c)
	if !ok {
		return
	}
	result, err := h.service.Incidents(c.Request.Context(), viewer, page, pageSize)
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, result)
}

func (h *ChannelMonitorV3Handler) GetSettings(c *gin.Context) {
	settings, err := h.service.Settings(c.Request.Context())
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, settings)
}

func (h *ChannelMonitorV3Handler) UpdateConfig(c *gin.Context) {
	var input ChannelMonitorV3Config
	if err := c.ShouldBindJSON(&input); err != nil {
		invalidRequest(c, "invalid channel monitor v3 config")
		return
	}
	subject, ok := assertion.Get(c)
	if !ok || subject.UserID <= 0 {
		respondError(c, &monitorError{http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required"})
		return
	}
	updated, err := h.service.UpdateConfig(c.Request.Context(), input, subject.UserID)
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, updated)
}
func (h *ChannelMonitorV3Handler) CreateCategory(c *gin.Context) {
	var input ChannelMonitorV3CategoryInput
	if err := c.ShouldBindJSON(&input); err != nil {
		invalidRequest(c, "invalid category")
		return
	}
	category, err := h.service.CreateCategory(c.Request.Context(), input)
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, category)
}

func (h *ChannelMonitorV3Handler) UpdateCategory(c *gin.Context) {
	id, ok := channelMonitorV3ID(c)
	if !ok {
		return
	}
	var input ChannelMonitorV3CategoryInput
	if err := c.ShouldBindJSON(&input); err != nil {
		invalidRequest(c, "invalid category")
		return
	}
	category, err := h.service.UpdateCategory(c.Request.Context(), id, input)
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, category)
}

func (h *ChannelMonitorV3Handler) DeleteCategory(c *gin.Context) {
	id, ok := channelMonitorV3ID(c)
	if !ok {
		return
	}
	if err := h.service.DeleteCategory(c.Request.Context(), id); err != nil {
		respondError(c, err)
		return
	}
	respond(c, gin.H{"deleted": true})
}

func (h *ChannelMonitorV3Handler) CreateComponent(c *gin.Context) {
	var input ChannelMonitorV3ComponentInput
	if err := c.ShouldBindJSON(&input); err != nil {
		invalidRequest(c, "invalid component")
		return
	}
	component, err := h.service.CreateComponent(c.Request.Context(), input)
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, component)
}

func (h *ChannelMonitorV3Handler) UpdateComponent(c *gin.Context) {
	id, ok := channelMonitorV3ID(c)
	if !ok {
		return
	}
	var input ChannelMonitorV3ComponentInput
	if err := c.ShouldBindJSON(&input); err != nil {
		invalidRequest(c, "invalid component")
		return
	}
	component, err := h.service.UpdateComponent(c.Request.Context(), id, input)
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, component)
}

func (h *ChannelMonitorV3Handler) DeleteComponent(c *gin.Context) {
	id, ok := channelMonitorV3ID(c)
	if !ok {
		return
	}
	if err := h.service.DeleteComponent(c.Request.Context(), id); err != nil {
		respondError(c, err)
		return
	}
	respond(c, gin.H{"deleted": true})
}

func (h *ChannelMonitorV3Handler) Reorder(c *gin.Context) {
	var input struct {
		CategoryIDs  []int64 `json:"category_ids"`
		ComponentIDs []int64 `json:"component_ids"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		invalidRequest(c, "invalid order")
		return
	}
	if err := h.service.Reorder(c.Request.Context(), input.CategoryIDs, input.ComponentIDs); err != nil {
		respondError(c, err)
		return
	}
	respond(c, gin.H{"updated": true})
}

func channelMonitorV3ID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		invalidRequest(c, "invalid id")
		return 0, false
	}
	return id, true
}

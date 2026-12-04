package handler

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func monitorInternal(c *gin.Context) bool {
	c.Header("Cache-Control", "private, no-store")
	if _, ok := middleware.GetInternalCaller(c); !ok {
		middleware.AbortInternalOperationError(c, 401, "INTERNAL_AUTH_FAILED", "Internal authentication failed")
		return false
	}
	return true
}

func bindInternalMonitor(c *gin.Context, dst any) bool {
	return monitorInternal(c) && bindInternalOperation(c, dst, service.ExtMonitorV3BodyLimit-1, "Request body must be smaller than 512 KiB")
}

func (h *ChannelMonitorV3Handler) InternalProbeConfigSync(c *gin.Context) {
	var body struct {
		Revision      int64                                     `json:"revision"`
		UpdatedAt     time.Time                                 `json:"updated_at"`
		PublicEnabled *bool                                     `json:"public_enabled"`
		GroupProbe    *service.ChannelMonitorV3GroupProbeConfig `json:"group_probe"`
	}
	if !bindInternalMonitor(c, &body) {
		return
	}
	if body.PublicEnabled == nil || body.GroupProbe == nil {
		middleware.AbortInternalOperationError(c, 400, "INVALID_REQUEST", "public_enabled and group_probe are required")
		return
	}
	err := h.service.SyncExtProbeConfig(c.Request.Context(), service.ExtMonitorProbeConfig{
		Revision: body.Revision, UpdatedAt: body.UpdatedAt, PublicEnabled: *body.PublicEnabled, GroupProbe: *body.GroupProbe,
	})
	internalOperationResponse(c, gin.H{"revision": body.Revision}, err)
}

func (h *ChannelMonitorV3Handler) InternalWriteStatusSnapshot(c *gin.Context) {
	var body struct {
		service.ExtMonitorStatusSnapshot
		PublicEnabled *bool `json:"public_enabled"`
	}
	if !bindInternalMonitor(c, &body) {
		return
	}
	if body.PublicEnabled == nil {
		middleware.AbortInternalOperationError(c, 400, "INVALID_REQUEST", "public_enabled is required")
		return
	}
	req := body.ExtMonitorStatusSnapshot
	req.PublicEnabled = *body.PublicEnabled
	err := h.service.WriteExtStatusSnapshot(c.Request.Context(), req)
	internalOperationResponse(c, gin.H{"generated_at": req.GeneratedAt}, err)
}

func (h *ChannelMonitorV3Handler) InternalNotifyAlert(c *gin.Context) {
	var req service.ExtMonitorAlert
	if !bindInternalMonitor(c, &req) {
		return
	}
	receipt, err := h.service.NotifyExtAlert(c.Request.Context(), req)
	internalOperationResponse(c, receipt, err)
}

func (h *ChannelMonitorV3Handler) InternalSync(c *gin.Context) {
	if !monitorInternal(c) {
		return
	}
	q, ok := extMonitorSyncQuery(c.Request.URL.RawQuery)
	if !ok {
		middleware.AbortInternalOperationError(c, 400, "INVALID_REQUEST", "Invalid monitor sync query")
		return
	}
	settings, ok := h.settings.(*service.SettingService)
	if !ok || settings == nil {
		middleware.AbortInternalOperationError(c, 503, "MONITOR_SYNC_UNAVAILABLE", "Monitor runtime settings are unavailable")
		return
	}
	ctx := c.Request.Context()
	page, err := h.service.ExtSync(ctx, settings.GetChannelMonitorRuntime(ctx), q)
	if err != nil {
		internalOperationResponse(c, nil, err)
		return
	}
	raw, err := json.Marshal(page)
	if err != nil {
		internalOperationResponse(c, nil, err)
		return
	}
	if len(raw) >= service.ExtMonitorV3BodyLimit {
		middleware.AbortInternalOperationError(c, 413, "SYNC_ITEM_TOO_LARGE", "Sync response must be smaller than 512 KiB")
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

func extMonitorSyncQuery(raw string) (service.ExtMonitorSyncQuery, bool) {
	q := service.ExtMonitorSyncQuery{IncludeCache: true}
	params, err := url.ParseQuery(raw)
	if err != nil {
		return q, false
	}
	for name, values := range params {
		if len(values) != 1 || values[0] == "" {
			return q, false
		}
		value := values[0]
		switch name {
		case "watermark":
			var t time.Time
			t, err = time.Parse(time.RFC3339, value)
			if t.IsZero() {
				return q, false
			}
			q.Watermark = &t
		case "bucket_limit":
			q.BucketLimit, err = strconv.Atoi(value)
			if q.BucketLimit < 1 || q.BucketLimit > service.ExtMonitorV3MaxBuckets {
				return q, false
			}
		case "facts_cursor":
			q.FactsCursor = value
		case "probe_after_id":
			q.ProbeAfterID, err = strconv.ParseInt(value, 10, 64)
		case "group_after_id":
			q.GroupAfterID, err = strconv.ParseInt(value, 10, 64)
		case "include_cache":
			q.IncludeCache, err = strconv.ParseBool(value)
		default:
			return q, false
		}
		if err != nil {
			return q, false
		}
	}
	return q, q.ProbeAfterID >= 0 && q.GroupAfterID >= 0 && (q.FactsCursor == "" || q.Watermark != nil)
}

package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"
)

const (
	mediaActivityMaxRangeDays      = 30
	mediaActivityAdminDefaultRange = 24 * time.Hour
	mediaActivityUserDefaultRange  = 7 * 24 * time.Hour
	mediaActivityStatsCacheTTL     = 30 * time.Second
	mediaActivityAdminMaxConc      = 4
	mediaActivityQueryTimeout      = 2500 * time.Millisecond
)

type cachedMediaActivityStats struct {
	stats     *service.MediaActivityStats
	expiresAt time.Time
}

// MediaActivityHandler exposes high-efficiency, bounded-cost observability APIs
// for CLI & Studio media operations on both admin and user panels.
type MediaActivityHandler struct {
	runtimeProbe func(context.Context, string) *service.DigitalHumanColabLiveStatus
	repo         service.MediaActivityRepository
	adminSem     chan struct{}
	statsSF      singleflight.Group
	statsMu      sync.RWMutex
	statsCache   map[string]cachedMediaActivityStats
}

// SetDigitalHumanRuntimeProbe is called once during router assembly.
func (h *MediaActivityHandler) SetDigitalHumanRuntimeProbe(fn func(context.Context, string) *service.DigitalHumanColabLiveStatus) {
	h.runtimeProbe = fn
}

func NewMediaActivityHandler(repo service.MediaActivityRepository) *MediaActivityHandler {
	return &MediaActivityHandler{
		repo:       repo,
		adminSem:   make(chan struct{}, mediaActivityAdminMaxConc),
		statsCache: make(map[string]cachedMediaActivityStats),
	}
}

func (h *MediaActivityHandler) acquireAdminSlot(ctx context.Context) (func(), bool) {
	select {
	case h.adminSem <- struct{}{}:
		return func() { <-h.adminSem }, true
	case <-ctx.Done():
		return nil, false
	default:
		return nil, false
	}
}

func parseMediaActivityTimeRange(c *gin.Context, defaultSpan time.Duration) (time.Time, time.Time, bool) {
	now := time.Now().UTC()
	end := now
	if rawEnd := strings.TrimSpace(c.Query("end")); rawEnd != "" {
		t, err := parseFlexibleTimestamp(rawEnd, true)
		if err != nil {
			response.BadRequest(c, "Invalid end timestamp")
			return time.Time{}, time.Time{}, false
		}
		end = t
	}
	start := end.Add(-defaultSpan)
	if rawStart := strings.TrimSpace(c.Query("start")); rawStart != "" {
		t, err := parseFlexibleTimestamp(rawStart, false)
		if err != nil {
			response.BadRequest(c, "Invalid start timestamp")
			return time.Time{}, time.Time{}, false
		}
		start = t
	}
	if end.Before(start) {
		response.BadRequest(c, "end must be after start")
		return time.Time{}, time.Time{}, false
	}
	maxSpan := time.Duration(mediaActivityMaxRangeDays) * 24 * time.Hour
	if end.Sub(start) > maxSpan+time.Hour {
		response.BadRequest(c, "Time range cannot exceed 30 days")
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}

func parseFlexibleTimestamp(raw string, endOfDay bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), nil
	}
	if d, err := time.Parse("2006-01-02", raw); err == nil {
		if endOfDay {
			return d.Add(24*time.Hour - time.Nanosecond).UTC(), nil
		}
		return d.UTC(), nil
	}
	return time.Time{}, errors.New("invalid timestamp")
}

func parseCommonMediaActivityFilters(c *gin.Context, adminView bool, defaultSpan time.Duration, maxLimit int) (service.MediaActivityListFilter, bool) {
	start, end, ok := parseMediaActivityTimeRange(c, defaultSpan)
	if !ok {
		return service.MediaActivityListFilter{}, false
	}
	filter := service.MediaActivityListFilter{
		StartTime: start,
		EndTime:   end,
		AdminView: adminView,
		Limit:     30,
	}

	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n <= 0 {
			response.BadRequest(c, "Invalid limit")
			return filter, false
		}
		if n > maxLimit {
			n = maxLimit
		}
		filter.Limit = n
	}

	if rawSrc := strings.TrimSpace(c.Query("source")); rawSrc != "" {
		v, valid := service.ParseMediaActivitySource(rawSrc)
		if !valid {
			response.BadRequest(c, "Invalid source filter")
			return filter, false
		}
		filter.Source = &v
	}

	if rawOp := strings.TrimSpace(c.Query("operation")); rawOp != "" {
		v, valid := service.ParseMediaActivityOp(rawOp)
		if !valid {
			response.BadRequest(c, "Invalid operation filter")
			return filter, false
		}
		filter.Operation = &v
	}

	if rawScope := strings.ToLower(strings.TrimSpace(c.Query("wallet_scope"))); rawScope != "" && rawScope != "all" {
		if rawScope != "personal" && rawScope != "team" {
			response.BadRequest(c, "Invalid wallet_scope filter")
			return filter, false
		}
		filter.WalletScope = rawScope
	}

	if rawFailOnly := strings.TrimSpace(c.Query("failures_only")); rawFailOnly == "true" || rawFailOnly == "1" {
		filter.FailuresOnly = true
	} else if rawSt := strings.TrimSpace(c.Query("status")); rawSt != "" {
		if strings.EqualFold(rawSt, "failures") {
			filter.FailuresOnly = true
		} else {
			v, valid := service.ParseMediaActivityStatus(rawSt)
			if !valid {
				response.BadRequest(c, "Invalid status filter")
				return filter, false
			}
			filter.Status = &v
		}
	}

	if code := strings.TrimSpace(c.Query("error_code")); code != "" {
		if len(code) > 48 {
			code = code[:48]
		}
		filter.ErrorCode = code
	}

	if rid := strings.TrimSpace(c.Query("resource_id")); rid != "" {
		if len(rid) > 128 {
			rid = rid[:128]
		}
		filter.ResourceID = rid
	}

	if adminView {
		if rawUID := strings.TrimSpace(c.Query("user_id")); rawUID != "" {
			uid, err := strconv.ParseInt(rawUID, 10, 64)
			if err != nil || uid <= 0 {
				response.BadRequest(c, "Invalid user_id")
				return filter, false
			}
			filter.UserID = &uid
		}
		if rawTID := strings.TrimSpace(c.Query("team_id")); rawTID != "" {
			tid, err := strconv.ParseInt(rawTID, 10, 64)
			if err != nil || tid <= 0 {
				response.BadRequest(c, "Invalid team_id")
				return filter, false
			}
			filter.TeamID = &tid
		}
		if gid := strings.TrimSpace(c.Query("grant_id")); gid != "" {
			if len(gid) > 43 {
				gid = gid[:43]
			}
			filter.GrantID = gid
		}
	}

	if rawCursor := strings.TrimSpace(c.Query("cursor")); rawCursor != "" {
		cur, err := service.DecodeMediaActivityCursor(rawCursor)
		if err != nil {
			response.BadRequest(c, "Invalid cursor")
			return filter, false
		}
		filter.Cursor = cur
	}

	return filter, true
}

func (h *MediaActivityHandler) AdminList(c *gin.Context) {
	if h == nil || h.repo == nil {
		response.Success(c, service.MediaActivityListResult{Items: []service.MediaActivityEntry{}})
		return
	}
	release, ok := h.acquireAdminSlot(c.Request.Context())
	if !ok {
		response.ErrorWithDetails(c, http.StatusServiceUnavailable, "活动查询并发繁忙，请稍后重试", "MEDIA_ACTIVITY_BUSY", nil)
		return
	}
	defer release()

	filter, valid := parseCommonMediaActivityFilters(c, true, mediaActivityAdminDefaultRange, 100)
	if !valid {
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), mediaActivityQueryTimeout)
	defer cancel()
	res, err := h.repo.List(ctx, filter)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			response.ErrorWithDetails(c, http.StatusGatewayTimeout, "查询超时，请缩小时间范围后重试", "MEDIA_ACTIVITY_TIMEOUT", nil)
			return
		}
		response.InternalError(c, "Failed to list media activities")
		return
	}
	response.Success(c, res)
}

func (h *MediaActivityHandler) AdminStats(c *gin.Context) {
	if h == nil || h.repo == nil {
		response.Success(c, service.MediaActivityStats{ByOperation: []service.MediaActivityOpBreakdown{}, TopErrorCodes: []service.MediaActivityErrorBucket{}})
		return
	}
	filter, valid := parseCommonMediaActivityFilters(c, true, mediaActivityAdminDefaultRange, 100)
	if !valid {
		return
	}
	stats := h.loadStatsCached(c.Request.Context(), filter, true)
	response.Success(c, stats)
}

func (h *MediaActivityHandler) AdminDetail(c *gin.Context) {
	if h == nil || h.repo == nil {
		response.NotFound(c, "Activity not found")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid activity id")
		return
	}
	var createdAt time.Time
	if rawCreated := strings.TrimSpace(c.Query("created_at")); rawCreated != "" {
		t, err := parseFlexibleTimestamp(rawCreated, false)
		if err != nil {
			response.BadRequest(c, "Invalid created_at")
			return
		}
		createdAt = t
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), mediaActivityQueryTimeout)
	defer cancel()
	detail, err := h.repo.GetDetail(ctx, createdAt, id, nil, true)
	if errors.Is(err, sql.ErrNoRows) {
		response.NotFound(c, "Activity not found")
		return
	}
	if err != nil {
		response.InternalError(c, "Failed to get media activity detail")
		return
	}
	if detail != nil {
		h.probeDigitalHuman(ctx, detail.DigitalHumanDispatch)
	}
	response.Success(c, detail)
}

func (h *MediaActivityHandler) probeDigitalHuman(ctx context.Context, d *service.MediaActivityDigitalHumanDispatch) {
	if h.runtimeProbe == nil || d == nil || !d.InProgress() || d.GPUConfirmed || d.DispatchStage == "archiving" {
		return
	}
	if d.ActiveProvider != "colab_l4" && d.ActiveProvider != "colab_big" {
		return
	}
	id := d.ActiveRequestID()
	if id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if live := h.runtimeProbe(ctx, id); live != nil {
		d.ApplyLiveStatus(live, time.Now().UTC())
	}
}

func (h *MediaActivityHandler) UserList(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	if h == nil || h.repo == nil {
		response.Success(c, service.MediaActivityListResult{Items: []service.MediaActivityEntry{}})
		return
	}
	filter, valid := parseCommonMediaActivityFilters(c, false, mediaActivityUserDefaultRange, 50)
	if !valid {
		return
	}
	uid := subject.UserID
	filter.UserID = &uid

	ctx, cancel := context.WithTimeout(c.Request.Context(), mediaActivityQueryTimeout)
	defer cancel()
	res, err := h.repo.List(ctx, filter)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			response.ErrorWithDetails(c, http.StatusGatewayTimeout, "查询超时，请缩小时间范围后重试", "MEDIA_ACTIVITY_TIMEOUT", nil)
			return
		}
		response.InternalError(c, "Failed to list user media activities")
		return
	}
	if res != nil && len(res.Items) > 0 {
		sanitized := make([]service.MediaActivityEntry, len(res.Items))
		for i, it := range res.Items {
			if it.UserErrorHint == "" && (it.ErrorCode != "" || it.HTTPStatus >= 400) {
				it.UserErrorHint = service.UserSafeMediaActivityError(it.ErrorCode, it.HTTPStatus)
			}
			if it.WalletScope == "" {
				if it.TeamID != nil && *it.TeamID > 0 {
					it.WalletScope = "team"
				} else {
					it.WalletScope = "personal"
				}
			}
			it.ErrorDetail = ""
			it.ErrorCode = ""
			it.HTTPStatus = 0
			it.OperationID = ""
			it.GrantID = ""
			it.TeamID = nil
			it.UserEmail = ""
			it.Username = ""
			it.DigitalHumanDispatch = nil
			sanitized[i] = it
		}
		res = &service.MediaActivityListResult{
			Items:      sanitized,
			NextCursor: res.NextCursor,
			HasMore:    res.HasMore,
		}
	}
	response.Success(c, res)
}

func (h *MediaActivityHandler) UserStats(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	if h == nil || h.repo == nil {
		response.Success(c, service.MediaActivityStats{ByOperation: []service.MediaActivityOpBreakdown{}, TopErrorCodes: []service.MediaActivityErrorBucket{}})
		return
	}
	filter, valid := parseCommonMediaActivityFilters(c, false, mediaActivityUserDefaultRange, 50)
	if !valid {
		return
	}
	uid := subject.UserID
	filter.UserID = &uid
	stats := h.loadStatsCached(c.Request.Context(), filter, false)
	if stats != nil {
		sanitized := *stats
		sanitized.TopErrorCodes = []service.MediaActivityErrorBucket{}
		stats = &sanitized
	}
	response.Success(c, stats)
}

func (h *MediaActivityHandler) statsCacheKey(filter service.MediaActivityListFilter) string {
	keyObj := struct {
		Admin        bool   `json:"a"`
		Start        int64  `json:"s"`
		End          int64  `json:"e"`
		UserID       *int64 `json:"u,omitempty"`
		TeamID       *int64 `json:"t,omitempty"`
		WalletScope  string `json:"ws,omitempty"`
		Source       *int16 `json:"src,omitempty"`
		Operation    *int16 `json:"op,omitempty"`
		Status       *int16 `json:"st,omitempty"`
		FailuresOnly bool   `json:"fo,omitempty"`
		ErrorCode    string `json:"ec,omitempty"`
		GrantID      string `json:"g,omitempty"`
		ResourceID   string `json:"r,omitempty"`
	}{
		Admin:        filter.AdminView,
		Start:        filter.StartTime.UTC().Truncate(time.Minute).Unix(),
		End:          filter.EndTime.UTC().Truncate(time.Minute).Unix(),
		UserID:       filter.UserID,
		TeamID:       filter.TeamID,
		WalletScope:  filter.WalletScope,
		Source:       filter.Source,
		Operation:    filter.Operation,
		Status:       filter.Status,
		FailuresOnly: filter.FailuresOnly,
		ErrorCode:    filter.ErrorCode,
		GrantID:      filter.GrantID,
		ResourceID:   filter.ResourceID,
	}
	b, _ := json.Marshal(keyObj)
	return string(b)
}

func (h *MediaActivityHandler) loadStatsCached(ctx context.Context, filter service.MediaActivityListFilter, requireAdminSlot bool) *service.MediaActivityStats {
	key := h.statsCacheKey(filter)
	now := time.Now()

	h.statsMu.RLock()
	if entry, ok := h.statsCache[key]; ok && now.Before(entry.expiresAt) {
		h.statsMu.RUnlock()
		return entry.stats
	}
	h.statsMu.RUnlock()

	val, err, _ := h.statsSF.Do(key, func() (any, error) {
		if requireAdminSlot {
			release, ok := h.acquireAdminSlot(ctx)
			if !ok {
				return &service.MediaActivityStats{
					ByOperation:   []service.MediaActivityOpBreakdown{},
					TopErrorCodes: []service.MediaActivityErrorBucket{},
					Degraded:      true,
				}, nil
			}
			defer release()
		}
		qctx, cancel := context.WithTimeout(ctx, mediaActivityQueryTimeout)
		defer cancel()
		stats, err := h.repo.Stats(qctx, filter)
		if err != nil {
			// Graceful degradation: stats failure never breaks the list view.
			return &service.MediaActivityStats{
				ByOperation:   []service.MediaActivityOpBreakdown{},
				TopErrorCodes: []service.MediaActivityErrorBucket{},
				Degraded:      true,
			}, nil
		}
		h.statsMu.Lock()
		// Bound in-memory cache size to avoid unbounded growth.
		if len(h.statsCache) > 512 {
			for k, v := range h.statsCache {
				if now.After(v.expiresAt) {
					delete(h.statsCache, k)
				}
			}
			if len(h.statsCache) > 512 {
				h.statsCache = make(map[string]cachedMediaActivityStats)
			}
		}
		h.statsCache[key] = cachedMediaActivityStats{
			stats:     stats,
			expiresAt: time.Now().Add(mediaActivityStatsCacheTTL),
		}
		h.statsMu.Unlock()
		return stats, nil
	})
	if err != nil || val == nil {
		return &service.MediaActivityStats{
			ByOperation:   []service.MediaActivityOpBreakdown{},
			TopErrorCodes: []service.MediaActivityErrorBucket{},
			Degraded:      true,
		}
	}
	stats, ok := val.(*service.MediaActivityStats)
	if !ok || stats == nil {
		return &service.MediaActivityStats{
			ByOperation:   []service.MediaActivityOpBreakdown{},
			TopErrorCodes: []service.MediaActivityErrorBucket{},
			Degraded:      true,
		}
	}
	return stats
}

package admin

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/servertiming"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func generalSettingsResponse(s *service.SystemSettings) gin.H {
	return gin.H{
		service.SettingKeySiteName:             s.SiteName,
		service.SettingKeySiteSubtitle:         s.SiteSubtitle,
		service.SettingKeySiteLogo:             s.SiteLogo,
		service.SettingKeyAPIBaseURL:           s.APIBaseURL,
		service.SettingKeyCCSwitchCodexModel:   s.CCSwitchCodexModel,
		service.SettingKeyContactInfo:          s.ContactInfo,
		service.SettingKeyDocURL:               s.DocURL,
		service.SettingKeyHomeContent:          s.HomeContent,
		service.SettingKeyCompactHomeEnabled:   s.CompactHomeEnabled,
		service.SettingKeyBackendModeEnabled:   s.BackendModeEnabled,
		service.SettingKeyHideCcsImportButton:  s.HideCcsImportButton,
		service.SettingKeyTableDefaultPageSize: s.TableDefaultPageSize,
		service.SettingKeyTablePageSizeOptions: s.TablePageSizeOptions,
		service.SettingKeyCustomMenuItems:      dto.ParseCustomMenuItems(s.CustomMenuItems),
		service.SettingKeyCustomEndpoints:      dto.ParseCustomEndpoints(s.CustomEndpoints),
	}
}

func (h *SettingHandler) GetGeneralSettings(c *gin.Context) {
	ctx := c.Request.Context()
	servertiming.HandlerEntered(ctx)
	c.Header("Cache-Control", "no-store")
	end := servertiming.Observe(ctx, "stage_general_keys")
	s, err := h.settingService.GetGeneralSettings(ctx)
	end()
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, generalSettingsResponse(s))
}

func (h *SettingHandler) UpdateGeneralSettings(c *gin.Context) {
	ctx := c.Request.Context()
	servertiming.HandlerEntered(ctx)
	c.Header("Cache-Control", "no-store")
	var fields map[string]json.RawMessage
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20))
	if dec.Decode(&fields) != nil || len(fields) == 0 || dec.Decode(new(any)) != io.EOF {
		response.BadRequest(c, "Expected a nonempty general settings object")
		return
	}
	updates := make(map[string]string, len(fields))
	for k, raw := range fields {
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			response.BadRequest(c, "A general setting cannot be null")
			return
		}
		switch k {
		case service.SettingKeySiteName, service.SettingKeySiteSubtitle, service.SettingKeySiteLogo, service.SettingKeyAPIBaseURL,
			service.SettingKeyCCSwitchCodexModel, service.SettingKeyContactInfo, service.SettingKeyDocURL, service.SettingKeyHomeContent:
			var v string
			if json.Unmarshal(raw, &v) != nil {
				response.BadRequest(c, "Expected a string")
				return
			}
			updates[k] = v
		case service.SettingKeyCompactHomeEnabled, service.SettingKeyBackendModeEnabled, service.SettingKeyHideCcsImportButton:
			var v bool
			if json.Unmarshal(raw, &v) != nil {
				response.BadRequest(c, "Expected a boolean")
				return
			}
			updates[k] = strconv.FormatBool(v)
		case service.SettingKeyTableDefaultPageSize:
			var v int
			if json.Unmarshal(raw, &v) != nil || v < 5 || v > 1000 {
				response.BadRequest(c, "Invalid table page size")
				return
			}
			updates[k] = strconv.Itoa(v)
		case service.SettingKeyTablePageSizeOptions:
			var v []int
			if json.Unmarshal(raw, &v) != nil || len(v) == 0 || slices.ContainsFunc(v, func(i int) bool { return i < 5 || i > 1000 }) {
				response.BadRequest(c, "Invalid table page size options")
				return
			}
			slices.Sort(v)
			encoded, _ := json.Marshal(slices.Compact(v))
			updates[k] = string(encoded)
		case service.SettingKeyCustomMenuItems:
			var items []dto.CustomMenuItem
			if json.Unmarshal(raw, &items) != nil {
				response.BadRequest(c, "Invalid custom menu items")
				return
			}
			v, ok := encodeCustomMenuItems(c, items)
			if !ok {
				return
			}
			updates[k] = v
		case service.SettingKeyCustomEndpoints:
			var items []dto.CustomEndpoint
			if json.Unmarshal(raw, &items) != nil {
				response.BadRequest(c, "Invalid custom endpoints")
				return
			}
			v, ok := encodeCustomEndpoints(c, items)
			if !ok {
				return
			}
			updates[k] = v
		default:
			response.BadRequest(c, "Unknown general setting")
			return
		}
	}
	end := servertiming.Observe(ctx, "stage_general_write")
	s, err := h.settingService.SaveGeneralSettings(ctx, updates)
	end()
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	role, _ := middleware.GetUserRoleFromContext(c)
	slog.Info("general settings saved", "audit", true, "user_id", subject.UserID, "role", role, "written_keys", slices.Sorted(maps.Keys(updates)))
	values := generalSettingsResponse(s)
	for k := range values {
		if _, ok := updates[k]; !ok {
			delete(values, k)
		}
	}
	response.Success(c, values)
}

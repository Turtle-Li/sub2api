package admin

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/servertiming"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetPurchaseEntries(c *gin.Context) {
	servertiming.HandlerEntered(c.Request.Context())
	c.Header("Cache-Control", "no-store")
	if h.paymentConfigService == nil {
		response.InternalError(c, "Payment settings unavailable")
		return
	}
	end := servertiming.Observe(c.Request.Context(), "stage_entry_read")
	entries, err := h.paymentConfigService.PurchaseEntries(c.Request.Context())
	end()
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, entries)
}

// This resource cannot modify checkout, payment providers, step-up, or other settings.
func (h *SettingHandler) UpdatePurchaseEntries(c *gin.Context) {
	servertiming.HandlerEntered(c.Request.Context())
	var entries map[string]*bool
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1024))
	if dec.Decode(&entries) != nil || len(entries) == 0 || dec.Decode(new(any)) != io.EOF {
		response.BadRequest(c, "Expected purchase entry boolean fields")
		return
	}
	var req service.UpdatePaymentConfigRequest
	keys := make([]string, 0, 2)
	for key, value := range entries {
		if value == nil {
			response.BadRequest(c, "Entry flags cannot be null")
			return
		}
		switch key {
		case service.SettingPaymentEntryEnabled:
			req.EntryEnabled = value
		case service.SettingShopEntryEnabled:
			req.ShopEntryEnabled = value
		default:
			response.BadRequest(c, "Unknown purchase entry flag")
			return
		}
		keys = append(keys, key)
	}
	if h.paymentConfigService == nil {
		response.InternalError(c, "Payment settings unavailable")
		return
	}
	end := servertiming.Observe(c.Request.Context(), "stage_entry_write")
	err := h.paymentConfigService.UpdatePaymentConfig(c.Request.Context(), req)
	end()
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	h.settingService.NotifyPublicDisplayChange()
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	role, _ := middleware.GetUserRoleFromContext(c)
	slog.Info("purchase entry settings saved", "audit", true, "user_id", subject.UserID, "role", role, "written_keys", keys)
	response.Success(c, entries)
}

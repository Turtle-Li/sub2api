package handler

import (
	"errors"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *CLIOAuthHandler) AdminAudioWallet(gw *OpenAIGatewayHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		if adminaccess.FromContext(ctx) != nil {
			response.Forbidden(c, "Full administrator required")
			return
		}
		store, ok := h.oauth.PaidStore().(service.AudioVoiceSlotReader)
		if !ok || gw == nil || h.settings == nil {
			response.ErrorFrom(c, service.ErrAudioWalletUnavailable)
			return
		}
		w, err := h.settings.AudioStudioWalletConfig(ctx)
		if response.ErrorFrom(c, err) {
			return
		}
		var pool []*service.Account
		if c.Request.Method == http.MethodPut {
			var req struct {
				Expected, Config *service.AudioStudioWalletConfig
			}
			if c.ShouldBindJSON(&req) != nil || req.Expected == nil || req.Config == nil {
				response.BadRequest(c, "Expected config and expected snapshots")
				return
			}
			if len(req.Config.AccountIDs) > 32 {
				response.ErrorFrom(c, service.ErrAudioWalletConfig)
				return
			}
			if req.Config.GroupID > 0 {
				_, pool, err = gw.gatewayService.AudioWalletPool(ctx, gw.apiKeyService, *req.Config)
				if response.ErrorFrom(c, err) {
					return
				}
			}
			w, err = h.settings.SetAudioStudioWalletConfig(ctx, *req.Expected, *req.Config)
			if response.ErrorFrom(c, err) {
				return
			}
		} else if w.GroupID > 0 {
			_, pool, err = gw.gatewayService.AudioWalletPool(ctx, gw.apiKeyService, w)
			// A stale explicit pool must not hide its previously reported counts.
			if len(w.AccountIDs) > 0 && (errors.Is(err, service.ErrAudioWalletConfig) || errors.Is(err, service.ErrGroupNotFound)) {
				pool, err = nil, nil
			}
			if response.ErrorFrom(c, err) {
				return
			}
		}
		poolIDs := make([]int64, 0, len(pool))
		for _, a := range pool {
			poolIDs = append(poolIDs, a.ID)
		}
		legacyIDs := w.AccountIDs
		if len(legacyIDs) == 0 {
			legacyIDs = poolIDs
		}
		slots, counts, err := store.AudioVoiceSlots(ctx, poolIDs, legacyIDs)
		if response.ErrorFrom(c, err) {
			return
		}
		summary := service.SummarizeAudioVoiceSlots(slots, w.AccountVoiceSoftLimit)
		response.Success(c, gin.H{"config": w, "account_voice_counts": counts, "account_slots": slots, "summary": summary})
	}
}

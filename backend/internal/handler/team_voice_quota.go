package handler

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *TeamWorkspaceHandler) GetTeamVoices(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.TeamVoiceQuotaStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	view, err := store.GetTeamVoiceWorkspace(c.Request.Context(), team, actor)
	teamResult(c, view, err, false)
}

func (h *TeamWorkspaceHandler) CreateTeamVoiceQuotaRequest(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamVoiceQuotaRequestCreate](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.TeamVoiceQuotaStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	rec, err := store.CreateTeamVoiceQuotaRequest(c.Request.Context(), team, actor, in)
	teamResult(c, rec, err, true)
}

func (h *TeamWorkspaceHandler) ReviewTeamVoiceQuotaRequest(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	reqID, ok := teamParam(c, "request_id")
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamVoiceQuotaRequestReview](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.TeamVoiceQuotaStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	rec, err := store.ReviewTeamVoiceQuotaRequest(c.Request.Context(), team, actor, reqID, in)
	teamResult(c, rec, err, false)
}

func (h *TeamWorkspaceHandler) RevokeTeamVoiceQuotaRequest(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	reqID, ok := teamParam(c, "request_id")
	if !ok {
		return
	}
	var payload struct {
		ReviewNote string `json:"review_note,omitempty"`
	}
	if c.Request.ContentLength > 0 {
		var okBody bool
		payload, okBody = teamBody[struct {
			ReviewNote string `json:"review_note,omitempty"`
		}](c)
		if !okBody {
			return
		}
	}
	store, ok := h.repo.(service.TeamVoiceQuotaStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	rec, err := store.RevokeTeamVoiceQuotaRequest(c.Request.Context(), team, actor, reqID, payload.ReviewNote)
	teamResult(c, rec, err, false)
}

func (h *TeamWorkspaceHandler) CreateTeamVoiceCapacityRequest(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamVoiceCapacityRequestCreate](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.TeamVoiceCapacityRequestStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	rec, err := store.CreateTeamVoiceCapacityRequest(c.Request.Context(), team, actor, in)
	teamResult(c, rec, err, true)
}

func (h *TeamWorkspaceHandler) CancelTeamVoiceCapacityRequest(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	reqID, ok := teamParam(c, "request_id")
	if !ok {
		return
	}
	store, ok := h.repo.(service.TeamVoiceCapacityRequestStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	rec, err := store.CancelTeamVoiceCapacityRequest(c.Request.Context(), team, actor, reqID)
	teamResult(c, rec, err, false)
}

func (h *TeamWorkspaceHandler) AdminListTeamVoiceCapacityRequests(c *gin.Context) {
	if _, ok := teamActor(c); !ok {
		return
	}
	store, ok := h.repo.(service.TeamVoiceCapacityRequestStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	status := strings.TrimSpace(c.Query("status"))
	items, err := store.ListAdminTeamVoiceCapacityRequests(c.Request.Context(), status, 100)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

func (h *TeamWorkspaceHandler) AdminReviewTeamVoiceCapacityRequest(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	reqID, ok := teamParam(c, "request_id")
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamVoiceCapacityRequestReview](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.TeamVoiceCapacityRequestStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	rec, err := store.ReviewAdminTeamVoiceCapacityRequest(c.Request.Context(), actor, reqID, in)
	teamResult(c, rec, err, false)
}

// DeleteTeamVoice deletes a team-owned shared voice after deleting it on the upstream provider
// so the provider's fixed voice slot limit (e.g., 1,000 per DashScope account) is freed.
func (h *TeamWorkspaceHandler) DeleteTeamVoice(gw *OpenAIGatewayHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		store, ok := h.repo.(service.TeamVoiceQuotaStore)
		if !ok {
			response.ErrorFrom(c, service.ErrTeamDisabled)
			return
		}
		ctx := c.Request.Context()
		voiceID := strings.TrimSpace(c.Param("voice_id"))
		voice, err := store.GetTeamVoiceForAdminAction(ctx, team, actor, voiceID)
		if err != nil {
			if errors.Is(err, service.ErrCustomVoiceNotFound) {
				response.NotFound(c, "团队声纹不存在")
				return
			}
			response.ErrorFrom(c, err)
			return
		}
		if voice.Status != "ready" {
			response.Error(c, http.StatusConflict, "仅已就绪（ready）的团队声纹允许直接删除；对账中请等待结算完成，待清理请使用重试清理接口")
			return
		}

		upstreamErased, eraseErr := eraseTeamVoiceUpstream(ctx, gw, voice, false)
		if eraseErr != nil {
			response.ErrorFrom(c, service.ErrTeamVoiceUpstreamDeleteFailed.WithCause(eraseErr))
			return
		}
		if err := store.FinalizeTeamVoiceDeletion(ctx, team, actor, voice.PublicID, "ready", upstreamErased); err != nil {
			response.ErrorFrom(c, err)
			return
		}
		status := "disabled_locally"
		if upstreamErased {
			status = "deleted"
		}
		response.Success(c, gin.H{
			"id":              voice.PublicID,
			"voice_id":        voice.PublicID,
			"deleted":         true,
			"upstream_erased": upstreamErased,
			"status":          status,
		})
	}
}

// RetryTeamVoiceUpstreamDelete retries upstream deletion for a team voice currently stuck in disabled_locally.
func (h *TeamWorkspaceHandler) RetryTeamVoiceUpstreamDelete(gw *OpenAIGatewayHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		store, ok := h.repo.(service.TeamVoiceQuotaStore)
		if !ok {
			response.ErrorFrom(c, service.ErrTeamDisabled)
			return
		}
		ctx := c.Request.Context()
		voiceID := strings.TrimSpace(c.Param("voice_id"))
		voice, err := store.GetTeamVoiceForAdminAction(ctx, team, actor, voiceID)
		if err != nil {
			if errors.Is(err, service.ErrCustomVoiceNotFound) {
				response.NotFound(c, "团队声纹不存在")
				return
			}
			response.ErrorFrom(c, err)
			return
		}
		if voice.Status != "disabled_locally" || strings.TrimSpace(voice.UpstreamVoiceID) == "" {
			response.Error(c, http.StatusConflict, "仅已本地停用且存在上游声纹 ID 的记录允许执行重试上游清理")
			return
		}
		upstreamErased, eraseErr := eraseTeamVoiceUpstream(ctx, gw, voice, true)
		if eraseErr != nil || !upstreamErased {
			response.ErrorFrom(c, service.ErrTeamVoiceUpstreamDeleteFailed.WithCause(eraseErr))
			return
		}
		if err := store.FinalizeTeamVoiceDeletion(ctx, team, actor, voice.PublicID, "disabled_locally", true); err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, gin.H{
			"id":              voice.PublicID,
			"voice_id":        voice.PublicID,
			"deleted":         true,
			"upstream_erased": true,
			"status":          "deleted",
		})
	}
}

// eraseTeamVoiceUpstream always attempts to delete the voice on the bound upstream account
// (even if the account is currently paused/unschedulable, as long as credentials still exist).
// Missing accounts or unsupported providers NEVER claim upstream erasure.
// When strict=true or the bound account is schedulable, an upstream delete failure returns an error
// instead of silently abandoning the upstream slot; when strict=false and the account is disabled/paused,
// it falls back to disabled_locally so VoiceUpstreamReaper continues retrying in the background.
func eraseTeamVoiceUpstream(ctx context.Context, gw *OpenAIGatewayHandler, voice *service.TeamVoiceAsset, strict bool) (bool, error) {
	if voice == nil || strings.TrimSpace(voice.UpstreamVoiceID) == "" {
		return true, nil
	}
	if voice.AccountID <= 0 {
		if strict {
			return false, service.ErrVoiceCleanupAccountMissing
		}
		return false, nil
	}
	if gw == nil || gw.gatewayService == nil {
		return false, errors.New("upstream voice gateway unavailable")
	}
	acc, err := gw.gatewayService.GetAccountByID(ctx, voice.AccountID)
	if err != nil {
		if errors.Is(err, service.ErrAccountNotFound) {
			if strict {
				return false, service.ErrVoiceCleanupAccountMissing
			}
			// Account record missing locally; keep disabled_locally so slot accounting and alerts remain visible.
			return false, nil
		}
		return false, err
	}
	if acc == nil {
		if strict {
			return false, service.ErrVoiceCleanupAccountMissing
		}
		return false, nil
	}
	var upstreamErr error
	switch voice.Provider {
	case service.CustomVoiceProviderDashScope:
		upstreamErr = gw.gatewayService.DeleteDashScopeVoice(ctx, acc, voice.UpstreamVoiceID)
	case service.CustomVoiceProviderGrok:
		upstreamErr = gw.gatewayService.DeleteGrokCustomVoice(ctx, acc, voice.UpstreamVoiceID)
	default:
		return false, service.ErrVoiceCleanupUnsupportedProvider
	}
	if upstreamErr == nil {
		return true, nil
	}
	if strict || acc.IsSchedulable() {
		return false, upstreamErr
	}
	// Account is currently paused/disabled; disable locally immediately and let VoiceUpstreamReaper retry.
	return false, nil
}

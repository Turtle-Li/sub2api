package handler

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *CLIOAuthHandler) CLIBGM(audio *AudioStudioHandler, quote bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		op, ok := h.audioOperation(c, "bgm:generate", quote)
		if !ok {
			return
		}
		if audio.requireUser(c) == 0 {
			return
		}
		r, board, ok := audio.parseBGMRequest(c, op.user.ID)
		if !ok {
			return
		}
		// Client request_id is never the CLI funding boundary. The grant-scoped
		// Idempotency-Key identifies this operation and is checked before dispatch.
		r.RequestID = ""
		if op.quote {
			q, err := audio.audioService.QuoteBGM(c.Request.Context(), op.user.ID, r.generationRequest())
			if err != nil {
				audioStudioErr(c, err)
				return
			}
			eval, qErr := evaluateCLIQuoteFunding(c.Request.Context(), op.store, op.user.ID, math.Max(q.EstimatedCost, 1e-8), false, q.Model)
			if qErr != nil {
				op.reject(c, qErr)
				return
			}
			billingPayload := buildCLIQuoteBillingPayload(eval, "permanent_balance_only")
			resp := gin.H{
				"model":                 q.Model,
				"provider":              q.Provider,
				"mode":                  q.Mode,
				"spare_pool_hit":        q.SparePoolHit,
				"takes_count":           q.TakesCount,
				"estimated_cost":        q.EstimatedCost,
				"pool_miss_cost":        q.PoolMissCost,
				"currency":              q.Currency,
				"balance_scope":         "personal",
				"can_fund":              eval.Sufficient,
				"funding_source":        q.FundingSource,
				"bonus_balance_allowed": q.BonusBalanceAllowed,
				"dry_run":               true,
				"billing":               billingPayload,
			}
			if q.PresetTag != "" {
				resp["preset_tag"] = q.PresetTag
			}
			if billingPayload["payer"] == "team" {
				resp["personal_balance"] = q.UserBalance
			} else {
				resp["user_balance"] = q.UserBalance
			}
			response.Success(c, resp)
			return
		}
		op.audioService = audio.audioService
		body, _ := json.Marshal(r)
		if !op.claim(c, cliHash(body), "") {
			return
		}
		q, qErr := audio.audioService.QuoteBGM(c.Request.Context(), op.user.ID, r.generationRequest())
		if qErr != nil {
			op.reject(c, qErr)
			return
		}
		SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
			if model := strings.TrimSpace(q.Model); model != "" {
				m.Model = model
			}
			if cur := strings.TrimSpace(q.Currency); cur != "" {
				m.Currency = cur
			}
		})
		if _, fErr := op.fund(c, q.EstimatedCost, q.Model); fErr != nil {
			op.reject(c, fErr)
			return
		}
		r.RequestID = "cli-bgm:" + op.key.OperationID()
		a, err := audio.audioService.SubmitBGM(c.Request.Context(), op.user.ID, board, r.Title, r.generationRequest())
		if err != nil {
			op.reject(c, err)
			return
		}
		SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
			if model := firstNonEmpty(strings.TrimSpace(a.Model), strings.TrimSpace(q.Model)); model != "" {
				m.Model = model
			}
			if id := strings.TrimSpace(a.ID); id != "" {
				m.ResourceID = id
			}
			m.OperationID = op.key.OperationID()
			if cur := strings.TrimSpace(q.Currency); cur != "" {
				m.Currency = cur
			}
			if q.EstimatedCost > 0 {
				hold := q.EstimatedCost
				m.HoldAmount = &hold
			}
			switch a.Status {
			case service.CanvasAudioStatusCompleted:
				// Spare-pool claims settle synchronously in ReserveBGM and never enter pollManagedBGM.
				charged := q.EstimatedCost
				m.ChargedAmount = &charged
				m.Status = service.MediaActivityStatusSucceeded
			case service.CanvasAudioStatusFailed:
				zero := 0.0
				m.ChargedAmount = &zero
				m.Status = service.MediaActivityStatusFailed
				m.ErrorCode = "JOB_FAILED"
				m.ErrorDetail = a.ErrorMessage
			}
		})
		// Strip dynamic fetchable/fetch_path from the persisted idempotency receipt;
		// replays re-project live availability via audioOperation.projectReplayedAudioBody.
		storedAsset := *a
		if storedAsset.MediaRef != nil {
			staticRef := storedAsset.MediaRef.Clone()
			staticRef.Fetchable = false
			staticRef.FetchPath = ""
			storedAsset.MediaRef = staticRef
		}
		op.finishWithLive(
			c,
			"completed",
			http.StatusOK,
			response.Response{Code: 0, Message: "success", Data: &storedAsset},
			response.Response{Code: 0, Message: "success", Data: a},
			a.ID,
			true,
		)
	}
}

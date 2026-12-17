package handler

import (
	"encoding/json"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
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
			response.Success(c, q)
			return
		}
		body, _ := json.Marshal(r)
		if !op.claim(c, cliHash(body), "") {
			return
		}
		q, qErr := audio.audioService.QuoteBGM(c.Request.Context(), op.user.ID, r.generationRequest())
		if qErr != nil {
			op.reject(c, qErr)
			return
		}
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
		op.finish(c, "completed", http.StatusOK, response.Response{Code: 0, Message: "success", Data: a}, a.ID, true)
	}
}

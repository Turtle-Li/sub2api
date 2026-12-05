package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func internalRewardsResponse(c *gin.Context, data any, err error) {
	internalOperationResponse(c, data, err)
}

func internalOperationResponse(c *gin.Context, data any, err error) {
	if err == nil {
		c.JSON(http.StatusOK, data)
		return
	}
	status := infraerrors.FromError(err)
	if status.Reason == "" {
		status.Reason = "INTERNAL_ERROR"
	}
	if delay := service.RetryAfterSecondsFromError(err); delay > 0 {
		c.Header("Retry-After", strconv.Itoa(delay))
	}
	middleware.AbortInternalOperationError(c, int(status.Code), status.Reason, status.Message)
}

func bindInternalRewards(c *gin.Context, dst any, max int64) bool {
	return bindInternalOperation(c, dst, max, "Request exceeds the rewards body limit")
}

func bindInternalOperation(c *gin.Context, dst any, max int64, tooLarge string) bool {
	return bindInternalOperationJSON(c, dst, max, tooLarge, false)
}

func bindInternalOperationJSON(c *gin.Context, dst any, max int64, tooLarge string, preserveNumbers bool) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, max)
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if preserveNumbers {
		dec.UseNumber()
	}
	err := dec.Decode(dst)
	if err == nil {
		err = dec.Decode(new(any))
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	var oversized *http.MaxBytesError
	if errors.As(err, &oversized) {
		middleware.AbortInternalOperationError(c, 413, "PAYLOAD_TOO_LARGE", tooLarge)
	} else {
		middleware.AbortInternalOperationError(c, 400, "INVALID_REQUEST", "Expected one valid JSON request object")
	}
	return false
}

func (h *RewardsHandler) InternalBonusGrant(c *gin.Context) {
	caller, ok := middleware.GetInternalCaller(c)
	if !ok {
		middleware.AbortInternalRewardsError(c, 401, "INTERNAL_AUTH_FAILED", "Internal authentication failed")
		return
	}
	var req service.ExtBonusGrantRequest
	if !bindInternalRewards(c, &req, 32<<10) {
		return
	}
	keys := c.Request.Header.Values("Idempotency-Key")
	if len(keys) != 1 {
		middleware.AbortInternalRewardsError(c, 400, "IDEMPOTENCY_KEY_INVALID", "Exactly one Idempotency-Key is required")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	data, err := h.svc.GrantExtBonus(ctx, caller.Service, keys[0], req)
	internalRewardsResponse(c, data, err)
}

func (h *RewardsHandler) InternalBonusCredits(c *gin.Context) {
	uid, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || uid <= 0 {
		middleware.AbortInternalRewardsError(c, 400, "INVALID_REQUEST", "Expected a positive user ID")
		return
	}
	page := rewardPage(c)
	for name, dst := range map[string]*int{"page": &page.Page, "page_size": &page.Size} {
		if raw, ok := c.GetQuery(name); ok {
			if *dst, err = strconv.Atoi(raw); err != nil {
				middleware.AbortInternalRewardsError(c, 400, "INVALID_REQUEST", "Invalid credit ledger pagination")
				return
			}
		}
	}
	data, err := h.svc.ExtCredits(c.Request.Context(), uid, page, c.Query("event_type"))
	internalRewardsResponse(c, data, err)
}

func (h *RewardsHandler) InternalVerifyCaptcha(c *gin.Context) {
	var req struct {
		Token          string `json:"token"`
		ClientIP       string `json:"client_ip"`
		TencentTicket  string `json:"tencent_ticket"`
		TencentRandstr string `json:"tencent_randstr"`
	}
	if !bindInternalRewards(c, &req, 16<<10) {
		return
	}
	err := h.svc.VerifyExtCaptcha(c.Request.Context(), service.CaptchaProof{TurnstileToken: req.Token, TencentTicket: req.TencentTicket, TencentRandstr: req.TencentRandstr}, req.ClientIP)
	internalRewardsResponse(c, gin.H{"verified": true}, err)
}

func (h *RewardsHandler) InternalCaptchaStatus(c *gin.Context) {
	data, err := h.svc.ExtCaptchaStatus(c.Request.Context())
	internalRewardsResponse(c, data, err)
}

func (h *RewardsHandler) InternalUsersLookup(c *gin.Context) {
	var req struct {
		IDs []int64 `json:"user_ids"`
	}
	if !bindInternalRewards(c, &req, 8<<10) {
		return
	}
	data, err := h.svc.LookupExtUsers(c.Request.Context(), req.IDs)
	internalRewardsResponse(c, gin.H{"users": data}, err)
}

func (h *RewardsHandler) InternalPolicySync(c *gin.Context) {
	var req service.ExtRewardsPolicy
	if !bindInternalRewards(c, &req, 256<<10) {
		return
	}
	err := h.svc.SyncExtPolicy(c.Request.Context(), req)
	internalRewardsResponse(c, gin.H{"revision": req.Revision}, err)
}

package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type RewardsHandler struct {
	svc *service.RewardsService
}

func NewRewardsHandler(svc *service.RewardsService) *RewardsHandler {
	return &RewardsHandler{svc: svc}
}

func (h *RewardsHandler) RewardsModuleState() string {
	if h == nil || h.svc == nil {
		return "core"
	}
	return h.svc.RewardsModuleState()
}

func (h *RewardsHandler) RequireFullAdmin(c *gin.Context) {
	if _, ok := membershipAdminActor(c); !ok {
		c.Abort()
		return
	}
	c.Next()
}

func (h *RewardsHandler) ExtAdminStats(bridge *middleware.ExtBridgeProxy) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := membershipAdminActor(c); !ok {
			return
		}
		stats, err := h.svc.ExtCoreStats(c.Request.Context())
		if err == nil {
			bridge.MergeRewardsActivity(c, stats)
		}
		rewardResponse(c, stats, err)
	}
}

func rewardResponse(c *gin.Context, data any, err error) {
	if !response.ErrorFrom(c, err) {
		response.Success(c, data)
	}
}

func rewardPage(c *gin.Context) service.RewardPage {
	p, n := response.ParsePagination(c)
	return service.RewardPage{Page: p, Size: n}
}

func bindReward(c *gin.Context, out any, optional bool) bool {
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		if optional && errors.Is(err, io.EOF) {
			return true
		}
		response.ErrorFrom(c, infraerrors.New(400, "INVALID_REWARD_REQUEST", "Invalid reward request body"))
		return false
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		response.ErrorFrom(c, infraerrors.New(400, "INVALID_REWARD_REQUEST", "Invalid reward request body"))
		return false
	}
	return true
}

func (h *RewardsHandler) Admin(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := membershipAdminActor(c)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		var data any
		var err error
		switch action {
		case "buckets":
			page := rewardPage(c)
			var uid int64
			if raw := c.Query("user_id"); raw != "" {
				uid, err = strconv.ParseInt(raw, 10, 64)
				if err != nil || uid <= 0 {
					response.BadRequest(c, "Invalid user_id")
					return
				}
			}
			data, err = h.svc.Buckets(ctx, page, service.RewardBucketFilter{UserID: uid, Email: c.Query("email"), Status: c.Query("status"), BucketKey: c.Query("bucket_key")})
		case "buckets/revoke":
			id, e := strconv.ParseInt(c.Param("id"), 10, 64)
			if e != nil || id <= 0 {
				response.BadRequest(c, "Invalid bucket ID")
				return
			}
			var req struct {
				Reason string `json:"reason"`
			}
			if !bindReward(c, &req, false) {
				return
			}
			data, err = h.svc.RevokeBucket(ctx, actor, id, req.Reason)
		case "grants":
			var req struct {
				UserID         int64   `json:"user_id"`
				Amount         float64 `json:"amount"`
				Notes          string  `json:"notes"`
				IdempotencyKey string  `json:"idempotency_key"`
			}
			if !bindReward(c, &req, false) {
				return
			}
			data, err = h.svc.AdminGrant(ctx, actor, req.UserID, req.Amount, req.Notes, req.IdempotencyKey)
		default:
			response.Error(c, http.StatusNotFound, "Unknown reward action")
			return
		}
		rewardResponse(c, data, err)
	}
}

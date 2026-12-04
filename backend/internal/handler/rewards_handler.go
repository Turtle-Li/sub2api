package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type RewardsHandler struct {
	svc         *service.RewardsService
	cardMu      sync.Mutex
	cardPending map[int64]*cardEconomyQueue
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

const cardEconomyMaxPending = 16

type cardEconomyQueue struct {
	active  chan struct{}
	pending int
}

// Admit at most one database operation per account on this API instance, with
// a bounded waiting room. PostgreSQL's wallet lock still serializes replicas.
func (h *RewardsHandler) acquireCardEconomy(ctx context.Context, uid int64) (func(), error) {
	h.cardMu.Lock()
	if h.cardPending == nil {
		h.cardPending = make(map[int64]*cardEconomyQueue)
	}
	queue := h.cardPending[uid]
	if queue == nil {
		queue = &cardEconomyQueue{active: make(chan struct{}, 1)}
		h.cardPending[uid] = queue
	}
	if queue.pending >= cardEconomyMaxPending {
		h.cardMu.Unlock()
		return nil, service.ErrCardEconomyBusy
	}
	queue.pending++
	h.cardMu.Unlock()
	leave := func() {
		h.cardMu.Lock()
		defer h.cardMu.Unlock()
		queue.pending--
		if queue.pending == 0 {
			delete(h.cardPending, uid)
		}
	}
	wait, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	select {
	case queue.active <- struct{}{}:
		if wait.Err() == nil {
			return func() { <-queue.active; leave() }, nil
		}
		<-queue.active
	case <-wait.Done():
	}
	leave()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, service.ErrCardEconomyBusy
}

func (h *RewardsHandler) cardEconomyRequest(c *gin.Context, uid int64, run func() (service.RewardData, error)) (data service.RewardData, err error) {
	release, err := h.acquireCardEconomy(c.Request.Context(), uid)
	if err == nil {
		defer release()
		data, err = run()
	}
	if errors.Is(err, service.ErrCardEconomyBusy) {
		c.Header("Retry-After", "1")
	}
	return data, err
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
func rewardClient(c *gin.Context) service.RewardClient {
	return service.RewardClient{IP: ip.GetTrustedClientIP(c), UserAgent: c.Request.UserAgent()}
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

func (h *RewardsHandler) User(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok {
			response.Unauthorized(c, "User not authenticated")
			return
		}
		ctx := c.Request.Context()
		uid := subject.UserID
		if action == "cards" || strings.HasPrefix(action, "cards/") {
			h.userCards(c, uid, action)
			return
		}
		var data service.RewardData
		var err error
		switch action {
		case "overview":
			data, err = h.svc.Overview(ctx, uid)
		case "challenge":
			var req struct {
				Action string `json:"action"`
			}
			if !bindReward(c, &req, false) {
				return
			}
			data, err = h.svc.Challenge(ctx, uid, rewardClient(c), req.Action)
		case "checkin":
			var req service.RewardProof
			if !bindReward(c, &req, false) {
				return
			}
			data, err = h.svc.Checkin(ctx, uid, rewardClient(c), req)
		case "credits":
			page := rewardPage(c)
			data, err = h.svc.Credits(ctx, uid, page, c.Query("event_type"))
		case "lottery":
			data, err = h.svc.Lottery(ctx, uid)
		case "lottery/draw":
			var req struct {
				ChallengeID string `json:"challenge_id"`
			}
			if !bindReward(c, &req, true) {
				return
			}
			data, err = h.svc.DrawLottery(ctx, uid, rewardClient(c), service.RewardProof{ChallengeID: req.ChallengeID})
		case "farm":
			data, err = h.svc.Farm(ctx, uid)
		case "farm/plant":
			var req struct {
				Indexes []int  `json:"plot_indexes"`
				Crop    string `json:"crop_key"`
			}
			if !bindReward(c, &req, false) {
				return
			}
			data, err = h.svc.Plant(ctx, uid, req.Indexes, req.Crop)
		case "farm/water", "farm/clear-pest":
			var req struct {
				Index *int `json:"plot_index"`
			}
			if !bindReward(c, &req, false) {
				return
			}
			if req.Index == nil {
				response.BadRequest(c, "plot_index is required")
				return
			}
			if action == "farm/water" {
				data, err = h.svc.Water(ctx, uid, *req.Index)
			} else {
				data, err = h.svc.ClearPest(ctx, uid, *req.Index)
			}
		case "farm/harvest":
			var req struct {
				Indexes []int `json:"plot_indexes"`
			}
			if !bindReward(c, &req, true) {
				return
			}
			data, err = h.svc.Harvest(ctx, uid, req.Indexes)
		case "farm/exchange":
			var req struct {
				Item string `json:"item_id"`
				service.RewardProof
			}
			if !bindReward(c, &req, false) {
				return
			}
			data, err = h.svc.ExchangeFarm(ctx, uid, rewardClient(c), req.Item, req.RewardProof)
		case "minigames":
			data, err = h.svc.Minigames(ctx, uid)
		case "minigames/score":
			var req struct {
				Game  string                     `json:"game_key"`
				Score *int                       `json:"score"`
				Meta  map[string]json.RawMessage `json:"meta"`
			}
			if !bindReward(c, &req, false) {
				return
			}
			if req.Score == nil {
				response.BadRequest(c, "score is required")
				return
			}
			data, err = h.svc.SaveMinigameScore(ctx, uid, req.Game, *req.Score, req.Meta)
		case "minigames/claim":
			var req struct {
				Game  string `json:"game_key"`
				Score *int   `json:"score"`
				service.RewardProof
			}
			if !bindReward(c, &req, false) {
				return
			}
			if req.Score == nil {
				response.BadRequest(c, "score is required")
				return
			}
			data, err = h.svc.ClaimMinigame(ctx, uid, rewardClient(c), req.Game, *req.Score, req.RewardProof)
		default:
			response.Error(c, http.StatusNotFound, "Unknown reward action")
			return
		}
		rewardResponse(c, data, err)
	}
}

func (h *RewardsHandler) Admin(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := membershipAdminActor(c)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		if strings.HasPrefix(action, "cards/") {
			h.adminCards(c, actor, action)
			return
		}
		var data any
		var err error
		switch action {
		case "config/get":
			data, err = h.svc.Config(ctx)
		case "config/put":
			var req struct {
				Revision int64                      `json:"revision"`
				Config   service.RewardSystemConfig `json:"config"`
			}
			if !bindReward(c, &req, false) {
				return
			}
			data, err = h.svc.PublishConfig(ctx, actor, req.Revision, req.Config)
		case "stats":
			data, err = h.svc.Stats(ctx)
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

func (h *RewardsHandler) cardService(c *gin.Context) *service.CardCollectionService {
	if h.svc != nil && h.svc.CardCollection() != nil {
		return h.svc.CardCollection()
	}
	response.ErrorFrom(c, infraerrors.New(503, "SERVICE_UNAVAILABLE", "Card collection is temporarily unavailable"))
	return nil
}

func (h *RewardsHandler) userCards(c *gin.Context, uid int64, action string) {
	svc := h.cardService(c)
	if svc == nil {
		return
	}
	ctx := c.Request.Context()
	var data service.RewardData
	var err error
	switch action {
	case "cards":
		v := c.Query("include_catalog")
		if v != "" && v != "0" && v != "1" {
			response.ErrorFrom(c, infraerrors.New(400, "INVALID_REWARD_REQUEST", "include_catalog must be 0 or 1"))
			return
		}
		data, err = svc.GetCardsView(ctx, uid, v == "1")
	case "cards/mark-seen":
		var req struct {
			UpToEventID *int64 `json:"up_to_event_id"`
		}
		if !bindReward(c, &req, true) {
			return
		}
		data, err = svc.MarkSeen(ctx, uid, req.UpToEventID)
	case "cards/packs/open":
		var req service.CardOpenRequest
		if !bindReward(c, &req, false) {
			return
		}
		data, err = h.cardEconomyRequest(c, uid, func() (service.RewardData, error) {
			return svc.OpenPacks(ctx, uid, req)
		})
	case "cards/salvage":
		var req struct {
			Rarities []string `json:"rarities"`
		}
		if !bindReward(c, &req, true) {
			return
		}
		data, err = h.cardEconomyRequest(c, uid, func() (service.RewardData, error) {
			return svc.SalvageDuplicates(ctx, uid, req.Rarities)
		})
	case "cards/holo":
		var req struct {
			CardID string `json:"card_id"`
		}
		if !bindReward(c, &req, false) {
			return
		}
		data, err = h.cardEconomyRequest(c, uid, func() (service.RewardData, error) {
			return svc.UpgradeHolo(ctx, uid, req.CardID)
		})
	case "cards/showcase":
		var req struct {
			CardIDs []string `json:"card_ids"`
		}
		if !bindReward(c, &req, false) {
			return
		}
		data, err = svc.UpdateShowcase(ctx, uid, req.CardIDs)
	default:
		response.Error(c, http.StatusNotFound, "Unknown card action")
		return
	}
	rewardResponse(c, data, err)
}

func (h *RewardsHandler) adminCards(c *gin.Context, actor int64, action string) {
	svc := h.cardService(c)
	if svc == nil {
		return
	}
	ctx := c.Request.Context()
	var data service.RewardData
	var err error
	switch action {
	case "cards/catalog":
		data, err = svc.AdminListCatalog(ctx)
	case "cards/catalog/create", "cards/catalog/update":
		var req service.CardCatalogRequest
		if !bindReward(c, &req, false) {
			return
		}
		if action == "cards/catalog/create" {
			data, err = svc.AdminCreateCard(ctx, actor, req)
		} else {
			data, err = svc.AdminUpdateCard(ctx, actor, c.Param("card_id"), req)
		}
	case "cards/stats":
		data, err = svc.AdminGetCardStats(ctx)
	case "cards/users":
		uid, e := strconv.ParseInt(c.Param("user_id"), 10, 64)
		if e != nil || uid <= 0 {
			response.ErrorFrom(c, infraerrors.New(400, "INVALID_REWARD_REQUEST", "Invalid user_id"))
			return
		}
		data, err = svc.AdminGetUserCards(ctx, uid)
	case "cards/grants":
		var req service.CardGrantRequest
		if !bindReward(c, &req, false) {
			return
		}
		data, err = svc.AdminGrantCards(ctx, actor, req)
	default:
		response.Error(c, http.StatusNotFound, "Unknown card action")
		return
	}
	rewardResponse(c, data, err)
}

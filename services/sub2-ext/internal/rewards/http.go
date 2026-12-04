package rewards

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
	"github.com/gin-gonic/gin"
)

type RewardsHandler struct {
	svc         *RewardsService
	cardMu      sync.Mutex
	cardPending map[int64]*cardEconomyQueue
}

func NewRewardsHandler(svc *RewardsService) *RewardsHandler {
	return &RewardsHandler{svc: svc}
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
		return nil, ErrCardEconomyBusy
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
	return nil, ErrCardEconomyBusy
}

func (h *RewardsHandler) cardEconomyRequest(c *gin.Context, uid int64, run func() (RewardData, error)) (data RewardData, err error) {
	release, err := h.acquireCardEconomy(c.Request.Context(), uid)
	if err == nil {
		defer release()
		data, err = run()
	}
	if errors.Is(err, ErrCardEconomyBusy) {
		c.Header("Retry-After", "1")
	}
	return data, err
}

func rewardResponse(c *gin.Context, data any, err error) {
	if !rewardErrorFrom(c, err) {
		c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": data})
	}
}
func rewardPage(c *gin.Context) RewardPage {
	p, n := 1, 20
	parse := func(s string) int {
		v, err := strconv.ParseUint(s, 10, strconv.IntSize-1)
		if err != nil {
			return 0
		}
		return int(v)
	}
	if v := parse(c.Query("page")); v > 0 {
		p = v
	}
	size := c.Query("page_size")
	if size == "" {
		size = c.Query("limit")
	}
	if v := parse(size); v > 0 && v <= 1000 {
		n = v
	}
	return RewardPage{Page: min(p, math.MaxInt/n), Size: n}
}
func rewardClient(c *gin.Context) RewardClient {
	a, _ := assertion.Get(c)
	return RewardClient{IP: a.ClientIP, UASHA256: a.UASHA256}
}

func plainBadRequest(c *gin.Context, message string) { plainHTTPError(c, 400, message) }
func plainHTTPError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"code": status, "message": message})
}
func rewardErrorFrom(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	var e *rewardError
	if !errors.As(err, &e) {
		e = &rewardError{500, "", "internal error"}
	}
	if errors.Is(err, errRewardPending) {
		c.Header("Retry-After", "2")
	}
	out := gin.H{"code": e.Status, "message": e.Message}
	if e.Reason != "" {
		out["reason"] = e.Reason
	}
	c.JSON(e.Status, out)
	return true
}

func bindReward(c *gin.Context, out any, optional bool) bool {
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			rewardErrorFrom(c, newError(413, "PAYLOAD_TOO_LARGE", "Request body too large"))
			return false
		}
		if optional && errors.Is(err, io.EOF) {
			return true
		}
		rewardErrorFrom(c, newError(400, "INVALID_REWARD_REQUEST", "Invalid reward request body"))
		return false
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			rewardErrorFrom(c, newError(413, "PAYLOAD_TOO_LARGE", "Request body too large"))
			return false
		}
		rewardErrorFrom(c, newError(400, "INVALID_REWARD_REQUEST", "Invalid reward request body"))
		return false
	}
	return true
}

func (h *RewardsHandler) User(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		a, _ := assertion.Get(c)
		ctx := context.WithValue(c.Request.Context(), rewardIdentityKey{}, a)
		uid := a.UserID
		if action == "cards" || strings.HasPrefix(action, "cards/") {
			h.userCards(c, uid, action)
			return
		}
		var data RewardData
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
			var req RewardProof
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
			data, err = h.svc.DrawLottery(ctx, uid, rewardClient(c), RewardProof{ChallengeID: req.ChallengeID})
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
				plainBadRequest(c, "plot_index is required")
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
				RewardProof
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
				plainBadRequest(c, "score is required")
				return
			}
			data, err = h.svc.SaveMinigameScore(ctx, uid, req.Game, *req.Score, req.Meta)
		case "minigames/claim":
			var req struct {
				Game  string `json:"game_key"`
				Score *int   `json:"score"`
				RewardProof
			}
			if !bindReward(c, &req, false) {
				return
			}
			if req.Score == nil {
				plainBadRequest(c, "score is required")
				return
			}
			data, err = h.svc.ClaimMinigame(ctx, uid, rewardClient(c), req.Game, *req.Score, req.RewardProof)
		default:
			plainHTTPError(c, http.StatusNotFound, "Unknown reward action")
			return
		}
		rewardResponse(c, data, err)
	}
}

func (h *RewardsHandler) Admin(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		a, _ := assertion.Get(c)
		actor := a.UserID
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
				Revision int64              `json:"revision"`
				Config   RewardSystemConfig `json:"config"`
			}
			if !bindReward(c, &req, false) {
				return
			}
			data, err = h.svc.PublishConfig(ctx, actor, req.Revision, req.Config)
		default:
			plainHTTPError(c, http.StatusNotFound, "Unknown reward action")
			return
		}
		rewardResponse(c, data, err)
	}
}

func (h *RewardsHandler) cardService(c *gin.Context) *CardCollectionService {
	if h.svc != nil && h.svc.CardCollection() != nil {
		return h.svc.CardCollection()
	}
	rewardErrorFrom(c, newError(503, "SERVICE_UNAVAILABLE", "Card collection is temporarily unavailable"))
	return nil
}

func (h *RewardsHandler) userCards(c *gin.Context, uid int64, action string) {
	svc := h.cardService(c)
	if svc == nil {
		return
	}
	ctx := c.Request.Context()
	var data RewardData
	var err error
	switch action {
	case "cards":
		v := c.Query("include_catalog")
		if v != "" && v != "0" && v != "1" {
			rewardErrorFrom(c, newError(400, "INVALID_REWARD_REQUEST", "include_catalog must be 0 or 1"))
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
		var req CardOpenRequest
		if !bindReward(c, &req, false) {
			return
		}
		data, err = h.cardEconomyRequest(c, uid, func() (RewardData, error) {
			return svc.OpenPacks(ctx, uid, req)
		})
	case "cards/salvage":
		var req struct {
			Rarities []string `json:"rarities"`
		}
		if !bindReward(c, &req, true) {
			return
		}
		data, err = h.cardEconomyRequest(c, uid, func() (RewardData, error) {
			return svc.SalvageDuplicates(ctx, uid, req.Rarities)
		})
	case "cards/holo":
		var req struct {
			CardID string `json:"card_id"`
		}
		if !bindReward(c, &req, false) {
			return
		}
		data, err = h.cardEconomyRequest(c, uid, func() (RewardData, error) {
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
		plainHTTPError(c, http.StatusNotFound, "Unknown card action")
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
	var data RewardData
	var err error
	switch action {
	case "cards/catalog":
		data, err = svc.AdminListCatalog(ctx)
	case "cards/catalog/create", "cards/catalog/update":
		var req CardCatalogRequest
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
			rewardErrorFrom(c, newError(400, "INVALID_REWARD_REQUEST", "Invalid user_id"))
			return
		}
		data, err = svc.AdminGetUserCards(ctx, uid)
	case "cards/grants":
		var req CardGrantRequest
		if !bindReward(c, &req, false) {
			return
		}
		data, err = svc.AdminGrantCards(ctx, actor, req)
	default:
		plainHTTPError(c, http.StatusNotFound, "Unknown card action")
		return
	}
	rewardResponse(c, data, err)
}

const ProxyScope = "rewards:proxy"
const UsageScope = "events:deliver"

func (s *RewardsService) Register(r gin.IRoutes, verify hmacauth.Verifier) {
	h := NewRewardsHandler(s)
	signed := verify.Authenticate(hmacauth.Policy{Service: config.BridgeService, Scope: ProxyScope, RequireAssertion: true})
	user, admin := assertion.RequireUser(), assertion.RequireFullAdmin()
	userLimit, adminLimit := rewardBodyLimit(16<<10), rewardBodyLimit(256<<10)
	pause := func(c *gin.Context) {
		if s.paused && c.Request.Method != http.MethodGet {
			rewardErrorFrom(c, errMaintenance)
			c.Abort()
			return
		}
		c.Next()
	}
	for _, path := range []string{"overview", "credits", "lottery", "farm", "minigames", "cards"} {
		r.GET("/api/v1/rewards/"+path, signed, user, h.User(path))
	}
	for _, path := range []string{"challenge", "checkin", "lottery/draw", "farm/plant", "farm/water", "farm/harvest", "farm/clear-pest", "farm/exchange", "minigames/score", "minigames/claim", "cards/mark-seen", "cards/packs/open", "cards/salvage", "cards/holo", "cards/showcase"} {
		r.POST("/api/v1/rewards/"+path, signed, user, pause, userLimit, h.User(path))
	}
	const base = "/api/v1/admin/rewards"
	r.GET(base+"/config", signed, admin, h.Admin("config/get"))
	r.PUT(base+"/config", signed, admin, pause, adminLimit, h.Admin("config/put"))
	r.GET(base+"/cards/catalog", signed, admin, h.Admin("cards/catalog"))
	r.POST(base+"/cards/catalog", signed, admin, pause, adminLimit, h.Admin("cards/catalog/create"))
	r.PUT(base+"/cards/catalog/:card_id", signed, admin, pause, adminLimit, h.Admin("cards/catalog/update"))
	r.GET(base+"/cards/stats", signed, admin, h.Admin("cards/stats"))
	r.GET(base+"/cards/users/:user_id", signed, admin, h.Admin("cards/users"))
	r.POST(base+"/cards/grants", signed, admin, pause, adminLimit, h.Admin("cards/grants"))
	r.GET("/ext-internal/v1/rewards/admin-activity-stats", signed, admin, s.adminActivityStatsHTTP)
	webhook := verify.Authenticate(hmacauth.Policy{Service: config.WebhookService, Scope: UsageScope})
	r.POST("/ext-internal/v1/cards/usage-events", webhook, s.usageEventsHTTP)
}

func rewardBodyLimit(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		// HMAC already materialized and validated the body, including requests that arrived chunked.
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}

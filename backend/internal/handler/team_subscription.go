package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *TeamWorkspaceHandler) teamSubscriptionStore(c *gin.Context) (service.TeamSubscriptionStore, bool) {
	store, ok := h.repo.(service.TeamSubscriptionStore)
	if !ok {
		response.Error(c, http.StatusServiceUnavailable, "Team subscriptions are unavailable")
	}
	return store, ok
}

func (h *TeamWorkspaceHandler) TeamSubscriptionView(siteAdmin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		s, ok := h.teamSubscriptionStore(c)
		if !ok {
			return
		}
		doc, err := s.TeamSubscription(c.Request.Context(), team, actor, siteAdmin)
		teamResult(c, doc, err, false)
	}
}

func (h *TeamWorkspaceHandler) TeamSubscriptionLedger(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	s, ok := h.teamSubscriptionStore(c)
	if !ok {
		return
	}
	after, limit, ok := teamPagination(c, "after")
	if !ok {
		return
	}
	doc, err := s.TeamSubscriptionLedger(c.Request.Context(), team, actor, after, limit)
	teamResult(c, doc, err, false)
}

func (h *TeamWorkspaceHandler) TeamSubscriptionPolicy(stepUp middleware.StepUpAuthMiddleware) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		s, ok := h.teamSubscriptionStore(c)
		if !ok {
			return
		}
		in, ok := teamBody[struct {
			OveragePolicy   string `json:"overage_policy"`
			ExpectedVersion int64  `json:"expected_policy_version"`
		}](c)
		if !ok {
			return
		}
		if !service.ValidTeamOveragePolicy(in.OveragePolicy) || in.ExpectedVersion <= 0 {
			response.ErrorFrom(c, service.ErrTeamInvalid)
			return
		}
		if in.OveragePolicy == service.TeamOverageWallet {
			required, err := s.TeamSubscriptionWalletRequiresStepUp(c.Request.Context(), team, actor, in.ExpectedVersion)
			if err != nil {
				response.ErrorFrom(c, err)
				return
			}
			if required {
				if stepUp == nil {
					response.Error(c, http.StatusServiceUnavailable, "Step-up verification is unavailable")
					return
				}
				stepUp(c)
				if c.IsAborted() {
					return
				}
			}
		}
		doc, err := s.SetTeamSubscriptionPolicy(c.Request.Context(), team, actor, in.OveragePolicy, in.ExpectedVersion)
		teamResult(c, doc, err, false)
	}
}

func TeamSubscriptionInteractiveSession(c *gin.Context) {
	if _, machine := middleware.MachineCredentialReason(c); machine {
		response.ErrorFrom(c, service.ErrTeamForbidden)
		c.Abort()
		return
	}
	c.Next()
}

func (h *TeamWorkspaceHandler) TeamSubscriptionAssignSeat(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	s, ok := h.teamSubscriptionStore(c)
	if !ok {
		return
	}
	seat, ok := teamParam(c, "seat_id")
	if !ok {
		return
	}
	in, ok := teamBody[struct {
		UserID          json.RawMessage `json:"user_id"`
		ExpectedVersion int64           `json:"expected_assignment_version"`
	}](c)
	if !ok {
		return
	}
	var user *int64
	if len(in.UserID) == 0 || json.Unmarshal(in.UserID, &user) != nil {
		response.ErrorFrom(c, service.ErrTeamInvalid)
		return
	}
	doc, err := s.AssignTeamSubscriptionSeat(c.Request.Context(), team, actor, seat, user, in.ExpectedVersion)
	teamResult(c, doc, err, false)
}

func (h *TeamWorkspaceHandler) TeamRedeemGuard(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		c.Abort()
		return
	}
	if _, machine := middleware.MachineCredentialReason(c); machine {
		response.ErrorFrom(c, service.ErrTeamForbidden)
		c.Abort()
		return
	}
	if h.inviteLimiter == nil {
		response.Error(c, http.StatusServiceUnavailable, "Team redemption is unavailable")
		c.Abort()
		return
	}
	for _, key := range []string{"team:redeem:user:" + strconv.FormatInt(actor, 10), "team:redeem:ip:" + ip.GetSecurityClientIP(c, false)} {
		allowed, err := h.inviteLimiter.Allow(c.Request.Context(), key, 20, time.Minute)
		if err != nil {
			response.Error(c, http.StatusServiceUnavailable, "Team redemption is temporarily unavailable")
			c.Abort()
			return
		}
		if !allowed.Allowed {
			c.Header("Retry-After", strconv.Itoa(int(allowed.RetryAfter/time.Second)+1))
			response.ErrorFrom(c, service.ErrTeamRedeemRateLimited)
			c.Abort()
			return
		}
	}
	c.Next()
}

// Keep sensitive redemption endpoints non-cacheable even on a guard failure.
func TeamRedeemNoStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Next()
}

func (h *TeamWorkspaceHandler) TeamRedeemPreview(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	s, ok := h.teamSubscriptionStore(c)
	if !ok {
		return
	}
	in, ok := teamBody[struct {
		Code   string `json:"code"`
		TeamID *int64 `json:"team_id,omitempty"`
	}](c)
	if !ok {
		return
	}
	if !h.settings.IsTeamSeatSubscriptionEnabled(c.Request.Context()) {
		response.ErrorFrom(c, service.ErrTeamSubscriptionDisabled)
		return
	}
	doc, err := s.PreviewTeamRedeemCode(c.Request.Context(), actor, in.TeamID, in.Code)
	teamResult(c, doc, err, false)
}

func (h *TeamWorkspaceHandler) TeamRedeemCreateTeam(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	s, ok := h.teamSubscriptionStore(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamRedeemCreateTeam](c)
	if !ok {
		return
	}
	doc, err := s.CreateTeamViaRedeemCode(c.Request.Context(), actor, in)
	teamResult(c, doc, err, true)
}

func (h *TeamWorkspaceHandler) TeamRedeemExisting(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	s, ok := h.teamSubscriptionStore(c)
	if !ok {
		return
	}
	in, ok := teamBody[struct {
		Code            string `json:"code"`
		ExpectedCycleID *int64 `json:"expected_cycle_id,omitempty"`
	}](c)
	if !ok {
		return
	}
	doc, err := s.RedeemTeamSubscription(c.Request.Context(), team, actor, in.Code, in.ExpectedCycleID)
	teamResult(c, doc, err, false)
}

func (h *TeamWorkspaceHandler) TeamRedeemCodeList(c *gin.Context) {
	s, ok := h.teamSubscriptionStore(c)
	if !ok {
		return
	}
	page, e1 := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, e2 := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if e1 != nil || e2 != nil {
		response.ErrorFrom(c, service.ErrTeamInvalid)
		return
	}
	doc, err := s.ListTeamRedeemCodes(c.Request.Context(), c.Query("status"), c.Query("code_action"), c.Query("search"), page, size)
	teamResult(c, doc, err, false)
}

func (h *TeamWorkspaceHandler) TeamRedeemCodeCreate(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	s, ok := h.teamSubscriptionStore(c)
	if !ok {
		return
	}
	in, ok := teamSubscriptionActionBody[service.TeamRedeemCodeCreate](c, "code_action")
	if !ok {
		return
	}
	doc, err := s.CreateTeamRedeemCodes(c.Request.Context(), actor, in)
	teamResult(c, doc, err, true)
}

func (h *TeamWorkspaceHandler) TeamRedeemCodePatch(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	id, ok := teamParam(c, "id")
	if !ok {
		return
	}
	s, ok := h.teamSubscriptionStore(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamRedeemCodePatch](c)
	if !ok {
		return
	}
	doc, err := s.PatchTeamRedeemCode(c.Request.Context(), actor, id, in)
	teamResult(c, doc, err, false)
}

func (h *TeamWorkspaceHandler) TeamRedeemCodeDelete(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	id, ok := teamParam(c, "id")
	if !ok {
		return
	}
	s, ok := h.teamSubscriptionStore(c)
	if !ok {
		return
	}
	teamResult(c, gin.H{"deleted": true}, s.DeleteTeamRedeemCode(c.Request.Context(), actor, id), false)
}

func (h *TeamWorkspaceHandler) TeamSubscriptionAdminGrant(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	s, ok := h.teamSubscriptionStore(c)
	if !ok {
		return
	}
	in, ok := teamSubscriptionActionBody[service.TeamSubscriptionGrant](c, "action")
	if !ok {
		return
	}
	doc, err := s.GrantTeamSubscription(c.Request.Context(), team, actor, in)
	teamResult(c, doc, err, false)
}

// Action-specific keys are forbidden even if their values are null. Decode
// presence separately so null cannot masquerade as an omitted pointer field.
func teamSubscriptionActionBody[T any](c *gin.Context, actionKey string) (data T, ok bool) {
	raw, ok := teamBody[json.RawMessage](c)
	if !ok {
		return data, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var fields map[string]json.RawMessage
	if decoder.Decode(&data) != nil || json.Unmarshal(raw, &fields) != nil || !validTeamSubscriptionActionFields(fields, actionKey) {
		response.ErrorFrom(c, service.ErrTeamInvalid)
		return data, false
	}
	return data, true
}

func validTeamSubscriptionActionFields(fields map[string]json.RawMessage, actionKey string) bool {
	var action string
	if json.Unmarshal(fields[actionKey], &action) != nil {
		return false
	}
	for key := range fields {
		if key != actionKey && strings.EqualFold(key, actionKey) {
			return false
		}
		switch strings.ToLower(key) {
		case "seat_count", "per_seat_quota":
			if action != service.TeamBillingSeat && action != service.TeamGrantSeats {
				return false
			}
		case "pool_quota":
			if action != service.TeamBillingSeat && action != service.TeamGrantPool {
				return false
			}
		case "cycle_days", "cycle_count", "allow_create_team":
			if action != service.TeamBillingSeat {
				return false
			}
		case "expected_cycle_id":
			if action == service.TeamBillingSeat {
				return false
			}
		}
	}
	return true
}

func (h *TeamWorkspaceHandler) TeamSubscriptionAdminRevoke(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	cycle, ok := teamParam(c, "cycle_id")
	if !ok {
		return
	}
	s, ok := h.teamSubscriptionStore(c)
	if !ok {
		return
	}
	in, ok := teamBody[struct {
		Reason         string `json:"reason"`
		IdempotencyKey string `json:"idempotency_key"`
	}](c)
	if !ok {
		return
	}
	doc, err := s.RevokeTeamSubscriptionCycle(c.Request.Context(), team, actor, cycle, in.Reason, in.IdempotencyKey)
	teamResult(c, doc, err, false)
}

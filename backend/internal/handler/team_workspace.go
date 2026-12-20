package handler

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	ratelimit "github.com/Wei-Shaw/sub2api/internal/middleware"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type TeamWorkspaceHandler struct {
	repo          service.TeamWorkspaceStore
	settings      *service.SettingService
	inviteLimiter *ratelimit.RateLimiter
	payment       *service.PaymentService
	mediaCloud    *service.MediaCloudService
}

func NewTeamWorkspaceHandler(repo service.TeamWorkspaceStore, settings *service.SettingService, inviteLimiter *ratelimit.RateLimiter, payment *service.PaymentService) *TeamWorkspaceHandler {
	if inviteLimiter == nil {
		inviteLimiter = ratelimit.NewRateLimiter(nil)
	}
	return &TeamWorkspaceHandler{repo: repo, settings: settings, inviteLimiter: inviteLimiter, payment: payment}
}

func (h *TeamWorkspaceHandler) SetMediaCloud(mc *service.MediaCloudService) {
	if h != nil {
		h.mediaCloud = mc
	}
}

// PendingRemindersSummary returns an extensible summary of pending approval/action reminders
// across team workspace (e.g. voice quota requests) and admin workflows (e.g. invoice requests).
func (h *TeamWorkspaceHandler) PendingRemindersSummary(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.PendingReminderStore)
	if !ok {
		response.Success(c, service.NewEmptyPendingRemindersSummary())
		return
	}
	role, hasRole := middleware.GetUserRoleFromContext(c)
	isSiteAdmin := hasRole && role == service.RoleAdmin
	includeTeam := h.settings == nil || h.settings.IsTeamWorkspaceEnabled(c.Request.Context())

	summary, err := store.PendingReminders(c.Request.Context(), actor, isSiteAdmin, includeTeam)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, summary)
}

func (h *TeamWorkspaceHandler) Guard(c *gin.Context) {
	if c.Request.Method != http.MethodGet && !h.settings.IsTeamWorkspaceEnabled(c.Request.Context()) {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		c.Abort()
		return
	}
	c.Next()
}

func TeamSiteAdminSession(c *gin.Context) {
	if c.GetString("auth_method") != "jwt" {
		response.ErrorFrom(c, service.ErrTeamForbidden)
		c.Abort()
		return
	}
	c.Next()
}

func teamActor(c *gin.Context) (int64, bool) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Error(c, http.StatusUnauthorized, "Authentication is required")
		return 0, false
	}
	return subject.UserID, true
}

func teamParam(c *gin.Context, key string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(key), 10, 64)
	if err != nil || id <= 0 {
		response.ErrorFrom(c, service.ErrTeamInvalid)
		return 0, false
	}
	return id, true
}

func teamRefs(c *gin.Context) (teamID, actor int64, ok bool) {
	actor, ok = teamActor(c)
	if !ok {
		return
	}
	teamID, ok = teamParam(c, "team_id")
	return
}

func teamBody[T any](c *gin.Context) (T, bool) {
	var data T
	body := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 64*1024))
	body.DisallowUnknownFields()
	if err := body.Decode(&data); err != nil {
		response.ErrorFrom(c, service.ErrTeamInvalid)
		return data, false
	}
	var extra json.RawMessage
	if err := body.Decode(&extra); !errors.Is(err, io.EOF) {
		response.ErrorFrom(c, service.ErrTeamInvalid)
		return data, false
	}
	return data, true
}

func teamPagination(c *gin.Context, key string) (cursor int64, limit int, ok bool) {
	cursor, err := strconv.ParseInt(c.DefaultQuery(key, "0"), 10, 64)
	limit, limitErr := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil || cursor < 0 || limitErr != nil || limit < 1 || limit > 100 || (key == "offset" && cursor > 1000000) {
		response.ErrorFrom(c, service.ErrTeamInvalid)
		return 0, 0, false
	}
	return cursor, limit, true
}

func teamResult(c *gin.Context, data any, err error, created bool) {
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if created {
		response.Created(c, data)
		return
	}
	response.Success(c, data)
}

func teamMutationResult(c *gin.Context, err error) { teamResult(c, gin.H{"ok": true}, err, false) }

func teamListResult(c *gin.Context, rows []json.RawMessage, err error) {
	teamResult(c, gin.H{"items": rows}, err, false)
}

func (h *TeamWorkspaceHandler) List(siteAdmin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := teamActor(c)
		if !ok {
			return
		}
		after, limit, ok := teamPagination(c, "after")
		if !ok {
			return
		}
		rows, err := h.repo.List(c.Request.Context(), actor, siteAdmin, after, limit)
		teamListResult(c, rows, err)
	}
}

func (h *TeamWorkspaceHandler) Create(c *gin.Context) {
	actor, ok := teamActor(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamCreate](c)
	if !ok {
		return
	}
	doc, err := h.repo.Create(c.Request.Context(), actor, in)
	teamResult(c, doc, err, true)
}

func (h *TeamWorkspaceHandler) Get(siteAdmin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		doc, err := h.repo.Get(c.Request.Context(), team, actor, siteAdmin)
		teamResult(c, doc, err, false)
	}
}

func (h *TeamWorkspaceHandler) Update(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamUpdate](c)
	if !ok {
		return
	}
	doc, err := h.repo.Update(c.Request.Context(), team, actor, in)
	teamResult(c, doc, err, false)
}

func (h *TeamWorkspaceHandler) AdminUpdateQuotas(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamAdminQuotasUpdate](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.TeamAdminQuotaStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return
	}
	doc, err := store.AdminUpdateQuotas(c.Request.Context(), team, actor, in)
	teamResult(c, doc, err, false)
}

func (h *TeamWorkspaceHandler) Status(siteAdmin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		status := "archived"
		if siteAdmin {
			in, ok := teamBody[struct {
				Status string `json:"status"`
			}](c)
			if !ok {
				return
			}
			status = in.Status
		}
		teamMutationResult(c, h.repo.SetStatus(c.Request.Context(), team, actor, siteAdmin, status))
	}
}

func (h *TeamWorkspaceHandler) Delete(siteAdmin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		teamMutationResult(c, h.repo.Delete(c.Request.Context(), team, actor, siteAdmin))
	}
}

func (h *TeamWorkspaceHandler) AvailableGroups(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	rows, err := h.repo.AvailableGroups(c.Request.Context(), team, actor)
	teamListResult(c, rows, err)
}

func (h *TeamWorkspaceHandler) TransferOwner(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	in, ok := teamBody[struct {
		UserID int64 `json:"user_id"`
	}](c)
	if !ok {
		return
	}
	teamMutationResult(c, h.repo.TransferOwner(c.Request.Context(), team, actor, in.UserID))
}

func (h *TeamWorkspaceHandler) ListMembers(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	after, limit, ok := teamPagination(c, "after")
	if !ok {
		return
	}
	rows, err := h.repo.Members(c.Request.Context(), team, actor, after, limit)
	teamListResult(c, rows, err)
}

func (h *TeamWorkspaceHandler) UpdateMember(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	member, ok := teamParam(c, "user_id")
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamMemberUpdate](c)
	if !ok {
		return
	}
	teamMutationResult(c, h.repo.UpdateMember(c.Request.Context(), team, actor, member, in))
}

func (h *TeamWorkspaceHandler) MemberStatus(status string) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		member, ok := teamParam(c, "user_id")
		if !ok {
			return
		}
		teamMutationResult(c, h.repo.SetMemberStatus(c.Request.Context(), team, actor, member, status))
	}
}

func (h *TeamWorkspaceHandler) ListInvites(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	after, limit, ok := teamPagination(c, "after")
	if !ok {
		return
	}
	rows, err := h.repo.Invitations(c.Request.Context(), team, actor, after, limit)
	teamListResult(c, rows, err)
}

func (h *TeamWorkspaceHandler) CreateInvite(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamInviteInput](c)
	if !ok {
		return
	}
	c.Header("Cache-Control", "no-store")
	doc, err := h.repo.CreateInvite(c.Request.Context(), team, actor, in)
	teamResult(c, doc, err, true)
}

func (h *TeamWorkspaceHandler) RevokeInvite(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	id, ok := teamParam(c, "invitation_id")
	if !ok {
		return
	}
	teamMutationResult(c, h.repo.RevokeInvite(c.Request.Context(), team, actor, id))
}

func (h *TeamWorkspaceHandler) InviteToken(accept bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := teamActor(c)
		if !ok {
			return
		}
		ctx := c.Request.Context()
		for _, key := range []string{"team:invitation:user:" + strconv.FormatInt(actor, 10), "team:invitation:ip:" + ip.GetSecurityClientIP(c, false)} {
			allowed, err := h.inviteLimiter.Allow(ctx, key, 20, time.Minute)
			if err != nil {
				response.Error(c, http.StatusServiceUnavailable, "Invitation validation is temporarily unavailable")
				return
			}
			if !allowed.Allowed {
				c.Header("Retry-After", strconv.Itoa(int(allowed.RetryAfter/time.Second)+1))
				response.Error(c, http.StatusTooManyRequests, "Too many invitation attempts")
				return
			}
		}
		in, ok := teamBody[struct {
			Token string `json:"token"`
		}](c)
		if !ok {
			return
		}
		c.Header("Cache-Control", "no-store")
		call := h.repo.PreviewInvite
		if accept {
			call = h.repo.AcceptInvite
		}
		doc, err := call(ctx, actor, in.Token)
		teamResult(c, doc, err, false)
	}
}

func (h *TeamWorkspaceHandler) Wallet(siteAdmin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		doc, err := h.repo.Wallet(c.Request.Context(), team, actor, siteAdmin)
		teamResult(c, doc, err, false)
	}
}

func (h *TeamWorkspaceHandler) WalletLedger(siteAdmin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		offset, limit, ok := teamPagination(c, "offset")
		if !ok {
			return
		}
		rows, err := h.repo.WalletLedger(c.Request.Context(), team, actor, siteAdmin, int(offset), limit)
		teamListResult(c, rows, err)
	}
}

func (h *TeamWorkspaceHandler) RechargeOrder(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	type rechargeInput struct {
		Amount         float64 `json:"amount"`
		PaymentType    string  `json:"payment_type"`
		PaymentSource  string  `json:"payment_source"`
		ReturnURL      string  `json:"return_url"`
		IsMobile       *bool   `json:"is_mobile,omitempty"`
		CouponCode     string  `json:"coupon_code"`
		CouponRevision string  `json:"coupon_revision"`
		OpenID         string  `json:"openid"`
	}
	req, ok := teamBody[rechargeInput](c)
	if !ok {
		return
	}
	mobile := isMobile(c)
	if req.IsMobile != nil {
		mobile = *req.IsMobile
	}
	result, err := h.payment.CreateTeamRechargeOrder(c.Request.Context(), team, actor, service.CreateOrderRequest{
		Amount: req.Amount, PaymentType: req.PaymentType, PaymentSource: req.PaymentSource, ReturnURL: req.ReturnURL,
		CouponCode: req.CouponCode, CouponRevision: req.CouponRevision, OpenID: req.OpenID,
		ClientIP: c.ClientIP(), SrcHost: c.Request.Host, SrcURL: c.Request.Referer(),
		IsMobile: mobile, IsWeChatBrowser: isWeChatBrowser(c), Locale: c.GetHeader("Accept-Language"),
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	result.ResumeToken = "" // Team checkouts are never accessible to an anonymous resume token.
	response.Success(c, result)
}

func (h *TeamWorkspaceHandler) ListRechargeOrders(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	after, limit, ok := teamPagination(c, "after")
	if !ok {
		return
	}
	orders, err := h.payment.ListTeamRechargeOrders(c.Request.Context(), team, actor, after, limit)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	presentations, err := h.payment.InvoiceOrderPresentations(c.Request.Context(), orders)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"items": sanitizePaymentOrdersForResponse(orders, presentations)})
}

func (h *TeamWorkspaceHandler) MutateWallet(siteAdmin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		in, ok := teamBody[service.TeamWalletMutation](c)
		if !ok {
			return
		}
		if !siteAdmin {
			if in.IdempotencyKey != "" {
				response.ErrorFrom(c, service.ErrTeamInvalid)
				return
			}
			in.IdempotencyKey = c.GetHeader("Idempotency-Key")
		}
		doc, err := h.repo.MutateWallet(c.Request.Context(), team, actor, siteAdmin, in)
		teamResult(c, doc, err, false)
	}
}

func (h *TeamWorkspaceHandler) ListProjects(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	after, limit, ok := teamPagination(c, "after")
	if !ok {
		return
	}
	rows, err := h.repo.Projects(c.Request.Context(), team, actor, after, limit)
	teamListResult(c, rows, err)
}

func (h *TeamWorkspaceHandler) Project(create, archive bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		var id int64
		var in service.TeamProjectInput
		if !create {
			id, ok = teamParam(c, "project_id")
			if !ok {
				return
			}
		}
		if !archive {
			in, ok = teamBody[service.TeamProjectInput](c)
			if !ok {
				return
			}
		}
		doc, err := h.repo.WriteProject(c.Request.Context(), team, actor, id, in, archive)
		teamResult(c, doc, err, create)
	}
}

func (h *TeamWorkspaceHandler) ListAudit(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	after, limit, ok := teamPagination(c, "after")
	if !ok {
		return
	}
	rows, err := h.repo.TeamAudit(c.Request.Context(), team, actor, after, limit)
	teamListResult(c, rows, err)
}

func (h *TeamWorkspaceHandler) SetGroups(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamGroupPolicyUpdate](c)
	if !ok {
		return
	}
	teamMutationResult(c, h.repo.SetGroupPolicy(c.Request.Context(), team, actor, in))
}

func (h *TeamWorkspaceHandler) SetBillingMode(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamBillingModeUpdate](c)
	if !ok {
		return
	}
	doc, err := h.repo.SetBillingMode(c.Request.Context(), team, actor, in)
	teamResult(c, doc, err, false)
}

func (h *TeamWorkspaceHandler) Report(view string) gin.HandlerFunc {
	return func(c *gin.Context) {
		team, actor, ok := teamRefs(c)
		if !ok {
			return
		}
		start, startErr := time.Parse(time.RFC3339, c.Query("start_at"))
		end, endErr := time.Parse(time.RFC3339, c.Query("end_at"))
		if startErr != nil || endErr != nil {
			response.ErrorFrom(c, service.ErrTeamInvalid)
			return
		}
		filter := service.TeamReportFilter{Start: start, End: end, View: view, Dimension: c.Query("dimension")}
		if view == "export" {
			err := h.repo.ExportReport(c.Request.Context(), team, actor, filter, func() io.Writer {
				c.Header("Content-Type", "text/csv; charset=utf-8")
				c.Header("Content-Disposition", `attachment; filename="team-usage.csv"`)
				c.Header("Cache-Control", "no-store")
				return c.Writer
			})
			if err != nil {
				if !c.Writer.Written() {
					response.ErrorFrom(c, err)
				} else {
					slog.Warn("team usage CSV stopped", "team_id", team, "error", err)
				}
			}
			return
		}
		doc, err := h.repo.Report(c.Request.Context(), team, actor, filter)
		teamResult(c, doc, err, false)
	}
}

func (h *TeamWorkspaceHandler) GetMyPreferences(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.TeamMemberPreferenceStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamNotFound)
		return
	}
	prefs, err := store.GetMyMemberPreferences(c.Request.Context(), team, actor)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, prefs)
}

func (h *TeamWorkspaceHandler) UpdateMyPreferences(c *gin.Context) {
	team, actor, ok := teamRefs(c)
	if !ok {
		return
	}
	in, ok := teamBody[service.TeamMemberPreferencesUpdate](c)
	if !ok {
		return
	}
	store, ok := h.repo.(service.TeamMemberPreferenceStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamNotFound)
		return
	}
	prefs, err := store.UpdateMyMemberPreferences(c.Request.Context(), team, actor, in)
	if response.ErrorFrom(c, err) {
		return
	}
	middleware.SetAuditAction(c, "team.member.preferences.update")
	response.Success(c, prefs)
}

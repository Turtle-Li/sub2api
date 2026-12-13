package handler

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type MembershipHandler struct {
	store      service.MembershipStore
	mediaCloud *service.MediaCloudService
}

func NewMembershipHandler(store service.MembershipStore) *MembershipHandler {
	return &MembershipHandler{store: store}
}

func (h *MembershipHandler) SetMediaCloud(mc *service.MediaCloudService) {
	if h == nil {
		return
	}
	h.mediaCloud = mc
}

// The self endpoint exposes just one recharge target. Never serialize the
// administrator's catalog, a manually assigned tier's price, or operator notes here.
type selfMembershipTier struct {
	Level                int    `json:"level"`
	DisplayName          string `json:"display_name"`
	ReferenceConcurrency *int   `json:"reference_concurrency"`
	BenefitNote          string `json:"benefit_note"`
	MediaStorageQuotaMB  *int   `json:"media_storage_quota_mb"`
	MediaRetentionDays   *int   `json:"media_retention_days"`
	MaxCustomVoices      *int   `json:"max_custom_voices"`
}

type selfMembership struct {
	Level                int                        `json:"level"`
	ManualLevel          *int                       `json:"manual_level"`
	TotalRecharged       float64                    `json:"total_recharged"`
	AccountConcurrency   int                        `json:"account_concurrency"`
	EffectiveConcurrency int                        `json:"effective_concurrency"`
	NextUpgrade          *service.MembershipUpgrade `json:"next_upgrade"`
	Tiers                []selfMembershipTier       `json:"tiers"`
}

func membershipForSelf(m *service.Membership) selfMembership {
	view := selfMembership{Level: m.Level, ManualLevel: m.ManualLevel, TotalRecharged: m.TotalRecharged,
		AccountConcurrency: m.AccountConcurrency, EffectiveConcurrency: m.ResolvedEffectiveConcurrency(),
		Tiers: make([]selfMembershipTier, 0, 2)}
	if m.ManualLevel == nil {
		view.NextUpgrade = m.NextUpgrade
	}
	for _, tier := range m.Tiers {
		if tier.Level == m.Level || (view.NextUpgrade != nil && tier.Level == view.NextUpgrade.Level) {
			view.Tiers = append(view.Tiers, selfMembershipTier{Level: tier.Level, DisplayName: tier.DisplayName,
				ReferenceConcurrency: tier.ReferenceConcurrency, BenefitNote: tier.BenefitNote,
				MediaStorageQuotaMB: tier.MediaStorageQuotaMB, MediaRetentionDays: tier.MediaRetentionDays, MaxCustomVoices: tier.MaxCustomVoices})
		}
	}
	return view
}

func (h *MembershipHandler) Mine(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	data, err := h.store.Get(c.Request.Context(), subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, membershipForSelf(data))
}

func (h *MembershipHandler) MediaCloudUsage(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	if h.mediaCloud == nil {
		response.Error(c, http.StatusServiceUnavailable, "个人云盘统计暂不可用")
		return
	}
	usage, err := h.mediaCloud.GetUserUsage(c.Request.Context(), subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, usage)
}

func membershipAdminActor(c *gin.Context) (actorID int64, ok bool) {
	subject, found := middleware.GetAuthSubjectFromContext(c)
	if !found {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	role, _ := middleware.GetUserRoleFromContext(c)
	if role != service.RoleAdmin || adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
		response.Forbidden(c, "Full administrator access required")
		return
	}
	return subject.UserID, true
}

func membershipAdminTarget(c *gin.Context) (userID, actorID int64, ok bool) {
	actorID, ok = membershipAdminActor(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid user ID")
		return 0, 0, false
	}
	return id, actorID, true
}

func (h *MembershipHandler) Catalog(c *gin.Context) {
	if _, ok := membershipAdminActor(c); !ok {
		return
	}
	data, err := h.store.Catalog(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}

func (h *MembershipHandler) PublishCatalog(c *gin.Context) {
	if _, ok := membershipAdminActor(c); !ok {
		return
	}
	// PUT replaces the whole catalog. Explicit null clears a number; a missing field is a malformed draft.
	var req struct {
		Revision int64 `json:"revision" binding:"gte=1"`
		Tiers    []struct {
			Level                *int            `json:"level" binding:"required"`
			DisplayName          *string         `json:"display_name" binding:"required"`
			BenefitNote          *string         `json:"benefit_note" binding:"required"`
			RequiredRecharge     json.RawMessage `json:"required_recharge" binding:"required"`
			ReferenceConcurrency json.RawMessage `json:"reference_concurrency" binding:"required"`
			MediaStorageQuotaMB  json.RawMessage `json:"media_storage_quota_mb"`
			MediaRetentionDays   json.RawMessage `json:"media_retention_days"`
			MaxCustomVoices      json.RawMessage `json:"max_custom_voices"`
		} `json:"tiers" binding:"len=7,dive"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32768)
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Provide the current revision and all fields of all seven tiers")
		return
	}
	var existingByLevel map[int]service.MembershipTier
	for _, row := range req.Tiers {
		if len(row.MediaStorageQuotaMB) == 0 || len(row.MediaRetentionDays) == 0 || len(row.MaxCustomVoices) == 0 {
			existing, err := h.store.Catalog(c.Request.Context())
			if response.ErrorFrom(c, err) {
				return
			}
			if existing != nil {
				existingByLevel = make(map[int]service.MembershipTier, len(existing.Tiers))
				for _, et := range existing.Tiers {
					existingByLevel[et.Level] = et
				}
			}
			break
		}
	}
	catalog := service.MembershipCatalog{Revision: req.Revision}
	for _, row := range req.Tiers {
		t := service.MembershipTier{Level: *row.Level, DisplayName: strings.TrimSpace(*row.DisplayName), BenefitNote: strings.TrimSpace(*row.BenefitNote)}
		if json.Unmarshal(row.RequiredRecharge, &t.RequiredRecharge) != nil || json.Unmarshal(row.ReferenceConcurrency, &t.ReferenceConcurrency) != nil {
			response.BadRequest(c, "Threshold and reference concurrency must be numbers or null")
			return
		}
		if len(row.MediaStorageQuotaMB) > 0 {
			if json.Unmarshal(row.MediaStorageQuotaMB, &t.MediaStorageQuotaMB) != nil {
				response.BadRequest(c, "Media storage quota must be an integer or null")
				return
			}
		} else if existing, ok := existingByLevel[t.Level]; ok {
			t.MediaStorageQuotaMB = existing.MediaStorageQuotaMB
		}
		if len(row.MediaRetentionDays) > 0 {
			if json.Unmarshal(row.MediaRetentionDays, &t.MediaRetentionDays) != nil {
				response.BadRequest(c, "Media retention days must be an integer or null")
				return
			}
		} else if existing, ok := existingByLevel[t.Level]; ok {
			t.MediaRetentionDays = existing.MediaRetentionDays
		}
		if len(row.MaxCustomVoices) > 0 {
			if json.Unmarshal(row.MaxCustomVoices, &t.MaxCustomVoices) != nil {
				response.BadRequest(c, "Custom voice limit must be an integer or null")
				return
			}
		} else if existing, ok := existingByLevel[t.Level]; ok {
			t.MaxCustomVoices = existing.MaxCustomVoices
		}
		catalog.Tiers = append(catalog.Tiers, t)
	}
	if err := catalog.Validate(); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	middleware.SetAuditAction(c, "admin.membership.catalog.publish")
	data, err := h.store.PublishCatalog(c.Request.Context(), catalog)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	middleware.SetAuditExtra(c, map[string]any{"membership_revision": data.Revision})
	response.Success(c, data)
}

func (h *MembershipHandler) AdminGet(c *gin.Context) {
	if id, _, ok := membershipAdminTarget(c); ok {
		data, err := h.store.Get(c.Request.Context(), id)
		adminMembershipResult(c, data, err)
	}
}

func (h *MembershipHandler) Assign(c *gin.Context) {
	id, actor, ok := membershipAdminTarget(c)
	if !ok {
		return
	}
	var req struct {
		Level  *int   `json:"level"`
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Level == nil || !service.ValidMembershipLevel(*req.Level) {
		response.BadRequest(c, "A valid membership level is required")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > 200 {
		response.BadRequest(c, "Provide a reason of 1 to 200 characters")
		return
	}
	middleware.SetAuditAction(c, "admin.membership.assign")
	middleware.SetAuditExtra(c, map[string]any{"membership_level": *req.Level})
	h.write(c, id, actor, req.Level, reason)
}

func (h *MembershipHandler) Restore(c *gin.Context) {
	if id, actor, ok := membershipAdminTarget(c); ok {
		middleware.SetAuditAction(c, "admin.membership.restore")
		h.write(c, id, actor, nil, "")
	}
}

func (h *MembershipHandler) write(c *gin.Context, userID, actorID int64, level *int, reason string) {
	data, err := h.store.SetOverride(c.Request.Context(), userID, actorID, level, reason)
	adminMembershipResult(c, data, err)
}

func adminMembershipResult(c *gin.Context, data *service.Membership, err error) {
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if data != nil {
		data.EffectiveConcurrency = data.ResolvedEffectiveConcurrency()
	}
	response.Success(c, struct {
		*service.Membership
		AssignmentReason *string `json:"assignment_reason,omitempty"`
	}{data, data.AssignmentReason})
}

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type InternalTokenValidator interface {
	ValidateToken(string) (*service.JWTClaims, error)
	RevokeSessionFamily(context.Context, string) error
}

type InternalUserReader interface {
	GetByID(context.Context, int64) (*service.User, error)
}

type InternalAuthSettings interface {
	IsBackendModeEnabled(context.Context) bool
	IsSessionBindingEnabled(context.Context) bool
}

type InternalMembershipReader interface {
	Get(context.Context, int64) (*service.Membership, error)
}

type InternalActivityToucher interface {
	TouchLastActiveForUser(context.Context, *service.User)
}

type InternalAuthHandler struct {
	tokens   InternalTokenValidator
	users    InternalUserReader
	settings InternalAuthSettings
	members  InternalMembershipReader
	activity InternalActivityToucher
	revoke   bool
}

func NewInternalAuthHandler(tokens InternalTokenValidator, users InternalUserReader, settings InternalAuthSettings, members InternalMembershipReader, activity InternalActivityToucher, revoke bool) *InternalAuthHandler {
	return &InternalAuthHandler{tokens: tokens, users: users, settings: settings, members: members, activity: activity, revoke: revoke}
}

type internalIntrospectRequest struct {
	Token     string `json:"token"`
	ClientIP  string `json:"client_ip"`
	UserAgent string `json:"user_agent"`
}

func readInternalIntrospectRequest(c *gin.Context) (internalIntrospectRequest, bool) {
	var request internalIntrospectRequest
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/json" || c.Request.Body == nil {
		return request, false
	}
	body := http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	defer func() { _ = body.Close() }()
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return request, false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return request, false
	}
	request.Token = strings.TrimSpace(request.Token)
	return request, request.Token != ""
}

func (h *InternalAuthHandler) Introspect(c *gin.Context) {
	fail := func(status int, code, message string) {
		c.AbortWithStatusJSON(status, gin.H{"active": false, "code": code, "message": message})
	}
	request, ok := readInternalIntrospectRequest(c)
	if !ok {
		fail(http.StatusBadRequest, "INVALID_REQUEST", "A valid JSON body token is required")
		return
	}
	if h == nil || h.tokens == nil || h.users == nil {
		fail(http.StatusServiceUnavailable, "INTERNAL_AUTH_UNAVAILABLE", "Internal authentication unavailable")
		return
	}
	ctx := c.Request.Context()
	claims, err := h.tokens.ValidateToken(request.Token)
	if err != nil {
		if errors.Is(err, service.ErrTokenExpired) {
			fail(http.StatusUnauthorized, "TOKEN_EXPIRED", "Token has expired")
		} else {
			fail(http.StatusUnauthorized, "INVALID_TOKEN", "Invalid token")
		}
		return
	}
	user, err := h.users.GetByID(ctx, claims.UserID)
	if err != nil {
		if errors.Is(err, service.ErrUserNotFound) {
			fail(http.StatusUnauthorized, "USER_NOT_FOUND", "User not found")
		} else {
			fail(http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load user")
		}
		return
	}
	if !user.IsActive() {
		fail(http.StatusUnauthorized, "USER_INACTIVE", "User account is not active")
		return
	}
	if claims.TokenVersion != user.TokenVersion {
		fail(http.StatusUnauthorized, "TOKEN_REVOKED", "Token has been revoked (password changed)")
		return
	}
	if h.settings != nil && h.settings.IsBackendModeEnabled(ctx) && user.Role != service.RoleAdmin {
		fail(http.StatusForbidden, "BACKEND_MODE", "Backend mode is enabled")
		return
	}
	if h.settings != nil && h.settings.IsSessionBindingEnabled(ctx) && claims.BindingHash != "" {
		if strings.TrimSpace(request.ClientIP) == "" || strings.TrimSpace(request.UserAgent) == "" {
			fail(http.StatusBadRequest, "CLIENT_CONTEXT_REQUIRED", "Client IP and User-Agent are required")
			return
		}
		if service.NormalizeSessionBinding(request.ClientIP, request.UserAgent).Hash() != claims.BindingHash {
			if h.revoke {
				_ = h.tokens.RevokeSessionFamily(ctx, claims.SessionID)
			}
			fail(http.StatusUnauthorized, "SESSION_BINDING_MISMATCH", "Session network fingerprint changed, please login again")
			return
		}
	}
	membershipLevel := 0
	if h.members != nil {
		membership, err := h.members.Get(ctx, user.ID)
		if err != nil || membership == nil {
			fail(http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load membership")
			return
		}
		membershipLevel = membership.Level
	}
	if h.activity != nil {
		h.activity.TouchLastActiveForUser(ctx, user)
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Sub2-User-Id", strconv.FormatInt(user.ID, 10))
	c.Header("X-Sub2-Role", user.Role)
	c.Header("X-Sub2-Membership-Level", strconv.Itoa(membershipLevel))
	if claims.SessionID != "" {
		c.Header("X-Sub2-Session-Id", claims.SessionID)
	}
	c.JSON(http.StatusOK, gin.H{
		"active": true, "user_id": user.ID, "role": user.Role, "membership_level": membershipLevel,
		"token_version": user.TokenVersion, "session_id": claims.SessionID, "concurrency": user.EffectiveConcurrency(),
		"restrict_public_groups": user.RestrictPublicGroups, "allowed_groups": user.AllowedGroups,
	})
}

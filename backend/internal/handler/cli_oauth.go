package handler

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type CLIOAuthHandler struct {
	oauth      *service.CLIOAuthService
	caps       *service.CreativeCapabilityService
	settings   *service.SettingService
	cfg        *config.Config
	skillCache cliSkillSiteCache
}

func NewCLIOAuthHandler(o *service.CLIOAuthService, caps *service.CreativeCapabilityService, settings *service.SettingService, cfg *config.Config) *CLIOAuthHandler {
	if o != nil && caps != nil {
		if vs, ok := o.PaidStore().(service.VoiceEnrollmentStore); ok {
			caps.SetVoiceStore(vs)
		}
	}
	return &CLIOAuthHandler{oauth: o, caps: caps, settings: settings, cfg: cfg}
}
func (h *CLIOAuthHandler) Service() *service.CLIOAuthService { return h.oauth }

// WalletAudioStudioTTSModels exposes the user's audio-wallet TTS catalog and live pricing
// so AudioStudioHandler.Catalog stays consistent with /cli/v1/capabilities and /audio/tts/quote.
func (h *CLIOAuthHandler) WalletAudioStudioTTSModels(ctx context.Context, user *service.User) ([]service.AudioStudioModel, error) {
	if h == nil || h.caps == nil || user == nil {
		return nil, nil
	}
	return h.caps.WalletAudioStudioTTSModels(ctx, user)
}

// MaxCustomVoicesForUser resolves a user's effective custom voice limit from
// membership tier rules (falling back to audio wallet config when membership is absent).
func (h *CLIOAuthHandler) MaxCustomVoicesForUser(ctx context.Context, userID int64) (int, error) {
	if h == nil || h.caps == nil || h.settings == nil {
		return -1, nil
	}
	w, err := h.settings.AudioStudioWalletConfig(ctx)
	if err != nil {
		return 0, err
	}
	return h.caps.MaxCustomVoices(ctx, userID, w)
}
func cliBase(raw string) (*url.URL, bool) {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return nil, false
	}
	local := cliLocalHost(u.Hostname())
	return u, u.Scheme == "https" || (u.Scheme == "http" && local)
}
func cliLocalHost(host string) bool { return host == "localhost" || net.ParseIP(host).IsLoopback() }
func (h *CLIOAuthHandler) configuredURLs(ctx context.Context) (front, api string, err error) {
	if h.cfg != nil {
		front = h.cfg.Server.FrontendURL
	}
	if h.settings != nil {
		if f := h.settings.GetFrontendURL(ctx); f != "" {
			front = f
		}
		values, err := h.settings.GetSettingsValues(ctx, []string{service.SettingKeyAPIBaseURL})
		if err != nil {
			return "", "", err
		}
		api = values[service.SettingKeyAPIBaseURL]
	}
	return front, api, nil
}

const defaultCLIBrandName = "TTAPI"

func (h *CLIOAuthHandler) configuredSiteName(ctx context.Context) string {
	if h.settings == nil {
		return ""
	}
	values, err := h.settings.GetSettingsValues(ctx, []string{service.SettingKeySiteName})
	if err != nil {
		return ""
	}
	return cliSiteName(values[service.SettingKeySiteName])
}

func cliSiteName(value string) string {
	rawName := strings.TrimSpace(value)
	if rawName == "" || strings.Contains(strings.ToLower(rawName), "sub2") || strings.EqualFold(rawName, "ttai") {
		return ""
	}
	return rawName
}

func (h *CLIOAuthHandler) cliBrandName(ctx context.Context) string {
	if siteName := h.configuredSiteName(ctx); siteName != "" {
		return siteName
	}
	return defaultCLIBrandName
}

func (h *CLIOAuthHandler) Metadata(c *gin.Context) {
	mcpOAuthNoStore(c)
	front, api, err := h.configuredURLs(c.Request.Context())
	if err != nil {
		mcpOAuthErrorResponse(c, 503, "server_error", "Cannot resolve the configured API origin")
		return
	}
	// Never reflect an arbitrary Host, Origin or forwarded header into token destinations.
	if front == "" {
		scheme := "http"
		if c.Request.TLS != nil {
			scheme = "https"
		}
		raw := scheme + "://" + c.Request.Host
		if u, ok := cliBase(raw); ok && u.Path == "" && (cliLocalHost(u.Hostname()) || (h.cfg != nil && u.Hostname() == h.cfg.Server.Host)) {
			front = raw
		} else if api != "" {
			if u, ok := cliBase(api); ok {
				front = u.Scheme + "://" + u.Host
			}
		}
	}
	f, ok := cliBase(front)
	if !ok {
		mcpOAuthErrorResponse(c, 503, "server_error", "Configure a trusted frontend URL")
		return
	}
	if api == "" {
		api = front
	}
	a, ok := cliBase(api)
	if !ok {
		mcpOAuthErrorResponse(c, 503, "server_error", "Configure a trusted API origin")
		return
	}
	origin := a.Scheme + "://" + a.Host
	f.Path = strings.TrimRight(f.Path, "/") + "/oauth/cli/authorize"
	f.RawPath = ""
	grantTypes := []string{"authorization_code", "refresh_token"}
	payload := gin.H{
		"resource": service.CLIResource, "client_id": service.CLIClientID,
		"authorization_endpoint": f.String(), "token_endpoint": origin + "/api/v1/cli/oauth/token",
		"revocation_endpoint":      origin + "/api/v1/cli/oauth/revoke",
		"response_types_supported": []string{"code"}, "grant_types_supported": grantTypes,
		"refresh_recovery_supported":       true,
		"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported": useraccess.SupportedScopes(),
	}
	if deviceEnabled, devErr := h.cliDeviceFlowEnabled(c.Request.Context()); devErr == nil && deviceEnabled {
		payload["device_authorization_endpoint"] = origin + "/api/v1/cli/oauth/device"
		payload["grant_types_supported"] = append(grantTypes, service.CLIOAuthDeviceGrantType)
	}
	payload["site_name"] = h.cliBrandName(c.Request.Context())
	c.JSON(200, payload)
}
func cliPublicForm(c *gin.Context) (url.Values, bool) {
	mcpOAuthNoStore(c)
	if c.Request.URL.RawQuery != "" {
		mcpOAuthErrorResponse(c, 400, "invalid_request", "Send OAuth parameters in the form body only")
		return nil, false
	}
	form, ok := mcpOAuthReadForm(c)
	if !ok {
		return nil, false
	}
	if len(c.Request.Header.Values("Authorization")) != 0 || form.Has("client_secret") {
		mcpOAuthErrorResponse(c, http.StatusBadRequest, "invalid_client", "Only public clients using token_endpoint_auth_method=none are supported")
		return nil, false
	}
	return form, true
}
func (h *CLIOAuthHandler) Token(c *gin.Context) {
	form, ok := cliPublicForm(c)
	if !ok {
		return
	}
	input := service.CLIOAuthTokenInput{
		GrantType: form.Get("grant_type"), ClientID: form.Get("client_id"), Code: form.Get("code"),
		RedirectURI: form.Get("redirect_uri"), CodeVerifier: form.Get("code_verifier"),
		RefreshToken: form.Get("refresh_token"), DeviceCode: form.Get("device_code"),
		RefreshAttemptID: form.Get("refresh_attempt_id"),
		Resource:         form.Get("resource"), Scope: form.Get("scope"),
	}
	if input.GrantType == service.CLIOAuthDeviceGrantType {
		// Strict parameter allowlist for RFC 8628 device_code token exchange.
		for key := range form {
			switch key {
			case "grant_type", "client_id", "device_code", "resource":
			default:
				mcpOAuthErrorResponse(c, http.StatusBadRequest, "invalid_request", "Unsupported parameter for device_code grant type")
				return
			}
		}
		enabled, devErr := h.cliDeviceFlowEnabled(c.Request.Context())
		if devErr != nil {
			mcpOAuthErrorResponse(c, http.StatusServiceUnavailable, "temporarily_unavailable", "Cannot verify device authorization availability")
			return
		}
		if !enabled {
			mcpOAuthErrorResponse(c, http.StatusBadRequest, "unsupported_grant_type", "Device authorization is currently disabled")
			return
		}
	}
	result, err := h.oauth.Token(c.Request.Context(), input)
	if cliOAuthHandleError(c, err, true) {
		return
	}
	c.JSON(http.StatusOK, result)
}

func (h *CLIOAuthHandler) RevokeToken(c *gin.Context) {
	form, ok := cliPublicForm(c)
	if !ok {
		return
	}
	if cliOAuthHandleError(c, h.oauth.RevokeToken(c.Request.Context(), form.Get("client_id"), form.Get("token")), true) {
		return
	}
	c.JSON(http.StatusOK, gin.H{})
}

func (h *CLIOAuthHandler) Preview(c *gin.Context) {
	mcpOAuthNoStore(c)
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		response.BadRequest(c, "Malformed OAuth query")
		return
	}
	for _, values := range query {
		if len(values) != 1 {
			response.BadRequest(c, "Repeated OAuth parameters are not supported")
			return
		}
	}
	input := service.CLIOAuthAuthorizeInput{
		ResponseType: query.Get("response_type"), ClientID: query.Get("client_id"), RedirectURI: query.Get("redirect_uri"),
		Scope: query.Get("scope"), State: query.Get("state"), CodeChallenge: query.Get("code_challenge"),
		CodeChallengeMethod: query.Get("code_challenge_method"), Resource: query.Get("resource"), DeviceName: query.Get("device_name"),
	}
	consent, err := h.oauth.Preview(c.Request.Context(), subject.UserID, input)
	if cliOAuthHandleError(c, err, false) {
		return
	}
	consent.ClientName = h.cliBrandName(c.Request.Context()) + " CLI"
	response.Success(c, consent)
}

func (h *CLIOAuthHandler) Decide(c *gin.Context) {
	mcpOAuthNoStore(c)
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	var input service.CLIOAuthConsentInput
	if !mcpOAuthReadJSON(c, &input, true) {
		return
	}
	redirect, err := h.oauth.Decide(c.Request.Context(), subject.UserID, input)
	if cliOAuthHandleError(c, err, false) {
		return
	}
	middleware.SetAuditAction(c, "user.cli.authorize")
	response.Success(c, gin.H{"redirect_url": redirect})
}

func (h *CLIOAuthHandler) ListGrants(c *gin.Context) {
	mcpOAuthNoStore(c)
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	grants, err := h.oauth.ListGrants(c.Request.Context(), subject.UserID)
	if response.ErrorFrom(c, err) {
		return
	}
	brandClient := h.cliBrandName(c.Request.Context()) + " CLI"
	for _, g := range grants {
		if g != nil && (strings.TrimSpace(g.ClientName) == "" || strings.Contains(strings.ToLower(g.ClientName), "sub2") || strings.EqualFold(strings.TrimSpace(g.ClientName), "TTAI CLI")) {
			g.ClientName = brandClient
		}
	}
	response.Success(c, grants)
}

func (h *CLIOAuthHandler) RevokeGrant(c *gin.Context) {
	mcpOAuthNoStore(c)
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	if response.ErrorFrom(c, h.oauth.RevokeGrant(c.Request.Context(), subject.UserID, c.Param("id"))) {
		return
	}
	middleware.SetAuditAction(c, "user.cli.revoke")
	response.Success(c, gin.H{"revoked": true})
}

func cliOAuthHandleError(c *gin.Context, err error, protocol bool) bool {
	if err == nil {
		return false
	}
	var oauthErr *service.CLIOAuthError
	if errors.As(err, &oauthErr) {
		if protocol {
			mcpOAuthErrorResponse(c, http.StatusBadRequest, oauthErr.Code, oauthErr.Description)
		} else {
			response.ErrorWithDetails(c, 400, oauthErr.Description, oauthErr.Code, nil)
		}
	} else if protocol {
		mcpOAuthErrorResponse(c, http.StatusInternalServerError, "server_error", "OAuth request could not be completed")
	} else {
		response.ErrorFrom(c, err)
	}
	return true
}

func (h *CLIOAuthHandler) Me(c *gin.Context) {
	p := middleware.GetCLIPrincipal(c)
	u, g := p.User, p.Grant
	payload := gin.H{
		"user_id":           u.ID,
		"email_masked":      service.MaskEmail(u.Email),
		"username":          u.Username,
		"balance":           u.Balance,
		"frozen_balance":    u.FrozenBalance,
		"balance_scope":     "personal",
		"permanent_balance": u.Balance,
		"bonus_balance":     u.BonusBalance,
		"currency":          service.PricingCurrencyCNY,
		"grant_id":          g.ID,
		"device_name":       g.DeviceName,
		"scopes":            g.Scopes,
		"expires_at":        g.ExpiresAt,
		"billing_mode":      "personal",
	}
	var activeTeam *service.ActiveCLITeamProfile
	var teamStore service.CLITeamBillingStore
	if ts, ok := h.oauth.PaidStore().(service.CLITeamBillingStore); ok {
		teamStore = ts
		if team, err := service.PeekActiveCLITeamProfile(c.Request.Context(), teamStore, u.ID); err == nil && team != nil {
			activeTeam = team
			payload["billing_mode"] = "team"
			payload["team_id"] = team.TeamID
			payload["team_name"] = team.TeamName
			payload["team_role"] = team.NormalizedMemberRole()
			payload["cli_personal_fallback"] = team.PersonalFallback
		}
	}
	payload["billing_context"] = buildCLIMeBillingContext(c.Request.Context(), teamStore, u, activeTeam)
	response.Success(c, payload)
}
func (h *CLIOAuthHandler) Capabilities(c *gin.Context) {
	modules, err := service.NormalizeCapabilityModules(c.Query("module"))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	detail := strings.ToLower(strings.TrimSpace(c.Query("detail")))
	if detail != "" && detail != "full" && detail != "compact" {
		response.BadRequest(c, "detail must be 'full' or 'compact'")
		return
	}
	caps, err := h.caps.ForUserWithOptions(c.Request.Context(), middleware.GetCLIPrincipal(c).User, service.CapabilityQueryOptions{
		Modules: modules,
		Compact: detail == "compact",
	})
	if err != nil {
		response.ErrorWithDetails(c, 503, "Creative capabilities are temporarily unavailable", "CLI_CAPABILITIES_UNAVAILABLE", nil)
		return
	}
	release, skill := h.cliReleaseSummary(c.Request.Context(), cliRequestVersion(c))
	caps["cli_release"] = release
	caps["skill"] = skill
	latest, _ := release["latest_version"].(string)
	minVer, _ := release["min_version"].(string)
	sv, _ := skill["version"].(string)
	setCLIVersionResponseHeaders(c, latest, minVer, sv)
	c.Header("Cache-Control", "no-store")
	response.Success(c, caps)
}

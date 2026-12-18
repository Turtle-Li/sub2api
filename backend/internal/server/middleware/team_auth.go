package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type teamGatewayAuthorizer interface {
	AuthorizeTeamGatewayKey(context.Context, *service.APIKey, []string) (*service.APIKey, error)
}

type teamGatewayBudgetChecker interface {
	CheckTeamGatewayBudget(context.Context, *service.APIKey) error
}

type teamGatewayGate struct{}

var teamGate teamGatewayGate

func (g teamGatewayGate) AdmitAPIKey(c *gin.Context, key *service.APIKey, auth any) (*service.APIKey, bool) {
	return g.ResolveAPIKey(c, key, auth, nil, true, false)
}

func abortTeamGate(c *gin.Context, googleError bool, status int, code, message string) {
	if googleError {
		abortWithGoogleError(c, status, message)
		return
	}
	AbortWithError(c, status, code, message)
}

// ResolveAPIKey resolves the effective billing principal and team snapshot for an authenticated API key:
//   - Legacy principal-owned team keys (sk-team-...): strict team admission, fail closed.
//   - Unified user-owned keys with mode="personal": pure personal wallet & personal concurrency.
//   - Unified user-owned keys with mode="team": strict team admission, fail closed (never silently bills personal).
//   - Unified user-owned keys with mode="team_then_personal": tries team wallet first; if the team is
//     unavailable/disabled/insufficient/over-budget/unsupported on this endpoint, falls back smoothly
//     to the owner's personal wallet and personal concurrency.
func (teamGatewayGate) ResolveAPIKey(
	c *gin.Context,
	key *service.APIKey,
	auth any,
	cfg *config.Config,
	skipBilling bool,
	googleError bool,
) (*service.APIKey, bool) {
	var headers []string
	for name, values := range c.Request.Header {
		switch strings.ToLower(name) {
		case "x-sub2-project", "x-team-project":
			headers = append(headers, values...)
			delete(c.Request.Header, name)
		case "x-sub2-cost-center", "x-cost-center":
			delete(c.Request.Header, name)
		}
	}

	if key == nil {
		return nil, true
	}

	legacyTeam := key.IsLegacyPrincipalTeamKey()
	mode := key.EffectiveWalletBillingMode()

	if !legacyTeam && mode == service.WalletBillingModePersonal {
		if key.Team == nil && key.TeamAttribution == nil && key.OwnerUser == nil && (key.OwnerUserID == 0 || key.OwnerUserID == key.UserID) {
			return key, true
		}
		return key.CloneForPersonalBilling(), true
	}

	bundleEndpoint, bundleSupported := service.ClassifyBundleEndpoint(c.Request.Method, c.Request.URL.Path)
	bundleTeamAllowed := key.IsBundleCredential && bundleSupported && (bundleEndpoint.Directory || bundleEndpoint.Scope == "audio_speech" || bundleEndpoint.Scope == "audio_transcriptions")
	routeAllowed := teamGatewayRouteAllowed(c) || bundleTeamAllowed

	// Strict team path: legacy sk-team- keys and unified team-only keys.
	if legacyTeam || mode == service.WalletBillingModeTeam {
		if key.IsBundleCredential && bundleSupported && bundleEndpoint.Async {
			abortTeamGate(c, googleError, http.StatusForbidden, "TEAM_ASYNC_MEDIA_NOT_SUPPORTED", "团队 API Key 不支持异步媒体。")
			return nil, false
		}
		if key.Team == nil || (!legacyTeam && key.TeamPrincipalUser == nil) || !routeAllowed {
			if !routeAllowed {
				abortTeamGate(c, googleError, http.StatusForbidden, "TEAM_ENDPOINT_NOT_SUPPORTED", "此端点不支持团队 API Key。")
			} else {
				abortTeamGate(c, googleError, http.StatusForbidden, "TEAM_POLICY_DENIED", "团队、成员或 API Key 已停用，或当前账号已不在有效团队中。")
			}
			return nil, false
		}
		authorizer, ok := auth.(teamGatewayAuthorizer)
		if !ok {
			abortTeamGate(c, googleError, http.StatusForbidden, "TEAM_POLICY_DENIED", "无法验证团队 API Key。")
			return nil, false
		}
		candidate := key
		if !legacyTeam {
			candidate = key.CloneForTeamBilling()
		}
		resolved, err := authorizer.AuthorizeTeamGatewayKey(c.Request.Context(), candidate, headers)
		if err != nil {
			abortTeamGate(c, googleError, infraerrors.Code(err), infraerrors.Reason(err), infraerrors.Message(err))
			return nil, false
		}
		return resolved, true
	}

	// Unified "team_then_personal" mode: try team first, fall back cleanly to personal wallet on
	// any team unavailability, unsupported endpoint, insufficient team balance, exhausted seat, or budget cap.
	fallbackPersonal := func() (*service.APIKey, bool) {
		return key.CloneForPersonalBilling(), true
	}
	if cfg != nil && cfg.RunMode == config.RunModeSimple {
		return fallbackPersonal()
	}
	if key.Team == nil || key.TeamPrincipalUser == nil {
		return fallbackPersonal()
	}
	if (key.IsBundleCredential && bundleSupported && bundleEndpoint.Async) || !routeAllowed {
		return fallbackPersonal()
	}
	authorizer, ok := auth.(teamGatewayAuthorizer)
	if !ok {
		return fallbackPersonal()
	}
	candidate := key.CloneForTeamBilling()
	resolved, err := authorizer.AuthorizeTeamGatewayKey(c.Request.Context(), candidate, headers)
	if err != nil {
		if errors.Is(err, service.ErrInvalidTeamProject) {
			abortTeamGate(c, googleError, infraerrors.Code(err), infraerrors.Reason(err), infraerrors.Message(err))
			return nil, false
		}
		return fallbackPersonal()
	}

	if !skipBilling {
		if resolved.IsSeatSubscriptionKey() {
			if err := checkAPIKeyTeamSubscriptionFunding(c.Request.Context(), resolved, auth); err != nil {
				return fallbackPersonal()
			}
		} else {
			bal, balErr := apiKeyAdmissionBalance(c, resolved, auth)
			if balErr != nil || apiKeyBalanceBelowAuthThreshold(bal, cfg) {
				return fallbackPersonal()
			}
			if checker, ok := auth.(teamGatewayBudgetChecker); ok {
				if budgetErr := checker.CheckTeamGatewayBudget(c.Request.Context(), resolved); budgetErr != nil {
					return fallbackPersonal()
				}
			}
		}
	}

	return resolved, true
}

// Compare registered route patterns, not a path prefix. Wildcard routes must
// additionally name each supported operation; future operations fail closed.
func teamGatewayRouteAllowed(c *gin.Context) bool {
	path := c.FullPath()
	method := c.Request.Method
	for _, prefix := range []string{"/antigravity/v1beta", "/v1beta"} {
		if rest, ok := strings.CutPrefix(path, prefix+"/"); ok {
			switch rest {
			case "models", "models/:model":
				return method == http.MethodGet
			case "models/*modelAction":
				model, action, found := strings.Cut(strings.TrimPrefix(c.Param("modelAction"), "/"), ":")
				return method == http.MethodPost && found && service.IsSafeGeminiModelPathSegment(model) &&
					(action == "generateContent" || action == "streamGenerateContent")
			default:
				return false
			}
		}
	}
	if path == "/antigravity/models" || path == "/v1/sub2api/billing" || path == "/backend-api/codex/models" {
		return method == http.MethodGet
	}
	for _, prefix := range []string{"/backend-api/codex", "/antigravity/v1", "/openai/v1", "/v1"} {
		if rest, ok := strings.CutPrefix(path, prefix+"/"); ok {
			path = "/" + rest
			break
		}
	}
	switch path {
	case "/models", "/models/:model", "/usage":
		return method == http.MethodGet
	case "/responses":
		return method == http.MethodPost || method == http.MethodGet
	case "/responses/*subpath":
		return method == http.MethodPost && c.Param("subpath") == "/compact"
	case "/messages", "/chat/completions", "/completions", "/embeddings", "/images/generations", "/images/edits":
		return method == http.MethodPost
	}
	return false
}

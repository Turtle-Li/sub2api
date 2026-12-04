package middleware

import (
	"context"
	"net/http"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type teamGatewayAuthorizer interface {
	AuthorizeTeamGatewayKey(context.Context, *service.APIKey, []string) (*service.APIKey, error)
}

type teamGatewayGate struct{}

var teamGate teamGatewayGate

func (teamGatewayGate) AdmitAPIKey(c *gin.Context, key *service.APIKey, auth any) (*service.APIKey, bool) {
	strip := func() {
		for name := range c.Request.Header {
			switch strings.ToLower(name) {
			case "x-sub2-project", "x-team-project", "x-sub2-cost-center", "x-cost-center":
				delete(c.Request.Header, name)
			}
		}
	}
	if !key.IsTeamCredential() {
		strip()
		return key, true
	}
	if key.Team == nil || !teamGatewayRouteAllowed(c) {
		AbortWithError(c, http.StatusForbidden, "TEAM_ENDPOINT_NOT_SUPPORTED", "此端点不支持团队 API Key。")
		return nil, false
	}
	authorizer, ok := auth.(teamGatewayAuthorizer)
	if !ok {
		AbortWithError(c, http.StatusForbidden, "TEAM_POLICY_DENIED", "无法验证团队 API Key。")
		return nil, false
	}
	var headers []string
	for name, values := range c.Request.Header {
		if strings.EqualFold(name, "X-Sub2-Project") || strings.EqualFold(name, "X-Team-Project") {
			headers = append(headers, values...)
		}
	}
	strip()
	resolved, err := authorizer.AuthorizeTeamGatewayKey(c.Request.Context(), key, headers)
	if err != nil {
		AbortWithError(c, infraerrors.Code(err), infraerrors.Reason(err), infraerrors.Message(err))
		return nil, false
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

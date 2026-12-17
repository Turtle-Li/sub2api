package middleware

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/useraccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type cliAuthenticator interface {
	Authenticate(context.Context, string) (*service.CLIPrincipal, error)
}

const cliPrincipalKey = "cli_oauth_principal"

func GetCLIPrincipal(c *gin.Context) *service.CLIPrincipal {
	v, _ := c.Get(cliPrincipalKey)
	p, _ := v.(*service.CLIPrincipal)
	return p
}

// Media handlers can replace cache headers when writing a thumbnail or a 304.
// Enforce the delegated cache policy at the actual header commit as well.
type cliWriter struct{ gin.ResponseWriter }

func (w cliWriter) private()                    { w.Header().Set("Cache-Control", "private, no-store") }
func (w cliWriter) WriteHeader(status int)      { w.private(); w.ResponseWriter.WriteHeader(status) }
func (w cliWriter) WriteHeaderNow()             { w.private(); w.ResponseWriter.WriteHeaderNow() }
func (w cliWriter) Write(b []byte) (int, error) { w.private(); return w.ResponseWriter.Write(b) }
func (w cliWriter) WriteString(s string) (int, error) {
	w.private()
	return w.ResponseWriter.WriteString(s)
}
func (w cliWriter) Flush() { w.private(); w.ResponseWriter.Flush() }
func CLIOAuthAuth(auth cliAuthenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		w := cliWriter{c.Writer}
		w.private()
		c.Writer = w
		vals := c.Request.Header.Values("Authorization")
		if len(vals) == 1 {
			kind, raw, _ := strings.Cut(vals[0], " ")
			if strings.EqualFold(kind, "Bearer") && service.HasCLIAccessTokenPrefix(raw) {
				p, err := auth.Authenticate(c.Request.Context(), raw)
				if err != nil && !errors.Is(err, service.ErrCLIOAuthInvalidToken) {
					AbortWithError(c, 503, "CLI_AUTH_UNAVAILABLE", "CLI authentication unavailable")
					return
				}
				if err == nil && p != nil && p.User != nil && p.Grant != nil && service.IsSupportedCLIResource(p.Grant.Resource) {
					u, g := p.User, p.Grant
					c.Set(cliPrincipalKey, p)
					c.Set(string(ContextKeyUser), AuthSubject{UserID: u.ID, Concurrency: u.EffectiveConcurrency(), AllowedGroups: u.AllowedGroups, RestrictPublicGroups: u.RestrictPublicGroups})
					c.Set(string(ContextKeyUserRole), u.Role)
					c.Set(ContextKeyAuthEmail, u.Email)
					c.Set(ContextKeySessionID, "cli:"+g.ID)
					c.Set("auth_method", service.AuditAuthMethodCLIOAuth)
					SetAuditExtra(c, map[string]any{"grant_id": g.ID, "scopes": strings.Join(g.Scopes, " ")})
					c.Next()
					return
				}
			}
		}
		c.Header("WWW-Authenticate", `Bearer error="invalid_token"`)
		AbortWithError(c, 401, "INVALID_CLI_TOKEN", "A valid CLI access token is required")
	}
}
func RequireCLIScope(id string) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := GetCLIPrincipal(c)
		if p == nil || p.Grant == nil || !slices.Contains(useraccess.SupportedScopes(), id) || !slices.Contains(p.Grant.Scopes, id) {
			AbortWithError(c, 403, "CLI_SCOPE_REQUIRED", "Missing required CLI scope: "+id)
			return
		}
		c.Next()
	}
}

func CLIBackendMode(blocked func(context.Context) (bool, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if blocked == nil {
			AbortWithError(c, 503, "CLI_POLICY_UNAVAILABLE", "Site access policy unavailable")
			return
		}
		disabled, err := blocked(c.Request.Context())
		if err != nil {
			AbortWithError(c, 503, "CLI_POLICY_UNAVAILABLE", "Site access policy unavailable")
			return
		}
		if disabled {
			AbortWithError(c, 403, "CLI_BACKEND_MODE", "User self-service is disabled")
			return
		}
		c.Next()
	}
}
func (p *PanelRateLimiter) CLI() gin.HandlerFunc {
	return p.cliBudget("cli:", 120)
}
func (p *PanelRateLimiter) CLIPaid() gin.HandlerFunc {
	return p.cliBudget("cli:paid:", 8)
}

// CLIDevicePreview enforces strict fail-close per-user (5/min) and per-IP (20/min)
// rate limits on device user_code lookups to prevent brute-force guessing.
func (p *PanelRateLimiter) CLIDevicePreview() gin.HandlerFunc {
	return p.cliDeviceBrowserBudget("cli:device:preview:", 5, 20)
}

// CLIDeviceDecide enforces strict fail-close per-user (10/min) rate limits on
// device authorization decisions.
func (p *PanelRateLimiter) CLIDeviceDecide() gin.HandlerFunc {
	return p.cliDeviceBrowserBudget("cli:device:decide:", 10, 0)
}

func (p *PanelRateLimiter) cliDeviceBrowserBudget(prefix string, userLimit, ipLimit int) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := GetAuthSubjectFromContext(c)
		if p == nil || p.limiter == nil || !ok || subject.UserID <= 0 {
			AbortWithError(c, http.StatusServiceUnavailable, "CLI_LIMIT_UNAVAILABLE", "CLI device authorization rate limiter unavailable")
			return
		}
		res, err := p.limiter.Allow(c.Request.Context(), prefix+"user:"+strconv.FormatInt(subject.UserID, 10), userLimit, panelRateLimitWindow)
		if err != nil {
			AbortWithError(c, http.StatusServiceUnavailable, "CLI_LIMIT_UNAVAILABLE", "CLI device authorization rate limiter unavailable")
			return
		}
		if !res.Allowed {
			abortPanelRateLimited(c, res.RetryAfter)
			return
		}
		if ipLimit > 0 {
			if ipKey := normalizeCLIDeviceRateLimitIP(SecurityClientIP(c)); ipKey != "" {
				ipRes, ipErr := p.limiter.Allow(c.Request.Context(), prefix+"ip:"+ipKey, ipLimit, panelRateLimitWindow)
				if ipErr != nil {
					AbortWithError(c, http.StatusServiceUnavailable, "CLI_LIMIT_UNAVAILABLE", "CLI device authorization rate limiter unavailable")
					return
				}
				if !ipRes.Allowed {
					abortPanelRateLimited(c, ipRes.RetryAfter)
					return
				}
			}
		}
		c.Next()
	}
}

func normalizeCLIDeviceRateLimitIP(clientIP string) string {
	if !isPubliclyRoutableClientIP(clientIP) {
		return ""
	}
	ip := net.ParseIP(clientIP)
	if ip == nil {
		return ""
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	// Group IPv6 addresses into /64 prefixes to prevent rotating host bits.
	mask := net.CIDRMask(64, 128)
	return ip.Mask(mask).String() + "/64"
}
func (p *PanelRateLimiter) cliBudget(prefix string, limit int) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := GetCLIPrincipal(c)
		if p == nil || p.limiter == nil || principal == nil {
			AbortWithError(c, 503, "CLI_LIMIT_UNAVAILABLE", "CLI request budget unavailable")
			return
		}
		for _, key := range []string{"user:" + strconv.FormatInt(principal.User.ID, 10), "grant:" + principal.Grant.ID} {
			r, e := p.limiter.Allow(c.Request.Context(), prefix+key, limit, panelRateLimitWindow)
			if e != nil {
				AbortWithError(c, 503, "CLI_LIMIT_UNAVAILABLE", "CLI request budget unavailable")
				return
			}
			if !r.Allowed {
				abortPanelRateLimited(c, r.RetryAfter)
				return
			}
		}
		c.Next()
	}
}

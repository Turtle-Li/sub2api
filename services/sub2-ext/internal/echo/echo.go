package echo

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
	"github.com/gin-gonic/gin"
)

const Scope = "echo:proxy"

func Register(r gin.IRoutes, verify hmacauth.Verifier, core *coreclient.Client) {
	signed := verify.Authenticate(hmacauth.Policy{Service: config.BridgeService, Scope: Scope, RequireAssertion: true})
	handle := func(c *gin.Context) {
		a, _ := assertion.Get(c)
		// The smoke endpoint returns only a narrow identity summary, not billing or group metadata.
		result := gin.H{"authed": a.Authed, "user_id": a.UserID, "role": a.Role, "restricted_admin": a.RestrictedAdmin}
		if c.Query("call_core_introspect") == "true" {
			var input struct {
				Token string `json:"token"`
			}
			ua := c.Request.UserAgent()
			digest := sha256.Sum256([]byte(ua))
			body := http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
			defer func() { _ = body.Close() }()
			decoder := json.NewDecoder(body)
			decoder.DisallowUnknownFields()
			if !a.Authed || core == nil || decoder.Decode(&input) != nil || !errors.Is(decoder.Decode(new(any)), io.EOF) || input.Token == "" || hex.EncodeToString(digest[:]) != a.UASHA256 {
				c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"code": "INTROSPECTION_INPUT_REQUIRED"}})
				return
			}
			// The token must be provided explicitly in the JSON body for this self-test; the
			// public bridge never forwards the inbound Authorization header or Cookie.
			identity, err := core.Introspect(c.Request.Context(), input.Token, a.ClientIP, ua)
			if err != nil {
				// Bad caller input must not look like a failed extension and trip Core's breaker.
				var upstream *coreclient.HTTPError
				if errors.As(err, &upstream) {
					switch upstream.Code {
					case "INVALID_REQUEST", "CLIENT_CONTEXT_REQUIRED":
						c.JSON(400, gin.H{"error": gin.H{"code": "INTROSPECTION_INPUT_REQUIRED"}})
						return
					case "INVALID_TOKEN", "TOKEN_EXPIRED", "TOKEN_REVOKED", "SESSION_BINDING_MISMATCH", "USER_NOT_FOUND", "USER_INACTIVE":
						c.JSON(401, gin.H{"error": gin.H{"code": "INTROSPECTION_TOKEN_INVALID"}})
						return
					case "BACKEND_MODE":
						c.JSON(403, gin.H{"error": gin.H{"code": "INTROSPECTION_FORBIDDEN"}})
						return
					}
				}
				c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"code": "INTROSPECTION_FAILED"}})
				return
			}
			if identity.UserID != a.UserID || identity.Role != a.Role {
				c.JSON(403, gin.H{"error": gin.H{"code": "INTROSPECTION_FORBIDDEN"}})
				return
			}
			result["core_introspection"] = gin.H{"active": identity.Active, "user_id": identity.UserID, "role": identity.Role}
		}
		c.JSON(http.StatusOK, result)
	}
	r.GET("/api/v1/ext-echo/public", signed, handle)
	r.POST("/api/v1/ext-echo/user", signed, assertion.RequireUser(), handle)
	r.POST("/api/v1/ext-echo/admin", signed, assertion.RequireFullAdmin(), handle)
}

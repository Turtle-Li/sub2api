package hmacauth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/gin-gonic/gin"
)

type NonceStore interface {
	Claim(context.Context, string, string, time.Duration) (bool, error)
}
type Verifier struct {
	Credentials func() (map[string]config.Credential, error)
	Nonces      NonceStore
	Window      time.Duration
	TTL         time.Duration
	Now         func() time.Time
	Rejected    func(reason string)
}

type Policy struct {
	Service          string
	Scope            string
	RequireAssertion bool
	ForbidActor      bool
	ErrorMessage     bool
	PublicError      bool
}

func (v Verifier) Authenticate(policy Policy) gin.HandlerFunc {
	now := v.Now
	if now == nil {
		now = time.Now
	}
	return func(c *gin.Context) {
		reject := func(status int, code, reason string) {
			if v.Rejected != nil {
				v.Rejected(reason)
			}
			c.Header("Cache-Control", "private, no-store")
			c.Header(RejectedHeader, reason)
			if policy.PublicError {
				c.AbortWithStatusJSON(status, gin.H{"code": status, "reason": code, "message": http.StatusText(status)})
				return
			}
			failure := gin.H{"code": code}
			if policy.ErrorMessage {
				failure["message"] = http.StatusText(status)
			}
			c.AbortWithStatusJSON(status, gin.H{"error": failure})
		}
		unauthorized := func(reason string) { reject(401, "INTERNAL_AUTH_INVALID", reason) }
		f, ok := readFields(c.Request.Header)
		if !ok || !safeURI(c.Request) {
			unauthorized("format")
			return
		}
		ts, _ := strconv.ParseInt(f.timestamp, 10, 64)
		// Integer arithmetic includes both boundary seconds; the nonce outlives the last admissible second.
		window := int64(v.Window / time.Second)
		current := now().Unix()
		if ts < current-window || ts > current+window {
			unauthorized("timestamp")
			return
		}
		if v.Credentials == nil {
			reject(503, "INTERNAL_AUTH_UNAVAILABLE", "credential_store")
			return
		}
		creds, err := v.Credentials()
		if err != nil {
			reject(503, "INTERNAL_AUTH_UNAVAILABLE", "credential_store")
			return
		}
		cred, ok := creds[f.service]
		if !ok || len(cred.Secret) < 32 {
			unauthorized("signature")
			return
		}
		var body []byte
		if c.Request.Body != nil {
			limited := http.MaxBytesReader(c.Writer, c.Request.Body, config.MaxRequestBody)
			defer func() { _ = limited.Close() }()
			body, err = io.ReadAll(limited)
			if err != nil {
				var large *http.MaxBytesError
				if errors.As(err, &large) {
					reject(413, "PAYLOAD_TOO_LARGE", "body")
				} else {
					reject(400, "INVALID_REQUEST", "body")
				}
				return
			}
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		canonical := Canonical(c.Request.Method, c.Request.RequestURI, f.timestamp, f.nonce, f.service, f.actor, body)
		signature, _ := hex.DecodeString(f.signature[3:])
		currentMatch := hmac.Equal(signature, mac(canonical, cred.Secret))
		previousMatch := cred.PreviousSecret != "" && hmac.Equal(signature, mac(canonical, cred.PreviousSecret))
		if !currentMatch && !previousMatch {
			unauthorized("signature")
			return
		}
		var a assertion.ExtAssertion
		if policy.ForbidActor && (f.hasAssertion || f.actor != "") {
			unauthorized("unexpected_actor")
			return
		}
		if f.hasAssertion || policy.RequireAssertion || strings.HasPrefix(f.actor, "a1:") {
			if !f.hasAssertion || !hmac.Equal([]byte(f.actor), []byte(assertion.Binding(f.assertion))) {
				unauthorized("assertion_binding")
				return
			}
			a, err = assertion.Parse(f.assertion)
			if err != nil {
				unauthorized("assertion_payload")
				return
			}
		}
		if policy.Scope == "" || (policy.Service != "" && f.service != policy.Service) || !slices.Contains(cred.Scopes, policy.Scope) {
			reject(403, "INTERNAL_SCOPE_FORBIDDEN", "scope")
			return
		}
		if v.Nonces == nil {
			reject(503, "INTERNAL_AUTH_UNAVAILABLE", "nonce_store")
			return
		}
		ttl := max(v.TTL, time.Duration(ts+window+1-current)*time.Second)
		claimed, err := v.Nonces.Claim(c.Request.Context(), f.service, f.nonce, ttl)
		if err != nil {
			reject(503, "INTERNAL_AUTH_UNAVAILABLE", "nonce_store")
			return
		}
		if !claimed {
			reject(401, "INTERNAL_REPLAY_DETECTED", "replay")
			return
		}
		if f.hasAssertion {
			assertion.SetVerified(c, a)
		}
		c.Header("Cache-Control", "private, no-store")
		c.Next()
	}
}

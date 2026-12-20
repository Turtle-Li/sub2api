package middleware

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

var dispatchNonce = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

func DispatchAuth(d *service.DispatchRuntime) gin.HandlerFunc {
	return func(c *gin.Context) {
		r := c.Request
		p := adminaccess.FromContext(r.Context())
		if p == nil && c.GetString("auth_method") == "jwt" && r.Method == http.MethodGet && !strings.Contains(c.FullPath(), "/dispatch/publications/") {
			c.Next()
			return
		}
		if p == nil || p.Policy.FullAccess {
			abortDispatch(c, 403, "DISPATCH_FULL_ACCESS_FORBIDDEN", "Dedicated dispatch key required")
			return
		}
		if !adminaccess.RouteAllowed(p.Policy, r.Method, c.FullPath()) {
			AbortWithError(c, 403, "FORBIDDEN", "Dispatch permission required")
			return
		}
		ts, nonce := r.Header.Get("X-Dispatch-Timestamp"), r.Header.Get("X-Dispatch-Nonce")
		sec, err := strconv.ParseInt(ts, 10, 64)
		now := time.Now().Unix()
		if err != nil || strconv.FormatInt(sec, 10) != ts || sec < now-60 || sec > now+60 {
			abortDispatch(c, 401, "DISPATCH_SIGNATURE_EXPIRED", "Expired dispatch timestamp")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, r.Body, 2<<20))
		if err != nil {
			AbortWithError(c, 400, "INVALID_REQUEST", "Invalid body")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		hash := sha256.Sum256(body)
		secret := os.Getenv("DISPATCH_HMAC_SECRET")
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = io.WriteString(mac, strings.Join([]string{strings.ToUpper(r.Method), r.URL.RequestURI(), ts, nonce, hex.EncodeToString(hash[:])}, "\n"))
		if secret == "" || !dispatchNonce.MatchString(nonce) || !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(r.Header.Get("X-Dispatch-Signature"))) {
			abortDispatch(c, 401, "DISPATCH_SIGNATURE_INVALID", "Invalid dispatch signature")
			return
		}
		if d == nil || !d.ClaimNonce(r.Context(), nonce) {
			abortDispatch(c, 401, "DISPATCH_NONCE_REPLAY", "Dispatch nonce unavailable")
			return
		}
		c.Next()
	}
}

func abortDispatch(c *gin.Context, status int, reason, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"code": status, "reason": reason, "message": msg})
}

package middleware

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/internalrequest"
	"github.com/gin-gonic/gin"
)

type InternalNonceStore interface {
	Claim(ctx context.Context, service, nonce string, ttl time.Duration) (bool, error)
}

type InternalCredentialProvider interface {
	ReadInternalCredentials() (map[string]config.InternalServiceCredential, error)
}

type InternalCaller struct {
	Service    string
	Scopes     []string
	OnBehalfOf string
}

const internalCallerKey = "sub2.internal_caller"

const (
	InternalRewardsScope = "rewards:operate"
	InternalMonitorScope = "monitor:operate"
	InternalShopScope    = "shop:operate"
)

func AbortInternalRewardsError(c *gin.Context, status int, code, message string) {
	AbortInternalOperationError(c, status, code, message)
}

func AbortInternalOperationError(c *gin.Context, status int, code, message string) {
	c.Header("Cache-Control", "private, no-store")
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code, "message": message}})
}

func GetInternalCaller(c *gin.Context) (InternalCaller, bool) {
	value, _ := c.Get(internalCallerKey)
	caller, ok := value.(InternalCaller)
	return caller, ok
}

type InternalHMAC struct {
	credentials InternalCredentialProvider
	nonces      InternalNonceStore
	allowed     []netip.Prefix
	allowedErr  error
	skew        int64
	ttl         time.Duration
	now         func() time.Time
}

func NewInternalHMAC(cfg config.InternalAPIConfig, credentials InternalCredentialProvider, nonces InternalNonceStore) *InternalHMAC {
	allowed, err := cfg.ParseAllowedCIDRs()
	return &InternalHMAC{credentials: credentials, nonces: nonces, allowed: allowed, allowedErr: err,
		skew: int64(cfg.MaxTimestampSkewSec), ttl: time.Duration(cfg.NonceTTLSec) * time.Second, now: time.Now}
}

var (
	internalTimestampPattern = regexp.MustCompile(`^[0-9]{10}$`)
	internalNoncePattern     = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
	internalSignaturePattern = regexp.MustCompile(`^v1=[0-9a-f]{64}$`)
)

type internalAuthHeaders struct {
	service, timestamp, nonce, signature, onBehalfOf string
}

func readInternalAuthHeaders(header http.Header) (internalAuthHeaders, bool) {
	var result internalAuthHeaders
	for _, field := range []struct {
		name  string
		value *string
	}{
		{"X-Sub2-Service", &result.service}, {"X-Sub2-Timestamp", &result.timestamp},
		{"X-Sub2-Nonce", &result.nonce}, {"X-Sub2-Signature", &result.signature},
		{"X-Sub2-On-Behalf-Of", &result.onBehalfOf},
	} {
		values := header.Values(field.name)
		if len(values) > 1 {
			return result, false
		}
		if len(values) == 1 {
			*field.value = values[0]
		}
	}
	return result, config.ValidInternalServiceName(result.service) && internalTimestampPattern.MatchString(result.timestamp) &&
		internalNoncePattern.MatchString(result.nonce) && internalSignaturePattern.MatchString(result.signature) &&
		len(result.onBehalfOf) <= 64 && !strings.ContainsAny(result.onBehalfOf, "\r\n")
}

func (a *InternalHMAC) allowsPeer(remoteAddr string) bool {
	if a.allowedErr != nil {
		return false
	}
	if len(a.allowed) == 0 {
		return true
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && slices.ContainsFunc(a.allowed, func(prefix netip.Prefix) bool {
		return prefix.Contains(addr.WithZone("")) || prefix.Contains(addr.Unmap())
	})
}

// InternalHMACAuth validates the complete signed request before claiming its nonce.
func (a *InternalHMAC) InternalHMACAuth(requiredScope string) gin.HandlerFunc {
	abort := AbortWithError
	limit := int64(1 << 20)
	limitMessage := "Request body exceeds 1 MiB"
	if requiredScope == InternalRewardsScope || requiredScope == InternalMonitorScope || requiredScope == InternalShopScope {
		abort = AbortInternalOperationError
		limit = extBridgeBodyLimit - 1
		limitMessage = "Request body must be smaller than 1 MiB"
	}
	return func(c *gin.Context) {
		unavailable := func() {
			abort(c, http.StatusServiceUnavailable, "INTERNAL_AUTH_UNAVAILABLE", "Internal authentication unavailable")
		}
		unauthorized := func() {
			abort(c, http.StatusUnauthorized, "INTERNAL_AUTH_FAILED", "Internal authentication failed")
		}
		if !a.allowsPeer(c.Request.RemoteAddr) {
			abort(c, http.StatusForbidden, "INTERNAL_IP_FORBIDDEN", "Internal peer not allowed")
			return
		}
		headers, ok := readInternalAuthHeaders(c.Request.Header)
		if !ok {
			unauthorized()
			return
		}
		if a.credentials == nil {
			unavailable()
			return
		}
		services, err := a.credentials.ReadInternalCredentials()
		if err != nil {
			unavailable()
			return
		}
		credential, ok := services[headers.service]
		if !ok || credential.Enabled == nil || !*credential.Enabled {
			unauthorized()
			return
		}
		timestamp, err := strconv.ParseInt(headers.timestamp, 10, 64)
		now := a.now().Unix()
		if err != nil || timestamp < now-a.skew || timestamp > now+a.skew {
			unauthorized()
			return
		}
		rawURI := c.Request.RequestURI
		if rawURI == "" {
			rawURI = c.Request.URL.RequestURI()
		}
		rawPath, _, _ := strings.Cut(rawURI, "?")
		if strings.ContainsAny(rawURI, "\r\n") || invalidInternalPath(rawPath) {
			abort(c, http.StatusBadRequest, "INVALID_REQUEST_URI", "Invalid request URI")
			return
		}
		body := c.Request.Body
		if body == nil {
			body = http.NoBody
		}
		limited := http.MaxBytesReader(c.Writer, body, limit)
		defer func() { _ = limited.Close() }()
		rawBody, err := io.ReadAll(limited)
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				abort(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", limitMessage)
			} else {
				abort(c, http.StatusBadRequest, "INVALID_REQUEST", "Cannot read request body")
			}
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(rawBody))
		canonical := canonicalInternalRequest(c.Request.Method, rawURI, headers, rawBody)
		signature, err := hex.DecodeString(strings.TrimPrefix(headers.signature, "v1="))
		if err != nil || !validInternalSignature(canonical, signature, credential) {
			unauthorized()
			return
		}
		if !slices.Contains(credential.Scopes, requiredScope) && !slices.Contains(credential.Scopes, "*") {
			abort(c, http.StatusForbidden, "INTERNAL_SCOPE_FORBIDDEN", "Internal scope not granted")
			return
		}
		if a.nonces == nil {
			unavailable()
			return
		}
		claimed, err := a.nonces.Claim(c.Request.Context(), headers.service, headers.nonce, a.ttl)
		if err != nil {
			unavailable()
			return
		}
		if !claimed {
			abort(c, http.StatusUnauthorized, "INTERNAL_REPLAY_DETECTED", "Internal request replay detected")
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.Set(internalCallerKey, InternalCaller{Service: headers.service, Scopes: slices.Clone(credential.Scopes), OnBehalfOf: headers.onBehalfOf})
		c.Next()
	}
}

func invalidInternalPath(path string) bool {
	path = strings.ToLower(path)
	return strings.Contains(path, "..") ||
		strings.Contains(path, "//") ||
		strings.Contains(path, "\\") ||
		strings.Contains(path, "%2e") ||
		strings.Contains(path, "%2f") ||
		strings.Contains(path, "%5c")
}

func canonicalInternalRequest(method, rawURI string, headers internalAuthHeaders, body []byte) string {
	return internalrequest.Canonical(method, rawURI, headers.timestamp, headers.nonce, headers.service, headers.onBehalfOf, body)
}

func validInternalSignature(canonical string, signature []byte, credential config.InternalServiceCredential) bool {
	matches := func(secret string) bool {
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(canonical))
		return hmac.Equal(signature, mac.Sum(nil))
	}
	current := matches(credential.Secret)
	previous := credential.PreviousSecret != "" && matches(credential.PreviousSecret)
	return current || previous
}

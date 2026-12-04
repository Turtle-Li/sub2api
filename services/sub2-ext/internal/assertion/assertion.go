package assertion

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"regexp"

	"github.com/gin-gonic/gin"
)

const Header = "X-Sub2-Ext-Assertion"
const contextKey = "sub2.ext_assertion"
const MaxHeaderSize = 32 << 10

type ExtAssertion struct {
	V                  int               `json:"v"`
	Authed             bool              `json:"authed"`
	UserID             int64             `json:"user_id"`
	Role               string            `json:"role"`
	RestrictedAdmin    bool              `json:"restricted_admin"`
	MembershipLevel    int               `json:"membership_level"`
	TotalRecharged     string            `json:"total_recharged"`
	MembershipTierName string            `json:"membership_tier_name"`
	AllowedGroupIDs    []int64           `json:"allowed_group_ids"`
	GroupRates         map[int64]float64 `json:"group_rates"`
	ClientIP           string            `json:"client_ip"`
	UASHA256           string            `json:"ua_sha256"`
}

func Binding(headerVal string) string {
	digest := sha256.Sum256([]byte(headerVal))
	return "a1:" + base64.RawURLEncoding.EncodeToString(digest[:])
}

func EncodeExtAssertion(a ExtAssertion) (headerVal, onBehalfOf string, err error) {
	b, err := json.Marshal(a)
	if err != nil {
		return "", "", err
	}
	headerVal = base64.RawURLEncoding.EncodeToString(b)
	return headerVal, Binding(headerVal), nil
}

var amount = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
var errInvalid = errors.New("invalid extension assertion")

func Parse(raw string) (ExtAssertion, error) {
	var a ExtAssertion
	if raw == "" || len(raw) > MaxHeaderSize {
		return a, errInvalid
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil {
		return a, errInvalid
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil || !errors.Is(d.Decode(new(any)), io.EOF) || !uniqueIdentityFields(b) {
		return a, errInvalid
	}
	if a.V != 1 || a.MembershipLevel < 0 || !amount.MatchString(a.TotalRecharged) {
		return a, errInvalid
	}
	if a.ClientIP != "" {
		if _, err := netip.ParseAddr(a.ClientIP); err != nil {
			return a, errInvalid
		}
	}
	ua, err := hex.DecodeString(a.UASHA256)
	if err != nil || len(ua) != 32 || hex.EncodeToString(ua) != a.UASHA256 {
		return a, errInvalid
	}
	if a.Authed {
		if a.UserID <= 0 || (a.Role != "user" && a.Role != "admin") || (a.RestrictedAdmin && a.Role != "admin") {
			return a, errInvalid
		}
	} else if a.UserID != 0 || a.Role != "" || a.RestrictedAdmin || a.MembershipLevel != 0 || a.TotalRecharged != "0.00" || a.MembershipTierName != "" || len(a.AllowedGroupIDs) > 0 || len(a.GroupRates) > 0 {
		return a, errInvalid
	}
	return a, nil
}

func uniqueIdentityFields(b []byte) bool {
	d := json.NewDecoder(bytes.NewReader(b))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return false
		}
		name, ok := key.(string)
		if !ok || seen[name] {
			return false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return false
		}
		switch name {
		case "allowed_group_ids", "group_rates":
		case "v", "authed", "user_id", "role", "restricted_admin", "membership_level", "total_recharged", "membership_tier_name", "client_ip", "ua_sha256":
			if bytes.Equal(value, []byte("null")) {
				return false
			}
		default:
			return false
		}
		seen[name] = true
	}
	return seen["v"] && seen["authed"] && seen["user_id"] && seen["role"] && seen["restricted_admin"]
}

// SetVerified is called only after HMAC, scope and nonce checks succeed.
func SetVerified(c *gin.Context, a ExtAssertion) { c.Set(contextKey, a) }
func Get(c *gin.Context) (ExtAssertion, bool) {
	v, _ := c.Get(contextKey)
	a, ok := v.(ExtAssertion)
	return a, ok
}

func RequireAuthed() gin.HandlerFunc {
	return guard(func(a ExtAssertion) bool { return a.Authed && a.UserID > 0 }, http.StatusUnauthorized, "AUTH_REQUIRED")
}
func RequireUser() gin.HandlerFunc {
	return guard(func(a ExtAssertion) bool { return a.Authed && a.UserID > 0 && (a.Role == "user" || a.Role == "admin") }, http.StatusUnauthorized, "AUTH_REQUIRED")
}
func RequireFullAdmin() gin.HandlerFunc {
	return guard(func(a ExtAssertion) bool { return a.Authed && a.UserID > 0 && a.Role == "admin" && !a.RestrictedAdmin }, http.StatusForbidden, "FULL_ADMIN_REQUIRED")
}
func guard(test func(ExtAssertion) bool, status int, code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		a, ok := Get(c)
		if !ok || !test(a) {
			c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code}})
			return
		}
		c.Next()
	}
}

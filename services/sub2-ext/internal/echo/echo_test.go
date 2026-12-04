package echo

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSignedEchoRoutes(t *testing.T) {
	key := strings.Repeat("a", 32)
	r := gin.New()
	v := hmacauth.Verifier{Credentials: func() (map[string]config.Credential, error) {
		return map[string]config.Credential{config.BridgeService: {Keys: config.Keys{Secret: key}, Scopes: []string{Scope}}}, nil
	}, Nonces: &hmacauth.MemNonceStore{}, Window: time.Minute, TTL: 2 * time.Minute}
	Register(r, v, nil)
	for _, tc := range []struct {
		path, method, role string
		restricted         bool
		status             int
	}{
		{"public", "GET", "", false, 200}, {"user", "POST", "", false, 401}, {"user", "POST", "user", false, 200}, {"admin", "POST", "user", false, 403}, {"admin", "POST", "admin", false, 200}, {"admin", "POST", "admin", true, 403},
	} {
		a := assertion.ExtAssertion{V: 1, TotalRecharged: "0.00", Role: tc.role, RestrictedAdmin: tc.restricted}
		if tc.role != "" {
			a.Authed = true
			a.UserID = 42
		}
		digest := sha256.Sum256(nil)
		a.UASHA256 = hex.EncodeToString(digest[:])
		raw, actor, err := assertion.EncodeExtAssertion(a)
		require.NoError(t, err)
		req := httptest.NewRequest(tc.method, "/api/v1/ext-echo/"+tc.path, nil)
		require.NoError(t, hmacauth.Sign(req, nil, config.BridgeService, actor, raw, key, time.Now()))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, w.Body.String())
	}
}

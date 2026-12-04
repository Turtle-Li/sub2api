package assertion

import (
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestParseStrictIdentity(t *testing.T) {
	a := ExtAssertion{V: 1, Authed: true, UserID: 42, Role: "admin", RestrictedAdmin: true, TotalRecharged: "0.00", ClientIP: "2001:db8::42", UASHA256: strings.Repeat("f", 64)}
	raw, actor, err := EncodeExtAssertion(a)
	require.NoError(t, err)
	require.Len(t, actor, 46)
	actual, err := Parse(raw)
	require.NoError(t, err)
	require.Equal(t, a, actual)
	plain, err := base64.RawURLEncoding.DecodeString(raw)
	require.NoError(t, err)
	for _, replacement := range []string{`"restricted_admin":null`, `"restricted_admin":false,"restricted_admin":true`, `"RESTRICTED_ADMIN":true`, `"restricted_admin":"true"`, `"extra_flag":false`} {
		invalid := strings.Replace(string(plain), `"restricted_admin":true`, replacement, 1)
		_, err = Parse(base64.RawURLEncoding.EncodeToString([]byte(invalid)))
		require.Error(t, err)
	}
	a.Authed = false
	raw, _, err = EncodeExtAssertion(a)
	require.NoError(t, err)
	_, err = Parse(raw)
	require.Error(t, err)
}

func TestPermissionGuards(t *testing.T) {
	for _, tc := range []struct {
		name        string
		a           *ExtAssertion
		user, admin int
	}{
		{"missing", nil, 401, 403}, {"anonymous", &ExtAssertion{}, 401, 403},
		{"user", &ExtAssertion{Authed: true, UserID: 1, Role: "user"}, 204, 403},
		{"full", &ExtAssertion{Authed: true, UserID: 1, Role: "admin"}, 204, 204},
		{"restricted", &ExtAssertion{Authed: true, UserID: 1, Role: "admin", RestrictedAdmin: true}, 204, 403},
		{"bad id", &ExtAssertion{Authed: true, Role: "admin"}, 401, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Use(func(c *gin.Context) {
				if tc.a != nil {
					SetVerified(c, *tc.a)
				}
				c.Next()
			})
			done := func(c *gin.Context) { c.Status(204) }
			r.GET("/authed", RequireAuthed(), done)
			r.GET("/user", RequireUser(), done)
			r.GET("/admin", RequireFullAdmin(), done)
			for path, status := range map[string]int{"/authed": tc.user, "/user": tc.user, "/admin": tc.admin} {
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
				require.Equal(t, status, w.Code, path)
			}
		})
	}
}

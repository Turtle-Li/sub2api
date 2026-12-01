package admin

import (
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestMembershipAdminListFilter(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		restricted  bool
		status      int
	}{
		{"standard", "?membership_level=0", false, 200},
		{"invalid", "?membership_level=7", false, 400},
		{"restricted-filter", "?membership_level=0", true, 403},
		{"restricted-list", "", true, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &listUsersFilterStub{}
			h := NewUserHandler(stub, nil, nil, nil, nil, nil, nil)
			r := gin.New()
			r.GET("/users", h.List)
			req := httptest.NewRequest("GET", "/users"+tc.query, nil)
			if tc.restricted {
				req = req.WithContext(adminaccess.WithPrincipal(req.Context(), &adminaccess.Principal{}))
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code)
			if tc.status == 200 {
				require.Equal(t, !tc.restricted, stub.captured.IncludeMembership)
				if tc.query != "" {
					require.NotNil(t, stub.captured.MembershipLevel)
					require.Zero(t, *stub.captured.MembershipLevel)
				}
			}
		})
	}
}

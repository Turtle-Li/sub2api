package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type billingModeStore struct {
	service.TeamWorkspaceStore
	actor, team int64
	input       service.TeamBillingModeUpdate
	err         error
}

func (s *billingModeStore) SetBillingMode(_ context.Context, team, actor int64, in service.TeamBillingModeUpdate) (json.RawMessage, error) {
	s.actor, s.team, s.input = actor, team, in
	return json.RawMessage(`{"id":123,"billing_mode":"balance"}`), s.err
}

func TestTeamBillingModeAdminRoute(t *testing.T) {
	for _, tc := range []struct {
		name, auth, body string
		stepUp           bool
		storeError       error
		status           int
		code             string
	}{
		{"admin session required", "admin_api_key", `{"billing_mode":"balance"}`, true, nil, 403, "TEAM_FORBIDDEN"},
		{"step up required", "jwt", `{"billing_mode":"balance"}`, false, nil, 401, "step-up"},
		{"invalid payload", "jwt", `{"billing_mode":"balance","other":true}`, true, nil, 400, "TEAM_INVALID_INPUT"},
		{"active cycle conflict", "jwt", `{"billing_mode":"balance","reason":"expired contract"}`, true, service.ErrTeamSubscriptionActiveCycleExists, 409, "TEAM_SUBSCRIPTION_ACTIVE_CYCLE_EXISTS"},
		{"success", "jwt", `{"billing_mode":"balance","reason":"expired contract"}`, true, nil, 200, `"billing_mode":"balance"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &billingModeStore{err: tc.storeError}
			router := gin.New()
			admin := router.Group("/api/v1/admin", func(c *gin.Context) {
				c.Set("auth_method", tc.auth)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 456})
			})
			registerTeamAdminRoutes(admin, handler.NewTeamWorkspaceHandler(store, nil, nil, nil), func(c *gin.Context) {
				if !tc.stepUp {
					c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "step-up"})
				}
			})
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodPatch, "/api/v1/admin/teams/123/billing-mode", strings.NewReader(tc.body)))
			require.Equal(t, tc.status, w.Code)
			require.Contains(t, w.Body.String(), tc.code)
			if tc.status == 200 || tc.status == 409 {
				require.EqualValues(t, 123, store.team)
				require.EqualValues(t, 456, store.actor)
				require.Equal(t, service.TeamBillingModeUpdate{BillingMode: service.TeamBillingBalance, Reason: "expired contract"}, store.input)
			} else {
				require.Zero(t, store.team)
			}
		})
	}
}

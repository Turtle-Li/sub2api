//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type cliMeTeamStore struct {
	service.CLIOAuthRepository
	service.CLIPaidStore
}

func (*cliMeTeamStore) FindActiveCLITeam(_ context.Context, userID int64) (*service.ActiveCLITeamProfile, error) {
	return &service.ActiveCLITeamProfile{UserID: userID, TeamID: 12, TeamName: "studio", PrincipalUserID: 7}, nil
}
func (*cliMeTeamStore) ReadCLITeamLiveSpend(context.Context, *service.ActiveCLITeamProfile) (service.CLITeamLiveSpendSnapshot, error) {
	panic("/me must not query the team principal's private wallet")
}

func TestCLIOAuthMeKeepsPersonalWalletSeparateFromTeam(t *testing.T) {
	user := &service.User{ID: 612789, Balance: 10, FrozenBalance: 3, BonusBalance: 2}
	defer service.InvalidateCLITeamBillingCache(user.ID)
	h := NewCLIOAuthHandler(service.NewCLIOAuthService(&cliMeTeamStore{}, nil), nil, nil, nil)
	r := gin.New()
	r.GET("/me", middleware.CLIOAuthAuth(&ccJourneyCLI{user: user}), h.Me)
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer s2cli_at_test")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code, w.Body.String())
	var body struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	for k, v := range map[string]any{"billing_mode": "team", "team_id": 12., "balance_scope": "personal", "balance": 10., "permanent_balance": 10., "frozen_balance": 3., "bonus_balance": 2.} {
		require.Equal(t, v, body.Data[k], k)
	}
	require.NotContains(t, body.Data, "total_balance")
}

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
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

type cliMeTeamStore struct {
	service.CLIOAuthRepository
	service.CLIPaidStore
	profile  *service.ActiveCLITeamProfile
	live     service.CLITeamLiveSpendSnapshot
	personal map[int64]float64
}

func (s *cliMeTeamStore) FindActiveCLITeam(_ context.Context, _ int64) (*service.ActiveCLITeamProfile, error) {
	return s.profile, nil
}

func (s *cliMeTeamStore) ReadCLITeamLiveSpend(_ context.Context, _ *service.ActiveCLITeamProfile) (service.CLITeamLiveSpendSnapshot, error) {
	return s.live, nil
}

func (s *cliMeTeamStore) CanFundCLI(_ context.Context, userID int64, amount float64, _ bool) (bool, error) {
	return s.personal[userID] >= amount, nil
}

type stubMeWalletInflight struct{ val decimal.Decimal }

func (s stubMeWalletInflight) ReadInflightBalance(context.Context, int64) (decimal.Decimal, error) {
	return s.val, nil
}

type stubMeBudgetInflight struct{ vals []decimal.Decimal }

func (s stubMeBudgetInflight) ReadTeamBudgetInflight(_ context.Context, _ int64, dims []service.TeamBudgetDimension) ([]decimal.Decimal, error) {
	if len(s.vals) == len(dims) {
		return s.vals, nil
	}
	return make([]decimal.Decimal, len(dims)), nil
}

func callCLIMe(t *testing.T, store *cliMeTeamStore, user *service.User) (map[string]any, string) {
	t.Helper()
	service.InvalidateCLITeamBillingCache(user.ID)
	t.Cleanup(func() { service.InvalidateCLITeamBillingCache(user.ID) })
	h := NewCLIOAuthHandler(service.NewCLIOAuthService(store, nil), nil, nil, nil)
	r := gin.New()
	r.GET("/me", middleware.CLIOAuthAuth(&ccJourneyCLI{user: user}), h.Me)
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer s2cli_at_test")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	return body.Data, w.Body.String()
}

func TestCLIOAuthMeKeepsPersonalWalletSeparateFromTeam(t *testing.T) {
	restore := service.SetCLITeamInflightReadersForTest(stubMeBudgetInflight{}, stubMeWalletInflight{})
	t.Cleanup(restore)

	user := &service.User{ID: 612789, Balance: 0, FrozenBalance: 0, BonusBalance: 0}
	store := &cliMeTeamStore{
		profile: &service.ActiveCLITeamProfile{
			UserID:          user.ID,
			TeamID:          12,
			TeamName:        "studio",
			PrincipalUserID: 7,
			MemberRole:      "member",
			MemberDailyCap:  100,
			TeamDailyCap:    9999.99,
		},
		live: service.CLITeamLiveSpendSnapshot{
			TeamBalance:      8888.88,
			MemberDailySpend: 20,
			TeamDailySpend:   4321.5,
		},
	}

	data, raw := callCLIMe(t, store, user)
	for k, v := range map[string]any{
		"billing_mode":          "team",
		"team_id":               12.,
		"team_name":             "studio",
		"team_role":             "member",
		"cli_personal_fallback": false,
		"balance_scope":         "personal",
		"balance":               0.,
		"permanent_balance":     0.,
		"frozen_balance":        0.,
		"bonus_balance":         0.,
	} {
		require.Equal(t, v, data[k], k)
	}
	require.NotContains(t, data, "total_balance")

	// Never leak the team principal's wallet balance or team-wide cap/spend numbers.
	require.NotContains(t, raw, "8888")
	require.NotContains(t, raw, "9999")
	require.NotContains(t, raw, "4321")

	ctxObj, ok := data["billing_context"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "team", ctxObj["payer"])
	require.Equal(t, false, ctxObj["personal_balance_required"])
	require.Equal(t, true, ctxObj["team_wallet_eligible"])
	require.Equal(t, service.CLITeamWalletStatusAvailable, ctxObj["team_wallet_status"])
	require.Contains(t, ctxObj["note"], "个人余额为 0 属正常现象")

	mb, ok := ctxObj["member_budget"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, 100., mb["daily_cap"])
	require.Equal(t, 80., mb["daily_remaining"])
	require.Nil(t, mb["monthly_cap"])
	require.Equal(t, false, mb["exhausted"])
}

func TestCLIOAuthMeBillingContextEdgeCases(t *testing.T) {
	restore := service.SetCLITeamInflightReadersForTest(stubMeBudgetInflight{}, stubMeWalletInflight{})
	t.Cleanup(restore)

	t.Run("empty team balance gives role-aware hint without exposing amounts", func(t *testing.T) {
		user := &service.User{ID: 612790, Balance: 0}
		store := &cliMeTeamStore{
			profile: &service.ActiveCLITeamProfile{
				UserID:          user.ID,
				TeamID:          15,
				TeamName:        "创意组",
				PrincipalUserID: 9,
				MemberRole:      "member",
			},
			live: service.CLITeamLiveSpendSnapshot{TeamBalance: 0},
		}
		data, _ := callCLIMe(t, store, user)
		ctxObj := data["billing_context"].(map[string]any)
		require.Equal(t, "team", ctxObj["payer"])
		require.Equal(t, false, ctxObj["personal_balance_required"])
		require.Equal(t, service.CLITeamWalletStatusEmpty, ctxObj["team_wallet_status"])
		require.Contains(t, ctxObj["note"], "请联系团队管理员充值")

		store.profile.MemberRole = "owner"
		dataOwner, _ := callCLIMe(t, store, user)
		ctxOwner := dataOwner["billing_context"].(map[string]any)
		require.Contains(t, ctxOwner["note"], "请前往「团队工作区」为团队充值")
	})

	t.Run("empty team balance with personal fallback switches payer to personal", func(t *testing.T) {
		user := &service.User{ID: 612791, Balance: 25}
		store := &cliMeTeamStore{
			profile: &service.ActiveCLITeamProfile{
				UserID:           user.ID,
				TeamID:           16,
				TeamName:         "研发组",
				PrincipalUserID:  9,
				MemberRole:       "member",
				PersonalFallback: true,
			},
			live: service.CLITeamLiveSpendSnapshot{TeamBalance: 0},
		}
		data, _ := callCLIMe(t, store, user)
		ctxObj := data["billing_context"].(map[string]any)
		require.Equal(t, "personal", ctxObj["payer"])
		require.Equal(t, true, ctxObj["personal_balance_required"])
		require.Equal(t, service.CLITeamWalletStatusEmpty, ctxObj["team_wallet_status"])
	})

	t.Run("seat subscription without wallet overage marks team_wallet_eligible false", func(t *testing.T) {
		user := &service.User{ID: 612792, Balance: 0}
		store := &cliMeTeamStore{
			profile: &service.ActiveCLITeamProfile{
				UserID:          user.ID,
				TeamID:          17,
				TeamName:        "席位团队",
				PrincipalUserID: 9,
				BillingMode:     service.TeamBillingSeat,
				OveragePolicy:   service.TeamOverageBlock,
			},
		}
		data, _ := callCLIMe(t, store, user)
		ctxObj := data["billing_context"].(map[string]any)
		require.Equal(t, false, ctxObj["team_wallet_eligible"])
		require.Equal(t, service.CLITeamWalletStatusNotEligible, ctxObj["team_wallet_status"])
		require.Contains(t, ctxObj["note"], "席位订阅模式")
	})

	t.Run("quote billing evaluation produces friendly payload for sufficient and insufficient team funds", func(t *testing.T) {
		store := &cliMeTeamStore{
			profile: &service.ActiveCLITeamProfile{
				UserID:          612793,
				TeamID:          20,
				TeamName:        "视频团队",
				PrincipalUserID: 10,
				MemberRole:      "member",
			},
			live: service.CLITeamLiveSpendSnapshot{TeamBalance: 50},
		}
		service.InvalidateCLITeamBillingCache(612793)
		t.Cleanup(func() { service.InvalidateCLITeamBillingCache(612793) })

		evalOK, err := evaluateCLIQuoteFunding(context.Background(), store, 612793, 12, false, "minimax-h3")
		require.NoError(t, err)
		bOK := buildCLIQuoteBillingPayload(evalOK, "permanent_balance_only")
		require.Equal(t, "team", bOK["payer"])
		require.Equal(t, true, bOK["sufficient"])
		require.Equal(t, "视频团队", bOK["team_name"])
		require.Contains(t, bOK["message"], "无需个人余额")

		store.live.TeamBalance = 2
		evalLow, err := evaluateCLIQuoteFunding(context.Background(), store, 612793, 12, false, "minimax-h3")
		require.NoError(t, err)
		bLow := buildCLIQuoteBillingPayload(evalLow, "permanent_balance_only")
		require.Equal(t, "team", bLow["payer"])
		require.Equal(t, false, bLow["sufficient"])
		require.Equal(t, "TEAM_BALANCE_INSUFFICIENT", bLow["insufficient_code"])
		require.Contains(t, bLow["message"], "请联系团队管理员为团队充值")
	})
}

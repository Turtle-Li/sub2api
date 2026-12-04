//go:build unit

package server_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAuthMeBonusBalanceContract(t *testing.T) {
	const path = "/api/v1/auth/me"
	t.Run("separate active bonuses from permanent and frozen funds", func(t *testing.T) {
		deps := newContractDeps(t)
		deps.userRepo.users[1].BonusBalance = 99 // stale denormalized total, not a current grant
		deps.userRepo.users[1].FrozenBalance = 1.25
		deps.userRepo.activeBonusBuckets = func(uid int64) ([]service.UserBonusBucket, error) {
			require.EqualValues(t, 1, uid)
			return []service.UserBonusBucket{
				{ID: 3, BucketKey: "2099-W02", GrantedAmount: 7, RemainingAmount: 0.1, ExpiresAt: time.Date(2099, 1, 12, 0, 0, 0, 0, time.UTC)},
				{ID: 7, BucketKey: "2099-W03", GrantedAmount: 5, RemainingAmount: 0.2, ExpiresAt: time.Date(2099, 1, 19, 0, 0, 0, 0, time.UTC)},
			}, nil
		}
		status, body := doRequest(t, deps.router, http.MethodGet, path, "", nil)
		require.Equal(t, http.StatusOK, status)
		var resp struct {
			Data map[string]json.RawMessage `json:"data"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &resp))
		require.JSONEq(t, `12.5`, string(resp.Data["balance"]))
		require.JSONEq(t, `1.25`, string(resp.Data["frozen_balance"]))
		require.JSONEq(t, `0.3`, string(resp.Data["bonus_balance"]))
		require.JSONEq(t, `[
			{"id":3,"bucket_key":"2099-W02","granted_amount":7,"remaining_amount":0.1,"expires_at":"2099-01-12T00:00:00Z"},
			{"id":7,"bucket_key":"2099-W03","granted_amount":5,"remaining_amount":0.2,"expires_at":"2099-01-19T00:00:00Z"}
		]`, string(resp.Data["bonus_balance_buckets"]))
	})
	t.Run("failed lookup does not report zero or a stale balance", func(t *testing.T) {
		deps := newContractDeps(t)
		deps.userRepo.users[1].BonusBalance = 99
		deps.userRepo.activeBonusBuckets = func(uid int64) ([]service.UserBonusBucket, error) {
			require.EqualValues(t, 1, uid)
			return nil, errors.New("bonus store unavailable")
		}
		status, body := doRequest(t, deps.router, http.MethodGet, path, "", nil)
		require.Equal(t, http.StatusInternalServerError, status)
		var resp map[string]json.RawMessage
		require.NoError(t, json.Unmarshal([]byte(body), &resp))
		require.NotContains(t, resp, "data")
	})
}

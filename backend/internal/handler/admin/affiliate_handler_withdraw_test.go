package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const testWithdrawIdempotencyKey = "affiliate-withdraw-1-5d0c7a2e"

type withdrawQuotaCall struct {
	userID      int64
	amount      float64
	operationID string
}

type withdrawQuotaRepoStub struct {
	service.AffiliateRepository
	calls  []withdrawQuotaCall
	result *service.AffiliateWithdrawResult
	err    error
}

func (s *withdrawQuotaRepoStub) WithdrawQuota(_ context.Context, userID int64, amount float64, operationID string) (*service.AffiliateWithdrawResult, error) {
	s.calls = append(s.calls, withdrawQuotaCall{userID: userID, amount: amount, operationID: operationID})
	return s.result, s.err
}

type withdrawQuotaResponse struct {
	Code   int             `json:"code"`
	Reason string          `json:"reason"`
	Data   json.RawMessage `json:"data"`
}

func performWithdrawQuota(t *testing.T, repo *withdrawQuotaRepoStub, userID, idempotencyKey, body string) (*httptest.ResponseRecorder, withdrawQuotaResponse) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := NewAffiliateHandler(service.NewAffiliateService(repo, nil, nil, nil), nil)
	router.POST("/api/v1/admin/affiliates/users/:user_id/withdraw", handler.WithdrawQuota)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/affiliates/users/"+userID+"/withdraw", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	var resp withdrawQuotaResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return rec, resp
}

func TestAffiliateHandlerWithdrawDisabled(t *testing.T) {
	repo := &withdrawQuotaRepoStub{}
	for _, body := range []string{`{"amount":12}`, "invalid"} {
		rec, resp := performWithdrawQuota(t, repo, "42", testWithdrawIdempotencyKey, body)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, "AFFILIATE_WITHDRAW_DISABLED", resp.Reason)
		require.Empty(t, repo.calls)
	}
}

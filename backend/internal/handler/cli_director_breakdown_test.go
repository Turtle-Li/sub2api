package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type directorReplayStore struct {
	service.CLIOAuthRepository
	cliReceiptFault
}

func TestCLIDirectorBreakdownReplaysWithoutWalletCall(t *testing.T) {
	const body = `{"mode":"breakdown","prompt":"雨夜"}`
	const result = `{"code":0,"data":{"mode":"script_breakdown","breakdown":{"title":"雨夜"},"funding_source":"permanent_balance_only"}}`
	store := &directorReplayStore{}
	store.calls = 1
	store.last = service.CLIPaidReceipt{State: "succeeded", Code: 200, RequestHash: cliHash([]byte(body)), Body: []byte(result)}
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	h := NewCLIOAuthHandler(service.NewCLIOAuthService(store, nil), nil, &service.SettingService{}, cfg)
	gw := &OpenAIGatewayHandler{gatewayService: &service.OpenAIGatewayService{}, apiKeyService: &service.APIKeyService{}}
	for _, tc := range []struct {
		body string
		code int
	}{{body, 200}, {`{"mode":"script_breakdown","prompt":"新剧本"}`, 409}} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/director/run", strings.NewReader(tc.body))
		c.Request.Header.Set("Idempotency-Key", "breakdown-key")
		c.Set("cli_oauth_principal", &service.CLIPrincipal{User: &service.User{ID: 1}, Grant: &service.CLIOAuthGrant{ID: "grant"}})
		h.CLIDirector(gw, nil, false)(c)
		require.True(t, service.RequiresPermanentMeteredBalance(c.Request.Context()))
		require.Equal(t, tc.code, rec.Code)
		if tc.code == 200 {
			require.Equal(t, "true", rec.Header().Get("X-Idempotency-Replayed"))
			require.JSONEq(t, result, rec.Body.String())
		} else {
			require.Contains(t, rec.Body.String(), "IDEMPOTENCY_CONFLICT")
		}
	}
}

func TestCLIDirectorBreakdownRejectsApplyAndOversizeBeforeQuote(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	h := NewCLIOAuthHandler(nil, nil, &service.SettingService{}, cfg)
	gw := &OpenAIGatewayHandler{gatewayService: &service.OpenAIGatewayService{}, apiKeyService: &service.APIKeyService{}}
	for _, tc := range []struct{ body, want string }{
		{`{"mode":"drama","apply":true,"prompt":"开场"}`, "only supported in storyboard"},
		{`{"mode":"script_breakdown","prompt":"` + strings.Repeat("雨", 12001) + `"}`, "12000"},
	} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/director/quote", strings.NewReader(tc.body))
		c.Set("cli_oauth_principal", &service.CLIPrincipal{User: &service.User{ID: 1}, Grant: &service.CLIOAuthGrant{ID: "grant"}})
		h.CLIDirector(gw, nil, true)(c)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Contains(t, rec.Body.String(), tc.want)
	}
}

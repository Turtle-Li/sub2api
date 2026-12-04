package admin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type accountSyntheticHandlerRepo struct {
	service.AccountRepository
	status       string
	writes       int
	clearedError int
}

func (r *accountSyntheticHandlerRepo) GetByID(context.Context, int64) (*service.Account, error) {
	status := r.status
	if status == "" {
		status = service.StatusActive
	}
	return &service.Account{ID: 9, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey, Status: status,
		Credentials: map[string]any{"api_key": "test-placeholder", "base_url": "https://example.com"}}, nil
}

func (r *accountSyntheticHandlerRepo) SetError(context.Context, int64, string) error {
	r.writes++
	return nil
}

func (r *accountSyntheticHandlerRepo) ClearError(context.Context, int64) error {
	r.clearedError++
	return nil
}

type accountSyntheticHandlerUpstream struct {
	service.HTTPUpstream
	called bool
	status int
	body   string
}

func (u *accountSyntheticHandlerUpstream) DoWithTLS(*http.Request, string, int64, int, *tlsfingerprint.Profile) (*http.Response, error) {
	u.called = true
	status := u.status
	if status == 0 {
		status = http.StatusForbidden
	}
	body := u.body
	if body == "" {
		body = `{"error":{"message":"upstream denied entitlement"}}`
	}
	return &http.Response{StatusCode: status, Header: make(http.Header),
		Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestAccountTestApplyResultOptInAndAudit(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		writes     bool
	}{
		{"empty", "", false},
		{"legacy", `{"model_id":"claude-haiku-4-5"}`, false},
		{"false", `{"apply_result":false}`, false},
		{"invalid type", `{"apply_result":"true"}`, false},
		{"trailing garbage", `{"apply_result":true} trailing`, false},
		{"partial", `{"apply_result":true,"prompt":`, false},
		{"valid opt-in", `{"apply_result":true}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &accountSyntheticHandlerRepo{}
			u := &accountSyntheticHandlerUpstream{}
			h := &AccountHandler{accountTestService: service.NewAccountTestService(r, nil, nil, nil, nil, u, &config.Config{}, nil)}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/9/test", strings.NewReader(tc.body))
			c.Params = []gin.Param{{Key: "id", Value: "9"}}
			h.Test(c)
			require.True(t, u.called, w.Body.String())
			if tc.writes {
				require.Equal(t, 1, r.writes)
				require.Equal(t, "admin.accounts.test.apply_result", c.GetString("audit_action"))
				require.Equal(t, map[string]any{"account_id": int64(9), "apply_result": true}, c.MustGet("audit_extra"))
				require.NotContains(t, w.Body.String(), "would_apply")
			} else {
				require.Zero(t, r.writes)
				require.Empty(t, c.GetString("audit_action"))
				require.Contains(t, w.Body.String(), `"would_apply":["account_error"]`)
			}
		})
	}
}

func TestAccountTestSuccessAutoRecoversWithoutApplyResult(t *testing.T) {
	successSSE := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	for _, tc := range []struct {
		name             string
		status           string
		wantClearedError int
		wantAuditAction  string
	}{
		{"error account recovers on success", service.StatusError, 1, "admin.accounts.test.auto_recover"},
		{"healthy account is noop on success", service.StatusActive, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &accountSyntheticHandlerRepo{status: tc.status}
			u := &accountSyntheticHandlerUpstream{status: http.StatusOK, body: successSSE}
			rateLimit := service.NewRateLimitService(r, nil, &config.Config{}, nil, nil)
			h := &AccountHandler{
				accountTestService: service.NewAccountTestService(r, nil, nil, nil, nil, u, &config.Config{}, nil),
				rateLimitService:   rateLimit,
			}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/accounts/9/test", strings.NewReader(`{"model_id":"claude-haiku-4-5"}`))
			c.Params = []gin.Param{{Key: "id", Value: "9"}}
			h.Test(c)
			require.True(t, u.called, w.Body.String())
			require.Zero(t, r.writes)
			require.Equal(t, tc.wantClearedError, r.clearedError)
			require.Equal(t, tc.wantAuditAction, c.GetString("audit_action"))
		})
	}
}

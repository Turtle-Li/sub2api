package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type cliBrandingSettingRepoStub struct {
	values map[string]string
}

func (s *cliBrandingSettingRepoStub) Get(_ context.Context, key string) (*service.Setting, error) {
	v, ok := s.values[key]
	if !ok {
		return nil, service.ErrSettingNotFound
	}
	return &service.Setting{Key: key, Value: v}, nil
}

func (s *cliBrandingSettingRepoStub) GetValue(_ context.Context, key string) (string, error) {
	v, ok := s.values[key]
	if !ok {
		return "", service.ErrSettingNotFound
	}
	return v, nil
}

func (s *cliBrandingSettingRepoStub) Set(_ context.Context, _, _ string) error { return nil }

func (s *cliBrandingSettingRepoStub) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := s.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (s *cliBrandingSettingRepoStub) SetMultiple(_ context.Context, _ map[string]string) error {
	return nil
}

func (s *cliBrandingSettingRepoStub) GetAll(_ context.Context) (map[string]string, error) {
	return s.values, nil
}

func (s *cliBrandingSettingRepoStub) Delete(_ context.Context, _ string) error { return nil }

func TestCLIOAuthTokenRefreshAttemptForm(t *testing.T) {
	h := NewCLIOAuthHandler(service.NewCLIOAuthService(nil, nil), nil, nil, nil)
	r := gin.New()
	r.POST("/token", h.Token)
	for _, tc := range []struct{ grant, attempt, want string }{
		{"refresh_token", "short", "invalid_request"},
		{"refresh_token", "0123456789abcdef ", "invalid_request"},
		{"refresh_token", "0123456789abcdef", "invalid_grant"}, // missing RT, not an invalid attempt
		{"authorization_code", "0123456789abcdef", "invalid_request"},
		{service.CLIOAuthDeviceGrantType, "", "invalid_request"},
	} {
		form := url.Values{"client_id": {service.CLIClientID}, "grant_type": {tc.grant}, "refresh_attempt_id": {tc.attempt}}
		req := httptest.NewRequest(http.MethodPost, "/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
		require.Equal(t, tc.want, payload["error"], "%+v", tc)
	}
}

func TestCLIOAuthMetadataBranding(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("exposes configured site name without redundant logo field", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Server.FrontendURL = "https://studio.example.com"
		settings := service.NewSettingService(&cliBrandingSettingRepoStub{
			values: map[string]string{
				service.SettingKeySiteName: "My Studio",
				service.SettingKeySiteLogo: "/logo.png",
			},
		}, cfg)
		h := NewCLIOAuthHandler(nil, nil, settings, cfg)

		r := gin.New()
		r.GET("/api/v1/cli/oauth/metadata", h.Metadata)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/cli/oauth/metadata", nil))

		require.Equal(t, http.StatusOK, w.Code)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
		require.Equal(t, "My Studio", payload["site_name"])
		require.Equal(t, true, payload["refresh_recovery_supported"])
		require.NotContains(t, payload, "site_logo")
	})

	t.Run("replaces upstream Sub2API name with default TTAPI branding", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Server.FrontendURL = "https://studio.example.com"
		settings := service.NewSettingService(&cliBrandingSettingRepoStub{
			values: map[string]string{
				service.SettingKeySiteName: "Sub2API",
			},
		}, cfg)
		h := NewCLIOAuthHandler(nil, nil, settings, cfg)

		r := gin.New()
		r.GET("/api/v1/cli/oauth/metadata", h.Metadata)
		r.GET("/cli/skill.md", h.Skill)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/cli/oauth/metadata", nil))

		require.Equal(t, http.StatusOK, w.Code)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
		require.Equal(t, "TTAPI", payload["site_name"])
		require.Equal(t, "ttapi_cli", payload["client_id"])
		require.Equal(t, "urn:ttapi:cli:v1", payload["resource"])
		require.NotContains(t, w.Body.String(), "sub2")
		require.NotContains(t, w.Body.String(), "Sub2")

		wSkill := httptest.NewRecorder()
		r.ServeHTTP(wSkill, httptest.NewRequest(http.MethodGet, "/cli/skill.md", nil))
		require.Equal(t, http.StatusOK, wSkill.Code)
		require.Contains(t, wSkill.Body.String(), "# TTAPI Creative CLI Agent Skill")
		require.NotContains(t, wSkill.Body.String(), "sub2")
		require.NotContains(t, wSkill.Body.String(), "Sub2")
		sum := sha256.Sum256(wSkill.Body.Bytes())
		require.Equal(t, hex.EncodeToString(sum[:6]), wSkill.Header().Get("X-TTAPI-Skill-Version"))
		require.Empty(t, wSkill.Header().Get("X-Sub2-Skill-Version"))
	})

	t.Run("replaces legacy TTAI site name with default TTAPI branding", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Server.FrontendURL = "https://ttapi.cloud"
		settings := service.NewSettingService(&cliBrandingSettingRepoStub{
			values: map[string]string{
				service.SettingKeySiteName: "TTAI",
			},
		}, cfg)
		h := NewCLIOAuthHandler(nil, nil, settings, cfg)

		r := gin.New()
		r.GET("/api/v1/cli/oauth/metadata", h.Metadata)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/cli/oauth/metadata", nil))

		require.Equal(t, http.StatusOK, w.Code)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
		require.Equal(t, "TTAPI", payload["site_name"])
	})

	t.Run("renders custom configured site name in skill document", func(t *testing.T) {
		cfg := &config.Config{}
		cfg.Server.FrontendURL = "https://studio.example.com"
		settings := service.NewSettingService(&cliBrandingSettingRepoStub{
			values: map[string]string{
				service.SettingKeySiteName: "My Studio",
			},
		}, cfg)
		h := NewCLIOAuthHandler(nil, nil, settings, cfg)

		r := gin.New()
		r.GET("/cli/skill.md", h.Skill)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/cli/skill.md", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Body.String(), "# My Studio Creative CLI Agent Skill")
		require.Contains(t, w.Body.String(), "登录 My Studio 创作工作台")
		sum := sha256.Sum256(w.Body.Bytes())
		require.Equal(t, hex.EncodeToString(sum[:6]), w.Header().Get("X-TTAPI-Skill-Version"))
	})
}

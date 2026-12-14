package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
		require.NotContains(t, payload, "site_logo")
	})

	t.Run("strips upstream Sub2API name", func(t *testing.T) {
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
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/cli/oauth/metadata", nil))

		require.Equal(t, http.StatusOK, w.Code)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
		require.NotContains(t, payload, "site_name")
	})
}

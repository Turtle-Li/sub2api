package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestStripDirectorCodexHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("Originator", "codex_cli_rs")
	h.Set("X-Codex-Window-ID", "win_123")
	h.Set("X-OpenAI-Client-User-Agent", "codex/1.0")
	h.Set("User-Agent", "codex_cli_rs/0.1")
	h.Set("X-Client-Request-ID", "11111111-1111-4111-8111-111111111111")

	stripDirectorCodexHeaders(h)

	require.Empty(t, h.Get("Originator"))
	require.Empty(t, h.Get("X-Codex-Window-ID"))
	require.Empty(t, h.Get("X-OpenAI-Client-User-Agent"))
	require.Equal(t, "sub2-director/1.0", h.Get("User-Agent"))
	require.Equal(t, "11111111-1111-4111-8111-111111111111", h.Get("X-Client-Request-ID"))
}

func TestWebDirectorCatalogFallbackWhenWalletUnconfigured(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	gw := &OpenAIGatewayHandler{
		cfg: &config.Config{
			Gateway: config.GatewayConfig{
				CreativeCanvasEnabled: true,
				PlaygroundEnabled:     true,
			},
		},
	}
	r.GET("/director/catalog", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		c.Next()
	}, gw.WebDirectorCatalog(nil))

	req := httptest.NewRequest(http.MethodGet, "/director/catalog", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Code int `json:"code"`
		Data struct {
			Mode    string `json:"mode"`
			Enabled bool   `json:"enabled"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "playground", body.Data.Mode)
	require.True(t, body.Data.Enabled)
}

//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubStudioAgentGuideEditor struct {
	snapshots map[string]service.StudioAgentGuideSnapshot
	readErr   error
	updateErr error
}

func (s *stubStudioAgentGuideEditor) StudioAgentGuide(_ context.Context, kind string) (service.StudioAgentGuideSnapshot, error) {
	if s.readErr != nil {
		return service.StudioAgentGuideSnapshot{}, s.readErr
	}
	if !service.StudioAgentKind(kind) {
		return service.StudioAgentGuideSnapshot{}, service.ErrStudioAgentGuideInvalid
	}
	if snap, ok := s.snapshots[kind]; ok {
		return snap, nil
	}
	return service.StudioAgentGuideSnapshot{
		Kind:     kind,
		Revision: strings.Repeat("0", 64),
	}, nil
}

func (s *stubStudioAgentGuideEditor) UpdateStudioAgentGuide(_ context.Context, update service.StudioAgentGuideUpdate) (service.StudioAgentGuideSnapshot, error) {
	if s.updateErr != nil {
		return service.StudioAgentGuideSnapshot{}, s.updateErr
	}
	if s.snapshots == nil {
		s.snapshots = map[string]service.StudioAgentGuideSnapshot{}
	}
	next := service.StudioAgentGuideSnapshot{
		Kind:       update.Kind,
		Markdown:   update.Markdown,
		Customized: strings.TrimSpace(update.Markdown) != "",
		Revision:   strings.Repeat("a", 64),
	}
	s.snapshots[update.Kind] = next
	return next, nil
}

func TestAdminMediaStudioAgentGuideHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	editor := &stubStudioAgentGuideEditor{}
	h := &OpenAIGatewayHandler{}
	r := gin.New()
	route := h.AdminMediaStudioAgentGuide(editor)
	r.GET("/api/v1/admin/media-studio/agent-guide", route)
	r.PUT("/api/v1/admin/media-studio/agent-guide", route)

	// Invalid kind rejected.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/media-studio/agent-guide?kind=other", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// GET default image guide.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/media-studio/agent-guide?kind=image", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	var getEnv struct {
		Data service.StudioAgentGuideSnapshot `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &getEnv))
	require.Equal(t, "image", getEnv.Data.Kind)
	require.False(t, getEnv.Data.Customized)

	// PUT valid update.
	body := `{"kind":"image","markdown":"# Updated\n{{GATEWAY_V1}}","expected_revision":"` + getEnv.Data.Revision + `"}`
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/v1/admin/media-studio/agent-guide", strings.NewReader(body)))
	require.Equal(t, http.StatusOK, w.Code)
	var putEnv struct {
		Data service.StudioAgentGuideSnapshot `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &putEnv))
	require.True(t, putEnv.Data.Customized)
	require.Equal(t, "# Updated\n{{GATEWAY_V1}}", putEnv.Data.Markdown)

	// Unknown field rejected.
	badBody := `{"kind":"image","markdown":"# x","expected_revision":"` + getEnv.Data.Revision + `","extra":1}`
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/v1/admin/media-studio/agent-guide", strings.NewReader(badBody)))
	require.Equal(t, http.StatusBadRequest, w.Code)

	// Conflict propagated as 409.
	editor.updateErr = service.ErrStudioAgentGuideChanged
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/v1/admin/media-studio/agent-guide", strings.NewReader(body)))
	require.Equal(t, http.StatusConflict, w.Code)
}

func TestStudioAgentSettingsIncludesGuideMarkdownAndDegradesOnReadError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	user := &service.User{ID: 7, Role: service.RoleUser, Status: service.StatusActive}
	groups := []service.Group{{
		ID:                        45,
		Name:                      "生图",
		Platform:                  service.PlatformOpenAI,
		Status:                    service.StatusActive,
		SubscriptionType:          service.SubscriptionTypeStandard,
		AllowImageGeneration:      true,
		AllowBatchImageGeneration: true,
	}}
	apiKeySvc := service.NewAPIKeyService(
		&fakeStudioPlainAPIKeyRepo{},
		&fakeStudioPlainUserRepo{user: user},
		&fakeStudioPlainGroupRepo{groups: groups},
		&fakeStudioPlainSubRepo{},
		nil,
		nil,
		&config.Config{},
	)
	h := NewAPIKeyHandler(apiKeySvc)
	guideStub := &stubStudioAgentGuideEditor{
		snapshots: map[string]service.StudioAgentGuideSnapshot{
			"image": {Kind: "image", Markdown: "# Live Custom Guide", Customized: true},
		},
	}
	h.SetStudioAgentGuideSettings(guideStub)

	r := gin.New()
	r.GET("/api/v1/studio-agent/:kind/settings", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		h.StudioAgentManage(c)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/studio-agent/image/settings", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var env struct {
		Data struct {
			GuideMarkdown string `json:"guide_markdown"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	require.Equal(t, "# Live Custom Guide", env.Data.GuideMarkdown)

	// Guide read error must not break key retrieval.
	guideStub.readErr = errors.New("db hiccup")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/studio-agent/image/settings", nil))
	require.Equal(t, http.StatusOK, w.Code)
	env.Data.GuideMarkdown = "sentinel"
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	require.Empty(t, env.Data.GuideMarkdown)
}

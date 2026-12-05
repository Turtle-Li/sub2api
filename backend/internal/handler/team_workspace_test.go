package handler

import (
	"context"
	"encoding/json"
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

type teamHandlerSettings struct {
	service.SettingRepository
	value string
}

func (s *teamHandlerSettings) GetValue(_ context.Context, key string) (string, error) {
	if key != service.SettingKeyTeamWorkspaceEnabled || s.value == "" {
		return "", service.ErrSettingNotFound
	}
	return s.value, nil
}

type teamHandlerStore struct {
	service.TeamWorkspaceStore
	creates int
}

func (s *teamHandlerStore) Create(_ context.Context, actor int64, input service.TeamCreate) (json.RawMessage, error) {
	if actor != 42 || input.Slug != "my-team" {
		return nil, service.ErrTeamForbidden
	}
	s.creates++
	return json.RawMessage(`{"id":1,"slug":"my-team"}`), nil
}

func TestTeamWorkspaceHTTPGuardReadsSettingOnEveryWrite(t *testing.T) {
	repo, setting := &teamHandlerStore{}, &teamHandlerSettings{}
	h := NewTeamWorkspaceHandler(repo, service.NewSettingService(setting, &config.Config{}), nil, nil)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42}) })
	r.POST("/teams", h.Guard, h.Create)
	r.GET("/teams", h.Guard, func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.POST("/admin/teams", TeamSiteAdminSession, func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.POST("/admin/session/teams", func(c *gin.Context) { c.Set("auth_method", "jwt") }, TeamSiteAdminSession, func(c *gin.Context) { c.Status(http.StatusNoContent) })
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	const body = `{"slug":"my-team","name":"My Team"}`
	w := call(http.MethodPost, "/teams", body)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Contains(t, w.Body.String(), `"reason":"TEAM_WORKSPACE_DISABLED"`)
	require.Zero(t, repo.creates)
	require.Equal(t, http.StatusNoContent, call(http.MethodGet, "/teams", "").Code)
	require.Equal(t, http.StatusForbidden, call(http.MethodPost, "/admin/teams", "").Code)
	require.Equal(t, http.StatusNoContent, call(http.MethodPost, "/admin/session/teams", "").Code)
	setting.value = "true"
	require.Equal(t, http.StatusBadRequest, call(http.MethodPost, "/teams", `{"slug":"my-team","custom_key":"x"}`).Code)
	w = call(http.MethodPost, "/teams", body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Equal(t, 1, repo.creates)
	setting.value = "false"
	require.Equal(t, http.StatusForbidden, call(http.MethodPost, "/teams", body).Code)
	require.Equal(t, 1, repo.creates)
}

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
	creates   int
	lastInput service.TeamCreate
	createErr error
	deletes   int
	delErr    error
	groups    []json.RawMessage
}

func (s *teamHandlerStore) Create(_ context.Context, actor int64, input service.TeamCreate) (json.RawMessage, error) {
	if s.createErr != nil {
		return nil, s.createErr
	}
	if actor != 42 || (input.Slug != "" && input.Slug != "my-team") {
		return nil, service.ErrTeamForbidden
	}
	s.creates++
	s.lastInput = input
	if input.Slug == "" {
		return json.RawMessage(`{"id":2,"slug":""}`), nil
	}
	return json.RawMessage(`{"id":1,"slug":"my-team"}`), nil
}

func (s *teamHandlerStore) Delete(_ context.Context, teamID, actor int64, _ bool) error {
	if teamID != 7 || actor != 42 {
		return service.ErrTeamNotFound
	}
	if s.delErr != nil {
		return s.delErr
	}
	s.deletes++
	return nil
}

func (s *teamHandlerStore) AvailableGroups(_ context.Context, teamID, actor int64) ([]json.RawMessage, error) {
	if teamID != 7 || actor != 42 {
		return nil, service.ErrTeamNotFound
	}
	return s.groups, nil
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
	repo.createErr = service.ErrTeamCreatePermissionRequired
	w = call(http.MethodPost, "/teams", body)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"reason":"TEAM_CREATE_PERMISSION_REQUIRED"`)
	require.Zero(t, repo.creates)
	repo.createErr = nil
	w = call(http.MethodPost, "/teams", body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Equal(t, 1, repo.creates)
	require.Equal(t, "my-team", repo.lastInput.Slug)

	w = call(http.MethodPost, "/teams", `{"name":"No Slug Team"}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Equal(t, 2, repo.creates)
	require.Equal(t, "", repo.lastInput.Slug)
	require.Equal(t, "No Slug Team", repo.lastInput.Name)

	setting.value = "false"
	require.Equal(t, http.StatusForbidden, call(http.MethodPost, "/teams", body).Code)
	require.Equal(t, 2, repo.creates)
}

func TestTeamWorkspaceDeleteAndAvailableGroupsHandlers(t *testing.T) {
	repo := &teamHandlerStore{
		groups: []json.RawMessage{json.RawMessage(`{"id":6,"name":"按量","effective_rate_multiplier":0.3}`)},
	}
	setting := &teamHandlerSettings{value: "true"}
	h := NewTeamWorkspaceHandler(repo, service.NewSettingService(setting, &config.Config{}), nil, nil)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42}) })
	r.GET("/teams/:team_id/groups", h.Guard, h.AvailableGroups)
	r.DELETE("/teams/:team_id", h.Guard, h.Delete(false))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/teams/7/groups", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"effective_rate_multiplier":0.3`)

	repo.delErr = service.ErrTeamDeleteNotEmpty
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/teams/7", nil))
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"reason":"TEAM_DELETE_NOT_EMPTY"`)

	repo.delErr = nil
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/teams/7", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, 1, repo.deletes)
}

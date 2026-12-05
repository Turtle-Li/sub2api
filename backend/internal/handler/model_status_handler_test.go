//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestModelStatusProjectionExcludesPricesVolumesAndHiddenGroups(t *testing.T) {
	visible := []service.Group{{ID: 1, Name: "internal-0.25", Platform: "openai"}, {ID: 3, Name: "DeepSeek", Platform: "deepseek"}}
	statuses := map[int64]*service.ChannelMonitorV3GroupStatus{1: {Status: "unknown", RequestSampleState: "insufficient", DisplayName: "GPT Standard", ProbeModel: "private-check-model"}, 3: {Status: "down"}}
	out := toModelStatusGroups(visible, statuses, "zh-CN")
	require.Len(t, out, 2)
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	require.Equal(t, "GPT Standard", out[0].Name)
	for _, forbidden := range []string{"internal-0.25", "private-check-model", "probe_model", "exclusive-a", "rate_multiplier", "pricing", "models", "account_id", "success_requests", "input_tokens"} {
		require.NotContains(t, string(raw), forbidden)
	}
	var objects []map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &objects))
	require.Len(t, objects[0], 4)
	require.Contains(t, objects[0], "availability")
}

type modelStatusCatalogStub struct {
	service.GroupRepository
	groups []service.Group
}

func (s modelStatusCatalogStub) ListActive(context.Context) ([]service.Group, error) {
	return s.groups, nil
}

func TestModelStatusHandlerProjectsExtSnapshotAndFiltersGroups(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })

	groups := []service.Group{
		{ID: 1, Name: "按量", Platform: service.PlatformOpenAI, Status: service.StatusActive},
		{ID: 2, Name: "Claude Default", Platform: service.PlatformAnthropic, Status: service.StatusActive, I18n: service.GroupI18n{"zh-CN": {Name: "克劳德中文"}}},
		{ID: 3, Name: "private", Platform: service.PlatformOpenAI, Status: service.StatusActive, IsExclusive: true},
	}
	cfg := &config.Config{
		ExtBridge: config.ExtBridgeConfig{
			Enabled: true,
			Modules: map[string]config.ExtBridgeModuleConfig{service.ExtMonitorV3Module: {State: "ext"}},
		},
	}
	ext := service.ProvideExtMonitorV3(cfg, nil, rdb, nil, nil)
	monitorSvc := service.ProvideChannelMonitorV3Service(nil, modelStatusCatalogStub{groups: groups}, ext)
	settings := &settingHandlerPublicRepoStub{values: map[string]string{
		service.SettingKeyChannelMonitorEnabled: "true",
		service.SettingKeyChannelMonitorMode:    service.ChannelMonitorModeV3,
	}}
	h := NewModelPlazaHandler(nil, nil, service.NewSettingService(settings, cfg), monitorSvc)

	router := gin.New()
	router.GET("/api/v1/model-status", func(c *gin.Context) {
		if c.GetHeader("X-Test-Authed") == "1" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
		}
		h.GetStatus(c)
	})

	// Before any snapshot exists in Redis, handler safely returns an empty group list.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/model-status", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var emptyBody struct{ Data modelStatusResponse }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &emptyBody))
	require.Empty(t, emptyBody.Data.Groups)

	rate100, rate80 := 100.0, 80.0
	now := time.Now().UTC()
	require.NoError(t, monitorSvc.WriteExtStatusSnapshot(context.Background(), service.ExtMonitorStatusSnapshot{
		PublicEnabled:  true,
		ListedGroupIDs: []int64{1, 2, 3},
		GeneratedAt:    now,
		Groups: []service.ExtMonitorStatusGroup{
			{GroupID: 1, DisplayName: "GPT Override", ProbeModel: "secret-probe-model", Status: &service.ChannelMonitorV3GroupStatus{Status: service.ChannelMonitorV3StatusOperational, Source: "requests", RequestSuccessRate: &rate100}},
			{GroupID: 2, Status: &service.ChannelMonitorV3GroupStatus{Status: service.ChannelMonitorV3StatusDegraded, Source: "requests", RequestSuccessRate: &rate80}},
			{GroupID: 3, Status: &service.ChannelMonitorV3GroupStatus{Status: service.ChannelMonitorV3StatusOperational, Source: "requests", RequestSuccessRate: &rate100}},
		},
	}))

	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/model-status", nil)
	req.Header.Set("Accept-Language", "zh-CN")
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), "secret-probe-model")
	var body struct{ Data modelStatusResponse }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Data.Groups, 2, "exclusive group must stay filtered out")
	names := map[int64]string{}
	rates := map[int64]float64{}
	for _, g := range body.Data.Groups {
		require.NotNil(t, g.Availability)
		require.NotNil(t, g.Availability.RequestSuccessRate)
		names[g.ID] = g.Name
		rates[g.ID] = *g.Availability.RequestSuccessRate
	}
	require.Equal(t, map[int64]string{1: "GPT Override", 2: "克劳德中文"}, names)
	require.Equal(t, map[int64]float64{1: 100, 2: 80}, rates)

	// PublicEnabled=false hides anonymous access while preserving authenticated reads.
	require.NoError(t, monitorSvc.WriteExtStatusSnapshot(context.Background(), service.ExtMonitorStatusSnapshot{
		PublicEnabled:  false,
		ListedGroupIDs: []int64{1},
		GeneratedAt:    now.Add(time.Millisecond),
		Groups:         []service.ExtMonitorStatusGroup{{GroupID: 1, DisplayName: "GPT Override", Status: &service.ChannelMonitorV3GroupStatus{Status: service.ChannelMonitorV3StatusOperational, Source: "requests"}}},
	}))
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/model-status", nil))
	require.Equal(t, http.StatusNotFound, w.Code)

	w = httptest.NewRecorder()
	authedReq := httptest.NewRequest(http.MethodGet, "/api/v1/model-status", nil)
	authedReq.Header.Set("X-Test-Authed", "1")
	router.ServeHTTP(w, authedReq)
	require.Equal(t, http.StatusOK, w.Code)
}

func TestModelStatusHandlerWithoutExtReturnsEmptySafely(t *testing.T) {
	gin.SetMode(gin.TestMode)
	settings := &settingHandlerPublicRepoStub{values: map[string]string{
		service.SettingKeyChannelMonitorEnabled: "true",
		service.SettingKeyChannelMonitorMode:    service.ChannelMonitorModeV3,
	}}
	h := NewModelPlazaHandler(nil, nil, service.NewSettingService(settings, &config.Config{}), service.NewChannelMonitorV3Service(nil, nil))
	router := gin.New()
	router.GET("/api/v1/model-status", h.GetStatus)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/model-status", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var body struct{ Data modelStatusResponse }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Empty(t, body.Data.Groups)
}

func TestModelStatusHandlerMissingDependenciesFailsClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-status", nil)
	(&ModelPlazaHandler{}).GetStatus(c)
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
}

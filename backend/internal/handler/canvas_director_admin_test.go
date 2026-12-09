//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBuildCanvasDirectorAdminCatalogExcludesIneligibleGroupsAndMediaModels(t *testing.T) {
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			CreativeCanvasEnabled:     true,
			PlaygroundEnabled:         true,
			VideoStudioUnifiedGroupID: 50,
		},
	}

	paygOpenAI := &service.Group{ID: 6, Name: "按量", Platform: service.PlatformOpenAI, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 0.3, Status: service.StatusActive}
	paygClaudeCLI := &service.Group{ID: 10, Name: "Claude MAX", Platform: service.PlatformAnthropic, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1.5, Status: service.StatusActive, ClaudeCodeOnly: true}
	subOpenAI := &service.Group{ID: 4, Name: "GPT PLUS", Platform: service.PlatformOpenAI, SubscriptionType: service.SubscriptionTypeSubscription, RateMultiplier: 1.0, Status: service.StatusActive}
	paygDeepSeek := &service.Group{ID: 17, Name: "DeepSeek", Platform: service.PlatformDeepseek, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 0.2, Status: service.StatusActive}
	videoGroup := &service.Group{ID: 50, Name: "生视频", Platform: service.PlatformOpenAI, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1.0, Status: service.StatusActive}

	plaza := []service.PlazaGroup{
		{
			SourceGroup: paygDeepSeek, ID: 17, Name: "DeepSeek", Platform: service.PlatformDeepseek, RateMultiplier: 0.2,
			Models: []service.PlazaModel{
				{Name: "deepseek-v3.2", Platform: service.PlatformDeepseek},
				{Name: "deepseek-v4-pro", Platform: service.PlatformDeepseek},
				{Name: "deepseek-v4.1-flash", Platform: service.PlatformDeepseek},
			},
		},
		{
			SourceGroup: paygOpenAI, ID: 6, Name: "按量", Platform: service.PlatformOpenAI, RateMultiplier: 0.3,
			Models: []service.PlazaModel{
				{Name: "gpt-4o", Platform: service.PlatformOpenAI},
				{Name: "gpt-5.4", Platform: service.PlatformOpenAI},
				{Name: "gpt-5.6-sol", Platform: service.PlatformOpenAI},
				{Name: "gpt-6-astra", Platform: service.PlatformOpenAI},
				{Name: "gpt-image-2.6", Platform: service.PlatformOpenAI, GPTImage: true},
			},
		},
		{
			SourceGroup: paygClaudeCLI, ID: 10, Name: "Claude MAX", Platform: service.PlatformAnthropic, RateMultiplier: 1.5,
			Models: []service.PlazaModel{{Name: "claude-sonnet-4-6", Platform: service.PlatformAnthropic}},
		},
		{
			SourceGroup: subOpenAI, ID: 4, Name: "GPT PLUS", Platform: service.PlatformOpenAI, RateMultiplier: 1.0,
			Models: []service.PlazaModel{{Name: "gpt-5.6-sol", Platform: service.PlatformOpenAI}},
		},
		{
			SourceGroup: videoGroup, ID: 50, Name: "生视频", Platform: service.PlatformOpenAI, RateMultiplier: 1.0,
			Models: []service.PlazaModel{{Name: "gpt-5.6-sol", Platform: service.PlatformOpenAI}},
		},
	}

	got := buildCanvasDirectorAdminCatalog(cfg, plaza, "zh-CN")
	require.True(t, got.CreativeCanvasEnabled)
	require.True(t, got.PlaygroundEnabled)
	require.Len(t, got.Groups, 2)
	// GPT/OpenAI group must be placed first, with only the latest 2 generations kept (6.0 & 5.6).
	require.Equal(t, int64(6), got.Groups[0].ID)
	require.Equal(t, []string{"gpt-6-astra", "gpt-5.6-sol"}, got.Groups[0].Models)
	require.Equal(t, int64(17), got.Groups[1].ID)
	require.Equal(t, []string{"deepseek-v4.1-flash", "deepseek-v4-pro"}, got.Groups[1].Models)
}

func TestFilterDirectorPlaygroundCatalog(t *testing.T) {
	g6, g10, g17, g4 := int64(6), int64(10), int64(17), int64(4)
	catalog := []playgroundCatalogGroup{
		{
			modelPlazaGroup: modelPlazaGroup{ID: 17, Name: "DeepSeek", Platform: service.PlatformDeepseek, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 0.2},
			Models: []playgroundCatalogModel{
				{modelPlazaModel: modelPlazaModel{Name: "deepseek-v3.2"}},
				{modelPlazaModel: modelPlazaModel{Name: "deepseek-v4-pro"}},
				{modelPlazaModel: modelPlazaModel{Name: "deepseek-v4.1-flash"}},
			},
		},
		{
			modelPlazaGroup: modelPlazaGroup{ID: 6, Name: "按量", Platform: service.PlatformOpenAI, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 0.3},
			Models: []playgroundCatalogModel{
				{modelPlazaModel: modelPlazaModel{Name: "gpt-4o"}},
				{modelPlazaModel: modelPlazaModel{Name: "gpt-5.4"}},
				{modelPlazaModel: modelPlazaModel{Name: "gpt-5.6-sol"}},
				{modelPlazaModel: modelPlazaModel{Name: "gpt-6-astra"}},
			},
		},
		{
			modelPlazaGroup: modelPlazaGroup{ID: 10, Name: "Claude MAX", Platform: service.PlatformAnthropic, SubscriptionType: service.SubscriptionTypeStandard},
			ClaudeCodeOnly:  true,
			Models:          []playgroundCatalogModel{{modelPlazaModel: modelPlazaModel{Name: "claude-sonnet-4-6"}}},
		},
		{
			modelPlazaGroup: modelPlazaGroup{ID: 4, Name: "GPT PLUS", Platform: service.PlatformOpenAI, SubscriptionType: service.SubscriptionTypeSubscription},
			Models:          []playgroundCatalogModel{{modelPlazaModel: modelPlazaModel{Name: "gpt-5.6-sol"}}},
		},
	}
	keys := []playgroundKeySummary{
		{ID: 1, GroupID: &g6},
		{ID: 2, GroupID: &g10},
		{ID: 3, GroupID: &g17},
		{ID: 4, GroupID: &g4},
	}
	avail := []service.Group{{ID: 6}, {ID: 10}, {ID: 17}, {ID: 4}}

	// 1. Unrestricted policy excludes subscription/CLI-only groups, keeps latest 2 generations, and puts GPT first
	groups, keptKeys, keptAvail := filterDirectorPlaygroundCatalog(catalog, keys, avail, service.CanvasDirectorModelPolicy{Restricted: false})
	require.Len(t, groups, 2)
	require.Equal(t, int64(6), groups[0].ID)
	require.Equal(t, []string{"gpt-6-astra", "gpt-5.6-sol"}, []string{groups[0].Models[0].Name, groups[0].Models[1].Name})
	require.Equal(t, int64(17), groups[1].ID)
	require.Equal(t, []string{"deepseek-v4.1-flash", "deepseek-v4-pro"}, []string{groups[1].Models[0].Name, groups[1].Models[1].Name})
	require.Len(t, keptKeys, 2)
	require.Len(t, keptAvail, 2)

	// 2. Restricted policy applies model whitelist (case-insensitive), keeps latest 2 generations, and still puts GPT first
	restricted := service.CanvasDirectorModelPolicy{
		Restricted: true,
		Groups: []service.CanvasDirectorGroupRule{
			{GroupID: 17, AllModels: true},
			{GroupID: 6, AllModels: false, Models: []string{"GPT-6-ASTRA"}},
			{GroupID: 10, AllModels: true}, // ineligible group ignored even if configured
		},
	}
	groups, keptKeys, keptAvail = filterDirectorPlaygroundCatalog(catalog, keys, avail, restricted)
	require.Len(t, groups, 2)
	require.Equal(t, int64(6), groups[0].ID)
	require.Len(t, groups[0].Models, 1)
	require.Equal(t, "gpt-6-astra", groups[0].Models[0].Name)
	require.Equal(t, int64(17), groups[1].ID)
	require.Len(t, groups[1].Models, 2)
	require.Equal(t, []string{"deepseek-v4.1-flash", "deepseek-v4-pro"}, []string{groups[1].Models[0].Name, groups[1].Models[1].Name})
	require.Len(t, keptKeys, 2)
	require.Len(t, keptAvail, 2)

	// 3. Restricted with empty groups exposes nothing (fail-closed)
	groups, keptKeys, keptAvail = filterDirectorPlaygroundCatalog(catalog, keys, avail, service.CanvasDirectorModelPolicy{Restricted: true})
	require.Empty(t, groups)
	require.Empty(t, keptKeys)
	require.Empty(t, keptAvail)
}

type stubDirectorPolicyStore struct {
	cfg      *config.Config
	snapshot service.CanvasDirectorModelPolicySnapshot
	err      error
}

func (s *stubDirectorPolicyStore) CanvasDirectorGatewayConfig() *config.Config { return s.cfg }
func (s *stubDirectorPolicyStore) CanvasDirectorModelPolicy(context.Context) (service.CanvasDirectorModelPolicySnapshot, error) {
	return s.snapshot, s.err
}
func (s *stubDirectorPolicyStore) UpdateCanvasDirectorModelPolicy(_ context.Context, u service.CanvasDirectorModelPolicyUpdate) (service.CanvasDirectorModelPolicySnapshot, error) {
	if s.err != nil {
		return service.CanvasDirectorModelPolicySnapshot{}, s.err
	}
	if u.ExpectedRevision != s.snapshot.Revision {
		return service.CanvasDirectorModelPolicySnapshot{}, service.ErrCanvasDirectorPolicyChanged
	}
	s.snapshot.Policy = u.Policy
	s.snapshot.Revision = strings.Repeat("b", 64)
	return s.snapshot, nil
}

func TestAdminCanvasDirectorModelsPUTValidationAndConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	revA := strings.Repeat("a", 64)
	store := &stubDirectorPolicyStore{
		cfg:      &config.Config{Gateway: config.GatewayConfig{CreativeCanvasEnabled: true, PlaygroundEnabled: true}},
		snapshot: service.CanvasDirectorModelPolicySnapshot{Revision: revA},
	}
	h := &ModelPlazaHandler{}
	r := gin.New()
	r.PUT("/admin/media-studio/director-models", h.AdminCanvasDirectorModels(store))

	// Valid PUT
	body := `{"expected_revision":"` + revA + `","policy":{"restricted":true,"groups":[{"group_id":6,"all_models":true}]}}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/admin/media-studio/director-models", strings.NewReader(body))
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))

	var okResp struct {
		Data service.CanvasDirectorModelPolicySnapshot `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &okResp))
	require.Equal(t, strings.Repeat("b", 64), okResp.Data.Revision)
	require.True(t, okResp.Data.Policy.Restricted)

	// Stale revision -> 409
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/admin/media-studio/director-models", strings.NewReader(body))
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())

	// Unknown JSON field -> 400
	badBody := `{"expected_revision":"` + revA + `","policy":{"restricted":false},"extra":1}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/admin/media-studio/director-models", strings.NewReader(badBody))
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
}

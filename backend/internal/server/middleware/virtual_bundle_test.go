package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type bundleMiddlewareKeyRepo struct {
	service.APIKeyRepository
	service.VirtualBundleStore
	live  *service.APIKey
	graph service.BundleGraph
	scope []string
	jobs  []service.BundleBatchJobRoute
}

func (r *bundleMiddlewareKeyRepo) ReadBundleGraph(context.Context, int64, bool) (service.BundleGraph, error) {
	return r.graph, nil
}
func (r *bundleMiddlewareKeyRepo) BundleKeyScopes(context.Context, int64) ([]string, error) {
	return r.scope, nil
}
func (r *bundleMiddlewareKeyRepo) BundleBatchJobRoutes(context.Context, int64, int64, int64) ([]service.BundleBatchJobRoute, error) {
	return r.jobs, nil
}
func (r *bundleMiddlewareKeyRepo) GetByKeyForAuth(context.Context, string) (*service.APIKey, error) {
	return r.live, nil
}

type bundleMiddlewareGroupRepo struct {
	service.GroupRepository
	leaf *service.Group
}

func (r bundleMiddlewareGroupRepo) GetByIDLite(context.Context, int64) (*service.Group, error) {
	return r.leaf, nil
}

type bundleMiddlewareSettingRepo struct {
	service.SettingRepository
	values map[string]string
}

func (r bundleMiddlewareSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if r.values != nil {
		if v, ok := r.values[key]; ok {
			return v, nil
		}
	}
	if key == service.SettingKeyTeamWorkspaceEnabled {
		return "true", nil
	}
	return "", nil
}

func TestVirtualBundleMiddlewareProjectsTeamAndRejectsAsyncAndScope(t *testing.T) {
	entry := &service.Group{ID: 10, Name: "suite", Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard}
	fallback := int64(99)
	leaf := &service.Group{ID: 20, Name: "leaf", Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, FallbackGroupID: &fallback}
	key := &service.APIKey{ID: 1, UserID: 2, Status: service.StatusActive, Key: "sk-team-test", GroupID: &entry.ID, Group: entry, IsBundleCredential: true, User: &service.User{ID: 2, Status: service.StatusActive},
		Team: &service.APIKeyTeamSnapshot{TeamID: 4, KeyScope: "service", TeamStatus: service.StatusActive, BindingStatus: service.StatusActive, Team: service.TeamScopeLimits{AllowedGroupIDs: []int64{entry.ID}, AllowedModels: []string{"gpt-5"}}}}
	repo := &bundleMiddlewareKeyRepo{live: key, graph: service.BundleGraph{Enabled: true, MaxDepth: 2, Groups: map[int64]*service.Group{entry.ID: entry, leaf.ID: leaf}, Bundles: map[int64]*service.VirtualBundle{entry.ID: {GroupID: entry.ID, State: "published", AllowTeam: true, Revision: 1, Published: []service.BundleRoute{{ID: 4, Capability: "chat", Endpoint: "responses", MatchType: "any", Enabled: true, TargetID: leaf.ID}}}}}}
	settings := service.NewSettingService(bundleMiddlewareSettingRepo{}, nil)
	keys := service.ProvideAPIKeyService(repo, nil, bundleMiddlewareGroupRepo{leaf: leaf}, nil, nil, nil, nil, nil, nil, nil, settings)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		resolved, ok := teamGate.AdmitAPIKey(c, key, keys)
		if ok {
			c.Set(string(ContextKeyAPIKey), resolved)
			c.Next()
		}
	})
	r.Use(BundleGateway(keys, settings, nil, nil))
	handler := func(c *gin.Context) {
		projected, ok := GetAPIKeyFromContext(c)
		require.True(t, ok)
		require.NotSame(t, key, projected)
		require.NotSame(t, leaf, projected.Group)
		require.Nil(t, projected.Group.FallbackGroupID)
		require.Equal(t, leaf.ID, *projected.GroupID)
		decision, ok := service.BundleDecisionFromContext(c.Request.Context())
		require.True(t, ok)
		require.Equal(t, entry.ID, decision.EntryGroupID)
		require.Equal(t, leaf.ID, decision.LeafGroupID)
		c.Status(http.StatusNoContent)
	}
	r.POST("/v1/responses", handler)
	r.POST("/v1/images/batches", handler)
	call := func(path, model string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"`+model+`"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(rec, req)
		return rec
	}
	synced := call("/v1/responses", "gpt-5")
	require.Equal(t, http.StatusNoContent, synced.Code, synced.Body.String())
	require.Equal(t, entry.ID, *key.GroupID)
	require.Equal(t, &fallback, leaf.FallbackGroupID)
	denied := call("/v1/images/batches", "gpt-image-1")
	require.Equal(t, 403, denied.Code)
	require.Contains(t, denied.Body.String(), "TEAM_ASYNC_MEDIA_NOT_SUPPORTED")
	deniedModel := call("/v1/responses", "gpt-4")
	require.Equal(t, 404, deniedModel.Code)
	repo.scope = []string{"image"}
	deniedScope := call("/v1/responses", "gpt-5")
	require.Equal(t, 403, deniedScope.Code)
	require.Contains(t, deniedScope.Body.String(), "API_KEY_CAPABILITY_DENIED")
}

func TestVirtualBundleMiddlewareListsOnlyCurrentBatchRoutes(t *testing.T) {
	entry := &service.Group{ID: 11, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard}
	makeLeaf := func(id int64) *service.Group {
		return &service.Group{ID: id, Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, AllowBatchImageGeneration: true}
	}
	a, b := makeLeaf(21), makeLeaf(22)
	key := &service.APIKey{ID: 1, UserID: 2, Status: service.StatusActive, Key: "sk-test", GroupID: &entry.ID, Group: entry, IsBundleCredential: true, User: &service.User{ID: 2, Status: service.StatusActive}}
	jobs := []service.BundleBatchJobRoute{{LeafGroupID: a.ID, Model: "gpt-image-2"}, {LeafGroupID: b.ID, Model: "gpt-image-2.5-flare"}, {LeafGroupID: b.ID, Model: "gpt-image-2"}}
	repo := &bundleMiddlewareKeyRepo{live: key, jobs: jobs, graph: service.BundleGraph{
		Enabled: true, MaxDepth: 2, Groups: map[int64]*service.Group{entry.ID: entry, a.ID: a, b.ID: b},
		Bundles: map[int64]*service.VirtualBundle{entry.ID: {GroupID: entry.ID, State: "published", Revision: 1, Published: []service.BundleRoute{
			{ID: 1, Capability: "image", Endpoint: "images_batch", MatchType: "exact", Pattern: "gpt-image-2", Enabled: true, TargetID: a.ID},
			{ID: 2, Capability: "image", Endpoint: "images_batch", MatchType: "prefix", Pattern: "gpt-image-2.5-", Enabled: true, TargetID: b.ID},
		}}},
	}}
	settings := service.NewSettingService(bundleMiddlewareSettingRepo{}, nil)
	keys := service.NewAPIKeyService(repo, nil, nil, nil, nil, nil, nil)
	server := gin.New()
	server.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyAPIKey), key)
		c.Next()
	}, BundleGateway(keys, settings, nil, nil))
	server.GET("/v1/images/batches", func(c *gin.Context) {
		listing, ok := service.BundleBatchJobListingFromContext(c.Request.Context())
		require.True(t, ok)
		require.Equal(t, entry.ID, listing.EntryGroupID)
		require.Equal(t, jobs[:2], listing.Routes)
		c.Status(http.StatusNoContent)
	})
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/images/batches", nil))
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
}

// P0 middleware-level regression: BundleGateway must reject a TTS model disabled in
// media_studio_model_policy on POST /v1/audio/speech while allowing enabled TTS models.
func TestVirtualBundleMiddlewareBlocksDisabledTTSModel(t *testing.T) {
	entry := &service.Group{ID: 12, Name: "audio-suite", Platform: service.PlatformComposite, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard}
	leaf := &service.Group{
		ID:               25,
		Name:             "tts-leaf",
		Platform:         service.PlatformOpenAI,
		Status:           service.StatusActive,
		SubscriptionType: service.SubscriptionTypeStandard,
		ModelAllowlist:   service.GroupModelAllowlist{Enabled: true, Models: []string{"tts-1", "tts-1-hd"}},
	}
	key := &service.APIKey{
		ID: 9, UserID: 2, Status: service.StatusActive, Key: "sk-tts-bundle",
		GroupID: &entry.ID, Group: entry, IsBundleCredential: true,
		User: &service.User{ID: 2, Status: service.StatusActive},
	}
	repo := &bundleMiddlewareKeyRepo{
		live: key,
		graph: service.BundleGraph{
			Enabled:  true,
			MaxDepth: 2,
			Groups:   map[int64]*service.Group{entry.ID: entry, leaf.ID: leaf},
			Bundles: map[int64]*service.VirtualBundle{
				entry.ID: {
					GroupID:  entry.ID,
					State:    "published",
					Revision: 1,
					Published: []service.BundleRoute{
						{ID: 7, Capability: "tts", Endpoint: "audio_speech", MatchType: "any", Enabled: true, TargetID: leaf.ID},
					},
				},
			},
		},
	}
	settings := service.NewSettingService(bundleMiddlewareSettingRepo{
		values: map[string]string{
			"media_studio_model_policy": `{"audio":{"tts-1-hd":{"disabled":true}}}`,
		},
	}, nil)
	keys := service.ProvideAPIKeyService(repo, nil, bundleMiddlewareGroupRepo{leaf: leaf}, nil, nil, nil, nil, nil, nil, nil, settings)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(string(ContextKeyAPIKey), key)
		c.Next()
	}, BundleGateway(keys, settings, nil, nil))
	r.POST("/v1/audio/speech", func(c *gin.Context) {
		projected, ok := GetAPIKeyFromContext(c)
		require.True(t, ok)
		require.Equal(t, leaf.ID, *projected.GroupID)
		c.Status(http.StatusNoContent)
	})

	call := func(model string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/audio/speech", strings.NewReader(`{"model":"`+model+`","input":"hello"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(rec, req)
		return rec
	}

	blocked := call("tts-1-hd")
	require.Equal(t, http.StatusNotFound, blocked.Code, blocked.Body.String())

	allowed := call("tts-1")
	require.Equal(t, http.StatusNoContent, allowed.Code, allowed.Body.String())
}

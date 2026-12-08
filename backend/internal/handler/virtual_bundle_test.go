package handler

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

type bundleDirectoryTestRepo struct {
	service.APIKeyRepository
	service.VirtualBundleStore
	key       *service.APIKey
	graph     service.BundleGraph
	scopes    []string
	profiles  []service.BundleClientProfile
	revoked   bool
	onRecheck func()
}

func (r *bundleDirectoryTestRepo) GetByKeyForAuth(context.Context, string) (*service.APIKey, error) {
	if r.revoked {
		return nil, service.ErrBundleDisabled
	}
	if r.onRecheck != nil {
		r.onRecheck()
	}
	return r.key, nil
}
func (r *bundleDirectoryTestRepo) ReadBundleGraph(context.Context, int64, bool) (service.BundleGraph, error) {
	return r.graph, nil
}
func (r *bundleDirectoryTestRepo) BundleKeyScopes(context.Context, int64) ([]string, error) {
	return r.scopes, nil
}
func (r *bundleDirectoryTestRepo) BundleProfiles(context.Context) ([]service.BundleClientProfile, error) {
	return r.profiles, nil
}

type bundleDirectorySettings struct{ service.SettingRepository }

func (bundleDirectorySettings) GetValue(context.Context, string) (string, error) { return "", nil }

func TestVirtualBundleDirectoryHTTPAndSimulator(t *testing.T) {
	repo := &bundleDirectoryTestRepo{}
	entry, leaf := int64(101), int64(102)
	repo.key = &service.APIKey{ID: 44, UserID: 88, GroupID: &entry, Status: service.StatusActive, Key: "test-only", User: &service.User{ID: 88, Status: service.StatusActive}, IsBundleCredential: true}
	repo.graph = service.BundleGraph{Enabled: true, MaxDepth: 2, Groups: map[int64]*service.Group{
		entry: {ID: entry, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard},
		leaf:  {ID: leaf, Status: service.StatusActive, Platform: service.PlatformOpenAI, SubscriptionType: service.SubscriptionTypeStandard, AllowImageGeneration: true},
	}, Bundles: map[int64]*service.VirtualBundle{entry: {GroupID: entry, Name: "suite", State: "published", Revision: 1, Published: []service.BundleRoute{
		{ID: 1, Capability: "chat", Endpoint: "responses", Enabled: true, MatchType: "any", TargetID: leaf},
		{ID: 2, Capability: "image", Endpoint: "images_realtime", Enabled: true, MatchType: "any", TargetID: leaf},
	}}}}
	repo.key.Group = repo.graph.Groups[entry]
	codex, _ := service.DefaultBundleClientProfile("codex")
	repo.profiles = []service.BundleClientProfile{codex}
	h := VirtualBundleHandler{Keys: service.NewAPIKeyService(repo, nil, nil, nil, nil, nil, nil), Settings: service.NewSettingService(bundleDirectorySettings{}, nil)}
	router := gin.New()
	imageAvailable := true
	for _, path := range []string{"/v1/models", "/v1/capabilities", "/backend-api/codex/models"} {
		router.GET(path, func(c *gin.Context) {
			policy, err := h.Settings.MediaStudioPolicy(c.Request.Context())
			require.NoError(t, err)
			h.serveDirectory(c, repo.key, repo.graph, repo.scopes, policy, func(_ context.Context, _ *service.Group, e service.BundleEndpoint) ([]string, error) {
				switch e.Scope {
				case "responses":
					return []string{"gpt-5"}, nil
				case "images_realtime":
					if imageAvailable {
						return []string{"gpt-image-1"}, nil
					}
				}
				return nil, nil
			})
		})
	}
	h.RegisterAdmin(router.Group("/api/v1/admin/bundles"))
	call := func(path, etag string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("If-None-Match", etag)
		router.ServeHTTP(rec, req)
		return rec
	}
	regular := call("/v1/models", "")
	require.Equal(t, 200, regular.Code)
	require.Contains(t, regular.Body.String(), "gpt-image-1")
	etag := regular.Header().Get("ETag")
	require.NotEmpty(t, etag)
	require.Equal(t, 304, call("/v1/models", etag).Code)
	repo.onRecheck = func() { imageAvailable = false }
	updated := call("/v1/models", etag)
	require.Equal(t, 200, updated.Code)
	require.NotContains(t, updated.Body.String(), "gpt-image-1")
	require.NotEqual(t, etag, updated.Header().Get("ETag"))
	repo.onRecheck, imageAvailable = nil, true
	filtered := call("/v1/models?client_profile=codex&format=openai", etag)
	require.Equal(t, 200, filtered.Code)
	require.NotContains(t, filtered.Body.String(), "gpt-image-1")
	require.NotEqual(t, etag, filtered.Header().Get("ETag"))
	manifest := call("/backend-api/codex/models", etag)
	require.Equal(t, 200, manifest.Code)
	require.Contains(t, manifest.Body.String(), `"models"`)
	require.NotContains(t, manifest.Body.String(), "gpt-image-1", "the Codex path selects the client profile")
	formatOnly := call("/v1/models?format=codex", "")
	require.Equal(t, http.StatusOK, formatOnly.Code)
	require.Contains(t, formatOnly.Body.String(), "gpt-image-1", "serialization alone must not apply client filtering")
	caps := call("/v1/capabilities", "")
	require.Equal(t, 200, caps.Code)
	require.Contains(t, caps.Body.String(), "gpt-image-1")
	require.NotContains(t, caps.Body.String(), "bgm")
	repo.scopes = []string{"image"}
	scoped := call("/v1/models?scope=all", etag)
	require.Equal(t, 200, scoped.Code)
	require.NotContains(t, scoped.Body.String(), "gpt-5")
	repo.scopes = nil
	repo.revoked = true
	revoked := call("/v1/models", etag)
	require.Equal(t, 403, revoked.Code)
	require.Empty(t, revoked.Header().Get("ETag"))
	simReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/bundles/client-profiles/simulate", strings.NewReader(`{"path":"/backend-api/codex/models"}`))
	simReq.Header.Set("Content-Type", "application/json")
	sim := httptest.NewRecorder()
	router.ServeHTTP(sim, simReq)
	require.Equal(t, 200, sim.Code)
	require.Contains(t, sim.Body.String(), "codex_manifest")
}

package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type walletRouteSettings struct {
	service.SettingRepository
	value       string
	mediaPolicy string
}

func (r *walletRouteSettings) GetValue(_ context.Context, key string) (string, error) {
	switch key {
	case "image_studio_wallet":
		return r.value, nil
	case "media_studio_model_policy":
		if r.mediaPolicy != "" {
			return r.mediaPolicy, nil
		}
	}
	return "", service.ErrSettingNotFound
}

func (r *walletRouteSettings) CompareAndSet(_ context.Context, key, before, after string) (bool, error) {
	if key != "media_studio_model_policy" || before != r.mediaPolicy {
		return false, nil
	}
	r.mediaPolicy = after
	return true, nil
}

type walletRouteGroups struct{ group *service.Group }

func (r walletRouteGroups) GetByIDLite(_ context.Context, id int64) (*service.Group, error) {
	if id != r.group.ID {
		return nil, service.ErrGroupNotFound
	}
	return r.group, nil
}

type walletRouteKeys struct{ service.APIKeyRepository }

func (walletRouteKeys) ListImageStudioKeys(context.Context, int64, pagination.PaginationParams) ([]service.ImageStudioKey, *pagination.PaginationResult, error) {
	return []service.ImageStudioKey{}, &pagination.PaginationResult{}, nil
}

type walletRoutePricing struct{}

func (walletRoutePricing) BatchImageUnitPrice(context.Context, *service.BatchImageJob) (float64, error) {
	return 0, service.ErrBatchImageSettlementPricingMissing
}

type walletRouteAccounts struct {
	service.BatchImageAccountSelectionRepository
	account *service.Account
}

func (r walletRouteAccounts) GetByIDs(_ context.Context, ids []int64) ([]*service.Account, error) {
	if len(ids) == 1 && ids[0] == r.account.ID {
		return []*service.Account{r.account}, nil
	}
	return nil, nil
}

func (walletRouteAccounts) ListSchedulableByGroupIDAndPlatform(context.Context, int64, string) ([]service.Account, error) {
	return nil, nil
}

type walletRouteProvider struct{ service.BatchImageProvider }

func (walletRouteProvider) Name() string                          { return service.BatchImageProviderOpenAI }
func (walletRouteProvider) SupportsAccount(*service.Account) bool { return true }

type walletRouteJobs struct{ studioJobsRepo }

func (r *walletRouteJobs) GetBatchImageJobByBatchIDForOwner(ctx context.Context, user, key int64, id string) (*service.BatchImageJob, error) {
	if user != 7 || key != service.ImageStudioWalletOwnerSlot {
		return nil, service.ErrBatchImageJobNotFound
	}
	return r.studioJobsRepo.GetBatchImageJobByBatchIDForOwner(ctx, user, key, id)
}

func (*walletRouteJobs) GetBatchImageJobByIdempotencyKey(context.Context, int64, int64, string) (*service.BatchImageJob, error) {
	return nil, service.ErrBatchImageJobNotFound
}

func (*walletRouteJobs) CreateBatchImageJob(_ context.Context, p service.CreateBatchImageJobParams) (*service.BatchImageJob, error) {
	return &service.BatchImageJob{BatchID: p.BatchID, UserID: p.UserID, APIKeyID: p.APIKeyID,
		StudioGroupID: p.StudioGroupID, HoldAmount: p.HoldAmount}, nil
}

func (*walletRouteJobs) RecordBatchImageJobSubmitFailure(context.Context, string, string, string, bool) error {
	return nil
}

func (*walletRouteJobs) MarkBatchImageJobUserDeleted(context.Context, int64, int64, string, time.Time) error {
	return nil
}

type walletRouteBilling struct {
	service.UsageBillingRepository
	reservations []service.BatchImageBalanceHoldCommand
}

func (r *walletRouteBilling) ReserveBatchImageBalance(_ context.Context, cmd *service.BatchImageBalanceHoldCommand) (*service.BatchImageBalanceHoldResult, error) {
	r.reservations = append(r.reservations, *cmd)
	return nil, service.ErrBatchImageInsufficientBalance
}

func TestImageStudioWalletRoutesRequireLoginButNotAPIKeyOrGroupMembership(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{BatchImage: config.BatchImageConfig{Enabled: true}}
	cfg.Gateway.MaxBodySize = 1024 * 1024
	repo := &walletRouteSettings{value: `{"group_id":45,"account_ids":[249]}`}
	settings := service.NewSettingService(repo, cfg)
	const model = "gpt-image-2.6-flare"
	price := 0.20
	group := &service.Group{ID: 45, Status: service.StatusActive, Platform: service.PlatformOpenAI,
		SubscriptionType: service.SubscriptionTypeStandard, AllowImageGeneration: true, IsExclusive: true,
		RateMultiplier: 1, BatchImageHoldMultiplier: 1, ModelPricing: []service.ChannelModelPricing{{
			Models: []string{model}, BillingMode: service.BillingModeImage, Currency: service.PricingCurrencyCNY,
			Intervals: []service.PricingInterval{{TierLabel: "1K", PerRequestPrice: &price}},
		}},
	}
	account := &service.Account{ID: 249, Status: service.StatusActive, Schedulable: true, Platform: service.PlatformOpenAI,
		Type: service.AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{model: model}},
	}
	keys := service.NewAPIKeyService(walletRouteKeys{}, nil, nil, nil, nil, nil, cfg)
	jobs := &walletRouteJobs{}
	billing := &walletRouteBilling{}
	batch := handler.NewBatchImageHandler(&service.BatchImagePublicService{
		Config: cfg, Repo: jobs, GroupRepo: walletRouteGroups{group}, AccountRepo: walletRouteAccounts{account: account},
		BillingRepo: billing, Pricing: walletRoutePricing{}, ProviderRegistry: service.NewBatchImageProviderRegistry(walletRouteProvider{}),
	}, nil, nil)
	router := gin.New()
	authenticated := router.Group("/api/v1", func(c *gin.Context) {
		subject := middleware.AuthSubject{UserID: 7, RestrictPublicGroups: true}
		switch c.GetHeader("Authorization") {
		case "Bearer unassigned":
		case "Bearer other-user":
			subject.UserID = 8
		default:
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Set(string(middleware.ContextKeyUser), subject)
	})
	registerImageStudioRoutes(authenticated, &handler.Handlers{APIKey: handler.NewAPIKeyHandler(keys), BatchImage: batch}, keys, nil, cfg, settings)
	request := func(method, path, auth, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/v1/image-studio"+path, strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", "one-keyless-image")
		}
		router.ServeHTTP(w, req)
		return w
	}
	get := func(path, auth string) *httptest.ResponseRecorder { return request(http.MethodGet, path, auth, "") }
	const payload = `{"model":"gpt-image-2.6-flare","image_size":"1K","items":[{"custom_id":"one","prompt":"a pear"}]}`
	t.Run("keyless catalogue", func(t *testing.T) {
		directory := get("/keys", "unassigned")
		require.Equal(t, http.StatusOK, directory.Code)
		require.Equal(t, "on", directory.Header().Get("X-Image-Studio-Wallet"))
		require.Contains(t, directory.Body.String(), `"items":[]`)
		models := get("/wallet/batches/models", "unassigned")
		require.Equal(t, http.StatusOK, models.Code, models.Body.String())
		require.Contains(t, models.Body.String(), model)
	})
	t.Run("keyless submit reaches the user's balance before the upstream", func(t *testing.T) {
		w := request(http.MethodPost, "/wallet/batches", "unassigned", payload)
		require.Equal(t, http.StatusPaymentRequired, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "BATCH_IMAGE_INSUFFICIENT_BALANCE")
		require.Len(t, billing.reservations, 1)
		require.EqualValues(t, 7, billing.reservations[0].UserID)
		require.Equal(t, service.ImageStudioWalletOwnerSlot, billing.reservations[0].APIKeyID)
		require.Equal(t, price, billing.reservations[0].HoldAmount)
	})
	t.Run("login and legacy key boundaries", func(t *testing.T) {
		require.Equal(t, http.StatusUnauthorized, get("/wallet/batches/models", "").Code)
		require.Equal(t, http.StatusUnauthorized, request(http.MethodPost, "/wallet/batches", "", payload).Code)
		require.Equal(t, http.StatusBadRequest, get("/batches/models", "unassigned").Code, "legacy route still requires a key")
		require.Equal(t, http.StatusNotFound, get("/wallet/batches/batch-owned", "other-user").Code)
	})
	t.Run("model policy hides a priced model and prevents only new orders", func(t *testing.T) {
		prior, err := settings.MediaStudioPolicy(t.Context())
		require.NoError(t, err)
		_, err = settings.UpdateMediaStudioPolicy(t.Context(), service.MediaStudioPolicyChange{ExpectedRevision: prior.Revision, Kind: service.MediaStudioImage, Model: model, Policy: service.MediaStudioModelPolicy{Disabled: true, OfficialPrices: map[string]service.MediaStudioOfficialPrice{}}})
		require.NoError(t, err)
		models := get("/wallet/batches/models", "unassigned")
		require.Equal(t, http.StatusOK, models.Code, models.Body.String())
		require.NotContains(t, models.Body.String(), model)
		before := len(billing.reservations)
		blocked := request(http.MethodPost, "/wallet/batches", "unassigned", payload)
		require.Equal(t, http.StatusForbidden, blocked.Code, blocked.Body.String())
		require.Contains(t, blocked.Body.String(), "MEDIA_STUDIO_MODEL_DISABLED")
		require.Len(t, billing.reservations, before)
		require.Equal(t, http.StatusOK, get("/wallet/batches/batch-owned", "unassigned").Code)
	})
	t.Run("missing configuration group fails closed", func(t *testing.T) {
		repo.value = `{"group_id":46,"account_ids":[249]}`
		require.Equal(t, "off", get("/keys", "unassigned").Header().Get("X-Image-Studio-Wallet"))
		require.Equal(t, http.StatusForbidden, get("/wallet/batches/models", "unassigned").Code)
		require.Equal(t, http.StatusForbidden, request(http.MethodPost, "/wallet/batches", "unassigned", payload).Code)
	})
	t.Run("pause blocks new work but leaves history", func(t *testing.T) {
		repo.value = `{"group_id":0,"account_ids":[]}`
		require.Equal(t, "off", get("/keys", "unassigned").Header().Get("X-Image-Studio-Wallet"))
		require.Equal(t, http.StatusForbidden, get("/wallet/batches/models", "unassigned").Code)
		require.Equal(t, http.StatusForbidden, request(http.MethodPost, "/wallet/batches", "unassigned", payload).Code)
		require.Equal(t, http.StatusOK, get("/wallet/batches/gallery", "unassigned").Code)
		require.Equal(t, http.StatusOK, get("/wallet/batches/batch-owned", "unassigned").Code)
		require.Equal(t, []int64{7, service.ImageStudioWalletOwnerSlot}, jobs.owner)
	})
}

type walletRouteMultiAccounts struct {
	service.BatchImageAccountSelectionRepository
	accounts []*service.Account
}

func (r walletRouteMultiAccounts) GetByIDs(_ context.Context, ids []int64) ([]*service.Account, error) {
	var out []*service.Account
	for _, id := range ids {
		for _, a := range r.accounts {
			if a.ID == id {
				out = append(out, a)
			}
		}
	}
	return out, nil
}

// This fixture supplies accounts from wallet configuration, not group bindings.
func (walletRouteMultiAccounts) ListSchedulableByGroupIDAndPlatform(context.Context, int64, string) ([]service.Account, error) {
	return nil, nil
}

type walletRouteVertexProvider struct{ service.BatchImageProvider }

func (walletRouteVertexProvider) Name() string                          { return service.BatchImageProviderVertex }
func (walletRouteVertexProvider) SupportsAccount(*service.Account) bool { return true }

func TestAggregatedImageWalletPlainAPIKeyRoutesAcrossProviders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{BatchImage: config.BatchImageConfig{Enabled: true}}
	cfg.Gateway.MaxBodySize = 1024 * 1024
	repo := &walletRouteSettings{value: `{"group_id":45,"account_ids":[3,249]}`}
	settings := service.NewSettingService(repo, cfg)
	priceOpenAI := 0.20
	priceGemini := 0.413952
	groupID := int64(45)
	group := &service.Group{
		ID: groupID, Status: service.StatusActive, Platform: service.PlatformOpenAI,
		SubscriptionType: service.SubscriptionTypeStandard, AllowImageGeneration: true,
		AllowBatchImageGeneration: true, IsExclusive: false,
		RateMultiplier: 1, ImageRateIndependent: true, ImageRateMultiplier: 1,
		BatchImageDiscountMultiplier: 1, BatchImageHoldMultiplier: 1,
		ModelAllowlist: service.GroupModelAllowlist{
			Enabled: true,
			Models:  []string{"gpt-image-2.6-flare", "gemini-3-pro-image"},
		},
		ModelPricing: []service.ChannelModelPricing{
			{
				Models: []string{"gpt-image-2.6-flare"}, BillingMode: service.BillingModeImage, Currency: service.PricingCurrencyCNY,
				Intervals: []service.PricingInterval{{TierLabel: "1K", PerRequestPrice: &priceOpenAI}},
			},
			{
				Models: []string{"gemini-3-pro-image"}, BillingMode: service.BillingModeImage, Currency: service.PricingCurrencyCNY,
				Intervals: []service.PricingInterval{{TierLabel: "1K", PerRequestPrice: &priceGemini}},
			},
		},
	}
	accounts := []*service.Account{
		{
			ID: 3, Status: service.StatusActive, Schedulable: true, Platform: service.PlatformGemini,
			Type:        service.AccountTypeServiceAccount,
			Credentials: map[string]any{"model_mapping": map[string]any{"gemini-3-pro-image": "gemini-3-pro-image"}},
		},
		{
			ID: 249, Status: service.StatusActive, Schedulable: true, Platform: service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Credentials: map[string]any{"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6-flare"}},
		},
	}
	jobs := &walletRouteJobs{}
	billing := &walletRouteBilling{}
	batch := handler.NewBatchImageHandler(&service.BatchImagePublicService{
		Config: cfg, Repo: jobs, GroupRepo: walletRouteGroups{group}, AccountRepo: walletRouteMultiAccounts{accounts: accounts},
		BillingRepo: billing, Pricing: walletRoutePricing{},
		ProviderRegistry: service.NewBatchImageProviderRegistry(walletRouteProvider{}, walletRouteVertexProvider{}),
	}, nil, nil)
	batch.SetImageStudioWalletSettings(settings)

	apiKey := &service.APIKey{ID: 196, UserID: 9, GroupID: &groupID, Group: group}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
		c.Next()
	})
	router.GET("/v1/media/image/models", batch.Models)
	router.POST("/v1/media/image/jobs", batch.Submit)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/media/image/models", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"gemini-3-pro-image"`)
	require.Contains(t, w.Body.String(), `"gpt-image-2.6-flare"`)
	require.Contains(t, w.Body.String(), `0.413952`)

	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/media/image/jobs",
		strings.NewReader(`{"model":"gemini-3-pro-image","provider":"vertex","image_size":"1K","items":[{"custom_id":"s1","prompt":"cat"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "agg-img-key-1")
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusPaymentRequired, w.Code, w.Body.String())
	require.Len(t, billing.reservations, 1)
	require.EqualValues(t, 9, billing.reservations[0].UserID)
	require.EqualValues(t, 196, billing.reservations[0].APIKeyID)
	require.InDelta(t, priceGemini, billing.reservations[0].HoldAmount, 1e-9)
}

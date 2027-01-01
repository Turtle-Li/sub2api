//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func newKieImageAccount(id int64, priority int) Account {
	return Account{
		ID:          id,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Priority:    priority,
		Concurrency: 5,
		Credentials: map[string]any{
			"api_key":  "kie-secret-key",
			"base_url": kieImageDefaultOriginURL,
			"model_mapping": map[string]any{
				"suno-v6":             "V6",
				"suno-v6-mini":        "V6_MINI",
				KieSeedream55Model:    kieSeedream55T2IModel,
				GoodPutWanImageModel:  kieWan27ImageModel,
				KieWan27ImageProModel: kieWan27ImageProModel,
			},
		},
		Extra: map[string]any{
			"bgm_provider":      kieBGMProviderID,
			"bgm_default_model": "V6",
		},
	}
}

func TestKieImageAccountMatchingAndBGMCoexistence(t *testing.T) {
	acc := newKieImageAccount(266, 1)
	require.True(t, isKieImageAccount(&acc, KieSeedream55Model))
	require.True(t, isKieImageAccount(&acc, GoodPutWanImageModel))
	require.True(t, isKieImageAccount(&acc, KieWan27ImageProModel))
	require.False(t, isKieImageAccount(&acc, "doubao-seedream-5-0-pro-260628"))
	require.False(t, isKieImageAccount(&acc, "gpt-image-2.6-flare"))
	require.True(t, isImageStudioWalletAccount(&acc))

	// Sharing account #266 with Suno BGM must never expose image models in the BGM catalog.
	bgmMap := kieModelMap(&acc)
	require.Equal(t, map[string]string{
		"suno-v6":      "V6",
		"suno-v6-mini": "V6_MINI",
	}, bgmMap)

	require.True(t, batchImageAccountSupportsProviderModel(BatchImageProviderSeedream, &acc, KieSeedream55Model))
	require.True(t, batchImageAccountSupportsProviderModel(BatchImageProviderWan, &acc, GoodPutWanImageModel))
	require.True(t, batchImageAccountSupportsProviderModel(BatchImageProviderWan, &acc, KieWan27ImageProModel))
	require.False(t, batchImageAccountSupportsProviderModel(BatchImageProviderSeedream, &acc, GoodPutWanImageModel))
}

func TestOrderWanImageAccountsWithKieRouting(t *testing.T) {
	gp := newGoodPutWanImageAccount(256, 1)
	kie := newKieImageAccount(266, 2)
	vso := newVSOWanImageAccount(252, 1)

	makeProvider := func(priceBody string, status int) *OpenAIImagesBatchProvider {
		gw := &OpenAIGatewayService{
			cfg:                &config.Config{},
			concurrencyService: NewConcurrencyService(&museSlotCache{}),
			httpUpstream: &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: status,
						Body:       io.NopCloser(strings.NewReader(priceBody)),
						Header:     make(http.Header),
					}, nil
				},
			},
		}
		return newBridgeImagesProvider(&config.Config{}, newFakeOpenAIImageBatchStore(), gw, BatchImageProviderWan)
	}

	t.Run("wan2.7-image text-only prefers GoodPut then Kie then VSO when GoodPut <= 0.19", func(t *testing.T) {
		p := makeProvider(goodPutWanImageCatalogJSON("0.10"), http.StatusOK)
		ordered := orderWanImageAccounts(context.Background(), p, []Account{vso, kie, gp}, GoodPutWanImageModel, false)
		require.Equal(t, []int64{256, 266, 252}, []int64{ordered[0].ID, ordered[1].ID, ordered[2].ID})
	})

	t.Run("wan2.7-image with reference images skips GoodPut and prefers Kie over VSO", func(t *testing.T) {
		p := makeProvider(goodPutWanImageCatalogJSON("0.10"), http.StatusOK)
		ordered := orderWanImageAccounts(context.Background(), p, []Account{vso, gp, kie}, GoodPutWanImageModel, true)
		require.Equal(t, []int64{266, 252}, []int64{ordered[0].ID, ordered[1].ID})
	})

	t.Run("wan2.7-image when GoodPut exceeds ceiling prefers Kie over VSO", func(t *testing.T) {
		p := makeProvider(goodPutWanImageCatalogJSON("0.25"), http.StatusOK)
		ordered := orderWanImageAccounts(context.Background(), p, []Account{vso, gp, kie}, GoodPutWanImageModel, false)
		require.Equal(t, []int64{266, 252}, []int64{ordered[0].ID, ordered[1].ID})
	})

	t.Run("wan2.7-image-pro prefers Kie over VSO regardless of references", func(t *testing.T) {
		p := makeProvider(goodPutWanImageCatalogJSON("0.10"), http.StatusOK)
		ordered := orderWanImageAccounts(context.Background(), p, []Account{vso, kie}, KieWan27ImageProModel, false)
		require.Equal(t, []int64{266, 252}, []int64{ordered[0].ID, ordered[1].ID})
	})
}

func TestKieSeedream55TextAndImageToImageEndToEnd(t *testing.T) {
	pngBytes := goodPutTestPNG(t)
	acc := newKieImageAccount(266, 1)

	t.Run("text-to-image submits async task, polls waiting then success, downloads without auth header", func(t *testing.T) {
		var createCalls, pollCalls, downloadCalls atomic.Int32
		gw := &OpenAIGatewayService{
			cfg:                &config.Config{},
			concurrencyService: NewConcurrencyService(&museSlotCache{}),
			httpUpstream: &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					switch {
					case req.Method == http.MethodPost && req.URL.String() == "https://api.kie.ai/api/v1/jobs/createTask":
						createCalls.Add(1)
						require.Equal(t, "Bearer kie-secret-key", req.Header.Get("Authorization"))
						var payload map[string]any
						require.NoError(t, json.NewDecoder(req.Body).Decode(&payload))
						require.Equal(t, kieSeedream55T2IModel, payload["model"])
						input := payload["input"].(map[string]any)
						require.Equal(t, "2K", input["size"])
						require.Equal(t, "16:9", input["aspect_ratio"])
						require.Equal(t, "png", input["output_format"])
						_, hasRefs := input["image_urls"]
						require.False(t, hasRefs)
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       io.NopCloser(strings.NewReader(`{"code":200,"msg":"success","data":{"taskId":"kie_task_55_t2i_001"}}`)),
							Header:     make(http.Header),
						}, nil
					case req.Method == http.MethodGet && strings.HasPrefix(req.URL.String(), "https://api.kie.ai/api/v1/jobs/recordInfo?taskId=kie_task_55_t2i_001"):
						n := pollCalls.Add(1)
						require.Equal(t, "Bearer kie-secret-key", req.Header.Get("Authorization"))
						if n == 1 {
							return &http.Response{
								StatusCode: http.StatusOK,
								Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":{"taskId":"kie_task_55_t2i_001","state":"generating"}}`)),
								Header:     make(http.Header),
							}, nil
						}
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":{"taskId":"kie_task_55_t2i_001","state":"success","resultJson":"{\"resultUrls\":[\"https://tempfile.aiquickdraw.com/out/demo.png\"]}"}}`)),
							Header:     make(http.Header),
						}, nil
					case req.Method == http.MethodGet && req.URL.String() == "https://tempfile.aiquickdraw.com/out/demo.png":
						downloadCalls.Add(1)
						require.Empty(t, req.Header.Get("Authorization"), "must never leak Kie API key to output CDN")
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       io.NopCloser(bytes.NewReader(pngBytes)),
							Header:     make(http.Header),
						}, nil
					default:
						t.Fatalf("unexpected request: %s %s", req.Method, req.URL.String())
						return nil, nil
					}
				},
			},
		}
		store := newFakeOpenAIImageBatchStore()
		cfg := &config.Config{BatchImage: config.BatchImageConfig{DeliveryCOSPrefix: testOpenAIImageBatchObjectPrefix}}
		p := newBridgeImagesProvider(cfg, store, gw, BatchImageProviderSeedream)
		require.True(t, p.SubmissionAvailable())
		require.True(t, p.supportsModel(KieSeedream55Model))

		job := &BatchImageJob{BatchID: "imgbatch_kie_55_t2i", Provider: BatchImageProviderSeedream, Model: KieSeedream55Model, ItemCount: 1}
		accepted, err := p.Submit(t.Context(), job, &acc, BatchImageInput{
			BatchID:          job.BatchID,
			Model:            KieSeedream55Model,
			ImageSize:        "2K",
			AspectRatio:      "16:9",
			ResponseMimeType: "image/png",
			Items:            []BatchImageInputItem{{CustomID: "one", Prompt: "a crisp studio watch"}},
		})
		require.NoError(t, err)
		job.ProviderJobName = &accepted.ProviderJobName
		job.ProviderInputRef = &accepted.ProviderInputRef

		var st *BatchProviderStatus
		for range 5 {
			st, err = p.Advance(t.Context(), job, &acc)
			require.NoError(t, err)
			if st.Done {
				break
			}
		}
		require.True(t, st.Done)
		require.Equal(t, BatchProviderStateSucceeded, st.InternalState)
		require.Equal(t, int32(1), createCalls.Load())
		require.Equal(t, int32(2), pollCalls.Load())
		require.Equal(t, int32(1), downloadCalls.Load())
	})

	t.Run("image-to-image uploads references before beforeUpstream and switches to image-to-image model", func(t *testing.T) {
		var uploadCalls, createCalls atomic.Int32
		gw := &OpenAIGatewayService{
			cfg:                &config.Config{},
			concurrencyService: NewConcurrencyService(&museSlotCache{}),
			httpUpstream: &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					switch {
					case req.Method == http.MethodPost && req.URL.String() == kieImageUploadURL:
						uploadCalls.Add(1)
						require.Equal(t, "Bearer kie-secret-key", req.Header.Get("Authorization"))
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       io.NopCloser(strings.NewReader(`{"success":true,"code":200,"data":{"downloadUrl":"https://tempfile.redpandaai.co/sub2-image-ref/r1.png"}}`)),
							Header:     make(http.Header),
						}, nil
					case req.Method == http.MethodPost && req.URL.String() == "https://api.kie.ai/api/v1/jobs/createTask":
						createCalls.Add(1)
						var payload map[string]any
						require.NoError(t, json.NewDecoder(req.Body).Decode(&payload))
						require.Equal(t, kieSeedream55I2IModel, payload["model"])
						input := payload["input"].(map[string]any)
						urls := input["image_urls"].([]any)
						require.Equal(t, []any{"https://tempfile.redpandaai.co/sub2-image-ref/r1.png"}, urls)
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":{"taskId":"kie_task_55_i2i_002"}}`)),
							Header:     make(http.Header),
						}, nil
					default:
						t.Fatalf("unexpected request: %s %s", req.Method, req.URL.String())
						return nil, nil
					}
				},
			},
		}
		store := newFakeOpenAIImageBatchStore()
		cfg := &config.Config{BatchImage: config.BatchImageConfig{DeliveryCOSPrefix: testOpenAIImageBatchObjectPrefix}}
		p := newBridgeImagesProvider(cfg, store, gw, BatchImageProviderSeedream)
		exec := p.executor.(*bridgeImageExecutor)

		beforeCalled := false
		_, err := exec.Execute(t.Context(), &acc, OpenAIImageBatchItemRequest{
			BatchID:     "imgbatch_kie_55_i2i",
			StateKey:    "prefix/state/001.upstream",
			Model:       KieSeedream55Model,
			Prompt:      "keep same subject in rain",
			ImageSize:   "1K",
			AspectRatio: "1:1",
			ReferenceImages: []BatchImageReference{
				{MimeType: "image/png", Data: pngBytes},
			},
		}, func() error {
			require.Equal(t, int32(1), uploadCalls.Load(), "reference upload must finish before durable attempt claim")
			beforeCalled = true
			return nil
		})
		require.ErrorIs(t, err, errImageBatchItemPending)
		require.True(t, beforeCalled)
		require.Equal(t, int32(1), createCalls.Load())
	})

	t.Run("rejects more than 4 references on Seedream 5.5 and 4K with references on wan2.7-image-pro", func(t *testing.T) {
		gw := &OpenAIGatewayService{
			cfg:                &config.Config{},
			concurrencyService: NewConcurrencyService(&museSlotCache{}),
			httpUpstream: &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					t.Fatalf("invalid inputs must fail before any upstream call: %s", req.URL.String())
					return nil, nil
				},
			},
		}
		seedreamExec := newBridgeImagesProvider(&config.Config{}, newFakeOpenAIImageBatchStore(), gw, BatchImageProviderSeedream).executor.(*bridgeImageExecutor)
		fiveRefs := make([]BatchImageReference, 5)
		for i := range fiveRefs {
			fiveRefs[i] = BatchImageReference{MimeType: "image/png", Data: pngBytes}
		}
		_, err := seedreamExec.Execute(t.Context(), &acc, OpenAIImageBatchItemRequest{
			Model:           KieSeedream55Model,
			Prompt:          "too many refs",
			ImageSize:       "2K",
			AspectRatio:     "1:1",
			ReferenceImages: fiveRefs,
		}, func() error { t.Fatal("beforeUpstream must not run"); return nil })
		require.ErrorIs(t, err, ErrBatchImageProviderInvalidInput)

		wanExec := newBridgeImagesProvider(&config.Config{}, newFakeOpenAIImageBatchStore(), gw, BatchImageProviderWan).executor.(*bridgeImageExecutor)
		_, err = wanExec.Execute(t.Context(), &acc, OpenAIImageBatchItemRequest{
			Model:           KieWan27ImageProModel,
			Prompt:          "4k with ref",
			ImageSize:       "4K",
			AspectRatio:     "1:1",
			ReferenceImages: []BatchImageReference{{MimeType: "image/png", Data: pngBytes}},
		}, func() error { t.Fatal("beforeUpstream must not run"); return nil })
		require.ErrorIs(t, err, ErrBatchImageProviderInvalidInput)
	})
}

type rainflowTestAccountRepo struct {
	AccountRepository
	accounts []Account
}

type busySlotStubConcurrencyCache struct {
	ConcurrencyCache
	busyAccountIDs map[int64]bool
}

func (c *busySlotStubConcurrencyCache) AcquireAccountSlot(_ context.Context, accountID int64, _ int, _ string) (bool, error) {
	if c.busyAccountIDs[accountID] {
		return false, nil
	}
	return true, nil
}

func (c *busySlotStubConcurrencyCache) ReleaseAccountSlot(_ context.Context, _ int64, _ string) error {
	return nil
}

func (r *rainflowTestAccountRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, _ int64, _ string) ([]Account, error) {
	return append([]Account(nil), r.accounts...), nil
}

func (r *rainflowTestAccountRepo) SetTempUnschedulable(_ context.Context, _ int64, _ time.Time, _ string) error {
	return nil
}

func TestRainflowBareGPTImageMappingPriorityAndDeterministicFallback(t *testing.T) {
	pngBytes := goodPutTestPNG(t)
	pngB64 := base64.StdEncoding.EncodeToString(pngBytes)

	rainflow := Account{
		ID:          251,
		Name:        "公益生图-rainflow",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Priority:    1,
		Concurrency: 10,
		Credentials: map[string]any{
			"api_key":  "rf-key",
			"base_url": "https://chatgpt.rainflow.foo/studio/v1",
			"model_mapping": map[string]any{
				"gpt-image-2":            "gpt-image-2",
				"gpt-image-2.5":          "gpt-image-2.5",
				"gpt-image-2.6":          "gpt-image-2.6",
				"gpt-image-2.5-flare":    "gpt-image-2.5",
				"gpt-image-2.5-sunburst": "gpt-image-2.5",
				"gpt-image-2.6-flare":    "gpt-image-2.6",
				"gpt-image-2.6-sunburst": "gpt-image-2.6",
			},
		},
	}
	official := Account{
		ID:          267,
		Name:        "official-api-key",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Priority:    2,
		Concurrency: 5,
		Credentials: map[string]any{
			"api_key":  "sk-official",
			"base_url": "https://api.openai.com",
			"model_mapping": map[string]any{
				"gpt-image-2.6-flare":    "gpt-image-2.6-flare",
				"gpt-image-2.6-sunburst": "gpt-image-2.6-sunburst",
			},
		},
	}

	t.Run("accepts rainflow bare gpt-image-2.6/2.5 mappings while keeping bare IDs hidden and cross-family mappings blocked", func(t *testing.T) {
		require.True(t, batchImageAccountSupportsProviderModel(BatchImageProviderOpenAI, &rainflow, "gpt-image-2.6-flare"))
		require.True(t, batchImageAccountSupportsProviderModel(BatchImageProviderOpenAI, &rainflow, "gpt-image-2.6-sunburst"))
		require.True(t, batchImageAccountSupportsProviderModel(BatchImageProviderOpenAI, &rainflow, "gpt-image-2.5-flare"))
		require.False(t, batchImageAccountSupportsProviderModel(BatchImageProviderOpenAI, &rainflow, "gpt-image-2.6"))
		require.False(t, batchImageAccountSupportsProviderModel(BatchImageProviderOpenAI, &rainflow, "gpt-image-2.5"))
		_, bareOk := batchImageModelPlatform("gpt-image-2.6")
		require.False(t, bareOk)

		crossFamily := Account{
			ID:       999,
			Platform: PlatformOpenAI,
			Type:     AccountTypeAPIKey,
			Credentials: map[string]any{
				"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.5"},
			},
		}
		require.False(t, batchImageAccountSupportsProviderModel(BatchImageProviderOpenAI, &crossFamily, "gpt-image-2.6-flare"))
	})

	t.Run("falls back to #267 seamlessly when #251 deterministically rejects with 429 rate limit", func(t *testing.T) {
		var hosts []string
		var models []string
		upstream := &goodPutImageStubUpstream{
			handler: func(req *http.Request) (*http.Response, error) {
				hosts = append(hosts, req.URL.Host)
				var payload map[string]any
				require.NoError(t, json.NewDecoder(req.Body).Decode(&payload))
				models = append(models, payload["model"].(string))
				if req.URL.Host == "chatgpt.rainflow.foo" {
					return &http.Response{
						StatusCode: http.StatusTooManyRequests,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"rate_limit_exceeded","type":"rate_limit_error","message":"daily free limit reached"}}`)),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"` + pngB64 + `","output_format":"png"}]}`)),
				}, nil
			},
		}
		groupID := int64(45)
		exec := &GatewayOpenAIImageBatchItemExecutor{
			Gateway: &OpenAIGatewayService{
				cfg:          &config.Config{},
				httpUpstream: upstream,
				accountRepo:  &rainflowTestAccountRepo{accounts: []Account{rainflow, official}},
			},
		}
		beforeCount := 0
		res, err := exec.Execute(t.Context(), &rainflow, OpenAIImageBatchItemRequest{
			BatchID:     "imgbatch_rf_fallback",
			GroupID:     &groupID,
			Model:       "gpt-image-2.6-flare",
			Prompt:      "a sunset over mountains",
			AspectRatio: "1:1",
		}, func() error {
			beforeCount++
			return nil
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		require.Equal(t, 1, beforeCount, "beforeUpstream must only run once")
		require.Equal(t, []string{"chatgpt.rainflow.foo", "api.openai.com"}, hosts)
		require.Equal(t, []string{"gpt-image-2.6", "gpt-image-2.6-flare"}, models)
	})

	t.Run("never falls back on ambiguous 500 error to avoid duplicate paid generation", func(t *testing.T) {
		var calls int
		upstream := &goodPutImageStubUpstream{
			handler: func(req *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{
					StatusCode: http.StatusInternalServerError,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"internal upstream error"}}`)),
				}, nil
			},
		}
		groupID := int64(45)
		exec := &GatewayOpenAIImageBatchItemExecutor{
			Gateway: &OpenAIGatewayService{
				cfg:          &config.Config{},
				httpUpstream: upstream,
				accountRepo:  &rainflowTestAccountRepo{accounts: []Account{rainflow, official}},
			},
		}
		_, err := exec.Execute(t.Context(), &rainflow, OpenAIImageBatchItemRequest{
			BatchID:     "imgbatch_rf_500",
			GroupID:     &groupID,
			Model:       "gpt-image-2.6-sunburst",
			Prompt:      "a rainy street",
			AspectRatio: "1:1",
		}, func() error { return nil })
		require.Error(t, err)
		require.Equal(t, 1, calls, "ambiguous 500 must never replay on another account")
	})

	t.Run("walks priority tiers free -> gifted apikey -> all remaining subscription accounts and excludes paid_fallback", func(t *testing.T) {
		openAIBatchImageFallbackCursor.Store(0)
		makeSub := func(id int64, host string) Account {
			return Account{
				ID:          id,
				Name:        host,
				Platform:    PlatformOpenAI,
				Type:        AccountTypeAPIKey,
				Status:      StatusActive,
				Schedulable: true,
				Priority:    5,
				Concurrency: 10,
				Credentials: map[string]any{
					"api_key":  "sk-" + host,
					"base_url": "https://" + host + "/v1",
					"model_mapping": map[string]any{
						"gpt-image-2.6-flare": "gpt-image-2.6-flare",
					},
				},
			}
		}
		sub1 := makeSub(249, "sub1.internal.example")
		sub2 := makeSub(269, "sub2.internal.example")
		sub3 := makeSub(270, "sub3.internal.example")
		sub4 := makeSub(271, "sub4.internal.example")
		sub5 := makeSub(272, "sub5.internal.example")
		oauthSub := Account{
			ID:          55, // Priority 1 for chat, must still run after API-Key image tiers.
			Name:        "oauth-sub-55",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeOAuth,
			Status:      StatusActive,
			Schedulable: true,
			Priority:    1,
			Concurrency: 5,
			Credentials: map[string]any{"access_token": "tok-55"},
		}
		paidReserve := Account{
			ID:          67,
			Name:        "ovooo-paid-fallback",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Priority:    1, // Even with low priority number, paid_fallback must stay excluded from image pool.
			Concurrency: 10,
			Extra:       map[string]any{PaidFallbackExtraKey: true},
			Credentials: map[string]any{
				"api_key":  "sk-ovooo",
				"base_url": "https://ovooo.example/v1",
				"model_mapping": map[string]any{
					"gpt-image-2.6-flare": "gpt-image-2.6-flare",
				},
			},
		}

		var hosts []string
		upstream := &goodPutImageStubUpstream{
			handler: func(req *http.Request) (*http.Response, error) {
				hosts = append(hosts, req.URL.Host)
				switch req.URL.Host {
				case "chatgpt.rainflow.foo":
					return &http.Response{
						StatusCode: http.StatusServiceUnavailable,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"Service temporarily unavailable: no available channels"}}`)),
					}, nil
				case "api.openai.com":
					return &http.Response{
						StatusCode: http.StatusTooManyRequests,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"rate_limit_exceeded","type":"rate_limit_error","message":"limit reached"}}`)),
					}, nil
				case "sub1.internal.example", "sub2.internal.example", "sub3.internal.example", "sub4.internal.example":
					return &http.Response{
						StatusCode: http.StatusForbidden,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"account quota forbidden"}}`)),
					}, nil
				case "sub5.internal.example":
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"` + pngB64 + `","output_format":"png"}]}`)),
					}, nil
				default:
					t.Fatalf("unexpected upstream host %q", req.URL.Host)
					return nil, nil
				}
			},
		}
		groupID := int64(45)
		exec := &GatewayOpenAIImageBatchItemExecutor{
			Gateway: &OpenAIGatewayService{
				cfg:          &config.Config{},
				httpUpstream: upstream,
				accountRepo:  &rainflowTestAccountRepo{accounts: []Account{paidReserve, oauthSub, sub5, sub2, official, sub4, sub1, sub3, rainflow}},
			},
		}
		res, err := exec.Execute(t.Context(), &rainflow, OpenAIImageBatchItemRequest{
			BatchID:     "imgbatch_rf_waterfall",
			GroupID:     &groupID,
			Model:       "gpt-image-2.6-flare",
			Prompt:      "a lighthouse at dusk",
			AspectRatio: "1:1",
		}, func() error { return nil })
		require.NoError(t, err)
		require.NotNil(t, res)
		require.Equal(t, []string{
			"chatgpt.rainflow.foo",
			"api.openai.com",
			"sub1.internal.example",
			"sub2.internal.example",
			"sub3.internal.example",
			"sub4.internal.example",
			"sub5.internal.example",
		}, hosts)
	})

	t.Run("round-robins across all remaining subscription accounts in the same tier and spills over on same-tier concurrency full", func(t *testing.T) {
		openAIBatchImageSelectCursor.Store(0)
		openAIBatchImageFallbackCursor.Store(0)
		makeSub := func(id int64, host string, conc int) Account {
			return Account{
				ID:          id,
				Name:        host,
				Platform:    PlatformOpenAI,
				Type:        AccountTypeAPIKey,
				Status:      StatusActive,
				Schedulable: true,
				Priority:    5,
				Concurrency: conc,
				Credentials: map[string]any{
					"api_key":       "sk-" + host,
					"base_url":      "https://" + host + "/v1",
					"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6-flare"},
				},
			}
		}
		sub1 := makeSub(249, "sub1.example", 1)
		sub2 := makeSub(269, "sub2.example", 1)
		sub3 := makeSub(270, "sub3.example", 1)
		oauthSub := Account{
			ID: 55, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Priority: 1,
			Credentials: map[string]any{"access_token": "tok-55"},
		}
		require.True(t, isImageStudioWalletAccount(&oauthSub), "unmapped OpenAI OAuth subscription account must be accepted into Studio wallet pool")

		// When free/gifted tiers are unavailable, initial selection distributes across all remaining subscription accounts.
		provider := NewOpenAIImagesBatchProvider(newFakeOpenAIImageBatchStore(), &GatewayOpenAIImageBatchItemExecutor{}, testOpenAIImageBatchObjectPrefix)
		groupID := int64(45)
		public := &BatchImagePublicService{
			AccountRepo:      &rainflowTestAccountRepo{accounts: []Account{oauthSub, sub3, sub1, sub2}},
			ProviderRegistry: NewBatchImageProviderRegistry(provider),
		}
		picked := make([]int64, 0, 3)
		for range 3 {
			_, sel, err := public.selectProviderAndAccountForRequest(t.Context(), BatchImageOwner{GroupID: &groupID}, BatchImageSubmitRequest{Model: "gpt-image-2.6-flare"})
			require.NoError(t, err)
			picked = append(picked, sel.ID)
		}
		require.Equal(t, []int64{249, 269, 270}, picked)

		// When sub1's slot is full, Execute spills over to same-tier idle sub2 (running beforeUpstream once).
		concCache := &busySlotStubConcurrencyCache{busyAccountIDs: map[int64]bool{249: true, 251: true}}
		var hosts []string
		upstream := &goodPutImageStubUpstream{
			handler: func(req *http.Request) (*http.Response, error) {
				hosts = append(hosts, req.URL.Host)
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"` + pngB64 + `","output_format":"png"}]}`)),
				}, nil
			},
		}
		exec := &GatewayOpenAIImageBatchItemExecutor{
			Gateway: &OpenAIGatewayService{
				cfg:                &config.Config{},
				httpUpstream:       upstream,
				accountRepo:        &rainflowTestAccountRepo{accounts: []Account{rainflow, official, sub1, sub2}},
				concurrencyService: NewConcurrencyService(concCache),
			},
		}
		beforeCalls := 0
		res, err := exec.Execute(t.Context(), &sub1, OpenAIImageBatchItemRequest{
			BatchID: "imgbatch_sub_busy_spillover", GroupID: &groupID, Model: "gpt-image-2.6-flare", Prompt: "cat", AspectRatio: "1:1",
		}, func() error {
			beforeCalls++
			return nil
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		require.Equal(t, 1, beforeCalls)
		require.Equal(t, []string{"sub2.example"}, hosts)

		// Higher-priority free relay (#251) being busy must NOT prematurely spill over into paid tier (#267).
		beforeCalls = 0
		_, err = exec.Execute(t.Context(), &rainflow, OpenAIImageBatchItemRequest{
			BatchID: "imgbatch_free_busy_wait", GroupID: &groupID, Model: "gpt-image-2.6-flare", Prompt: "cat", AspectRatio: "1:1",
		}, func() error {
			beforeCalls++
			return nil
		})
		require.ErrorIs(t, err, errBatchImageOpenAIAccountBusy)
		require.Zero(t, beforeCalls)
	})

	t.Run("falls back on pre-connect unreachable error and 400 model_not_found, but not on ambiguous mid-request EOF", func(t *testing.T) {
		groupID := int64(45)
		t.Run("pre-connect connection refused", func(t *testing.T) {
			var hosts []string
			upstream := &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					hosts = append(hosts, req.URL.Host)
					if req.URL.Host == "chatgpt.rainflow.foo" {
						return nil, errors.New("dial tcp 127.0.0.1:443: connect: connection refused")
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"` + pngB64 + `","output_format":"png"}]}`)),
					}, nil
				},
			}
			exec := &GatewayOpenAIImageBatchItemExecutor{
				Gateway: &OpenAIGatewayService{
					cfg:          &config.Config{},
					httpUpstream: upstream,
					accountRepo:  &rainflowTestAccountRepo{accounts: []Account{rainflow, official}},
				},
			}
			res, err := exec.Execute(t.Context(), &rainflow, OpenAIImageBatchItemRequest{
				BatchID:     "imgbatch_rf_unreachable",
				GroupID:     &groupID,
				Model:       "gpt-image-2.6-flare",
				Prompt:      "mountain lake",
				AspectRatio: "1:1",
			}, func() error { return nil })
			require.NoError(t, err)
			require.NotNil(t, res)
			require.Equal(t, []string{"chatgpt.rainflow.foo", "api.openai.com"}, hosts)
		})

		t.Run("400 model_not_found", func(t *testing.T) {
			var hosts []string
			upstream := &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					hosts = append(hosts, req.URL.Host)
					if req.URL.Host == "chatgpt.rainflow.foo" {
						return &http.Response{
							StatusCode: http.StatusBadRequest,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"model_not_found","message":"The model does not exist"}}`)),
						}, nil
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"` + pngB64 + `","output_format":"png"}]}`)),
					}, nil
				},
			}
			exec := &GatewayOpenAIImageBatchItemExecutor{
				Gateway: &OpenAIGatewayService{
					cfg:          &config.Config{},
					httpUpstream: upstream,
					accountRepo:  &rainflowTestAccountRepo{accounts: []Account{rainflow, official}},
				},
			}
			res, err := exec.Execute(t.Context(), &rainflow, OpenAIImageBatchItemRequest{
				BatchID:     "imgbatch_rf_model_not_found",
				GroupID:     &groupID,
				Model:       "gpt-image-2.6-flare",
				Prompt:      "mountain lake",
				AspectRatio: "1:1",
			}, func() error { return nil })
			require.NoError(t, err)
			require.NotNil(t, res)
			require.Equal(t, []string{"chatgpt.rainflow.foo", "api.openai.com"}, hosts)
		})

		t.Run("ambiguous mid-request EOF does not replay", func(t *testing.T) {
			var calls int
			upstream := &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					calls++
					return nil, io.ErrUnexpectedEOF
				},
			}
			exec := &GatewayOpenAIImageBatchItemExecutor{
				Gateway: &OpenAIGatewayService{
					cfg:          &config.Config{},
					httpUpstream: upstream,
					accountRepo:  &rainflowTestAccountRepo{accounts: []Account{rainflow, official}},
				},
			}
			_, err := exec.Execute(t.Context(), &rainflow, OpenAIImageBatchItemRequest{
				BatchID:     "imgbatch_rf_eof",
				GroupID:     &groupID,
				Model:       "gpt-image-2.6-flare",
				Prompt:      "mountain lake",
				AspectRatio: "1:1",
			}, func() error { return nil })
			require.Error(t, err)
			require.Equal(t, 1, calls)
		})

		t.Run("third-party relay falls back on 524/empty-502/504 and 400 unsupported size", func(t *testing.T) {
			cases := []struct {
				name        string
				statusCode  int
				contentType string
				body        string
				aspectRatio string
			}{
				{
					name:        "cloudflare 524",
					statusCode:  524,
					contentType: "text/html",
					body:        "<html><title>524: A timeout occurred</title></html>",
					aspectRatio: "1:1",
				},
				{
					name:        "empty 502",
					statusCode:  http.StatusBadGateway,
					contentType: "text/plain",
					body:        "",
					aspectRatio: "1:1",
				},
				{
					name:        "504 gateway timeout",
					statusCode:  http.StatusGatewayTimeout,
					contentType: "text/html",
					body:        "<html>504 Gateway Time-out</html>",
					aspectRatio: "1:1",
				},
				{
					name:        "400 unsupported aspect ratio",
					statusCode:  http.StatusBadRequest,
					contentType: "application/json",
					body:        `{"error":{"type":"invalid_request_error","message":"不支持的图片比例"}}`,
					aspectRatio: "3:2",
				},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					var hosts []string
					upstream := &goodPutImageStubUpstream{
						handler: func(req *http.Request) (*http.Response, error) {
							hosts = append(hosts, req.URL.Host)
							if req.URL.Host == "chatgpt.rainflow.foo" {
								return &http.Response{
									StatusCode: tc.statusCode,
									Header:     http.Header{"Content-Type": []string{tc.contentType}},
									Body:       io.NopCloser(strings.NewReader(tc.body)),
								}, nil
							}
							return &http.Response{
								StatusCode: http.StatusOK,
								Header:     http.Header{"Content-Type": []string{"application/json"}},
								Body:       io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"` + pngB64 + `","output_format":"png"}]}`)),
							}, nil
						},
					}
					exec := &GatewayOpenAIImageBatchItemExecutor{
						Gateway: &OpenAIGatewayService{
							cfg:          &config.Config{},
							httpUpstream: upstream,
							accountRepo:  &rainflowTestAccountRepo{accounts: []Account{rainflow, official}},
						},
					}
					res, err := exec.Execute(t.Context(), &rainflow, OpenAIImageBatchItemRequest{
						BatchID:     "imgbatch_rf_" + strings.ReplaceAll(tc.name, " ", "_"),
						GroupID:     &groupID,
						Model:       "gpt-image-2.6-flare",
						Prompt:      "a serene coastal cliff",
						AspectRatio: tc.aspectRatio,
					}, func() error { return nil })
					require.NoError(t, err)
					require.NotNil(t, res)
					require.Equal(t, []string{"chatgpt.rainflow.foo", "api.openai.com"}, hosts)
				})
			}
		})

		t.Run("does not failover on 400 content policy or official api.openai.com 524/empty-502", func(t *testing.T) {
			sub := Account{
				ID:          249,
				Name:        "sub-249",
				Platform:    PlatformOpenAI,
				Type:        AccountTypeAPIKey,
				Status:      StatusActive,
				Schedulable: true,
				Priority:    5,
				Concurrency: 5,
				Credentials: map[string]any{
					"api_key":       "sk-sub-249",
					"base_url":      "https://sub249.internal.example/v1",
					"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6-flare"},
				},
			}
			for _, tc := range []struct {
				name       string
				start      Account
				statusCode int
				body       string
			}{
				{
					name:       "rainflow 400 safety policy",
					start:      rainflow,
					statusCode: http.StatusBadRequest,
					body:       `{"error":{"code":"content_policy_violation","message":"Your request was rejected as a result of our safety system"}}`,
				},
				{
					name:       "rainflow 400 mixed Chinese content_filter with size text never replays",
					start:      rainflow,
					statusCode: http.StatusBadRequest,
					body:       `{"error":{"code":"content_filter","message":"内容审核拒绝：不支持的图片比例"}}`,
				},
				{
					name:       "rainflow 502 with embedded result marker never replays",
					start:      rainflow,
					statusCode: http.StatusBadGateway,
					body:       `{"data":[{"b64_json":"abc"}],"error":{"message":"proxy closed"}}`,
				},
				{
					name:       "official 524 never replays",
					start:      official,
					statusCode: 524,
					body:       "<html>524 timeout</html>",
				},
				{
					name:       "official empty 502 never replays",
					start:      official,
					statusCode: http.StatusBadGateway,
					body:       "",
				},
				{
					name:       "official HTML Error 502 never replays",
					start:      official,
					statusCode: http.StatusBadGateway,
					body:       "<html><title>Error 502</title></html>",
				},
				{
					name:       "official JSON Bad Gateway 502 never replays",
					start:      official,
					statusCode: http.StatusBadGateway,
					body:       `{"error":{"message":"Bad Gateway from upstream"}}`,
				},
				{
					name:       "official truncated oversized 502 never replays",
					start:      official,
					statusCode: http.StatusBadGateway,
					body:       strings.Repeat("x", 3*1024*1024),
				},
				{
					name:       "rainflow truncated oversized 502 never replays",
					start:      rainflow,
					statusCode: http.StatusBadGateway,
					body:       strings.Repeat("y", 3*1024*1024),
				},
				{
					name:       "R3-01 official truncated oversized 429 never replays",
					start:      official,
					statusCode: http.StatusTooManyRequests,
					body:       strings.Repeat("r", 3*1024*1024),
				},
				{
					name: "R3-02 rainflow 502 with result marker and custom_error_codes never replays",
					start: Account{
						ID:          251,
						Name:        "rainflow-custom-err",
						Platform:    PlatformOpenAI,
						Type:        AccountTypeAPIKey,
						Status:      StatusActive,
						Schedulable: true,
						Priority:    1,
						Extra: map[string]any{
							"custom_error_codes_enabled": true,
							"custom_error_codes":         []any{429},
						},
						Credentials: rainflow.Credentials,
					},
					statusCode: http.StatusBadGateway,
					body:       `{"data":[{"b64_json":"aW1hZ2U="}]}`,
				},
				{
					name:       "R3-03 top-level content_filter with unsupported image size never replays",
					start:      rainflow,
					statusCode: http.StatusBadRequest,
					body:       `{"code":"content_filter","message":"unsupported image size"}`,
				},
				{
					name:       "R3-03 Chinese policy refusal with param=size never replays",
					start:      rainflow,
					statusCode: http.StatusBadRequest,
					body:       `{"error":{"type":"invalid_request_error","param":"size","message":"内容政策拒绝：不支持此尺寸"}}`,
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var calls int
					upstream := &goodPutImageStubUpstream{
						handler: func(req *http.Request) (*http.Response, error) {
							calls++
							return &http.Response{
								StatusCode: tc.statusCode,
								Header:     http.Header{"Content-Type": []string{"application/json"}},
								Body:       io.NopCloser(strings.NewReader(tc.body)),
							}, nil
						},
					}
					exec := &GatewayOpenAIImageBatchItemExecutor{
						Gateway: &OpenAIGatewayService{
							cfg:          &config.Config{},
							httpUpstream: upstream,
							accountRepo:  &rainflowTestAccountRepo{accounts: []Account{rainflow, official, sub}},
						},
					}
					_, err := exec.Execute(t.Context(), &tc.start, OpenAIImageBatchItemRequest{
						BatchID:     "imgbatch_no_replay",
						GroupID:     &groupID,
						Model:       "gpt-image-2.6-flare",
						Prompt:      "a serene coastal cliff",
						AspectRatio: "1:1",
					}, func() error { return nil })
					require.Error(t, err)
					require.Equal(t, 1, calls)
				})
			}
			// A remapped passthrough 502 (where the real upstream status was not a
			// gateway error) or an incomplete response must never trigger failover.
			require.False(t, isOpenAIImageAccountFailoverEligible(&rainflow, &OpenAIImagesUpstreamError{
				StatusCode:               http.StatusBadGateway,
				RawUpstreamStatusCode:    http.StatusBadRequest,
				UpstreamResponseComplete: true,
				FromPassthroughRule:      true,
			}, http.StatusBadGateway, []byte(`{"error":{"message":"remapped"}}`)))
			require.False(t, isOpenAIImageAccountFailoverEligible(&rainflow, &OpenAIImagesUpstreamError{
				StatusCode:               http.StatusBadGateway,
				RawUpstreamStatusCode:    http.StatusBadGateway,
				UpstreamResponseComplete: false,
			}, http.StatusBadGateway, []byte("truncated")))
		})
	})

	t.Run("initial batch selection excludes paid_fallback and prefers explicit mapped apikey over unmapped oauth at same priority", func(t *testing.T) {
		oauthSamePriority := Account{
			ID:          55, // Smaller ID than #251, same priority 1, no explicit mapping.
			Name:        "oauth-sub",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeOAuth,
			Status:      StatusActive,
			Schedulable: true,
			Priority:    1,
			Credentials: map[string]any{"access_token": "tok"},
		}
		paidReserve := Account{
			ID:          67,
			Name:        "ovooo",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Priority:    0,
			Extra:       map[string]any{PaidFallbackExtraKey: true},
			Credentials: map[string]any{
				"api_key":       "sk-ovooo",
				"base_url":      "https://ovooo.example/v1",
				"model_mapping": map[string]any{"gpt-image-2.6-flare": "gpt-image-2.6-flare"},
			},
		}
		provider := NewOpenAIImagesBatchProvider(newFakeOpenAIImageBatchStore(), &GatewayOpenAIImageBatchItemExecutor{}, testOpenAIImageBatchObjectPrefix)
		groupID := int64(6)
		public := &BatchImagePublicService{
			AccountRepo:      &rainflowTestAccountRepo{accounts: []Account{paidReserve, oauthSamePriority, official, rainflow}},
			ProviderRegistry: NewBatchImageProviderRegistry(provider),
		}
		_, selected, err := public.selectProviderAndAccountForRequest(t.Context(), BatchImageOwner{GroupID: &groupID}, BatchImageSubmitRequest{Model: "gpt-image-2.6-flare"})
		require.NoError(t, err)
		require.NotNil(t, selected)
		require.Equal(t, int64(251), selected.ID)
	})
}

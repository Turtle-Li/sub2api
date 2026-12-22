//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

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

func (r *rainflowTestAccountRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, _ int64, _ string) ([]Account, error) {
	return append([]Account(nil), r.accounts...), nil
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
}

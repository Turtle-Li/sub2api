//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type goodPutImageStubUpstream struct {
	handler func(req *http.Request) (*http.Response, error)
}

func (u *goodPutImageStubUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return u.handler(req)
}

func (u *goodPutImageStubUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.handler(req)
}

func goodPutTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 16, G: 185, B: 129, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func goodPutWanImageCatalogJSON(price string) string {
	return `{"models":[{"public_model":"wan/wan2.7-image","price":{"mode":"meter","currency":"CNY","per_image":"` + price + `","tiers":[],"windows":[],"meter_prices":[{"meter":"images","unit":"image","price_per_unit":"` + price + `"}]}}]}`
}

func newGoodPutWanImageAccount(id int64, priority int) Account {
	return Account{
		ID:          id,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Priority:    priority,
		Concurrency: 10,
		Credentials: map[string]any{
			"api_key":  "gp-secret-key",
			"base_url": goodPutVideoOrigin,
			"model_mapping": map[string]any{
				GoodPutH3Model:       GoodPutH3Model,
				GoodPutWanVideoModel: GoodPutWanVideoModel,
				GoodPutWanImageModel: GoodPutWanImageUpstreamModel,
			},
		},
	}
}

func newVSOWanImageAccount(id int64, priority int) Account {
	return Account{
		ID:          id,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Priority:    priority,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":  "vso-secret-key",
			"base_url": "https://ws-3ipzcy7jwbrwb5y8.cn-beijing.maas.aliyuncs.com/api/v1",
			"model_mapping": map[string]any{
				"wan2.7-image":     "wan2.7-image",
				"wan2.7-image-pro": "wan2.7-image-pro",
			},
		},
	}
}

func TestGoodPutWanImageCatalogPriceParser(t *testing.T) {
	t.Run("accepts 50% off CNY per-image price", func(t *testing.T) {
		rat, ok := goodPutWanImageCatalogPrice(strings.NewReader(goodPutWanImageCatalogJSON("0.100000")))
		require.True(t, ok)
		require.Equal(t, "1/10", rat.RatString())
	})

	t.Run("rejects mismatched meter price or non-CNY", func(t *testing.T) {
		_, ok := goodPutWanImageCatalogPrice(strings.NewReader(`{"models":[{"public_model":"wan/wan2.7-image","price":{"mode":"meter","currency":"USD","per_image":"0.10","tiers":[],"windows":[],"meter_prices":[{"meter":"images","unit":"image","price_per_unit":"0.10"}]}}]}`))
		require.False(t, ok)
		_, ok = goodPutWanImageCatalogPrice(strings.NewReader(`{"models":[{"public_model":"wan/wan2.7-image","price":{"mode":"meter","currency":"CNY","per_image":"0.10","tiers":[],"windows":[],"meter_prices":[{"meter":"images","unit":"image","price_per_unit":"0.20"}]}}]}`))
		require.False(t, ok)
	})
}

func TestGoodPutVideoAccountCoexistenceWithWanImage(t *testing.T) {
	mixed := newGoodPutWanImageAccount(256, 1)
	require.True(t, mixed.supportsGoodPutVideo())
	require.True(t, isGoodPutWanImageAccount(&mixed, GoodPutWanImageModel))
	require.False(t, isGoodPutWanImageAccount(&mixed, "wan2.7-image-pro"))

	imageOnly := Account{
		ID:       257,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":       "gp-key",
			"base_url":      goodPutVideoOrigin,
			"model_mapping": map[string]any{GoodPutWanImageModel: GoodPutWanImageUpstreamModel},
		},
	}
	require.False(t, imageOnly.supportsGoodPutVideo())
	require.True(t, isGoodPutWanImageAccount(&imageOnly, GoodPutWanImageModel))

	badMapping := Account{
		ID:       258,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":       "gp-key",
			"base_url":      goodPutVideoOrigin,
			"model_mapping": map[string]any{GoodPutH3Model: GoodPutH3Model, "gpt-image-2": "gpt-image-2"},
		},
	}
	require.False(t, badMapping.supportsGoodPutVideo())
}

func TestOrderWanImageAccountsPricingAndReferenceRouting(t *testing.T) {
	vso := newVSOWanImageAccount(252, 1)
	gp := newGoodPutWanImageAccount(256, 1)

	makeProvider := func(priceBody string, status int) *OpenAIImagesBatchProvider {
		gw := &OpenAIGatewayService{
			cfg:                &config.Config{},
			concurrencyService: NewConcurrencyService(&museSlotCache{}),
			httpUpstream: &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					require.Equal(t, goodPutVideoCatalogURL, req.URL.String())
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

	t.Run("prefers GoodPut over VSO for text-only wan2.7-image when GoodPut is 50% off (0.10 <= 0.19)", func(t *testing.T) {
		p := makeProvider(goodPutWanImageCatalogJSON("0.10"), http.StatusOK)
		ordered := orderWanImageAccounts(context.Background(), p, []Account{vso, gp}, GoodPutWanImageModel, false)
		require.Len(t, ordered, 2)
		require.Equal(t, int64(256), ordered[0].ID)
		require.Equal(t, int64(252), ordered[1].ID)
	})

	t.Run("prefers VSO first and keeps GoodPut as fallback when GoodPut returns to official 0.20", func(t *testing.T) {
		p := makeProvider(goodPutWanImageCatalogJSON("0.20"), http.StatusOK)
		ordered := orderWanImageAccounts(context.Background(), p, []Account{vso, gp}, GoodPutWanImageModel, false)
		require.Len(t, ordered, 2)
		require.Equal(t, int64(252), ordered[0].ID)
		require.Equal(t, int64(256), ordered[1].ID)
	})

	t.Run("skips GoodPut when GoodPut exceeds 0.20 or catalog fails", func(t *testing.T) {
		pHigh := makeProvider(goodPutWanImageCatalogJSON("0.25"), http.StatusOK)
		orderedHigh := orderWanImageAccounts(context.Background(), pHigh, []Account{vso, gp}, GoodPutWanImageModel, false)
		require.Len(t, orderedHigh, 1)
		require.Equal(t, int64(252), orderedHigh[0].ID)

		pErr := makeProvider("service unavailable", http.StatusServiceUnavailable)
		orderedErr := orderWanImageAccounts(context.Background(), pErr, []Account{vso, gp}, GoodPutWanImageModel, false)
		require.Len(t, orderedErr, 1)
		require.Equal(t, int64(252), orderedErr[0].ID)
	})

	t.Run("always bypasses GoodPut and routes to VSO when reference images are present", func(t *testing.T) {
		p := makeProvider(goodPutWanImageCatalogJSON("0.10"), http.StatusOK)
		ordered := orderWanImageAccounts(context.Background(), p, []Account{vso, gp}, GoodPutWanImageModel, true)
		require.Len(t, ordered, 1)
		require.Equal(t, int64(252), ordered[0].ID)
	})
}

func TestGoodPutWanImageExecuteAndSafety(t *testing.T) {
	pngBytes := goodPutTestPNG(t)
	gp := newGoodPutWanImageAccount(256, 1)

	t.Run("executes synchronous POST and downloads URL without leaking Authorization header", func(t *testing.T) {
		var seenBody map[string]any
		var cdnAuthHeader string
		gw := &OpenAIGatewayService{
			cfg:                &config.Config{},
			concurrencyService: NewConcurrencyService(&museSlotCache{}),
			httpUpstream: &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					switch req.URL.String() {
					case goodPutVideoCatalogURL:
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       io.NopCloser(strings.NewReader(goodPutWanImageCatalogJSON("0.10"))),
							Header:     make(http.Header),
						}, nil
					case goodPutVideoOrigin + "/v1/images/generations":
						require.Equal(t, "Bearer gp-secret-key", req.Header.Get("Authorization"))
						raw, err := io.ReadAll(req.Body)
						require.NoError(t, err)
						require.NoError(t, json.Unmarshal(raw, &seenBody))
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       io.NopCloser(strings.NewReader(`{"data":[{"url":"https://cdn.example.com/out.png"}]}`)),
							Header:     make(http.Header),
						}, nil
					case "https://cdn.example.com/out.png":
						cdnAuthHeader = req.Header.Get("Authorization")
						return &http.Response{
							StatusCode: http.StatusOK,
							Body:       io.NopCloser(bytes.NewReader(pngBytes)),
							Header:     make(http.Header),
						}, nil
					default:
						t.Fatalf("unexpected url: %s", req.URL.String())
						return nil, nil
					}
				},
			},
		}
		p := newBridgeImagesProvider(&config.Config{}, newFakeOpenAIImageBatchStore(), gw, BatchImageProviderWan)
		e := p.executor.(*bridgeImageExecutor)
		beforeCalled := false
		res, err := e.Execute(context.Background(), &gp, OpenAIImageBatchItemRequest{
			Model:       GoodPutWanImageModel,
			Prompt:      "水彩风格的西湖春景",
			ImageSize:   "2K",
			AspectRatio: "16:9",
		}, func() error {
			beforeCalled = true
			return nil
		})
		require.NoError(t, err)
		require.True(t, beforeCalled)
		require.Equal(t, GoodPutWanImageUpstreamModel, seenBody["model"])
		require.Equal(t, "2048*1152", seenBody["size"])
		require.Equal(t, float64(1), seenBody["n"])
		require.Empty(t, cdnAuthHeader)
		require.Equal(t, "image/png", res.MimeType)
		decoded, err := base64.StdEncoding.DecodeString(res.Base64Data)
		require.NoError(t, err)
		require.Equal(t, pngBytes, decoded)
	})

	t.Run("supports inline b64_json response directly", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString(pngBytes)
		gw := &OpenAIGatewayService{
			cfg:                &config.Config{},
			concurrencyService: NewConcurrencyService(&museSlotCache{}),
			httpUpstream: &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					if req.URL.String() == goodPutVideoCatalogURL {
						return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(goodPutWanImageCatalogJSON("0.10"))), Header: make(http.Header)}, nil
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"` + encoded + `"}]}`)), Header: make(http.Header)}, nil
				},
			},
		}
		p := newBridgeImagesProvider(&config.Config{}, newFakeOpenAIImageBatchStore(), gw, BatchImageProviderWan)
		e := p.executor.(*bridgeImageExecutor)
		res, err := e.Execute(context.Background(), &gp, OpenAIImageBatchItemRequest{
			Model:       GoodPutWanImageModel,
			Prompt:      "cat",
			ImageSize:   "1K",
			AspectRatio: "1:1",
		}, nil)
		require.NoError(t, err)
		require.Equal(t, "image/png", res.MimeType)
	})

	t.Run("blocks before POST when price exceeds ceiling and refuses Resume replay", func(t *testing.T) {
		postSent := false
		gw := &OpenAIGatewayService{
			cfg:                &config.Config{},
			concurrencyService: NewConcurrencyService(&museSlotCache{}),
			httpUpstream: &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					if req.URL.String() == goodPutVideoCatalogURL {
						return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(goodPutWanImageCatalogJSON("0.25"))), Header: make(http.Header)}, nil
					}
					postSent = true
					return nil, errors.New("should not post")
				},
			},
		}
		p := newBridgeImagesProvider(&config.Config{}, newFakeOpenAIImageBatchStore(), gw, BatchImageProviderWan)
		e := p.executor.(*bridgeImageExecutor)
		beforeCalled := false
		_, err := e.Execute(context.Background(), &gp, OpenAIImageBatchItemRequest{
			Model:       GoodPutWanImageModel,
			Prompt:      "cat",
			ImageSize:   "1K",
			AspectRatio: "1:1",
		}, func() error {
			beforeCalled = true
			return nil
		})
		require.Error(t, err)
		require.False(t, beforeCalled)
		require.False(t, postSent)

		_, resumeErr := e.Resume(context.Background(), &gp, OpenAIImageBatchItemRequest{Model: GoodPutWanImageModel})
		require.Error(t, resumeErr)
		require.Contains(t, resumeErr.Error(), "replay forbidden")
	})

	t.Run("maps 429/503 to retryable temporary rejection", func(t *testing.T) {
		gw := &OpenAIGatewayService{
			cfg:                &config.Config{},
			concurrencyService: NewConcurrencyService(&museSlotCache{}),
			httpUpstream: &goodPutImageStubUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					if req.URL.String() == goodPutVideoCatalogURL {
						return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(goodPutWanImageCatalogJSON("0.10"))), Header: make(http.Header)}, nil
					}
					h := make(http.Header)
					h.Set("Retry-After", "7")
					return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"rate limit"}}`)), Header: h}, nil
				},
			},
		}
		p := newBridgeImagesProvider(&config.Config{}, newFakeOpenAIImageBatchStore(), gw, BatchImageProviderWan)
		e := p.executor.(*bridgeImageExecutor)
		_, err := e.Execute(context.Background(), &gp, OpenAIImageBatchItemRequest{
			Model:       GoodPutWanImageModel,
			Prompt:      "cat",
			ImageSize:   "1K",
			AspectRatio: "1:1",
		}, nil)
		var temp *batchImageTemporarySubmitRejection
		require.ErrorAs(t, err, &temp)
		require.Equal(t, int64(7), int64(temp.retryAfter.Seconds()))
	})
}

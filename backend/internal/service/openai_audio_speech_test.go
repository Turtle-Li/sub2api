package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCountQwenTTSBillableChars(t *testing.T) {
	// 2 Han chars (4) + 5 ASCII chars (5) + 1 exclamation (1) = 10
	require.Equal(t, 10, CountQwenTTSBillableChars("你好Hello!"))
	// SSML tags are excluded from billing; only spoken content counts.
	require.Equal(t, 4, CountQwenTTSBillableChars(`<speak><break time="500ms"/>你好</speak>`))
	require.Equal(t, 200, CountQwenTTSBillableChars(strings.Repeat("中", 100)))
}

func TestDashScopeTTSDetectionAndTranslation(t *testing.T) {
	acc := &Account{
		ID:       265,
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"base_url": "https://maas.qianwenaiapi.com/compatible-mode/v1",
			"api_key":  "sk-test",
		},
	}
	require.True(t, IsDashScopeTTSAccount(acc, "qwen-audio-3.1-tts-plus"))
	require.True(t, IsDashScopeTTSAccount(acc, "qwen3-tts-flash"))
	require.False(t, IsDashScopeTTSAccount(acc, "qwen-audio-3.1-realtime-plus"))
	require.False(t, IsDashScopeTTSAccount(acc, "gpt-4o-mini-tts"))

	targetURL, err := BuildDashScopeTTSURL("https://maas.qianwenaiapi.com/compatible-mode/v1")
	require.NoError(t, err)
	require.Equal(t, "https://maas.qianwenaiapi.com/api/v1/services/aigc/multimodal-generation/generation", targetURL)

	audio31URL, err := BuildDashScopeTTSURLForModel("https://maas.qianwenaiapi.com/compatible-mode/v1", "qwen-audio-3.1-tts-plus")
	require.NoError(t, err)
	require.Equal(t, "https://maas.qianwenaiapi.com/api/v1/services/audio/tts/SpeechSynthesizer", audio31URL)

	legacyURL, err := BuildDashScopeTTSURLForModel("https://maas.qianwenaiapi.com/compatible-mode/v1", "qwen3-tts-flash")
	require.NoError(t, err)
	require.Equal(t, "https://maas.qianwenaiapi.com/api/v1/services/aigc/multimodal-generation/generation", legacyURL)

	// OpenAI voice alias maps to safe Qwen preset; custom voice_id passes through verbatim.
	require.Equal(t, "Cherry", NormalizeQwenTTSVoice("alloy"))
	require.Equal(t, "Cherry", NormalizeQwenTTSVoice(""))
	require.Equal(t, "qwen-tts-vc-myvoice-20261208", NormalizeQwenTTSVoice("qwen-tts-vc-myvoice-20261208"))
	require.Equal(t, "longanhuan_v3.1", NormalizeQwenTTSVoiceForModel("alloy", "qwen-audio-3.1-tts-plus"))
	require.Equal(t, "longanhuan_v3.1", NormalizeQwenTTSVoiceForModel("Cherry", "qwen-audio-3.1-tts-plus"))
	require.Equal(t, "xunanchuan_v3.1", NormalizeQwenTTSVoiceForModel("Ethan", "qwen-audio-3.1-tts-plus"))
	require.Equal(t, "longanlingxin_v3.1", NormalizeQwenTTSVoiceForModel("Serena", "qwen-audio-3.1-tts-plus"))
	require.Equal(t, "longanfengyue_v3.1", NormalizeQwenTTSVoiceForModel("Chelsie", "qwen-audio-3.1-tts-plus"))
	require.Equal(t, "qwen-audio-3.1-tts-plus-u1-abc", NormalizeQwenTTSVoiceForModel("qwen-audio-3.1-tts-plus-u1-abc", "qwen-audio-3.1-tts-plus"))

	// Qwen-Audio 3.1 (SpeechSynthesizer): format/sample_rate/instruction belong under input.
	raw := []byte(`{"model":"qwen-audio-3.1-tts-plus","text":"欢迎体验","voice":"qwen-audio-3.1-tts-plus-custom-1","instructions":"温柔自然","response_format":"mp3","sample_rate":24000,"speed":1.1}`)
	translated, text, format, err := TranslateOpenAISpeechToDashScopeTTS(raw, "qwen-audio-3.1-tts-plus")
	require.NoError(t, err)
	require.Equal(t, "欢迎体验", text)
	require.Equal(t, "mp3", format)

	var parsed map[string]any
	require.NoError(t, json.Unmarshal(translated, &parsed))
	require.Equal(t, "qwen-audio-3.1-tts-plus", parsed["model"])
	input, ok := parsed["input"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "欢迎体验", input["text"])
	require.Equal(t, "qwen-audio-3.1-tts-plus-custom-1", input["voice"])
	require.Equal(t, "温柔自然", input["instruction"])
	require.Equal(t, "mp3", input["format"])
	require.InDelta(t, 24000.0, input["sample_rate"], 1e-9)
	params, ok := parsed["parameters"].(map[string]any)
	require.True(t, ok)
	speechRate, ok := params["speech_rate"].(float64)
	require.True(t, ok)
	require.InDelta(t, 1.1, speechRate, 1e-9)

	// Legacy Qwen3-TTS keeps multimodal-generation payload schema.
	legacyTranslated, _, _, err := TranslateOpenAISpeechToDashScopeTTS([]byte(`{"model":"qwen3-tts-flash","text":"旧版测试","voice":"alloy","instructions":"平稳","response_format":"wav"}`), "qwen3-tts-flash")
	require.NoError(t, err)
	var legacyParsed map[string]any
	require.NoError(t, json.Unmarshal(legacyTranslated, &legacyParsed))
	legacyIn, ok := legacyParsed["input"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "Cherry", legacyIn["voice"])
	require.Equal(t, "平稳", legacyIn["instructions"])
	legacyParams, ok := legacyParsed["parameters"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "wav", legacyParams["format"])
}

type staticAudioUpstream struct {
	handler func(req *http.Request) (*http.Response, error)
}

func (u staticAudioUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return u.handler(req)
}

func (u staticAudioUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.handler(req)
}

func TestForwardOpenAIAudioSpeech_DashScopeBase64AndURL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fakeWAV := []byte("RIFF\x24\x00\x00\x00WAVEfmt ")

	t.Run("dashscope base64 payload with upstream characters usage", func(t *testing.T) {
		var capturedURL string
		var capturedBody []byte
		svc := &OpenAIGatewayService{
			cfg: &config.Config{},
			httpUpstream: staticAudioUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					capturedURL = req.URL.String()
					capturedBody, _ = io.ReadAll(req.Body)
					payload := map[string]any{
						"request_id": "ds-req-123",
						"output": map[string]any{
							"audio": map[string]any{
								"data": base64.StdEncoding.EncodeToString(fakeWAV),
							},
						},
						"usage": map[string]any{"characters": 20},
					}
					b, _ := json.Marshal(payload)
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(string(b))),
					}, nil
				},
			},
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
		acc := &Account{
			ID:       265,
			Platform: PlatformOpenAI,
			Type:     AccountTypeAPIKey,
			Credentials: map[string]any{
				"base_url":      "https://maas.qianwenaiapi.com/compatible-mode/v1",
				"api_key":       "sk-qwen-test",
				"model_mapping": map[string]any{"qwen-audio-3.1-tts-plus": "qwen-audio-3.1-tts-plus"},
			},
		}
		res, err := svc.ForwardOpenAIAudioSpeech(context.Background(), c, acc, []byte(`{"model":"qwen-audio-3.1-tts-plus","input":"测试音频","voice":"alloy","response_format":"wav"}`), "")
		require.NoError(t, err)
		require.Equal(t, "https://maas.qianwenaiapi.com/api/v1/services/audio/tts/SpeechSynthesizer", capturedURL)
		require.Contains(t, string(capturedBody), `"voice":"longanhuan_v3.1"`)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "audio/wav", rec.Header().Get("Content-Type"))
		require.Equal(t, fakeWAV, rec.Body.Bytes())
		require.NotNil(t, res.AudioUsage)
		require.Equal(t, "tts", res.AudioUsage.Mode)
		require.InDelta(t, 20.0/1e6, res.AudioUsage.DurationOrUnits, 1e-12)
	})

	t.Run("dashscope output.audio.url download and fallback char count", func(t *testing.T) {
		var requestURLs []string
		downloadURL := "https://dashscope-result-bj.oss-cn-beijing.aliyuncs.com/tts/sample.wav"
		svc := &OpenAIGatewayService{
			cfg: &config.Config{},
			httpUpstream: staticAudioUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					requestURLs = append(requestURLs, req.Method+" "+req.URL.String())
					if req.Method == http.MethodPost {
						payload := map[string]any{
							"request_id": "ds-url-456",
							"output": map[string]any{
								"audio": map[string]any{
									"url": downloadURL,
								},
							},
						}
						b, _ := json.Marshal(payload)
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(string(b))),
						}, nil
					}
					require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()), "audio artifact download must disable redirects")
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"audio/wav"}},
						Body:       io.NopCloser(strings.NewReader(string(fakeWAV))),
					}, nil
				},
			},
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
		acc := &Account{
			ID:       265,
			Platform: PlatformOpenAI,
			Type:     AccountTypeAPIKey,
			Credentials: map[string]any{
				"base_url": "https://maas.qianwenaiapi.com/compatible-mode/v1",
				"api_key":  "sk-qwen-test",
			},
		}
		// 2 Han chars = 4 billable chars
		res, err := svc.ForwardOpenAIAudioSpeech(context.Background(), c, acc, []byte(`{"model":"qwen-audio-3.1-tts-plus","input":"你好"}`), "")
		require.NoError(t, err)
		require.Equal(t, []string{
			"POST https://maas.qianwenaiapi.com/api/v1/services/audio/tts/SpeechSynthesizer",
			"GET " + downloadURL,
		}, requestURLs)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "audio/wav", rec.Header().Get("Content-Type"))
		require.Equal(t, fakeWAV, rec.Body.Bytes())
		require.NotNil(t, res.AudioUsage)
		require.InDelta(t, 4.0/1e6, res.AudioUsage.DurationOrUnits, 1e-12)
	})

	t.Run("dashscope output.audio.url rejects private host under allowlist policy", func(t *testing.T) {
		downloadCalled := false
		svc := &OpenAIGatewayService{
			cfg: &config.Config{
				Security: config.SecurityConfig{
					URLAllowlist: config.URLAllowlistConfig{
						Enabled:       true,
						UpstreamHosts: []string{"maas.qianwenaiapi.com"},
					},
				},
			},
			httpUpstream: staticAudioUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					if req.Method == http.MethodGet {
						downloadCalled = true
					}
					payload := map[string]any{
						"output": map[string]any{
							"audio": map[string]any{
								"url": "http://127.0.0.1:8080/internal-secret.wav",
							},
						},
					}
					b, _ := json.Marshal(payload)
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(string(b))),
					}, nil
				},
			},
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
		acc := &Account{
			ID:       265,
			Platform: PlatformOpenAI,
			Type:     AccountTypeAPIKey,
			Credentials: map[string]any{
				"base_url": "https://maas.qianwenaiapi.com/compatible-mode/v1",
				"api_key":  "sk-qwen-test",
			},
		}
		_, err := svc.ForwardOpenAIAudioSpeech(context.Background(), c, acc, []byte(`{"model":"qwen-audio-3.1-tts-plus","input":"你好"}`), "")
		require.Error(t, err)
		require.Contains(t, err.Error(), "blocked by policy")
		require.False(t, downloadCalled)
		require.Equal(t, http.StatusBadGateway, rec.Code)
	})

	t.Run("standard openai passthrough with text alias and model mapping", func(t *testing.T) {
		var capturedURL string
		var capturedBody []byte
		svc := &OpenAIGatewayService{
			cfg: &config.Config{},
			httpUpstream: staticAudioUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					capturedURL = req.URL.String()
					capturedBody, _ = io.ReadAll(req.Body)
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"audio/mpeg"}, "x-request-id": []string{"req-oa-1"}},
						Body:       io.NopCloser(strings.NewReader("ID3fake-mp3-bytes")),
					}, nil
				},
			},
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/tts", nil)
		acc := &Account{
			ID:       301,
			Platform: PlatformOpenAI,
			Type:     AccountTypeAPIKey,
			Credentials: map[string]any{
				"base_url":      "https://api.example.com/v1",
				"api_key":       "sk-oa-test",
				"model_mapping": map[string]any{"tts-alias": "gpt-4o-mini-tts"},
			},
		}
		res, err := svc.ForwardOpenAIAudioSpeech(context.Background(), c, acc, []byte(`{"model":"tts-alias","text":"hello world","voice":"nova"}`), "")
		require.NoError(t, err)
		require.Equal(t, "https://api.example.com/v1/audio/speech", capturedURL)
		require.Contains(t, string(capturedBody), `"model":"gpt-4o-mini-tts"`)
		require.Contains(t, string(capturedBody), `"input":"hello world"`)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "audio/mpeg", rec.Header().Get("Content-Type"))
		require.Equal(t, "ID3fake-mp3-bytes", rec.Body.String())
		require.NotNil(t, res.AudioUsage)
		require.InDelta(t, 11.0/1e6, res.AudioUsage.DurationOrUnits, 1e-12)
	})
}

func TestQwenTTSPricingCNYPerMillionChars(t *testing.T) {
	bs := NewBillingService(&config.Config{}, &PricingService{})
	bs.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingSettlementCurrencyCNY, USDToCNYRate: 7})
	price200 := 200.0
	card := &ChannelModelPricing{
		Platform:        PlatformOpenAI,
		Models:          []string{"qwen-audio-3.1-tts-plus"},
		BillingMode:     BillingModePerRequest,
		Currency:        PricingCurrencyCNY,
		PerRequestPrice: &price200,
	}
	resolver := NewModelPricingResolver(nil, bs)

	for _, plat := range []string{PlatformComposite, PlatformOpenAI} {
		t.Run("platform_"+plat, func(t *testing.T) {
			gid := int64(51)
			grp := &Group{
				ID:               gid,
				Platform:         plat,
				SubscriptionType: SubscriptionTypeStandard,
				RateMultiplier:   1.0,
				ModelPricing:     []ChannelModelPricing{*card},
			}
			key := &APIKey{ID: 1, GroupID: &gid, Group: grp, User: &User{ID: 100}}
			// 10,000 chars = 0.01 million chars -> must debit exactly 2.00 wallet points (¥2.00 / 万字符)
			resolved := resolver.Resolve(context.Background(), PricingInput{
				Model:   "qwen-audio-3.1-tts-plus",
				GroupID: &gid,
				Group:   grp,
			})
			require.NotNil(t, resolved)
			require.Equal(t, BillingModePerRequest, resolved.Mode)
			require.True(t, resolved.authoredInCNY)

			cost, err := bs.CalculateCostUnified(CostInput{
				Ctx:            context.Background(),
				Model:          "qwen-audio-3.1-tts-plus",
				GroupID:        &gid,
				Group:          grp,
				UsageUnits:     0.01,
				SizeTier:       "tts",
				RateMultiplier: 1.0,
				Resolver:       resolver,
				Resolved:       resolved,
			})
			require.NoError(t, err)
			finalizeUsageCurrency(cost, key, false)
			require.InDelta(t, 2.0, cost.ActualCost, 1e-9)
			require.InDelta(t, 2.0, cost.TotalCost, 1e-9)

			// Inflight reservation must reserve the same CNY wallet amount on both composite and openai groups.
			estDeps := inflightEstimateDeps{
				cfg:      &config.Config{RunMode: config.RunModeStandard},
				billing:  bs,
				resolver: resolver,
			}
			reserved, ok := estDeps.estimate(context.Background(), key, InflightEstimateRequest{
				Model:      "qwen-audio-3.1-tts-plus",
				Kind:       InflightEstimateAudio,
				AudioMode:  "tts",
				AudioUnits: 0.01,
			})
			require.True(t, ok)
			require.InDelta(t, 2.0, reserved, 1e-9)
		})
	}
}

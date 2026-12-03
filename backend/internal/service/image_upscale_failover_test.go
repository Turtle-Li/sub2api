//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestImage26AliyunFailoverDelivery(t *testing.T) {
	source := batchImageUpscaleTestPNG(1024, 512)
	final := batchImageUpscaleTestPNG(2048, 1024)
	for _, tc := range []struct {
		name     string
		status   int
		poll     string
		holdSlot bool
	}{
		{"mini_ok", 202, "completed", false}, {"mini_429", 429, "", false}, {"mini_503", 503, "", false}, {"accepted_then_failed", 202, "failed", false}, {"accepted_then_timed_out", 202, "running", false}, {"mini_admission_full", 0, "", true}, {"mini_connection_refused", -1, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var submits, cloud atomic.Int32
			mini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/upscale":
					submits.Add(1)
					imageUpscaleTestWriteJSON(w, tc.status, `{"job":{"id":"mini"}}`)
				case "/v1/jobs/mini":
					fmt.Fprintf(w, `{"job":{"state":%q}}`, tc.poll)
				case "/v1/jobs/mini/result":
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(final)
				default:
					t.Errorf("unexpected Mini path: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(mini.Close)
			if tc.status == -1 {
				mini.Close()
			}
			cfg, s := newBatchImageUpscaleTestService(mini.URL, "batch-image/delivery")
			s.cfg.RetryMax = 1
			s.cfg.MaxQueue = 0
			s.cloudSlots = make(chan struct{}, 1)
			s.cloudUpscale = func(ctx context.Context, b []byte, scale int, _ func() error) (*ImageUpscaleResult, error) {
				cloud.Add(1)
				require.NoError(t, ctx.Err())
				require.Equal(t, 2, scale)
				require.Equal(t, source, b)
				return &ImageUpscaleResult{Data: append([]byte(nil), final...), Width: 2048, Height: 1024, MimeType: "image/png", Scale: 2}, nil
			}
			if tc.holdSlot {
				require.NoError(t, s.acquire(t.Context()))
				defer s.release()
			}
			timed := func() (context.Context, context.CancelFunc) {
				if tc.poll == "running" {
					return context.WithTimeout(t.Context(), 1500*time.Millisecond)
				}
				return context.WithCancel(t.Context())
			}
			ctx, cancel := timed()
			defer cancel()
			job := &BatchImageJob{BatchID: "imgbatch_failover", Model: "gpt-image-2.6-sunburst", Provider: BatchImageProviderOpenAI, ImageSize: "2K"}
			repo := newFakeBatchImageRepository()
			store := newBatchImageUpscaleTestStore()
			provider := &publicBatchImageProvider{name: BatchImageProviderOpenAI, result: string(batchImageUpscaleTestResultLine("one", source))}
			index, err := (&BatchImageResultIndexer{Repo: repo, Config: cfg, Upscaler: s, UpscaleStore: store}).Index(ctx, job, provider, &Account{})
			require.NoError(t, err)
			require.Equal(t, 1, index.SuccessCount)
			require.Zero(t, index.FailCount)
			require.Len(t, store.objects, 1)
			require.Len(t, store.puts, 1)
			require.Equal(t, final, store.objects[store.puts[0]].data)
			require.Equal(t, 1, repo.items[job.BatchID][0].ImageCount)
			ctx2, cancel2 := timed()
			defer cancel2()
			body := fmt.Appendf(nil, `{"data":[{"b64_json":%q}]}`, base64.StdEncoding.EncodeToString(source))
			out, err := (&OpenAIGatewayService{imageUpscaler: s}).upscaleOpenAIImagesResponse(ctx2, nil, &OpenAIImagesRequest{Model: job.Model, Size: "2K", N: 1}, body)
			require.NoError(t, err)
			require.Equal(t, base64.StdEncoding.EncodeToString(final), gjson.GetBytes(out, "data.0.b64_json").String())
			if tc.poll == "completed" {
				require.Zero(t, cloud.Load())
			} else {
				require.EqualValues(t, 2, cloud.Load())
			}
			if tc.status > 0 {
				require.EqualValues(t, 2, submits.Load(), "never replay generation or a Mini POST when failover is armed")
			} else {
				require.Zero(t, submits.Load())
			}
		})
	}
}

func TestImageUpscaleCloudQueueBoundAndCancellation(t *testing.T) {
	_, s := newBatchImageUpscaleTestService("https://unused.invalid", "batch-image/delivery")
	s.cfg.MaxQueue = 0
	require.NoError(t, s.acquire(t.Context()))
	defer s.release()
	s.cloudSlots = make(chan struct{}, 1)
	s.cloudSlots <- struct{}{}
	s.cloudUpscale = func(context.Context, []byte, int, func() error) (*ImageUpscaleResult, error) {
		t.Fatal("saturated fallback must not submit")
		return nil, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, imageUpscaleCloudMaxQueue)
	for range imageUpscaleCloudMaxQueue {
		go func() { finished <- s.acquireCloud(ctx, nil) }()
	}
	require.Eventually(t, func() bool { return s.cloudWaiting.Load() == imageUpscaleCloudMaxQueue }, time.Second, time.Millisecond)
	task := WithAsyncImageTaskStorage(t.Context(), "queue-bound")
	_, err := s.upscaleBase64FromLoader(task, 2, func(context.Context) (string, error) { t.Fatal("must not load overflow source"); return "", nil })
	requireImageUpscaleError(t, err, "ALIYUN_BACKPRESSURE")
	require.True(t, AsyncImageTaskReplayPrevented(task))
	cancel()
	for range imageUpscaleCloudMaxQueue {
		require.ErrorIs(t, <-finished, context.Canceled)
	}
	require.Zero(t, s.cloudWaiting.Load())
	<-s.cloudSlots
	require.NoError(t, s.acquireCloud(t.Context(), nil))
	<-s.cloudSlots
}

func enableTestColabUpscale(s *ImageUpscaleService, upscale func(context.Context, []byte, int, int, int) (*ImageUpscaleResult, error)) {
	s.cfg.ColabEnabled = true
	s.cfg.ColabPreferForBatch = true
	s.cfg.ColabCooldownSeconds = 90
	s.cfg.ColabMaxQueue = 1
	s.colabSlots = make(chan struct{}, 1)
	s.colabUpscale = upscale
	s.failoverSourceSlots = make(chan struct{}, cap(s.slots)+cap(s.colabSlots)+cap(s.cloudSlots))
}

func TestImageUpscaleColabFailoverRoutes(t *testing.T) {
	source := batchImageUpscaleTestPNG(32, 48)
	final := batchImageUpscaleTestPNG(64, 96)
	for _, tc := range []struct {
		name, want              string
		class                   imageUpscaleWorkClass
		holdMini, noPrefer      bool
		miniStatus, colabStatus int
	}{
		{name: "interactive Mini success", want: "mini", miniStatus: 202},
		{name: "interactive Mini fails then Colab", want: "mini,colab", miniStatus: 503},
		{name: "interactive Mini and Colab fail then Aliyun", want: "mini,colab,aliyun", miniStatus: 503, colabStatus: 503},
		{name: "interactive Mini queue full then Colab", want: "colab", holdMini: true},
		{name: "busy batch uses Colab", want: "colab", class: imageUpscaleWorkBatch, holdMini: true},
		{name: "idle batch uses Mini", want: "mini", class: imageUpscaleWorkBatch, miniStatus: 202},
		{name: "batch with preference disabled uses Mini first", want: "mini,colab", class: imageUpscaleWorkBatch, noPrefer: true, miniStatus: 503},
		{name: "invalid input does not reach paid fallback", want: "mini,colab", miniStatus: 503, colabStatus: 415},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var miniCalls, colabCalls, cloudCalls, loads atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/upscale":
					assert.Zero(t, colabCalls.Load(), "Mini must go first")
					miniCalls.Add(1)
					imageUpscaleTestWriteJSON(w, tc.miniStatus, `{"job":{"id":"mini"}}`)
				case "/v1/jobs/mini":
					imageUpscaleTestWriteJSON(w, http.StatusOK, `{"job":{"state":"completed"}}`)
				case "/v1/jobs/mini/result":
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(final)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			_, s := newBatchImageUpscaleTestService(server.URL, "test")
			s.cfg.MaxQueue = 0
			s.cloudSlots = make(chan struct{}, 1)
			s.cloudUpscale = func(ctx context.Context, data []byte, scale int, beforePaid func() error) (*ImageUpscaleResult, error) {
				require.EqualValues(t, 1, colabCalls.Load())
				require.Empty(t, s.colabSlots)
				require.Empty(t, s.slots)
				require.Len(t, s.cloudSlots, 1)
				require.True(t, AsyncImageTaskReplayPrevented(ctx))
				require.Equal(t, source, data)
				require.Nil(t, beforePaid)
				cloudCalls.Add(1)
				return &ImageUpscaleResult{Data: final, Scale: scale}, nil
			}
			enableTestColabUpscale(s, func(ctx context.Context, data []byte, width, height, scale int) (*ImageUpscaleResult, error) {
				colabCalls.Add(1)
				require.Equal(t, source, data)
				require.Equal(t, 32, width)
				require.Equal(t, 48, height)
				require.True(t, AsyncImageTaskReplayPrevented(ctx))
				require.Len(t, s.colabSlots, 1)
				require.Empty(t, s.cloudSlots)
				if !tc.holdMini {
					require.Empty(t, s.slots, "release this request's Mini slot before Colab admission")
				}
				if tc.colabStatus == http.StatusUnsupportedMediaType {
					return nil, imageUpscaleError("COLAB_REJECTED", tc.colabStatus, false, nil)
				}
				if tc.colabStatus != 0 {
					return nil, imageUpscaleError("COLAB_BAD_STATUS", tc.colabStatus, true, nil)
				}
				return &ImageUpscaleResult{Data: final, Scale: scale}, nil
			})
			s.cfg.ColabPreferForBatch = !tc.noPrefer
			if tc.holdMini {
				require.NoError(t, s.acquire(t.Context()))
				defer s.release()
			}
			ctx := WithAsyncImageTaskStorage(t.Context(), "colab-failover")
			loaded := bytes.Clone(source)
			result, err := s.upscaleWithSourceLoader(ctx, 2, true, tc.class, func(context.Context) ([]byte, error) {
				loads.Add(1)
				return loaded, nil
			})
			if tc.colabStatus == http.StatusUnsupportedMediaType {
				requireImageUpscaleError(t, err, "COLAB_REJECTED")
				require.Nil(t, result)
			} else {
				require.NoError(t, err)
				require.Equal(t, final, result.Data)
			}
			var route []string
			for range miniCalls.Load() {
				route = append(route, "mini")
			}
			for range colabCalls.Load() {
				route = append(route, "colab")
			}
			for range cloudCalls.Load() {
				route = append(route, "aliyun")
			}
			require.Equal(t, tc.want, strings.Join(route, ","))
			require.EqualValues(t, 1, loads.Load(), "failover reuses the source rather than reloading or regenerating it")
			require.Equal(t, make([]byte, len(loaded)), loaded)
			require.Empty(t, s.failoverSourceSlots)
			require.Equal(t, tc.colabStatus == 503, s.isColabCircuitOpen())
		})
	}
}

func TestImageUpscaleColabBatch503ReleasesSlotBeforeWaitingForMini(t *testing.T) {
	source := batchImageUpscaleTestPNG(32, 48)
	final := batchImageUpscaleTestPNG(64, 96)
	var miniCalls, colabCalls, loads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/upscale":
			miniCalls.Add(1)
			imageUpscaleTestWriteJSON(w, http.StatusAccepted, `{"job":{"id":"mini"}}`)
		case "/v1/jobs/mini":
			imageUpscaleTestWriteJSON(w, http.StatusOK, `{"job":{"state":"completed"}}`)
		case "/v1/jobs/mini/result":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(final)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	_, s := newBatchImageUpscaleTestService(server.URL, "test")
	s.cfg.JobTimeoutSeconds = 10
	enableTestColabUpscale(s, func(_ context.Context, _ []byte, _, _, _ int) (*ImageUpscaleResult, error) {
		colabCalls.Add(1)
		return nil, imageUpscaleError("COLAB_BAD_STATUS", http.StatusServiceUnavailable, true, nil)
	})
	require.NoError(t, s.acquire(t.Context()))
	held := true
	defer func() {
		if held {
			s.release()
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		result, err := s.upscaleWithSourceLoader(ctx, 2, true, imageUpscaleWorkBatch, func(context.Context) ([]byte, error) {
			loads.Add(1)
			return bytes.Clone(source), nil
		})
		if err == nil {
			assert.Equal(t, final, result.Data)
		}
		done <- err
	}()
	require.Eventually(t, func() bool { return s.waiting.Load() == 1 }, 3*time.Second, time.Millisecond)
	require.Empty(t, s.colabSlots, "do not hold both provider budgets while queued")
	require.Len(t, s.failoverSourceSlots, 1)
	require.True(t, s.isColabCircuitOpen())
	// Another batch cannot enter Colab during cooldown, or jump the Mini queue.
	_, err := s.upscaleWithSourceLoader(ctx, 2, true, imageUpscaleWorkBatch, func(context.Context) ([]byte, error) {
		t.Fatal("both paths unavailable: must not load another source")
		return nil, nil
	})
	requireImageUpscaleError(t, err, "BACKPRESSURE")
	s.release()
	held = false
	require.NoError(t, <-done)
	require.EqualValues(t, 1, colabCalls.Load())
	require.EqualValues(t, 1, miniCalls.Load())
	require.EqualValues(t, 1, loads.Load())
	require.Empty(t, s.failoverSourceSlots)
}

func TestImageUpscaleColabShanghaiPreservesDeliveryFence(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		preGrant, failColab   bool
		prepared, unconfirmed bool
		wantColab, wantCloud  int
	}{
		{name: "Colab succeeds before a Mini grant", preGrant: true, wantColab: 1},
		{name: "Colab fails then original paid gate claims once", preGrant: true, failColab: true, wantColab: 1, wantCloud: 1},
		{name: "prepared Mini rejects, controller requires original cloud claim", prepared: true, wantCloud: 1},
		{name: "unconfirmed grant blocks either fallback", unconfirmed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newShanghaiTestFixtureWithImage(t, 1024, 512)
			colabCalls := 0
			enableTestColabUpscale(f.upscaler, func(_ context.Context, _ []byte, width, height, scale int) (*ImageUpscaleResult, error) {
				colabCalls++
				require.Zero(t, f.cloudCalls)
				require.Empty(t, f.upscaler.slots)
				if tc.failColab {
					return nil, imageUpscaleError("COLAB_BAD_STATUS", http.StatusServiceUnavailable, true, nil)
				}
				return &ImageUpscaleResult{Data: bytes.Clone(f.bitmap), Width: width * scale, Height: height * scale, Scale: scale, MimeType: "image/png"}, nil
			})
			if tc.preGrant {
				f.upscaler.httpClient.Transport = shanghaiTestTransport(func(r *http.Request) (*http.Response, error) {
					require.Equal(t, "/health", r.URL.Path)
					w := httptest.NewRecorder()
					w.WriteHeader(http.StatusUnauthorized)
					return w.Result(), nil
				})
			}
			f.rejectMini, f.loseMiniReply = tc.prepared, tc.unconfirmed
			result, err := f.index()
			if tc.unconfirmed {
				require.ErrorContains(t, err, "SHANGHAI_MINI_SUBMIT_UNCONFIRMED")
				require.Zero(t, f.stages+f.puts)
			} else {
				require.NoError(t, err)
				require.Equal(t, 1, result.SuccessCount)
				require.Equal(t, 1, f.stages)
				require.Equal(t, 1, f.puts)
			}
			require.Equal(t, tc.wantColab, colabCalls)
			require.Equal(t, tc.wantCloud, f.cloudCalls)
			slot, err := batchImageShanghaiSlotFor(f.cfg, f.job.BatchID, "image-1")
			require.NoError(t, err)
			state, err := slot.status(t.Context())
			require.NoError(t, err)
			require.Equal(t, tc.wantCloud > 0, state.CloudClaimed, "Colab success never claims the paid Shanghai slot")
		})
	}
}

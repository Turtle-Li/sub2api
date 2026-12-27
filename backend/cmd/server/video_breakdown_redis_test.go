package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestRedisVideoBreakdownStoreEndToEnd(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = client.Close() }()

	const movie = "0000ftypisomfixture"
	meta := service.VideoBreakdownSourceMeta{DurationMS: 2000, Width: 1280, Height: 720, HasAudio: false}
	preprocess := map[string]any{
		"source_meta": meta,
		"shots": []map[string]any{{
			"shot_id": 1, "start_ms": 0, "end_ms": 2000, "duration_ms": 2000, "transition": "none",
			"keyframes": map[string]string{"start": "YQ==", "mid": "Yg==", "end": "Yw=="},
		}},
		"contact_sheet_b64": "anBn",
		"analysis_480p_b64": base64.StdEncoding.EncodeToString([]byte(movie)),
	}
	result := service.VideoBreakdown{
		SchemaVersion: service.VideoBreakdownSchema,
		GlobalProfile: map[string]any{"summary": "试用"},
		SourceMeta:    meta,
		Shots: []service.VideoBreakdownShot{{
			ShotID: 1, EndMS: 2000, DurationMS: 2000, CameraMovement: "push", Narration: "打开[商品]",
			CloneBlueprint: service.VideoBreakdownBlueprint{VideoRefRecommended: true, FirstFramePrompt: "包装", VideoPrompt: "推进"},
		}},
	}
	rawResult, err := json.Marshal(result)
	require.NoError(t, err)

	var geminiCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/preprocess":
			_ = json.NewEncoder(w).Encode(preprocess)
		case "/v1beta/models/test-gemini:generateContent":
			if geminiCalls.Add(1) == 1 {
				http.Error(w, "upstream failure", 500)
				return
			}
			fmt.Fprintf(w, `{"candidates":[{"content":{"parts":[{"text":%q}]}}]}`, string(rawResult))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := &config.Config{
		VideoBreakdown: config.VideoBreakdownConfig{
			Enabled:            true,
			PreprocessURL:      srv.URL,
			PreprocessAPIKey:   "private-worker",
			ProvidersJSON:      fmt.Sprintf(`[{"id":"cloud","driver":"gemini_native","adapter_tier":"native_av","base_url":%q,"api_key":"private-cloud","model":"test-gemini","priority":1,"enabled":true}]`, srv.URL),
			MaxVideoBytes:      128,
			MaxDurationSeconds: 180,
			MaxConcurrent:      1,
			MaxQueue:           1,
			DailyLimit:         1,
			PerMinuteLimit:     2,
			JobTTLMinutes:      10,
		},
	}
	svc := service.NewVideoBreakdownService(cfg, NewRedisVideoBreakdownStore(client), nil, nil, nil, nil, nil)
	ctx := t.Context()

	waitDone := func(id string) *service.VideoBreakdownJob {
		var job *service.VideoBreakdownJob
		require.Eventually(t, func() bool {
			j, e := svc.GetJob(ctx, 7, id)
			if e != nil {
				return false
			}
			job = j
			return j.Status == "failed" || j.Status == "completed"
		}, 4*time.Second, 10*time.Millisecond)
		return job
	}

	in := service.VideoBreakdownInput{File: []byte(movie), IdempotencyKey: "first"}
	j, err := svc.SubmitJob(ctx, 7, in)
	require.NoError(t, err)
	same, err := svc.SubmitJob(ctx, 7, in)
	require.NoError(t, err)
	require.Equal(t, j.JobID, same.JobID)
	require.Equal(t, "failed", waitDone(j.JobID).Status)

	q, err := svc.Quote(ctx, 7, service.VideoBreakdownQuoteRequest{DurationSeconds: 30})
	require.NoError(t, err)
	require.Equal(t, 1, q["daily_remaining"])

	in.IdempotencyKey = "second"
	j, err = svc.SubmitJob(ctx, 7, in)
	require.NoError(t, err)
	done := waitDone(j.JobID)
	require.Equal(t, "completed", done.Status)

	q, err = svc.Quote(ctx, 7, service.VideoBreakdownQuoteRequest{DurationSeconds: 30})
	require.NoError(t, err)
	require.Equal(t, 0, q["daily_remaining"])

	items, err := svc.ListJobs(ctx, 7)
	require.NoError(t, err)
	require.Len(t, items, 2)

	mr.FastForward(11 * time.Minute)
	_, err = svc.GetJob(ctx, 7, j.JobID)
	require.ErrorIs(t, err, service.ErrBreakdownNotFound)
}

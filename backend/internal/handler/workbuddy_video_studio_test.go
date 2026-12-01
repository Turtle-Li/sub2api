//go:build unit

package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestWorkBuddyH3CachedStudioPoster(t *testing.T) {
	h, jobs, slots, relay := newWorkBuddyVideoRouteHandler(t, true)
	key, store, user, run := studioJourney(t, h, service.GoodPutH3Model)
	key.User.Balance = 0                         // Reading an already settled work must not require another balance check.
	h.cfg.Gateway.WorkBuddyVideoPreferH3 = false // A dispatch preference must not move an existing receipt.
	relay.call = func(*http.Request, int64) (*http.Response, error) {
		t.Fatal("a cached poster read must not contact either provider")
		return nil, nil
	}
	start := time.Now().UTC().Truncate(time.Second)
	id := uuid.NewString()
	const receipt = "vjob_0123456789abcdef0123456789abcdef"
	j := service.VideoStudioJob{ID: id, UserID: key.UserID, KeyID: service.VideoStudioWalletSlot, GroupID: *key.GroupID, Model: service.GoodPutH3Model, Receipt: receipt, Status: "completed", CreatedAt: start}
	store.rows[id] = j
	original := service.DurableVideoJob{StudioRequestID: id, PublicID: receipt, NativeID: "h3-native", Model: j.Model, UserID: j.UserID, APIKeyID: j.KeyID, GroupID: j.GroupID, AccountID: 2, RelayOrigin: testWorkBuddyOrigin, State: "completed", CreatedAt: start}
	jobs.workBuddy.job = original
	var jpegBytes bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpegBytes, image.NewGray(image.Rect(0, 0, 2, 2)), nil))
	cacheKey := fmt.Sprintf("%d:%d:%d:%s:%s", j.UserID, j.GroupID, j.KeyID, id, receipt)
	jobs.cache.posters = map[string][]byte{cacheKey: jpegBytes.Bytes()}
	path := "jobs/" + id + "/poster"
	t.Run("advertised until the original relay deadline", func(t *testing.T) {
		w := run(http.MethodGet, "jobs", nil)
		require.Equal(t, http.StatusOK, w.Code)
		require.True(t, gjson.GetBytes(w.Body.Bytes(), "data.items.0.has_poster").Bool())
		require.True(t, start.Add(12*time.Hour).Equal(gjson.GetBytes(w.Body.Bytes(), "data.items.0.poster_expires_at").Time()))
	})
	t.Run("cached JPEG after handover", func(t *testing.T) {
		w := run(http.MethodGet, path, nil)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Equal(t, "image/jpeg", w.Header().Get("Content-Type"))
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		require.Equal(t, jpegBytes.Bytes(), w.Body.Bytes())
	})
	for _, tc := range []struct {
		name   string
		change func(*service.DurableVideoJob)
		want   int
	}{
		{"wrong source account", func(j *service.DurableVideoJob) { j.AccountID = 1 }, 404},
		{"wrong source origin", func(j *service.DurableVideoJob) { j.RelayOrigin = "https://other.example" }, 404},
		{"no accepted native receipt", func(j *service.DurableVideoJob) { j.NativeID = "" }, 404},
		{"wrong studio binding", func(j *service.DurableVideoJob) { j.StudioRequestID = uuid.NewString() }, 404},
		{"wrong owner", func(j *service.DurableVideoJob) { j.UserID++ }, 404},
		{"wrong group", func(j *service.DurableVideoJob) { j.GroupID++ }, 404},
		{"wrong key", func(j *service.DurableVideoJob) { j.APIKeyID++ }, 404},
		{"wrong public model", func(j *service.DurableVideoJob) { j.Model = service.GoodPutH3FastModel }, 404},
		{"expired receipt", func(j *service.DurableVideoJob) { j.CreatedAt = start.Add(-13 * time.Hour) }, 404},
		{"failed", func(j *service.DurableVideoJob) { j.State = "failed" }, 404},
		{"outcome unknown", func(j *service.DurableVideoJob) {
			j.State, j.ReviewReason = "review", service.GoodPutReviewReceiptExpired
		}, 404},
		{"unverified usage without a completed delivery", func(j *service.DurableVideoJob) {
			j.State, j.ReviewReason = "running", service.GoodPutReviewUsageUnverified
		}, 404},
		{"completed but usage unverified", func(j *service.DurableVideoJob) {
			j.State, j.ReviewReason = "review", service.GoodPutReviewUsageUnverified
		}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jobs.workBuddy.job = original
			tc.change(&jobs.workBuddy.job)
			require.Equal(t, tc.want, run(http.MethodGet, path, nil).Code)
		})
	}
	jobs.workBuddy.job = original
	t.Run("changed or revoked original relay", func(t *testing.T) {
		prior := h.cfg.Gateway.WorkBuddyVideoBaseURL
		defer func() { h.cfg.Gateway.WorkBuddyVideoBaseURL = prior }()
		for _, origin := range []string{"https://other.example", ""} {
			h.cfg.Gateway.WorkBuddyVideoBaseURL = origin
			require.Equal(t, http.StatusNotFound, run(http.MethodGet, path, nil).Code)
		}
	})
	*user++
	require.Equal(t, http.StatusNotFound, run(http.MethodGet, path, nil).Code)
	slots.assertReleased(t)
}

func TestWorkBuddyVideoH3StudioKeepsAcceptedRouteAfterPreferenceChanges(t *testing.T) {
	h, jobs, slots, upstream := newWorkBuddyVideoRouteHandler(t, true)
	_, store, _, run := studioJourney(t, h, service.GoodPutH3Model)
	const native, mp4 = "original-workbuddy-h3", "\x00\x00\x00\x18ftypmp42original"
	var submits, downloads int
	upstream.call = func(req *http.Request, accountID int64) (*http.Response, error) {
		require.EqualValues(t, 2, accountID, "GoodPut must not receive any part of the original task")
		switch {
		case req.Method == http.MethodPost && req.URL.Path == "/v1/videos/generations":
			submits++
			wire, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.JSONEq(t, `{"model":"cn:minimax-video-h3","prompt":"a spinning top","seconds":5,"resolution":"768P","aspect_ratio":"16:9","enable_audio":true,"watermark":true,"wait":false}`, string(wire))
			return relayFixtureResponse(http.StatusOK, `{"id":"`+native+`","status":"queued","model":"cn:minimax-video-h3"}`), nil
		case req.Method == http.MethodGet && req.URL.Path == "/v1/videos/"+native+"/content":
			downloads++
			res := relayFixtureResponse(http.StatusOK, mp4)
			res.Header.Set("Content-Type", "video/mp4")
			return res, nil
		default:
			t.Fatalf("unexpected upstream request: %s %s", req.Method, req.URL.Path)
			return nil, nil
		}
	}
	w := run(http.MethodGet, "models", nil)
	require.Equal(t, http.StatusOK, w.Code)
	quote := gjson.GetBytes(w.Body.Bytes(), `data.items.#(id=="minimax/h3").quote_id`).String()
	require.NotEmpty(t, quote)
	id := uuid.NewString()
	body, err := json.Marshal(studioSubmission{ID: id, Model: service.GoodPutH3Model, Quote: quote, Prompt: "a spinning top", Seconds: 5, Size: "1344x768"})
	require.NoError(t, err)
	w = run(http.MethodPost, "jobs", body)
	require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
	receipt := store.rows[id].Receipt
	require.True(t, service.IsWorkBuddyVideoTaskID(receipt))

	// New H3 orders can now prefer GoodPut; recovering this UUID must bypass dispatch.
	h.cfg.Gateway.WorkBuddyVideoPreferH3 = false
	w = run(http.MethodPost, "jobs", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, id, gjson.GetBytes(w.Body.Bytes(), "data.id").String())
	require.Equal(t, receipt, store.rows[id].Receipt)
	job := &jobs.workBuddy.job
	job.State, job.BilledSeconds, job.CreatedAt = "completed", 5, time.Now()
	path := "jobs/" + id
	w = run(http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "completed", gjson.GetBytes(w.Body.Bytes(), "data.status").String())
	require.NotContains(t, w.Body.String(), native)
	w = run(http.MethodGet, path+"/content", nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, mp4, w.Body.String())
	require.Equal(t, 1, submits)
	require.Equal(t, 1, downloads)
	require.Zero(t, jobs.workBuddy.releases)
	require.Empty(t, jobs.goodPutVideoTestJobs.job.ID, "recovery must not reserve a second wallet hold")
	slots.assertReleased(t)
}

func TestWorkBuddyVideoKlingStudioJourney(t *testing.T) {
	h, jobs, slots, relay := newWorkBuddyVideoRouteHandler(t, true)
	key, store, _, run := studioJourney(t, h, service.KlingVideoModel)
	key.Group.ID = testKlingGroupID
	*key.GroupID = testKlingGroupID
	key.User.AllowedGroups = []int64{testKlingGroupID}
	const native, mp4 = "123-Kling-private", "\x00\x00\x00\x18ftypmp42fixture"
	var posts, downloads int
	relay.call = func(req *http.Request, id int64) (*http.Response, error) {
		require.Equal(t, int64(2), id)
		switch req.URL.Path {
		case "/v1/videos/generations":
			posts++
			wire, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			expected, err := json.Marshal(map[string]any{
				"model": "cn:kling-video-v3", "prompt": "ripples on the lake", "seconds": 5, "resolution": "720P",
				"image": testStudioPNG, "last_image": testStudioPNG, "wait": false, "enable_audio": true, "watermark": true,
			})
			require.NoError(t, err)
			require.JSONEq(t, string(expected), string(wire))
			return relayFixtureResponse(200, `{"id":"`+native+`","status":"queued","model":"cn:kling-video-v3"}`), nil
		case "/v1/videos/" + native + "/content":
			downloads++
			resp := relayFixtureResponse(200, mp4)
			resp.Header.Set("Content-Type", "video/mp4")
			return resp, nil
		default:
			t.Fatalf("unexpected relay request: %s %s", req.Method, req.URL.Path)
			return nil, nil
		}
	}
	w := run("GET", "models", nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	var catalog struct {
		Data struct{ Items []service.VideoStudioModel }
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &catalog))
	require.Len(t, catalog.Data.Items, 1)
	m := catalog.Data.Items[0]
	require.Equal(t, service.KlingVideoModel, m.ID)
	id := uuid.NewString()
	body, err := json.Marshal(studioSubmission{ID: id, Model: m.ID, Quote: m.QuoteID, Prompt: "ripples on the lake",
		Seconds: 5, Size: "1280x720", First: testStudioPNG, Last: testStudioPNG})
	require.NoError(t, err)
	w = run("POST", "jobs", body)
	require.Equal(t, 202, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), id)
	require.NotContains(t, w.Body.String(), native)
	require.NotContains(t, w.Body.String(), "vjob_")
	w = run("POST", "jobs", body)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, 1, posts)

	// Disable paid dispatch without blocking a user's delivery or repeating work.
	h.cfg.Gateway.WorkBuddyVideoKlingEnabled = false
	job := &jobs.workBuddy.job
	job.State, job.BilledSeconds, job.CreatedAt = "completed", 5, time.Now()
	path := "jobs/" + id
	w = run("GET", path, nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"status":"completed"`)
	require.Zero(t, downloads)
	w = run("GET", path+"/content", nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, mp4, w.Body.String())

	row := store.rows[id]
	row.CreatedAt = time.Now().Add(-12*time.Hour - time.Second)
	store.rows[id] = row
	w = run("GET", path+"/content", nil)
	require.Equal(t, 410, w.Code, w.Body.String())
	require.Equal(t, 1, posts)
	require.Equal(t, 1, downloads)
	slots.assertReleased(t)
}

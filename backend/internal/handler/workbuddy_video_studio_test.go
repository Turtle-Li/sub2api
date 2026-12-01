//go:build unit

package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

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

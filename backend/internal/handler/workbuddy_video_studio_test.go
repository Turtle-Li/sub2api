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
)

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

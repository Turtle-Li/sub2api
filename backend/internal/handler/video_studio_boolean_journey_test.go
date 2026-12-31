//go:build unit

package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func studioBooleanJourneyModel(t *testing.T, run studioJourneyRun, id string) service.VideoStudioModel {
	t.Helper()
	w := run(http.MethodGet, "models", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var catalogue struct {
		Data struct{ Items []service.VideoStudioModel }
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &catalogue))
	require.Len(t, catalogue.Data.Items, 1)
	m := catalogue.Data.Items[0]
	require.Equal(t, id, m.ID)
	return m
}

func TestVideoStudioWanBooleanOptionsReachGoodPut(t *testing.T) {
	const model, size, prompt = service.GoodPutWanVideoModel, "480x832", "Golden sunset over snow mountain. private Wan prompt tail should never leak"
	h, slots, bindings, upstream := newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI, model)
	key, store, _, run := studioJourney(t, h, model)
	h.cfg.Gateway.GoodPutVideoPublicGroupID = 0
	h.cfg.Gateway.GoodPutVideoWanGroupID = key.Group.ID
	h.cfg.Gateway.GoodPutVideoWanEnabled = true
	key.Group.ModelPricing = nil
	key.Group.VideoModelPrices = map[string]map[string]float64{model: {"480p": 0.30, "720p": 0.60, "1080p": 1.20}}

	const catalog = `{"models":[{"public_model":"wan/wan3.0-video","price":{"mode":"meter","currency":"CNY",
		"per_video_second_tiers":{"480p":"0.15","720p":"0.30","1080p":"0.60"},
		"meter_prices":[{"meter":"video_seconds_480p","unit":"second","price_per_unit":"0.15"},
		{"meter":"video_seconds_720p","unit":"second","price_per_unit":"0.30"},
		{"meter":"video_seconds_1080p","unit":"second","price_per_unit":"0.60"}]}}]}`
	var posts []map[string]any
	upstream.call = func(req *http.Request, _ int64) (*http.Response, error) {
		switch req.Method + " " + req.URL.Path {
		case "GET /api/v1/public/models":
			return relayFixtureResponse(http.StatusOK, catalog), nil
		case "POST /v1/videos":
			var body map[string]any
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			posts = append(posts, body)
			return relayFixtureResponse(http.StatusOK, `{"id":"video_private_receipt","status":"queued"}`), nil
		default:
			t.Fatalf("unexpected upstream request: %s %s", req.Method, req.URL.Path)
			return nil, nil
		}
	}
	m := studioBooleanJourneyModel(t, run, model)
	require.Equal(t, 1.5, m.SizeQuotes[size][5])
	require.Equal(t, 3.0, m.Quotes[5])
	for _, tc := range []struct {
		name  string
		flags map[string]bool
	}{
		{name: "provider_defaults"},
		{name: "explicit_values", flags: map[string]bool{"audio": false, "watermark": true, "prompt_extend": false}},
		{name: "opposite_values", flags: map[string]bool{"audio": true, "watermark": false, "prompt_extend": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uuid.NewString()
			q := map[string]any{"request_id": id, "model": model, "quote_id": m.QuoteID, "prompt": prompt,
				"seconds": 5, "size": size, "seed": 0, "first_frame": testStudioPNG, "last_frame": testStudioPNG}
			params := map[string]any{"title": service.GeneratePromptShortTitle(prompt, service.DefaultPromptTitleMaxRunes), "duration_mode": "selectable", "material_mode": "first_last_frame", "reference_count": float64(0), "seed": float64(0)}
			wire := map[string]any{"model": model, "prompt": prompt, "seconds": float64(5), "size": size, "seed": float64(0),
				"media": []any{map[string]any{"type": "first_frame", "url": testStudioPNG}, map[string]any{"type": "last_frame", "url": testStudioPNG}}}
			for flag, value := range tc.flags {
				q[flag], params[flag], wire[flag] = value, value, value
			}
			body, err := json.Marshal(q)
			require.NoError(t, err)
			before := len(posts)
			w := run(http.MethodPost, "jobs", body)
			require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
			require.Len(t, posts, before+1)
			require.Equal(t, wire, posts[before])
			require.Equal(t, 1.5, bindings.goodPut.job.HoldAmount)
			require.Equal(t, "480p", bindings.goodPut.job.Resolution)

			var reply struct {
				Data struct{ Parameters map[string]any }
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
			require.Equal(t, params, reply.Data.Parameters)
			persisted, err := json.Marshal(store.rows[id].Parameters)
			require.NoError(t, err)
			var recorded map[string]any
			require.NoError(t, json.Unmarshal(persisted, &recorded))
			require.Equal(t, params, recorded)
			require.NotContains(t, w.Body.String(), prompt)
			require.NotContains(t, w.Body.String(), testStudioPNG)
			require.NotContains(t, w.Body.String(), "video_private_receipt")

			w = run(http.MethodPost, "jobs", body)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String(), "identical request must reuse its receipt")
			q["audio"] = !tc.flags["audio"]
			changed, err := json.Marshal(q)
			require.NoError(t, err)
			w = run(http.MethodPost, "jobs", changed)
			require.Equal(t, http.StatusConflict, w.Code, "changing an option must change request identity: %s", w.Body.String())
			require.Len(t, posts, before+1)
		})
	}
	slots.assertReleased(t)
}

func TestVideoStudioRejectsBooleanOptionsOnOtherModels(t *testing.T) {
	for _, model := range []string{service.GoodPutH3Model, service.KlingVideoModel, service.MuseVideoModel} {
		t.Run(model, func(t *testing.T) {
			var h *OpenAIGatewayHandler
			var upstream *grokMediaSlotUpstream
			if model == service.KlingVideoModel {
				h, _, _, upstream = newWorkBuddyVideoRouteHandler(t, true)
			} else {
				h, _, _, upstream = newGrokMediaSlotHandler(t, false, false, service.PlatformOpenAI, model)
			}
			key, store, _, run := studioJourney(t, h, model)
			switch model {
			case service.KlingVideoModel:
				key.Group.ID, *key.GroupID = testKlingGroupID, testKlingGroupID
				key.User.AllowedGroups = []int64{testKlingGroupID}
			case service.MuseVideoModel:
				price := 0.15
				key.Group.VideoPrice720P = &price
				key.Group.ModelPricing = nil
			}
			upstream.call = func(req *http.Request, _ int64) (*http.Response, error) {
				t.Fatalf("unsupported option dispatched: %s %s", req.Method, req.URL.Path)
				return nil, nil
			}
			m := studioBooleanJourneyModel(t, run, model)
			q := map[string]any{"request_id": uuid.NewString(), "model": model, "quote_id": m.QuoteID, "prompt": "scene", "seconds": m.DefaultSeconds}
			for _, flag := range []string{"audio", "watermark", "prompt_extend"} {
				q[flag] = false
				body, err := json.Marshal(q)
				require.NoError(t, err)
				w := run(http.MethodPost, "jobs", body)
				require.Equal(t, http.StatusBadRequest, w.Code, "%s: %s", flag, w.Body.String())
				require.Empty(t, store.rows, "%s must be rejected before claiming a job", flag)
				delete(q, flag)
			}
		})
	}
}

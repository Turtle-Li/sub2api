//go:build unit

package handler

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Exercise the public Studio representation (ordered data URLs), not a hand-built
// GoodPut adapter request: metadata and uploaded bytes must take the same route.
func TestVideoStudioH3UploadedVideoRequiresGoodPut(t *testing.T) {
	video := "data:video/mp4;base64," + base64.StdEncoding.EncodeToString([]byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"))
	for _, tc := range []struct {
		name       string
		reserveErr error
		wantStatus int
	}{
		{"one original reservation and one upload", nil, http.StatusAccepted},
		{"insufficient funds are not a running job", service.ErrGoodPutVideoFunds, http.StatusPaymentRequired},
		{"actual concurrency limit remains distinct", service.ErrGoodPutVideoLimit, http.StatusTooManyRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, jobs, slots, relay := newWorkBuddyVideoRouteHandler(t, true)
			_, store, _, run := studioJourney(t, h, service.GoodPutH3Model)
			id := uuid.NewString()
			directory := run(http.MethodGet, "models", nil)
			require.Equal(t, http.StatusOK, directory.Code)
			model := gjson.GetBytes(directory.Body.Bytes(), `data.items.#(id=="minimax/h3")`)
			require.True(t, model.Get(`reference_kinds.#(=="video")`).Exists())
			quote := model.Get("quote_id").String()
			require.NotEmpty(t, quote)
			body, err := json.Marshal(studioSubmission{ID: id, Model: service.GoodPutH3Model, Quote: quote,
				Prompt: "use the motion and palette", Seconds: 5, Size: "1344x768", References: studioReferences{video, testStudioPNG}})
			require.NoError(t, err)
			jobs.goodPutVideoTestJobs.reserveErr = tc.reserveErr
			var posts int
			relay.call = func(req *http.Request, accountID int64) (*http.Response, error) {
				require.EqualValues(t, 1, accountID, "the preferred WorkBuddy account cannot accept a video reference")
				switch {
				case req.Method == http.MethodGet && req.URL.Path == "/api/v1/public/models":
					return relayFixtureResponse(200, goodPutVideoTestCatalog(service.GoodPutH3Model, "0.09")), nil
				case req.Method == http.MethodPost && req.URL.Path == "/v1/videos":
					posts++
					wire, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					media := gjson.GetBytes(wire, "media").Array()
					require.Len(t, media, 2)
					require.Equal(t, "reference_video", media[0].Get("type").String())
					require.Equal(t, video, media[0].Get("url").String())
					require.Equal(t, "reference_image", media[1].Get("type").String())
					require.Equal(t, testStudioPNG, media[1].Get("url").String())
					// The provider has not yet returned. Refreshing the real list must show
					// the original UUID without exposing material bytes or creating a second job.
					list := run(http.MethodGet, "jobs", nil)
					require.Equal(t, http.StatusOK, list.Code)
					require.Equal(t, id, gjson.GetBytes(list.Body.Bytes(), "data.items.0.id").String())
					require.Equal(t, "submitting", gjson.GetBytes(list.Body.Bytes(), "data.items.0.status").String())
					require.NotContains(t, list.Body.String(), "base64")
					return relayFixtureResponse(200, `{"id":"video_reference_only","status":"queued"}`), nil
				default:
					t.Fatalf("unexpected upstream request: %s %s", req.Method, req.URL.Path)
					return nil, nil
				}
			}
			result := run(http.MethodPost, "jobs", body)
			require.Equal(t, tc.wantStatus, result.Code, result.Body.String())
			if tc.reserveErr != nil {
				require.Zero(t, posts)
			} else {
				require.True(t, service.IsGoodPutVideoTaskID(store.rows[id].Receipt))
				require.Equal(t, id, jobs.goodPutVideoTestJobs.job.StudioRequestID)
				again := run(http.MethodPost, "jobs", body)
				require.Equal(t, http.StatusOK, again.Code, again.Body.String())
				require.Equal(t, id, gjson.GetBytes(again.Body.Bytes(), "data.id").String())
				require.Equal(t, 1, posts)
			}
			require.Empty(t, jobs.workBuddy.job.ID)
			slots.assertReleased(t)
		})
	}
}

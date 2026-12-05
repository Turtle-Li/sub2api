package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type canvasStoryboardStore struct {
	canvasInputStore
	jobs            []service.VideoStudioJob
	reads           int
	writes          int
	saveErr         error
	update          service.CanvasUpdate
	preflightImages []service.CanvasImage
	preflightJobs   []string
}

func newCanvasStoryboardStore() *canvasStoryboardStore {
	return &canvasStoryboardStore{canvasInputStore: canvasInputStore{
		board: service.CreativeCanvas{
			CanvasSummary: service.CanvasSummary{ID: uuid.NewString(), Title: "Board", Revision: 5},
			Document:      service.CanvasDocument{Viewport: service.CanvasViewport{Zoom: 1}, Nodes: []service.CanvasNode{}, Edges: []service.CanvasEdge{}},
			Attempts:      []service.CanvasAttempt{},
		},
	}}
}

func (s *canvasStoryboardStore) Get(ctx context.Context, user int64, id string) (service.CreativeCanvas, error) {
	s.reads++
	return s.canvasInputStore.Get(ctx, user, id)
}

func (s *canvasStoryboardStore) Save(_ context.Context, user int64, id string, q service.CanvasUpdate) error {
	if user != 7 || id != s.board.ID {
		return service.ErrCanvasNotFound
	}
	s.writes++
	s.update = q
	s.preflightImages = slices.Clone(s.checked)
	s.preflightJobs = slices.Clone(s.lookedUp)
	if s.saveErr != nil {
		return s.saveErr
	}
	if s.board.Revision != q.Revision {
		return service.ErrCanvasConflict
	}
	s.board.Title, s.board.Document = q.Title, q.Document
	s.board.Revision++
	s.board.SetDocumentSummary(s.board.Document)
	return nil
}

func (s *canvasStoryboardStore) ReadJobs(_ context.Context, _ int64, ids []string) ([]service.VideoStudioJob, error) {
	s.lookedUp = append(s.lookedUp, ids...)
	var jobs []service.VideoStudioJob
	for _, j := range s.jobs {
		if slices.Contains(ids, j.ID) {
			jobs = append(jobs, j)
		}
	}
	return jobs, nil
}

func postCanvasStoryboard(h *CreativeCanvasHandler, id, body string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	h.cfg = &config.Config{Gateway: config.GatewayConfig{CreativeCanvasEnabled: true}}
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7}) })
	r.POST("/boards/:id/storyboard", h.ApplyStoryboard)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/boards/"+id+"/storyboard", strings.NewReader(body)))
	return w
}

const canvasStoryboardBody = `{"revision":5,"graph_version":3,"title":"新分镜","shots":[{"title":"镜头一"}]}`

func TestCanvasStoryboardRequestAndSaveErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		prepare    func(*canvasStoryboardStore)
		want       int
		message    error
	}{
		{name: "unknown field", body: `{"upstream_model":"not allowed",` + canvasStoryboardBody[1:], want: 400, message: service.ErrCanvasInvalid},
		{name: "unknown nested field", body: strings.Replace(canvasStoryboardBody, `"镜头一"`, `"镜头一","asset_url":"https://invalid.example"`, 1), want: 400, message: service.ErrCanvasInvalid},
		{name: "multiple JSON values", body: canvasStoryboardBody + ` {}`, want: 400, message: service.ErrCanvasInvalid},
		{name: "no body", want: 400, message: service.ErrCanvasInvalid},
		{name: "body limit", body: `{"title":"` + strings.Repeat("x", service.CanvasBodyLimit) + `"}`, want: 413},
		{name: "zero revision", body: strings.Replace(canvasStoryboardBody, `"revision":5`, `"revision":0`, 1), want: 400, message: service.ErrCanvasInvalid},
		{name: "no shots", body: strings.Replace(canvasStoryboardBody, `[{"title":"镜头一"}]`, `[]`, 1), want: 400, message: service.ErrCanvasInvalid},
		{name: "stale revision", body: strings.Replace(canvasStoryboardBody, `"revision":5`, `"revision":4`, 1), want: 409, message: service.ErrCanvasConflict},
		{name: "omitted graph version", body: strings.Replace(canvasStoryboardBody, `"graph_version":3,`, "", 1), want: 409, message: service.ErrCanvasConflict},
		{name: "old graph version", body: strings.Replace(canvasStoryboardBody, `"graph_version":3`, `"graph_version":2`, 1), want: 409, message: service.ErrCanvasConflict},
		{name: "unsupported graph version", body: strings.Replace(canvasStoryboardBody, `"graph_version":3`, `"graph_version":4`, 1), want: 400, message: service.ErrCanvasInvalid},
		{name: "board limit", body: canvasStoryboardBody, prepare: func(s *canvasStoryboardStore) {
			for range service.CanvasMaxNodes {
				s.board.Document.Nodes = append(s.board.Document.Nodes, service.CanvasNode{ID: uuid.NewString(), Kind: "note"})
			}
		}, want: 422, message: service.ErrCanvasLimit},
		{name: "concurrent save", body: canvasStoryboardBody, prepare: func(s *canvasStoryboardStore) { s.saveErr = service.ErrCanvasConflict }, want: 409, message: service.ErrCanvasConflict},
		{name: "bound source conflict", body: canvasStoryboardBody, prepare: func(s *canvasStoryboardStore) { s.saveErr = service.ErrCanvasBoundSource }, want: 409, message: service.ErrCanvasBoundSource},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newCanvasStoryboardStore()
			if tc.prepare != nil {
				tc.prepare(s)
			}
			old := s.board.Document
			w := postCanvasStoryboard(&CreativeCanvasHandler{store: s}, s.board.ID, tc.body)
			require.Equal(t, tc.want, w.Code, w.Body.String())
			require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
			if tc.message != nil {
				require.Contains(t, w.Body.String(), tc.message.Error())
			}
			require.Equal(t, old, s.board.Document)
			require.EqualValues(t, 5, s.board.Revision)
			if s.saveErr == nil {
				require.Zero(t, s.writes)
			} else {
				require.Equal(t, 1, s.writes)
				require.Equal(t, 1, s.reads, "do not reread a failed save")
			}
		})
	}
}

func TestCanvasStoryboardAppendsAndRereadsWithoutChangingBoundInputs(t *testing.T) {
	s := newCanvasStoryboardStore()
	image := service.CanvasImage{Route: service.ImageStudioWalletOwnerSlot, Batch: "owned", Item: "image"}
	expired := service.CanvasImage{Route: service.ImageStudioWalletOwnerSlot, Batch: "expired", Item: "image"}
	s.owners = map[service.CanvasImage]int64{image: 7}
	source, unavailable, parent, take := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	s.board.Attempts = []service.CanvasAttempt{{NodeID: parent, RequestID: take}}
	s.board.Document.Nodes = []service.CanvasNode{
		{ID: source, Kind: "image", Image: &image},
		{ID: unavailable, Kind: "image", Image: &expired},
		{ID: parent, Kind: "video-draft", PinnedID: take},
	}
	s.board.Document.Edges = []service.CanvasEdge{{Source: source, Target: parent, Role: service.CanvasEdgeRoleFirstFrame}}
	old := s.board.Document
	body := `{
		"revision":5, "graph_version":3, "title":"新分镜", "source_node_id":"` + parent + `",
		"anchors":[{"key":"cast","title":"主角"}],
		"shots":[{"title":"镜头一","anchor_keys":["cast"]},{"title":"镜头二"}]
	}`
	w := postCanvasStoryboard(&CreativeCanvasHandler{store: s}, s.board.ID, body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, 1, s.writes)
	require.Equal(t, 1, s.reads, "only read the board before Save")
	require.Empty(t, s.bound)
	require.Equal(t, []service.CanvasImage{image}, s.preflightImages, "only newly linked media are verified before Save")
	require.Empty(t, s.preflightJobs, "a parent's pinned preview is not passed as a take")
	require.Equal(t, service.CanvasExtensionVersion, s.update.GraphVersion)
	require.EqualValues(t, 5, s.update.Revision)
	require.Equal(t, "Board", s.update.Title)
	require.Equal(t, old.Nodes, s.update.Document.Nodes[:len(old.Nodes)])
	require.Equal(t, old.Edges, s.update.Document.Edges[:len(old.Edges)])
	var result struct {
		Data struct {
			Canvas  service.CreativeCanvas
			Created service.CanvasStoryboardCreated
		}
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	b, created := result.Data.Canvas, result.Data.Created
	require.Equal(t, s.board.ID, b.ID)
	require.Equal(t, "Board", b.Title)
	require.EqualValues(t, 6, b.Revision)
	require.Equal(t, s.update.Document, b.Document)
	require.Equal(t, s.board.Attempts, b.Attempts)
	require.True(t, b.Assets[source].Available)
	require.False(t, b.Assets[unavailable].Available)
	require.Len(t, created.AnchorNodeIDs, 1)
	require.Len(t, created.ShotNodeIDs, 2)
	require.Equal(t, 3, created.EdgeCount)
	require.Equal(t, b.Document.Nodes[len(old.Nodes)].ID, created.GroupID)
	for _, id := range created.ShotNodeIDs {
		require.Equal(t, service.CanvasResolvedInput{CanvasInput: service.CanvasInput{Image: &image}, Available: true}, b.Inputs[id])
	}

	w = postCanvasStoryboard(&CreativeCanvasHandler{store: s}, s.board.ID, body)
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	require.Equal(t, 1, s.writes, "retrying the original revision cannot duplicate a storyboard")
}

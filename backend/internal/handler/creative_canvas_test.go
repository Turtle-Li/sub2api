package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type canvasInputStore struct {
	service.CreativeCanvasStore
	board    service.CreativeCanvas
	owners   map[service.CanvasImage]int64
	checked  []service.CanvasImage
	lookedUp []string
	bound    []string
}

func (s *canvasInputStore) Get(_ context.Context, user int64, id string) (service.CreativeCanvas, error) {
	if user != 7 || id != s.board.ID {
		return service.CreativeCanvas{}, service.ErrCanvasNotFound
	}
	return s.board, nil
}

func (s *canvasInputStore) ResolveImages(_ context.Context, user int64, inputs []service.CanvasImage) (map[service.CanvasImage]bool, error) {
	s.checked = append(s.checked, inputs...)
	out := map[service.CanvasImage]bool{}
	for _, in := range inputs {
		out[in] = s.owners[in] == user
	}
	return out, nil
}

func (s *canvasInputStore) ReadJobs(_ context.Context, _ int64, ids []string) ([]service.VideoStudioJob, error) {
	s.lookedUp = append(s.lookedUp, ids...)
	return nil, nil
}

func (s *canvasInputStore) Bind(_ context.Context, _ int64, _, node, request string, _ int64, _ int) error {
	s.bound = append(s.bound, node, request)
	return nil
}

func TestCanvasReadBindAndSaveVerifyAllMediaSlots(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const roleFirst, roleLast, roleRef = service.CanvasEdgeRoleFirstFrame, service.CanvasEdgeRoleLastFrame, service.CanvasEdgeRoleReference
	first, last, ref2 := service.CanvasImage{Batch: "primary", Item: "frame"}, service.CanvasImage{Batch: "secondary", Item: "frame"}, service.CanvasImage{Batch: "second-ref", Item: "frame"}
	for _, im := range []*service.CanvasImage{&first, &last, &ref2} {
		im.Route = service.ImageStudioWalletOwnerSlot
	}
	imageNode := func(img *service.CanvasImage) service.CanvasNode {
		return service.CanvasNode{ID: uuid.NewString(), Kind: "image", Image: img}
	}
	im1, im2, im3 := imageNode(&first), imageNode(&last), imageNode(&ref2)
	a, b, group, id := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	store := &canvasInputStore{
		board: service.CreativeCanvas{CanvasSummary: service.CanvasSummary{ID: id, Revision: 5, Title: "Slots"},
			Document: service.CanvasDocument{Viewport: service.CanvasViewport{Zoom: 1}, Nodes: []service.CanvasNode{
				im1, im2, im3, {ID: a, Kind: "video-draft"}, {ID: b, Kind: "video-draft"}, {ID: group, Kind: service.CanvasNodeKindGroup},
			}, Edges: []service.CanvasEdge{
				{Source: im1.ID, Target: a, Role: roleFirst}, {Source: im2.ID, Target: a, Role: roleLast},
				{Source: im3.ID, Target: b, Role: roleRef}, {Source: im2.ID, Target: b, Role: roleRef},
			}}},
		owners: map[service.CanvasImage]int64{first: 7, last: 8, ref2: 7},
	}
	require.NoError(t, store.board.Document.Validate())
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	h := NewCreativeCanvasHandler(store, nil, nil, nil, cfg)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7}) })
	r.GET("/:id", h.Get)
	r.PUT("/:id", h.Put)
	r.POST("/:id/nodes/:node/attempts", h.Bind)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var data bytes.Buffer
		if body != nil {
			require.NoError(t, json.NewEncoder(&data).Encode(body))
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/"+id+path, &data))
		return w
	}
	w := call(http.MethodGet, "", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var response struct{ Data service.CreativeCanvas }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	frame := response.Data.Inputs[a]
	require.True(t, frame.Available)
	require.Equal(t, &first, frame.Image)
	require.NotNil(t, frame.LastFrame)
	require.False(t, frame.LastFrame.Available)
	require.Equal(t, &last, frame.LastFrame.Image)
	refs := response.Data.Inputs[b]
	require.Nil(t, refs.Image)
	require.True(t, refs.Available, "the legacy primary is absent, not unavailable")
	require.Equal(t, []service.CanvasResolvedMedia{
		{CanvasInput: service.CanvasInput{Image: &ref2}, Available: true}, {CanvasInput: service.CanvasInput{Image: &last}},
	}, refs.References)

	request := uuid.NewString()
	bind := func(node string, rev, version int) int {
		return call(http.MethodPost, "/nodes/"+node+"/attempts", map[string]any{"request_id": request, "revision": rev, "graph_version": version}).Code
	}
	require.Equal(t, http.StatusConflict, bind(a, 4, 2))
	require.Equal(t, http.StatusConflict, bind(a, 5, 0))
	require.Equal(t, http.StatusConflict, bind(a, 5, service.CanvasContinuationVersion))
	require.Equal(t, http.StatusBadRequest, bind(a, 5, service.CanvasCharacterVersion+1))
	require.Equal(t, http.StatusNotFound, bind(group, 5, 2))
	for _, test := range []struct {
		node string
		want []service.CanvasImage
	}{{a, []service.CanvasImage{first, last}}, {b, []service.CanvasImage{ref2, last}}} {
		store.checked = nil
		require.Equal(t, http.StatusUnprocessableEntity, bind(test.node, 5, service.CanvasExtensionVersion))
		require.ElementsMatch(t, test.want, store.checked)
	}
	require.Empty(t, store.bound)
	store.owners[last] = 7
	require.Equal(t, http.StatusOK, bind(a, 5, service.CanvasExtensionVersion))
	require.Equal(t, http.StatusOK, bind(b, 5, service.CanvasExtensionVersion))
	require.Equal(t, []string{a, request, b, request}, store.bound)

	// A v2 editor cannot save a legacy projection that drops the existing extended fields.
	legacy := service.CanvasUpdate{GraphVersion: service.CanvasContinuationVersion, Title: "Slots", Revision: 5,
		Document: service.CanvasDocument{Viewport: service.CanvasViewport{Zoom: 1}, Nodes: []service.CanvasNode{}, Edges: []service.CanvasEdge{}}}
	require.Equal(t, http.StatusConflict, call(http.MethodPut, "", legacy).Code)

	// A newly attached take on a non-primary edge must be looked up before Save.
	update := service.CanvasUpdate{GraphVersion: service.CanvasExtensionVersion, Title: "Slots", Revision: 5, Document: store.board.Document}
	update.Document.Edges = append([]service.CanvasEdge{}, store.board.Document.Edges...)
	missingTake := uuid.NewString()
	update.Document.Edges[3] = service.CanvasEdge{Source: a, Target: b, Role: roleRef, TakeID: missingTake}
	w = call(http.MethodPut, "", update)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	require.Contains(t, store.lookedUp, missingTake)

	var raw map[string]any
	encoded, err := json.Marshal(update)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &raw))
	doc, ok := raw["document"].(map[string]any)
	require.True(t, ok)
	nodes, ok := doc["nodes"].([]any)
	require.True(t, ok)
	require.Greater(t, len(nodes), 5)
	node, ok := nodes[5].(map[string]any)
	require.True(t, ok)
	node["media_url"] = "https://invalid.example"
	require.Equal(t, http.StatusBadRequest, call(http.MethodPut, "", raw).Code)
}

type canvasCreateStore struct {
	canvasInputStore
	creates, duplicates, lookups int
	failAt                       int
}

func (s *canvasCreateStore) ResolveImages(ctx context.Context, u int64, inputs []service.CanvasImage) (map[service.CanvasImage]bool, error) {
	s.lookups++
	if s.lookups == s.failAt {
		return nil, errors.New("metadata lookup unavailable")
	}
	return s.canvasInputStore.ResolveImages(ctx, u, inputs)
}

func (s *canvasCreateStore) Create(_ context.Context, _ int64, q service.CanvasCreate) (service.CreativeCanvas, error) {
	s.creates++
	s.board.Title = q.Title
	if q.Document != nil {
		s.board.Document = *q.Document
	}
	s.board.SetDocumentSummary(s.board.Document)
	return s.board, nil
}

func (s *canvasCreateStore) Duplicate(_ context.Context, _ int64, _, _ string) (service.CreativeCanvas, error) {
	s.duplicates++
	return s.board, nil
}

func TestCanvasCreateStarterAndDuplicateDoNotFailAfterCommit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	image := service.CanvasImage{Route: service.ImageStudioWalletOwnerSlot, Batch: "batch", Item: "frame"}
	source, draft := uuid.NewString(), uuid.NewString()
	doc := service.CanvasDocument{Viewport: service.CanvasViewport{Zoom: 1}, Nodes: []service.CanvasNode{
		{ID: source, Kind: "image", Image: &image}, {ID: draft, Kind: "video-draft"},
	}, Edges: []service.CanvasEdge{{Source: source, Target: draft, Role: service.CanvasEdgeRoleReference}}}
	for _, tc := range []struct {
		name            string
		path            string
		body            service.CanvasCreate
		owner           int64
		failAt          int
		status, lookups int
	}{
		{"title only", "", service.CanvasCreate{Title: "Starter"}, 7, 0, 200, 0},
		{"invalid document rejected", "", service.CanvasCreate{Title: "Starter", Document: &service.CanvasDocument{}, GraphVersion: 3}, 7, 0, 400, 0},
		{"future protocol rejected", "", service.CanvasCreate{Title: "Starter", Document: &doc, GraphVersion: service.CanvasCharacterVersion + 1}, 7, 0, 400, 0},
		{"old protocol rejected", "", service.CanvasCreate{Title: "Starter", Document: &doc, GraphVersion: 2}, 7, 0, 409, 0},
		{"foreign media rejected", "", service.CanvasCreate{Title: "Starter", Document: &doc, GraphVersion: 3}, 8, 0, 422, 1},
		{"transient preflight failure", "", service.CanvasCreate{Title: "Starter", Document: &doc, GraphVersion: 3}, 7, 1, 503, 1},
		{"starter resolves", "", service.CanvasCreate{Title: "Starter", Document: &doc, GraphVersion: 3}, 7, 0, 200, 2},
		{"starter resolution fails after commit", "", service.CanvasCreate{Title: "Starter", Document: &doc, GraphVersion: 3}, 7, 2, 200, 2},
		{"duplicate resolution fails after commit", "/duplicate", service.CanvasCreate{Title: "Duplicate"}, 7, 1, 201, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uuid.NewString()
			board := service.CreativeCanvas{CanvasSummary: service.CanvasSummary{ID: id, Revision: 1}}
			if tc.path != "" {
				board.Document = doc.Duplicate()
			}
			if tc.failAt != 0 {
				board.Assets = map[string]service.CanvasAsset{source: {Available: true}}
				board.Inputs = map[string]service.CanvasResolvedInput{draft: {Available: true}}
			}
			store := &canvasCreateStore{canvasInputStore: canvasInputStore{board: board, owners: map[service.CanvasImage]int64{image: tc.owner}}, failAt: tc.failAt}
			cfg := &config.Config{}
			cfg.Gateway.CreativeCanvasEnabled = true
			h := NewCreativeCanvasHandler(store, nil, nil, nil, cfg)
			r := gin.New()
			r.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7}) })
			r.POST("/boards", h.Create)
			r.POST("/boards/:id/duplicate", h.Duplicate)
			r.GET("/boards/:id", h.Get)
			path := "/boards"
			if tc.path != "" {
				path += "/" + uuid.NewString() + tc.path
			}
			body, err := json.Marshal(tc.body)
			require.NoError(t, err)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body)))
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Equal(t, tc.lookups, store.lookups)
			if tc.status >= 400 {
				require.Zero(t, store.creates+store.duplicates)
				return
			}
			require.Equal(t, 1, store.creates+store.duplicates)
			var response struct{ Data service.CreativeCanvas }
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			require.Equal(t, id, response.Data.ID)
			if tc.body.Document != nil || tc.path != "" {
				require.Equal(t, store.board.Document, response.Data.Document)
			}
			if tc.failAt != 0 {
				require.Equal(t, map[string]service.CanvasAsset{}, response.Data.Assets)
				require.Nil(t, response.Data.Inputs)
				w = httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/boards/"+id, nil))
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
				resolvedSource, resolvedDraft := store.board.Document.Nodes[0].ID, store.board.Document.Nodes[1].ID
				require.True(t, response.Data.Assets[resolvedSource].Available)
				require.True(t, response.Data.Inputs[resolvedDraft].References[0].Available)
				require.Equal(t, 1, store.creates+store.duplicates)
			} else if tc.body.Document != nil {
				require.True(t, response.Data.Assets[source].Available)
				require.True(t, response.Data.Inputs[draft].References[0].Available)
			}
		})
	}
}

func TestCanvasBoundSourceChangeIsReloadableConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for err, want := range map[error]int{
		service.ErrCanvasBoundSource: http.StatusConflict,
		service.ErrCanvasConflict:    http.StatusConflict,
		service.ErrCanvasInvalid:     http.StatusBadRequest,
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		canvasErr(c, err)
		require.Equal(t, want, w.Code, err.Error())
	}
}

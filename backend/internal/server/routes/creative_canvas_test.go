package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type canvasRouteStore struct {
	service.CreativeCanvasStore
	boards map[int64]map[string]service.CreativeCanvas
}

func (s *canvasRouteStore) List(_ context.Context, user int64) ([]service.CanvasSummary, error) {
	items := make([]service.CanvasSummary, 0, len(s.boards[user]))
	for _, board := range s.boards[user] {
		board.SetDocumentSummary(board.Document)
		items = append(items, board.CanvasSummary)
	}
	return items, nil
}

func (s *canvasRouteStore) Duplicate(_ context.Context, user int64, id, title string) (service.CreativeCanvas, error) {
	board, ok := s.boards[user][id]
	if !ok {
		return service.CreativeCanvas{}, service.ErrCanvasNotFound
	}
	if len(s.boards[user]) >= service.CanvasMaxBoards {
		return service.CreativeCanvas{}, service.ErrCanvasLimit
	}
	title, err := service.CanvasDuplicateTitle(board.Title, title)
	if err != nil {
		return service.CreativeCanvas{}, err
	}
	copy := service.CreativeCanvas{
		CanvasSummary: service.CanvasSummary{ID: uuid.NewString(), Title: title, Revision: 1},
		Document:      board.Document.Duplicate(), Attempts: []service.CanvasAttempt{},
	}
	copy.SetDocumentSummary(copy.Document)
	s.boards[user][copy.ID] = copy
	return copy, nil
}

func (s *canvasRouteStore) ResolveImages(_ context.Context, user int64, inputs []service.CanvasImage) (map[service.CanvasImage]bool, error) {
	available := map[service.CanvasImage]bool{}
	for _, in := range inputs {
		available[in] = user == 7 && in.Batch == "owned-img"
	}
	return available, nil
}

func (*canvasRouteStore) ReadJobs(context.Context, int64, []string) ([]service.VideoStudioJob, error) {
	return nil, nil
}

func TestCanvasDuplicateRouteAndSummary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	id, im, draft, child, clip, request := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	image := &service.CanvasImage{Route: service.ImageStudioWalletOwnerSlot, Batch: "owned-img", Item: "frame"}
	doc := service.CanvasDocument{Viewport: service.CanvasViewport{Zoom: 1}, Nodes: []service.CanvasNode{
		{ID: im, Kind: "image", Image: image, X: 12, Y: -3, Title: "private preview title"},
		{ID: draft, Kind: "video-draft", PinnedID: request, Prompt: "private preview prompt"},
		{ID: child, Kind: "video-draft"},
		{ID: clip, Kind: "video", VideoID: request},
		{ID: uuid.NewString(), Kind: service.CanvasNodeKindGroup, Width: 800, Height: 500, Color: "teal"},
	}, Edges: []service.CanvasEdge{
		{Source: im, Target: draft}, {Source: draft, Target: child, Role: service.CanvasEdgeRoleFirstFrame, TakeID: request},
		{Source: clip, Target: child, Role: service.CanvasEdgeRoleLastFrame},
	}}
	for range 24 {
		doc.Nodes = append(doc.Nodes, service.CanvasNode{ID: uuid.NewString(), Kind: "note", Title: "private note"})
	}
	require.NoError(t, doc.Validate())
	src := service.CreativeCanvas{CanvasSummary: service.CanvasSummary{ID: id, Title: "原始画布", Revision: 6}, Document: doc,
		Attempts: []service.CanvasAttempt{{NodeID: draft, RequestID: request}}}
	store := &canvasRouteStore{boards: map[int64]map[string]service.CreativeCanvas{7: {id: src}}}
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	router := gin.New()
	auth := router.Group("/api/v1", func(c *gin.Context) {
		if u, err := strconv.ParseInt(c.GetHeader("X-Test-User"), 10, 64); err == nil {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: u})
		}
	})
	registerCreativeCanvasRoutes(auth, handler.NewCreativeCanvasHandler(store, nil, nil, nil, cfg))
	call := func(method, path, user, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/v1/creative-canvases"+path, strings.NewReader(body))
		req.Header.Set("X-Test-User", user)
		router.ServeHTTP(w, req)
		return w
	}
	list := call(http.MethodGet, "", "7", "")
	require.Equal(t, http.StatusOK, list.Code)
	var collection struct {
		Data struct{ Items []service.CanvasSummary }
	}
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &collection))
	require.Len(t, collection.Data.Items, 1)
	summary := collection.Data.Items[0]
	require.Equal(t, len(doc.Nodes), summary.NodeCount)
	require.Equal(t, len(doc.Edges), summary.EdgeCount)
	require.Len(t, summary.PreviewNodes, 24)
	require.Equal(t, service.CanvasPreviewNode{Kind: "image", X: 12, Y: -3}, summary.PreviewNodes[0])
	require.NotContains(t, list.Body.String(), "private")
	require.NotContains(t, list.Body.String(), im)
	require.NotContains(t, list.Body.String(), image.Batch)

	path := "/" + id + "/duplicate"
	for _, tt := range []struct{ body, title string }{
		{"", "原始画布 (副本)"}, {"  \n", "原始画布 (副本)"},
		{`{"title":" \t "}`, "原始画布 (副本)"}, {`{"title":"  自定义  "}`, "自定义"},
	} {
		w := call(http.MethodPost, path, "7", tt.body)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		var res struct{ Data service.CreativeCanvas }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		b := res.Data
		require.Equal(t, tt.title, b.Title)
		require.NotEqual(t, id, b.ID)
		require.EqualValues(t, 1, b.Revision)
		require.NotNil(t, b.Attempts, "empty JSON array, not null")
		require.Empty(t, b.Attempts)
		require.NoError(t, b.Document.Validate())
		ids := map[string]string{}
		for i, original := range doc.Nodes {
			n := b.Document.Nodes[i]
			require.True(t, service.CanvasID(n.ID))
			require.NotEqual(t, original.ID, n.ID)
			ids[original.ID] = n.ID
			original.ID, original.PinnedID = n.ID, ""
			require.Equal(t, original, n)
		}
		for i, edge := range doc.Edges {
			edge.Source, edge.Target, edge.TakeID = ids[edge.Source], ids[edge.Target], ""
			require.Equal(t, edge, b.Document.Edges[i])
		}
		require.True(t, b.Assets[ids[im]].Available)
		require.Equal(t, image, b.Inputs[ids[child]].Image)
		require.False(t, b.Inputs[ids[child]].LastFrame.Available)
		require.Equal(t, request, b.Inputs[ids[child]].LastFrame.VideoID)
		require.NotSame(t, image, store.boards[7][b.ID].Document.Nodes[0].Image)
	}
	require.Equal(t, request, store.boards[7][id].Document.Nodes[1].PinnedID)
	require.Equal(t, request, store.boards[7][id].Document.Edges[1].TakeID)
	require.Equal(t, http.StatusUnauthorized, call(http.MethodPost, path, "", "").Code)
	require.Equal(t, http.StatusNotFound, call(http.MethodPost, path, "8", "").Code)
	require.Equal(t, http.StatusNotFound, call(http.MethodPost, "/"+uuid.NewString()+"/duplicate", "7", "").Code)
	for _, body := range []string{`{"url":"secret"}`, `{} {}`, `null`, `{"title":42}`, `{"title":"` + strings.Repeat("镜", 101) + `"}`} {
		require.Equal(t, http.StatusBadRequest, call(http.MethodPost, path, "7", body).Code, body)
	}
	for len(store.boards[7]) < service.CanvasMaxBoards {
		require.Equal(t, http.StatusCreated, call(http.MethodPost, path, "7", "").Code)
	}
	require.Equal(t, http.StatusUnprocessableEntity, call(http.MethodPost, path, "7", "").Code)
	cfg.Gateway.CreativeCanvasEnabled = false
	require.Equal(t, http.StatusNotFound, call(http.MethodPost, path, "7", "").Code)
}

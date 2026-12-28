package routes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func canvasDirectorRoutes(h *handler.CreativeCanvasHandler) func(method, path, user, body string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := r.Group("/api/v1", func(c *gin.Context) {
		if u, err := strconv.ParseInt(c.GetHeader("X-Test-User"), 10, 64); err == nil {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: u})
		}
	})
	registerCreativeCanvasRoutes(auth, h)
	return func(method, path, user, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/v1/creative-canvases"+path, strings.NewReader(body))
		req.Header.Set("X-Test-User", user)
		r.ServeHTTP(w, req)
		return w
	}
}

func TestCanvasDirectorCapabilitiesRouteAndFlags(t *testing.T) {
	for _, tc := range []struct {
		name               string
		canvas, playground bool
		user               string
		status             int
	}{
		{"both disabled", false, false, "7", 404},
		{"only playground", false, true, "7", 404},
		{"only canvas", true, false, "7", 200},
		{"both enabled", true, true, "7", 200},
		{"anonymous", true, true, "", 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{Gateway: config.GatewayConfig{CreativeCanvasEnabled: tc.canvas, PlaygroundEnabled: tc.playground}}
			call := canvasDirectorRoutes(handler.NewCreativeCanvasHandler(nil, nil, nil, nil, cfg))
			w := call(http.MethodGet, "/director/capabilities", tc.user, "")
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
			if tc.status != http.StatusOK {
				return
			}
			var result struct{ Data json.RawMessage }
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.JSONEq(t, fmt.Sprintf(`{
				"enabled":%t,"playground_enabled":%t,"wallet_enabled":false,"funding_source":"group_key",
				"bonus_balance_allowed":true,"default_model":"","rate_multiplier":0,"currency":"",
				"max_shots":8,"min_shots":1,"max_anchors":6,
				"max_nodes_per_board":160,"max_edges_per_board":320,
				"presets":[
					{"id":"cinematic","label":"电影叙事","default_shots":4,"hint":"电影宽银幕质感、明确景别切换、流畅运镜与光影氛围"},
					{"id":"commercial","label":"产品短片","default_shots":4,"hint":"节奏明快、特写与场景交替、高质感商业棚拍布光"},
					{"id":"anime","label":"动画分镜","default_shots":6,"hint":"二次元/动画电影构图、表现力强、角色服装与发色严格统一"},
					{"id":"vlog","label":"情绪短片","default_shots":3,"hint":"自然手持氛围、温柔自然光、细腻生活细节与情绪留白"},
					{"id":"comic_drama","label":"AI 漫剧","default_shots":6,"hint":"9:16 竖屏漫剧/动态漫画节奏、前 3 秒强冲突钩子、多景别表情特写切换、角色与场景画风严格锁定"},
					{"id":"short_drama","label":"竖屏短剧","default_shots":6,"hint":"9:16 真人影视质感竖屏短剧、紧凑戏剧冲突与正反打对话构图、自然电影布光与情绪张力"}
				]
			}`, tc.canvas && tc.playground, tc.playground), string(result.Data))
		})
	}
	call := canvasDirectorRoutes(handler.NewCreativeCanvasHandler(nil, nil, nil, nil, nil))
	w := call(http.MethodGet, "/director/capabilities", "7", "")
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
}

type canvasStoryboardRouteStore struct {
	canvasRouteStore
	saves int
}

func TestCanvasDirectorPatchRouteRequiresEnabledOwnedBoard(t *testing.T) {
	id, nodeID := uuid.NewString(), uuid.NewString()
	store := &canvasStoryboardRouteStore{canvasRouteStore: canvasRouteStore{
		boards: map[int64]map[string]service.CreativeCanvas{7: {id: {
			CanvasSummary: service.CanvasSummary{ID: id, Title: "原画布", Revision: 1},
			Document: service.CanvasDocument{Viewport: service.CanvasViewport{Zoom: 1},
				Nodes: []service.CanvasNode{{ID: nodeID, Kind: "video-draft", Title: "未修改"}}, Edges: []service.CanvasEdge{}},
			Attempts: []service.CanvasAttempt{},
		}}},
	}}
	cfg := &config.Config{Gateway: config.GatewayConfig{CreativeCanvasEnabled: true}}
	call := canvasDirectorRoutes(handler.NewCreativeCanvasHandler(store, nil, nil, nil, cfg))
	path := "/" + id + "/director/patch"
	body := fmt.Sprintf(`{"revision":1,"graph_version":3,"updates":[{"node_id":%q,"title":"已调优"}]}`, nodeID)
	for _, tc := range []struct {
		name, path, user string
		status           int
	}{
		{"unauthenticated", path, "", http.StatusUnauthorized},
		{"foreign board", path, "8", http.StatusNotFound},
		{"unknown board", "/" + uuid.NewString() + "/director/patch", "7", http.StatusNotFound},
		{"invalid UUID", "/bad-id/director/patch", "7", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := call(http.MethodPost, tc.path, tc.user, body)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		})
	}
	cfg.Gateway.CreativeCanvasEnabled = false
	w := call(http.MethodPost, path, "7", body)
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	require.Zero(t, store.saves)

	cfg.Gateway.CreativeCanvasEnabled = true
	w = call(http.MethodPost, path, "7", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String(), "layout and text edits do not require Playground")
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	var result struct {
		Data struct {
			Canvas  service.CreativeCanvas
			Applied json.RawMessage
		}
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.EqualValues(t, 2, result.Data.Canvas.Revision)
	require.Equal(t, "已调优", result.Data.Canvas.Document.Nodes[0].Title)
	require.JSONEq(t, fmt.Sprintf(`{"updated_node_ids":[%q],"created_anchor_ids":[],"created_shot_ids":[],"edge_count":0}`, nodeID), string(result.Data.Applied))
	require.Equal(t, http.StatusConflict, call(http.MethodPost, path, "7", body).Code)
	require.Equal(t, 1, store.saves)
}

func (s *canvasStoryboardRouteStore) Get(_ context.Context, user int64, id string) (service.CreativeCanvas, error) {
	b, ok := s.boards[user][id]
	if !ok {
		return service.CreativeCanvas{}, service.ErrCanvasNotFound
	}
	return b, nil
}

func (s *canvasStoryboardRouteStore) Save(ctx context.Context, user int64, id string, update service.CanvasUpdate) error {
	b, err := s.Get(ctx, user, id)
	if err != nil {
		return err
	}
	if update.Revision != b.Revision {
		return service.ErrCanvasConflict
	}
	b.Document, b.Title = update.Document, update.Title
	b.Revision++
	b.UpdatedAt = time.Now().UTC()
	b.SetDocumentSummary(b.Document)
	s.boards[user][id] = b
	s.saves++
	return nil
}

func TestCanvasStoryboardRouteRequiresOwnedBoard(t *testing.T) {
	id := uuid.NewString()
	store := &canvasStoryboardRouteStore{canvasRouteStore: canvasRouteStore{
		boards: map[int64]map[string]service.CreativeCanvas{7: {id: {
			CanvasSummary: service.CanvasSummary{ID: id, Title: "旧画布", Revision: 1},
			Document:      service.CanvasDocument{Viewport: service.CanvasViewport{Zoom: 1}, Nodes: []service.CanvasNode{}, Edges: []service.CanvasEdge{}},
			Attempts:      []service.CanvasAttempt{},
		}}},
	}}
	cfg := &config.Config{Gateway: config.GatewayConfig{CreativeCanvasEnabled: true}}
	call := canvasDirectorRoutes(handler.NewCreativeCanvasHandler(store, nil, nil, nil, cfg))
	const body = `{"revision":1,"graph_version":3,"title":"分镜组","shots":[{"title":"开场"}]}`
	path := "/" + id + "/storyboard"
	for _, tc := range []struct {
		name, path, user string
		status           int
	}{
		{"unauthenticated", path, "", 401},
		{"foreign board", path, "8", 404},
		{"unknown board", "/" + uuid.NewString() + "/storyboard", "7", 404},
		{"invalid board ID", "/not-a-uuid/storyboard", "7", 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := call(http.MethodPost, tc.path, tc.user, body)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		})
	}
	cfg.Gateway.CreativeCanvasEnabled = false
	require.Equal(t, http.StatusNotFound, call(http.MethodPost, path, "7", body).Code)
	require.Zero(t, store.saves)
	cfg.Gateway.CreativeCanvasEnabled = true
	w := call(http.MethodPost, path, "7", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String(), "document compilation does not require Playground")
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	var result struct {
		Data struct {
			Canvas  service.CreativeCanvas
			Created service.CanvasStoryboardCreated
		}
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	b, created := result.Data.Canvas, result.Data.Created
	require.Equal(t, "旧画布", b.Title)
	require.EqualValues(t, 2, b.Revision)
	require.NotZero(t, b.UpdatedAt)
	require.Len(t, b.Document.Nodes, 2)
	require.Equal(t, "分镜组", b.Document.Nodes[0].Title)
	require.Equal(t, b.Document.Nodes[0].ID, created.GroupID)
	require.Equal(t, []string{b.Document.Nodes[1].ID}, created.ShotNodeIDs)
	require.NotNil(t, created.AnchorNodeIDs)
	require.Empty(t, created.AnchorNodeIDs)
	require.Zero(t, created.EdgeCount)
	require.Equal(t, 1, store.saves)

	w = call(http.MethodGet, "/"+id, "7", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var existing struct{ Data service.CreativeCanvas }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &existing))
	wantExisting := b
	wantExisting.UpdatedAt = store.boards[7][id].UpdatedAt
	require.Equal(t, wantExisting, existing.Data, "GET returns the same board with the persisted timestamp")
}

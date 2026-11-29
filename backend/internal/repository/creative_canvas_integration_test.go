//go:build integration

package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCreativeCanvasJWTPostgresJourney(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	db := integrationDB
	users := NewUserRepository(client, db)
	u := mustCreateUser(t, client, &service.User{Balance: 5})
	cleanupCommittedFixture(t, `DELETE FROM users WHERE id = $1`, u.ID)
	other := mustCreateUser(t, client, &service.User{Balance: 5})
	cleanupCommittedFixture(t, `DELETE FROM users WHERE id = $1`, other.ID)
	cfg := &config.Config{}
	cfg.JWT.Secret = uuid.NewString()
	cfg.JWT.ExpireHour = 1
	cfg.Gateway.CreativeCanvasEnabled = true
	auth := service.NewAuthService(client, users, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	us := service.NewUserService(users, nil, nil, nil)
	token := func(id int64) string {
		x, e := users.GetByID(ctx, id)
		require.NoError(t, e)
		s, e := auth.GenerateToken(ctx, x)
		require.NoError(t, e)
		return s
	}
	me, them := token(u.ID), token(other.ID)
	store := NewCreativeCanvasRepository(db)
	h := handler.NewCreativeCanvasHandler(store, nil, nil, nil, cfg)
	router := gin.New()
	g := router.Group("/boards", gin.HandlerFunc(middleware.NewJWTAuthMiddleware(auth, us, nil, nil)))
	g.GET("", h.List)
	g.POST("", h.Create)
	g.GET("/:id", h.Get)
	g.PUT("/:id", h.Put)
	g.DELETE("/:id", h.Delete)
	g.POST("/:id/nodes/:node/attempts", h.Bind)
	call := func(method, path, session string, data any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if data != nil {
			require.NoError(t, json.NewEncoder(&buf).Encode(data))
		}
		req := httptest.NewRequest(method, "/boards"+path, &buf)
		req.Header.Set("Content-Type", "application/json")
		if session != "" {
			req.Header.Set("Authorization", "Bearer "+session)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	board := func(w *httptest.ResponseRecorder) service.CreativeCanvas {
		require.Equal(t, 200, w.Code, w.Body.String())
		var out struct {
			Data service.CreativeCanvas `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out.Data
	}
	require.Equal(t, 401, call("GET", "", "", nil).Code)
	cfg.Gateway.CreativeCanvasEnabled = false
	require.Equal(t, 404, call("GET", "", me, nil).Code)
	cfg.Gateway.CreativeCanvasEnabled = true
	require.Equal(t, 400, call("POST", "", me, map[string]any{"title": "mine", "user_id": other.ID}).Code)
	b := board(call("POST", "", me, map[string]string{"title": "镜头实验"}))
	id := "/" + b.ID
	requestWith := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("PUT", "/boards"+id, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+me)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 400, requestWith(`{"revision":1,"title":"镜头","document":{"viewport":{"x":0,"y":0,"zoom":1},"nodes":[{"id":"`+uuid.NewString()+`","kind":"note","x":0,"y":0,"url":"https://example.invalid/private"}],"edges":[]}}`).Code)
	require.Equal(t, 400, requestWith(`{"title":"x","revision":1,"document":{}} {}`).Code)
	require.Equal(t, 413, requestWith(`{"title":"`+strings.Repeat("x", service.CanvasBodyLimit+1)+`"}`).Code)
	require.Equal(t, 409, call("DELETE", id+"?revision=2", me, nil).Code)

	im, a, z := uuid.NewString(), uuid.NewString(), uuid.NewString()
	imageGroup := mustCreateGroup(t, client, &service.Group{Name: "Canvas Images " + uuid.NewString()})
	cleanupCommittedFixture(t, `DELETE FROM groups WHERE id = $1`, imageGroup.ID)
	cleanupCommittedFixture(t, `DELETE FROM batch_image_jobs WHERE user_id = $1`, u.ID)
	cleanupCommittedFixture(t, `DELETE FROM batch_image_jobs WHERE user_id = $1`, other.ID)
	src := service.CanvasImage{Route: 0, Batch: "board_" + uuid.NewString(), Item: "cover", Index: 1}
	batch := func(user int64, ref service.CanvasImage) {
		_, e := db.ExecContext(ctx, `INSERT INTO batch_image_jobs(batch_id,user_id,api_key_id,studio_group_id,provider,model,status,item_count,currency) VALUES($1,$2,0,$3,'openai','fixture','completed',1,'USD')`, ref.Batch, user, imageGroup.ID)
		require.NoError(t, e)
		_, e = db.ExecContext(ctx, `INSERT INTO batch_image_items(job_id,custom_id,status,request_hash,image_count) VALUES($1,$2,'success','fixture',2)`, ref.Batch, ref.Item)
		require.NoError(t, e)
	}
	batch(u.ID, src)
	d := service.CanvasDocument{Viewport: service.CanvasViewport{X: 0, Y: -82, Zoom: .7}, Nodes: []service.CanvasNode{{ID: im, Kind: "image", Image: &src}, {ID: a, Kind: "video-draft", Prompt: "推近", X: 420}, {ID: z, Kind: "video-draft", Prompt: "静止", X: 420, Y: 240}}, Edges: []service.CanvasEdge{{Source: im, Target: a}, {Source: im, Target: z}}}
	save := func(doc service.CanvasDocument, rev int64) *httptest.ResponseRecorder {
		return call("PUT", id, me, service.CanvasUpdate{Title: b.Title, Revision: rev, Document: doc})
	}
	foreign := src
	foreign.Batch = "other_" + uuid.NewString()
	batch(other.ID, foreign)
	d.Nodes[0].Image = &foreign
	require.Equal(t, 422, save(d, 1).Code)
	wrong := src
	wrong.Index = 2
	d.Nodes[0].Image = &wrong
	require.Equal(t, 422, save(d, 1).Code)
	wrong = src
	wrong.Route = 91
	require.Equal(t, 422, save(d, 1).Code)
	archive := src
	archive.Batch = "archive_" + uuid.NewString()
	batch(u.ID, archive)
	_, e := db.ExecContext(ctx, `UPDATE batch_image_items SET provider_source_object='cos-jsonl:v1:1' WHERE job_id=$1`, archive.Batch)
	require.NoError(t, e)
	d.Nodes[0].Image = &archive
	require.Equal(t, 422, save(d, 1).Code)
	d.Nodes[0].Image = &src
	b = board(save(d, 1))
	require.Equal(t, int64(2), b.Revision)
	require.True(t, b.Assets[im].Available)
	require.Equal(t, d.Viewport, b.Document.Viewport)
	require.Equal(t, 409, save(d, 1).Code)
	require.Equal(t, 404, call("GET", id, them, nil).Code)
	require.Equal(t, 404, call("DELETE", id+"?revision=2", them, nil).Code)
	require.NotContains(t, call("GET", "", them, nil).Body.String(), b.ID)
	bind := func(node, request, session string, rev int64) *httptest.ResponseRecorder {
		return call("POST", id+"/nodes/"+node+"/attempts", session, map[string]any{"request_id": request, "revision": rev})
	}
	r1, r2 := uuid.NewString(), uuid.NewString()
	require.Equal(t, 409, bind(a, r1, me, 1).Code)
	require.Equal(t, 404, bind(a, r1, them, 2).Code)
	require.Equal(t, 200, bind(z, r2, me, 2).Code)
	require.Equal(t, 200, bind(a, r1, me, 2).Code)
	require.Equal(t, 200, bind(a, r1, me, 2).Code)
	require.Equal(t, 409, bind(z, r1, me, 2).Code)
	require.Equal(t, 404, bind(im, uuid.NewString(), me, 2).Code)
	b = board(call("GET", id, me, nil))
	require.Len(t, b.Attempts, 2)
	require.Nil(t, b.Attempts[0].Job)
	d.Nodes[1].PinnedID = r2
	require.Equal(t, 400, save(d, 2).Code)
	d.Nodes[1].PinnedID = ""
	otherSource := src
	otherSource.Batch = "ours_" + uuid.NewString()
	batch(u.ID, otherSource)
	d.Nodes[0].Image = &otherSource
	require.Equal(t, 409, save(d, 2).Code, "a bound source change is a reloadable conflict")
	d.Nodes[0].Image = &src
	_, e = db.ExecContext(ctx, `UPDATE batch_image_jobs SET output_expires_at=now()-interval '1 minute' WHERE batch_id=$1`, src.Batch)
	require.NoError(t, e)
	d.Nodes[0].X = 95
	b = board(save(d, 2))
	require.False(t, b.Assets[im].Available)
	require.Equal(t, 422, bind(a, uuid.NewString(), me, b.Revision).Code)
	require.Len(t, b.Document.Nodes, 3)
	require.Equal(t, 409, call("DELETE", id+"?revision=2", me, nil).Code)
	var money float64
	var jobs, keys int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT balance,(SELECT count(*) FROM video_studio_jobs WHERE user_id=$1),(SELECT count(*) FROM api_keys WHERE user_id=$1) FROM users WHERE id=$1`, u.ID).Scan(&money, &jobs, &keys))
	require.Equal(t, 5., money)
	require.Zero(t, jobs)
	require.Zero(t, keys)
	// Two tabs at the same revision: one write wins, the other sees a conflict, never silent last-writer-wins.
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, title := range []string{"分支甲", "分支乙"} {
		wg.Add(1)
		go func(title string) {
			defer wg.Done()
			errs <- store.Save(context.Background(), u.ID, b.ID, service.CanvasUpdate{Title: title, Revision: b.Revision, Document: d})
		}(title)
	}
	wg.Wait()
	close(errs)
	ok, conflict := 0, 0
	for err := range errs {
		switch err {
		case nil:
			ok++
		case service.ErrCanvasConflict:
			conflict++
		default:
			t.Fatal(err)
		}
	}
	require.Equal(t, 1, ok)
	require.Equal(t, 1, conflict)
	require.Equal(t, 200, call("DELETE", id+"?revision=4", me, nil).Code)
	require.Equal(t, 404, call("GET", id, me, nil).Code)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM batch_image_jobs WHERE batch_id=$1`, src.Batch).Scan(&count))
	require.Equal(t, 1, count)
}

func TestCreativeCanvasV3TemplateAndDuplicatePostgres(t *testing.T) {
	ctx := t.Context()
	owner := mustCreateUser(t, testEntClient(t), &service.User{Balance: 5})
	cleanupCommittedFixture(t, `DELETE FROM users WHERE id = $1`, owner.ID)
	store := NewCreativeCanvasRepository(integrationDB)
	const version = service.CanvasExtensionVersion
	source, draft, group := uuid.NewString(), uuid.NewString(), uuid.NewString()
	doc := service.CanvasDocument{
		Viewport: service.CanvasViewport{Zoom: 1},
		Nodes: []service.CanvasNode{
			{ID: source, Kind: "video-draft", Title: "Opening"},
			{ID: draft, Kind: "video-draft", Title: "Next shot"},
			{ID: group, Kind: service.CanvasNodeKindGroup, Width: 800, Height: 400, Color: "teal"},
		},
		Edges: []service.CanvasEdge{{Source: source, Target: draft, Role: service.CanvasEdgeRoleFirstFrame}},
	}
	create := service.CanvasCreate{Title: "Storyboard", GraphVersion: version - 1, Document: &doc}
	_, err := store.Create(ctx, owner.ID, create)
	require.ErrorIs(t, err, service.ErrCanvasConflict)
	boards, err := store.List(ctx, owner.ID)
	require.NoError(t, err)
	require.Empty(t, boards, "invalid template must not leave an empty board")
	create.GraphVersion = version
	b, err := store.Create(ctx, owner.ID, create)
	require.NoError(t, err)
	persisted, err := store.Get(ctx, owner.ID, b.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, persisted.Revision)
	require.Equal(t, doc, persisted.Document)
	require.Equal(t, []service.CanvasPreviewEdge{{Source: 0, Target: 1}}, persisted.PreviewEdges)
	receipt := uuid.NewString()
	require.ErrorIs(t, store.Bind(ctx, owner.ID, b.ID, draft, receipt, b.Revision, version-1), service.ErrCanvasConflict)
	require.NoError(t, store.Bind(ctx, owner.ID, b.ID, draft, receipt, b.Revision, version))
	trimmed := doc
	trimmed.Nodes, trimmed.Edges = doc.Nodes[1:], []service.CanvasEdge{}
	write := service.CanvasUpdate{Title: b.Title, Revision: b.Revision, GraphVersion: version, Document: trimmed}
	require.ErrorIs(t, store.Save(ctx, owner.ID, b.ID, write), service.ErrCanvasBoundSource)
	write.Document, write.GraphVersion = doc, version-1
	require.ErrorIs(t, store.Save(ctx, owner.ID, b.ID, write), service.ErrCanvasConflict)
	copyBoard, err := store.Duplicate(ctx, owner.ID, b.ID, "Second cut")
	require.NoError(t, err)
	copyBoard, err = store.Get(ctx, owner.ID, copyBoard.ID)
	require.NoError(t, err)
	require.Empty(t, copyBoard.Attempts)
	require.Len(t, copyBoard.Document.Nodes, len(doc.Nodes))
	for i, n := range copyBoard.Document.Nodes {
		require.NotEqual(t, doc.Nodes[i].ID, n.ID)
	}
	require.Equal(t, []service.CanvasEdge{{Source: copyBoard.Document.Nodes[0].ID, Target: copyBoard.Document.Nodes[1].ID, Role: service.CanvasEdgeRoleFirstFrame}}, copyBoard.Document.Edges)
	persisted, err = store.Get(ctx, owner.ID, b.ID)
	require.NoError(t, err)
	require.Equal(t, b.Revision, persisted.Revision)
	require.Equal(t, doc, persisted.Document)
	require.Len(t, persisted.Attempts, 1)
	require.Equal(t, receipt, persisted.Attempts[0].RequestID)
}

func canvasWalletTestRouter(t *testing.T) (*gin.Engine, *service.User, *service.Group, service.CreativeCanvasStore, service.VideoStudioStore) {
	t.Helper()
	ctx := t.Context()
	db := integrationDB
	client := testEntClient(t)
	users := NewUserRepository(client, db)
	u := mustCreateUser(t, client, &service.User{Balance: 3})
	cleanupCommittedFixture(t, `DELETE FROM users WHERE id = $1`, u.ID)
	group := mustCreateGroup(t, client, &service.Group{Name: "Camera variants " + uuid.NewString(), Platform: service.PlatformOpenAI, IsExclusive: true, RateMultiplier: 1, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{service.MuseVideoModel}}})
	cleanupCommittedFixture(t, `DELETE FROM groups WHERE id = $1`, group.ID)
	_, err := db.ExecContext(ctx, `UPDATE groups SET allow_image_generation=true WHERE id=$1`, group.ID)
	require.NoError(t, err)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.JWT.Secret = uuid.NewString()
	cfg.Gateway.CreativeCanvasEnabled = true
	cfg.Gateway.VideoStudioMuseGroupID = group.ID
	cfg.Gateway.VideoStudioShareConfiguredGroups = true
	cfg.JWT.ExpireHour = 1
	keys := service.NewAPIKeyService(NewAPIKeyRepository(client, db), users, NewGroupRepository(client, db), nil, nil, nil, cfg)
	gw := service.NewOpenAIGatewayService(nil, nil, nil, users, nil, nil, NewGatewayCache(integrationRedis), cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(gw.CloseOpenAIWSPool)
	store := NewCreativeCanvasRepository(db)
	h := handler.NewCreativeCanvasHandler(store, keys, gw, nil, cfg)
	route := gin.New()
	route.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: u.ID}) })
	route.GET("/:id", h.Get)
	route.PUT("/:id", h.Put)
	route.POST("/:id/nodes/:node/attempts", h.Bind)
	return route, u, group, store, keys.VideoStudioStore()
}

func TestCreativeCanvasSimultaneousReceiptsStayOnTheirBranches(t *testing.T) {
	ctx := t.Context()
	route, u, group, store, jobs := canvasWalletTestRouter(t)
	b, e := store.Create(ctx, u.ID, service.CanvasCreate{Title: "镜头比对"})
	require.NoError(t, e)
	a, z := uuid.NewString(), uuid.NewString()
	b.Document.Nodes = []service.CanvasNode{{ID: a, Kind: "video-draft"}, {ID: z, Kind: "video-draft"}}
	require.NoError(t, store.Save(ctx, u.ID, b.ID, service.CanvasUpdate{Title: b.Title, Revision: 1, Document: b.Document}))
	s1, s2, s3 := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, p := range [][2]string{{a, s1}, {a, s2}, {z, s3}} {
		require.NoError(t, store.Bind(ctx, u.ID, b.ID, p[0], p[1], 2, 0))
	}
	read := func() service.CreativeCanvas {
		w := httptest.NewRecorder()
		route.ServeHTTP(w, httptest.NewRequest("GET", "/"+b.ID, nil))
		require.Equal(t, 200, w.Code, w.Body.String())
		var d struct{ Data service.CreativeCanvas }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &d))
		return d.Data
	}
	// The studio writer, not the board, materializes results in reverse order. No provider is configured.
	for _, id := range []string{s3, s2, s1} {
		inserted, e := jobs.ClaimVideoStudioJob(ctx, service.VideoStudioJob{ID: id, UserID: u.ID, KeyID: 0, GroupID: group.ID, Model: service.MuseVideoModel, Seconds: 6, Size: "16:9", Fingerprint: "local"})
		require.NoError(t, e)
		require.True(t, inserted)
		require.NoError(t, jobs.UpdateVideoStudioJob(ctx, u.ID, id, "test-only-"+id, "completed", false))
		board := read()
		for _, x := range board.Attempts {
			if x.RequestID == id {
				require.NotNil(t, x.Job)
				require.Equal(t, id, x.Job.ID)
				if id == s3 {
					require.Equal(t, z, x.NodeID)
				} else {
					require.Equal(t, a, x.NodeID)
				}
			}
		}
	}
	b.Document.Nodes[0].PinnedID = s1
	b.Document.Nodes = append(b.Document.Nodes, service.CanvasNode{Kind: "video", ID: uuid.NewString(), VideoID: s3})
	var data bytes.Buffer
	require.NoError(t, json.NewEncoder(&data).Encode(service.CanvasUpdate{Title: b.Title, Revision: 2, Document: b.Document}))
	w := httptest.NewRecorder()
	route.ServeHTTP(w, httptest.NewRequest("PUT", "/"+b.ID, &data))
	require.Equal(t, 200, w.Code, w.Body.String())
	again := read()
	require.Equal(t, s1, again.Document.Nodes[0].PinnedID)
	require.True(t, again.Assets[b.Document.Nodes[2].ID].Available)
	require.Len(t, again.Attempts, 3)
	// A recorded association is not permission to submit from an out-of-date tab.
	require.ErrorIs(t, store.Bind(ctx, u.ID, b.ID, a, s1, 2, 0), service.ErrCanvasConflict)
	require.NoError(t, store.Bind(ctx, u.ID, b.ID, a, s1, again.Revision, 0))
	require.NoError(t, store.Remove(ctx, u.ID, b.ID, 3))
	_, err := jobs.FindVideoStudioJob(ctx, u.ID, s3)
	require.NoError(t, err)
}

// Uses stored, offline studio receipts; the canvas never submits jobs or retrieves a media file.
func TestCreativeCanvasContinuationAuthorityAndLegacyEditor(t *testing.T) {
	ctx := t.Context()
	route, u, group, store, jobs := canvasWalletTestRouter(t)
	board, err := store.Create(ctx, u.ID, service.CanvasCreate{Title: "多镜分支"})
	require.NoError(t, err)
	a, b, c, clip, loose := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	v1, v2, other := uuid.NewString(), uuid.NewString(), uuid.NewString()
	doc := board.Document
	for _, id := range []string{a, b, c, loose} {
		doc.Nodes = append(doc.Nodes, service.CanvasNode{ID: id, Kind: "video-draft"})
	}
	req := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var data bytes.Buffer
		if body != nil {
			require.NoError(t, json.NewEncoder(&data).Encode(body))
		}
		w := httptest.NewRecorder()
		route.ServeHTTP(w, httptest.NewRequest(method, "/"+board.ID+path, &data))
		return w
	}
	save := func(d service.CanvasDocument, rev int64, version int) *httptest.ResponseRecorder {
		return req("PUT", "", service.CanvasUpdate{Title: board.Title, Revision: rev, Document: d, GraphVersion: version})
	}
	bind := func(node, request string, rev int64, version int) *httptest.ResponseRecorder {
		return req("POST", "/nodes/"+node+"/attempts", map[string]any{"request_id": request, "revision": rev, "graph_version": version})
	}
	read := func() service.CreativeCanvas {
		t.Helper()
		w := req("GET", "", nil)
		require.Equal(t, 200, w.Code, w.Body.String())
		var d struct{ Data service.CreativeCanvas }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &d))
		return d.Data
	}
	require.Equal(t, 200, save(doc, 1, 0).Code) // A v1 board remains writable by its original client.
	for _, pair := range [][2]string{{a, v1}, {a, v2}, {loose, other}} {
		require.Equal(t, 200, bind(pair[0], pair[1], 2, 0).Code)
		ok, e := jobs.ClaimVideoStudioJob(ctx, service.VideoStudioJob{ID: pair[1], UserID: u.ID, KeyID: 0, GroupID: group.ID, Model: service.MuseVideoModel, Seconds: 6, Size: "16:9", Fingerprint: "local-continuation"})
		require.NoError(t, e)
		require.True(t, ok)
		require.NoError(t, jobs.UpdateVideoStudioJob(ctx, u.ID, pair[1], "fixture-"+pair[1], "completed", false))
	}
	doc.Nodes = append(doc.Nodes, service.CanvasNode{ID: clip, Kind: "video", VideoID: v2})
	doc.Edges = []service.CanvasEdge{{Source: a, Target: b, TakeID: other}, {Source: b, Target: c}}
	require.Equal(t, 400, save(doc, 2, 2).Code, "a completed take from a sibling is not a take of the parent")
	doc.Edges[0].TakeID = uuid.NewString()
	require.Equal(t, 422, save(doc, 2, 2).Code, "a missing media reference cannot be attached")
	otherOwner := mustCreateUser(t, testEntClient(t), &service.User{Balance: 5})
	cleanupCommittedFixture(t, `DELETE FROM users WHERE id = $1`, otherOwner.ID)
	foreign := uuid.NewString()
	inserted, e := jobs.ClaimVideoStudioJob(ctx, service.VideoStudioJob{ID: foreign, UserID: otherOwner.ID, KeyID: 0, GroupID: group.ID, Model: service.MuseVideoModel, Seconds: 6, Size: "16:9", Fingerprint: "other-local"})
	require.NoError(t, e)
	require.True(t, inserted)
	require.NoError(t, jobs.UpdateVideoStudioJob(ctx, otherOwner.ID, foreign, "offline-foreign", "completed", false))
	doc.Edges[0].TakeID = foreign
	require.Equal(t, 422, save(doc, 2, 2).Code, "another owner's completed video in the same group is not a source")
	doc.Edges[0].TakeID = v1
	require.Equal(t, 409, save(doc, 2, 0).Code)
	require.Equal(t, 200, save(doc, 2, 2).Code)
	view := read()
	require.Equal(t, v1, view.Inputs[c].VideoID)
	require.True(t, view.Inputs[c].Available)
	require.Equal(t, v1, view.Inputs[b].VideoID)
	legacy := doc
	legacy.Edges = []service.CanvasEdge{}
	require.Equal(t, 409, save(legacy, 3, 0).Code, "a stale editor must not remove unknown edges")
	request := uuid.NewString()
	require.Equal(t, 409, bind(c, request, 3, 0).Code, "old handoff must not bind as text-only")
	require.Equal(t, 409, bind(c, request, 2, 2).Code)
	require.Equal(t, 200, bind(c, request, 3, 2).Code)
	require.Equal(t, 200, bind(c, request, 3, 2).Code)
	t.Run("bound grandchild cannot lose its first media edge", func(t *testing.T) {
		withoutMedia := doc
		withoutMedia.Edges = doc.Edges[1:]
		require.Equal(t, 409, save(withoutMedia, 3, 2).Code)
		unchanged := read()
		require.EqualValues(t, 3, unchanged.Revision)
		require.Equal(t, v1, unchanged.Inputs[c].VideoID)
		require.True(t, unchanged.Inputs[c].Available)
	})
	doc.Nodes[0].PinnedID = v2
	require.Equal(t, 200, save(doc, 3, 2).Code)
	require.Equal(t, v1, read().Inputs[c].VideoID, "changing the parent preview must not switch descendant media")
	doc.Edges[0].TakeID = v2
	require.Equal(t, 409, save(doc, 4, 2).Code, "already bound grandchild keeps its original input")
	doc.Edges[0].TakeID = v1
	next := uuid.NewString()
	doc.Nodes = append(doc.Nodes, service.CanvasNode{ID: next, Kind: "video-draft"})
	doc.Edges = append(doc.Edges, service.CanvasEdge{Source: clip, Target: next})
	require.Equal(t, 200, save(doc, 4, 2).Code)
	require.Equal(t, v2, read().Inputs[next].VideoID)
	// Expire only the first version; the new imported-video branch keeps its own grant.
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_studio_jobs SET created_at=now()-interval '1 year' WHERE user_id=$1 AND id=$2`, u.ID, v1)
	require.NoError(t, err)
	view = read()
	require.False(t, view.Inputs[c].Available)
	require.True(t, view.Inputs[next].Available)
	require.Equal(t, v1, view.Inputs[c].VideoID)
	require.Equal(t, 422, bind(c, uuid.NewString(), 5, 2).Code)
	// Even an already bound request cannot bypass revocation. The canvas writes no ledger/charged job.
	require.Equal(t, 422, bind(c, request, 5, 2).Code)
	_, err = integrationDB.ExecContext(ctx, `UPDATE groups SET allow_image_generation=false WHERE id=$1`, group.ID)
	require.NoError(t, err)
	require.False(t, read().Inputs[next].Available)
	require.Equal(t, 422, bind(next, uuid.NewString(), 5, 2).Code, "an existing continuation cannot bypass loss of its studio grant")
	var jobCount, attemptCount int
	var balance float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT balance,(SELECT count(*) FROM video_studio_jobs WHERE user_id=$1),(SELECT count(*) FROM creative_canvas_attempts WHERE user_id=$1) FROM users WHERE id=$1`, u.ID).Scan(&balance, &jobCount, &attemptCount))
	require.Equal(t, 3., balance)
	require.Equal(t, 3, jobCount)
	require.Equal(t, 4, attemptCount)
}

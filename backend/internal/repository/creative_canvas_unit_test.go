//go:build unit

package repository

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func newCanvasSQLMock(t *testing.T) (service.CreativeCanvasStore, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, mock.ExpectationsWereMet())
		_ = db.Close()
	})
	return NewCreativeCanvasRepository(db), mock
}

const canvasSelectDocument = `SELECT ` + boardFields + `,document FROM creative_canvases WHERE user_id=$1 AND id=$2`
const canvasSelectBindings = `SELECT request_id::text,node_id::text,source_image FROM creative_canvas_attempts WHERE user_id=$1 AND canvas_id=$2`

func canvasTestBoardRows(t *testing.T, id, title string, doc service.CanvasDocument) *sqlmock.Rows {
	t.Helper()
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	return sqlmock.NewRows([]string{"id", "title", "revision", "updated_at", "document"}).AddRow(id, title, 2, time.Now(), raw)
}

func TestCanvasRepositoryListProjectsOnlySmallCoordinatePreviews(t *testing.T) {
	store, mock := newCanvasSQLMock(t)
	doc := emptyBoard().Document
	for i := range 30 {
		doc.Nodes = append(doc.Nodes, service.CanvasNode{ID: uuid.NewString(), Kind: "note", X: float64(i), Y: 40, Prompt: "private"})
	}
	doc.Nodes[0].Kind = "video-draft"
	doc.Edges = append(doc.Edges, service.CanvasEdge{Source: doc.Nodes[1].ID, Target: doc.Nodes[0].ID})
	rows := canvasTestBoardRows(t, uuid.NewString(), "Latest", doc)
	raw, err := json.Marshal(emptyBoard().Document)
	require.NoError(t, err)
	rows.AddRow(uuid.NewString(), "Empty", 1, time.Now(), raw)
	mock.ExpectQuery(`SELECT ` + boardFields + `,document FROM creative_canvases WHERE user_id=$1 ORDER BY updated_at DESC,id`).WithArgs(7).WillReturnRows(rows)
	items, err := store.List(t.Context(), 7)
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, 30, items[0].NodeCount)
	require.Equal(t, 1, items[0].EdgeCount)
	require.Len(t, items[0].PreviewNodes, 24)
	require.Equal(t, []service.CanvasPreviewEdge{{Source: 1, Target: 0}}, items[0].PreviewEdges)
	require.Equal(t, service.CanvasPreviewNode{Kind: "note", X: 23, Y: 40}, items[0].PreviewNodes[23])
	require.Zero(t, items[1].NodeCount)
	require.Zero(t, items[1].EdgeCount)
	require.Empty(t, items[1].PreviewNodes)
	require.Empty(t, items[1].PreviewEdges)
	raw, err = json.Marshal(items)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private")
	require.NotContains(t, string(raw), doc.Nodes[0].ID)
}

type canvasDocumentArg struct{ doc service.CanvasDocument }

func (a *canvasDocumentArg) Match(v driver.Value) bool {
	raw, ok := v.(string)
	return ok && json.Unmarshal([]byte(raw), &a.doc) == nil
}

func TestCanvasRepositoryDuplicateUsesOwnerLockAndCopiesOnlyDocument(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		owner int64
		count int
		want  error
	}{
		{"owner below cap", 7, service.CanvasMaxBoards - 1, nil},
		{"owner at cap", 7, service.CanvasMaxBoards, service.ErrCanvasLimit},
		{"other owner", 8, 0, service.ErrCanvasNotFound},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			store, mock := newCanvasSQLMock(t)
			source, clone := uuid.NewString(), uuid.NewString()
			a, b, request := uuid.NewString(), uuid.NewString(), uuid.NewString()
			doc := emptyBoard().Document
			doc.Nodes = []service.CanvasNode{{ID: a, Kind: "video-draft", PinnedID: request}, {ID: b, Kind: "video-draft"}}
			doc.Edges = []service.CanvasEdge{{Source: a, Target: b, Role: service.CanvasEdgeRoleReference, TakeID: request}}
			mock.ExpectBegin()
			mock.ExpectQuery(`SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`).WithArgs(scenario.owner).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(scenario.owner))
			read := mock.ExpectQuery(canvasSelectDocument).WithArgs(scenario.owner, source)
			if scenario.owner == 7 {
				read.WillReturnRows(canvasTestBoardRows(t, source, "Original", doc))
				mock.ExpectQuery(`SELECT COUNT(*) FROM creative_canvases WHERE user_id=$1`).WithArgs(scenario.owner).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(scenario.count))
			} else {
				read.WillReturnRows(sqlmock.NewRows([]string{"id", "title", "revision", "updated_at", "document"}))
			}
			if scenario.want != nil {
				mock.ExpectRollback()
				_, err := store.Duplicate(t.Context(), scenario.owner, source, "")
				require.ErrorIs(t, err, scenario.want)
				return
			}
			var written canvasDocumentArg
			mock.ExpectQuery(`INSERT INTO creative_canvases(id,user_id,title,document) VALUES($1,$2,$3,$4::jsonb) RETURNING `+boardFields).
				WithArgs(sqlmock.AnyArg(), scenario.owner, "Original (副本)", &written).
				WillReturnRows(sqlmock.NewRows([]string{"id", "title", "revision", "updated_at"}).AddRow(clone, "Original (副本)", 1, time.Now()))
			mock.ExpectCommit()
			copy, err := store.Duplicate(t.Context(), scenario.owner, source, "")
			require.NoError(t, err)
			require.Equal(t, clone, copy.ID)
			require.Equal(t, written.doc, copy.Document)
			require.NoError(t, copy.Document.Validate())
			require.Equal(t, 2, copy.NodeCount)
			require.Empty(t, copy.Document.Nodes[0].PinnedID)
			require.NotEqual(t, a, copy.Document.Nodes[0].ID)
			require.Equal(t, service.CanvasEdge{Source: copy.Document.Nodes[0].ID, Target: copy.Document.Nodes[1].ID, Role: service.CanvasEdgeRoleReference}, copy.Document.Edges[0])
			require.Equal(t, []service.CanvasAttempt{}, copy.Attempts)
		})
	}
}

func TestCanvasLegacyBindingSnapshotsRemainReadableAndUnchanged(t *testing.T) {
	image := service.CanvasImage{Route: 1, Batch: "original", Item: "image", Index: 3}
	video := uuid.NewString()
	for _, tt := range []struct {
		input service.CanvasInput
		want  string
	}{
		{service.CanvasInput{}, `null`},
		{service.CanvasInput{Image: &image}, `{"route":1,"batchId":"original","itemId":"image","index":3}`},
		{service.CanvasInput{VideoID: video}, `{"video_id":"` + video + `"}`},
	} {
		original := service.CanvasDraftInput{CanvasInput: tt.input}
		data, err := canvasInputSnapshot(original, nil)
		require.NoError(t, err)
		require.JSONEq(t, tt.want, string(data))
		read, err := decodeCanvasInputSnapshot([]byte(tt.want))
		require.NoError(t, err)
		require.True(t, read.Equal(original))
	}
	read, err := decodeCanvasInputSnapshot(nil)
	require.NoError(t, err)
	require.True(t, read.Equal(service.CanvasDraftInput{}))
}

func TestCanvasBindStoresAllMediaAndKeepsRetryIdempotent(t *testing.T) {
	id, a, b, draft, take, request := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	photo := &service.CanvasImage{Batch: "batch", Item: "first"}
	doc := emptyBoard().Document
	doc.Nodes = []service.CanvasNode{{ID: a, Kind: "image", Image: photo}, {ID: b, Kind: "video-draft"}, {ID: draft, Kind: "video-draft"}}
	doc.Edges = []service.CanvasEdge{{Source: a, Target: draft}, {Source: b, Target: draft, Role: service.CanvasEdgeRoleLastFrame, TakeID: take}}
	snapshot, err := json.Marshal(struct {
		Image     *service.CanvasImage `json:"image"`
		LastFrame service.CanvasInput  `json:"last_frame"`
		Edges     []service.CanvasEdge `json:"edges"`
	}{photo, service.CanvasInput{VideoID: take}, doc.Edges})
	require.NoError(t, err)
	store, mock := newCanvasSQLMock(t)
	read := func() *sqlmock.ExpectedQuery {
		mock.ExpectBegin()
		mock.ExpectQuery(canvasSelectDocument+` FOR UPDATE`).WithArgs(7, id).WillReturnRows(canvasTestBoardRows(t, id, "Original", doc))
		return mock.ExpectQuery(`SELECT canvas_id::text,node_id::text,source_image IS NOT DISTINCT FROM $3::jsonb FROM creative_canvas_attempts WHERE user_id=$1 AND request_id=$2`).WithArgs(7, request, string(snapshot))
	}
	columns := []string{"canvas_id", "node_id", "same_input"}
	read().WillReturnRows(sqlmock.NewRows(columns))
	mock.ExpectQuery(`SELECT count(*),count(*) FILTER(WHERE node_id=$3),coalesce(bool_or(node_id=$3 AND source_image IS DISTINCT FROM $4::jsonb),false),EXISTS(SELECT 1 FROM video_studio_jobs WHERE user_id=$1 AND id=$5) FROM creative_canvas_attempts WHERE user_id=$1 AND canvas_id=$2`).
		WithArgs(7, id, draft, string(snapshot), request).WillReturnRows(sqlmock.NewRows([]string{"count", "node_count", "different", "claimed"}).AddRow(1, 0, false, false))
	mock.ExpectExec(`INSERT INTO creative_canvas_attempts(user_id,canvas_id,node_id,request_id,source_image) VALUES($1,$2,$3,$4,$5::jsonb) ON CONFLICT(user_id,request_id) DO NOTHING`).
		WithArgs(7, id, draft, request, string(snapshot)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	require.NoError(t, store.Bind(t.Context(), 7, id, draft, request, 2, service.CanvasExtensionVersion))
	read().WillReturnRows(sqlmock.NewRows(columns).AddRow(id, draft, true))
	mock.ExpectRollback()
	require.NoError(t, store.Bind(t.Context(), 7, id, draft, request, 2, service.CanvasExtensionVersion))
}

func TestCanvasSaveRejectsTakeFromAnotherDraftOnAnySecondaryEdge(t *testing.T) {
	for _, role := range []string{service.CanvasEdgeRoleLastFrame, service.CanvasEdgeRoleReference} {
		t.Run(role, func(t *testing.T) {
			store, mock := newCanvasSQLMock(t)
			id, a, b, other, take := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
			doc := emptyBoard().Document
			doc.Nodes = []service.CanvasNode{{ID: a, Kind: "video-draft"}, {ID: b, Kind: "video-draft"}, {ID: other, Kind: "video-draft"}}
			update := service.CanvasUpdate{GraphVersion: service.CanvasExtensionVersion, Revision: 2, Title: "Drafts", Document: doc}
			update.Document.Edges = []service.CanvasEdge{{Source: a, Target: b, TakeID: take, Role: role}}
			mock.ExpectBegin()
			mock.ExpectQuery(canvasSelectDocument+` FOR UPDATE`).WithArgs(7, id).WillReturnRows(canvasTestBoardRows(t, id, "Drafts", doc))
			mock.ExpectQuery(canvasSelectBindings).WithArgs(7, id).WillReturnRows(sqlmock.NewRows([]string{"request_id", "node_id", "source_image"}).AddRow(take, other, []byte("null")))
			mock.ExpectRollback()
			require.ErrorIs(t, store.Save(t.Context(), 7, id, update), service.ErrCanvasInvalid)
		})
	}
}

func TestCanvasSaveEnforcesBoundSecondaryMediaAndEdgeIdentity(t *testing.T) {
	for _, mode := range []string{service.CanvasEdgeRoleLastFrame, service.CanvasEdgeRoleReference} {
		t.Run(mode, func(t *testing.T) {
			id, request := uuid.NewString(), uuid.NewString()
			doc := emptyBoard().Document
			for _, item := range []string{"first", "second", "second"} {
				doc.Nodes = append(doc.Nodes, service.CanvasNode{ID: uuid.NewString(), Kind: "image", Image: &service.CanvasImage{Batch: "batch", Item: item}})
			}
			draft := uuid.NewString()
			doc.Nodes = append(doc.Nodes, service.CanvasNode{ID: draft, Kind: "video-draft"})
			firstRole := service.CanvasEdgeRoleFirstFrame
			if mode == service.CanvasEdgeRoleReference {
				firstRole = mode
			}
			doc.Edges = []service.CanvasEdge{{Source: doc.Nodes[0].ID, Target: draft, Role: firstRole}, {Source: doc.Nodes[1].ID, Target: draft, Role: mode}}
			oldGraph, err := doc.Lineage()
			require.NoError(t, err)
			snapshot, err := canvasInputSnapshot(oldGraph.DraftInput(draft), oldGraph.Incoming[draft])
			require.NoError(t, err)
			require.Contains(t, string(snapshot), `"edges":[`)
			require.Contains(t, string(snapshot), `"`+map[string]string{"reference": "references", "last_frame": "last_frame"}[mode]+`":`)
			for _, scenario := range []struct {
				name   string
				change func(*service.CanvasDocument)
				valid  bool
			}{
				{"layout", func(d *service.CanvasDocument) { d.Nodes[1].X++ }, true},
				{"change asset", func(d *service.CanvasDocument) { d.Nodes[1].Image = d.Nodes[0].Image }, false},
				{"substitute equivalent edge", func(d *service.CanvasDocument) { d.Edges[1].Source = d.Nodes[2].ID }, false},
				{"drop secondary edge", func(d *service.CanvasDocument) { d.Edges = d.Edges[:1] }, false},
				{"reorder", func(d *service.CanvasDocument) { d.Edges[0], d.Edges[1] = d.Edges[1], d.Edges[0] }, mode == service.CanvasEdgeRoleLastFrame},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					store, mock := newCanvasSQLMock(t)
					update := service.CanvasUpdate{GraphVersion: service.CanvasExtensionVersion, Title: "Edited", Revision: 2, Document: doc}
					update.Document.Nodes = slices.Clone(doc.Nodes)
					update.Document.Edges = slices.Clone(doc.Edges)
					scenario.change(&update.Document)
					require.NoError(t, update.Document.Validate())
					mock.ExpectBegin()
					mock.ExpectQuery(canvasSelectDocument+` FOR UPDATE`).WithArgs(7, id).WillReturnRows(canvasTestBoardRows(t, id, "Original", doc))
					mock.ExpectQuery(canvasSelectBindings).WithArgs(7, id).WillReturnRows(sqlmock.NewRows([]string{"request_id", "node_id", "source_image"}).AddRow(request, draft, snapshot))
					if !scenario.valid {
						mock.ExpectRollback()
						err := store.Save(t.Context(), 7, id, update)
						require.ErrorIs(t, err, service.ErrCanvasBoundSource)
						require.ErrorIs(t, err, service.ErrCanvasConflict)
						return
					}
					mock.ExpectExec(`UPDATE creative_canvases SET title=$3,document=$4::jsonb,revision=revision+1,updated_at=now() WHERE user_id=$1 AND id=$2`).
						WithArgs(7, id, update.Title, &canvasDocumentArg{}).WillReturnResult(sqlmock.NewResult(0, 1))
					mock.ExpectCommit()
					require.NoError(t, store.Save(t.Context(), 7, id, update))
				})
			}
		})
	}
}

func TestCanvasCreatePersistsStarterInInitialInsert(t *testing.T) {
	for _, tc := range []struct {
		name    string
		starter bool
		fail    bool
	}{
		{name: "title only"}, {name: "starter", starter: true}, {name: "failed insert", starter: true, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, mock := newCanvasSQLMock(t)
			id := uuid.NewString()
			doc := emptyBoard().Document
			q := service.CanvasCreate{Title: "Starter"}
			if tc.starter {
				doc.Nodes = append(doc.Nodes, service.CanvasNode{ID: uuid.NewString(), Kind: service.CanvasNodeKindGroup})
				q.Document, q.GraphVersion = &doc, service.CanvasExtensionVersion
			}
			mock.ExpectBegin()
			mock.ExpectQuery(`SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`).WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
			mock.ExpectQuery(`SELECT COUNT(*) FROM creative_canvases WHERE user_id=$1`).WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
			var written canvasDocumentArg
			insert := mock.ExpectQuery(`INSERT INTO creative_canvases(id,user_id,title,document) VALUES($1,$2,$3,$4::jsonb) RETURNING `+boardFields).
				WithArgs(sqlmock.AnyArg(), 7, q.Title, &written)
			if tc.fail {
				mock.ExpectRollback()
				insert.WillReturnError(sql.ErrConnDone)
				_, err := store.Create(t.Context(), 7, q)
				require.ErrorIs(t, err, sql.ErrConnDone)
				return
			}
			insert.WillReturnRows(sqlmock.NewRows([]string{"id", "title", "revision", "updated_at"}).AddRow(id, q.Title, 1, time.Now()))
			mock.ExpectCommit()
			board, err := store.Create(t.Context(), 7, q)
			require.NoError(t, err)
			require.Equal(t, doc, written.doc)
			require.Equal(t, id, board.ID)
			require.EqualValues(t, 1, board.Revision)
			require.Equal(t, doc, board.Document)
		})
	}
}

func TestCanvasRepositoryChecksLockedGraphVersion(t *testing.T) {
	for _, tc := range []struct {
		name               string
		bind, oldV3, newV3 bool
		version            int
		want               error
	}{
		{name: "save can't erase extensions", oldV3: true, version: 2, want: service.ErrCanvasConflict},
		{name: "save can't introduce extensions", newV3: true, version: 2, want: service.ErrCanvasConflict},
		{name: "bind can't ignore role edge", bind: true, oldV3: true, version: 2, want: service.ErrCanvasConflict},
		{name: "bind can't ignore continuation edge", bind: true, version: 1, want: service.ErrCanvasConflict},
		{name: "bind rejects future version", bind: true, oldV3: true, version: service.CanvasCharacterVersion + 1, want: service.ErrCanvasInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, mock := newCanvasSQLMock(t)
			id, source, draft := uuid.NewString(), uuid.NewString(), uuid.NewString()
			makeDocument := func(v3 bool) service.CanvasDocument {
				doc := emptyBoard().Document
				doc.Nodes = []service.CanvasNode{{ID: source, Kind: "video-draft"}, {ID: draft, Kind: "video-draft"}}
				edge := service.CanvasEdge{Source: source, Target: draft}
				if v3 {
					edge.Role = service.CanvasEdgeRoleFirstFrame
				}
				doc.Edges = append(doc.Edges, edge)
				return doc
			}
			mock.ExpectBegin()
			mock.ExpectQuery(canvasSelectDocument+` FOR UPDATE`).WithArgs(7, id).WillReturnRows(canvasTestBoardRows(t, id, "Original", makeDocument(tc.oldV3)))
			mock.ExpectRollback()
			if tc.bind {
				require.ErrorIs(t, store.Bind(t.Context(), 7, id, draft, uuid.NewString(), 2, tc.version), tc.want)
				return
			}
			update := service.CanvasUpdate{Revision: 2, Title: "Edited", Document: makeDocument(tc.newV3), GraphVersion: tc.version}
			require.ErrorIs(t, store.Save(t.Context(), 7, id, update), tc.want)
		})
	}
}

func TestCanvasSaveUpstreamDeletionRequiresRemovingBoundDraft(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source service.CanvasNode
		depth  int
	}{
		{"direct image", service.CanvasNode{Kind: "image", Image: &service.CanvasImage{Batch: "batch", Item: "frame"}}, 0},
		{"direct video", service.CanvasNode{Kind: "video", VideoID: uuid.NewString()}, 0},
		{"inherited image", service.CanvasNode{Kind: "image", Image: &service.CanvasImage{Batch: "batch", Item: "frame"}}, 1},
		{"inherited intermediate draft", service.CanvasNode{Kind: "video-draft"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, draft, request := uuid.NewString(), uuid.NewString(), uuid.NewString()
			doc := emptyBoard().Document
			source := tc.source
			source.ID = uuid.NewString()
			doc.Nodes = append(doc.Nodes, source)
			before := source.ID
			for range tc.depth {
				middle := uuid.NewString()
				doc.Nodes = append(doc.Nodes, service.CanvasNode{ID: middle, Kind: "video-draft"})
				doc.Edges = append(doc.Edges, service.CanvasEdge{Source: before, Target: middle})
				before = middle
			}
			remove := source.ID
			if tc.depth == 2 {
				// Remove a non-direct intermediate from an inherited *text* chain: the resolved input is unchanged.
				remove = doc.Nodes[1].ID
			}
			doc.Nodes = append(doc.Nodes, service.CanvasNode{ID: draft, Kind: "video-draft"})
			doc.Edges = append(doc.Edges, service.CanvasEdge{Source: before, Target: draft})
			lineage, err := doc.ValidatedLineage()
			require.NoError(t, err)
			snapshot, err := canvasInputSnapshot(lineage.DraftInput(draft), lineage.Incoming[draft])
			require.NoError(t, err)
			for _, removeDraft := range []bool{false, true} {
				name := "surviving bound draft"
				if removeDraft {
					name = "bound draft removed too"
				}
				t.Run(name, func(t *testing.T) {
					store, mock := newCanvasSQLMock(t)
					keep := func(n string) bool { return n != remove && (!removeDraft || n != draft) }
					edited := emptyBoard().Document
					for _, node := range doc.Nodes {
						if keep(node.ID) {
							edited.Nodes = append(edited.Nodes, node)
						}
					}
					for _, e := range doc.Edges {
						if keep(e.Source) && keep(e.Target) {
							edited.Edges = append(edited.Edges, e)
						}
					}
					require.NoError(t, edited.Validate())
					mock.ExpectBegin()
					mock.ExpectQuery(canvasSelectDocument+` FOR UPDATE`).WithArgs(7, id).WillReturnRows(canvasTestBoardRows(t, id, "Original", doc))
					mock.ExpectQuery(canvasSelectBindings).WithArgs(7, id).WillReturnRows(sqlmock.NewRows([]string{"request_id", "node_id", "source_image"}).AddRow(request, draft, snapshot))
					update := service.CanvasUpdate{Revision: 2, Title: "Edited", Document: edited, GraphVersion: service.CanvasContinuationVersion}
					if !removeDraft {
						mock.ExpectRollback()
						err := store.Save(t.Context(), 7, id, update)
						require.ErrorIs(t, err, service.ErrCanvasBoundSource)
						require.ErrorIs(t, err, service.ErrCanvasConflict)
						return
					}
					var written canvasDocumentArg
					mock.ExpectExec(`UPDATE creative_canvases SET title=$3,document=$4::jsonb,revision=revision+1,updated_at=now() WHERE user_id=$1 AND id=$2`).
						WithArgs(7, id, update.Title, &written).WillReturnResult(sqlmock.NewResult(0, 1))
					mock.ExpectCommit()
					require.NoError(t, store.Save(t.Context(), 7, id, update))
					require.Equal(t, edited, written.doc)
				})
			}
		})
	}
}

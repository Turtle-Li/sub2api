package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const canvasDirectorPatchBody = `{"revision":5,"graph_version":3,"append_shots":[{"title":"续镜","prompt":""}]}`

func postCanvasDirectorPatch(h *CreativeCanvasHandler, id, body string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	h.cfg = &config.Config{Gateway: config.GatewayConfig{CreativeCanvasEnabled: true}}
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7}) })
	r.POST("/boards/:id/director/patch", h.ApplyDirectorPatch)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/boards/"+id+"/director/patch", strings.NewReader(body)))
	return w
}

func TestCanvasDirectorPatchRejectsInvalidOrStaleRequests(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		status  int
		message string
	}{
		{"empty", "", 400, service.ErrCanvasInvalid.Error()},
		{"unknown field", `{"model":"not permitted",` + canvasDirectorPatchBody[1:], 400, service.ErrCanvasInvalid.Error()},
		{"unknown nested field", strings.Replace(canvasDirectorPatchBody, `"续镜"`, `"续镜","take_id":"not permitted"`, 1), 400, service.ErrCanvasInvalid.Error()},
		{"cannot change graph edges", `{"edges":[],` + canvasDirectorPatchBody[1:], 400, service.ErrCanvasInvalid.Error()},
		{"cannot change a pinned take", fmt.Sprintf(`{"revision":5,"graph_version":3,"updates":[{"node_id":%q,"pinned_id":%q}]}`, uuid.NewString(), uuid.NewString()), 400, service.ErrCanvasInvalid.Error()},
		{"trailing JSON", canvasDirectorPatchBody + ` {}`, 400, service.ErrCanvasInvalid.Error()},
		{"body too large", `{"revision":5,"unknown":"` + strings.Repeat("x", service.CanvasBodyLimit) + `"}`, 413, "画布过大"},
		{"trailing padding exceeds limit", canvasDirectorPatchBody + strings.Repeat(" ", service.CanvasBodyLimit), 413, "画布过大"},
		{"empty patch", `{"revision":5,"graph_version":3}`, 400, service.ErrCanvasInvalid.Error()},
		{"zero revision", strings.Replace(canvasDirectorPatchBody, `"revision":5`, `"revision":0`, 1), 400, service.ErrCanvasInvalid.Error()},
		{"stale revision", strings.Replace(canvasDirectorPatchBody, `"revision":5`, `"revision":4`, 1), 409, service.ErrCanvasConflict.Error()},
		{"no graph version", strings.Replace(canvasDirectorPatchBody, `"graph_version":3,`, "", 1), 409, service.ErrCanvasConflict.Error()},
		{"old graph version", strings.Replace(canvasDirectorPatchBody, `"graph_version":3`, `"graph_version":2`, 1), 409, service.ErrCanvasConflict.Error()},
		{"unknown graph version", strings.Replace(canvasDirectorPatchBody, `"graph_version":3`, `"graph_version":5`, 1), 400, service.ErrCanvasInvalid.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newCanvasStoryboardStore()
			w := postCanvasDirectorPatch(&CreativeCanvasHandler{store: s}, s.board.ID, tc.body)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), tc.message)
			require.Zero(t, s.writes)
			require.Empty(t, s.board.Document.Nodes)
		})
	}
}

func TestCanvasDirectorPatchPropagatesStoreConflicts(t *testing.T) {
	for _, saveErr := range []error{service.ErrCanvasConflict, service.ErrCanvasBoundSource} {
		t.Run(saveErr.Error(), func(t *testing.T) {
			s := newCanvasStoryboardStore()
			s.saveErr = saveErr
			w := postCanvasDirectorPatch(&CreativeCanvasHandler{store: s}, s.board.ID, canvasDirectorPatchBody)
			require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), saveErr.Error())
			require.Equal(t, 1, s.writes)
			require.EqualValues(t, 5, s.board.Revision)
			require.Empty(t, s.board.Document.Nodes)
		})
	}
}

func TestCanvasDirectorPatchRejectsMergedNodeAndEdgeLimit(t *testing.T) {
	t.Run("nodes", func(t *testing.T) {
		s := newCanvasStoryboardStore()
		for range service.CanvasMaxNodes {
			s.board.Document.Nodes = append(s.board.Document.Nodes, service.CanvasNode{ID: uuid.NewString(), Kind: "note"})
		}
		w := postCanvasDirectorPatch(&CreativeCanvasHandler{store: s}, s.board.ID, canvasDirectorPatchBody)
		require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), service.ErrCanvasLimit.Error())
		require.Zero(t, s.writes)
	})
	t.Run("edges", func(t *testing.T) {
		s := newCanvasStoryboardStore()
		d := &s.board.Document
		for range 40 {
			d.Nodes = append(d.Nodes, service.CanvasNode{ID: uuid.NewString(), Kind: "note"})
		}
		for range 8 {
			d.Nodes = append(d.Nodes, service.CanvasNode{ID: uuid.NewString(), Kind: "video-draft"})
		}
		for i := range service.CanvasMaxEdges {
			d.Edges = append(d.Edges, service.CanvasEdge{Source: d.Nodes[i%40].ID, Target: d.Nodes[40+i/40].ID})
		}
		body := fmt.Sprintf(`{"revision":5,"graph_version":3,"add_anchors":[{"title":"备注","content":"","attach_to_node_ids":[%q]}]}`, d.Nodes[40].ID)
		w := postCanvasDirectorPatch(&CreativeCanvasHandler{store: s}, s.board.ID, body)
		require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), service.ErrCanvasLimit.Error())
		require.Zero(t, s.writes)
	})
}

func TestCanvasDirectorPatchRejectsRevokedMedia(t *testing.T) {
	t.Run("revoked image inherited through a draft", func(t *testing.T) {
		s := newCanvasStoryboardStore()
		im := service.CanvasImage{Route: service.ImageStudioWalletOwnerSlot, Batch: "revoked", Item: "frame"}
		s.owners = map[service.CanvasImage]int64{im: 8}
		image, source := uuid.NewString(), uuid.NewString()
		s.board.Document.Nodes = []service.CanvasNode{{ID: image, Kind: "image", Image: &im}, {ID: source, Kind: "video-draft"}}
		s.board.Document.Edges = []service.CanvasEdge{{Source: image, Target: source}}
		body := fmt.Sprintf(`{"revision":5,"graph_version":3,"append_shots":[{"title":"续镜","after_node_id":%q}]}`, source)
		w := postCanvasDirectorPatch(&CreativeCanvasHandler{store: s}, s.board.ID, body)
		require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), service.ErrCanvasAsset.Error())
		require.Equal(t, []service.CanvasImage{im}, s.checked)
		require.Zero(t, s.writes)
	})
	t.Run("revoked video wallet grant for reference", func(t *testing.T) {
		s := newCanvasStoryboardStore()
		job := service.VideoStudioJob{
			ID: uuid.NewString(), UserID: 7, KeyID: service.VideoStudioWalletSlot, GroupID: 42,
			Model: service.MuseVideoModel, Status: "completed", Receipt: "stored-video", MediaObjectKey: "private/video.mp4",
		}
		s.jobs = []service.VideoStudioJob{job}
		source := uuid.NewString()
		s.board.Document.Nodes = []service.CanvasNode{{ID: source, Kind: "video", VideoID: job.ID}}
		body := fmt.Sprintf(`{"revision":5,"graph_version":3,"append_shots":[{"title":"续镜","after_node_id":%q,"edge_role":"reference"}]}`, source)
		h := &CreativeCanvasHandler{store: s, keys: canvasStoryboardVideoGrant{}, media: canvasStoryboardVideoMetadata{}}
		w := postCanvasDirectorPatch(h, s.board.ID, body)
		require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), service.ErrCanvasAsset.Error())
		require.Equal(t, []string{job.ID}, s.lookedUp)
		require.Zero(t, s.writes)
	})
}

func TestCanvasDirectorPatchAllowsTextAndAnnotationEditsWithoutRebindingDraft(t *testing.T) {
	s := newCanvasStoryboardStore()
	img := &service.CanvasImage{Route: service.ImageStudioWalletOwnerSlot, Batch: "revoked", Item: "frame"}
	image, draft, after, take := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	s.board.Attempts = []service.CanvasAttempt{{NodeID: draft, RequestID: take}}
	s.board.Document.Nodes = []service.CanvasNode{{ID: image, Kind: "image", Image: img}, {ID: draft, Kind: "video-draft", PinnedID: take}, {ID: after, Kind: "video-draft"}}
	s.board.Document.Edges = []service.CanvasEdge{{Source: image, Target: draft, Role: service.CanvasEdgeRoleFirstFrame}, {Source: draft, Target: after, TakeID: take}}
	before := slices.Clone(s.board.Document.Edges)
	body := fmt.Sprintf(`{"revision":5,"graph_version":3,"updates":[{"node_id":%q,"prompt":"调优"}],"add_anchors":[{"title":"说明","content":"注解","attach_to_node_ids":[%q]}]}`, draft, draft)

	w := postCanvasDirectorPatch(&CreativeCanvasHandler{store: s}, s.board.ID, body)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, 1, s.writes)
	require.Empty(t, s.preflightImages, "an annotation is not a new media input")
	require.Empty(t, s.preflightJobs)
	doc := s.update.Document
	require.Equal(t, before, doc.Edges[:2])
	require.Equal(t, service.CanvasEdge{Source: doc.Nodes[3].ID, Target: draft}, doc.Edges[2])
	require.Equal(t, take, doc.Nodes[1].PinnedID)
	require.Equal(t, "调优", doc.Nodes[1].Prompt)
	require.Equal(t, []service.CanvasAttempt{{NodeID: draft, RequestID: take}}, s.board.Attempts)
}

func TestCanvasDirectorSaveRejectsChangingBoundEdgeEvenWithSameMedia(t *testing.T) {
	s := newCanvasStoryboardStore()
	img := &service.CanvasImage{Route: service.ImageStudioWalletOwnerSlot, Batch: "batch", Item: "frame"}
	image, draft := uuid.NewString(), uuid.NewString()
	s.board.Attempts = []service.CanvasAttempt{{NodeID: draft, RequestID: uuid.NewString()}}
	s.board.Document.Nodes = []service.CanvasNode{{ID: image, Kind: "image", Image: img}, {ID: draft, Kind: "video-draft"}}
	s.board.Document.Edges = []service.CanvasEdge{{Source: image, Target: draft, Role: service.CanvasEdgeRoleFirstFrame}}
	compiled := s.board.Document
	compiled.Edges = []service.CanvasEdge{{Source: image, Target: draft}}
	lineage, err := compiled.ValidatedLineage()
	require.NoError(t, err)

	// Exercise the final guard independently of the PATCH whitelist, which cannot request this edge change.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	c.Params = gin.Params{{Key: "id", Value: s.board.ID}}
	_, saved := (&CreativeCanvasHandler{store: s}).saveCanvasDirectorEdit(c, 7, s.board, compiled, lineage)

	require.False(t, saved)
	require.Equal(t, http.StatusConflict, w.Code)
	require.Contains(t, w.Body.String(), service.ErrCanvasBoundSource.Error())
	require.Zero(t, s.writes)
}

func TestCanvasDirectorPatchReturnsCommittedRevisionAndReceiptWithoutRereading(t *testing.T) {
	s := &canvasStoryboardPostCommitStore{canvasStoryboardStore: newCanvasStoryboardStore()}
	img := service.CanvasImage{Route: service.ImageStudioWalletOwnerSlot, Batch: "owned", Item: "frame"}
	s.owners = map[service.CanvasImage]int64{img: 7}
	source := uuid.NewString()
	s.board.Document.Nodes = []service.CanvasNode{{ID: source, Kind: "image", Image: &img}}
	s.board.SetDocumentSummary(s.board.Document)
	before := s.board.CanvasSummary
	s.afterSave = func(b *service.CreativeCanvas) {
		b.Revision++
		b.Title = "different tab"
		b.Document.Nodes = slices.Clone(b.Document.Nodes)
		b.Document.Nodes[0].Title = "not our update"
		b.SetDocumentSummary(b.Document)
	}
	body := fmt.Sprintf(`{"revision":5,"graph_version":3,"updates":[{"node_id":%q,"title":"调优"}],"add_anchors":[{"title":"设定","content":"","key":"scene"}],"append_shots":[{"title":"续镜","after_node_id":%q,"edge_role":"first_frame","anchor_keys":["scene"]}]}`, source, source)

	w := postCanvasDirectorPatch(&CreativeCanvasHandler{store: s}, s.board.ID, body)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	require.Equal(t, 1, s.reads, "only read the board before Save")
	require.Equal(t, 1, s.writes)
	require.Equal(t, before.Revision+2, s.board.Revision)
	require.Equal(t, []service.CanvasImage{img}, s.preflightImages)
	var response struct {
		Data struct {
			Canvas  service.CreativeCanvas
			Applied service.CanvasDirectorPatchApplied
		}
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	b, receipt := response.Data.Canvas, response.Data.Applied
	require.Equal(t, before.Revision+1, b.Revision)
	require.Equal(t, before.Title, b.Title)
	require.Equal(t, s.update.Document, b.Document)
	require.Equal(t, "调优", b.Document.Nodes[0].Title)
	require.Equal(t, service.CanvasExtensionVersion, s.update.GraphVersion)
	require.True(t, b.UpdatedAt.After(before.UpdatedAt))
	require.Equal(t, time.UTC, b.UpdatedAt.Location())
	wantSummary := before
	wantSummary.UpdatedAt, wantSummary.Revision = b.UpdatedAt, 6
	wantSummary.SetDocumentSummary(s.update.Document)
	require.Equal(t, wantSummary, b.CanvasSummary)
	require.Equal(t, service.CanvasDirectorPatchApplied{UpdatedNodeIDs: []string{source},
		CreatedAnchorIDs: []string{b.Document.Nodes[1].ID}, CreatedShotIDs: []string{b.Document.Nodes[2].ID}, EdgeCount: 2,
	}, receipt)
	require.True(t, b.Assets[source].Available)
	require.Equal(t, service.CanvasResolvedInput{CanvasInput: service.CanvasInput{Image: &img}, Available: true}, b.Inputs[receipt.CreatedShotIDs[0]])
}

func TestCanvasDirectorPatchChecksSerializedMergedBodyBeforeSave(t *testing.T) {
	for _, tc := range []struct {
		name     string
		revision int64
		extra    int
		status   int
	}{
		{"exactly 512 KiB", 5, 0, http.StatusOK},
		{"one byte above", 5, 1, http.StatusRequestEntityTooLarge},
		{"next revision adds a byte", 9, 0, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newCanvasStoryboardStore()
			s.board.Revision = tc.revision
			prompt := strings.Repeat("镜", 4000)
			for range 43 {
				s.board.Document.Nodes = append(s.board.Document.Nodes, service.CanvasNode{ID: uuid.NewString(), Kind: "note", Prompt: prompt})
			}
			before := s.board.Document
			q := service.CanvasDirectorPatchRequest{Revision: tc.revision, GraphVersion: service.CanvasExtensionVersion,
				AppendShots: []service.CanvasDirectorAppendShot{{Title: "续镜", Prompt: "x"}},
			}
			compiled, err := q.Compile(before)
			require.NoError(t, err)
			update := service.CanvasUpdate{GraphVersion: q.GraphVersion, Title: s.board.Title, Revision: q.Revision, Document: compiled.Document}
			start, err := json.Marshal(update)
			require.NoError(t, err)
			padding := service.CanvasBodyLimit + tc.extra - len(start)
			require.Positive(t, padding)
			q.AppendShots[0].Prompt += strings.Repeat("镜", padding/3) + strings.Repeat("x", padding%3)
			body, err := json.Marshal(q)
			require.NoError(t, err)
			require.Less(t, len(body), service.CanvasBodyLimit, "the incoming request is well below the cap")

			w := postCanvasDirectorPatch(&CreativeCanvasHandler{store: s}, s.board.ID, string(body))

			require.Equal(t, tc.status, w.Code)
			if tc.status == http.StatusOK {
				require.Equal(t, 1, s.writes)
				require.Equal(t, tc.revision+1, s.board.Revision)
				saved, err := json.Marshal(s.update)
				require.NoError(t, err)
				require.Len(t, saved, service.CanvasBodyLimit)
			} else {
				require.JSONEq(t, `{"code":413,"message":"画布过大"}`, w.Body.String())
				require.Zero(t, s.writes)
				require.Equal(t, tc.revision, s.board.Revision)
				require.Equal(t, before, s.board.Document)
			}
		})
	}
}

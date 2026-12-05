package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCanvasStoryboardMergedBodyLimit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		revision int64
		extra    int
		want     int
	}{
		{name: "exactly at limit", revision: 5, want: http.StatusOK},
		{name: "one byte over", revision: 5, extra: 1, want: http.StatusRequestEntityTooLarge},
		{name: "next revision adds a byte", revision: 9, want: http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			marshal := func(v any) []byte {
				data, err := json.Marshal(v)
				require.NoError(t, err)
				return data
			}
			s := newCanvasStoryboardStore()
			s.board.Revision = tc.revision
			prompt := strings.Repeat("镜", 4000)
			for range 43 {
				s.board.Document.Nodes = append(s.board.Document.Nodes, service.CanvasNode{ID: uuid.NewString(), Kind: "note", Prompt: prompt})
			}
			before := service.CanvasUpdate{GraphVersion: service.CanvasExtensionVersion, Title: s.board.Title, Revision: tc.revision, Document: s.board.Document}
			require.Less(t, len(marshal(before)), service.CanvasBodyLimit)

			q := service.CanvasStoryboardApplyRequest{
				GraphVersion: before.GraphVersion, Revision: tc.revision, Title: "分镜",
				Shots: []service.CanvasStoryboardShot{{Title: "镜头", Prompt: "x"}},
			}
			merged := func() service.CanvasUpdate {
				compiled, err := q.Compile(before.Document)
				require.NoError(t, err)
				return service.CanvasUpdate{GraphVersion: before.GraphVersion, Title: before.Title, Revision: before.Revision, Document: compiled.Document}
			}
			padding := service.CanvasBodyLimit + tc.extra - len(marshal(merged()))
			require.Positive(t, padding)
			q.Shots[0].Prompt += strings.Repeat("镜", padding/3) + strings.Repeat("x", padding%3)
			require.Len(t, marshal(merged()), service.CanvasBodyLimit+tc.extra)
			body := marshal(q)
			require.Less(t, len(body), service.CanvasBodyLimit)

			w := postCanvasStoryboard(&CreativeCanvasHandler{store: s}, s.board.ID, string(body))
			require.Equal(t, tc.want, w.Code, "save calls: %d", s.writes)
			if tc.want == http.StatusOK {
				require.Equal(t, 1, s.writes)
				require.Equal(t, tc.revision+1, s.board.Revision)
			} else {
				require.JSONEq(t, `{"code":413,"message":"画布过大"}`, w.Body.String())
				require.Zero(t, s.writes)
				require.Equal(t, tc.revision, s.board.Revision)
				require.Equal(t, before.Document, s.board.Document)
			}
		})
	}
}

type canvasStoryboardPostCommitStore struct {
	*canvasStoryboardStore
	afterSave  func(*service.CreativeCanvas)
	resolveErr error
}

func (s *canvasStoryboardPostCommitStore) Save(ctx context.Context, user int64, id string, update service.CanvasUpdate) error {
	if err := s.canvasStoryboardStore.Save(ctx, user, id, update); err != nil {
		return err
	}
	if s.afterSave != nil {
		s.afterSave(&s.board)
	}
	return nil
}

func (s *canvasStoryboardPostCommitStore) ResolveImages(ctx context.Context, user int64, inputs []service.CanvasImage) (map[service.CanvasImage]bool, error) {
	images, err := s.canvasStoryboardStore.ResolveImages(ctx, user, inputs)
	if s.writes > 0 && s.resolveErr != nil {
		return nil, s.resolveErr
	}
	return images, err
}

func TestCanvasStoryboardReturnsCommittedSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name           string
		concurrentSave bool
		resolveErr     error
	}{
		{name: "another tab advances the revision", concurrentSave: true},
		{name: "media resolution fails", resolveErr: errors.New("temporary media lookup failure")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &canvasStoryboardPostCommitStore{canvasStoryboardStore: newCanvasStoryboardStore(), resolveErr: tc.resolveErr}
			image := service.CanvasImage{Route: service.ImageStudioWalletOwnerSlot, Batch: "owned", Item: "image"}
			s.owners = map[service.CanvasImage]int64{image: 7}
			source := uuid.NewString()
			s.board.Document.Nodes = []service.CanvasNode{{ID: source, Kind: "image", Image: &image}}
			s.board.SetDocumentSummary(s.board.Document)
			before := s.board.CanvasSummary
			if tc.concurrentSave {
				newImage := service.CanvasImage{Route: service.ImageStudioWalletOwnerSlot, Batch: "owned", Item: "replacement"}
				s.owners[newImage] = 7
				s.afterSave = func(b *service.CreativeCanvas) {
					// Make a second tab's write visible before the handler resumes after Save.
					b.Revision++
					b.Title = "Other tab"
					b.Document.Nodes = slices.Clone(b.Document.Nodes)
					b.Document.Nodes[0].Image = &newImage
					b.SetDocumentSummary(b.Document)
				}
			}
			body := `{"source_node_id":"` + source + `",` + canvasStoryboardBody[1:]

			w := postCanvasStoryboard(&CreativeCanvasHandler{store: s}, s.board.ID, body)

			require.Equal(t, 1, s.writes)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			if tc.concurrentSave {
				require.Equal(t, before.Revision+2, s.board.Revision)
				require.NotEqual(t, s.update.Document, s.board.Document)
			}
			var result struct {
				Data struct {
					Canvas  service.CreativeCanvas
					Created service.CanvasStoryboardCreated
				}
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			b, created := result.Data.Canvas, result.Data.Created
			require.Equal(t, before.Revision+1, b.Revision)
			require.Equal(t, s.update.Document, b.Document)
			require.Equal(t, 1, s.reads, "only read the board before Save")
			require.Equal(t, []service.CanvasImage{image, image}, s.checked, "resolve media from the committed document")
			require.True(t, b.UpdatedAt.After(before.UpdatedAt))
			require.Equal(t, time.UTC, b.UpdatedAt.Location())
			wantSummary := before
			wantSummary.Revision, wantSummary.UpdatedAt = before.Revision+1, b.UpdatedAt
			wantSummary.SetDocumentSummary(s.update.Document)
			require.Equal(t, wantSummary, b.CanvasSummary)
			require.Len(t, b.Document.Nodes, 3)
			require.Equal(t, b.Document.Nodes[1].ID, created.GroupID)
			require.Equal(t, []string{b.Document.Nodes[2].ID}, created.ShotNodeIDs)
			require.Empty(t, created.AnchorNodeIDs)
			require.Equal(t, 1, created.EdgeCount)
			if tc.resolveErr == nil {
				require.True(t, b.Assets[source].Available)
				require.True(t, b.Inputs[created.ShotNodeIDs[0]].Available)
				require.Equal(t, &image, b.Inputs[created.ShotNodeIDs[0]].Image)
			} else {
				require.Equal(t, map[string]service.CanvasAsset{}, b.Assets)
				require.Nil(t, b.Inputs)
			}
		})
	}
}

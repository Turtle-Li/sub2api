package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCanvasStoryboardRejectsUnavailableImageSources(t *testing.T) {
	for _, tc := range []struct {
		name, role string
		owner      int64
		inherit    bool
	}{
		{name: "expired first frame"},
		{name: "foreign reference", role: service.CanvasEdgeRoleReference, owner: 8},
		{name: "expired primary inherited through draft", inherit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newCanvasStoryboardStore()
			img := service.CanvasImage{Route: service.ImageStudioWalletOwnerSlot, Batch: "batch", Item: "item"}
			s.owners = map[service.CanvasImage]int64{img: tc.owner}
			source := uuid.NewString()
			s.board.Document.Nodes = []service.CanvasNode{{ID: source, Kind: "image", Image: &img}}
			if tc.inherit {
				parent := uuid.NewString()
				s.board.Document.Nodes = append(s.board.Document.Nodes, service.CanvasNode{ID: parent, Kind: "video-draft"})
				s.board.Document.Edges = []service.CanvasEdge{{Source: source, Target: parent}}
				source = parent
			}
			body := fmt.Sprintf(`{"source_node_id":%q,"source_edge_role":%q,%s`, source, tc.role, canvasStoryboardBody[1:])
			w := postCanvasStoryboard(&CreativeCanvasHandler{store: s}, s.board.ID, body)
			require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), service.ErrCanvasAsset.Error())
			require.Equal(t, []service.CanvasImage{img}, s.checked)
			require.Zero(t, s.writes)
		})
	}
}

type canvasStoryboardVideoGrant struct{ grant *service.APIKey }

func (canvasStoryboardVideoGrant) GetByID(context.Context, int64) (*service.APIKey, error) {
	return nil, service.ErrAPIKeyNotFound
}

func (k canvasStoryboardVideoGrant) VideoStudioReadWalletGrants(_ context.Context, user int64, groups []int64, _ map[int64]bool) ([]*service.APIKey, error) {
	if k.grant != nil && user == k.grant.UserID && slices.Contains(groups, *k.grant.GroupID) {
		return []*service.APIKey{k.grant}, nil
	}
	return nil, nil
}

type canvasStoryboardVideoMetadata struct{}

func (canvasStoryboardVideoMetadata) StudioModelGroup(g *service.Group, model string) bool {
	return g.IsMuseMediaOnly() && model == service.MuseVideoModel
}

func (canvasStoryboardVideoMetadata) MarkVideoStudioPosters(context.Context, []service.VideoStudioJob) {
}

func TestCanvasStoryboardVerifiesVideoReceiptAndWalletGrant(t *testing.T) {
	for _, tc := range []struct {
		name   string
		edit   func(*service.VideoStudioJob, *canvasStoryboardVideoGrant)
		status int
	}{
		{name: "available", status: http.StatusOK},
		{name: "owned CC receipt after delisting", edit: func(j *service.VideoStudioJob, k *canvasStoryboardVideoGrant) {
			j.Model, j.Receipt = "seedance-legacy-delisted", "ccv_0123456789abcdef0123456789abcdef"
			j.CreatedAt = time.Now()
			k.grant.Group.ModelAllowlist = service.GroupModelAllowlist{}
		}, status: http.StatusOK},
		{name: "expired", edit: func(j *service.VideoStudioJob, _ *canvasStoryboardVideoGrant) {
			past := time.Now().Add(-time.Hour)
			j.MediaExpiresAt = &past
		}, status: http.StatusUnprocessableEntity},
		{name: "incomplete", edit: func(j *service.VideoStudioJob, _ *canvasStoryboardVideoGrant) { j.Status = "running" }, status: http.StatusUnprocessableEntity},
		{name: "no receipt", edit: func(j *service.VideoStudioJob, _ *canvasStoryboardVideoGrant) { j.Receipt = "" }, status: http.StatusUnprocessableEntity},
		{name: "foreign receipt", edit: func(j *service.VideoStudioJob, _ *canvasStoryboardVideoGrant) { j.UserID = 8 }, status: http.StatusUnprocessableEntity},
		{name: "revoked grant", edit: func(_ *service.VideoStudioJob, k *canvasStoryboardVideoGrant) { k.grant = nil }, status: http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newCanvasStoryboardStore()
			group := &service.Group{ID: 42, Platform: service.PlatformOpenAI, AllowImageGeneration: true,
				SubscriptionType: service.SubscriptionTypeStandard, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{service.MuseVideoModel}}}
			keys := canvasStoryboardVideoGrant{grant: &service.APIKey{ID: service.VideoStudioWalletSlot, UserID: 7, GroupID: &group.ID, Group: group}}
			job := service.VideoStudioJob{
				ID: uuid.NewString(), UserID: 7, KeyID: service.VideoStudioWalletSlot, GroupID: group.ID,
				Model: service.MuseVideoModel, Status: "completed", Receipt: "stored-video", MediaObjectKey: "private/video.mp4",
			}
			if tc.edit != nil {
				tc.edit(&job, &keys)
			}
			s.jobs = []service.VideoStudioJob{job}
			source := uuid.NewString()
			s.board.Document.Nodes = []service.CanvasNode{{ID: source, Kind: "video", VideoID: job.ID}}
			body := fmt.Sprintf(`{"source_node_id":%q,"source_edge_role":"reference",%s`, source, canvasStoryboardBody[1:])
			h := &CreativeCanvasHandler{store: s, keys: keys, media: canvasStoryboardVideoMetadata{}}
			w := postCanvasStoryboard(h, s.board.ID, body)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			if tc.status == http.StatusOK {
				require.Equal(t, 1, s.writes)
				require.Equal(t, []string{job.ID}, s.preflightJobs)
				var result struct {
					Data struct {
						Canvas  service.CreativeCanvas
						Created service.CanvasStoryboardCreated
					}
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				require.Len(t, result.Data.Created.ShotNodeIDs, 1)
				in := result.Data.Canvas.Inputs[result.Data.Created.ShotNodeIDs[0]]
				require.Equal(t, []service.CanvasResolvedMedia{{CanvasInput: service.CanvasInput{VideoID: job.ID}, Available: true}}, in.References)
				require.Empty(t, in.VideoID, "a reference slot must not become a primary input")
			} else {
				require.Contains(t, w.Body.String(), service.ErrCanvasAsset.Error())
				require.Zero(t, s.writes)
				require.Equal(t, []string{job.ID}, s.lookedUp)
			}
		})
	}
}

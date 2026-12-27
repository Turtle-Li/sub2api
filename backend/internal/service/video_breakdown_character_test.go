package service

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type characterBreakdownStore struct {
	DigitalAssetStore
	card *DigitalAsset
}

func (s *characterBreakdownStore) GetDigitalAssetForUser(_ context.Context, actor int64, id string) (*DigitalAsset, error) {
	if actor == 7 && s.card != nil && s.card.PublicID == id {
		return s.card, nil
	}
	return nil, ErrDigitalAssetNotFound
}

type characterCanvasStore struct {
	CreativeCanvasStore
	created *CanvasCreate
}

func (s *characterCanvasStore) Create(_ context.Context, actor int64, q CanvasCreate) (CreativeCanvas, error) {
	if actor != 7 || q.GraphVersion != CanvasCharacterVersion {
		return CreativeCanvas{}, ErrCanvasInvalid
	}
	if _, err := q.ValidatedLineage(); err != nil {
		return CreativeCanvas{}, err
	}
	s.created = &q
	return CreativeCanvas{CanvasSummary: CanvasSummary{ID: uuid.NewString(), Revision: 1}, Document: *q.Document}, nil
}
func TestVideoBreakdownCharacterCanvasRechecksEveryPlan(t *testing.T) {
	m, result := breakdownFixture()
	result.Shots[0].CloneBlueprint.VideoPrompt = strings.Repeat("长镜头", 2000)
	for i := 2; i <= 9; i++ {
		shot := result.Shots[0]
		shot.ShotID = i
		result.Shots = append(result.Shots, shot)
	}
	board := &characterCanvasStore{}
	svc := NewVideoBreakdownService(breakdownTestConfig("http://127.0.0.1:12345"), nil, nil, board, nil, nil, nil)
	store := &characterBreakdownStore{card: &DigitalAsset{AssetType: DigitalAssetTypeCharacterCard, PublicID: "da_cc_a", Name: "青", Spec: map[string]any{"appearance_prompt": "蓝衣"}}}
	svc.SetCharacterStore(store)
	id := uuid.NewString()
	svc.store.jobs[id] = VideoBreakdownJob{JobID: id, UserID: 7, Status: "completed", Breakdown: &result, SourceMeta: m.SourceMeta}
	plan, err := svc.BuildClonePlan(t.Context(), 7, id, VideoBreakdownCloneRequest{Style: "organic", TargetCharacterCardID: "da_cc_a"})
	require.NoError(t, err)
	require.Equal(t, "青", plan.CharacterName)
	require.Equal(t, "da_cc_a", plan.Shots[8].Characters[0].CharacterID)
	require.LessOrEqual(t, utf8.RuneCountInString(plan.Shots[0].StoryboardShot.Prompt), 4000)
	require.LessOrEqual(t, utf8.RuneCountInString(plan.Shots[0].RewrittenVideoPrompt), 4000)
	plan.Shots[0].Characters[0].CharacterID = "da_cc_fake"
	_, err = svc.ToCanvas(t.Context(), 7, id, VideoBreakdownCanvasRequest{ClonePlan: plan})
	require.NoError(t, err)
	var notes, drafts int
	for _, n := range board.created.Document.Nodes {
		switch n.Kind {
		case "note":
			notes++
			require.Equal(t, "da_cc_a", n.CharacterRef)
		case "video-draft":
			drafts++
			require.Equal(t, "da_cc_a", n.Characters[0].CharacterID)
		}
	}
	require.Equal(t, 2, notes)
	require.Equal(t, 9, drafts)
	store.card = nil
	board.created = nil
	_, err = svc.ToCanvas(t.Context(), 7, id, VideoBreakdownCanvasRequest{ClonePlan: plan})
	require.ErrorIs(t, err, ErrCharacterNotFound)
	require.Nil(t, board.created)
}

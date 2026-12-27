package service

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestCreativeCanvasCharacterContinuation(t *testing.T) {
	q := storyboardTestRequest()
	q.Shots = append(q.Shots, CanvasStoryboardShot{Title: "续镜", Prompt: "推近", Continuity: "continue_prev"})
	q.AttachCharacters(&CharacterPlan{Characters: []ResolvedCharacter{{AssetID: "da_cc_a", Name: "甲", Handle: "a", MentionToken: "@a"}}})
	q.Shots[0].Characters = nil
	q.Shots[1].Characters = &[]CanvasCharacterRef{}
	compiled, err := q.Compile(storyboardTestDocument())
	require.NoError(t, err)
	require.Equal(t, 5, compiled.Document.RequiredGraphVersion())
	ids := compiled.Created.ShotNodeIDs
	require.Equal(t, ids[0], compiled.Lineage.Parent[ids[1]].Source)
	require.True(t, compiled.Lineage.Continuation[ids[1]])
	require.Len(t, compiled.Lineage.DraftInput(ids[0]).Characters, 1)
	require.Empty(t, compiled.Lineage.DraftInput(ids[1]).Characters)
	require.Equal(t, "da_cc_a", compiled.Document.Nodes[2].CharacterRef)
	require.ErrorIs(t, CheckCanvasGraphVersion(4, compiled.Document.RequiredGraphVersion()), ErrCanvasConflict)
	q.Characters[0].CharacterID = "da_cc_b"
	require.Equal(t, "da_cc_a", compiled.Lineage.DraftInput(ids[0]).Characters[0].CharacterID)
}

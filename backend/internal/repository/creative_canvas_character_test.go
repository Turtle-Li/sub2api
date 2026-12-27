package repository

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestCreativeCanvasCharacterSnapshot(t *testing.T) {
	input := service.CanvasDraftInput{Characters: []service.CanvasCharacterRef{{CharacterID: "da_cc_a", Slots: []string{"front"}, Revision: "v1"}}}
	raw, err := canvasInputSnapshot(input, nil)
	require.NoError(t, err)
	stored, err := decodeCanvasInputSnapshot(raw)
	require.NoError(t, err)
	require.True(t, stored.Equal(input))
	input.Characters[0].Slots[0] = "side"
	require.False(t, stored.Equal(input))
	input.Characters = nil
	require.False(t, stored.Equal(input))
}

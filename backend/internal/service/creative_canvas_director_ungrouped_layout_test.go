package service

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCanvasDirectorPatchWrapsUngroupedChainToItsStart(t *testing.T) {
	for _, tc := range []struct {
		name    string
		batches []int
	}{
		{name: "one patch", batches: []int{4}},
		{name: "separate patches", batches: []int{2, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 260, Y: 100}
			other := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: -240, Y: 100}
			note := CanvasNode{ID: uuid.NewString(), Kind: "note", X: -160, Y: 650}
			doc := storyboardTestDocument()
			doc.Nodes = append(doc.Nodes, root, other, note)
			doc.Edges = append(doc.Edges, CanvasEdge{Source: note.ID, Target: root.ID})
			parentID := root.ID

			for _, size := range tc.batches {
				q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion,
					AppendShots: []CanvasDirectorAppendShot{{Title: "续镜", AfterNodeID: parentID}},
				}
				for i := 1; i < size; i++ {
					q.AppendShots = append(q.AppendShots, CanvasDirectorAppendShot{Title: "接续镜", Continuity: "continue_prev"})
				}
				result, err := q.Compile(doc)
				require.NoError(t, err)
				doc = result.Document
				parentID = result.Applied.CreatedShotIDs[size-1]
			}

			want := [][2]float64{{660, 100}, {1060, 100}, {260, 608}, {660, 608}}
			for i, shot := range doc.Nodes[3:] {
				require.Equal(t, want[i], [2]float64{shot.X, shot.Y})
			}
			requireCanvasDirectorDisjoint(t, doc.Nodes)
		})
	}
}

func TestCanvasDirectorPatchKeepsUngroupedShotsWithinCanvas(t *testing.T) {
	for _, y := range []float64{100, 9999588} {
		root := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 9999500, Y: y}
		doc := storyboardTestDocument()
		doc.Nodes = append(doc.Nodes, root)
		q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion,
			AppendShots: []CanvasDirectorAppendShot{{Title: "续镜", AfterNodeID: root.ID}},
		}

		result, err := q.Compile(doc)
		require.NoError(t, err)
		shot := result.Document.Nodes[1]
		require.True(t, canvasDirectorCard(shot).withinCanvas())
		if y == 100 {
			require.Equal(t, [2]float64{root.X, 608}, [2]float64{shot.X, shot.Y})
		}
		requireCanvasDirectorDisjoint(t, result.Document.Nodes)
	}
}

func TestCanvasDirectorPatchBalancesDetachedGallerySeparately(t *testing.T) {
	root := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 260, Y: 100}
	doc := storyboardTestDocument()
	doc.Nodes = append(doc.Nodes, root)
	q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion,
		AddAnchors:  []CanvasDirectorAddAnchor{{Key: "gallery", Title: "独立设定"}},
		AppendShots: []CanvasDirectorAppendShot{{Title: "续镜", AfterNodeID: root.ID}},
	}
	for range 4 {
		q.AppendShots = append(q.AppendShots, CanvasDirectorAppendShot{Title: "独立镜", AnchorKeys: []string{"gallery"}})
	}

	result, err := q.Compile(doc)
	require.NoError(t, err)
	want := [][2]float64{{80, 976}, {660, 100}, {480, 632}, {880, 632}, {480, 1140}, {880, 1140}}
	for i, node := range result.Document.Nodes[1:] {
		require.Equal(t, want[i], [2]float64{node.X, node.Y})
	}
	requireCanvasDirectorDisjoint(t, result.Document.Nodes)
}

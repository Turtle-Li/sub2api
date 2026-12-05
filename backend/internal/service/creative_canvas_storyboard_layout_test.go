package service

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCanvasStoryboardLayoutWrapsAndEnclosesCardsBelowExistingNodes(t *testing.T) {
	old := storyboardTestDocument()
	old.Nodes = make([]CanvasNode, 3, 4)
	copy(old.Nodes, []CanvasNode{
		{ID: uuid.NewString(), Kind: "note", X: 80, Y: 410, Height: 680},
		{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 10, Y: 625.75, Height: 900.75},
		{ID: uuid.NewString(), Kind: "video-draft", X: 30, Y: 850},
	})
	old.Edges = make([]CanvasEdge, 1, 2)
	old.Edges[0] = CanvasEdge{Source: old.Nodes[0].ID, Target: old.Nodes[2].ID}
	q := storyboardTestRequest()
	q.Anchors = make([]CanvasStoryboardAnchor, 6)
	keys := []string{"a", "b", "c", "d", "e", "f"}
	for i, key := range keys {
		q.Anchors[i] = CanvasStoryboardAnchor{Key: key, Title: key}
	}
	q.Shots = make([]CanvasStoryboardShot, 8)
	for i := range q.Shots {
		q.Shots[i] = CanvasStoryboardShot{Title: "镜头", AnchorKeys: keys}
	}

	compiled, err := q.Compile(old)
	require.NoError(t, err)
	const baseY = 1647.0 // round(625.75 + 900.75 + 120)
	doc, created := compiled.Document, compiled.Created
	require.Equal(t, old.Viewport, doc.Viewport)
	require.Equal(t, old.Nodes, doc.Nodes[:3])
	require.Equal(t, old.Edges, doc.Edges[:1])
	require.Zero(t, old.Nodes[:4][3], "append must not overwrite the caller's slice backing array")
	require.Zero(t, old.Edges[:2][1], "append must not overwrite the caller's slice backing array")
	require.Len(t, doc.Nodes, 18)
	require.Equal(t, 13, created.EdgeCount, "connect the six notes at the head of the seven-link chain only")
	require.Len(t, created.AnchorNodeIDs, 6)
	require.Len(t, created.ShotNodeIDs, 8)
	group := doc.Nodes[3]
	require.Equal(t, CanvasNode{
		ID: created.GroupID, Kind: CanvasNodeKindGroup, X: 48, Y: baseY - 52,
		Width: 1984, Height: 1620, Title: q.Title, Color: "teal",
	}, group)
	require.Greater(t, group.Y, old.Nodes[1].Y+old.Nodes[1].Height)
	for i, n := range doc.Nodes[4:10] {
		require.Equal(t, CanvasNode{
			ID: created.AnchorNodeIDs[i], Kind: "note", X: 80, Y: baseY + float64(i*260),
			Width: 296, Height: 232, Title: keys[i], Color: "amber",
		}, n)
	}
	for i, n := range doc.Nodes[10:] {
		require.Equal(t, CanvasNode{
			ID: created.ShotNodeIDs[i], Kind: "video-draft", X: 480 + float64(i%4*400), Y: baseY + 306 + float64(i/4*508),
			Title: "镜头",
		}, n)
	}
	requireCanvasDirectorDisjoint(t, doc.Nodes[4:])
	require.NoError(t, doc.Validate())

	q.Anchors, q.Shots = nil, q.Shots[:1]
	second, err := q.Compile(doc)
	require.NoError(t, err)
	require.Equal(t, group.Y+group.Height+120, second.Document.Nodes[len(doc.Nodes)+1].Y)
}

func TestCanvasStoryboardLayoutKeepsCardsAndPaddedGroupWithinCanvas(t *testing.T) {
	for _, tc := range []struct {
		name string
		y    float64
	}{
		{name: "shot and group would overflow", y: 9_999_500},
		{name: "only group padding would overflow", y: 9_999_235},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := storyboardTestDocument()
			note := CanvasNode{ID: uuid.NewString(), Kind: "note", X: 80, Y: tc.y}
			old.Nodes = append(old.Nodes, note)
			q := storyboardTestRequest()
			q.Shots[0].AnchorKeys = []string{q.Anchors[0].Key}

			result, err := q.Compile(old)
			require.NoError(t, err)
			nodes := result.Document.Nodes
			require.Len(t, nodes, 4)
			require.Equal(t, note, nodes[0])
			for _, node := range nodes[1:] {
				frame := canvasDirectorCard(node)
				require.True(t, frame.withinCanvas(), "%s must fit: %+v", node.Kind, frame)
				require.False(t, frame.overlaps(canvasDirectorCard(note)), "%s must not overlap the existing note", node.Kind)
			}
			requireCanvasDirectorEncloses(t, canvasDirectorCard(nodes[1]).groupContentArea(), canvasDirectorNodeBounds(nodes[2:]))
			requireCanvasDirectorDisjoint(t, nodes[2:])
			_, err = result.Document.ValidatedLineage()
			require.NoError(t, err)
		})
	}
}

func TestCanvasDirectorGalleryRejectsWhenNoSpace(t *testing.T) {
	occupied := []canvasDirectorRect{canvasDirectorBoardBounds()}
	for _, grouped := range []bool{false, true} {
		_, err := placeCanvasDirectorGallery(1, 1, occupied, grouped)
		require.ErrorIs(t, err, ErrCanvasInvalid)
	}
}

func TestCanvasStoryboardBalancesShotGridBesideCenteredAnchors(t *testing.T) {
	for _, tc := range []struct {
		name              string
		shots, cols, rows int
		anchorY, groupH   float64
	}{
		{name: "one shot", shots: 1, cols: 1, rows: 1, anchorY: 170, groupH: 500},
		{name: "two shots", shots: 2, cols: 2, rows: 1, anchorY: 170, groupH: 500},
		{name: "three shots", shots: 3, cols: 3, rows: 1, anchorY: 170, groupH: 500},
		{name: "four shots", shots: 4, cols: 2, rows: 2, anchorY: 424, groupH: 1008},
		{name: "five shots", shots: 5, cols: 3, rows: 2, anchorY: 424, groupH: 1008},
		{name: "six shots", shots: 6, cols: 3, rows: 2, anchorY: 424, groupH: 1008},
		{name: "seven shots", shots: 7, cols: 4, rows: 2, anchorY: 424, groupH: 1008},
		{name: "eight shots", shots: 8, cols: 4, rows: 2, anchorY: 424, groupH: 1008},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := storyboardTestRequest()
			for len(q.Shots) < tc.shots {
				q.Shots = append(q.Shots, q.Shots[0])
			}
			result, err := q.Compile(storyboardTestDocument())
			require.NoError(t, err)
			nodes := result.Document.Nodes
			group, anchor, shots := nodes[0], nodes[1], nodes[2:]
			require.Equal(t, [2]float64{80, tc.anchorY}, [2]float64{anchor.X, anchor.Y})
			require.Equal(t, tc.groupH, group.Height)
			require.Len(t, shots, tc.shots)
			for i, shot := range shots {
				want := [2]float64{480 + float64(i%tc.cols*400), 80 + float64(i/tc.cols*508)}
				require.Equal(t, want, [2]float64{shot.X, shot.Y}, "shot %d", i+1)
			}
			anchorFrame, shotFrame := canvasDirectorCard(anchor), canvasDirectorNodeBounds(shots)
			require.Equal(t, 104.0, shotFrame.left-anchorFrame.right)
			require.Equal(t, anchorFrame.top+anchorFrame.bottom, shotFrame.top+shotFrame.bottom, "columns share a vertical center")
			for row := 1; row < tc.rows; row++ {
				require.Equal(t, 96.0, shots[row*tc.cols].Y-canvasDirectorCard(shots[(row-1)*tc.cols]).bottom)
			}
			requireCanvasDirectorEncloses(t, canvasDirectorCard(group).groupContentArea(), canvasDirectorNodeBounds(nodes[1:]))
			requireCanvasDirectorDisjoint(t, nodes[1:])
		})
	}
}

func requireCanvasDirectorDisjoint(t *testing.T, nodes []CanvasNode) {
	t.Helper()
	for i, node := range nodes {
		for _, prior := range nodes[:i] {
			require.False(t, canvasDirectorCard(node).overlaps(canvasDirectorCard(prior)), "cards %q and %q overlap", prior.Title, node.Title)
		}
	}
}

func canvasDirectorNodeBounds(nodes []CanvasNode) canvasDirectorRect {
	frame := canvasDirectorCard(nodes[0])
	for _, n := range nodes[1:] {
		frame = frame.union(canvasDirectorCard(n))
	}
	return frame
}

func TestCanvasStoryboardLayoutUsesDefaultNodeHeights(t *testing.T) {
	q := storyboardTestRequest()
	q.Anchors = nil
	empty, err := q.Compile(storyboardTestDocument())
	require.NoError(t, err)
	require.Equal(t, CanvasNode{ID: empty.Created.GroupID, Kind: CanvasNodeKindGroup, Title: q.Title,
		Color: "teal", X: 48, Y: 28, Width: 384, Height: 500}, empty.Document.Nodes[0])
	require.EqualValues(t, 80, empty.Document.Nodes[1].Y)
	require.NotNil(t, empty.Created.AnchorNodeIDs)
	require.Empty(t, empty.Created.AnchorNodeIDs)
	for _, tc := range []struct {
		node   CanvasNode
		height float64
	}{
		{CanvasNode{Kind: "image", Image: &CanvasImage{Batch: "batch", Item: "item"}}, 344},
		{CanvasNode{Kind: "video", VideoID: uuid.NewString()}, 364},
		{CanvasNode{Kind: "video-draft"}, 412},
		{CanvasNode{Kind: "note"}, 232},
		{CanvasNode{Kind: CanvasNodeKindGroup}, 360},
	} {
		t.Run(tc.node.Kind, func(t *testing.T) {
			old := storyboardTestDocument()
			tc.node.ID, tc.node.Y = uuid.NewString(), -1000.25
			old.Nodes = append(old.Nodes, tc.node)
			compiled, err := q.Compile(old)
			require.NoError(t, err)
			require.Equal(t, -1000+tc.height+120, compiled.Document.Nodes[2].Y)
		})
	}
}

func TestCanvasStoryboardEnforcesMergedNodeAndEdgeLimits(t *testing.T) {
	q := storyboardTestRequest()
	q.Anchors = nil
	old := storyboardTestDocument()
	for range 158 {
		old.Nodes = append(old.Nodes, CanvasNode{ID: uuid.NewString(), Kind: "note"})
	}
	compiled, err := q.Compile(old)
	require.NoError(t, err)
	require.Len(t, compiled.Document.Nodes, 160)
	old.Nodes = append(old.Nodes, CanvasNode{ID: uuid.NewString(), Kind: "note"})
	_, err = q.Compile(old)
	require.ErrorIs(t, err, ErrCanvasLimit)

	old.Nodes = old.Nodes[:40]
	for range 8 {
		old.Nodes = append(old.Nodes, CanvasNode{ID: uuid.NewString(), Kind: "video-draft"})
	}
	for i := range 320 {
		old.Edges = append(old.Edges, CanvasEdge{Source: old.Nodes[i%40].ID, Target: old.Nodes[40+i/40].ID})
	}
	require.NoError(t, old.Validate())
	q = storyboardTestRequest()
	q.Shots[0].AnchorKeys = []string{"cast", "missing", "cast"}
	_, err = q.Compile(old)
	require.ErrorIs(t, err, ErrCanvasLimit)
	compiled, err = q.Compile(CanvasDocument{Viewport: old.Viewport, Nodes: old.Nodes, Edges: old.Edges[:319]})
	require.NoError(t, err)
	require.Len(t, compiled.Document.Edges, 320)
	require.Equal(t, 1, compiled.Created.EdgeCount)
}

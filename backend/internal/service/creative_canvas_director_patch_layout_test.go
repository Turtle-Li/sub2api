package service

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCanvasDirectorPatchExtendsChainAroundCardsAndExpandsItsGroup(t *testing.T) {
	outer := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 0, Y: 0, Width: 1000, Height: 800}
	group := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 56, Y: 60, Width: 530, Height: 540, Color: "teal"}
	root := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 100, Y: 110}
	blocker1 := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 500, Y: 110}
	blocker2 := CanvasNode{ID: uuid.NewString(), Kind: "note", X: 500, Y: 594, Width: 420, Height: 300}
	old := storyboardTestDocument()
	old.Nodes = []CanvasNode{outer, group, root, blocker1, blocker2}
	q := CanvasDirectorPatchRequest{
		Revision: 5, GraphVersion: CanvasExtensionVersion,
		AddAnchors: []CanvasDirectorAddAnchor{{Key: "gallery", Title: "独立设定"}},
		AppendShots: []CanvasDirectorAppendShot{
			{Title: "续镜", AfterNodeID: root.ID}, {Title: "接续镜", Continuity: "continue_prev"},
			{Title: "并行镜", AfterNodeID: root.ID}, {Title: "独立镜", Continuity: "root", AnchorKeys: []string{"gallery"}},
		},
	}

	result, err := q.Compile(old)
	require.NoError(t, err)
	nodes := result.Document.Nodes
	require.Equal(t, group, old.Nodes[1])
	require.Equal(t, outer, nodes[0], "do not grow an overlapping but less specific group")
	require.Equal(t, old.Nodes[2:], nodes[2:5], "existing non-group cards do not move")
	requireCanvasDirectorEncloses(t, canvasDirectorCard(nodes[1]), canvasDirectorCard(group))
	for _, shot := range nodes[6:9] {
		requireCanvasDirectorEncloses(t, canvasDirectorCard(nodes[1]).groupContentArea(), canvasDirectorCard(shot))
		require.False(t, canvasDirectorCard(shot).overlaps(canvasDirectorCard(outer)), "the outer group blocks the first wrapped row")
	}
	group.Width, group.Height = 1196, 1514
	require.Equal(t, group, nodes[1])
	wantPositions := [][2]float64{{80, 1784}, {100, 1126}, {500, 1126}, {900, 1126}, {480, 1694}}
	for i, n := range nodes[5:] {
		require.Equal(t, wantPositions[i], [2]float64{n.X, n.Y}, n.Title)
	}
	requireCanvasDirectorDisjoint(t, nodes[2:])
}

func TestCanvasDirectorPatchKeepsContinuationsInTheirGroupAcrossRequests(t *testing.T) {
	group := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 48, Y: 28, Width: 384, Height: 500}
	neighbor := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 470, Y: 70, Width: 320, Height: 430}
	root := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 80, Y: 80}
	neighborFrame := canvasDirectorCard(neighbor)
	requireCanvasDirectorEncloses(t, neighborFrame, canvasDirectorShotFrame(480, 80))
	old := storyboardTestDocument()
	old.Nodes = []CanvasNode{group, neighbor, root}
	q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion,
		AppendShots: []CanvasDirectorAppendShot{{Title: "续镜", AfterNodeID: root.ID}},
	}

	first, err := q.Compile(old)
	require.NoError(t, err)
	firstGroup, firstShot := first.Document.Nodes[0], first.Document.Nodes[3]
	require.Equal(t, neighbor, first.Document.Nodes[1])
	require.False(t, canvasDirectorCard(firstShot).overlaps(neighborFrame), "the empty group blocks the preferred right slot")
	require.NotEqual(t, group, firstGroup)
	requireCanvasDirectorEncloses(t, canvasDirectorCard(firstGroup).groupContentArea(), canvasDirectorCard(firstShot))

	q.Revision++
	q.AppendShots[0].AfterNodeID = firstShot.ID
	second, err := q.Compile(first.Document)
	require.NoError(t, err)
	secondGroup, secondShot := second.Document.Nodes[0], second.Document.Nodes[4]
	require.Equal(t, neighbor, second.Document.Nodes[1], "the second request must not expand the empty group")
	require.NotEqual(t, firstGroup, secondGroup)
	requireCanvasDirectorEncloses(t, canvasDirectorCard(secondGroup), canvasDirectorCard(firstGroup))
	requireCanvasDirectorEncloses(t, canvasDirectorCard(secondGroup).groupContentArea(), canvasDirectorCard(secondShot))
	require.False(t, canvasDirectorCard(secondShot).overlaps(neighborFrame))
	require.Equal(t, firstShot.ID, second.Lineage.Parent[secondShot.ID].Source)
}

func TestCanvasDirectorPatchBalancesContinuationsInStoryboardGroups(t *testing.T) {
	for _, tc := range []struct {
		name   string
		shots  int
		want   [2][2]float64
		groupW float64
		groupH float64
	}{
		{name: "full three-column row wraps", shots: 3, want: [2][2]float64{{480, 588}, {880, 588}}, groupW: 1584, groupH: 1008},
		{name: "two-column grid adds a complete third row", shots: 4, want: [2][2]float64{{480, 1096}, {880, 1096}}, groupW: 1184, groupH: 1516},
		{name: "four-column layout fills its fourth slot", shots: 7, want: [2][2]float64{{1680, 588}, {480, 1096}}, groupW: 1984, groupH: 1516},
		{name: "existing four-column rows retain their width", shots: 8, want: [2][2]float64{{480, 1096}, {880, 1096}}, groupW: 1984, groupH: 1516},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storyboard := storyboardTestRequest()
			for len(storyboard.Shots) < tc.shots {
				storyboard.Shots = append(storyboard.Shots, storyboard.Shots[0])
			}
			initial, err := storyboard.Compile(storyboardTestDocument())
			require.NoError(t, err)
			old := initial.Document
			q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion,
				AppendShots: []CanvasDirectorAppendShot{
					{Title: "续镜一", AfterNodeID: old.Nodes[len(old.Nodes)-1].ID},
					{Title: "续镜二", Continuity: "continue_prev"},
				},
			}

			result, err := q.Compile(old)
			require.NoError(t, err)
			nodes := result.Document.Nodes
			require.Len(t, nodes, len(old.Nodes)+len(tc.want))
			require.Equal(t, old.Nodes[1:], nodes[1:len(old.Nodes)])
			require.Equal(t, old.Edges, result.Document.Edges[:len(old.Edges)])
			group := old.Nodes[0]
			requireCanvasDirectorEncloses(t, canvasDirectorCard(nodes[0]), canvasDirectorCard(group))
			require.Equal(t, tc.groupW, group.Width)
			group.Height = tc.groupH
			require.Equal(t, group, nodes[0])
			for i, shot := range nodes[len(old.Nodes):] {
				require.Equal(t, tc.want[i], [2]float64{shot.X, shot.Y})
				requireCanvasDirectorEncloses(t, canvasDirectorCard(nodes[0]).groupContentArea(), canvasDirectorCard(shot))
			}
			requireCanvasDirectorDisjoint(t, nodes[1:])
		})
	}
}

func TestCanvasDirectorPatchCountsOnlyGroupMediaOnParentsRow(t *testing.T) {
	group := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: -350, Y: 40, Width: 1600, Height: 600}
	root := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 900, Y: 306}
	image := CanvasNode{ID: uuid.NewString(), Kind: "image", X: 100, Y: 101, Image: &CanvasImage{Batch: "batch", Item: "item"}}
	video := CanvasNode{ID: uuid.NewString(), Kind: "video", X: 500, Y: 266, VideoID: uuid.NewString()}
	note := CanvasNode{ID: uuid.NewString(), Kind: "note", X: -300, Y: 306}
	outside := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: -700, Y: 306}
	otherRow := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 900, Y: 100}

	updated, shot := compileCanvasDirectorLayoutContinuation(t, group, root, image, video, note, outside, otherRow)
	require.Equal(t, [2]float64{100, 814}, [2]float64{shot.X, shot.Y})
	requireCanvasDirectorEncloses(t, canvasDirectorCard(updated).groupContentArea(), canvasDirectorCard(shot))
}

func TestCanvasDirectorPatchWrapsToFirstColumnOfManuallySizedGroup(t *testing.T) {
	group := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 100, Y: 60, Width: 1200, Height: 540}
	first := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 100, Y: 110}
	second := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 500, Y: 110}
	parent := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 900, Y: 110}

	updated, shot := compileCanvasDirectorLayoutContinuation(t, group, parent, first, second)
	require.Equal(t, [2]float64{100, 618}, [2]float64{shot.X, shot.Y})
	requireCanvasDirectorEncloses(t, canvasDirectorCard(updated), canvasDirectorCard(group))
	requireCanvasDirectorEncloses(t, canvasDirectorCard(updated).groupContentArea(), canvasDirectorCard(shot))
}

func TestCanvasDirectorPatchPlacesAttachedNotesLeftAboveThenInGallery(t *testing.T) {
	root := CanvasNode{ID: uuid.NewString(), Kind: "image", X: 500, Y: 500, Image: &CanvasImage{Batch: "batch", Item: "item"}}
	old := storyboardTestDocument()
	old.Nodes = append(old.Nodes, root)
	q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion}
	for _, title := range []string{"left", "above", "below"} {
		q.AddAnchors = append(q.AddAnchors, CanvasDirectorAddAnchor{Title: title, AttachToNodeIDs: []string{root.ID}})
	}

	result, err := q.Compile(old)
	require.NoError(t, err)
	wantPositions := [][2]float64{{100, 500}, {500, 240}, {80, 964}}
	for i, n := range result.Document.Nodes[1:] {
		require.Equal(t, wantPositions[i], [2]float64{n.X, n.Y}, n.Title)
	}
}

func TestCanvasDirectorPatchKeepsDetachedGalleryWithinCanvas(t *testing.T) {
	for _, scan := range []bool{false, true} {
		old := storyboardTestDocument()
		old.Nodes = []CanvasNode{{ID: uuid.NewString(), Kind: "note", X: 80, Y: 9_999_500}}
		if scan {
			old.Nodes = append(old.Nodes,
				CanvasNode{ID: uuid.NewString(), Kind: "note", X: 80, Y: -9_999_900},
				CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 48, Y: 28, Width: 800, Height: 430},
			)
		}
		q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion,
			AddAnchors:  []CanvasDirectorAddAnchor{{Key: "gallery", Title: "独立设定"}},
			AppendShots: []CanvasDirectorAppendShot{{Title: "独立镜", AnchorKeys: []string{"gallery"}}},
		}

		result, err := q.Compile(old)
		require.NoError(t, err)
		nodes := result.Document.Nodes
		require.Equal(t, old.Nodes, nodes[:len(old.Nodes)])
		for _, n := range nodes[len(old.Nodes):] {
			require.True(t, canvasDirectorCard(n).withinCanvas(), "%s must fit with scan=%t: %+v", n.Title, scan, canvasDirectorCard(n))
		}
		requireCanvasDirectorDisjoint(t, nodes)
		note, shot := nodes[len(old.Nodes)], nodes[len(old.Nodes)+1]
		require.Equal(t, 400.0, shot.X-note.X)
		require.Equal(t, 90.0, note.Y-shot.Y)
		_, err = result.Document.ValidatedLineage()
		require.NoError(t, err)
	}
}

func TestCanvasDirectorPatchKeepsAttachedNoteWithinCanvas(t *testing.T) {
	for _, tc := range []struct {
		name string
		x    float64
		want [2]float64
	}{
		{name: "above the target", x: 480, want: [2]float64{480, 9_999_590}},
		{name: "gallery when neither attached slot fits", x: 9_999_800, want: [2]float64{80, 9_999_498}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Legacy documents allow the target's origin near the edge even if the full card does not fit.
			root := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: tc.x, Y: 9_999_850}
			old := storyboardTestDocument()
			old.Nodes = append(old.Nodes, root)
			q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion,
				AddAnchors: []CanvasDirectorAddAnchor{{Title: "贴附便签", AttachToNodeIDs: []string{root.ID}}},
			}

			result, err := q.Compile(old)
			require.NoError(t, err)
			note := result.Document.Nodes[1]
			require.Equal(t, root, result.Document.Nodes[0])
			require.True(t, canvasDirectorCard(note).withinCanvas())
			require.Equal(t, tc.want, [2]float64{note.X, note.Y})
			requireCanvasDirectorDisjoint(t, result.Document.Nodes)
			require.Equal(t, CanvasEdge{Source: note.ID, Target: root.ID}, result.Document.Edges[0])
		})
	}
}

func TestCanvasDirectorPatchPlacesAttachedNotesAroundGroups(t *testing.T) {
	edgeTarget := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 480, Y: 9_999_500}
	edgeGroup := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 60, Y: 9_999_480, Width: 220, Height: 270}
	target := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 480, Y: 500}
	owner := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 48, Y: 190, Width: 784, Height: 1310}
	leftGroup := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 0, Y: 480, Width: 220, Height: 270}
	aboveNote := CanvasNode{ID: uuid.NewString(), Kind: "note", X: 480, Y: 240}

	for _, tc := range []struct {
		name        string
		target      CanvasNode
		obstacles   []CanvasNode
		insideOwner bool
		want        [2]float64
	}{
		{name: "ungrouped at the bottom edge", target: edgeTarget, obstacles: []CanvasNode{edgeGroup}, want: [2]float64{480, 9_999_240}},
		{name: "grouped with an unrelated group at left", target: target, obstacles: []CanvasNode{owner, leftGroup}, insideOwner: true, want: [2]float64{480, 240}},
		{name: "left slot stays usable inside the target group", target: target, obstacles: []CanvasNode{owner}, insideOwner: true, want: [2]float64{80, 500}},
		{name: "gallery avoids both groups when both attached slots are blocked", target: target, obstacles: []CanvasNode{owner, leftGroup, aboveNote}, want: [2]float64{80, 1620}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := storyboardTestDocument()
			old.Nodes = append([]CanvasNode{tc.target}, tc.obstacles...)
			q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion,
				AddAnchors: []CanvasDirectorAddAnchor{{Title: "贴附便签", AttachToNodeIDs: []string{tc.target.ID}}},
			}

			result, err := q.Compile(old)
			require.NoError(t, err)
			nodes := result.Document.Nodes
			require.Len(t, nodes, len(old.Nodes)+1)
			require.Equal(t, old.Nodes, nodes[:len(old.Nodes)])
			note := nodes[len(old.Nodes)]
			require.Equal(t, tc.want, [2]float64{note.X, note.Y})
			frame, board := canvasDirectorCard(note), canvasDirectorBoardBounds()
			require.Greater(t, frame.left, board.left)
			require.Greater(t, frame.top, board.top)
			require.Less(t, frame.right, board.right)
			require.Less(t, frame.bottom, board.bottom)
			for _, node := range old.Nodes {
				bounds := canvasDirectorCard(node)
				if tc.insideOwner && node.ID == owner.ID {
					requireCanvasDirectorEncloses(t, bounds, frame)
					continue
				}
				require.False(t, frame.overlaps(bounds), "note %+v overlaps %s %+v", frame, node.Kind, bounds)
			}
			require.Equal(t, []CanvasEdge{{Source: note.ID, Target: tc.target.ID}}, result.Document.Edges)
		})
	}
}

func TestCanvasDirectorPatchExpandsUpwardWithoutRoundingOldBottomInward(t *testing.T) {
	group := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 70, Y: -400, Width: 530, Height: 400.2}
	root := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 380, Y: -599.1}
	updated, shot := compileCanvasDirectorLayoutContinuation(t, group, root)
	require.Equal(t, 780.0, shot.X)
	require.Equal(t, root.Y, shot.Y)
	require.Less(t, updated.Y, group.Y)
	requireCanvasDirectorEncloses(t, canvasDirectorCard(updated), canvasDirectorCard(group))
	requireCanvasDirectorEncloses(t, canvasDirectorCard(updated).groupContentArea(), canvasDirectorCard(shot))
}

func TestCanvasDirectorPatchWrapsContinuationWithinGroupLimits(t *testing.T) {
	tests := []struct {
		name       string
		y, height  float64
		rootY      float64
		growsDown  bool
		prefersRow bool
	}{
		{name: "near both limits", y: 200, height: 3950, rootY: 100, prefersRow: true},
		{name: "can grow vertically", y: 200, height: 460, rootY: 210, growsDown: true},
		{name: "at the canvas bottom", y: 9996050, height: 3950, rootY: 9999580},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			group := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 70, Y: tt.y, Width: 3990, Height: tt.height}
			root := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 3890, Y: tt.rootY}
			updated, shot := compileCanvasDirectorLayoutContinuation(t, group, root)
			requireCanvasDirectorEncloses(t, canvasDirectorCard(updated), canvasDirectorCard(group))
			requireCanvasDirectorEncloses(t, canvasDirectorCard(updated).groupContentArea(), canvasDirectorCard(shot))
			require.LessOrEqual(t, updated.Width, 4000.0)
			require.LessOrEqual(t, updated.Height, 4000.0)
			if tt.growsDown {
				require.Greater(t, canvasDirectorCard(updated).bottom, canvasDirectorCard(group).bottom)
			} else {
				require.Equal(t, group, updated)
			}
			if tt.prefersRow {
				require.GreaterOrEqual(t, shot.Y, canvasDirectorCard(root).bottom)
			}
		})
	}
}

func TestCanvasDirectorPatchRejectsGroupPaddingPastCanvasEdge(t *testing.T) {
	group := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 9999250, Y: 200, Width: 740, Height: 1000}
	root := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 9999256, Y: 300}
	updated, shot := compileCanvasDirectorLayoutContinuation(t, group, root)
	require.Equal(t, group, updated)
	requireCanvasDirectorEncloses(t, canvasDirectorCard(updated).groupContentArea(), canvasDirectorCard(shot))
}

func TestCanvasDirectorPatchPlacesContinuationOutsideFullGroupWithoutMovingIt(t *testing.T) {
	tests := []struct {
		name       string
		x, y       float64
		blockRight bool
	}{
		{name: "right column occupied", x: 70, y: 200, blockRight: true},
		{name: "no right column at the canvas corner", x: 9996000, y: 9996000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			group := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: tt.x, Y: tt.y, Width: 4000, Height: 4000}
			root := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: tt.x + 3630, Y: tt.y - 100}
			left := CanvasNode{ID: uuid.NewString(), Kind: "note", X: tt.x, Y: tt.y, Width: 3630, Height: 4000}
			below := CanvasNode{ID: uuid.NewString(), Kind: "note", X: root.X, Y: tt.y + 312, Width: 370, Height: 3688}
			blockers := []CanvasNode{left, below}
			if tt.blockRight {
				blockers = append(blockers, CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: tt.x + 4030, Y: root.Y})
			}
			updated, shot := compileCanvasDirectorLayoutContinuation(t, group, root, blockers...)
			require.Equal(t, group, updated)
			require.False(t, canvasDirectorCard(shot).overlaps(canvasDirectorCard(updated)))
		})
	}
}

func compileCanvasDirectorLayoutContinuation(t *testing.T, group, root CanvasNode, blockers ...CanvasNode) (CanvasNode, CanvasNode) {
	t.Helper()
	old := storyboardTestDocument()
	old.Nodes = append([]CanvasNode{group, root}, blockers...)
	_, err := old.ValidatedLineage()
	require.NoError(t, err)
	q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion,
		AppendShots: []CanvasDirectorAppendShot{{Title: "one", AfterNodeID: root.ID}},
	}

	result, err := q.Compile(old)
	require.NoError(t, err)
	_, err = result.Document.ValidatedLineage()
	require.NoError(t, err)
	nodes := result.Document.Nodes
	require.Len(t, nodes, len(old.Nodes)+1)
	require.Equal(t, old.Nodes[1:], nodes[1:len(old.Nodes)])
	shot := nodes[len(old.Nodes)]
	frame := canvasDirectorCard(shot)
	require.True(t, canvasCoord(frame.right) && canvasCoord(frame.bottom))
	for _, node := range nodes[1:len(old.Nodes)] {
		require.False(t, frame.overlaps(canvasDirectorCard(node)), "new shot overlaps %s", node.ID)
	}
	return nodes[0], shot
}

func requireCanvasDirectorEncloses(t *testing.T, outer, inner canvasDirectorRect) {
	t.Helper()
	require.LessOrEqual(t, outer.left, inner.left, "left edge")
	require.LessOrEqual(t, outer.top, inner.top, "top edge")
	require.GreaterOrEqual(t, outer.right, inner.right, "right edge")
	require.GreaterOrEqual(t, outer.bottom, inner.bottom, "bottom edge")
}

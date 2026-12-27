package service

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func canvasPatchText(value string) *string { return &value }

func TestCanvasDirectorPatchCompilesWhitelistedChangesAndEdges(t *testing.T) {
	image := CanvasNode{ID: uuid.NewString(), Kind: "image", X: 400, Y: 100, Image: &CanvasImage{Batch: "batch", Item: "item"}}
	video := CanvasNode{ID: uuid.NewString(), Kind: "video", X: 800, Y: 100, VideoID: uuid.NewString()}
	draft := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 1200, Y: 100, PinnedID: uuid.NewString(), Prompt: "old prompt"}
	follow := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", X: 1600, Y: 100}
	group := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, X: 80, Y: -900, Color: "teal"}
	note := CanvasNode{ID: uuid.NewString(), Kind: "note", X: 80, Y: -400, Prompt: "old note", Color: "amber"}
	old := storyboardTestDocument()
	old.Nodes = []CanvasNode{image, video, draft, follow, group, note}
	old.Edges = []CanvasEdge{
		{Source: image.ID, Target: draft.ID, Role: CanvasEdgeRoleFirstFrame},
		{Source: draft.ID, Target: follow.ID, TakeID: draft.PinnedID},
	}
	title, prompt := strings.Repeat("镜", 120), strings.Repeat("字", 4000)
	q := CanvasDirectorPatchRequest{
		Revision: 5, GraphVersion: CanvasExtensionVersion,
		Updates: []CanvasDirectorNodeUpdate{
			{NodeID: draft.ID, Title: canvasPatchText("　" + title + " "), Prompt: &prompt},
			{NodeID: note.ID, Prompt: canvasPatchText(""), Color: canvasPatchText("")},
			{NodeID: group.ID, Color: canvasPatchText("violet")},
		},
		AddAnchors: []CanvasDirectorAddAnchor{
			{Key: "cast", Title: " 人物 ", Content: "设定", AttachToNodeIDs: []string{image.ID, image.ID, draft.ID, draft.ID}},
			{Key: "night", Title: "夜景", Color: "blue"},
		},
		AppendShots: []CanvasDirectorAppendShot{
			{AfterNodeID: draft.ID, Title: " 一 ", AnchorKeys: []string{"cast-more", "cast", "cast"}},
			{Title: "二", Continuity: "continue_prev", AnchorKeys: []string{"cast", "night"}},
			{Title: "三", Continuity: "continue_prev", AnchorKeys: []string{"cast", "night"}},
			{AfterNodeID: video.ID, EdgeRole: CanvasEdgeRoleReference, Title: "四", Continuity: "continue_prev", AnchorKeys: []string{"cast"}},
			{Title: "五", AnchorKeys: []string{"cast"}},
			{Title: "六", Continuity: "root", AnchorKeys: []string{"night"}},
			{AfterNodeID: image.ID, EdgeRole: CanvasEdgeRoleFirstFrame, Title: "七", AnchorKeys: []string{"cast-more"}},
		},
	}

	result, err := q.Compile(old)
	require.NoError(t, err)
	doc, applied := result.Document, result.Applied
	require.Equal(t, old.Viewport, doc.Viewport)
	require.Equal(t, draft, old.Nodes[2], "the caller's document is unchanged")
	require.Equal(t, []string{draft.ID, note.ID, group.ID}, applied.UpdatedNodeIDs)
	draft.Title, draft.Prompt, group.Color, note.Prompt, note.Color = title, prompt, "violet", "", ""
	require.Equal(t, []CanvasNode{image, video, draft, follow, group, note}, doc.Nodes[:len(old.Nodes)])
	require.Equal(t, old.Edges, doc.Edges[:len(old.Edges)])
	anchors, shots := applied.CreatedAnchorIDs, applied.CreatedShotIDs
	require.Len(t, anchors, 2)
	require.Len(t, shots, 7)
	require.Equal(t, "人物", doc.Nodes[6].Title)
	require.Equal(t, "设定", doc.Nodes[6].Prompt)
	require.Equal(t, "amber", doc.Nodes[6].Color)
	require.Equal(t, "blue", doc.Nodes[7].Color)
	require.Equal(t, "一", doc.Nodes[8].Title)
	require.Equal(t, shots[0], doc.Nodes[8].ID)
	require.Equal(t, []CanvasEdge{
		{Source: anchors[0], Target: image.ID}, {Source: anchors[0], Target: draft.ID},
		{Source: anchors[0], Target: shots[0]}, {Source: draft.ID, Target: shots[0]},
		{Source: anchors[1], Target: shots[1]}, {Source: shots[0], Target: shots[1]},
		{Source: shots[1], Target: shots[2]},
		{Source: anchors[0], Target: shots[3]}, {Source: video.ID, Target: shots[3], Role: CanvasEdgeRoleReference},
		{Source: anchors[0], Target: shots[4]}, {Source: anchors[1], Target: shots[5]},
		{Source: image.ID, Target: shots[6], Role: CanvasEdgeRoleFirstFrame},
	}, doc.Edges[len(old.Edges):])
	require.Equal(t, 12, applied.EdgeCount)
	require.Equal(t, CanvasDraftInput{CanvasInput: CanvasInput{Image: image.Image}}, result.Lineage.DraftInput(shots[2]))
	require.Equal(t, CanvasDraftInput{References: []CanvasInput{{VideoID: video.VideoID}}}, result.Lineage.DraftInput(shots[3]))
	require.Equal(t, CanvasDraftInput{}, result.Lineage.DraftInput(shots[4]))
}

func TestCanvasDirectorPatchRejectsInvalidOperations(t *testing.T) {
	old := storyboardTestDocument()
	image := CanvasNode{ID: uuid.NewString(), Kind: "image", Image: &CanvasImage{Batch: "batch", Item: "item"}}
	video := CanvasNode{ID: uuid.NewString(), Kind: "video", VideoID: uuid.NewString()}
	draft := CanvasNode{ID: uuid.NewString(), Kind: "video-draft"}
	group := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup}
	note := CanvasNode{ID: uuid.NewString(), Kind: "note", Title: "before"}
	old.Nodes = []CanvasNode{image, video, draft, group, note}
	missing := uuid.NewString()
	for _, tc := range []struct {
		name string
		edit func(*CanvasDirectorPatchRequest)
		want error
	}{
		{"no revision", func(q *CanvasDirectorPatchRequest) { q.Revision = 0 }, ErrCanvasInvalid},
		{"omitted version", func(q *CanvasDirectorPatchRequest) { q.GraphVersion = 0 }, ErrCanvasConflict},
		{"old version", func(q *CanvasDirectorPatchRequest) { q.GraphVersion = 2 }, ErrCanvasConflict},
		{"unknown version", func(q *CanvasDirectorPatchRequest) { q.GraphVersion = CanvasCharacterVersion + 1 }, ErrCanvasInvalid},
		{"no operations", func(q *CanvasDirectorPatchRequest) { q.Updates, q.AddAnchors, q.AppendShots = nil, nil, nil }, ErrCanvasInvalid},
		{"too many updates", func(q *CanvasDirectorPatchRequest) { q.Updates = make([]CanvasDirectorNodeUpdate, 33) }, ErrCanvasInvalid},
		{"too many anchors", func(q *CanvasDirectorPatchRequest) { q.AddAnchors = make([]CanvasDirectorAddAnchor, 7) }, ErrCanvasInvalid},
		{"too many shots", func(q *CanvasDirectorPatchRequest) { q.AppendShots = make([]CanvasDirectorAppendShot, 9) }, ErrCanvasInvalid},
		{"duplicate update", func(q *CanvasDirectorPatchRequest) { q.Updates = append(q.Updates, q.Updates[0]) }, ErrCanvasInvalid},
		{"non-UUID update", func(q *CanvasDirectorPatchRequest) { q.Updates[0].NodeID = "invalid" }, ErrCanvasInvalid},
		{"unknown UUID update", func(q *CanvasDirectorPatchRequest) { q.Updates[0].NodeID = missing }, ErrCanvasInvalid},
		{"empty update", func(q *CanvasDirectorPatchRequest) { q.Updates[0].Title = nil }, ErrCanvasInvalid},
		{"blank update title", func(q *CanvasDirectorPatchRequest) { q.Updates[0].Title = canvasPatchText("　\n") }, ErrCanvasInvalid},
		{"long update title", func(q *CanvasDirectorPatchRequest) { q.Updates[0].Title = canvasPatchText(strings.Repeat("镜", 121)) }, ErrCanvasInvalid},
		{"long update prompt", func(q *CanvasDirectorPatchRequest) {
			q.Updates[0].Prompt = canvasPatchText(strings.Repeat("字", 4001))
		}, ErrCanvasInvalid},
		{"group cannot set prompt", func(q *CanvasDirectorPatchRequest) {
			q.Updates[0].NodeID, q.Updates[0].Prompt = group.ID, canvasPatchText("")
		}, ErrCanvasInvalid},
		{"invalid color", func(q *CanvasDirectorPatchRequest) { q.Updates[0].Color = canvasPatchText("green") }, ErrCanvasInvalid},
		{"image cannot set color", func(q *CanvasDirectorPatchRequest) {
			q.Updates[0].NodeID, q.Updates[0].Color = image.ID, canvasPatchText("")
		}, ErrCanvasInvalid},
		{"video cannot set color", func(q *CanvasDirectorPatchRequest) {
			q.Updates[0].NodeID, q.Updates[0].Color = video.ID, canvasPatchText("blue")
		}, ErrCanvasInvalid},
		{"draft cannot set color", func(q *CanvasDirectorPatchRequest) {
			q.Updates[0].NodeID, q.Updates[0].Color = draft.ID, canvasPatchText("blue")
		}, ErrCanvasInvalid},
		{"blank anchor title", func(q *CanvasDirectorPatchRequest) { q.AddAnchors[0].Title = "\t" }, ErrCanvasInvalid},
		{"bad anchor color", func(q *CanvasDirectorPatchRequest) { q.AddAnchors[0].Color = "invalid" }, ErrCanvasInvalid},
		{"long anchor key", func(q *CanvasDirectorPatchRequest) { q.AddAnchors[0].Key = strings.Repeat("键", 65) }, ErrCanvasInvalid},
		{"control in anchor key", func(q *CanvasDirectorPatchRequest) { q.AddAnchors[0].Key = "key\n" }, ErrCanvasInvalid},
		{"control in anchor text", func(q *CanvasDirectorPatchRequest) { q.AddAnchors[0].Content = "\x00" }, ErrCanvasInvalid},
		{"duplicate anchor key", func(q *CanvasDirectorPatchRequest) { q.AddAnchors = append(q.AddAnchors, q.AddAnchors[0]) }, ErrCanvasInvalid},
		{"non-UUID attach target", func(q *CanvasDirectorPatchRequest) { q.AddAnchors[0].AttachToNodeIDs = []string{"x"} }, ErrCanvasInvalid},
		{"unknown attach target", func(q *CanvasDirectorPatchRequest) { q.AddAnchors[0].AttachToNodeIDs = []string{missing} }, ErrCanvasInvalid},
		{"cannot attach to video", func(q *CanvasDirectorPatchRequest) { q.AddAnchors[0].AttachToNodeIDs = []string{video.ID} }, ErrCanvasInvalid},
		{"cannot attach to note", func(q *CanvasDirectorPatchRequest) { q.AddAnchors[0].AttachToNodeIDs = []string{note.ID} }, ErrCanvasInvalid},
		{"cannot attach to group", func(q *CanvasDirectorPatchRequest) { q.AddAnchors[0].AttachToNodeIDs = []string{group.ID} }, ErrCanvasInvalid},
		{"blank shot title", func(q *CanvasDirectorPatchRequest) { q.AppendShots[0].Title = "" }, ErrCanvasInvalid},
		{"shot prompt too long", func(q *CanvasDirectorPatchRequest) { q.AppendShots[0].Prompt = strings.Repeat("镜", 4001) }, ErrCanvasInvalid},
		{"bad shot continuity", func(q *CanvasDirectorPatchRequest) { q.AppendShots[0].Continuity = "next" }, ErrCanvasInvalid},
		{"role without a source", func(q *CanvasDirectorPatchRequest) {
			q.AppendShots[0].AfterNodeID, q.AppendShots[0].EdgeRole = "", CanvasEdgeRoleReference
		}, ErrCanvasInvalid},
		{"unsupported edge role", func(q *CanvasDirectorPatchRequest) { q.AppendShots[0].EdgeRole = CanvasEdgeRoleLastFrame }, ErrCanvasInvalid},
		{"non-UUID source", func(q *CanvasDirectorPatchRequest) { q.AppendShots[0].AfterNodeID = "unknown" }, ErrCanvasInvalid},
		{"unknown UUID source", func(q *CanvasDirectorPatchRequest) { q.AppendShots[0].AfterNodeID = missing }, ErrCanvasInvalid},
		{"cannot continue after note", func(q *CanvasDirectorPatchRequest) { q.AppendShots[0].AfterNodeID = note.ID }, ErrCanvasInvalid},
		{"cannot continue after group", func(q *CanvasDirectorPatchRequest) { q.AppendShots[0].AfterNodeID = group.ID }, ErrCanvasInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := CanvasDirectorPatchRequest{
				Revision: 5, GraphVersion: CanvasExtensionVersion,
				Updates:     []CanvasDirectorNodeUpdate{{NodeID: note.ID, Title: canvasPatchText("after")}},
				AddAnchors:  []CanvasDirectorAddAnchor{{Key: "cast", Title: "人物", AttachToNodeIDs: []string{image.ID}}},
				AppendShots: []CanvasDirectorAppendShot{{AfterNodeID: draft.ID, Title: "镜头"}},
			}
			tc.edit(&q)
			result, err := q.Compile(old)
			require.ErrorIs(t, err, tc.want)
			require.Zero(t, result)
			require.Equal(t, note, old.Nodes[4], "an invalid later operation must not leak the earlier update")
		})
	}
}

func TestCanvasDirectorPatchEnforcesMergedCapacity(t *testing.T) {
	old := storyboardTestDocument()
	for range CanvasMaxNodes - 1 {
		old.Nodes = append(old.Nodes, CanvasNode{ID: uuid.NewString(), Kind: "note"})
	}
	q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion, AddAnchors: []CanvasDirectorAddAnchor{{Title: "one"}}}
	result, err := q.Compile(old)
	require.NoError(t, err)
	require.Len(t, result.Document.Nodes, CanvasMaxNodes)
	q.AppendShots = []CanvasDirectorAppendShot{{Title: "one too many"}}
	_, err = q.Compile(old)
	require.ErrorIs(t, err, ErrCanvasLimit)

	old.Nodes = old.Nodes[:40]
	for range 8 {
		old.Nodes = append(old.Nodes, CanvasNode{ID: uuid.NewString(), Kind: "video-draft"})
	}
	for i := range CanvasMaxEdges - 1 {
		old.Edges = append(old.Edges, CanvasEdge{Source: old.Nodes[i%40].ID, Target: old.Nodes[40+i/40].ID})
	}
	q.AppendShots = nil
	q.AddAnchors[0].AttachToNodeIDs = []string{old.Nodes[40].ID, old.Nodes[40].ID}
	result, err = q.Compile(old)
	require.NoError(t, err)
	require.Len(t, result.Document.Edges, CanvasMaxEdges)
	require.Equal(t, 1, result.Applied.EdgeCount)
	q.AddAnchors[0].AttachToNodeIDs = append(q.AddAnchors[0].AttachToNodeIDs, old.Nodes[41].ID)
	_, err = q.Compile(old)
	require.ErrorIs(t, err, ErrCanvasLimit)
}

func TestCanvasDirectorPatchRejectsInvalidMergedLineage(t *testing.T) {
	old := storyboardTestDocument()
	one, two := uuid.NewString(), uuid.NewString()
	old.Nodes = []CanvasNode{{ID: one, Kind: "video-draft"}, {ID: two, Kind: "video-draft"}}
	old.Edges = []CanvasEdge{{Source: one, Target: two}, {Source: two, Target: one}}
	q := CanvasDirectorPatchRequest{Revision: 5, GraphVersion: CanvasExtensionVersion, Updates: []CanvasDirectorNodeUpdate{
		{NodeID: one, Title: canvasPatchText("valid change")},
	}}
	original := slices.Clone(old.Nodes)
	_, err := q.Compile(old)
	require.ErrorIs(t, err, ErrCanvasInvalid)
	require.Equal(t, original, old.Nodes)
}

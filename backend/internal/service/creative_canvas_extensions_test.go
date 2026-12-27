package service

import (
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCanvasMediaEdgeRolesValidateAndResolveLineage(t *testing.T) {
	draft := CanvasNode{ID: uuid.NewString(), Kind: "video-draft"}
	note := CanvasNode{ID: uuid.NewString(), Kind: "note"}
	clip := CanvasNode{ID: uuid.NewString(), Kind: "video", VideoID: uuid.NewString()}
	doc := CanvasDocument{Viewport: CanvasViewport{Zoom: 1}, Nodes: []CanvasNode{draft, note, clip}}
	refs := make([]CanvasEdge, CanvasMaxReferences+1)
	for i := range refs {
		image := CanvasNode{ID: uuid.NewString(), Kind: "image", Image: &CanvasImage{Batch: "batch", Item: "frame", Index: i}}
		doc.Nodes = append(doc.Nodes, image)
		refs[i] = CanvasEdge{Source: image.ID, Target: draft.ID, Role: CanvasEdgeRoleReference}
	}
	first := CanvasEdge{Source: refs[0].Source, Target: draft.ID, Role: CanvasEdgeRoleFirstFrame}
	implicit := CanvasEdge{Source: refs[1].Source, Target: draft.ID}
	last := CanvasEdge{Source: clip.ID, Target: draft.ID, Role: CanvasEdgeRoleLastFrame}
	annotate := CanvasEdge{Source: note.ID, Target: draft.ID}
	for _, edges := range [][]CanvasEdge{{last, first, annotate}, {last, implicit}, {last}} {
		doc.Edges = edges
		require.NoError(t, doc.Validate())
		lineage, err := doc.Lineage()
		require.NoError(t, err)
		input := lineage.DraftInput(draft.ID)
		if len(edges) == 1 {
			require.Nil(t, input.Image)
		} else {
			require.Equal(t, lineage.Input[edges[1].Source].Image, input.Image)
		}
		require.Equal(t, &CanvasInput{VideoID: clip.VideoID}, input.LastFrame)
		require.True(t, lineage.Continuation[draft.ID])
	}
	doc.Edges = refs[:CanvasMaxReferences]
	require.NoError(t, doc.Validate())
	lineage, err := doc.Lineage()
	require.NoError(t, err)
	input := lineage.DraftInput(draft.ID)
	require.Empty(t, input.CanvasInput)
	require.Nil(t, input.LastFrame)
	require.Len(t, input.References, CanvasMaxReferences)
	for i, in := range input.References {
		require.Equal(t, i, in.Image.Index)
	}

	anotherLast := CanvasEdge{Source: refs[2].Source, Target: draft.ID, Role: CanvasEdgeRoleLastFrame}
	unknown := first
	unknown.Role = "http://invalid"
	noteRole := annotate
	noteRole.Role = CanvasEdgeRoleReference
	for name, edges := range map[string][]CanvasEdge{
		"two primary slots": {first, implicit}, "two last frames": {last, anotherLast},
		"implicit mixed with reference": {implicit, refs[0]}, "first frame mixed with reference": {refs[2], first},
		"last frame mixed with reference": {last, refs[0]}, "too many references": refs,
		"note with role": {noteRole}, "unknown role": {unknown}, "pair duplicated across roles": {first, refs[0]},
	} {
		t.Run(name, func(t *testing.T) {
			doc.Edges = edges
			require.ErrorIs(t, doc.Validate(), ErrCanvasInvalid)
			_, err := doc.Lineage()
			require.ErrorIs(t, err, ErrCanvasInvalid)
		})
	}
}

func TestCanvasCyclesThroughSecondaryEdgesAndFixedTakes(t *testing.T) {
	a, b, c := uuid.NewString(), uuid.NewString(), uuid.NewString()
	doc := CanvasDocument{Viewport: CanvasViewport{Zoom: 1}, Nodes: []CanvasNode{
		{ID: a, Kind: "video-draft"}, {ID: b, Kind: "video-draft"}, {ID: c, Kind: "video-draft"},
	}}
	for _, role := range []string{CanvasEdgeRoleLastFrame, CanvasEdgeRoleReference} {
		for _, take := range []string{"", uuid.NewString()} {
			doc.Edges = []CanvasEdge{{Source: a, Target: b}, {Source: b, Target: c}, {Source: c, Target: a, Role: role, TakeID: take}}
			require.ErrorIs(t, doc.Validate(), ErrCanvasInvalid)
		}
	}
}

func TestCanvasGroupAndNoteStyleAreWhitelisted(t *testing.T) {
	group := CanvasNode{ID: uuid.NewString(), Kind: CanvasNodeKindGroup, Width: 160, Height: 120, Color: "slate", Title: "Act 1"}
	note := CanvasNode{ID: uuid.NewString(), Kind: "note", Width: 4000, Height: 4000, Color: "rose", Prompt: "Scene notes"}
	draft := CanvasNode{ID: uuid.NewString(), Kind: "video-draft"}
	doc := CanvasDocument{Viewport: CanvasViewport{Zoom: 1}, Nodes: []CanvasNode{group, note, draft}, Edges: []CanvasEdge{}}
	for _, color := range []string{"", "slate", "teal", "blue", "violet", "amber", "rose"} {
		doc.Nodes[0].Color = color
		require.NoError(t, doc.Validate())
	}
	for _, edge := range []CanvasEdge{{Source: draft.ID, Target: group.ID}, {Source: group.ID, Target: draft.ID}, {Source: note.ID, Target: group.ID}, {Source: group.ID, Target: note.ID}} {
		doc.Edges = []CanvasEdge{edge}
		require.ErrorIs(t, doc.Validate(), ErrCanvasInvalid)
	}
	doc.Edges = []CanvasEdge{}
	for name, change := range map[string]func(*CanvasNode){
		"narrow": func(n *CanvasNode) { n.Width = 159.9 }, "wide": func(n *CanvasNode) { n.Width = 4001 },
		"short": func(n *CanvasNode) { n.Height = 119.9 }, "tall": func(n *CanvasNode) { n.Height = 4001 },
		"NaN": func(n *CanvasNode) { n.Width = math.NaN() }, "infinite": func(n *CanvasNode) { n.Height = math.Inf(1) },
		"arbitrary colors": func(n *CanvasNode) { n.Color = "#aabbcc" },
		"image":            func(n *CanvasNode) { n.Image = &CanvasImage{Batch: "batch", Item: "frame"} },
		"video":            func(n *CanvasNode) { n.VideoID = uuid.NewString() }, "pinned": func(n *CanvasNode) { n.PinnedID = uuid.NewString() },
		"prompt": func(n *CanvasNode) { n.Prompt = "must not persist" },
	} {
		t.Run(name, func(t *testing.T) {
			doc.Nodes[0] = group
			change(&doc.Nodes[0])
			require.ErrorIs(t, doc.Validate(), ErrCanvasInvalid)
		})
	}
	doc.Nodes[0] = group
	for _, n := range []CanvasNode{
		{ID: draft.ID, Kind: "video-draft", Width: 200},
		{ID: draft.ID, Kind: "video", VideoID: uuid.NewString(), Height: 200},
		{ID: draft.ID, Kind: "image", Image: &CanvasImage{Batch: "batch", Item: "frame"}, Color: "slate"},
	} {
		doc.Nodes[2] = n
		require.ErrorIs(t, doc.Validate(), ErrCanvasInvalid)
	}
}

func TestCanvasDuplicateTitleTruncatesRunesAndPreservesSuffix(t *testing.T) {
	title, err := CanvasDuplicateTitle(strings.Repeat("镜", CanvasMaxTitleRunes), " \t ")
	require.NoError(t, err)
	require.True(t, utf8.ValidString(title))
	require.Equal(t, CanvasMaxTitleRunes, utf8.RuneCountInString(title))
	require.True(t, strings.HasSuffix(title, " (副本)"))
	_, err = CanvasDuplicateTitle("Original", strings.Repeat("镜", CanvasMaxTitleRunes+1))
	require.ErrorIs(t, err, ErrCanvasInvalid)
}

func TestCanvasGraphVersionProtectsFieldsAndAffectedDrafts(t *testing.T) {
	image, first, child, pinned, unrelated := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	doc := CanvasDocument{Viewport: CanvasViewport{Zoom: 1}, Nodes: []CanvasNode{
		{ID: image, Kind: "image", Image: &CanvasImage{Batch: "batch", Item: "frame"}},
		{ID: first, Kind: "video-draft"}, {ID: child, Kind: "video-draft"}, {ID: pinned, Kind: "video-draft"}, {ID: unrelated, Kind: "video-draft"},
	}, Edges: []CanvasEdge{{Source: image, Target: first}}}
	require.Equal(t, 1, doc.RequiredGraphVersion())
	require.NoError(t, CheckCanvasGraphVersion(0, doc.RequiredGraphVersion()))
	doc.Edges = append(doc.Edges, CanvasEdge{Source: first, Target: child}, CanvasEdge{Source: first, Target: pinned, TakeID: uuid.NewString()})
	require.Equal(t, CanvasContinuationVersion, doc.RequiredGraphVersion())
	require.ErrorIs(t, CheckCanvasGraphVersion(1, doc.RequiredGraphVersion()), ErrCanvasConflict)
	doc.Edges[0].Role = CanvasEdgeRoleFirstFrame
	require.Equal(t, CanvasExtensionVersion, doc.RequiredGraphVersion())
	require.ErrorIs(t, CheckCanvasGraphVersion(CanvasContinuationVersion, doc.RequiredGraphVersion()), ErrCanvasConflict)
	require.NoError(t, CheckCanvasGraphVersion(CanvasExtensionVersion, doc.RequiredGraphVersion()))
	for _, invalid := range []int{-1, CanvasCharacterVersion + 1} {
		require.ErrorIs(t, CheckCanvasGraphVersion(invalid, doc.RequiredGraphVersion()), ErrCanvasInvalid)
	}
	lineage, err := doc.ValidatedLineage()
	require.NoError(t, err)
	require.Equal(t, CanvasExtensionVersion, lineage.RequiredGraphVersionForDraft(first))
	require.Equal(t, CanvasExtensionVersion, lineage.RequiredGraphVersionForDraft(child))
	require.Equal(t, CanvasContinuationVersion, lineage.RequiredGraphVersionForDraft(pinned))
	require.Equal(t, 1, lineage.RequiredGraphVersionForDraft(unrelated))

	for _, node := range []CanvasNode{
		{Kind: CanvasNodeKindGroup}, {Kind: "note", Width: 180}, {Kind: "note", Height: 120}, {Kind: "note", Color: "teal"},
	} {
		node.ID = uuid.NewString()
		styled := CanvasDocument{Viewport: CanvasViewport{Zoom: 1}, Nodes: []CanvasNode{node}, Edges: []CanvasEdge{}}
		require.NoError(t, styled.Validate())
		require.Equal(t, CanvasExtensionVersion, styled.RequiredGraphVersion())
	}

	audioDraft := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", Narration: "雨夜中侦探收起怀表", VoiceoverAudioID: uuid.NewString()}
	v4Doc := CanvasDocument{Viewport: CanvasViewport{Zoom: 1}, Nodes: []CanvasNode{audioDraft}, Edges: []CanvasEdge{}}
	require.NoError(t, v4Doc.Validate())
	require.Equal(t, CanvasAudioVersion, v4Doc.RequiredGraphVersion())
	require.ErrorIs(t, CheckCanvasGraphVersion(CanvasExtensionVersion, v4Doc.RequiredGraphVersion()), ErrCanvasConflict)
	require.NoError(t, CheckCanvasGraphVersion(CanvasAudioVersion, v4Doc.RequiredGraphVersion()))

	badNoteNarration := CanvasDocument{Viewport: CanvasViewport{Zoom: 1}, Nodes: []CanvasNode{{ID: uuid.NewString(), Kind: "note", Narration: "不可附带旁白"}}, Edges: []CanvasEdge{}}
	require.ErrorIs(t, badNoteNarration.Validate(), ErrCanvasInvalid)
	badAudioID := CanvasDocument{Viewport: CanvasViewport{Zoom: 1}, Nodes: []CanvasNode{{ID: uuid.NewString(), Kind: "video-draft", VoiceoverAudioID: "not-a-uuid"}}, Edges: []CanvasEdge{}}
	require.ErrorIs(t, badAudioID.Validate(), ErrCanvasInvalid)
}

func TestCanvasPreviewEdgesUseProjectedIndicesAndRespectCap(t *testing.T) {
	doc := CanvasDocument{Viewport: CanvasViewport{Zoom: 1}, Edges: []CanvasEdge{}}
	for i := range CanvasMaxPreviewNodes + 1 {
		kind := "note"
		if i >= 12 && i < CanvasMaxPreviewNodes {
			kind = "video-draft"
		}
		doc.Nodes = append(doc.Nodes, CanvasNode{ID: uuid.NewString(), Kind: kind})
	}
	doc.Edges = append(doc.Edges, CanvasEdge{Source: doc.Nodes[CanvasMaxPreviewNodes].ID, Target: doc.Nodes[12].ID})
	for from := range 12 {
		for to := 12; to < CanvasMaxPreviewNodes; to++ {
			doc.Edges = append(doc.Edges, CanvasEdge{Source: doc.Nodes[from].ID, Target: doc.Nodes[to].ID})
		}
	}
	require.NoError(t, doc.Validate())
	var summary CanvasSummary
	summary.SetDocumentSummary(doc)
	require.Len(t, summary.PreviewNodes, CanvasMaxPreviewNodes)
	require.Len(t, summary.PreviewEdges, CanvasMaxPreviewEdges)
	require.Equal(t, CanvasPreviewEdge{Source: 0, Target: 12}, summary.PreviewEdges[0])
	require.Equal(t, CanvasPreviewEdge{Source: 3, Target: 23}, summary.PreviewEdges[CanvasMaxPreviewEdges-1])
	require.Equal(t, len(doc.Edges), summary.EdgeCount)
	summary.SetDocumentSummary(CanvasDocument{})
	require.Nil(t, summary.PreviewEdges)
}

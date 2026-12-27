package service

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func storyboardTestDocument() CanvasDocument {
	return CanvasDocument{Viewport: CanvasViewport{X: 10, Y: -20, Zoom: 0.8}, Nodes: []CanvasNode{}, Edges: []CanvasEdge{}}
}

func storyboardTestRequest() CanvasStoryboardApplyRequest {
	return CanvasStoryboardApplyRequest{
		Revision: 5, GraphVersion: CanvasExtensionVersion, Title: "分镜",
		Anchors: []CanvasStoryboardAnchor{{Key: "cast", Title: "人物", Content: "主角"}},
		Shots:   []CanvasStoryboardShot{{Title: "镜头一", Prompt: "推镜头"}},
	}
}

func TestCanvasStoryboardRejectsInvalidRequest(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*CanvasStoryboardApplyRequest)
		want error
	}{
		{"revision zero", func(q *CanvasStoryboardApplyRequest) { q.Revision = 0 }, ErrCanvasInvalid},
		{"revision negative", func(q *CanvasStoryboardApplyRequest) { q.Revision = -1 }, ErrCanvasInvalid},
		{"graph version omitted", func(q *CanvasStoryboardApplyRequest) { q.GraphVersion = 0 }, ErrCanvasConflict},
		{"graph version 1", func(q *CanvasStoryboardApplyRequest) { q.GraphVersion = 1 }, ErrCanvasConflict},
		{"graph version 2", func(q *CanvasStoryboardApplyRequest) { q.GraphVersion = 2 }, ErrCanvasConflict},
		{"graph version negative", func(q *CanvasStoryboardApplyRequest) { q.GraphVersion = -1 }, ErrCanvasInvalid},
		{"graph version future", func(q *CanvasStoryboardApplyRequest) { q.GraphVersion = CanvasCharacterVersion + 1 }, ErrCanvasInvalid},
		{"blank title", func(q *CanvasStoryboardApplyRequest) { q.Title = " \t\n　" }, ErrCanvasInvalid},
		{"long title", func(q *CanvasStoryboardApplyRequest) { q.Title = strings.Repeat("镜", 121) }, ErrCanvasInvalid},
		{"title control", func(q *CanvasStoryboardApplyRequest) { q.Title = "分\x00镜" }, ErrCanvasInvalid},
		{"title invalid UTF-8", func(q *CanvasStoryboardApplyRequest) { q.Title = "\xff" }, ErrCanvasInvalid},
		{"group color", func(q *CanvasStoryboardApplyRequest) { q.GroupColor = "green" }, ErrCanvasInvalid},
		{"too many anchors", func(q *CanvasStoryboardApplyRequest) { q.Anchors = make([]CanvasStoryboardAnchor, 7) }, ErrCanvasInvalid},
		{"blank anchor title", func(q *CanvasStoryboardApplyRequest) { q.Anchors[0].Title = "　" }, ErrCanvasInvalid},
		{"long anchor title", func(q *CanvasStoryboardApplyRequest) { q.Anchors[0].Title = strings.Repeat("锚", 121) }, ErrCanvasInvalid},
		{"long anchor content", func(q *CanvasStoryboardApplyRequest) { q.Anchors[0].Content = strings.Repeat("锚", 4001) }, ErrCanvasInvalid},
		{"anchor content control", func(q *CanvasStoryboardApplyRequest) { q.Anchors[0].Content = "\x1f" }, ErrCanvasInvalid},
		{"anchor color", func(q *CanvasStoryboardApplyRequest) { q.Anchors[0].Color = "TEAL" }, ErrCanvasInvalid},
		{"long anchor key", func(q *CanvasStoryboardApplyRequest) { q.Anchors[0].Key = strings.Repeat("键", 65) }, ErrCanvasInvalid},
		{"anchor key newline", func(q *CanvasStoryboardApplyRequest) { q.Anchors[0].Key = "key\n1" }, ErrCanvasInvalid},
		{"anchor key control", func(q *CanvasStoryboardApplyRequest) { q.Anchors[0].Key = "key\x7f" }, ErrCanvasInvalid},
		{"duplicate anchor key", func(q *CanvasStoryboardApplyRequest) { q.Anchors = append(q.Anchors, q.Anchors[0]) }, ErrCanvasInvalid},
		{"no shots", func(q *CanvasStoryboardApplyRequest) { q.Shots = nil }, ErrCanvasInvalid},
		{"too many shots", func(q *CanvasStoryboardApplyRequest) { q.Shots = make([]CanvasStoryboardShot, 9) }, ErrCanvasInvalid},
		{"blank shot title", func(q *CanvasStoryboardApplyRequest) { q.Shots[0].Title = "\n" }, ErrCanvasInvalid},
		{"long shot title", func(q *CanvasStoryboardApplyRequest) { q.Shots[0].Title = strings.Repeat("镜", 121) }, ErrCanvasInvalid},
		{"long shot prompt", func(q *CanvasStoryboardApplyRequest) { q.Shots[0].Prompt = strings.Repeat("镜", 4001) }, ErrCanvasInvalid},
		{"shot prompt control", func(q *CanvasStoryboardApplyRequest) { q.Shots[0].Prompt = "\x00" }, ErrCanvasInvalid},
		{"invalid continuity", func(q *CanvasStoryboardApplyRequest) { q.Shots[0].Continuity = "next" }, ErrCanvasInvalid},
		{"role without source", func(q *CanvasStoryboardApplyRequest) { q.SourceEdgeRole = CanvasEdgeRoleReference }, ErrCanvasInvalid},
		{"invalid source ID", func(q *CanvasStoryboardApplyRequest) { q.SourceNodeID = "foreign" }, ErrCanvasInvalid},
		{"missing source node", func(q *CanvasStoryboardApplyRequest) { q.SourceNodeID = uuid.NewString() }, ErrCanvasInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := storyboardTestRequest()
			tc.edit(&q)
			_, err := q.Compile(storyboardTestDocument())
			require.ErrorIs(t, err, tc.want)
		})
	}
	old := storyboardTestDocument()
	old.Nodes = []CanvasNode{{ID: uuid.NewString(), Kind: "note"}, {ID: uuid.NewString(), Kind: CanvasNodeKindGroup}}
	for _, n := range old.Nodes {
		q := storyboardTestRequest()
		q.SourceNodeID = n.ID
		_, err := q.Compile(old)
		require.ErrorIs(t, err, ErrCanvasInvalid, "%s cannot be a media source", n.Kind)
	}
	q := storyboardTestRequest()
	q.SourceNodeID, q.SourceEdgeRole = uuid.NewString(), CanvasEdgeRoleLastFrame
	old.Nodes = append(old.Nodes, CanvasNode{ID: q.SourceNodeID, Kind: "video-draft"})
	_, err := q.Compile(old)
	require.ErrorIs(t, err, ErrCanvasInvalid)
}

func TestCanvasStoryboardTextAndColorLimits(t *testing.T) {
	title := strings.Repeat("镜", 120)
	text := "\t" + strings.Repeat("字", 3998) + "\n"
	for _, color := range []string{"slate", "teal", "blue", "violet", "amber", "rose"} {
		t.Run(color, func(t *testing.T) {
			q := storyboardTestRequest()
			q.Title, q.GroupColor = "　"+title+" ", color
			q.Anchors = []CanvasStoryboardAnchor{
				{Title: " " + title, Content: text, Key: strings.Repeat("键", 64), Color: color},
				{Title: "无键镜头一"}, {Title: "无键镜头二"},
			}
			q.Shots[0] = CanvasStoryboardShot{Title: title + "\n", Prompt: text}
			compiled, err := q.Compile(storyboardTestDocument())
			require.NoError(t, err)
			nodes := compiled.Document.Nodes
			require.Equal(t, title, nodes[0].Title)
			require.Equal(t, title, nodes[1].Title)
			require.Equal(t, title, nodes[4].Title)
			require.Equal(t, color, nodes[0].Color)
			require.Equal(t, color, nodes[1].Color)
			require.Equal(t, "amber", nodes[2].Color)
			require.Equal(t, text, nodes[1].Prompt)
			require.Equal(t, text, nodes[4].Prompt)
			require.NotNil(t, compiled.Document.Edges, "empty edge collection is [] rather than null")
			require.Empty(t, compiled.Document.Edges)
		})
	}
}

func TestCanvasStoryboardCompilesMediaAndAnnotationEdges(t *testing.T) {
	image := CanvasNode{ID: uuid.NewString(), Kind: "image", Image: &CanvasImage{Batch: "batch", Item: "item"}}
	video := CanvasNode{ID: uuid.NewString(), Kind: "video", VideoID: uuid.NewString()}
	parent := CanvasNode{ID: uuid.NewString(), Kind: "video-draft", PinnedID: uuid.NewString()}
	old := storyboardTestDocument()
	old.Nodes = []CanvasNode{image, video, parent}
	old.Edges = []CanvasEdge{{Source: image.ID, Target: parent.ID, Role: CanvasEdgeRoleFirstFrame}}
	for _, tc := range []struct {
		name, source, role string
		media              CanvasInput
	}{
		{name: "text only"},
		{name: "image defaults to first frame", source: image.ID, media: CanvasInput{Image: image.Image}},
		{name: "video first frame", source: video.ID, role: CanvasEdgeRoleFirstFrame, media: CanvasInput{VideoID: video.VideoID}},
		{name: "draft inherits its primary input", source: parent.ID, role: CanvasEdgeRoleFirstFrame, media: CanvasInput{Image: image.Image}},
		{name: "reference replaces continuity", source: video.ID, role: CanvasEdgeRoleReference, media: CanvasInput{VideoID: video.VideoID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := storyboardTestRequest()
			q.SourceNodeID, q.SourceEdgeRole = tc.source, tc.role
			q.Anchors = append(q.Anchors, CanvasStoryboardAnchor{Key: "scene", Title: "场景"})
			q.Shots = []CanvasStoryboardShot{
				{Title: "起", Continuity: "continue_prev", AnchorKeys: []string{"scene", "cast", "scene", "missing", ""}},
				{Title: "承", AnchorKeys: []string{"cast"}},
				{Title: "转", Continuity: "root", AnchorKeys: []string{"cast"}},
				{Title: "合", Continuity: "continue_prev", AnchorKeys: []string{"scene"}},
			}
			compiled, err := q.Compile(old)
			require.NoError(t, err)
			doc, created := compiled.Document, compiled.Created
			require.Equal(t, old.Nodes, doc.Nodes[:len(old.Nodes)])
			require.Equal(t, old.Edges, doc.Edges[:len(old.Edges)])
			require.Equal(t, CanvasExtensionVersion, doc.RequiredGraphVersion())
			lineage, err := doc.ValidatedLineage()
			require.NoError(t, err)
			require.Equal(t, lineage, compiled.Lineage)
			require.Len(t, created.AnchorNodeIDs, 2)
			require.Len(t, created.ShotNodeIDs, 4)
			a, s := created.AnchorNodeIDs, created.ShotNodeIDs
			require.Contains(t, doc.Edges, CanvasEdge{Source: a[0], Target: s[0]})
			require.Contains(t, doc.Edges, CanvasEdge{Source: a[1], Target: s[0]})
			require.Contains(t, doc.Edges, CanvasEdge{Source: a[0], Target: s[2]}, "new root reconnects a reused anchor")
			require.Contains(t, doc.Edges, CanvasEdge{Source: a[1], Target: s[3]}, "new anchor first introduced by a continuation")
			wantEdges := 4
			if tc.role == CanvasEdgeRoleReference {
				require.Contains(t, doc.Edges, CanvasEdge{Source: a[0], Target: s[1]}, "reference shots are independent")
				wantEdges++
			} else {
				require.NotContains(t, doc.Edges, CanvasEdge{Source: a[0], Target: s[1]})
			}
			for i, id := range s {
				root := i == 0 || i == 2
				in := lineage.DraftInput(id)
				switch {
				case tc.role == CanvasEdgeRoleReference:
					require.NotContains(t, lineage.Parent, id)
					require.Equal(t, []CanvasEdge{{Source: tc.source, Target: id, Role: CanvasEdgeRoleReference}}, lineage.Incoming[id])
					require.Equal(t, CanvasDraftInput{References: []CanvasInput{tc.media}}, in)
					wantEdges++
				case !root:
					require.Equal(t, CanvasEdge{Source: s[i-1], Target: id}, lineage.Parent[id])
					require.Equal(t, CanvasDraftInput{CanvasInput: tc.media}, in)
					wantEdges++
				case tc.source != "":
					require.Equal(t, CanvasEdge{Source: tc.source, Target: id, Role: CanvasEdgeRoleFirstFrame}, lineage.Parent[id])
					require.Equal(t, CanvasDraftInput{CanvasInput: tc.media}, in)
					wantEdges++
				default:
					require.Empty(t, lineage.Incoming[id])
					require.Equal(t, CanvasDraftInput{}, in)
				}
			}
			require.Equal(t, wantEdges, created.EdgeCount)
			require.Len(t, doc.Edges, len(old.Edges)+wantEdges)
		})
	}
}

func TestCanvasStoryboardDeduplicatesAnchorsAcrossWholeContinuationChain(t *testing.T) {
	q := storyboardTestRequest()
	q.Shots = []CanvasStoryboardShot{
		{Title: "起", AnchorKeys: []string{"cast"}},
		{Title: "承", Continuity: "continue_prev"},
		{Title: "转", Continuity: "continue_prev", AnchorKeys: []string{"cast"}},
	}
	compiled, err := q.Compile(storyboardTestDocument())
	require.NoError(t, err)
	a, s := compiled.Created.AnchorNodeIDs, compiled.Created.ShotNodeIDs
	require.Equal(t, []CanvasEdge{{Source: a[0], Target: s[0]}, {Source: s[0], Target: s[1]}, {Source: s[1], Target: s[2]}}, compiled.Document.Edges)
}

func TestCanvasStoryboardAssemblyPackagingMerge(t *testing.T) {
	q := storyboardTestRequest()
	q.GraphVersion = CanvasAudioVersion
	q.Assembly = &CanvasAssemblySpec{
		AspectRatio: "9:16",
		BGM: &CanvasAssemblyBGM{
			PresetID: "neon-cyber",
			Prompt:   "Cyberpunk synthwave pulse with light rain ambience",
			Volume:   0.25,
			Loop:     true,
			Ducking:  true,
		},
		Subtitles: &CanvasAssemblySubtitles{Enabled: true, Style: "bold_short"},
		OutroCard: &CanvasAssemblyOutroCard{Enabled: true, Title: "霓虹雨夜", Subtitle: "AI 创作出品", DurationMS: 2500},
	}

	compiled, err := q.Compile(storyboardTestDocument())
	require.NoError(t, err)
	require.NotNil(t, compiled.Document.Assembly)
	require.Equal(t, "9:16", compiled.Document.Assembly.AspectRatio)
	require.Equal(t, "neon-cyber", compiled.Document.Assembly.BGM.PresetID)
	require.Equal(t, "Cyberpunk synthwave pulse with light rain ambience", compiled.Document.Assembly.BGM.Prompt)
	require.Equal(t, "bold_short", compiled.Document.Assembly.Subtitles.Style)
	require.Equal(t, "霓虹雨夜", compiled.Document.Assembly.OutroCard.Title)

	// Appending a second storyboard keeps user-configured fields intact and fills only blanks.
	existing := compiled.Document
	existing.Assembly.AspectRatio = "16:9"
	existing.Assembly.BGM = &CanvasAssemblyBGM{PresetID: "cinematic-horizon", Volume: 0.3, Loop: true, Ducking: true}
	q2 := storyboardTestRequest()
	q2.GraphVersion = CanvasAudioVersion
	q2.Assembly = &CanvasAssemblySpec{
		AspectRatio: "1:1",
		BGM: &CanvasAssemblyBGM{
			PresetID: "bright-brand",
			Prompt:   "Upbeat clean commercial piano",
			Volume:   0.2,
			Loop:     true,
			Ducking:  true,
		},
	}
	compiled2, err := q2.Compile(existing)
	require.NoError(t, err)
	require.Equal(t, "16:9", compiled2.Document.Assembly.AspectRatio)
	require.Equal(t, "cinematic-horizon", compiled2.Document.Assembly.BGM.PresetID)
	require.Equal(t, "Upbeat clean commercial piano", compiled2.Document.Assembly.BGM.Prompt)

	// Supplying Assembly with an older graph_version=3 must return conflict.
	qOld := storyboardTestRequest()
	qOld.GraphVersion = CanvasExtensionVersion
	qOld.Assembly = &CanvasAssemblySpec{AspectRatio: "16:9"}
	_, err = qOld.Compile(storyboardTestDocument())
	require.ErrorIs(t, err, ErrCanvasConflict)
}

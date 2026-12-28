package service

import (
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

const (
	CanvasStoryboardMinShots   = 1
	CanvasStoryboardMaxShots   = 8
	CanvasStoryboardMaxAnchors = 6
)

type CanvasStoryboardAnchor struct {
	CharacterID string `json:"character_id,omitempty"`
	Key         string `json:"key,omitempty"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	Color       string `json:"color,omitempty"`
}

type CanvasStoryboardShot struct {
	Characters     *[]CanvasCharacterRef `json:"characters,omitempty"`
	Title          string                `json:"title"`
	Prompt         string                `json:"prompt"`
	Narration      string                `json:"narration,omitempty"`
	ShotSize       string                `json:"shot_size,omitempty"`
	CameraMove     string                `json:"camera_move,omitempty"`
	KeyframePrompt string                `json:"keyframe_prompt,omitempty"`
	Speaker        string                `json:"speaker,omitempty"`
	Continuity     string                `json:"continuity,omitempty"`
	AnchorKeys     []string              `json:"anchor_keys,omitempty"`
}

type CanvasStoryboardApplyRequest struct {
	Characters     []CanvasCharacterRef     `json:"characters,omitempty"`
	Revision       int64                    `json:"revision"`
	GraphVersion   int                      `json:"graph_version,omitempty"`
	Title          string                   `json:"title"`
	GroupColor     string                   `json:"group_color,omitempty"`
	SourceNodeID   string                   `json:"source_node_id,omitempty"`
	SourceEdgeRole string                   `json:"source_edge_role,omitempty"`
	Anchors        []CanvasStoryboardAnchor `json:"anchors,omitempty"`
	Shots          []CanvasStoryboardShot   `json:"shots"`
	Assembly       *CanvasAssemblySpec      `json:"assembly,omitempty"`
}

type CanvasStoryboardCreated struct {
	GroupID       string   `json:"group_id"`
	AnchorNodeIDs []string `json:"anchor_node_ids"`
	ShotNodeIDs   []string `json:"shot_node_ids"`
	EdgeCount     int      `json:"edge_count"`
}

type CanvasStoryboardCompilation struct {
	Document CanvasDocument
	Lineage  CanvasLineage
	Created  CanvasStoryboardCreated
}

func (q CanvasStoryboardApplyRequest) validate() error {
	if !validCanvasCharacters(q.Characters) {
		return ErrCanvasInvalid
	}
	if q.Revision < 1 {
		return canvasInvalidf("storyboard.revision 必须为 >= 1 的正整数")
	}
	if err := CheckCanvasGraphVersion(q.GraphVersion, CanvasExtensionVersion); err != nil {
		return err
	}
	if !canvasStoryboardTitle(q.Title) {
		return canvasInvalidf("storyboard.title 不能为空且须为合法文本")
	}
	if !(CanvasNode{Kind: CanvasNodeKindGroup, Color: q.GroupColor}).validStyle() {
		return canvasInvalidf("storyboard.group_color %q 不受支持", q.GroupColor)
	}
	if len(q.Anchors) > CanvasStoryboardMaxAnchors {
		return canvasInvalidf("storyboard.anchors 数量 %d 超过上限 %d", len(q.Anchors), CanvasStoryboardMaxAnchors)
	}
	if len(q.Shots) < CanvasStoryboardMinShots || len(q.Shots) > CanvasStoryboardMaxShots {
		return canvasInvalidf("storyboard.shots 数量须在 %d–%d 之间（当前 %d）", CanvasStoryboardMinShots, CanvasStoryboardMaxShots, len(q.Shots))
	}
	keys := make(map[string]bool, len(q.Anchors))
	for _, a := range q.Anchors {
		if !a.valid(keys) {
			return ErrCanvasInvalid
		}
	}
	for _, shot := range q.Shots {
		if !validCanvasDirectorShot(shot.Title, shot.Prompt, shot.Continuity) || !canvasText(shot.Narration, CanvasMaxNarrationRunes) ||
			!validCanvasDirectorShotFields(shot.ShotSize, shot.CameraMove, shot.KeyframePrompt, shot.Speaker) {
			return ErrCanvasInvalid
		}
	}
	if !validCanvasDirectorSource(q.SourceNodeID, q.SourceEdgeRole) {
		return ErrCanvasInvalid
	}
	if q.Assembly != nil {
		if err := CheckCanvasGraphVersion(q.GraphVersion, CanvasAudioVersion); err != nil {
			return err
		}
		if err := q.Assembly.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func canvasStoryboardTitle(title string) bool {
	title = strings.TrimSpace(title)
	return title != "" && canvasText(title, 120)
}

func (a CanvasStoryboardAnchor) valid(keys map[string]bool) bool {
	if !canvasStoryboardTitle(a.Title) || !canvasText(a.Content, 4000) || !(CanvasNode{Kind: "note", Color: a.Color}).validStyle() {
		return false
	}
	if a.Key == "" {
		return true
	}
	if !canvasText(a.Key, 64) || strings.IndexFunc(a.Key, unicode.IsControl) >= 0 || keys[a.Key] {
		return false
	}
	keys[a.Key] = true
	return true
}

func (a CanvasStoryboardAnchor) note() CanvasNode {
	n := CanvasNode{
		ID: uuid.NewString(), Kind: "note", CharacterRef: a.CharacterID, Title: strings.TrimSpace(a.Title), Prompt: a.Content, Color: a.Color,
		Width: canvasStoryboardCardWidth, Height: canvasStoryboardNoteHeight,
	}
	if n.Color == "" {
		n.Color = "amber"
	}
	return n
}

func validCanvasDirectorShot(title, prompt, continuity string) bool {
	return canvasStoryboardTitle(title) && canvasText(prompt, 4000) &&
		(continuity == "" || continuity == "root" || continuity == "continue_prev")
}

func validCanvasDirectorShotFields(shotSize, cameraMove, keyframePrompt, speaker string) bool {
	return canvasText(shotSize, canvasMaxShotSize) && canvasText(cameraMove, canvasMaxCameraMove) &&
		canvasText(keyframePrompt, canvasMaxKeyframePrompt) && canvasText(speaker, canvasMaxSpeaker)
}

func validCanvasDirectorSource(id, role string) bool {
	if id == "" {
		return role == ""
	}
	return CanvasID(id) && (role == "" || role == CanvasEdgeRoleFirstFrame || role == CanvasEdgeRoleReference)
}

func canvasDirectorMediaSource(n CanvasNode) bool {
	return n.Kind == "image" || n.Kind == "video" || n.Kind == "video-draft"
}

func newCanvasDirectorShot(title, prompt, narration string) CanvasNode {
	return CanvasNode{
		ID:        uuid.NewString(),
		Kind:      "video-draft",
		Title:     strings.TrimSpace(title),
		Prompt:    prompt,
		Narration: strings.TrimSpace(narration),
	}
}

type canvasDirectorAnchorLinks struct {
	ids    map[string]string
	linked map[string]bool
}

func newCanvasDirectorAnchorLinks(count int) canvasDirectorAnchorLinks {
	return canvasDirectorAnchorLinks{ids: make(map[string]string, count), linked: make(map[string]bool, count)}
}

func (a canvasDirectorAnchorLinks) appendEdges(edges []CanvasEdge, target string, keys []string, continues bool) []CanvasEdge {
	if !continues {
		clear(a.linked)
	}
	for _, key := range keys {
		if source, ok := a.ids[key]; ok && !a.linked[source] {
			edges = append(edges, CanvasEdge{Source: source, Target: target})
			a.linked[source] = true
		}
	}
	return edges
}

func canvasDirectorAppendDocument(old CanvasDocument, nodeCount int) CanvasDocument {
	return CanvasDocument{
		Viewport: old.Viewport,
		Nodes:    append(make([]CanvasNode, 0, nodeCount), old.Nodes...),
		Edges:    append(make([]CanvasEdge, 0, len(old.Edges)), old.Edges...),
		Assembly: old.Assembly,
	}
}

// Compile appends drafts to a new document, leaving existing nodes, edges and viewport unchanged.
// Media authorization and the revision-checked write are the caller's responsibility.
func (q CanvasStoryboardApplyRequest) Compile(old CanvasDocument) (CanvasStoryboardCompilation, error) {
	if err := q.validate(); err != nil {
		return CanvasStoryboardCompilation{}, err
	}
	if q.SourceNodeID != "" && !slices.ContainsFunc(old.Nodes, func(n CanvasNode) bool {
		return n.ID == q.SourceNodeID && canvasDirectorMediaSource(n)
	}) {
		return CanvasStoryboardCompilation{}, ErrCanvasInvalid
	}
	nodeCount := len(old.Nodes) + 1 + len(q.Anchors) + len(q.Shots)
	if nodeCount > CanvasMaxNodes || len(old.Edges) > CanvasMaxEdges {
		return CanvasStoryboardCompilation{}, ErrCanvasLimit
	}
	occupied := make([]canvasDirectorRect, len(old.Nodes))
	for i, n := range old.Nodes {
		occupied[i] = canvasDirectorCard(n)
	}
	layout, err := placeCanvasDirectorGallery(len(q.Anchors), len(q.Shots), occupied, true)
	if err != nil {
		return CanvasStoryboardCompilation{}, err
	}
	doc := canvasDirectorAppendDocument(old, nodeCount)
	created := CanvasStoryboardCreated{
		GroupID: uuid.NewString(), AnchorNodeIDs: make([]string, 0, len(q.Anchors)), ShotNodeIDs: make([]string, 0, len(q.Shots)),
	}
	group := CanvasNode{ID: created.GroupID, Kind: CanvasNodeKindGroup, Title: strings.TrimSpace(q.Title), Color: q.GroupColor}
	if group.Color == "" {
		group.Color = "teal"
	}
	layout.frame.setGroup(&group)
	doc.Nodes = append(doc.Nodes, group)
	anchors := newCanvasDirectorAnchorLinks(len(q.Anchors))
	for i, a := range q.Anchors {
		n := a.note()
		n.X, n.Y = layout.anchorPosition(i)
		doc.Nodes = append(doc.Nodes, n)
		if a.Key != "" {
			anchors.ids[a.Key] = n.ID
		}
		created.AnchorNodeIDs = append(created.AnchorNodeIDs, n.ID)
	}
	for i, shot := range q.Shots {
		n := newCanvasDirectorShot(shot.Title, shot.Prompt, shot.Narration)
		n.ShotSize, n.CameraMove = strings.TrimSpace(shot.ShotSize), strings.TrimSpace(shot.CameraMove)
		n.KeyframePrompt, n.Speaker = shot.KeyframePrompt, strings.TrimSpace(shot.Speaker)
		if shot.Characters != nil {
			n.Characters = cloneCanvasCharacters(*shot.Characters)
		} else {
			n.Characters = cloneCanvasCharacters(q.Characters)
		}
		n.X, n.Y = layout.shotPosition(i)
		doc.Nodes = append(doc.Nodes, n)
		// An omitted continuity has always meant a continuation for storyboard requests.
		continues := q.SourceEdgeRole != CanvasEdgeRoleReference && i > 0 && shot.Continuity != "root"
		doc.Edges = anchors.appendEdges(doc.Edges, n.ID, shot.AnchorKeys, continues)
		switch {
		case q.SourceEdgeRole == CanvasEdgeRoleReference:
			doc.Edges = append(doc.Edges, CanvasEdge{Source: q.SourceNodeID, Target: n.ID, Role: CanvasEdgeRoleReference})
		case continues:
			doc.Edges = append(doc.Edges, CanvasEdge{Source: created.ShotNodeIDs[i-1], Target: n.ID})
		case q.SourceNodeID != "":
			doc.Edges = append(doc.Edges, CanvasEdge{Source: q.SourceNodeID, Target: n.ID, Role: CanvasEdgeRoleFirstFrame})
		}
		created.ShotNodeIDs = append(created.ShotNodeIDs, n.ID)
	}
	if len(doc.Edges) > CanvasMaxEdges {
		return CanvasStoryboardCompilation{}, ErrCanvasLimit
	}
	if q.Assembly != nil {
		doc.Assembly = mergeCanvasAssembly(doc.Assembly, q.Assembly)
	}
	if doc.RequiredGraphVersion() == CanvasCharacterVersion && q.GraphVersion < CanvasCharacterVersion {
		return CanvasStoryboardCompilation{}, ErrCanvasConflict
	}
	lineage, err := doc.ValidatedLineage()
	if err != nil {
		return CanvasStoryboardCompilation{}, err
	}
	created.EdgeCount = len(doc.Edges) - len(old.Edges)
	return CanvasStoryboardCompilation{Document: doc, Lineage: lineage, Created: created}, nil
}

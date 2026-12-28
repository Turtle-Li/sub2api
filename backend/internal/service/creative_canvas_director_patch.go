package service

import "strings"

const canvasDirectorPatchMaxUpdates = 32

type CanvasDirectorNodeUpdate struct {
	NodeID         string  `json:"node_id"`
	Title          *string `json:"title,omitempty"`
	Prompt         *string `json:"prompt,omitempty"`
	Narration      *string `json:"narration,omitempty"`
	ShotSize       *string `json:"shot_size,omitempty"`
	CameraMove     *string `json:"camera_move,omitempty"`
	KeyframePrompt *string `json:"keyframe_prompt,omitempty"`
	Speaker        *string `json:"speaker,omitempty"`
	Color          *string `json:"color,omitempty"`
}

type CanvasDirectorAddAnchor struct {
	Key             string   `json:"key,omitempty"`
	Title           string   `json:"title"`
	Content         string   `json:"content"`
	Color           string   `json:"color,omitempty"`
	AttachToNodeIDs []string `json:"attach_to_node_ids,omitempty"`
}

type CanvasDirectorAppendShot struct {
	Characters     *[]CanvasCharacterRef `json:"characters,omitempty"`
	AfterNodeID    string                `json:"after_node_id,omitempty"`
	EdgeRole       string                `json:"edge_role,omitempty"`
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

type CanvasDirectorPatchRequest struct {
	Revision     int64                      `json:"revision"`
	GraphVersion int                        `json:"graph_version,omitempty"`
	Updates      []CanvasDirectorNodeUpdate `json:"updates,omitempty"`
	AddAnchors   []CanvasDirectorAddAnchor  `json:"add_anchors,omitempty"`
	AppendShots  []CanvasDirectorAppendShot `json:"append_shots,omitempty"`
}

type CanvasDirectorPatchApplied struct {
	UpdatedNodeIDs   []string `json:"updated_node_ids"`
	CreatedAnchorIDs []string `json:"created_anchor_ids"`
	CreatedShotIDs   []string `json:"created_shot_ids"`
	EdgeCount        int      `json:"edge_count"`
}

type CanvasDirectorPatchCompilation struct {
	Document CanvasDocument
	Lineage  CanvasLineage
	Applied  CanvasDirectorPatchApplied
}

func (u CanvasDirectorNodeUpdate) apply(n *CanvasNode) error {
	hasShotFields := u.ShotSize != nil || u.CameraMove != nil || u.KeyframePrompt != nil || u.Speaker != nil
	if hasShotFields && n.Kind != "video-draft" && n.Kind != "video" {
		return ErrCanvasInvalid
	}
	if (u.ShotSize != nil && !canvasText(*u.ShotSize, canvasMaxShotSize)) ||
		(u.CameraMove != nil && !canvasText(*u.CameraMove, canvasMaxCameraMove)) ||
		(u.KeyframePrompt != nil && !canvasText(*u.KeyframePrompt, canvasMaxKeyframePrompt)) ||
		(u.Speaker != nil && !canvasText(*u.Speaker, canvasMaxSpeaker)) {
		return ErrCanvasInvalid
	}
	if !hasShotFields && u.Title == nil && u.Prompt == nil && u.Narration == nil && u.Color == nil {
		return ErrCanvasInvalid
	}
	if u.Title != nil {
		if !canvasStoryboardTitle(*u.Title) {
			return ErrCanvasInvalid
		}
		n.Title = strings.TrimSpace(*u.Title)
	}
	if u.Prompt != nil {
		if n.Kind == CanvasNodeKindGroup || !canvasText(*u.Prompt, 4000) {
			return ErrCanvasInvalid
		}
		n.Prompt = *u.Prompt
	}
	if u.Narration != nil {
		if (n.Kind != "video-draft" && n.Kind != "video") || !canvasText(*u.Narration, CanvasMaxNarrationRunes) {
			return ErrCanvasInvalid
		}
		n.Narration = strings.TrimSpace(*u.Narration)
	}
	if u.ShotSize != nil {
		n.ShotSize = strings.TrimSpace(*u.ShotSize)
	}
	if u.CameraMove != nil {
		n.CameraMove = strings.TrimSpace(*u.CameraMove)
	}
	if u.KeyframePrompt != nil {
		n.KeyframePrompt = *u.KeyframePrompt
	}
	if u.Speaker != nil {
		n.Speaker = strings.TrimSpace(*u.Speaker)
	}
	if u.Color != nil {
		if n.Kind != "note" && n.Kind != CanvasNodeKindGroup {
			return ErrCanvasInvalid
		}
		n.Color = *u.Color
		if !n.validStyle() {
			return ErrCanvasInvalid
		}
	}
	return nil
}

func (s CanvasDirectorAppendShot) continuesPrevious(index int) bool {
	// A patch only connects to the preceding new shot when requested explicitly.
	return index > 0 && s.AfterNodeID == "" && s.Continuity == "continue_prev"
}

func (q CanvasDirectorPatchRequest) validate() error {
	if q.Revision < 1 {
		return ErrCanvasInvalid
	}
	if err := CheckCanvasGraphVersion(q.GraphVersion, CanvasExtensionVersion); err != nil {
		return err
	}
	if len(q.Updates)+len(q.AddAnchors)+len(q.AppendShots) == 0 || len(q.Updates) > canvasDirectorPatchMaxUpdates ||
		len(q.AddAnchors) > CanvasStoryboardMaxAnchors || len(q.AppendShots) > CanvasStoryboardMaxShots {
		return ErrCanvasInvalid
	}
	return nil
}

// Compile edits a copy of the board. Existing media identities, edges and viewport are preserved.
// The caller checks binding/asset ownership and saves the result at the requested revision.
func (q CanvasDirectorPatchRequest) Compile(old CanvasDocument) (CanvasDirectorPatchCompilation, error) {
	var result CanvasDirectorPatchCompilation
	if err := q.validate(); err != nil {
		return result, err
	}
	nodeCount := len(old.Nodes) + len(q.AddAnchors) + len(q.AppendShots)
	if nodeCount > CanvasMaxNodes || len(old.Edges) > CanvasMaxEdges {
		return result, ErrCanvasLimit
	}
	index := make(map[string]int, len(old.Nodes))
	for i, n := range old.Nodes {
		index[n.ID] = i
	}
	doc := canvasDirectorAppendDocument(old, nodeCount)
	applied := CanvasDirectorPatchApplied{
		UpdatedNodeIDs:   make([]string, len(q.Updates)),
		CreatedAnchorIDs: make([]string, len(q.AddAnchors)),
		CreatedShotIDs:   make([]string, len(q.AppendShots)),
	}
	updated := make(map[string]bool, len(q.Updates))
	for i, update := range q.Updates {
		node, ok := index[update.NodeID]
		if !ok || !CanvasID(update.NodeID) || updated[update.NodeID] {
			return result, ErrCanvasInvalid
		}
		if err := update.apply(&doc.Nodes[node]); err != nil {
			return result, err
		}
		updated[update.NodeID], applied.UpdatedNodeIDs[i] = true, update.NodeID
	}

	keys := make(map[string]bool, len(q.AddAnchors))
	links := newCanvasDirectorAnchorLinks(len(q.AddAnchors))
	for i, add := range q.AddAnchors {
		a := CanvasStoryboardAnchor{Key: add.Key, Title: add.Title, Content: add.Content, Color: add.Color}
		if !a.valid(keys) {
			return result, ErrCanvasInvalid
		}
		note := a.note()
		doc.Nodes = append(doc.Nodes, note)
		applied.CreatedAnchorIDs[i] = note.ID
		if a.Key != "" {
			links.ids[a.Key] = note.ID
		}
		seen := make(map[string]bool)
		for _, id := range add.AttachToNodeIDs {
			if seen[id] {
				continue
			}
			node, ok := index[id]
			if !ok || !CanvasID(id) || (old.Nodes[node].Kind != "image" && old.Nodes[node].Kind != "video-draft") {
				return result, ErrCanvasInvalid
			}
			doc.Edges = append(doc.Edges, CanvasEdge{Source: note.ID, Target: id})
			seen[id] = true
		}
	}
	for i, shot := range q.AppendShots {
		if !validCanvasDirectorShot(shot.Title, shot.Prompt, shot.Continuity) || !canvasText(shot.Narration, CanvasMaxNarrationRunes) ||
			!validCanvasDirectorShotFields(shot.ShotSize, shot.CameraMove, shot.KeyframePrompt, shot.Speaker) ||
			!validCanvasDirectorSource(shot.AfterNodeID, shot.EdgeRole) {
			return result, ErrCanvasInvalid
		}
		if shot.AfterNodeID != "" {
			node, ok := index[shot.AfterNodeID]
			if !ok || !canvasDirectorMediaSource(old.Nodes[node]) {
				return result, ErrCanvasInvalid
			}
		}
		n := newCanvasDirectorShot(shot.Title, shot.Prompt, shot.Narration)
		n.ShotSize, n.CameraMove = strings.TrimSpace(shot.ShotSize), strings.TrimSpace(shot.CameraMove)
		n.KeyframePrompt, n.Speaker = shot.KeyframePrompt, strings.TrimSpace(shot.Speaker)
		if shot.Characters != nil {
			n.Characters = cloneCanvasCharacters(*shot.Characters)
		}
		doc.Nodes = append(doc.Nodes, n)
		applied.CreatedShotIDs[i] = n.ID
		continues := shot.continuesPrevious(i)
		doc.Edges = links.appendEdges(doc.Edges, n.ID, shot.AnchorKeys, continues)
		switch {
		case shot.AfterNodeID != "":
			doc.Edges = append(doc.Edges, CanvasEdge{Source: shot.AfterNodeID, Target: n.ID, Role: shot.EdgeRole})
		case continues:
			doc.Edges = append(doc.Edges, CanvasEdge{Source: applied.CreatedShotIDs[i-1], Target: n.ID})
		}
	}
	if len(doc.Edges) > CanvasMaxEdges {
		return result, ErrCanvasLimit
	}
	if err := q.place(doc.Nodes, old, index); err != nil {
		return result, err
	}
	if doc.RequiredGraphVersion() == CanvasCharacterVersion && q.GraphVersion < CanvasCharacterVersion {
		return CanvasDirectorPatchCompilation{}, ErrCanvasConflict
	}
	lineage, err := doc.ValidatedLineage()
	if err != nil {
		return result, err
	}
	applied.EdgeCount = len(doc.Edges) - len(old.Edges)
	return CanvasDirectorPatchCompilation{Document: doc, Lineage: lineage, Applied: applied}, nil
}

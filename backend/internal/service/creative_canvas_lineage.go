package service

import "slices"

const (
	CanvasEdgeRoleFirstFrame = "first_frame"
	CanvasEdgeRoleLastFrame  = "last_frame"
	CanvasEdgeRoleReference  = "reference"
	CanvasMaxReferences      = 10
)

// A missing media input is a text-planning shot, never a request to use the parent's latest take.
type CanvasInput struct {
	Image   *CanvasImage `json:"image,omitempty"`
	VideoID string       `json:"video_id,omitempty"`
}

func (a CanvasInput) HasMedia() bool { return a.Image != nil || a.VideoID != "" }

func (a CanvasInput) Equal(b CanvasInput) bool {
	if a.VideoID != b.VideoID || (a.Image == nil) != (b.Image == nil) {
		return false
	}
	return a.Image == nil || *a.Image == *b.Image
}

type CanvasDraftInput struct {
	Characters []CanvasCharacterRef `json:"characters,omitempty"`
	CanvasInput
	LastFrame  *CanvasInput  `json:"last_frame,omitempty"`
	References []CanvasInput `json:"references,omitempty"`
}

func (a CanvasDraftInput) Equal(b CanvasDraftInput) bool {
	return slices.EqualFunc(a.Characters, b.Characters, equalCanvasCharacter) && a.CanvasInput.Equal(b.CanvasInput) &&
		(a.LastFrame == nil) == (b.LastFrame == nil) &&
		(a.LastFrame == nil || a.LastFrame.Equal(*b.LastFrame)) &&
		slices.EqualFunc(a.References, b.References, CanvasInput.Equal)
}

func (a CanvasDraftInput) Media() []CanvasInput {
	inputs := make([]CanvasInput, 0, 2+len(a.References))
	inputs = append(inputs, a.CanvasInput)
	if a.LastFrame != nil {
		inputs = append(inputs, *a.LastFrame)
	}
	return append(inputs, a.References...)
}

type CanvasResolvedMedia struct {
	CanvasInput
	Available bool `json:"available"`
}

// Returned for continuation nodes so clients don't have to guess which private asset to read.
type CanvasResolvedInput struct {
	CanvasInput
	Available  bool                  `json:"available"`
	LastFrame  *CanvasResolvedMedia  `json:"last_frame,omitempty"`
	References []CanvasResolvedMedia `json:"references,omitempty"`
}

type CanvasLineage struct {
	characters   map[string][]CanvasCharacterRef
	Parent       map[string]CanvasEdge
	Incoming     map[string][]CanvasEdge
	Input        map[string]CanvasInput
	Continuation map[string]bool
	roleRequired map[string]bool
}

func (g CanvasLineage) EdgeInput(e CanvasEdge) CanvasInput {
	if e.TakeID != "" {
		return CanvasInput{VideoID: e.TakeID}
	}
	return g.Input[e.Source]
}

func (g CanvasLineage) DraftInput(id string) CanvasDraftInput {
	in := CanvasDraftInput{CanvasInput: g.Input[id], Characters: cloneCanvasCharacters(g.characters[id])}
	for _, e := range g.Incoming[id] {
		switch e.Role {
		case CanvasEdgeRoleLastFrame:
			last := g.EdgeInput(e)
			in.LastFrame = &last
		case CanvasEdgeRoleReference:
			in.References = append(in.References, g.EdgeInput(e))
		}
	}
	return in
}

const (
	CanvasContinuationVersion = 2
	CanvasExtensionVersion    = 3
	CanvasAudioVersion        = 4
	CanvasCharacterVersion    = 5
)

// RequiredGraphVersion protects newer fields that older editors would drop on save.
func (d CanvasDocument) RequiredGraphVersion() int {
	for _, n := range d.Nodes {
		if n.CharacterRef != "" || len(n.Characters) > 0 {
			return CanvasCharacterVersion
		}
	}
	if d.Assembly != nil {
		return CanvasAudioVersion
	}
	continuationSources := make(map[string]bool)
	required := 1
	for _, n := range d.Nodes {
		if n.Narration != "" || n.VoiceoverAudioID != "" {
			return CanvasAudioVersion
		}
		if n.Kind == CanvasNodeKindGroup || n.Width != 0 || n.Height != 0 || n.Color != "" {
			required = max(required, CanvasExtensionVersion)
		}
		if n.Kind == "video" || n.Kind == "video-draft" {
			continuationSources[n.ID] = true
		}
	}
	for _, e := range d.Edges {
		if e.Role != "" {
			required = max(required, CanvasExtensionVersion)
			continue
		}
		if continuationSources[e.Source] {
			required = max(required, CanvasContinuationVersion)
		}
	}
	return required
}

func (g CanvasLineage) RequiredGraphVersionForDraft(id string) int {
	if len(g.characters[id]) > 0 {
		return CanvasCharacterVersion
	}
	if g.roleRequired[id] {
		return CanvasExtensionVersion
	}
	if g.Continuation[id] {
		return CanvasContinuationVersion
	}
	return 1
}

func CheckCanvasGraphVersion(version, required int) error {
	if version < 0 || version > CanvasCharacterVersion {
		return canvasInvalidf("graph_version %d 超出支持范围 (0–%d)", version, CanvasCharacterVersion)
	}
	if required >= CanvasContinuationVersion && version < required {
		return ErrCanvasConflict
	}
	return nil
}

// Lineage resolves each node once. Notes are annotations, not media parents. A pinned edge still
// participates in cycle detection; pinning a take must not make a back-edge legal.
func (d CanvasDocument) Lineage() (CanvasLineage, error) {
	g := CanvasLineage{
		characters: make(map[string][]CanvasCharacterRef),
		Parent:     make(map[string]CanvasEdge), Incoming: make(map[string][]CanvasEdge),
		Input: make(map[string]CanvasInput), Continuation: make(map[string]bool),
		roleRequired: make(map[string]bool),
	}
	if len(d.Nodes) > CanvasMaxNodes || len(d.Edges) > CanvasMaxEdges {
		return g, canvasInvalidf("节点或连线数量超出上限")
	}
	nodes := make(map[string]CanvasNode, len(d.Nodes))
	for _, n := range d.Nodes {
		nodes[n.ID] = n
		if len(n.Characters) > 0 {
			g.characters[n.ID] = cloneCanvasCharacters(n.Characters)
		}
	}
	seen := make(map[[2]string]bool, len(d.Edges))
	for idx, e := range d.Edges {
		key := [2]string{e.Source, e.Target}
		src, okS := nodes[e.Source]
		dst, okT := nodes[e.Target]
		if !okS || !okT {
			return g, canvasInvalidf("edges[%d] 引用了不存在的节点 (source=%q, target=%q)", idx, e.Source, e.Target)
		}
		if e.Source == e.Target {
			return g, canvasInvalidf("edges[%d] 不允许自环连接 (%s)", idx, e.Source)
		}
		if seen[key] {
			return g, canvasInvalidf("edges[%d] 存在重复连线 (%s -> %s)", idx, e.Source, e.Target)
		}
		seen[key] = true
		if src.Kind == "note" && (dst.Kind == "image" || dst.Kind == "video-draft") && e.TakeID == "" && e.Role == "" {
			continue
		}
		if dst.Kind != "video-draft" || (src.Kind != "image" && src.Kind != "video" && src.Kind != "video-draft") {
			return g, canvasInvalidf("edges[%d] 连线类型非法（仅允许 image/video/video-draft 指向 video-draft，当前 %s -> %s）", idx, src.Kind, dst.Kind)
		}
		if e.TakeID != "" && (src.Kind != "video-draft" || !CanvasID(e.TakeID)) {
			return g, canvasInvalidf("edges[%d].take_id 仅允许在 source 为 video-draft 时使用且须为合法 UUID", idx)
		}
		incoming := g.Incoming[e.Target]
		if len(incoming) > 0 && (incoming[0].Role == CanvasEdgeRoleReference) != (e.Role == CanvasEdgeRoleReference) {
			return g, canvasInvalidf("edges[%d] 目标节点 %s 不可混用 reference 与首尾帧连线", idx, e.Target)
		}
		switch e.Role {
		case "", CanvasEdgeRoleFirstFrame:
			if _, exists := g.Parent[e.Target]; exists {
				return g, canvasInvalidf("edges[%d] 目标节点 %s 已有主输入/首帧连线", idx, e.Target)
			}
			g.Parent[e.Target] = e
		case CanvasEdgeRoleLastFrame:
			if slices.ContainsFunc(incoming, func(e CanvasEdge) bool { return e.Role == CanvasEdgeRoleLastFrame }) {
				return g, canvasInvalidf("edges[%d] 目标节点 %s 已有尾帧连线", idx, e.Target)
			}
		case CanvasEdgeRoleReference:
			if len(incoming) >= CanvasMaxReferences {
				return g, canvasInvalidf("edges[%d] 目标节点 %s 参考连线超过上限 %d", idx, e.Target, CanvasMaxReferences)
			}
		default:
			return g, canvasInvalidf("edges[%d].role %q 不受支持（支持 first_frame/last_frame/reference）", idx, e.Role)
		}
		g.Incoming[e.Target] = append(incoming, e)
		if src.Kind != "image" || e.Role != "" {
			g.Continuation[e.Target] = true
		}
	}
	for _, incoming := range g.Incoming {
		// Frame slots are named; only reference order carries meaning.
		if len(incoming) == 2 && incoming[0].Role == CanvasEdgeRoleLastFrame {
			incoming[0], incoming[1] = incoming[1], incoming[0]
		}
	}
	visiting := make(map[string]bool, len(d.Nodes))
	primaryUsesRole := make(map[string]bool)
	var visit func(string) error
	visit = func(id string) error {
		if _, ok := g.Input[id]; ok {
			return nil
		}
		if visiting[id] {
			return canvasInvalidf("画布连线存在循环依赖（节点 %s）", id)
		}
		visiting[id] = true
		n := nodes[id]
		input := CanvasInput{Image: n.Image, VideoID: n.VideoID}
		for _, e := range g.Incoming[id] {
			if err := visit(e.Source); err != nil {
				return err
			}
			if e.Role != "" || (e.TakeID == "" && primaryUsesRole[e.Source]) {
				g.roleRequired[id] = true
			}
		}
		if e, ok := g.Parent[id]; ok {
			input = g.EdgeInput(e)
			// Unpinned descendants inherit the primary input, not the parent's secondary slots.
			primaryUsesRole[id] = e.Role != "" || (e.TakeID == "" && primaryUsesRole[e.Source])
		}
		delete(visiting, id)
		g.Input[id] = input
		return nil
	}
	for _, n := range d.Nodes {
		if err := visit(n.ID); err != nil {
			return g, err
		}
	}
	return g, nil
}

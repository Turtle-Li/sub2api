package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	CanvasMaxNodes          = 160
	CanvasMaxEdges          = 320
	CanvasMaxBoards         = 32
	CanvasMaxAttempts       = 256
	CanvasMaxDraftAttempts  = 48
	CanvasBodyLimit         = 512 << 10
	CanvasMaxTitleRunes     = 100
	CanvasMaxNarrationRunes = 600
	canvasMaxShotSize       = 32
	canvasMaxCameraMove     = 64
	canvasMaxKeyframePrompt = 4000
	canvasMaxSpeaker        = 64
	CanvasMaxPreviewNodes   = 24
	CanvasMaxPreviewEdges   = 48
	CanvasNodeKindGroup     = "group"
	canvasMaxCoordinate     = 1e7
	canvasMaxNodeDimension  = 4000
)

var (
	ErrCanvasInvalid  = errors.New("画布内容无效")
	ErrCanvasNotFound = errors.New("画布不存在或不可访问")
	ErrCanvasConflict = errors.New("画布已变化，请重新加载后再保存")
	// ErrCanvasBoundSource rejects a save that alters the inputs of a draft already bound to a
	// take. The take may have been bound by another tab at the editor's own revision (binding does
	// not bump the board revision), so it is a conflict resolved by reloading, not invalid input.
	ErrCanvasBoundSource             = fmt.Errorf("%w（视频草稿已提交生成，其来源不可再修改）", ErrCanvasConflict)
	ErrCanvasRequestAlreadyBound     = fmt.Errorf("%w（该请求 ID 已绑定到其他分镜或来源不一致）", ErrCanvasConflict)
	ErrCanvasRequestAlreadySubmitted = fmt.Errorf("%w（该视频任务已存在，无需 bind；如需拼装已有视频请直接写入 export.json）", ErrCanvasConflict)
	ErrCanvasBindRace                = fmt.Errorf("%w（分镜绑定发生并发冲突，请刷新后重试）", ErrCanvasConflict)
	ErrCanvasLimit                   = errors.New("已达画布容量限制")
	ErrCanvasAsset                   = errors.New("作品不可用，请重新选择本人的作品")
	canvasSegment                    = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,127}$`)
)

type CanvasViewport struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}
type CanvasImage struct {
	Route int64  `json:"route"`
	Batch string `json:"batchId"`
	Item  string `json:"itemId"`
	Index int    `json:"index"`
}
type CanvasNode struct {
	CharacterRef     string               `json:"character_ref,omitempty"`
	Characters       []CanvasCharacterRef `json:"characters,omitempty"`
	ID               string               `json:"id"`
	Kind             string               `json:"kind"`
	X                float64              `json:"x"`
	Y                float64              `json:"y"`
	Title            string               `json:"title,omitempty"`
	Prompt           string               `json:"prompt,omitempty"`
	Image            *CanvasImage         `json:"image,omitempty"`
	VideoID          string               `json:"video_id,omitempty"`
	PinnedID         string               `json:"pinned_id,omitempty"`
	Width            float64              `json:"width,omitempty"`
	Height           float64              `json:"height,omitempty"`
	Color            string               `json:"color,omitempty"`
	Narration        string               `json:"narration,omitempty"`
	ShotSize         string               `json:"shot_size,omitempty"`
	CameraMove       string               `json:"camera_move,omitempty"`
	KeyframePrompt   string               `json:"keyframe_prompt,omitempty"`
	Speaker          string               `json:"speaker,omitempty"`
	VoiceoverAudioID string               `json:"voiceover_audio_id,omitempty"`
}
type CanvasEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	TakeID string `json:"take_id,omitempty"`
	Role   string `json:"role,omitempty"`
}
type CanvasDocument struct {
	Viewport CanvasViewport      `json:"viewport"`
	Nodes    []CanvasNode        `json:"nodes"`
	Edges    []CanvasEdge        `json:"edges"`
	Assembly *CanvasAssemblySpec `json:"assembly,omitempty"`
}
type CanvasSummary struct {
	ID           string              `json:"id"`
	Title        string              `json:"title"`
	Revision     int64               `json:"revision"`
	UpdatedAt    time.Time           `json:"updated_at"`
	NodeCount    int                 `json:"node_count"`
	EdgeCount    int                 `json:"edge_count"`
	PreviewNodes []CanvasPreviewNode `json:"preview_nodes,omitempty"`
	PreviewEdges []CanvasPreviewEdge `json:"preview_edges,omitempty"`
}
type CanvasPreviewNode struct {
	Kind string  `json:"kind"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
}

type CanvasPreviewEdge struct {
	Source int `json:"source"`
	Target int `json:"target"`
}

func (s *CanvasSummary) SetDocumentSummary(d CanvasDocument) {
	s.NodeCount, s.EdgeCount = len(d.Nodes), len(d.Edges)
	s.PreviewNodes, s.PreviewEdges = nil, nil
	indices := make(map[string]int, min(len(d.Nodes), CanvasMaxPreviewNodes))
	for _, n := range d.Nodes {
		if len(s.PreviewNodes) == CanvasMaxPreviewNodes {
			break
		}
		switch n.Kind {
		case "image", "video", "video-draft", "note", CanvasNodeKindGroup:
			indices[n.ID] = len(s.PreviewNodes)
			s.PreviewNodes = append(s.PreviewNodes, CanvasPreviewNode{Kind: n.Kind, X: n.X, Y: n.Y})
		}
	}
	for _, e := range d.Edges {
		if len(s.PreviewEdges) == CanvasMaxPreviewEdges {
			break
		}
		source, hasSource := indices[e.Source]
		target, hasTarget := indices[e.Target]
		if hasSource && hasTarget {
			s.PreviewEdges = append(s.PreviewEdges, CanvasPreviewEdge{Source: source, Target: target})
		}
	}
}

type CanvasAsset struct {
	Available bool            `json:"available"`
	Job       *VideoStudioJob `json:"job,omitempty"`
}
type CanvasAttempt struct {
	Unavailable bool            `json:"unavailable,omitempty"`
	NodeID      string          `json:"node_id"`
	RequestID   string          `json:"request_id"`
	CreatedAt   time.Time       `json:"created_at"`
	Job         *VideoStudioJob `json:"job,omitempty"`
}
type CreativeCanvas struct {
	CanvasSummary
	Document CanvasDocument                 `json:"document"`
	Assets   map[string]CanvasAsset         `json:"assets"`
	Attempts []CanvasAttempt                `json:"attempts"`
	Inputs   map[string]CanvasResolvedInput `json:"inputs,omitempty"`
}
type CanvasCreate struct {
	Title        string          `json:"title"`
	Document     *CanvasDocument `json:"document,omitempty"`
	GraphVersion int             `json:"graph_version,omitempty"`
}

// A new board has no bound attempts to supply pinned takes or preview versions.
func (q CanvasCreate) ValidatedLineage() (CanvasLineage, error) {
	if q.Document == nil {
		return CanvasLineage{}, nil
	}
	lineage, err := q.Document.ValidatedLineage()
	if err != nil {
		return CanvasLineage{}, err
	}
	if err := CheckCanvasGraphVersion(q.GraphVersion, q.Document.RequiredGraphVersion()); err != nil {
		return CanvasLineage{}, err
	}
	if slices.ContainsFunc(q.Document.Nodes, func(n CanvasNode) bool { return n.PinnedID != "" }) ||
		slices.ContainsFunc(q.Document.Edges, func(e CanvasEdge) bool { return e.TakeID != "" }) {
		return CanvasLineage{}, ErrCanvasInvalid
	}
	return lineage, nil
}

type CanvasUpdate struct {
	GraphVersion int            `json:"graph_version,omitempty"`
	Title        string         `json:"title"`
	Revision     int64          `json:"revision"`
	Document     CanvasDocument `json:"document"`
}

// The canvas store has no submission, provider-poll, media-download or billing capabilities.
type CreativeCanvasStore interface {
	List(context.Context, int64) ([]CanvasSummary, error)
	Create(context.Context, int64, CanvasCreate) (CreativeCanvas, error)
	Duplicate(context.Context, int64, string, string) (CreativeCanvas, error)
	Get(context.Context, int64, string) (CreativeCanvas, error)
	Save(context.Context, int64, string, CanvasUpdate) error
	Remove(context.Context, int64, string, int64) error
	Bind(context.Context, int64, string, string, string, int64, int) error
	ResolveImages(context.Context, int64, []CanvasImage) (map[CanvasImage]bool, error)
	ReadJobs(context.Context, int64, []string) ([]VideoStudioJob, error)
}

func CanvasID(s string) bool {
	u, e := uuid.Parse(s)
	return e == nil && u != uuid.Nil && s == u.String()
}
func canvasText(s string, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' }) < 0
}
func CanvasTitle(s string) bool {
	return strings.TrimSpace(s) != "" && canvasText(s, CanvasMaxTitleRunes)
}

func CanvasDuplicateTitle(source, requested string) (string, error) {
	if title := strings.TrimSpace(requested); title != "" {
		if !CanvasTitle(requested) {
			return "", ErrCanvasInvalid
		}
		return title, nil
	}
	const suffix = " (副本)"
	runes := []rune(source)
	return string(runes[:min(len(runes), CanvasMaxTitleRunes-utf8.RuneCountInString(suffix))]) + suffix, nil
}

func (d CanvasDocument) Duplicate() CanvasDocument {
	d.Nodes, d.Edges = slices.Clone(d.Nodes), slices.Clone(d.Edges)
	ids := make(map[string]string, len(d.Nodes))
	for i := range d.Nodes {
		n := &d.Nodes[i]
		id := uuid.NewString()
		ids[n.ID], n.ID, n.PinnedID = id, id, ""
		if n.Image != nil {
			image := *n.Image
			n.Image = &image
		}
	}
	for i := range d.Edges {
		e := &d.Edges[i]
		e.Source, e.Target, e.TakeID = ids[e.Source], ids[e.Target], ""
	}
	return d
}

func canvasCoord(f float64) bool { return !math.IsNaN(f) && math.Abs(f) <= canvasMaxCoordinate }
func canvasDimension(f float64, minimum float64) bool {
	return f == 0 || (f >= minimum && f <= canvasMaxNodeDimension)
}

func (n CanvasNode) validStyle() bool {
	if n.Kind != "note" && n.Kind != CanvasNodeKindGroup {
		return n.Width == 0 && n.Height == 0 && n.Color == ""
	}
	if !canvasDimension(n.Width, 160) || !canvasDimension(n.Height, 120) {
		return false
	}
	switch n.Color {
	case "", "slate", "teal", "blue", "violet", "amber", "rose":
		return true
	default:
		return false
	}
}
func (d CanvasDocument) Validate() error {
	_, err := d.ValidatedLineage()
	return err
}

func canvasInvalidf(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrCanvasInvalid}, args...)...)
}

func (d CanvasDocument) ValidatedLineage() (CanvasLineage, error) {
	if d.Nodes == nil {
		return CanvasLineage{}, canvasInvalidf("document.nodes 不可为 null")
	}
	if d.Edges == nil {
		return CanvasLineage{}, canvasInvalidf("document.edges 不可为 null")
	}
	if len(d.Nodes) > CanvasMaxNodes {
		return CanvasLineage{}, canvasInvalidf("document.nodes 数量 %d 超过上限 %d", len(d.Nodes), CanvasMaxNodes)
	}
	if len(d.Edges) > CanvasMaxEdges {
		return CanvasLineage{}, canvasInvalidf("document.edges 数量 %d 超过上限 %d", len(d.Edges), CanvasMaxEdges)
	}
	if !canvasCoord(d.Viewport.X) || !canvasCoord(d.Viewport.Y) {
		return CanvasLineage{}, canvasInvalidf("document.viewport 坐标超出允许范围")
	}
	if !canvasCoord(d.Viewport.Zoom) || d.Viewport.Zoom < 0.05 || d.Viewport.Zoom > 8 {
		return CanvasLineage{}, canvasInvalidf("document.viewport.zoom 须在 0.05–8 之间（当前为 %v）", d.Viewport.Zoom)
	}
	kinds := make(map[string]string, len(d.Nodes))
	for idx, n := range d.Nodes {
		if !CanvasID(n.ID) {
			return CanvasLineage{}, canvasInvalidf("nodes[%d].id %q 必须为合法 UUID", idx, n.ID)
		}
		if kinds[n.ID] != "" {
			return CanvasLineage{}, canvasInvalidf("nodes[%d].id %q 重复", idx, n.ID)
		}
		if !canvasCoord(n.X) || !canvasCoord(n.Y) {
			return CanvasLineage{}, canvasInvalidf("nodes[%d] (%s) 坐标 x/y 超出允许范围", idx, n.ID)
		}
		if !canvasText(n.Title, 120) {
			return CanvasLineage{}, canvasInvalidf("nodes[%d].title 超过 120 字符或含非法控制字符", idx)
		}
		if !canvasText(n.Prompt, 4000) {
			return CanvasLineage{}, canvasInvalidf("nodes[%d].prompt 超过 4000 字符或含非法控制字符", idx)
		}
		if !canvasText(n.ShotSize, canvasMaxShotSize) || !canvasText(n.CameraMove, canvasMaxCameraMove) ||
			!canvasText(n.KeyframePrompt, canvasMaxKeyframePrompt) || !canvasText(n.Speaker, canvasMaxSpeaker) {
			return CanvasLineage{}, canvasInvalidf("nodes[%d] 分镜字段超过长度限制或含非法控制字符", idx)
		}
		if (n.ShotSize != "" || n.CameraMove != "" || n.KeyframePrompt != "" || n.Speaker != "") && n.Kind != "video-draft" && n.Kind != "video" {
			return CanvasLineage{}, canvasInvalidf("nodes[%d] 仅视频节点允许分镜字段", idx)
		}
		if !canvasText(n.Narration, CanvasMaxNarrationRunes) {
			return CanvasLineage{}, canvasInvalidf("nodes[%d].narration 超过 %d 字符或含非法控制字符", idx, CanvasMaxNarrationRunes)
		}
		if !n.validStyle() {
			return CanvasLineage{}, canvasInvalidf("nodes[%d] (%s, kind=%s) 尺寸或颜色样式字段无效（width/height/color 仅支持 note/group 节点）", idx, n.ID, n.Kind)
		}
		if n.CharacterRef != "" && (n.Kind != "note" || !validCharacterID(n.CharacterRef)) || !validCanvasCharacters(n.Characters) {
			return CanvasLineage{}, canvasInvalidf("nodes[%d] 角色引用无效", idx)
		}
		if (n.Narration != "" || n.VoiceoverAudioID != "") && n.Kind != "video-draft" && n.Kind != "video" {
			return CanvasLineage{}, canvasInvalidf("nodes[%d] (kind=%s) 不支持 narration 或 voiceover_audio_id（仅 video/video-draft 支持）", idx, n.Kind)
		}
		if n.VoiceoverAudioID != "" && !CanvasID(n.VoiceoverAudioID) {
			return CanvasLineage{}, canvasInvalidf("nodes[%d].voiceover_audio_id %q 必须为合法 UUID", idx, n.VoiceoverAudioID)
		}
		kinds[n.ID] = n.Kind
		if (n.Kind == "image") != (n.Image != nil) {
			return CanvasLineage{}, canvasInvalidf("nodes[%d] (kind=%s) image 字段与节点类型不匹配", idx, n.Kind)
		}
		if (n.Kind == "video") != (n.VideoID != "") {
			return CanvasLineage{}, canvasInvalidf("nodes[%d] (kind=%s) video_id 字段与节点类型不匹配", idx, n.Kind)
		}
		if n.PinnedID != "" && (n.Kind != "video-draft" || !CanvasID(n.PinnedID)) {
			return CanvasLineage{}, canvasInvalidf("nodes[%d].pinned_id 仅支持 video-draft 节点且必须为合法 UUID", idx)
		}
		switch n.Kind {
		case "image":
			i := n.Image
			if i.Route < 0 || i.Route > 1<<53-1 || i.Index < 0 || i.Index > 4095 || !canvasSegment.MatchString(i.Batch) || !canvasSegment.MatchString(i.Item) {
				return CanvasLineage{}, canvasInvalidf("nodes[%d].image 引用字段（batchId/itemId/route/index）无效", idx)
			}
		case "video":
			if !CanvasID(n.VideoID) {
				return CanvasLineage{}, canvasInvalidf("nodes[%d].video_id %q 必须为合法 UUID", idx, n.VideoID)
			}
		case "video-draft", "note":
		case CanvasNodeKindGroup:
			if n.Prompt != "" {
				return CanvasLineage{}, canvasInvalidf("nodes[%d] (kind=group) 不允许设置 prompt", idx)
			}
		default:
			return CanvasLineage{}, canvasInvalidf("nodes[%d].kind %q 不受支持（仅支持 image/video/video-draft/note/group）", idx, n.Kind)
		}
	}
	if d.Assembly != nil {
		if err := d.Assembly.Validate(); err != nil {
			return CanvasLineage{}, err
		}
	}
	return d.Lineage()
}

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var regexpTalking = regexp.MustCompile(`(?i)talking|portrait|person|speaker|human|口播|人物|人像|出镜`)

type VideoBreakdownCloneRequest struct {
	TargetCharacterCardID string `json:"target_character_card_id,omitempty"`
	Style                 string `json:"style"`
	TargetProduct         string `json:"target_product"`
	TargetCharacter       string `json:"target_character"`
	BrandTone             string `json:"brand_tone"`
	PreferredVideoModel   string `json:"preferred_video_model"`
	UseSourceVideoRef     *bool  `json:"use_source_video_ref"`
	ReferenceAssets       struct {
		ProductImage      any   `json:"product_image"`
		CharacterImage    any   `json:"character_image"`
		UseSourceVideoRef *bool `json:"use_source_video_ref"`
	} `json:"reference_assets"`
	CLIUser *User `json:"-"`
}

type VideoBreakdownCloneShot struct {
	Characters                []CanvasCharacterRef `json:"characters,omitempty"`
	ShotID                    int                  `json:"shot_id"`
	StartMS                   int                  `json:"start_ms"`
	EndMS                     int                  `json:"end_ms"`
	DurationMS                int                  `json:"duration_ms"`
	RecommendedModel          string               `json:"recommended_model"`
	RecommendedLane           string               `json:"recommended_lane"`
	ReferenceStrategy         string               `json:"reference_strategy"`
	RewrittenFirstFramePrompt string               `json:"rewritten_first_frame_prompt"`
	RewrittenVideoPrompt      string               `json:"rewritten_video_prompt"`
	RewrittenNarration        string               `json:"rewritten_narration"`
	StoryboardShot            CanvasStoryboardShot `json:"storyboard_shot"`
}
type VideoBreakdownClonePlan struct {
	CharacterCardID     string                       `json:"character_card_id,omitempty"`
	CharacterName       string                       `json:"character_name,omitempty"`
	CharacterVoiceID    string                       `json:"character_voice_id,omitempty"`
	JobID               string                       `json:"job_id"`
	Style               string                       `json:"style"`
	Summary             string                       `json:"summary"`
	Shots               []VideoBreakdownCloneShot    `json:"shots"`
	StoryboardBlueprint CanvasStoryboardApplyRequest `json:"storyboard_blueprint"`
}

func breakdownShotModel(models []VideoStudioModel, shot VideoBreakdownShot, q VideoBreakdownCloneRequest) (string, string, string) {
	talking := shot.Narration != "" && regexpTalking.MatchString(shot.SourceType+" "+shot.SubjectAction)
	useRef := q.ReferenceAssets.UseSourceVideoRef
	if useRef == nil {
		useRef = q.UseSourceVideoRef
	}
	ref := shot.CloneBlueprint.VideoRefRecommended && (useRef == nil || *useRef)
	lane, strategy := "image_to_video", "首帧或首尾帧控制产品外观"
	if ref {
		lane, strategy = "video_image_reference", "参考视频提取运镜，参考图锁定主体"
	} else if talking {
		lane, strategy = "digital_human", "可选数字人口播，需授权的人像与旁白"
	}
	if talking && ref {
		strategy += "；可选数字人口播"
	}
	if breakdownHasAsset(q.ReferenceAssets.ProductImage) {
		strategy += "；以商品图为准"
	}
	if breakdownHasAsset(q.ReferenceAssets.CharacterImage) {
		strategy += "；以角色图为准"
	}
	best, score := "", -1
	for _, model := range models {
		image := slices.Contains(model.ReferenceKinds, "image")
		video := slices.Contains(model.ReferenceKinds, "video")
		digital := IsDigitalHumanVideoModel(model.ID)
		if lane == "digital_human" && !digital || lane != "digital_human" && digital || ref && (!image || !video) || lane == "image_to_video" && !model.SupportsFrames && !image {
			continue
		}
		rank := 0
		if model.Recommended {
			rank++
		}
		if lane == "image_to_video" && model.SupportsFrames {
			rank += 2
		}
		if model.ID == q.PreferredVideoModel {
			rank += 4
		}
		if rank > score {
			best, score = model.ID, rank
		}
	}
	return best, lane, strategy
}

func breakdownHasAsset(value any) bool {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v) != ""
	case bool:
		return v
	}
	return false
}

func clipBreakdownPrompt(s string) string {
	r := []rune(s)
	return string(r[:min(4000, len(r))])
}

func breakdownStoryboard(shot VideoBreakdownShot, meta VideoBreakdownSourceMeta, first, video, narration string) CanvasStoryboardShot {
	w, h := meta.Width, meta.Height
	ratio := "原画幅"
	if w > 0 && h > 0 {
		a, b := w, h
		for b != 0 {
			a, b = b, a%b
		}
		ratio = fmt.Sprintf("%d:%d", w/a, h/a)
	}
	return CanvasStoryboardShot{Title: fmt.Sprintf("分镜 %02d", shot.ShotID), Prompt: clipBreakdownPrompt(fmt.Sprintf("时长 %d ms · 画幅 %s\n首帧：%s\n视频：%s", shot.DurationMS, ratio, first, video)), Narration: narration, Continuity: "root"}
}

func (s *VideoBreakdownService) completed(ctx context.Context, uid int64, id string) (*VideoBreakdownJob, error) {
	j, e := s.GetJob(ctx, uid, id)
	if e != nil {
		return nil, e
	}
	if j.Status != "completed" || j.Breakdown == nil {
		return nil, errBreakdownPending
	}
	return j, nil
}

func (s *VideoBreakdownService) BuildClonePlan(ctx context.Context, uid int64, id string, q VideoBreakdownCloneRequest) (*VideoBreakdownClonePlan, error) {
	j, e := s.completed(ctx, uid, id)
	if e != nil {
		return nil, e
	}
	direction := map[string]string{"faithful": "保留原镜头构图、节奏和运镜", "organic": "自然光、手持生活感，先展示真实使用场景", "paid": "开场突出商品，节奏紧凑，结尾留出行动引导"}[q.Style]
	if direction == "" || !canvasText(q.TargetProduct, 200) || !canvasText(q.TargetCharacter, 200) || !canvasText(q.BrandTone, 200) || s.private(q.TargetProduct+" "+q.TargetCharacter+" "+q.BrandTone) {
		return nil, ErrBreakdownInput
	}
	var models []VideoStudioModel
	if s.directory != nil {
		if list, err := s.directory(ctx, uid, q.CLIUser); err == nil {
			models = list
		}
	}
	if q.TargetProduct != "" {
		direction += "；商品替换为" + q.TargetProduct
	}
	if q.TargetCharacter != "" {
		direction += "；人物替换为" + q.TargetCharacter
	}
	if q.BrandTone != "" {
		direction += "；品牌语气：" + q.BrandTone
	}
	plan := &VideoBreakdownClonePlan{JobID: id, Style: q.Style, Summary: direction, StoryboardBlueprint: CanvasStoryboardApplyRequest{GraphVersion: CanvasAudioVersion, Revision: 1, Title: "爆款复刻"}}
	var cast *CharacterPlan
	if q.TargetCharacterCardID != "" {
		cast, e = s.characters.ResolveCharacterCards(ctx, uid, CharacterResolveRequest{Target: "video", Characters: []string{q.TargetCharacterCardID}})
		if e != nil {
			return nil, e
		}
		c := cast.Characters[0]
		plan.CharacterCardID, plan.CharacterName, plan.CharacterVoiceID = c.AssetID, c.Name, cast.Merged.VoiceID
		if q.TargetCharacter == "" {
			q.TargetCharacter = c.Name
		}
		if c.Prompt.Full != "" {
			direction += "；人物外观：" + c.Prompt.Full
		}
		plan.Summary = direction
	}
	for i, shot := range j.Breakdown.Shots {
		model, lane, strategy := breakdownShotModel(models, shot, q)
		if s.private(model) {
			model = ""
		}
		narration := shot.Narration
		if q.TargetProduct != "" {
			narration = strings.NewReplacer("{{product}}", q.TargetProduct, "{product}", q.TargetProduct, "[商品]", q.TargetProduct).Replace(narration)
		}
		if q.TargetCharacter != "" {
			narration = strings.NewReplacer("{{character}}", q.TargetCharacter, "{character}", q.TargetCharacter, "[人物]", q.TargetCharacter).Replace(narration)
		}
		if narration != "" && i == 0 && q.TargetProduct != "" && !strings.Contains(narration, q.TargetProduct) {
			if q.Style == "organic" {
				narration = "今天试试" + q.TargetProduct + "。" + narration
			} else {
				narration = q.TargetProduct + "，" + narration
			}
		}
		if narration != "" && q.Style == "paid" && i == len(j.Breakdown.Shots)-1 {
			narration += " 了解更多详情。"
		}
		first := clipBreakdownPrompt(direction + "。" + shot.CloneBlueprint.FirstFramePrompt)
		video := clipBreakdownPrompt(direction + "。" + shot.CloneBlueprint.VideoPrompt)
		storyboard := breakdownStoryboard(shot, j.SourceMeta, first, video, narration)
		plan.Shots = append(plan.Shots, VideoBreakdownCloneShot{ShotID: shot.ShotID, StartMS: shot.StartMS, EndMS: shot.EndMS, DurationMS: shot.DurationMS, RecommendedModel: model, RecommendedLane: lane, ReferenceStrategy: strategy, RewrittenFirstFramePrompt: first, RewrittenVideoPrompt: video, RewrittenNarration: narration, StoryboardShot: storyboard})
		plan.StoryboardBlueprint.Shots = append(plan.StoryboardBlueprint.Shots, storyboard)
	}
	if cast != nil {
		plan.StoryboardBlueprint.AttachCharacters(cast)
		for i := range plan.Shots {
			plan.Shots[i].StoryboardShot = plan.StoryboardBlueprint.Shots[i]
			plan.Shots[i].Characters = cloneCanvasCharacters(plan.StoryboardBlueprint.Characters)
		}
	}
	return plan, nil
}

type VideoBreakdownCanvasRequest struct {
	BoardID      string                   `json:"board_id"`
	Title        string                   `json:"title"`
	UseClonePlan bool                     `json:"use_clone_plan"`
	ClonePlan    *VideoBreakdownClonePlan `json:"clone_plan"`
	Shots        []VideoBreakdownShot     `json:"shots"`
}
type VideoBreakdownCanvasResult struct {
	BoardID   string `json:"board_id"`
	ShotCount int    `json:"shot_count"`
	Created   bool   `json:"created"`
}

func (s *VideoBreakdownService) ToCanvas(ctx context.Context, uid int64, id string, q VideoBreakdownCanvasRequest) (*VideoBreakdownCanvasResult, error) {
	j, e := s.completed(ctx, uid, id)
	if e != nil {
		return nil, e
	}
	if s.canvas == nil {
		return nil, ErrCanvasNotFound
	}
	title := strings.TrimSpace(q.Title)
	if title == "" {
		title = "视频拆解"
	}
	if !CanvasTitle(title) {
		return nil, ErrBreakdownInput
	}
	shots := j.Breakdown.Shots
	var storyboard []CanvasStoryboardShot
	var cast *CharacterPlan
	if plan := q.ClonePlan; plan != nil {
		if len(q.Shots) > 0 || plan.JobID != id || len(plan.Shots) != len(shots) {
			return nil, ErrBreakdownInput
		}
		if plan.CharacterCardID != "" {
			if !validCharacterID(plan.CharacterCardID) {
				return nil, ErrBreakdownInput
			}
			cast, e = s.characters.ResolveCharacterCards(ctx, uid, CharacterResolveRequest{Target: "video", Characters: []string{plan.CharacterCardID}})
			if e != nil {
				return nil, e
			}
		}
		for i, cs := range plan.Shots {
			if cs.ShotID != shots[i].ShotID {
				return nil, ErrBreakdownInput
			}
			storyboard = append(storyboard, breakdownStoryboard(shots[i], j.SourceMeta, cs.RewrittenFirstFramePrompt, cs.RewrittenVideoPrompt, cs.RewrittenNarration))
		}
	} else {
		if len(q.Shots) > 0 {
			shots = q.Shots
		}
		seen := map[int]bool{}
		for _, shot := range shots {
			if shot.ShotID <= 0 || shot.ShotID > len(j.Breakdown.Shots) || seen[shot.ShotID] {
				return nil, ErrBreakdownInput
			}
			seen[shot.ShotID] = true
			storyboard = append(storyboard, breakdownStoryboard(j.Breakdown.Shots[shot.ShotID-1], j.SourceMeta, shot.CloneBlueprint.FirstFramePrompt, shot.CloneBlueprint.VideoPrompt, shot.Narration))
		}
	}
	created := q.BoardID == ""
	board := CreativeCanvas{CanvasSummary: CanvasSummary{Title: title, Revision: 1}, Document: CanvasDocument{Viewport: CanvasViewport{Zoom: 1}, Nodes: []CanvasNode{}, Edges: []CanvasEdge{}}}
	if !created {
		if !CanvasID(q.BoardID) {
			return nil, ErrCanvasNotFound
		}
		board, e = s.canvas.Get(ctx, uid, q.BoardID)
		if e != nil {
			return nil, e
		}
	}
	version := max(CanvasAudioVersion, board.Document.RequiredGraphVersion())
	if cast != nil {
		version = CanvasCharacterVersion
	}
	// Compile groups in memory, then one owner-scoped transaction. Never create an empty board first.
	for group := range slices.Chunk(storyboard, CanvasStoryboardMaxShots) {
		req := CanvasStoryboardApplyRequest{Title: title, GraphVersion: CanvasAudioVersion, Revision: board.Revision, Shots: group}
		req.AttachCharacters(cast)
		req.GraphVersion = version
		compiled, e := req.Compile(board.Document)
		if e != nil {
			return nil, e
		}
		board.Document = compiled.Document
	}
	update := CanvasUpdate{Title: board.Title, Revision: board.Revision + 1, GraphVersion: version, Document: board.Document}
	raw, e := json.Marshal(update)
	if e != nil || len(raw) > CanvasBodyLimit {
		return nil, ErrCanvasLimit
	}
	if created {
		board, e = s.canvas.Create(ctx, uid, CanvasCreate{GraphVersion: version, Title: title, Document: &board.Document})
	} else {
		update.Revision = board.Revision
		e = s.canvas.Save(ctx, uid, q.BoardID, update)
	}
	if e != nil {
		return nil, e
	}
	return &VideoBreakdownCanvasResult{board.ID, len(storyboard), created}, nil
}

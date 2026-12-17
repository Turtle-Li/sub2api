// Package useraccess describes permissions a user may delegate to the CLI.
package useraccess

import (
	"errors"
	"slices"
	"strings"
)

const (
	AccountRead    = "account:read"
	CanvasRead     = "canvas:read"
	ImageRead      = "media:image:read"
	VideoRead      = "media:video:read"
	VoiceRead      = "voice:read"
	CanvasWrite    = "canvas:write"
	CanvasDelete   = "canvas:delete"
	CanvasDirector = "canvas:director"
	ImageCreate    = "media:image:create"
	VideoCreate    = "media:video:create"
	AudioTTS       = "media:audio:tts"
	AudioBGM       = "media:audio:bgm"
	VoiceEnroll    = "voice:enroll"
	VoiceDelete    = "voice:delete"
)

type Scope struct {
	ID            string `json:"id"`
	LabelZH       string `json:"label_zh"`
	LabelEN       string `json:"label_en"`
	DescriptionZH string `json:"description_zh"`
	DescriptionEN string `json:"description_en"`
	ReadOnly      bool   `json:"read_only"`
	Destructive   bool   `json:"destructive,omitempty"`
}

var catalogue = []Scope{
	{AccountRead, "账号摘要", "Account summary", "查看余额与可用能力", "View balances and available capabilities", true, false},
	{CanvasRead, "查看画布", "Read canvases", "查看创意画布列表与详情", "List and inspect creative canvases", true, false},
	{ImageRead, "查看图片任务", "Read image jobs", "查看生图任务与下载产物", "View image jobs and download results", true, false},
	{VideoRead, "查看视频任务", "Read video jobs", "查看视频任务与下载产物", "View video jobs and download results", true, false},
	{VoiceRead, "查看声纹", "Read voices", "查看自定义声纹列表与详情", "List and inspect custom voices", true, false},
	{CanvasWrite, "编辑画布", "Edit canvases", "创建和更新画布", "Create and update canvases", false, false},
	{CanvasDelete, "删除画布", "Delete canvases", "删除自己的画布", "Delete owned canvases", false, true},
	{CanvasDirector, "AI 导演", "AI Director", "调用 AI 导演生成分镜蓝图、优化提示词与画布创作建议（消耗永久余额）", "Run AI Director for storyboards, prompt optimization, and canvas coaching (permanent balance)", false, false},
	{ImageCreate, "生成图片", "Generate images", "提交付费生图任务", "Submit paid image jobs", false, false},
	{VideoCreate, "生成视频", "Generate video", "提交付费视频任务", "Submit paid video jobs", false, false},
	{AudioTTS, "语音合成", "Synthesize speech", "生成语音音频", "Generate speech audio", false, false},
	{AudioBGM, "生成配乐", "Generate BGM", "提交付费背景音乐生成任务", "Submit paid background music jobs", false, false},
	{VoiceEnroll, "注册声纹", "Enroll voices", "创建自定义声纹", "Create a custom voice", false, false},
	{VoiceDelete, "删除声纹", "Delete voices", "移除自定义声纹", "Remove a custom voice", false, true},
}

func Metadata(id string) (Scope, bool) {
	for _, s := range catalogue {
		if s.ID == id {
			return s, true
		}
	}
	return Scope{}, false
}
func SupportedScopes() []string {
	return append(Milestone1SupportedScopes(), CanvasWrite, CanvasDelete, CanvasDirector, ImageCreate, VideoCreate, AudioTTS, AudioBGM, VoiceEnroll, VoiceDelete)
}
func Milestone1SupportedScopes() []string {
	return []string{AccountRead, CanvasRead, ImageRead, VideoRead, VoiceRead}
}

// DefaultCreateScopes returns the balanced Device Flow default scope set:
// read-only access plus creative generation/editing, excluding destructive deletes.
func DefaultCreateScopes() []string {
	return append(Milestone1SupportedScopes(), CanvasWrite, CanvasDirector, ImageCreate, VideoCreate, AudioTTS, AudioBGM, VoiceEnroll)
}

// PresetScopes resolves a CLI permission preset name ("read", "create", "full").
func PresetScopes(preset string) ([]string, bool) {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "read":
		return Milestone1SupportedScopes(), true
	case "create":
		return DefaultCreateScopes(), true
	case "full":
		return SupportedScopes(), true
	default:
		return nil, false
	}
}
func Validate(ids []string) bool {
	if len(ids) == 0 || len(ids) > len(SupportedScopes()) {
		return false
	}
	for i, id := range ids {
		if !slices.Contains(SupportedScopes(), id) || slices.Contains(ids[:i], id) {
			return false
		}
	}
	return true
}
func Parse(raw string) ([]string, error) {
	ids := strings.Split(raw, " ")
	if !Validate(ids) {
		return nil, errors.New("invalid CLI scopes")
	}
	return ids, nil
}

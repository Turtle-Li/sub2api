package service

import "time"

const VideoBreakdownSchema = "video_breakdown.v1"

type VideoBreakdownSourceMeta struct {
	DurationMS int     `json:"duration_ms"`
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	FPS        float64 `json:"fps"`
	HasAudio   bool    `json:"has_audio"`
	SizeBytes  int64   `json:"size_bytes"`
}

type VideoBreakdownBlueprint struct {
	ReplaceableSlots    []string `json:"replaceable_slots"`
	FirstFramePrompt    string   `json:"first_frame_prompt"`
	VideoPrompt         string   `json:"video_prompt"`
	VideoRefRecommended bool     `json:"video_ref_recommended"`
}

type VideoBreakdownShot struct {
	ShotID         int                     `json:"shot_id"`
	StartMS        int                     `json:"start_ms"`
	EndMS          int                     `json:"end_ms"`
	DurationMS     int                     `json:"duration_ms"`
	SourceType     string                  `json:"source_type"`
	ShotSize       string                  `json:"shot_size"`
	CameraAngle    string                  `json:"camera_angle"`
	CameraMovement string                  `json:"camera_movement"`
	TransitionIn   string                  `json:"transition_in"`
	TransitionOut  string                  `json:"transition_out"`
	SubjectAction  string                  `json:"subject_action"`
	LightingColor  string                  `json:"lighting_color"`
	OnScreenText   string                  `json:"on_screen_text"`
	Narration      string                  `json:"narration"`
	SFXCue         string                  `json:"sfx_cue"`
	CloneBlueprint VideoBreakdownBlueprint `json:"clone_blueprint"`
}

type VideoBreakdown struct {
	SchemaVersion string                   `json:"schema_version"`
	SourceMeta    VideoBreakdownSourceMeta `json:"source_meta"`
	GlobalProfile map[string]any           `json:"global_profile"`
	Shots         []VideoBreakdownShot     `json:"shots"`
}

type VideoBreakdownTrace struct {
	ProviderID string `json:"provider_id"`
	Reason     string `json:"reason"`
}

type VideoBreakdownJob struct {
	JobID              string                   `json:"job_id"`
	UserID             int64                    `json:"user_id"`
	Title              string                   `json:"title,omitempty"`
	ThumbnailB64       string                   `json:"thumbnail_b64,omitempty"`
	ShotCount          int                      `json:"shot_count,omitempty"`
	Status             string                   `json:"status"`
	ProgressPct        int                      `json:"progress_pct"`
	RequestedModel     string                   `json:"requested_model"`
	ResolvedProviderID string                   `json:"resolved_provider_id"`
	FailoverTrace      []VideoBreakdownTrace    `json:"failover_trace"`
	SourceMeta         VideoBreakdownSourceMeta `json:"source_meta"`
	Breakdown          *VideoBreakdown          `json:"breakdown,omitempty"`
	ContactSheetB64    string                   `json:"contact_sheet_b64,omitempty"`
	VideoMD            string                   `json:"video_md,omitempty"`
	TimelineMD         string                   `json:"timeline_md,omitempty"`
	ShotMarkdowns      map[string]string        `json:"shot_markdowns,omitempty"`
	ErrorCode          string                   `json:"error_code,omitempty"`
	ErrorMessage       string                   `json:"error_message,omitempty"`
	Charged            bool                     `json:"charged,omitempty"`
	ChargedCredits     float64                  `json:"charged_credits,omitempty"`
	CreatedAt          time.Time                `json:"created_at"`
	UpdatedAt          time.Time                `json:"updated_at"`
}

func (j VideoBreakdownJob) summary() VideoBreakdownJob {
	j.Breakdown = nil
	j.ContactSheetB64 = ""
	j.VideoMD = ""
	j.TimelineMD = ""
	j.ShotMarkdowns = nil
	return j
}

type VideoBreakdownInput struct {
	File                                      []byte
	FilePath                                  string `json:"-"`
	FileSize                                  int64
	FileSHA256                                string
	extension                                 string
	release                                   func()
	Filename, Model, IdempotencyKey, Detector string
	Transcribe                                *bool
}

type VideoBreakdownQuoteRequest struct {
	DurationSeconds float64 `json:"duration_seconds"`
	Model           string  `json:"model"`
}

type VideoBreakdownModel struct {
	ID                     string   `json:"id"`
	Label                  string   `json:"label"`
	Driver                 string   `json:"driver"`
	AdapterTier            string   `json:"adapter_tier"`
	SupportsAudio          bool     `json:"supports_audio"`
	EstimatedCreditsPerMin float64  `json:"estimated_credits_per_min"`
	MaxDurationSeconds     int      `json:"max_duration_seconds"`
	Priority               int      `json:"priority"`
	Tags                   []string `json:"tags"`
	Notes                  string   `json:"notes,omitempty"`
	Available              bool     `json:"available"`
}

type VideoBreakdownError struct {
	Status        int
	Code, Message string
}

func (e *VideoBreakdownError) Error() string { return e.Message }

var (
	ErrBreakdownUnavailable         = &VideoBreakdownError{503, "breakdown_unavailable", "视频拆解暂不可用"}
	ErrBreakdownInput               = &VideoBreakdownError{400, "invalid_input", "请检查视频格式、模型和参数"}
	ErrBreakdownTooLarge            = &VideoBreakdownError{413, "file_too_large", "视频文件超出限制"}
	ErrBreakdownNotFound            = &VideoBreakdownError{404, "job_not_found", "拆解任务不存在或已过期"}
	ErrBreakdownInsufficientBalance = &VideoBreakdownError{402, "insufficient_balance", "余额不足，请先充值后再进行视频拆解"}
	errBreakdownQuota               = &VideoBreakdownError{429, "quota_exceeded", "视频拆解请求过于频繁，请稍后再试"}
	errBreakdownBusy                = &VideoBreakdownError{429, "queue_full", "拆解队列已满，请稍后重试"}
	errBreakdownConflict            = &VideoBreakdownError{409, "idempotency_conflict", "幂等键已用于其他请求"}
	errBreakdownPending             = &VideoBreakdownError{409, "job_not_completed", "请等待视频拆解成功后再操作"}
)

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

type MediaToolsError struct {
	Status        int
	Code, Message string
}

func (e *MediaToolsError) Error() string { return e.Message }

var (
	ErrMediaToolsDisabled      = &MediaToolsError{503, "media_tools_disabled", "免费工具暂未开启"}
	ErrMediaToolsUnavailable   = &MediaToolsError{503, "media_tools_unavailable", "免费工具暂时不可用，请稍后再试"}
	ErrMediaToolsBusy          = &MediaToolsError{429, "media_tools_busy", "当前免费工具排队人数较多，请稍后再试"}
	ErrMediaToolsRateLimited   = &MediaToolsError{429, "media_tools_rate_limited", "操作过于频繁，请稍后再试"}
	ErrMediaToolsQuotaExceeded = &MediaToolsError{429, "media_tools_quota_exceeded", "今日免费次数已用完，请明天再试"}
	ErrMediaToolsFileTooLarge  = &MediaToolsError{413, "media_tools_file_too_large", "文件大小超过免费工具上限"}
	ErrMediaToolsInvalidInput  = &MediaToolsError{400, "media_tools_invalid_input", "请检查文件格式和请求参数"}
)

// MediaToolsService deliberately has no wallet, billing or paid dispatch dependency.
type MediaToolsService struct {
	upscaler       mediaToolsUpscaler
	upscaleEnabled bool
	cfg            config.MediaToolsConfig
	ready          bool
	cache          MediaToolsQuotaCache
	client         *http.Client
	slots, running chan struct{}
	now            func() time.Time
	mu             sync.Mutex
	counts         map[string]mediaCounter
	nextSweep      time.Time
}

func NewMediaToolsService(cfg *config.Config, cache MediaToolsQuotaCache) *MediaToolsService {
	c := cfg.MediaTools
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.APIKey = strings.TrimSpace(c.APIKey)
	s := &MediaToolsService{cfg: c, cache: cache, now: time.Now, counts: make(map[string]mediaCounter), upscaler: SharedImageUpscaleService(cfg), upscaleEnabled: cfg.ImageUpscale.Enabled}
	if c.MaxConcurrent > 0 && c.MaxQueue >= 0 && c.MaxConcurrent <= math.MaxInt-c.MaxQueue {
		s.slots = make(chan struct{}, c.MaxConcurrent+c.MaxQueue)
		s.running = make(chan struct{}, c.MaxConcurrent)
	}
	if !c.Enabled {
		return s
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return s
	}
	if c.RequestTimeoutSeconds <= 0 || int64(c.RequestTimeoutSeconds) > math.MaxInt64/int64(time.Second) ||
		c.MaxConcurrent <= 0 || c.MaxQueue < 0 || c.MaxConcurrent > math.MaxInt-c.MaxQueue ||
		c.MaxImageBytes <= 0 || c.MaxAudioBytes <= 0 || c.PerMinuteLimit <= 0 ||
		c.ImageDailyLimit < 0 || c.STTDailyLimit < 0 {
		return s
	}
	if path := strings.TrimSpace(c.APIKeyFile); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return s
		}
		s.cfg.APIKey = strings.TrimSpace(string(raw))
		if s.cfg.APIKey == "" {
			return s
		}
	}
	s.client = &http.Client{
		Timeout:       time.Duration(c.RequestTimeoutSeconds) * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	s.ready = true
	return s
}

type MediaToolsInput struct {
	Scale             int
	Tool              string
	Image, Mask, File []byte
	Weight            float64
	Engine, Language  string
	WordTimestamps    bool
}

type MediaToolsWord struct {
	Start       float64  `json:"start"`
	End         float64  `json:"end"`
	Word        string   `json:"word"`
	Probability *float64 `json:"probability,omitempty"`
}
type MediaToolsSegment struct {
	ID    int              `json:"id"`
	Start float64          `json:"start"`
	End   float64          `json:"end"`
	Text  string           `json:"text"`
	Words []MediaToolsWord `json:"words,omitempty"`
}
type MediaToolsTranscript struct {
	Model    string              `json:"model"`
	Language string              `json:"language"`
	Duration float64             `json:"duration_s"`
	InferMS  float64             `json:"infer_ms"`
	RTF      float64             `json:"rtf"`
	Text     string              `json:"text"`
	Segments []MediaToolsSegment `json:"segments"`
	SRT      string              `json:"srt"`
}
type MediaToolsResult struct {
	PNG                               []byte
	Model, InferMS, OutputSize, Faces string
	Transcript                        MediaToolsTranscript
	Quota                             MediaToolsAllowance
}

var mediaLanguage = regexp.MustCompile(`^([a-zA-Z]{2,3}|[a-zA-Z]{2}-[a-zA-Z]{2})$`)
var mediaModel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9 ._/\-()]{0,79}$`)
var mediaSize = regexp.MustCompile(`^[0-9]{1,12}([xX×][0-9]{1,6})?$`)
var mediaNumber = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,6})?$`)

func mediaExtension(b []byte, audio bool) string {
	if !audio {
		switch http.DetectContentType(b) {
		case "image/png":
			return "png"
		case "image/jpeg":
			return "jpg"
		case "image/webp":
			return "webp"
		}
		return ""
	}
	if len(b) < 4 {
		return ""
	}
	switch {
	case bytes.HasPrefix(b, []byte("ID3")) || (b[0] == 0xff && b[1]&0xe6 == 0xe2):
		return "mp3"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE":
		return "wav"
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		switch string(b[8:12]) {
		case "qt  ":
			return "mov"
		case "3gp4", "3gp5", "3gp6":
			return "3gp"
		case "M4A ", "M4B ", "M4P ", "mp4a":
			return "m4a"
		case "isom", "iso2", "iso5", "iso6", "mp41", "mp42", "avc1", "M4V ", "dash":
			return "mp4"
		}
	case string(b[:4]) == "OggS":
		return "ogg"
	case string(b[:4]) == "fLaC":
		return "flac"
	case http.DetectContentType(b) == "video/webm":
		return "webm"
	}
	return ""
}

func (s *MediaToolsService) validate(in MediaToolsInput) error {
	if int64(len(in.Image)) > s.cfg.MaxImageBytes || int64(len(in.Mask)) > s.cfg.MaxImageBytes || int64(len(in.File)) > s.cfg.MaxAudioBytes {
		return ErrMediaToolsFileTooLarge
	}
	switch in.Tool {
	case "upscale":
		if in.Scale != 2 && in.Scale != 4 {
			return ErrMediaToolsInvalidInput
		}
		if _, _, _, err := validateUpscaleSource(in.Image); err != nil {
			if upscaleFailureCode(err) == "SOURCE_LIMIT_EXCEEDED" {
				return ErrMediaToolsUpscaleSize
			}
			return ErrMediaToolsInvalidInput
		}
	case "transcribe":
		if mediaExtension(in.File, true) == "" || (in.Engine != "whisper" && in.Engine != "sensevoice") ||
			(in.Language != "auto" && !mediaLanguage.MatchString(in.Language)) {
			return ErrMediaToolsInvalidInput
		}
		return nil
	case "face-restore":
		if math.IsNaN(in.Weight) || in.Weight < 0 || in.Weight > 1 {
			return ErrMediaToolsInvalidInput
		}
	case "inpaint":
		if mediaExtension(in.Mask, false) == "" {
			return ErrMediaToolsInvalidInput
		}
	case "remove-bg":
	default:
		return ErrMediaToolsInvalidInput
	}
	if mediaExtension(in.Image, false) == "" {
		return ErrMediaToolsInvalidInput
	}
	return nil
}

func (s *MediaToolsService) Availability() error {
	if !s.cfg.Enabled {
		return ErrMediaToolsDisabled
	}
	if !s.ready {
		return ErrMediaToolsUnavailable
	}
	return nil
}

func (s *MediaToolsService) ToolAvailability(tool string) error {
	if tool != "upscale" {
		return s.Availability()
	}
	if !s.upscaleEnabled {
		return ErrMediaToolsDisabled
	}
	if s.upscaler == nil || !s.upscaler.Active() || s.slots == nil || s.cfg.MaxImageBytes <= 0 || s.cfg.PerMinuteLimit <= 0 || s.cfg.UpscaleDailyLimit < 0 {
		return ErrMediaToolsUnavailable
	}
	return nil
}

func (s *MediaToolsService) Run(ctx context.Context, userID int64, in MediaToolsInput) (*MediaToolsResult, error) {
	if err := s.ToolAvailability(in.Tool); err != nil {
		return nil, err
	}
	if userID <= 0 {
		return nil, ErrMediaToolsInvalidInput
	}
	if err := s.validate(in); err != nil {
		return nil, err
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return nil, ErrMediaToolsBusy
	}
	select {
	case s.running <- struct{}{}:
		defer func() { <-s.running }()
	case <-ctx.Done():
		return nil, ErrMediaToolsUnavailable
	}
	if ctx.Err() != nil {
		return nil, ErrMediaToolsUnavailable
	}
	key, allowance, err := s.reserveTool(ctx, userID, in.Tool)
	if err != nil {
		return nil, err
	}
	var result *MediaToolsResult
	if in.Tool == "upscale" {
		result, err = s.upscale(ctx, in)
	} else {
		result, err = s.forward(ctx, in)
	}
	if err != nil {
		if err != ErrMediaToolsInvalidInput && err != ErrMediaToolsFileTooLarge {
			if refundErr := s.refund(ctx, key); refundErr != nil {
				slog.Error("media tools quota refund failed")
				return nil, ErrMediaToolsUnavailable
			}
		}
		return nil, err
	}
	allowance.MaxBytes = s.cfg.MaxImageBytes
	if in.Tool == "transcribe" {
		allowance.MaxBytes = s.cfg.MaxAudioBytes
	}
	result.Quota = allowance
	return result, nil
}

func (s *MediaToolsService) forward(ctx context.Context, in MediaToolsInput) (*MediaToolsResult, error) {
	var buf bytes.Buffer
	buf.Grow(len(in.Image) + len(in.Mask) + len(in.File) + 2048)
	w := multipart.NewWriter(&buf)
	// Rebuild the multipart envelope: no client filenames, headers or extra fields.
	add := func(name string, b []byte) error {
		part, err := w.CreateFormFile(name, name+"."+mediaExtension(b, name == "file"))
		if err != nil {
			return err
		}
		_, err = part.Write(b)
		return err
	}
	if in.Tool == "transcribe" {
		if add("file", in.File) != nil || w.WriteField("engine", in.Engine) != nil ||
			w.WriteField("language", in.Language) != nil || w.WriteField("word_timestamps", strconv.FormatBool(in.WordTimestamps)) != nil {
			return nil, ErrMediaToolsUnavailable
		}
	} else {
		if add("image", in.Image) != nil || (in.Tool == "inpaint" && add("mask", in.Mask) != nil) ||
			(in.Tool == "face-restore" && w.WriteField("weight", strconv.FormatFloat(in.Weight, 'f', -1, 64)) != nil) {
			return nil, ErrMediaToolsUnavailable
		}
	}
	if w.Close() != nil {
		return nil, ErrMediaToolsUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.BaseURL+"/api/"+in.Tool, &buf)
	if err != nil {
		return nil, ErrMediaToolsUnavailable
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	if s.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, ErrMediaToolsUnavailable
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case 400, 415, 422:
		return nil, ErrMediaToolsInvalidInput
	case 413:
		return nil, ErrMediaToolsFileTooLarge
	case 429:
		return nil, ErrMediaToolsBusy
	default:
		return nil, ErrMediaToolsUnavailable
	}
	limit := int64(64 << 20)
	if in.Tool == "transcribe" {
		limit = 8 << 20
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, ErrMediaToolsUnavailable
	}
	result := &MediaToolsResult{}
	if in.Tool == "transcribe" {
		t := &result.Transcript
		if json.Unmarshal(raw, t) != nil || !s.safeModel(t.Model) ||
			(t.Language != "" && t.Language != "auto" && !mediaLanguage.MatchString(t.Language)) ||
			s.privateResult(t.Text) || s.privateResult(t.SRT) {
			return nil, ErrMediaToolsUnavailable
		}
		for _, segment := range t.Segments {
			if s.privateResult(segment.Text) {
				return nil, ErrMediaToolsUnavailable
			}
			for _, word := range segment.Words {
				if s.privateResult(word.Word) {
					return nil, ErrMediaToolsUnavailable
				}
			}
		}
		if t.Segments == nil {
			t.Segments = []MediaToolsSegment{}
		}
		return result, nil
	}
	if mediaExtension(raw, false) != "png" {
		return nil, ErrMediaToolsUnavailable
	}
	header := func(name string, pattern *regexp.Regexp) string {
		for _, prefix := range []string{"X-", "X-Media-Tools-"} {
			v := res.Header.Get(prefix + name)
			if pattern.MatchString(v) && (s.cfg.APIKey == "" || !strings.Contains(v, s.cfg.APIKey)) {
				return v
			}
		}
		return ""
	}
	result.PNG = raw
	result.Model = header("Model", mediaModel)
	if !s.safeModel(result.Model) {
		result.Model = ""
	}
	result.InferMS = header("Infer-Ms", mediaNumber)
	result.OutputSize = header("Output-Size", mediaSize)
	result.Faces = header("Faces", mediaNumber)
	return result, nil
}

func (s *MediaToolsService) privateResult(text string) bool {
	return (s.cfg.BaseURL != "" && strings.Contains(text, s.cfg.BaseURL)) || (s.cfg.APIKey != "" && strings.Contains(text, s.cfg.APIKey)) || strings.Contains(text, "Traceback (most recent call last)")
}

func (s *MediaToolsService) safeModel(name string) bool {
	return mediaModel.MatchString(name) && !strings.Contains(name, "://") && !strings.Contains(name, "..") &&
		!mediaIPv4.MatchString(name) && !s.privateResult(name)
}

var mediaIPv4 = regexp.MustCompile(`([0-9]{1,3}\.){3}[0-9]{1,3}`)

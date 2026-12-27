package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	audioStudioJSONBodyLimit = 64 << 10 // 64 KiB
	audioStudioUploadMaxForm = service.AudioStudioMaxUploadBytes + (1 << 20)
)

// AudioStudioTTSDispatch executes a standard OpenAI-compatible /v1/audio/speech payload
// on behalf of an already-authorized session API key and writes the raw audio bytes (or
// gateway error JSON) to the response recorder.
type AudioStudioTTSDispatch func(parent *gin.Context, key *service.APIKey, body []byte) (status int, contentType string, respBody []byte)

// AudioStudioWalletTTSResolver resolves wallet-backed TTS models using the live AudioCharQuote pipeline.
type AudioStudioWalletTTSResolver func(ctx context.Context, user *service.User) ([]service.AudioStudioModel, error)

type AudioStudioHandler struct {
	audioService   *service.AudioStudioService
	canvasStore    service.CreativeCanvasStore
	plazaService   *service.ModelPlazaService
	apiKeyService  *service.APIKeyService
	subscriptions  *service.SubscriptionService
	customVoices   *service.CustomVoiceService
	settingService *service.SettingService
	cfg            *config.Config

	mu                sync.RWMutex
	ttsDispatcher     AudioStudioTTSDispatch
	walletTTSResolver AudioStudioWalletTTSResolver
	keyLocks          sync.Map
}

func NewAudioStudioHandler(
	audioService *service.AudioStudioService,
	canvasStore service.CreativeCanvasStore,
	plazaService *service.ModelPlazaService,
	apiKeyService *service.APIKeyService,
	subscriptions *service.SubscriptionService,
	customVoices *service.CustomVoiceService,
	settingService *service.SettingService,
	cfg *config.Config,
) *AudioStudioHandler {
	if audioService != nil && settingService != nil {
		audioService.SetSettingService(settingService)
	}
	return &AudioStudioHandler{
		audioService:   audioService,
		canvasStore:    canvasStore,
		plazaService:   plazaService,
		apiKeyService:  apiKeyService,
		subscriptions:  subscriptions,
		customVoices:   customVoices,
		settingService: settingService,
		cfg:            cfg,
	}
}

func (h *AudioStudioHandler) SetTTSDispatcher(fn AudioStudioTTSDispatch) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.ttsDispatcher = fn
	h.mu.Unlock()
}

func (h *AudioStudioHandler) getTTSDispatcher() AudioStudioTTSDispatch {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.ttsDispatcher
}

func (h *AudioStudioHandler) SetWalletTTSResolver(fn AudioStudioWalletTTSResolver) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.walletTTSResolver = fn
	h.mu.Unlock()
}

// OpenAssetContentForUser opens a completed CanvasAudioAsset owned by userID for internal
// server-side promotion into persistent Digital Assets.
func (h *AudioStudioHandler) OpenAssetContentForUser(ctx context.Context, userID int64, assetID string) (*service.CanvasAudioAsset, io.ReadCloser, int64, string, error) {
	if h == nil || h.audioService == nil {
		return nil, nil, 0, "", service.ErrAudioStorageUnavailable
	}
	return h.audioService.OpenAssetContent(ctx, userID, assetID)
}

func (h *AudioStudioHandler) getWalletTTSResolver() AudioStudioWalletTTSResolver {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.walletTTSResolver
}

func (h *AudioStudioHandler) requireUser(c *gin.Context) int64 {
	c.Header("Cache-Control", "private, no-store")
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "请先登录")
		return 0
	}
	if h == nil || h.cfg == nil || !h.cfg.Gateway.CreativeCanvasEnabled {
		response.NotFound(c, "音频工作台暂未开启")
		return 0
	}
	return subject.UserID
}

func audioStudioErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrInsufficientBalance):
		response.ErrorWithDetails(c, http.StatusPaymentRequired, "永久余额不足", "INSUFFICIENT_BALANCE", nil)
	case errors.Is(err, service.ErrBGMIdempotencyConflict), errors.Is(err, service.ErrBGMPending):
		response.ErrorFrom(c, err)
	case errors.Is(err, service.ErrAudioAssetNotFound):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrAudioAssetInvalid), errors.Is(err, service.ErrAudioAssetUnsupportedMedia):
		response.BadRequest(c, err.Error())
	case errors.Is(err, service.ErrAudioAssetTooLarge):
		response.Error(c, http.StatusRequestEntityTooLarge, err.Error())
	case errors.Is(err, service.ErrBGMProviderNotConfigured):
		response.Error(c, http.StatusNotImplemented, err.Error())
	case errors.Is(err, service.ErrAudioStorageUnavailable):
		response.Error(c, http.StatusServiceUnavailable, err.Error())
	default:
		response.Error(c, http.StatusInternalServerError, "音频处理失败，请稍后重试")
	}
}

// Catalog handles GET /api/v1/audio-studio/catalog.
// It lists the user's available TTS models with effective pricing, curated system voices,
// the user's own enrolled custom voices, built-in BGM presets, and reserved AI BGM models.
func (h *AudioStudioHandler) Catalog(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	ctx := c.Request.Context()
	models, balance, err := h.discoverUserTTSModels(ctx, userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if walletResolver := h.getWalletTTSResolver(); walletResolver != nil {
		var user *service.User
		if p := middleware.GetCLIPrincipal(c); p != nil && p.User != nil {
			user = p.User
		} else if h.apiKeyService != nil {
			user, _ = h.apiKeyService.PlaygroundUser(ctx, userID)
		}
		if user != nil {
			if balance == 0 && user.Balance > 0 {
				balance = user.Balance
			}
			if walletModels, wErr := walletResolver(ctx, user); wErr == nil && len(walletModels) > 0 {
				models = mergeWalletTTSModels(models, walletModels)
			}
		}
	}

	customVoiceOpts := make([]service.AudioStudioVoiceOption, 0)
	if h.customVoices != nil {
		voices, listErr := h.customVoices.ListForUser(ctx, userID, service.CustomVoiceListFilter{Limit: 100})
		if listErr == nil {
			for _, v := range voices {
				if v == nil || strings.TrimSpace(v.PublicID) == "" {
					continue
				}
				name := strings.TrimSpace(v.PreferredName)
				if name == "" {
					name = v.PublicID
				}
				scope := strings.TrimSpace(v.OwnerScope)
				if scope == "" {
					if v.TeamID != nil && *v.TeamID > 0 {
						scope = "team"
					} else {
						scope = "personal"
					}
				}
				tag := "个人声纹"
				switch scope {
				case "team":
					tag = "团队自有"
				case "team_shared":
					tag = "团队成员共享"
				}
				customVoiceOpts = append(customVoiceOpts, service.AudioStudioVoiceOption{
					ID:          v.PublicID,
					Name:        name,
					Description: strings.TrimSpace(v.Description),
					Language:    strings.TrimSpace(v.Language),
					Source:      "custom",
					OwnerScope:  scope,
					Provider:    strings.TrimSpace(v.Provider),
					TargetModel: strings.TrimSpace(v.TargetModel),
					Tags:        []string{tag},
				})
			}
		}
	}

	bgmModels := h.audioService.BGMModelsForUser(ctx, userID)
	bgmEnabled := len(bgmModels) > 0

	presetTracks := make([]service.AudioStudioPresetTrack, 0, len(canvasrender.BuiltinPresetBGMs))
	for _, p := range canvasrender.BuiltinPresetBGMs {
		presetTracks = append(presetTracks, service.AudioStudioPresetTrack{
			ID:         p.ID,
			Title:      p.Title,
			Mood:       p.Mood,
			DurationMS: p.DurationMS,
			PreviewURL: "/api/v1/audio-studio/presets/" + p.ID + "/content",
		})
	}

	response.Success(c, service.AudioStudioCatalog{
		TTSEnabled:       len(models) > 0 && h.getTTSDispatcher() != nil,
		BGMEnabled:       bgmEnabled,
		VocalSongEnabled: bgmEnabled,
		Models:           models,
		SystemVoices:     service.AudioStudioSystemVoices(),
		CustomVoices:     customVoiceOpts,
		PresetBGMTracks:  presetTracks,
		BGMModels:        bgmModels,
		BGMPresetTags:    h.audioService.BGMPresetTags(ctx),
		UserBalance:      balance,
		MaxTextRunes:     service.AudioStudioMaxTTSTextRunes,
		MaxUploadBytes:   service.AudioStudioMaxUploadBytes,
	})
}

// PresetBGMContent handles GET /api/v1/audio-studio/presets/:preset_id/content with Range support.
func (h *AudioStudioHandler) PresetBGMContent(c *gin.Context) {
	if h.requireUser(c) == 0 {
		return
	}
	presetDir := ""
	if h.cfg != nil {
		presetDir = h.cfg.Gateway.CanvasExport.PresetBGMDir
	}
	data, mime, info, ok := canvasrender.LoadPresetBGMBytes(presetDir, strings.TrimSpace(c.Param("preset_id")))
	if !ok {
		response.NotFound(c, "内置情绪曲目不存在")
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Type", mime)
	http.ServeContent(c.Writer, c.Request, info.ID, time.Time{}, bytes.NewReader(data))
}

type audioStudioTTSRequest struct {
	Model        string   `json:"model"`
	Text         string   `json:"text"`
	Voice        string   `json:"voice,omitempty"`
	Speed        *float64 `json:"speed,omitempty"`
	Format       string   `json:"format,omitempty"`
	GroupID      int64    `json:"group_id,omitempty"`
	BoardID      string   `json:"board_id,omitempty"`
	NodeID       string   `json:"node_id,omitempty"`
	Title        string   `json:"title,omitempty"`
	LanguageType string   `json:"language_type,omitempty"`
	Instructions string   `json:"instructions,omitempty"`
	RequestID    string   `json:"request_id,omitempty"`
}

// GenerateTTS handles POST /api/v1/audio-studio/tts.
// Zero-key JWT endpoint that transparently delegates to the platform's unified multi-platform
// TTS gateway pipeline (billing, moderation, custom voice isolation, upstream failover) and
// stores the resulting audio as a private CanvasAudioAsset.
func (h *AudioStudioHandler) GenerateTTS(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.audioService == nil {
		audioStudioErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	dispatcher := h.getTTSDispatcher()
	if dispatcher == nil {
		response.Error(c, http.StatusServiceUnavailable, "语音合成服务暂不可用")
		return
	}

	var req audioStudioTTSRequest
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, audioStudioJSONBodyLimit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		response.BadRequest(c, "语音合成参数格式无效")
		return
	}

	req.Model = strings.TrimSpace(req.Model)
	req.Text = strings.TrimSpace(req.Text)
	req.Voice = strings.TrimSpace(req.Voice)
	req.Format = strings.ToLower(strings.TrimSpace(req.Format))
	req.BoardID = strings.TrimSpace(req.BoardID)
	req.NodeID = strings.TrimSpace(req.NodeID)
	req.RequestID = strings.TrimSpace(req.RequestID)
	if req.Model == "" || !service.IsAudioStudioTTSModel(req.Model) {
		response.BadRequest(c, "请选择有效的语音合成（TTS）模型")
		return
	}
	if req.Text == "" {
		response.BadRequest(c, "旁白文本不能为空")
		return
	}
	if !utf8.ValidString(req.Text) || utf8.RuneCountInString(req.Text) > service.AudioStudioMaxTTSTextRunes {
		response.BadRequest(c, fmt.Sprintf("单段旁白最多支持 %d 字", service.AudioStudioMaxTTSTextRunes))
		return
	}
	if req.Speed != nil && (*req.Speed < 0.25 || *req.Speed > 4.0) {
		response.BadRequest(c, "语速须在 0.25 至 4.0 之间")
		return
	}
	if req.Format != "" && req.Format != "mp3" && req.Format != "wav" && req.Format != "opus" && req.Format != "aac" && req.Format != "flac" {
		response.BadRequest(c, "不支持的输出音频格式")
		return
	}
	if req.Format == "" {
		req.Format = "mp3"
	}
	if req.BoardID != "" {
		if !service.CanvasID(req.BoardID) {
			response.BadRequest(c, "无效的画布 ID")
			return
		}
		if h.canvasStore != nil {
			if _, err := h.canvasStore.Get(c.Request.Context(), userID, req.BoardID); err != nil {
				canvasErr(c, err)
				return
			}
		}
	}
	if req.NodeID != "" && !service.CanvasID(req.NodeID) {
		response.BadRequest(c, "无效的节点 ID")
		return
	}
	if len(req.RequestID) > 128 {
		response.BadRequest(c, "请求幂等键过长")
		return
	}

	ctx := c.Request.Context()
	// Strict idempotency: never double-bill when the same billing request_id retries.
	if req.RequestID != "" {
		if existing, err := h.audioService.FindByBillingRequestID(ctx, userID, req.RequestID); err == nil && existing != nil {
			response.Success(c, existing)
			return
		}
	}

	// Enforce custom voice ownership early before selecting group or calling upstream.
	voiceDisplayName := req.Voice
	if req.Voice != "" && h.customVoices != nil {
		resolved, voiceErr := h.customVoices.ResolveVoiceForUserTTS(ctx, userID, req.Voice)
		if voiceErr != nil {
			response.InternalError(c, "校验自定义音色失败")
			return
		}
		if resolved.ForeignOwned {
			response.NotFound(c, "自定义音色不存在或无权使用")
			return
		}
		if resolved.Matched && resolved.Voice != nil && strings.TrimSpace(resolved.Voice.PreferredName) != "" {
			voiceDisplayName = resolved.Voice.PreferredName
		}
	}

	// Resolve target group & transparent session API key.
	groupID, err := h.resolveTargetTTSGroup(ctx, userID, req.GroupID, req.Model)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	sessionKey, err := h.ensureAudioStudioSessionKey(ctx, userID, groupID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	// Build standard OpenAI /v1/audio/speech payload for unified gateway dispatch.
	speechPayload := map[string]any{
		"model":           req.Model,
		"input":           req.Text,
		"response_format": req.Format,
	}
	if req.Voice != "" {
		speechPayload["voice"] = req.Voice
	}
	if req.Speed != nil {
		speechPayload["speed"] = *req.Speed
	}
	if strings.TrimSpace(req.LanguageType) != "" {
		speechPayload["language_type"] = strings.TrimSpace(req.LanguageType)
	}
	if strings.TrimSpace(req.Instructions) != "" {
		speechPayload["instructions"] = strings.TrimSpace(req.Instructions)
	}
	bodyBytes, err := json.Marshal(speechPayload)
	if err != nil {
		response.InternalError(c, "构造语音请求失败")
		return
	}

	status, contentType, respBody := dispatcher(c, sessionKey, bodyBytes)
	if status < 200 || status >= 300 {
		msg := extractGatewayErrorMessage(respBody)
		if msg == "" {
			msg = "语音合成失败，请检查余额或模型渠道状态"
		}
		if status < 400 || status >= 600 {
			status = http.StatusBadGateway
		}
		response.Error(c, status, msg)
		return
	}
	if len(respBody) == 0 {
		response.Error(c, http.StatusBadGateway, "上游未返回有效音频数据")
		return
	}

	var boardPtr *string
	if req.BoardID != "" {
		b := req.BoardID
		boardPtr = &b
	}
	var reqIDPtr *string
	if req.RequestID != "" {
		r := req.RequestID
		reqIDPtr = &r
	}
	speedVal := 1.0
	if req.Speed != nil {
		speedVal = *req.Speed
	}
	meta := &service.CanvasAudioMetadata{
		Model:        req.Model,
		VoiceID:      req.Voice,
		VoiceName:    voiceDisplayName,
		Speed:        speedVal,
		Text:         req.Text,
		NodeID:       req.NodeID,
		BillableChar: service.EstimateAudioStudioTTSBillableChars(req.Model, req.Text),
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		runes := []rune(req.Text)
		if len(runes) > 24 {
			title = string(runes[:24]) + "…"
		} else {
			title = req.Text
		}
	}

	asset, err := h.audioService.SaveCompletedAudio(
		ctx,
		userID,
		boardPtr,
		service.CanvasAudioKindTTS,
		service.CanvasAudioSourceTTSGenerated,
		title,
		respBody,
		contentType,
		req.Model,
		req.Voice,
		reqIDPtr,
		meta,
	)
	if err != nil {
		audioStudioErr(c, err)
		return
	}
	response.Success(c, asset)
}

// Upload handles POST /api/v1/audio-studio/upload (multipart/form-data).
// Accepts user-uploaded MP3 / WAV / M4A / OGG / FLAC files up to 20 MiB for BGM/SFX/voiceover use.
func (h *AudioStudioHandler) Upload(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.audioService == nil {
		audioStudioErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, audioStudioUploadMaxForm)
	if err := c.Request.ParseMultipartForm(8 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			response.Error(c, http.StatusRequestEntityTooLarge, "上传音频不能超过 20MB")
			return
		}
		response.BadRequest(c, "请使用 multipart/form-data 上传音频文件")
		return
	}

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		response.BadRequest(c, "缺少音频文件字段 file")
		return
	}
	defer func() { _ = file.Close() }()

	limited := io.LimitReader(file, service.AudioStudioMaxUploadBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		response.BadRequest(c, "读取上传音频失败")
		return
	}
	if int64(len(data)) > service.AudioStudioMaxUploadBytes {
		response.Error(c, http.StatusRequestEntityTooLarge, "上传音频不能超过 20MB")
		return
	}
	if len(data) == 0 {
		response.BadRequest(c, "上传的音频文件为空")
		return
	}

	kind := strings.ToLower(strings.TrimSpace(c.PostForm("kind")))
	if kind == "" {
		kind = service.CanvasAudioKindBGM
	}
	if kind == "voiceover" {
		kind = service.CanvasAudioKindTTS
	}
	if kind != service.CanvasAudioKindTTS && kind != service.CanvasAudioKindBGM && kind != service.CanvasAudioKindSFX && kind != service.CanvasAudioKindUpload {
		response.BadRequest(c, "音频类型仅支持 tts、bgm、sfx 或 upload")
		return
	}
	boardID := strings.TrimSpace(c.PostForm("board_id"))
	var boardPtr *string
	if boardID != "" {
		if !service.CanvasID(boardID) {
			response.BadRequest(c, "无效的画布 ID")
			return
		}
		if h.canvasStore != nil {
			if _, err := h.canvasStore.Get(c.Request.Context(), userID, boardID); err != nil {
				canvasErr(c, err)
				return
			}
		}
		b := boardID
		boardPtr = &b
	}
	title := strings.TrimSpace(c.PostForm("title"))
	if title == "" && header != nil {
		title = strings.TrimSpace(header.Filename)
	}
	declaredMime := ""
	if header != nil {
		declaredMime = header.Header.Get("Content-Type")
	}
	mood := strings.TrimSpace(c.PostForm("mood"))
	var meta *service.CanvasAudioMetadata
	if mood != "" {
		meta = &service.CanvasAudioMetadata{Mood: mood}
	}

	asset, err := h.audioService.SaveCompletedAudio(
		c.Request.Context(),
		userID,
		boardPtr,
		kind,
		service.CanvasAudioSourceUserUpload,
		title,
		data,
		declaredMime,
		"",
		"",
		nil,
		meta,
	)
	if err != nil {
		audioStudioErr(c, err)
		return
	}
	response.Success(c, asset)
}

type audioStudioBGMRequest struct {
	Model        string `json:"model,omitempty"`
	PresetTag    string `json:"preset_tag,omitempty"`
	Prompt       string `json:"prompt,omitempty"`
	Mode         string `json:"mode,omitempty"`
	DurationSec  int    `json:"duration_sec,omitempty"`
	Instrumental *bool  `json:"instrumental,omitempty"`
	Lyrics       string `json:"lyrics,omitempty"`
	VocalGender  string `json:"vocal_gender,omitempty"`
	Mood         string `json:"mood,omitempty"`
	BoardID      string `json:"board_id,omitempty"`
	Title        string `json:"title,omitempty"`
	RequestID    string `json:"request_id,omitempty"`
}

func (h *AudioStudioHandler) parseBGMRequest(c *gin.Context, userID int64) (audioStudioBGMRequest, *string, bool) {
	var req audioStudioBGMRequest
	if h.audioService == nil {
		audioStudioErr(c, service.ErrAudioStorageUnavailable)
		return req, nil, false
	}
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, audioStudioJSONBodyLimit))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		response.BadRequest(c, "BGM 生成参数无效")
		return req, nil, false
	}
	gender, err := service.NormalizeBGMVocalGender(req.VocalGender)
	if err != nil {
		response.BadRequest(c, "vocal_gender 仅支持 m 或 f")
		return req, nil, false
	}
	req.VocalGender = gender
	board := strings.TrimSpace(req.BoardID)
	if board == "" {
		return req, nil, true
	}
	if !service.CanvasID(board) {
		response.BadRequest(c, "无效的画布 ID")
		return req, nil, false
	}
	if h.canvasStore == nil {
		response.Error(c, http.StatusServiceUnavailable, "无法验证画布归属")
		return req, nil, false
	}
	if _, err := h.canvasStore.Get(c.Request.Context(), userID, board); err != nil {
		canvasErr(c, err)
		return req, nil, false
	}
	return req, &board, true
}

func (r audioStudioBGMRequest) generationRequest() service.BGMGenerationRequest {
	inst := r.Instrumental == nil || *r.Instrumental
	return service.BGMGenerationRequest{Model: r.Model, PresetTag: r.PresetTag, Prompt: r.Prompt, Mode: r.Mode, DurationSec: r.DurationSec, Instrumental: inst, Lyrics: r.Lyrics, VocalGender: r.VocalGender, Mood: r.Mood, RequestID: r.RequestID}
}

func (h *AudioStudioHandler) QuoteBGM(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	req, _, ok := h.parseBGMRequest(c, userID)
	if !ok {
		return
	}
	q, err := h.audioService.QuoteBGM(c.Request.Context(), userID, req.generationRequest())
	if err != nil {
		audioStudioErr(c, err)
		return
	}
	response.Success(c, q)
}

func (h *AudioStudioHandler) SubmitBGM(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	req, board, ok := h.parseBGMRequest(c, userID)
	if !ok {
		return
	}
	a, err := h.audioService.SubmitBGM(c.Request.Context(), userID, board, req.Title, req.generationRequest())
	if err != nil {
		audioStudioErr(c, err)
		return
	}
	response.Success(c, a)
}

// ListAssets handles GET /api/v1/audio-studio/assets.
func (h *AudioStudioHandler) ListAssets(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.audioService == nil {
		audioStudioErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	limit, _ := strconv.Atoi(strings.TrimSpace(c.Query("limit")))
	offset, _ := strconv.Atoi(strings.TrimSpace(c.Query("offset")))
	items, err := h.audioService.ListAssetsForUser(c.Request.Context(), userID, service.CanvasAudioAssetFilter{
		BoardID: strings.TrimSpace(c.Query("board_id")),
		Kind:    strings.TrimSpace(c.Query("kind")),
		Limit:   limit,
		Offset:  offset,
	})
	if err != nil {
		audioStudioErr(c, err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

// GetAsset handles GET /api/v1/audio-studio/assets/:id.
func (h *AudioStudioHandler) GetAsset(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.audioService == nil {
		audioStudioErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	asset, err := h.audioService.GetAssetForUser(c.Request.Context(), userID, strings.TrimSpace(c.Param("id")))
	if err != nil {
		audioStudioErr(c, err)
		return
	}
	response.Success(c, asset)
}

// AssetContent handles GET /api/v1/audio-studio/assets/:id/content with Range support.
func (h *AudioStudioHandler) AssetContent(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.audioService == nil {
		audioStudioErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	asset, rc, _, contentType, err := h.audioService.OpenAssetContent(c.Request.Context(), userID, strings.TrimSpace(c.Param("id")))
	if err != nil {
		audioStudioErr(c, err)
		return
	}
	defer func() { _ = rc.Close() }()

	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Type", contentType)
	// Only emit full-object SHA-256 on non-Range full responses so 206 Partial Content
	// never carries a digest that disagrees with the returned byte slice.
	if strings.TrimSpace(c.GetHeader("Range")) == "" && asset != nil {
		sha := service.NormalizeSHA256Hex(asset.ContentSHA256)
		if sha == "" && asset.Metadata != nil {
			sha = service.NormalizeSHA256Hex(asset.Metadata.ContentSHA256)
		}
		if sha != "" {
			c.Header(service.MediaHeaderContentSHA256, sha)
		}
	}

	// Prefer native ReadSeeker (local files) so http.ServeContent handles Byte Range scrubbing cleanly.
	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(c.Writer, c.Request, asset.ID, asset.UpdatedAt, rs)
		return
	}
	// Object storage readers are typically non-seekable; buffer within safe ceiling for full Range support.
	data, err := io.ReadAll(io.LimitReader(rc, service.AudioStudioMaxGeneratedBytes+1))
	if err != nil {
		response.Error(c, http.StatusBadGateway, "读取音频流失败")
		return
	}
	if int64(len(data)) > service.AudioStudioMaxGeneratedBytes {
		response.Error(c, http.StatusBadGateway, "音频文件超出读取限制")
		return
	}
	http.ServeContent(c.Writer, c.Request, asset.ID, asset.UpdatedAt, bytes.NewReader(data))
}

// DeleteAsset handles DELETE /api/v1/audio-studio/assets/:id.
func (h *AudioStudioHandler) DeleteAsset(c *gin.Context) {
	userID := h.requireUser(c)
	if userID == 0 {
		return
	}
	if h.audioService == nil {
		audioStudioErr(c, service.ErrAudioStorageUnavailable)
		return
	}
	assetID := strings.TrimSpace(c.Param("id"))
	if err := h.audioService.DeleteAssetForUser(c.Request.Context(), userID, assetID); err != nil {
		audioStudioErr(c, err)
		return
	}
	response.Success(c, gin.H{"id": assetID, "deleted": true})
}

// =============================================================================
// Internal TTS catalog discovery & transparent zero-key session routing
// =============================================================================

func (h *AudioStudioHandler) discoverUserTTSModels(ctx context.Context, userID int64) ([]service.AudioStudioModel, float64, error) {
	if h.plazaService == nil || h.apiKeyService == nil {
		return []service.AudioStudioModel{}, 0, nil
	}
	user, err := h.apiKeyService.PlaygroundUser(ctx, userID)
	if err != nil {
		return nil, 0, err
	}
	groups, err := h.plazaService.ListGroups(ctx)
	if err != nil {
		return nil, 0, err
	}
	activeSubs := make(map[int64]bool)
	if h.subscriptions != nil {
		if items, subErr := h.subscriptions.ListActiveUserSubscriptions(ctx, userID); subErr == nil {
			for _, sub := range items {
				activeSubs[sub.GroupID] = true
			}
		}
	}
	allowed := make(map[int64]struct{}, len(user.AllowedGroups)+len(activeSubs))
	for _, id := range user.AllowedGroups {
		allowed[id] = struct{}{}
	}
	for id := range activeSubs {
		allowed[id] = struct{}{}
	}
	visible := filterPlazaVisibleGroups(groups, allowed, user.RestrictPublicGroups)
	userRates, _ := h.apiKeyService.GetUserGroupRates(ctx, userID)

	type modelCandidate struct {
		model    service.AudioStudioModel
		priority int
	}
	bestByKey := make(map[string]modelCandidate)

	for _, g := range visible {
		if g.SourceGroup != nil && (!g.SourceGroup.IsActive() || service.IsPlaygroundGroupBlocked(h.cfg, g.SourceGroup)) {
			continue
		}
		if g.SubscriptionType == service.SubscriptionTypeSubscription && !activeSubs[g.ID] {
			continue
		}
		rate := g.RateMultiplier
		if r, ok := userRates[g.ID]; ok && r > 0 {
			rate = r
		}
		if rate <= 0 {
			rate = 1
		}
		currency := strings.TrimSpace(g.DisplayCurrency)
		if currency == "" {
			currency = "CNY"
		}
		for _, pm := range g.Models {
			if !service.IsAudioStudioTTSModel(pm.Name) {
				continue
			}
			provider := service.AudioStudioTTSProvider(pm.Name, pm.Platform)
			pricePer1M, pricePerReq, effectiveCurrency := extractTTSModelEffectivePrice(pm, g, rate, currency)
			charMode := "unicode_rune"
			if service.IsDashScopeQwenTTSModel(pm.Name) {
				charMode = "qwen_han2"
			}
			entry := service.AudioStudioModel{
				ID:                pm.Name,
				Name:              pm.Name,
				Provider:          provider,
				GroupID:           g.ID,
				GroupName:         g.Name,
				Platform:          g.Platform,
				PricePer1MChars:   pricePer1M,
				PricePerRequest:   pricePerReq,
				Currency:          effectiveCurrency,
				SupportsSpeed:     provider != "gemini",
				SupportsCustomVce: provider == "qwen" || provider == "grok",
				CharWeightMode:    charMode,
			}
			if entry.PricePer1MChars > 0 {
				per10k := math.Round((entry.PricePer1MChars/100.0)*1e6) / 1e6
				entry.UnitPrice = &per10k
				entry.PriceUnit = "per_10k_chars"
			}
			// Prefer standard pay-as-you-go groups and Qwen/OpenAI voices first.
			prio := 10
			if g.SubscriptionType == service.SubscriptionTypeStandard {
				prio -= 3
			}
			switch provider {
			case "qwen":
				prio -= 2
			case "openai":
				prio -= 1
			}
			dedupeKey := fmt.Sprintf("%d:%s", g.ID, strings.ToLower(pm.Name))
			if prev, exists := bestByKey[dedupeKey]; !exists || prio < prev.priority {
				bestByKey[dedupeKey] = modelCandidate{model: entry, priority: prio}
			}
		}
	}

	out := make([]service.AudioStudioModel, 0, len(bestByKey))
	for _, cand := range bestByKey {
		out = append(out, cand.model)
	}
	slices.SortFunc(out, func(a, b service.AudioStudioModel) int {
		pa, pb := ttsProviderSortRank(a.Provider), ttsProviderSortRank(b.Provider)
		if pa != pb {
			return pa - pb
		}
		if a.ID != b.ID {
			return strings.Compare(a.ID, b.ID)
		}
		if a.GroupID < b.GroupID {
			return -1
		}
		if a.GroupID > b.GroupID {
			return 1
		}
		return 0
	})
	return out, user.Balance, nil
}

func ttsProviderSortRank(provider string) int {
	switch provider {
	case "qwen":
		return 0
	case "openai":
		return 1
	case "gemini":
		return 2
	case "grok":
		return 3
	default:
		return 9
	}
}

func extractTTSModelEffectivePrice(pm service.PlazaModel, g service.PlazaGroup, rate float64, fallbackCurrency string) (pricePer1M float64, pricePerReq float64, currency string) {
	currency = fallbackCurrency
	usdScale := 1.0
	if strings.EqualFold(currency, "CNY") && g.DisplayUSDRate > 0 {
		usdScale = g.DisplayUSDRate
	}
	if pm.Pricing != nil && pm.Pricing.BillingMode == service.BillingModePerRequest && pm.Pricing.PerRequestPrice != nil && *pm.Pricing.PerRequestPrice > 0 {
		if strings.TrimSpace(pm.Pricing.Currency) != "" {
			currency = strings.TrimSpace(pm.Pricing.Currency)
		}
		unit := *pm.Pricing.PerRequestPrice * rate
		if strings.EqualFold(currency, "CNY") && !strings.EqualFold(strings.TrimSpace(pm.Pricing.Currency), "CNY") && g.DisplayUSDRate > 0 {
			unit *= g.DisplayUSDRate
		}
		pricePer1M = math.Round(unit*1e6) / 1e6
		return pricePer1M, 0, currency
	}
	basePer1M := service.DefaultAudioTTSPricePerMillionChars()
	if g.SourceGroup != nil && g.SourceGroup.AudioTTSPricePerMillionChars != nil {
		basePer1M = *g.SourceGroup.AudioTTSPricePerMillionChars
	}
	if basePer1M > 0 {
		pricePer1M = math.Round(basePer1M*rate*usdScale*1e6) / 1e6
	}
	return pricePer1M, pricePerReq, currency
}

func mergeWalletTTSModels(plazaModels, walletModels []service.AudioStudioModel) []service.AudioStudioModel {
	if len(walletModels) == 0 {
		return plazaModels
	}
	byID := make(map[string]service.AudioStudioModel, len(plazaModels)+len(walletModels))
	for _, m := range plazaModels {
		key := strings.ToLower(strings.TrimSpace(m.ID))
		if key == "" {
			continue
		}
		if _, exists := byID[key]; !exists {
			byID[key] = m
		}
	}
	for _, m := range walletModels {
		key := strings.ToLower(strings.TrimSpace(m.ID))
		if key == "" {
			continue
		}
		byID[key] = m
	}
	out := make([]service.AudioStudioModel, 0, len(byID))
	for _, m := range byID {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b service.AudioStudioModel) int {
		pa, pb := ttsProviderSortRank(a.Provider), ttsProviderSortRank(b.Provider)
		if pa != pb {
			return pa - pb
		}
		if a.ID != b.ID {
			return strings.Compare(a.ID, b.ID)
		}
		if a.GroupID < b.GroupID {
			return -1
		}
		if a.GroupID > b.GroupID {
			return 1
		}
		return 0
	})
	return out
}

func (h *AudioStudioHandler) resolveTargetTTSGroup(ctx context.Context, userID, requestedGroupID int64, model string) (int64, error) {
	if h.apiKeyService == nil {
		return 0, service.ErrAudioStorageUnavailable
	}
	if requestedGroupID > 0 {
		group, err := h.apiKeyService.PlaygroundBindableGroup(ctx, userID, requestedGroupID)
		if err != nil {
			return 0, err
		}
		if service.IsPlaygroundGroupBlocked(h.cfg, group) {
			return 0, service.ErrAudioAssetInvalid
		}
		return group.ID, nil
	}
	models, _, err := h.discoverUserTTSModels(ctx, userID)
	if err != nil {
		return 0, err
	}
	for _, m := range models {
		if strings.EqualFold(m.ID, model) && m.GroupID > 0 {
			return m.GroupID, nil
		}
	}
	return 0, fmt.Errorf("%w: 当前账号暂无可用分组支持语音模型 %s", service.ErrAudioAssetNotFound, model)
}

func (h *AudioStudioHandler) ensureAudioStudioSessionKey(ctx context.Context, userID, groupID int64) (*service.APIKey, error) {
	if h.apiKeyService == nil {
		return nil, service.ErrAudioStorageUnavailable
	}
	if _, err := h.apiKeyService.PlaygroundBindableGroup(ctx, userID, groupID); err != nil {
		return nil, err
	}
	findReusable := func() (*service.APIKey, error) {
		items, err := h.apiKeyService.ListPlaygroundKeys(ctx, userID, service.APIKeyListFilters{
			GroupID: &groupID,
			Status:  service.StatusAPIKeyActive,
		})
		if err != nil {
			return nil, err
		}
		for i := range items {
			k := &items[i]
			if k.UserID == userID && k.GroupID != nil && *k.GroupID == groupID &&
				k.IsActive() && !k.IsExpired() && !k.IsQuotaExhausted() &&
				!service.IsStudioAgentLedgerKey(k.Key) &&
				len(k.IPWhitelist) == 0 && len(k.IPBlacklist) == 0 {
				return h.apiKeyService.GetByID(ctx, k.ID)
			}
		}
		return nil, nil
	}
	if key, err := findReusable(); err != nil {
		return nil, err
	} else if key != nil {
		return key, nil
	}

	lockKey := fmt.Sprintf("audio-studio:key:%d:%d", userID, groupID)
	muAny, _ := h.keyLocks.LoadOrStore(lockKey, &sync.Mutex{})
	mu, ok := muAny.(*sync.Mutex)
	if !ok {
		return nil, errors.New("audio studio lock state invalid")
	}
	mu.Lock()
	defer mu.Unlock()

	if key, err := findReusable(); err != nil {
		return nil, err
	} else if key != nil {
		return key, nil
	}

	created, err := h.apiKeyService.Create(ctx, userID, service.CreateAPIKeyRequest{
		Name:    "Audio Studio",
		GroupID: &groupID,
	})
	if err != nil {
		return nil, err
	}
	return h.apiKeyService.GetByID(ctx, created.ID)
}

func extractGatewayErrorMessage(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || !gjson.ValidBytes(trimmed) {
		return ""
	}
	for _, path := range []string{"error.message", "message", "detail"} {
		if v := strings.TrimSpace(gjson.GetBytes(trimmed, path).String()); v != "" {
			return v
		}
	}
	return ""
}

// BuildSubRequestContext creates an isolated gin.Context backed by httptest.ResponseRecorder
// so Audio Studio can delegate cleanly to the existing unified TTS gateway middleware chain.
func BuildAudioStudioSubRequest(parent *gin.Context, body []byte) (*httptest.ResponseRecorder, *gin.Context) {
	rec := httptest.NewRecorder()
	subCtx, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/speech", bytes.NewReader(body)).WithContext(parent.Request.Context())
	req.Header.Set("Content-Type", "application/json")
	if ua := parent.GetHeader("User-Agent"); ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	if xff := parent.GetHeader("X-Forwarded-For"); xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	if xri := parent.GetHeader("X-Real-IP"); xri != "" {
		req.Header.Set("X-Real-IP", xri)
	}
	req.RemoteAddr = parent.Request.RemoteAddr
	subCtx.Request = req
	return rec, subCtx
}

// unused time guard for future retention metrics
var _ = time.Second

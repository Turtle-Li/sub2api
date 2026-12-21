package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	CustomVoiceProviderDashScope = "dashscope"
	CustomVoiceProviderGrok      = "grok"

	CustomVoicePublicIDPrefix = "cv_"
	CustomVoiceMaxAudioBytes  = 10 << 20 // 10 MiB sample limit
	CustomVoiceDefaultLimit   = 100
	CustomVoiceMaxLimit       = 200

	dashScopeVoiceEnrollmentModel     = "qwen-voice-enrollment"
	dashScopeCosyVoiceEnrollmentModel = "voice-enrollment"
	dashScopeVoiceCustomPath          = "/api/v1/services/audio/tts/customization"
	dashScopeCosyVoicePollMaxWait     = 30 * time.Second
)

var dashScopeCosyVoicePollInterval = 2 * time.Second

var (
	ErrCustomVoiceNotFound             = errors.New("custom voice not found")
	ErrCustomVoiceExists               = errors.New("custom voice already exists")
	ErrCustomVoiceInvalidRequest       = errors.New("invalid custom voice request")
	ErrVoiceDeployFailedUpstreamLeaked = errors.New("upstream voice deployment failed and cleanup did not confirm deletion")
)

// UserCustomVoice persists a user-owned cloned voice bound both to the Sub2API
// user account (user_id) and the specific upstream account (account_id) where
// the upstream provider enrolled the voice.
type UserCustomVoice struct {
	WalletEnrollment   bool           `json:"-"`
	ID                 int64          `json:"-"`
	PublicID           string         `json:"id"`
	VoiceID            string         `json:"voice_id"`
	UserID             int64          `json:"user_id"`
	TeamID             *int64         `json:"team_id,omitempty"`
	CreatedByUserID    *int64         `json:"created_by_user_id,omitempty"`
	TeamVoiceGrantID   *int64         `json:"team_voice_grant_id,omitempty"`
	OwnerScope         string         `json:"owner_scope,omitempty"` // "team" or "personal"
	APIKeyID           *int64         `json:"api_key_id,omitempty"`
	GroupID            *int64         `json:"group_id,omitempty"`
	AccountID          int64          `json:"-"`
	Provider           string         `json:"provider"`
	Platform           string         `json:"platform"`
	TargetModel        string         `json:"target_model,omitempty"`
	PreferredName      string         `json:"name"`
	Description        string         `json:"description,omitempty"`
	Language           string         `json:"language,omitempty"`
	UpstreamVoiceID    string         `json:"-"`
	Status             string         `json:"status"`
	EnrollmentCost     float64        `json:"enrollment_cost,omitempty"`
	EnrollmentCurrency string         `json:"enrollment_currency,omitempty"`
	Metadata           map[string]any `json:"metadata,omitempty"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
}

// CustomVoiceListFilter scopes user custom-voice queries.
type CustomVoiceListFilter struct {
	TargetModel string
	Provider    string
	Limit       int
	Offset      int
}

// UserCustomVoiceRepository manages persistent multi-tenant custom voice records.
type UserCustomVoiceRepository interface {
	Create(ctx context.Context, voice *UserCustomVoice) error
	GetForUser(ctx context.Context, userID int64, voiceID string) (*UserCustomVoice, error)
	FindActiveOwnerByVoiceID(ctx context.Context, voiceID string) (int64, bool, error)
	ListForUser(ctx context.Context, userID int64, filter CustomVoiceListFilter) ([]*UserCustomVoice, error)
	UpdateMetadataForUser(ctx context.Context, userID int64, voiceID, preferredName, description string) (*UserCustomVoice, error)
	SoftDeleteForUser(ctx context.Context, userID int64, voiceID string) error
}

// ResolvedCustomVoice describes how a TTS voice parameter maps to persisted
// user-owned voice records.
type ResolvedCustomVoice struct {
	Matched      bool
	ForeignOwned bool
	Voice        *UserCustomVoice
}

// CustomVoiceService coordinates multi-user custom voice isolation, persistence,
// and DashScope voice-enrollment protocol calls.
type CustomVoiceService struct {
	repo UserCustomVoiceRepository
}

func NewCustomVoiceService(repo UserCustomVoiceRepository) *CustomVoiceService {
	if repo == nil {
		return nil
	}
	return &CustomVoiceService{repo: repo}
}

func GenerateCustomVoicePublicID() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("%s%d", CustomVoicePublicIDPrefix, time.Now().UnixNano())
	}
	return CustomVoicePublicIDPrefix + hex.EncodeToString(raw[:])
}

// BuildDashScopePreferredName produces a DashScope-safe preferred_name
// containing only ASCII letters, digits, and underscores (<= 32 chars) while
// embedding the owning user ID for upstream diagnostics.
func BuildDashScopePreferredName(userID int64, userLabel string) string {
	var clean strings.Builder
	for _, r := range strings.TrimSpace(userLabel) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			_, _ = clean.WriteRune(unicode.ToLower(r))
		} else if r == '-' || r == ' ' {
			_ = clean.WriteByte('_')
		}
		if clean.Len() >= 12 {
			break
		}
	}
	label := strings.Trim(clean.String(), "_")
	if label == "" {
		label = "voice"
	}
	var suffix [3]byte
	_, _ = rand.Read(suffix[:])
	name := fmt.Sprintf("u%d_%s_%s", userID, label, hex.EncodeToString(suffix[:]))
	if len(name) > 32 {
		name = name[:32]
	}
	return strings.TrimRight(name, "_")
}

// BuildDashScopeCosyVoicePrefix normalizes preferredName into a DashScope
// CosyVoice voice-enrollment prefix (<= 10 lowercase ASCII letters/digits,
// starting with a letter).
func BuildDashScopeCosyVoicePrefix(preferredName string) string {
	var clean strings.Builder
	for _, r := range strings.TrimSpace(preferredName) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			_, _ = clean.WriteRune(unicode.ToLower(r))
		}
		if clean.Len() >= 10 {
			break
		}
	}
	out := clean.String()
	if out == "" {
		return "sub2voice"
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "v" + out
		if len(out) > 10 {
			out = out[:10]
		}
	}
	return out
}

func isDashScopeCosyVoiceID(upstreamVoiceID string) bool {
	lower := strings.ToLower(strings.TrimSpace(upstreamVoiceID))
	return strings.Contains(lower, "qwen-audio-3.") || strings.Contains(lower, "cosyvoice")
}

// BuildDashScopeVoiceCustomizationURL builds the DashScope voice-enrollment endpoint.
func BuildDashScopeVoiceCustomizationURL(baseURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid DashScope base URL")
	}
	return fmt.Sprintf("%s://%s%s", parsed.Scheme, parsed.Host, dashScopeVoiceCustomPath), nil
}

// NormalizeCustomVoiceAudioDataURI validates and converts base64/data-URI audio
// input into a DashScope-compatible data URI (or validates an http(s) audio URL).
func NormalizeCustomVoiceAudioDataURI(audioValue, mimeType string) (string, error) {
	trimmed := strings.TrimSpace(audioValue)
	if trimmed == "" {
		return "", fmt.Errorf("%w: audio sample is required", ErrCustomVoiceInvalidRequest)
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "data:") {
		commaIdx := strings.IndexByte(trimmed, ',')
		if commaIdx <= 5 || !strings.Contains(strings.ToLower(trimmed[:commaIdx]), ";base64") {
			return "", fmt.Errorf("%w: audio data URI must use base64 encoding", ErrCustomVoiceInvalidRequest)
		}
		headerMime := strings.TrimPrefix(strings.ToLower(trimmed[:commaIdx]), "data:")
		if semi := strings.IndexByte(headerMime, ';'); semi > 0 {
			headerMime = headerMime[:semi]
		}
		if !isAllowedCustomVoiceAudioMIME(headerMime) {
			return "", fmt.Errorf("%w: unsupported audio MIME type %q", ErrCustomVoiceInvalidRequest, headerMime)
		}
		payload := strings.TrimSpace(trimmed[commaIdx+1:])
		decoded, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return "", fmt.Errorf("%w: invalid base64 audio data", ErrCustomVoiceInvalidRequest)
		}
		if len(decoded) == 0 {
			return "", fmt.Errorf("%w: audio sample is empty", ErrCustomVoiceInvalidRequest)
		}
		if len(decoded) > CustomVoiceMaxAudioBytes {
			return "", fmt.Errorf("%w: audio sample exceeds %d MB limit", ErrCustomVoiceInvalidRequest, CustomVoiceMaxAudioBytes>>20)
		}
		return fmt.Sprintf("data:%s;base64,%s", headerMime, payload), nil
	}
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		parsed, err := url.Parse(trimmed)
		if err != nil || parsed.Host == "" {
			return "", fmt.Errorf("%w: invalid audio URL", ErrCustomVoiceInvalidRequest)
		}
		return trimmed, nil
	}

	// Raw base64 string without data URI prefix.
	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: audio must be a valid base64 string, data URI, or URL", ErrCustomVoiceInvalidRequest)
	}
	if len(decoded) == 0 {
		return "", fmt.Errorf("%w: audio sample is empty", ErrCustomVoiceInvalidRequest)
	}
	if len(decoded) > CustomVoiceMaxAudioBytes {
		return "", fmt.Errorf("%w: audio sample exceeds %d MB limit", ErrCustomVoiceInvalidRequest, CustomVoiceMaxAudioBytes>>20)
	}
	resolvedMIME := normalizeCustomVoiceAudioMIME(mimeType, decoded)
	return fmt.Sprintf("data:%s;base64,%s", resolvedMIME, trimmed), nil
}

// EncodeCustomVoiceAudioBytes encodes uploaded audio bytes into a validated data URI.
func EncodeCustomVoiceAudioBytes(data []byte, contentType string) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("%w: audio file is empty", ErrCustomVoiceInvalidRequest)
	}
	if len(data) > CustomVoiceMaxAudioBytes {
		return "", fmt.Errorf("%w: audio file exceeds %d MB limit", ErrCustomVoiceInvalidRequest, CustomVoiceMaxAudioBytes>>20)
	}
	mimeType := normalizeCustomVoiceAudioMIME(contentType, data)
	return fmt.Sprintf("data:%s;base64,%s", mimeType, base64.StdEncoding.EncodeToString(data)), nil
}

func isAllowedCustomVoiceAudioMIME(mimeType string) bool {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "audio/mpeg", "audio/mp3", "audio/wav", "audio/x-wav", "audio/wave",
		"audio/mp4", "audio/m4a", "audio/x-m4a", "audio/ogg", "audio/flac",
		"audio/webm", "audio/aac", "audio/pcm":
		return true
	default:
		return false
	}
}

func normalizeCustomVoiceAudioMIME(contentType string, raw []byte) string {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if semi := strings.IndexByte(ct, ';'); semi > 0 {
		ct = strings.TrimSpace(ct[:semi])
	}
	if ct == "audio/mp3" {
		return "audio/mpeg"
	}
	if ct == "audio/x-wav" || ct == "audio/wave" {
		return "audio/wav"
	}
	if ct == "audio/x-m4a" || ct == "audio/m4a" {
		return "audio/mp4"
	}
	if isAllowedCustomVoiceAudioMIME(ct) {
		return ct
	}
	if len(raw) >= 12 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WAVE" {
		return "audio/wav"
	}
	if len(raw) >= 4 && string(raw[:4]) == "fLaC" {
		return "audio/flac"
	}
	if len(raw) >= 4 && string(raw[:4]) == "OggS" {
		return "audio/ogg"
	}
	if len(raw) >= 3 && string(raw[:3]) == "ID3" {
		return "audio/mpeg"
	}
	if len(raw) >= 8 && string(raw[4:8]) == "ftyp" {
		return "audio/mp4"
	}
	return "audio/mpeg"
}

func (s *CustomVoiceService) CreateRecord(ctx context.Context, voice *UserCustomVoice) error {
	if s == nil || s.repo == nil {
		return errors.New("custom voice storage is unavailable")
	}
	if voice == nil || voice.UserID <= 0 || voice.AccountID <= 0 || strings.TrimSpace(voice.UpstreamVoiceID) == "" {
		return fmt.Errorf("%w: missing required custom voice fields", ErrCustomVoiceInvalidRequest)
	}
	if strings.TrimSpace(voice.PublicID) == "" {
		voice.PublicID = GenerateCustomVoicePublicID()
	}
	voice.VoiceID = voice.PublicID
	if strings.TrimSpace(voice.Status) == "" {
		voice.Status = "ready"
	}
	if err := s.repo.Create(ctx, voice); err != nil {
		return err
	}
	voice.VoiceID = voice.PublicID
	return nil
}

func (s *CustomVoiceService) GetForUser(ctx context.Context, userID int64, voiceID string) (*UserCustomVoice, error) {
	if s == nil || s.repo == nil {
		return nil, ErrCustomVoiceNotFound
	}
	trimmed := strings.TrimSpace(voiceID)
	if userID <= 0 || trimmed == "" {
		return nil, ErrCustomVoiceNotFound
	}
	voice, err := s.repo.GetForUser(ctx, userID, trimmed)
	if err != nil {
		return nil, err
	}
	voice.VoiceID = voice.PublicID
	return voice, nil
}

func (s *CustomVoiceService) ListForUser(ctx context.Context, userID int64, filter CustomVoiceListFilter) ([]*UserCustomVoice, error) {
	if s == nil || s.repo == nil {
		return []*UserCustomVoice{}, nil
	}
	if userID <= 0 {
		return []*UserCustomVoice{}, nil
	}
	if filter.Limit <= 0 {
		filter.Limit = CustomVoiceDefaultLimit
	} else if filter.Limit > CustomVoiceMaxLimit {
		filter.Limit = CustomVoiceMaxLimit
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	list, err := s.repo.ListForUser(ctx, userID, filter)
	if err != nil {
		return nil, err
	}
	for _, v := range list {
		if v != nil {
			v.VoiceID = v.PublicID
		}
	}
	return list, nil
}

func (s *CustomVoiceService) UpdateMetadataForUser(ctx context.Context, userID int64, voiceID, preferredName, description string) (*UserCustomVoice, error) {
	if s == nil || s.repo == nil {
		return nil, ErrCustomVoiceNotFound
	}
	voice, err := s.repo.UpdateMetadataForUser(ctx, userID, strings.TrimSpace(voiceID), strings.TrimSpace(preferredName), strings.TrimSpace(description))
	if err != nil {
		return nil, err
	}
	voice.VoiceID = voice.PublicID
	return voice, nil
}

func (s *CustomVoiceService) SoftDeleteForUser(ctx context.Context, userID int64, voiceID string) error {
	if s == nil || s.repo == nil {
		return ErrCustomVoiceNotFound
	}
	return s.repo.SoftDeleteForUser(ctx, userID, strings.TrimSpace(voiceID))
}

// ResolveVoiceForUserTTS resolves a client-supplied TTS voice identifier with
// strict multi-tenant isolation:
//   - If it matches an active voice owned by userID (by public_id or upstream_voice_id),
//     it returns Matched=true so the gateway rewrites voice -> UpstreamVoiceID and
//     pins scheduling to the enrolled AccountID.
//   - If it belongs to another user (or uses the cv_ prefix without matching userID),
//     it returns ForeignOwned=true so the caller blocks cross-tenant voice theft.
//   - Otherwise it is treated as a built-in/system voice and passes through normally.
func (s *CustomVoiceService) ResolveVoiceForUserTTS(ctx context.Context, userID int64, requestedVoice string) (ResolvedCustomVoice, error) {
	trimmed := strings.TrimSpace(requestedVoice)
	if trimmed == "" || s == nil || s.repo == nil {
		return ResolvedCustomVoice{}, nil
	}
	if userID > 0 {
		owned, err := s.repo.GetForUser(ctx, userID, trimmed)
		if err == nil && owned != nil {
			if owned.Status != "ready" {
				return ResolvedCustomVoice{}, ErrVoiceAccountUnavailable
			}
			owned.VoiceID = owned.PublicID
			return ResolvedCustomVoice{Matched: true, Voice: owned}, nil
		}
		if err != nil && !errors.Is(err, ErrCustomVoiceNotFound) {
			return ResolvedCustomVoice{}, err
		}
	}

	// Never let an unknown cv_ ID reach upstream providers.
	if strings.HasPrefix(trimmed, CustomVoicePublicIDPrefix) {
		return ResolvedCustomVoice{ForeignOwned: true}, nil
	}

	_, found, err := s.repo.FindActiveOwnerByVoiceID(ctx, trimmed)
	if err != nil {
		return ResolvedCustomVoice{}, err
	}
	if found {
		return ResolvedCustomVoice{ForeignOwned: true}, nil
	}
	return ResolvedCustomVoice{}, nil
}

// DashScopeVoiceEnrollRequest holds validated enrollment inputs.
type DashScopeVoiceEnrollRequest struct {
	TargetModel   string
	PreferredName string
	AudioDataURI  string
	Language      string
	Text          string
}

// DashScopeVoiceEnrollResult holds the upstream enrollment response metadata.
type DashScopeVoiceEnrollResult struct {
	UpstreamVoiceID string
	RequestID       string
	TargetModel     string
}

// EnrollDashScopeVoice calls DashScope's native voice-enrollment endpoint on a
// specific upstream account and returns the upstream voice identifier.
func (s *OpenAIGatewayService) EnrollDashScopeVoice(
	ctx context.Context,
	account *Account,
	req DashScopeVoiceEnrollRequest,
) (*DashScopeVoiceEnrollResult, int, []byte, error) {
	if s == nil || account == nil {
		return nil, http.StatusInternalServerError, nil, errors.New("gateway service and account are required")
	}
	token, _, err := s.getRequestCredential(ctx, nil, account)
	if err != nil {
		return nil, http.StatusBadGateway, nil, err
	}
	baseURL := strings.TrimSpace(account.GetBaseURL())
	if baseURL == "" {
		return nil, http.StatusBadGateway, nil, errors.New("account has no base URL configured")
	}
	targetURL, err := BuildDashScopeVoiceCustomizationURL(baseURL)
	if err != nil {
		return nil, http.StatusBadGateway, nil, err
	}
	if _, err := s.validateUpstreamBaseURL(targetURL); err != nil {
		return nil, http.StatusBadGateway, nil, err
	}

	targetModel := strings.TrimSpace(req.TargetModel)
	if targetModel == "" {
		targetModel = "qwen-audio-3.1-tts-plus"
	}
	mappedTargetModel := account.GetMappedModel(targetModel)
	if strings.TrimSpace(mappedTargetModel) != "" {
		targetModel = strings.TrimSpace(mappedTargetModel)
	}

	useCosyVoice31 := IsDashScopeAudio31TTSModel(targetModel)
	var payload map[string]any
	if useCosyVoice31 {
		inputObj := map[string]any{
			"action":       "create_voice",
			"target_model": targetModel,
			"prefix":       BuildDashScopeCosyVoicePrefix(req.PreferredName),
			"url":          req.AudioDataURI,
		}
		if lang := strings.TrimSpace(req.Language); lang != "" {
			inputObj["language_hints"] = []string{lang}
		}
		payload = map[string]any{
			"model": dashScopeCosyVoiceEnrollmentModel,
			"input": inputObj,
		}
	} else {
		inputObj := map[string]any{
			"action":         "create",
			"target_model":   targetModel,
			"preferred_name": strings.TrimSpace(req.PreferredName),
			"audio": map[string]any{
				"data": req.AudioDataURI,
			},
		}
		if lang := strings.TrimSpace(req.Language); lang != "" {
			inputObj["language"] = lang
		}
		if text := strings.TrimSpace(req.Text); text != "" {
			inputObj["text"] = text
		}
		payload = map[string]any{
			"model": dashScopeVoiceEnrollmentModel,
			"input": inputObj,
		}
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, http.StatusInternalServerError, nil, err
	}

	upstreamCtx, release := detachUpstreamContext(ctx)
	defer release()
	// Production HTTP upstream client MUST NOT follow 3xx redirects during voice enrollment/deletion.
	upstreamCtx = WithHTTPUpstreamRedirectsDisabled(upstreamCtx)
	httpReq, err := http.NewRequestWithContext(upstreamCtx, http.MethodPost, targetURL, bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, http.StatusInternalServerError, nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	account.ApplyHeaderOverrides(httpReq.Context(), httpReq.Header)

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	resp, err := s.httpUpstream.Do(httpReq, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		return nil, http.StatusBadGateway, nil, fmt.Errorf("upstream voice enrollment request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, http.StatusBadGateway, nil, fmt.Errorf("failed to read upstream voice enrollment response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, resp.StatusCode, respBody, fmt.Errorf("upstream voice enrollment returned status %d", resp.StatusCode)
	}
	if !gjson.ValidBytes(respBody) {
		return nil, http.StatusBadGateway, respBody, errors.New("upstream returned non-JSON voice enrollment response")
	}
	if errCode := strings.TrimSpace(gjson.GetBytes(respBody, "code").String()); errCode != "" {
		msg := strings.TrimSpace(gjson.GetBytes(respBody, "message").String())
		if msg == "" {
			msg = errCode
		}
		return nil, http.StatusBadGateway, respBody, fmt.Errorf("upstream voice enrollment error (%s): %s", errCode, sanitizeUpstreamErrorMessage(msg))
	}
	voiceID := firstNonEmptyString(
		strings.TrimSpace(gjson.GetBytes(respBody, "output.voice").String()),
		strings.TrimSpace(gjson.GetBytes(respBody, "output.voice_id").String()),
		strings.TrimSpace(gjson.GetBytes(respBody, "voice").String()),
		strings.TrimSpace(gjson.GetBytes(respBody, "voice_id").String()),
	)
	if voiceID == "" {
		return nil, http.StatusBadGateway, respBody, errors.New("upstream voice enrollment response missing voice id")
	}
	if useCosyVoice31 {
		if waitErr := s.waitDashScopeCosyVoiceReady(upstreamCtx, account, proxyURL, targetURL, token, voiceID); waitErr != nil {
			if delErr := s.DeleteDashScopeVoice(upstreamCtx, account, voiceID); delErr != nil {
				// Preserve the created upstream voice ID so the caller can persist it in disabled_locally
				// for VoiceUpstreamReaper to reclaim the upstream slot instead of leaking it permanently.
				return &DashScopeVoiceEnrollResult{
					UpstreamVoiceID: voiceID,
					RequestID:       firstNonEmptyString(strings.TrimSpace(gjson.GetBytes(respBody, "request_id").String()), resp.Header.Get("x-request-id")),
					TargetModel:     targetModel,
				}, http.StatusUnprocessableEntity, respBody, fmt.Errorf("%w: %v (cleanup: %v)", ErrVoiceDeployFailedUpstreamLeaked, waitErr, delErr)
			}
			return nil, http.StatusUnprocessableEntity, respBody, waitErr
		}
	}
	return &DashScopeVoiceEnrollResult{
		UpstreamVoiceID: voiceID,
		RequestID:       firstNonEmptyString(strings.TrimSpace(gjson.GetBytes(respBody, "request_id").String()), resp.Header.Get("x-request-id")),
		TargetModel:     targetModel,
	}, resp.StatusCode, respBody, nil
}

// waitDashScopeCosyVoiceReady polls query_voice briefly so newly enrolled
// Qwen-Audio 3.x voices are deployed (status == "OK") before returning to the user.
func (s *OpenAIGatewayService) waitDashScopeCosyVoiceReady(
	ctx context.Context,
	account *Account,
	proxyURL, targetURL, token, voiceID string,
) error {
	deadline := time.Now().Add(dashScopeCosyVoicePollMaxWait)
	queryPayload, err := json.Marshal(map[string]any{
		"model": dashScopeCosyVoiceEnrollmentModel,
		"input": map[string]any{
			"action":   "query_voice",
			"voice_id": voiceID,
		},
	})
	if err != nil {
		return nil
	}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(queryPayload))
		if err != nil {
			return nil
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		account.ApplyHeaderOverrides(req.Context(), req.Header)
		resp, err := s.httpUpstream.Do(req, proxyURL, account.ID, account.Concurrency)
		if err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && gjson.ValidBytes(body) {
				status := strings.ToUpper(strings.TrimSpace(gjson.GetBytes(body, "output.status").String()))
				switch status {
				case "OK":
					return nil
				case "UNDEPLOYED", "FAILED", "ERROR":
					return fmt.Errorf("upstream voice deployment failed (%s)", status)
				}
			}
		}
		if time.Now().After(deadline) {
			// Voice was already created upstream; return without failing so we don't leak it.
			return nil
		}
		interval := dashScopeCosyVoicePollInterval
		if interval <= 0 {
			interval = 50 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// DeleteDashScopeVoice deletes an enrolled voice from its owning DashScope account.
func (s *OpenAIGatewayService) DeleteDashScopeVoice(
	ctx context.Context,
	account *Account,
	upstreamVoiceID string,
) error {
	if s == nil || account == nil || strings.TrimSpace(upstreamVoiceID) == "" {
		return nil
	}
	token, _, err := s.getRequestCredential(ctx, nil, account)
	if err != nil {
		return err
	}
	baseURL := strings.TrimSpace(account.GetBaseURL())
	if baseURL == "" {
		return errors.New("account has no base URL configured")
	}
	targetURL, err := BuildDashScopeVoiceCustomizationURL(baseURL)
	if err != nil {
		return err
	}
	if _, err := s.validateUpstreamBaseURL(targetURL); err != nil {
		return err
	}
	var delPayload map[string]any
	if isDashScopeCosyVoiceID(upstreamVoiceID) {
		delPayload = map[string]any{
			"model": dashScopeCosyVoiceEnrollmentModel,
			"input": map[string]any{
				"action":   "delete_voice",
				"voice_id": strings.TrimSpace(upstreamVoiceID),
			},
		}
	} else {
		delPayload = map[string]any{
			"model": dashScopeVoiceEnrollmentModel,
			"input": map[string]any{
				"action": "delete",
				"voice":  strings.TrimSpace(upstreamVoiceID),
			},
		}
	}
	payloadBytes, err := json.Marshal(delPayload)
	if err != nil {
		return err
	}

	upstreamCtx, release := detachUpstreamContext(ctx)
	defer release()
	// Production HTTP upstream client MUST NOT follow 3xx redirects during voice enrollment/deletion.
	upstreamCtx = WithHTTPUpstreamRedirectsDisabled(upstreamCtx)
	httpReq, err := http.NewRequestWithContext(upstreamCtx, http.MethodPost, targetURL, bytes.NewReader(payloadBytes))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	account.ApplyHeaderOverrides(httpReq.Context(), httpReq.Header)

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	resp, err := s.httpUpstream.Do(httpReq, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return fmt.Errorf("failed to read upstream voice delete response: %w", readErr)
	}
	// Strict allowlist for proving the specific voice resource no longer exists upstream.
	// Never treat generic HTTP 404, model-not-found (e.g. "voice model not found"),
	// route/endpoint errors, nested error objects, or empty/malformed responses as confirmed deletion.
	isDashScopeVoiceNotFound := func(code, msg string) bool {
		c := strings.ToLower(strings.TrimSpace(code))
		m := strings.ToLower(strings.TrimSpace(msg))
		switch c {
		case "voice.notfound",
			"voice_not_found",
			"invalidparameter.voicenotfound",
			"invalidparameter.voice_not_found",
			"customvoice.notfound",
			"voice.doesnotexist",
			"voice_does_not_exist":
			return true
		case "resourcenotfound", "invalidparameter", "invalid_parameter", "datanotfound":
			// Exclude model / endpoint / route / deployment errors even if the message mentions "voice".
			if strings.Contains(m, "model") || strings.Contains(m, "endpoint") || strings.Contains(m, "route") || strings.Contains(m, "deployment") {
				return false
			}
			for _, phrase := range []string{
				"voice not found",
				"voice does not exist",
				"voice_id not found",
				"voice_id does not exist",
				"custom voice not found",
				"target voice does not exist",
				"音色不存在",
				"声纹不存在",
			} {
				if strings.Contains(m, phrase) {
					return true
				}
			}
			return false
		default:
			return false
		}
	}
	isFailureStatus := func(raw string) bool {
		switch strings.ToUpper(strings.TrimSpace(raw)) {
		case "FAILED", "ERROR", "FAILURE", "CANCELED", "CANCELLED":
			return true
		default:
			return false
		}
	}
	extractNestedError := func(parsed gjson.Result) (string, string, bool) {
		if c := strings.TrimSpace(parsed.Get("code").String()); c != "" {
			return c, strings.TrimSpace(parsed.Get("message").String()), true
		}
		if c := strings.TrimSpace(parsed.Get("error_code").String()); c != "" {
			return c, strings.TrimSpace(parsed.Get("message").String()), true
		}
		if errNode := parsed.Get("error"); errNode.Exists() && errNode.Type != gjson.Null {
			if errNode.IsObject() {
				c := firstNonEmptyString(strings.TrimSpace(errNode.Get("code").String()), strings.TrimSpace(errNode.Get("type").String()), "upstream_error")
				m := strings.TrimSpace(errNode.Get("message").String())
				return c, m, true
			}
			if s := strings.TrimSpace(errNode.String()); s != "" {
				return "upstream_error", s, true
			}
		}
		if st := strings.TrimSpace(parsed.Get("status").String()); isFailureStatus(st) {
			return "upstream_status_" + strings.ToLower(st), strings.TrimSpace(parsed.Get("message").String()), true
		}
		if st := strings.TrimSpace(parsed.Get("task_status").String()); isFailureStatus(st) {
			return "upstream_task_status_" + strings.ToLower(st), strings.TrimSpace(parsed.Get("message").String()), true
		}
		if out := parsed.Get("output"); out.Exists() && out.IsObject() {
			if c := strings.TrimSpace(out.Get("code").String()); c != "" {
				return c, strings.TrimSpace(out.Get("message").String()), true
			}
			if c := strings.TrimSpace(out.Get("error_code").String()); c != "" {
				return c, strings.TrimSpace(out.Get("message").String()), true
			}
			if errNode := out.Get("error"); errNode.Exists() && errNode.Type != gjson.Null {
				c := firstNonEmptyString(strings.TrimSpace(errNode.Get("code").String()), "upstream_output_error")
				m := firstNonEmptyString(strings.TrimSpace(errNode.Get("message").String()), strings.TrimSpace(errNode.String()))
				return c, m, true
			}
			if st := strings.TrimSpace(out.Get("status").String()); isFailureStatus(st) {
				return "upstream_status_" + strings.ToLower(st), strings.TrimSpace(out.Get("message").String()), true
			}
			if st := strings.TrimSpace(out.Get("task_status").String()); isFailureStatus(st) {
				return "upstream_task_status_" + strings.ToLower(st), strings.TrimSpace(out.Get("message").String()), true
			}
		}
		return "", "", false
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Only 4xx responses with an explicit target-voice NotFound code/phrase may prove absence upstream.
		// Never treat 3xx redirects or 5xx server errors as confirmed deletion.
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && gjson.ValidBytes(respBody) {
			parsed := gjson.ParseBytes(respBody)
			if parsed.IsObject() {
				if code, msg, hasErr := extractNestedError(parsed); hasErr && isDashScopeVoiceNotFound(code, msg) {
					return nil
				}
			}
		}
		return fmt.Errorf("upstream voice delete returned status %d: %s", resp.StatusCode, sanitizeUpstreamErrorMessage(extractUpstreamErrorMessage(respBody)))
	}
	trimmedBody := strings.TrimSpace(string(respBody))
	if trimmedBody == "" {
		return errors.New("upstream voice delete returned empty response body; cannot confirm deletion")
	}
	if !gjson.ValidBytes(respBody) {
		return errors.New("upstream voice delete returned non-JSON response")
	}
	parsedResp := gjson.ParseBytes(respBody)
	if !parsedResp.IsObject() {
		return errors.New("upstream voice delete returned non-object JSON response")
	}
	if errCode, msg, hasErr := extractNestedError(parsedResp); hasErr {
		if isDashScopeVoiceNotFound(errCode, msg) {
			return nil
		}
		if msg == "" {
			msg = errCode
		}
		return fmt.Errorf("upstream voice delete error (%s): %s", errCode, sanitizeUpstreamErrorMessage(msg))
	}
	// Require canonical DashScope acknowledgment field (output object or request_id) on 2xx success.
	if (!parsedResp.Get("output").Exists() || !parsedResp.Get("output").IsObject()) && strings.TrimSpace(parsedResp.Get("request_id").String()) == "" {
		return errors.New("upstream voice delete response missing confirmation fields (output/request_id)")
	}
	return nil
}

// ExtractTTSVoiceID reads the requested voice identifier from a TTS JSON body.
func ExtractTTSVoiceID(body []byte) string {
	if !gjson.ValidBytes(body) {
		return ""
	}
	return firstNonEmptyString(
		strings.TrimSpace(gjson.GetBytes(body, "voice").String()),
		strings.TrimSpace(gjson.GetBytes(body, "voice_id").String()),
		strings.TrimSpace(gjson.GetBytes(body, "input.voice").String()),
	)
}

// ReplaceVoiceInTTSBody replaces the voice identifier in a JSON TTS body with
// the resolved upstream voice ID without altering unrelated fields.
func ReplaceVoiceInTTSBody(body []byte, upstreamVoiceID string) []byte {
	if !gjson.ValidBytes(body) || strings.TrimSpace(upstreamVoiceID) == "" {
		return body
	}
	out := body
	replaced := false
	for _, path := range []string{"voice", "voice_id", "input.voice"} {
		if gjson.GetBytes(out, path).Exists() {
			if updated, err := sjson.SetBytes(out, path, upstreamVoiceID); err == nil {
				out = updated
				replaced = true
			}
		}
	}
	if !replaced {
		if updated, err := sjson.SetBytes(out, "voice", upstreamVoiceID); err == nil {
			out = updated
		}
	}
	return out
}

// CreateGrokCustomVoice forwards a custom voice creation request to a Grok
// account and returns the raw upstream status and body so the caller can
// persist multi-tenant ownership and return an isolated public voice ID.
func (s *OpenAIGatewayService) CreateGrokCustomVoice(
	ctx context.Context,
	account *Account,
	body []byte,
	contentType string,
) (int, []byte, error) {
	return s.doGrokCustomVoiceJSONRequest(ctx, account, http.MethodPost, "custom-voices", body, contentType)
}

// PatchGrokCustomVoice forwards a custom voice metadata update to the owning Grok account.
func (s *OpenAIGatewayService) PatchGrokCustomVoice(
	ctx context.Context,
	account *Account,
	upstreamVoiceID string,
	body []byte,
	contentType string,
) (int, []byte, error) {
	return s.doGrokCustomVoiceJSONRequest(ctx, account, http.MethodPatch, "custom-voices/"+strings.TrimSpace(upstreamVoiceID), body, contentType)
}

func (s *OpenAIGatewayService) doGrokCustomVoiceJSONRequest(
	ctx context.Context,
	account *Account,
	method string,
	endpoint string,
	body []byte,
	contentType string,
) (int, []byte, error) {
	if s == nil || account == nil {
		return http.StatusInternalServerError, nil, errors.New("gateway service and account are required")
	}
	if account.Platform != PlatformGrok {
		return http.StatusBadRequest, nil, fmt.Errorf("account platform %s is not supported for grok voice", account.Platform)
	}
	token, _, err := s.getRequestCredential(ctx, nil, account)
	if err != nil {
		return http.StatusBadGateway, nil, err
	}
	targetURL, err := buildGrokVoiceURL(account, s.cfg, endpoint)
	if err != nil {
		return http.StatusBadGateway, nil, err
	}
	upstreamCtx, release := detachUpstreamContext(ctx)
	defer release()
	httpReq, err := http.NewRequestWithContext(withGrokHTTPUpstreamPolicy(upstreamCtx, targetURL, s.cfg), method, targetURL, bytes.NewReader(body))
	if err != nil {
		return http.StatusInternalServerError, nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Accept", "application/json")
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/json"
	}
	httpReq.Header.Set("Content-Type", contentType)
	if account.IsGrokOAuth() && isGrokCLIProxyTarget(targetURL) {
		applyGrokCLIHeaders(httpReq.Header)
	}
	account.ApplyHeaderOverrides(httpReq.Context(), httpReq.Header)

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	resp, err := s.httpUpstream.Do(httpReq, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		return http.StatusBadGateway, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return http.StatusBadGateway, nil, err
	}
	return resp.StatusCode, respBody, nil
}

// DeleteGrokCustomVoice deletes a custom voice from its owning Grok upstream account.
func (s *OpenAIGatewayService) DeleteGrokCustomVoice(
	ctx context.Context,
	account *Account,
	upstreamVoiceID string,
) error {
	if s == nil || account == nil || strings.TrimSpace(upstreamVoiceID) == "" {
		return nil
	}
	if account.Platform != PlatformGrok {
		return nil
	}
	token, _, err := s.getRequestCredential(ctx, nil, account)
	if err != nil {
		return err
	}
	targetURL, err := buildGrokVoiceURL(account, s.cfg, "custom-voices/"+strings.TrimSpace(upstreamVoiceID))
	if err != nil {
		return err
	}
	upstreamCtx, release := detachUpstreamContext(ctx)
	defer release()
	httpReq, err := http.NewRequestWithContext(withGrokHTTPUpstreamPolicy(upstreamCtx, targetURL, s.cfg), http.MethodDelete, targetURL, nil)
	if err != nil {
		return err
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Accept", "application/json")
	if account.IsGrokOAuth() && isGrokCLIProxyTarget(targetURL) {
		applyGrokCLIHeaders(httpReq.Header)
	}
	account.ApplyHeaderOverrides(httpReq.Context(), httpReq.Header)

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	resp, err := s.httpUpstream.Do(httpReq, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("upstream grok voice delete returned status %d: %s", resp.StatusCode, sanitizeUpstreamErrorMessage(extractUpstreamErrorMessage(respBody)))
	}
	return nil
}

// GetAccountByID loads an account by ID for pinned resource operations (such as
// custom voice synthesis, update, or deletion on the owning upstream account).
func (s *OpenAIGatewayService) GetAccountByID(ctx context.Context, accountID int64) (*Account, error) {
	if s == nil || accountID <= 0 {
		return nil, ErrNoAvailableAccounts
	}
	if s.schedulerSnapshot != nil {
		if acc, err := s.schedulerSnapshot.GetAccount(ctx, accountID); err == nil && acc != nil {
			return acc, nil
		}
	}
	if s.accountRepo == nil {
		return nil, ErrNoAvailableAccounts
	}
	return s.accountRepo.GetByID(ctx, accountID)
}

// SelectPinnedAccountForCustomVoice resolves and validates the exact upstream
// account that owns a user's custom voice, ensuring it is still schedulable and
// bound to the caller's group (when groupID is specified).
func (s *OpenAIGatewayService) SelectPinnedAccountForCustomVoice(
	ctx context.Context,
	groupID *int64,
	accountID int64,
	requestedModel string,
) (*AccountSelectionResult, error) {
	if s == nil || accountID <= 0 {
		return nil, ErrNoAvailableAccounts
	}
	account, err := s.getSchedulableAccount(ctx, accountID)
	if err != nil || account == nil {
		return nil, ErrNoAvailableAccounts
	}
	if !account.IsSchedulable() {
		return nil, ErrNoAvailableAccounts
	}
	if groupID != nil && *groupID > 0 {
		inGroup := false
		for _, gid := range account.GroupIDs {
			if gid == *groupID {
				inGroup = true
				break
			}
		}
		if !inGroup && s.accountRepo != nil {
			if fresh, ferr := s.accountRepo.GetByID(ctx, accountID); ferr == nil && fresh != nil {
				account = fresh
				for _, gid := range account.GroupIDs {
					if gid == *groupID {
						inGroup = true
						break
					}
				}
			}
		}
		if !inGroup {
			return nil, ErrNoAvailableAccounts
		}
	}
	if strings.TrimSpace(requestedModel) != "" && !account.IsModelSupported(requestedModel) {
		return nil, ErrNoAvailableAccounts
	}

	if s.concurrencyService != nil && account.Concurrency > 0 {
		acquireResult, acquireErr := s.concurrencyService.AcquireAccountSlot(ctx, account.ID, account.Concurrency)
		if acquireErr == nil && acquireResult != nil && acquireResult.Acquired {
			return &AccountSelectionResult{
				Account:     account,
				Acquired:    true,
				ReleaseFunc: acquireResult.ReleaseFunc,
			}, nil
		}
		return &AccountSelectionResult{
			Account:  account,
			Acquired: false,
			WaitPlan: &AccountWaitPlan{
				AccountID:      account.ID,
				MaxConcurrency: account.Concurrency,
				Timeout:        30 * time.Second,
				MaxWaiting:     defaultAccountMaxWaiting(account.Concurrency),
			},
		}, nil
	}

	return &AccountSelectionResult{
		Account:  account,
		Acquired: true,
	}, nil
}

func defaultAccountMaxWaiting(concurrency int) int {
	if concurrency <= 0 {
		return 10
	}
	if max := concurrency * 3; max > 10 {
		return max
	}
	return 10
}

func (s *CustomVoiceService) DisableWalletVoice(ctx context.Context, user int64, public string, erased bool) error {
	r, ok := s.repo.(interface {
		DisableVoice(context.Context, int64, string, bool) error
	})
	if !ok {
		return ErrVoiceAccountUnavailable
	}
	return r.DisableVoice(ctx, user, public, erased)
}

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

const (
	dashScopeTTSPath               = "/api/v1/services/aigc/multimodal-generation/generation"
	dashScopeSpeechSynthesizerPath = "/api/v1/services/audio/tts/SpeechSynthesizer"
	dashScopeTTSDefaultVoice       = "Cherry"
	dashScopeAudio31DefaultVoice   = "longanhuan_v3.1"
	dashScopeTTSMaxDownloadSize    = 64 << 20 // 64 MiB safety bound for fetched audio artifacts
)

var ssmlTagRegexp = regexp.MustCompile(`<[^>]+>`)

// openAIVoiceToQwenPresetVoice maps standard OpenAI preset voice aliases to
// safe Qwen TTS built-in voices so generic OpenAI SDK clients work out of the
// box, while custom Qwen preset names and cloned voice_ids pass through as-is.
var openAIVoiceToQwenPresetVoice = map[string]string{
	"alloy":   "Cherry",
	"ash":     "Ethan",
	"ballad":  "Serena",
	"coral":   "Cherry",
	"echo":    "Ethan",
	"fable":   "Chelsie",
	"nova":    "Cherry",
	"onyx":    "Ethan",
	"sage":    "Serena",
	"shimmer": "Chelsie",
	"verse":   "Ethan",
}

// openAIAndQwen3VoiceToAudio31Voice maps legacy OpenAI and Qwen3-TTS preset names
// to verified Qwen-Audio 3.1 (CosyVoice 3.1) flagship system voices while passing
// through explicit 3.1 voices and user-enrolled custom voice_ids verbatim.
var openAIAndQwen3VoiceToAudio31Voice = map[string]string{
	"alloy":   "longanhuan_v3.1",
	"coral":   "longanhuan_v3.1",
	"nova":    "longanhuan_v3.1",
	"cherry":  "longanhuan_v3.1",
	"serena":  "longanlingxin_v3.1",
	"sage":    "longanlingxin_v3.1",
	"ballad":  "longanlingxin_v3.1",
	"ethan":   "xunanchuan_v3.1",
	"echo":    "xunanchuan_v3.1",
	"onyx":    "xunanchuan_v3.1",
	"ash":     "xunanchuan_v3.1",
	"verse":   "xunanchuan_v3.1",
	"chelsie": "longanfengyue_v3.1",
	"fable":   "longanfengyue_v3.1",
	"shimmer": "longanfengyue_v3.1",
}

// ExtractTTSInputText extracts the primary spoken text from an OpenAI
// /v1/audio/speech or /v1/tts JSON body (input > text > prompt).
func ExtractTTSInputText(body []byte) string {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return ""
	}
	for _, key := range []string{"input", "text", "prompt"} {
		res := gjson.GetBytes(body, key)
		if res.Exists() && res.Type == gjson.String {
			if s := strings.TrimSpace(res.String()); s != "" {
				return s
			}
		}
	}
	return ""
}

// CountQwenTTSBillableChars counts billable characters following Alibaba Cloud
// DashScope / Qwen TTS billing rules:
//   - SSML tags (<...>) are excluded from character billing;
//   - Each Han ideograph (Simplified/Traditional/CJK Kanji/Hanja) counts as 2 characters;
//   - All other runes (ASCII, punctuation, whitespace, Kana, Hangul, etc.) count as 1.
func CountQwenTTSBillableChars(text string) int {
	cleaned := ssmlTagRegexp.ReplaceAllString(text, "")
	total := 0
	for _, r := range cleaned {
		if unicode.Is(unicode.Han, r) {
			total += 2
		} else {
			total++
		}
	}
	return total
}

// CountGenericTTSBillableChars counts UTF-8 runes for standard OpenAI-compatible TTS billing.
func CountGenericTTSBillableChars(text string) int {
	return utf8.RuneCountInString(text)
}

// IsDashScopeTTSHost reports whether host belongs to Alibaba Cloud Model Studio / Qianwen MaaS.
func IsDashScopeTTSHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if idx := strings.IndexByte(h, ':'); idx >= 0 {
		h = h[:idx]
	}
	switch h {
	case "maas.qianwenaiapi.com", "maas.qwencloudapi.com",
		"dashscope.aliyuncs.com", "dashscope-intl.aliyuncs.com":
		return true
	}
	return strings.HasSuffix(h, ".maas.aliyuncs.com") ||
		strings.HasSuffix(h, ".qianwenaiapi.com") ||
		strings.HasSuffix(h, ".qwencloudapi.com")
}

// IsDashScopeAudio31TTSModel reports whether model uses Alibaba Cloud Model
// Studio's CosyVoice / Qwen-Audio 3.x SpeechSynthesizer HTTP protocol rather
// than the legacy multimodal-generation endpoint.
func IsDashScopeAudio31TTSModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" || strings.Contains(m, "realtime") {
		return false
	}
	return (strings.HasPrefix(m, "qwen-audio-3.") && strings.Contains(m, "tts")) ||
		strings.HasPrefix(m, "cosyvoice")
}

// IsDashScopeQwenTTSModel reports whether model is a non-realtime Qwen TTS model
// served through DashScope's native TTS HTTP APIs.
func IsDashScopeQwenTTSModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" || strings.Contains(m, "realtime") {
		return false
	}
	return (strings.Contains(m, "qwen") && strings.Contains(m, "tts")) ||
		strings.HasPrefix(m, "cosyvoice")
}

// IsDashScopeTTSAccount reports whether an account + resolved upstream model should
// translate OpenAI /v1/audio/speech into DashScope's native TTS HTTP API.
func IsDashScopeTTSAccount(account *Account, upstreamModel string) bool {
	if account == nil || !IsDashScopeQwenTTSModel(upstreamModel) {
		return false
	}
	rawBase := strings.TrimSpace(account.GetOpenAIFormatBaseURL())
	if rawBase == "" {
		return false
	}
	u, err := url.Parse(rawBase)
	if err != nil {
		return false
	}
	return IsDashScopeTTSHost(u.Host)
}

// BuildDashScopeTTSURL derives the legacy DashScope multimodal-generation URL from
// an account's base_url (e.g. https://maas.qianwenaiapi.com/compatible-mode/v1).
func BuildDashScopeTTSURL(baseURL string) (string, error) {
	return BuildDashScopeTTSURLForModel(baseURL, "")
}

// BuildDashScopeTTSURLForModel derives the appropriate DashScope native TTS URL
// for upstreamModel (SpeechSynthesizer for Qwen-Audio 3.x / CosyVoice, and
// multimodal-generation for legacy Qwen3-TTS).
func BuildDashScopeTTSURLForModel(baseURL, upstreamModel string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid dashscope base_url")
	}
	if IsDashScopeAudio31TTSModel(upstreamModel) {
		u.Path = dashScopeSpeechSynthesizerPath
	} else {
		u.Path = dashScopeTTSPath
	}
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// BuildOpenAIAudioSpeechURL builds the standard OpenAI-compatible /v1/audio/speech URL.
func BuildOpenAIAudioSpeechURL(base string) string {
	return buildOpenAIEndpointURL(base, "/v1/audio/speech")
}

// NormalizeQwenTTSVoice maps common OpenAI voice aliases to legacy Qwen3-TTS presets
// while passing through built-in Qwen voices and user-enrolled custom voice_ids verbatim.
func NormalizeQwenTTSVoice(voice string) string {
	trimmed := strings.TrimSpace(voice)
	if trimmed == "" {
		return dashScopeTTSDefaultVoice
	}
	if mapped, ok := openAIVoiceToQwenPresetVoice[strings.ToLower(trimmed)]; ok {
		return mapped
	}
	return trimmed
}

// NormalizeQwenTTSVoiceForModel maps OpenAI and legacy Qwen3 preset aliases to
// voices supported by upstreamModel, while passing custom voice_ids through verbatim.
func NormalizeQwenTTSVoiceForModel(voice, upstreamModel string) string {
	if !IsDashScopeAudio31TTSModel(upstreamModel) {
		return NormalizeQwenTTSVoice(voice)
	}
	trimmed := strings.TrimSpace(voice)
	if trimmed == "" {
		return dashScopeAudio31DefaultVoice
	}
	if mapped, ok := openAIAndQwen3VoiceToAudio31Voice[strings.ToLower(trimmed)]; ok {
		return mapped
	}
	return trimmed
}

// TranslateOpenAISpeechToDashScopeTTS translates an OpenAI /v1/audio/speech (or /v1/tts)
// JSON payload into Alibaba Cloud DashScope's native TTS request body (SpeechSynthesizer
// for Qwen-Audio 3.x / CosyVoice, multimodal-generation for legacy Qwen3-TTS).
func TranslateOpenAISpeechToDashScopeTTS(body []byte, upstreamModel string) ([]byte, string, string, error) {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return nil, "", "", errors.New("request body must be a valid JSON object")
	}
	text := ExtractTTSInputText(body)
	if text == "" {
		return nil, "", "", errors.New("input text is required")
	}
	isAudio31 := IsDashScopeAudio31TTSModel(upstreamModel)
	voice := NormalizeQwenTTSVoiceForModel(gjson.GetBytes(body, "voice").String(), upstreamModel)

	inputObj := map[string]any{
		"text":  text,
		"voice": voice,
	}
	if lang := strings.TrimSpace(gjson.GetBytes(body, "language_type").String()); lang != "" {
		inputObj["language_type"] = lang
	}
	if instructions := strings.TrimSpace(firstNonEmptyString(
		gjson.GetBytes(body, "instructions").String(),
		gjson.GetBytes(body, "instruction").String(),
	)); instructions != "" {
		if isAudio31 {
			inputObj["instruction"] = instructions
		} else {
			inputObj["instructions"] = instructions
		}
	}

	respFormat := strings.ToLower(strings.TrimSpace(firstNonEmptyString(
		gjson.GetBytes(body, "response_format").String(),
		gjson.GetBytes(body, "format").String(),
	)))
	params := map[string]any{}
	if respFormat != "" {
		if isAudio31 {
			inputObj["format"] = respFormat
		} else {
			params["format"] = respFormat
		}
	}
	if sr := gjson.GetBytes(body, "sample_rate"); sr.Exists() && sr.Int() > 0 {
		if isAudio31 {
			inputObj["sample_rate"] = sr.Int()
		} else {
			params["sample_rate"] = sr.Int()
		}
	}
	if speed := gjson.GetBytes(body, "speed"); speed.Exists() && speed.Float() > 0 {
		params["speech_rate"] = speed.Float()
	}

	payload := map[string]any{
		"model": upstreamModel,
		"input": inputObj,
	}
	if len(params) > 0 {
		payload["parameters"] = params
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, "", "", err
	}
	return encoded, text, respFormat, nil
}

func audioContentTypeForFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "mp3", "mpeg":
		return "audio/mpeg"
	case "wav":
		return "audio/wav"
	case "pcm":
		return "audio/pcm"
	case "opus":
		return "audio/opus"
	case "aac":
		return "audio/aac"
	case "flac":
		return "audio/flac"
	default:
		return "audio/wav"
	}
}

// ForwardOpenAIAudioSpeech forwards OpenAI-compatible TTS requests (/v1/audio/speech
// or /v1/tts) to any OpenAI-gateway-family account. For Alibaba Cloud DashScope /
// Qianwen MaaS accounts serving Qwen TTS models, it automatically adapts to the
// native multimodal-generation/generation protocol and returns standard binary audio.
const upstreamRawRejectionContextKey = "sub2api_upstream_raw_rejection"

// UpstreamRawRejection preserves the raw HTTP status and body returned by an upstream
// provider before any gateway error adapter wraps or rewrites the client response.
type UpstreamRawRejection struct {
	StatusCode int
	RawBody    []byte
}

func RecordUpstreamRawRejection(c *gin.Context, statusCode int, rawBody []byte) {
	if c == nil {
		return
	}
	c.Set(upstreamRawRejectionContextKey, UpstreamRawRejection{
		StatusCode: statusCode,
		RawBody:    append([]byte(nil), rawBody...),
	})
}

func ClearUpstreamRawRejection(c *gin.Context) {
	if c == nil || c.Keys == nil {
		return
	}
	delete(c.Keys, upstreamRawRejectionContextKey)
}

func GetUpstreamRawRejection(c *gin.Context) (UpstreamRawRejection, bool) {
	if c == nil {
		return UpstreamRawRejection{}, false
	}
	v, ok := c.Get(upstreamRawRejectionContextKey)
	if !ok {
		return UpstreamRawRejection{}, false
	}
	rej, ok := v.(UpstreamRawRejection)
	return rej, ok
}

func (s *OpenAIGatewayService) ForwardOpenAIAudioSpeech(
	ctx context.Context,
	c *gin.Context,
	account *Account,
	body []byte,
	defaultMappedModel string,
) (*OpenAIForwardResult, error) {
	startTime := time.Now()

	originalModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	if originalModel == "" {
		writeOpenAIEmbeddingsError(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return nil, fmt.Errorf("missing model in request")
	}
	inputText := ExtractTTSInputText(body)
	if inputText == "" {
		writeOpenAIEmbeddingsError(c, http.StatusBadRequest, "invalid_request_error", "input is required")
		return nil, fmt.Errorf("missing input text in request")
	}

	billingModel := resolveOpenAIForwardModel(account, originalModel, defaultMappedModel)
	upstreamModel := normalizeOpenAIModelForUpstream(account, billingModel)
	SetOpsUpstreamModel(c, upstreamModel)

	apiKey := strings.TrimSpace(account.GetOpenAIProtocolAPIKey())
	if apiKey == "" {
		return nil, fmt.Errorf("account %d missing api_key", account.ID)
	}
	baseURL := account.GetOpenAIFormatBaseURL()
	if baseURL == "" {
		if account.IsMultiProtocolAPIKey() {
			return nil, fmt.Errorf("account %d has no openai audio base url", account.ID)
		}
		baseURL = "https://api.openai.com"
	}
	validatedURL, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid base_url: %w", err)
	}

	useDashScope := IsDashScopeTTSAccount(account, upstreamModel)
	var targetURL string
	var upstreamBody []byte
	var requestedFormat string
	if useDashScope {
		targetURL, err = BuildDashScopeTTSURLForModel(validatedURL, upstreamModel)
		if err != nil {
			return nil, err
		}
		upstreamBody, inputText, requestedFormat, err = TranslateOpenAISpeechToDashScopeTTS(body, upstreamModel)
		if err != nil {
			writeOpenAIEmbeddingsError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			return nil, err
		}
	} else {
		targetURL = BuildOpenAIAudioSpeechURL(validatedURL)
		upstreamBody = body
		// Normalize /v1/tts "text" field to standard OpenAI "input" when absent.
		if !gjson.GetBytes(upstreamBody, "input").Exists() {
			if patched, patchErr := sjson.SetBytes(upstreamBody, "input", inputText); patchErr == nil {
				upstreamBody = patched
			}
		}
		if upstreamModel != originalModel {
			upstreamBody = ReplaceModelInBody(upstreamBody, upstreamModel)
		}
		requestedFormat = strings.ToLower(strings.TrimSpace(gjson.GetBytes(upstreamBody, "response_format").String()))
	}

	logger.L().Debug("openai audio speech: forwarding",
		zap.Int64("account_id", account.ID),
		zap.String("original_model", originalModel),
		zap.String("billing_model", billingModel),
		zap.String("upstream_model", upstreamModel),
		zap.Bool("dashscope_native", useDashScope),
	)

	upstreamCtx, releaseUpstreamCtx := detachUpstreamContext(ctx)
	upstreamReq, err := http.NewRequestWithContext(upstreamCtx, http.MethodPost, targetURL, bytes.NewReader(upstreamBody))
	releaseUpstreamCtx()
	if err != nil {
		return nil, fmt.Errorf("build upstream request: %w", err)
	}
	upstreamReq = upstreamReq.WithContext(WithHTTPUpstreamProfile(upstreamReq.Context(), HTTPUpstreamProfileOpenAI))
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("Authorization", "Bearer "+apiKey)
	if useDashScope {
		upstreamReq.Header.Set("Accept", "application/json, audio/*")
	} else {
		upstreamReq.Header.Set("Accept", "audio/*, application/octet-stream, application/json")
	}
	if customUA := account.GetOpenAIUserAgent(); customUA != "" {
		upstreamReq.Header.Set("user-agent", customUA)
	}
	account.ApplyHeaderOverrides(upstreamReq.Context(), upstreamReq.Header)

	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	started := time.Now()
	resp, err := s.doOpenAIModelUpstream(upstreamReq, proxyURL, account)
	SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(started).Milliseconds())
	if err != nil {
		safeErr := sanitizeUpstreamErrorMessage(err.Error())
		setOpsUpstreamError(c, 0, safeErr, "")
		appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
			ProxyID:            opsUpstreamProxyID(account),
			ProxyName:          opsUpstreamProxyName(account),
			Platform:           account.Platform,
			AccountID:          account.ID,
			AccountName:        account.Name,
			UpstreamStatusCode: 0,
			Kind:               "request_error",
			Message:            safeErr,
		})
		writeOpenAIEmbeddingsError(c, http.StatusBadGateway, "upstream_error", "Upstream request failed")
		return nil, fmt.Errorf("upstream request failed: %s", safeErr)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		respBody := s.readUpstreamErrorBody(resp)
		RecordUpstreamRawRejection(c, resp.StatusCode, respBody)
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(respBody))
		if failure := newHiddenUpstreamBalanceFailure(ctx, c, s.rateLimitService, account, resp.StatusCode, resp.Header, respBody, upstreamModel); failure != nil {
			return nil, failure
		}
		upstreamMsg := sanitizeUpstreamErrorMessage(strings.TrimSpace(extractUpstreamErrorMessage(respBody)))
		if s.shouldFailoverOpenAIUpstreamResponse(account, resp.StatusCode, upstreamMsg, respBody) {
			shouldDisable := s.handleOpenAIAccountUpstreamError(ctx, account, resp.StatusCode, resp.Header, respBody, upstreamModel)
			retryableOnSameAccount := !shouldDisable && account.IsPoolMode() && account.IsPoolModeRetryableStatus(resp.StatusCode)
			if isOpenAIHTTPUpstreamAccessStateError(resp.StatusCode, upstreamMsg, respBody) {
				return nil, newOpenAIUpstreamFailoverError(account, resp.StatusCode, resp.Header, respBody, upstreamMsg, retryableOnSameAccount)
			}
			return nil, &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: respBody, RetryableOnSameAccount: retryableOnSameAccount}
		}
		writeOpenAIEmbeddingsUpstreamResponse(c, resp, respBody, s.responseHeaderFilter)
		return nil, fmt.Errorf("upstream returned status %d", resp.StatusCode)
	}

	respBody, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		if !errors.Is(err, ErrUpstreamResponseBodyTooLarge) {
			writeOpenAIEmbeddingsError(c, http.StatusBadGateway, "api_error", "Failed to read upstream response")
		}
		return nil, fmt.Errorf("read upstream body: %w", err)
	}

	upstreamReqID := firstNonEmptyString(resp.Header.Get("x-request-id"), resp.Header.Get("request-id"))
	billableChars := 0
	if useDashScope {
		audioBytes, audioContentType, reportedChars, parseErr := s.extractDashScopeTTSAudio(ctx, account, proxyURL, resp.Header.Get("Content-Type"), respBody, requestedFormat)
		if parseErr != nil {
			writeOpenAIEmbeddingsError(c, http.StatusBadGateway, "upstream_error", parseErr.Error())
			return nil, parseErr
		}
		if upstreamReqID == "" && gjson.ValidBytes(respBody) {
			upstreamReqID = strings.TrimSpace(gjson.GetBytes(respBody, "request_id").String())
		}
		if reportedChars > 0 {
			billableChars = reportedChars
			c.Header("X-Sub2-Char-Source", "upstream")
		} else {
			billableChars = CountQwenTTSBillableChars(inputText)
			c.Header("X-Sub2-Char-Source", "local")
		}
		c.Header("X-Sub2-Billed-Chars", strconv.Itoa(billableChars))
		writeAudioSpeechBinaryResponse(c, resp.Header, audioContentType, audioBytes, s.responseHeaderFilter)
	} else {
		ct := resp.Header.Get("Content-Type")
		if strings.TrimSpace(ct) == "" {
			ct = audioContentTypeForFormat(requestedFormat)
		}
		billableChars = CountGenericTTSBillableChars(inputText)
		c.Header("X-Sub2-Char-Source", "local")
		c.Header("X-Sub2-Billed-Chars", strconv.Itoa(billableChars))
		writeAudioSpeechBinaryResponse(c, resp.Header, ct, respBody, s.responseHeaderFilter)
	}

	var audioUsage *AudioUsage
	if billableChars > 0 {
		audioUsage = &AudioUsage{
			Mode:            "tts",
			DurationOrUnits: float64(billableChars) / 1e6,
		}
	}

	return &OpenAIForwardResult{
		RequestID:       StableGrokAudioBillingRequestID(upstreamReqID),
		UpstreamHeaders: resp.Header,
		Model:           originalModel,
		BillingModel:    billingModel,
		UpstreamModel:   upstreamModel,
		Stream:          false,
		Duration:        time.Since(startTime),
		AudioUsage:      audioUsage,
	}, nil
}

func (s *OpenAIGatewayService) extractDashScopeTTSAudio(
	ctx context.Context,
	account *Account,
	proxyURL string,
	contentType string,
	respBody []byte,
	requestedFormat string,
) ([]byte, string, int, error) {
	lowerCT := strings.ToLower(strings.TrimSpace(contentType))
	if strings.HasPrefix(lowerCT, "audio/") || strings.HasPrefix(lowerCT, "application/octet-stream") {
		return respBody, contentType, 0, nil
	}
	if !gjson.ValidBytes(respBody) {
		return nil, "", 0, errors.New("upstream returned non-JSON, non-audio TTS response")
	}
	if errCode := strings.TrimSpace(gjson.GetBytes(respBody, "code").String()); errCode != "" {
		msg := strings.TrimSpace(gjson.GetBytes(respBody, "message").String())
		if msg == "" {
			msg = errCode
		}
		return nil, "", 0, fmt.Errorf("upstream TTS error (%s): %s", errCode, sanitizeUpstreamErrorMessage(msg))
	}

	reportedChars := int(gjson.GetBytes(respBody, "usage.characters").Int())
	if b64 := strings.TrimSpace(gjson.GetBytes(respBody, "output.audio.data").String()); b64 != "" {
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, "", reportedChars, fmt.Errorf("invalid base64 audio payload from upstream")
		}
		return raw, audioContentTypeForFormat(requestedFormat), reportedChars, nil
	}

	audioURL := strings.TrimSpace(gjson.GetBytes(respBody, "output.audio.url").String())
	if audioURL == "" {
		return nil, "", reportedChars, errors.New("upstream TTS response missing audio data and url")
	}
	parsedURL, err := url.Parse(audioURL)
	if err != nil || (parsedURL.Scheme != "https" && parsedURL.Scheme != "http") || parsedURL.Host == "" {
		return nil, "", reportedChars, errors.New("upstream returned invalid audio download url")
	}
	if _, err := s.validateUpstreamBaseURL(audioURL); err != nil {
		return nil, "", reportedChars, fmt.Errorf("audio download url blocked by policy: %w", err)
	}

	downloadCtx, release := detachUpstreamContext(ctx)
	defer release()
	dlReq, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(downloadCtx), http.MethodGet, audioURL, nil)
	if err != nil {
		return nil, "", reportedChars, fmt.Errorf("failed to build audio download request: %w", err)
	}
	dlResp, err := s.httpUpstream.Do(dlReq, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		return nil, "", reportedChars, fmt.Errorf("failed to fetch generated audio artifact: %s", sanitizeUpstreamErrorMessage(err.Error()))
	}
	defer func() { _ = dlResp.Body.Close() }()
	if dlResp.StatusCode != http.StatusOK {
		return nil, "", reportedChars, fmt.Errorf("audio artifact download returned status %d", dlResp.StatusCode)
	}
	limited := io.LimitReader(dlResp.Body, dashScopeTTSMaxDownloadSize+1)
	audioBytes, err := io.ReadAll(limited)
	if err != nil {
		return nil, "", reportedChars, fmt.Errorf("failed to read generated audio artifact")
	}
	if len(audioBytes) > dashScopeTTSMaxDownloadSize {
		return nil, "", reportedChars, errors.New("generated audio artifact exceeds size limit")
	}
	dlCT := strings.TrimSpace(dlResp.Header.Get("Content-Type"))
	if dlCT == "" || strings.HasPrefix(strings.ToLower(dlCT), "application/octet-stream") {
		dlCT = audioContentTypeForFormat(requestedFormat)
	}
	return audioBytes, dlCT, reportedChars, nil
}

func writeAudioSpeechBinaryResponse(c *gin.Context, upstreamHeaders http.Header, contentType string, data []byte, filter *responseheaders.CompiledHeaderFilter) {
	if c == nil || c.Writer.Written() {
		return
	}
	if upstreamHeaders != nil {
		responseheaders.WriteFilteredHeaders(c.Writer.Header(), upstreamHeaders, filter)
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = "audio/mpeg"
	}
	c.Writer.Header().Set("Content-Type", contentType)
	c.Writer.Header().Del("Content-Length")
	c.Writer.WriteHeader(http.StatusOK)
	_, _ = c.Writer.Write(data)
}

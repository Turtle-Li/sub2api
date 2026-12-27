package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const kieBGMProviderID = "kie_suno"
const kieMinimumCredits = 12.0

// kieDefaultFallbackPriceUSD is the fallback retail price per Suno generation
// when a group has no explicit channel model pricing card ($0.06 upstream cost × 1.80, +80% markup).
const kieDefaultFallbackPriceUSD = 0.108

var errKieBGMBusy = errors.New("kie.ai BGM 暂无可用账号或余额不足")
var errKieBGMUnknown = errors.New("kie.ai BGM 提交结果待确认，未自动重试")

type BGMTake struct {
	AudioBytes []byte
	MimeType   string
	DurationMS int
	Model      string
	Title      string
}

type kieAccountSource interface {
	ListSchedulable(context.Context) ([]Account, error)
	GetByID(context.Context, int64) (*Account, error)
}

type KieSunoBGMProvider struct {
	accounts   kieAccountSource
	slots      CanvasBGMStore
	api, audio *http.Client
}

func NewKieSunoBGMProvider(accounts AccountRepository, slots CanvasBGMStore) *KieSunoBGMProvider {
	return &KieSunoBGMProvider{accounts: accounts, slots: slots, api: kieAPIClient, audio: museReferenceHTTP}
}

var kieAPIClient = &http.Client{Transport: museReferenceHTTP.Transport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (p *KieSunoBGMProvider) ID() string { return kieBGMProviderID }

var kieSunoVersionModelRE = regexp.MustCompile(`^suno-v([0-9]+(?:[.-][0-9]+)?)(?:-(mini|wild))?$`)

func isKieSunoAccount(a *Account) bool {
	return a != nil && a.Extra["bgm_provider"] == kieBGMProviderID
}

func resolveDefaultKieSunoUpstream(modelID string) string {
	id := strings.ToLower(strings.TrimSpace(modelID))
	switch id {
	case "suno-v6.1", "suno-v6-1":
		return "V6_1"
	case "suno-v6.1-wild", "suno-v6-1-wild":
		return "V6_1_WILD"
	case "suno-v6":
		return "V6"
	case "suno-v6-wild":
		return "V6_WILD"
	case "suno-v6-mini":
		return "V6_MINI"
	case "suno-v5.5", "suno-v5-5":
		return "V5_5"
	case "suno-v5":
		return "V5"
	}
	if m := kieSunoVersionModelRE.FindStringSubmatch(id); len(m) == 3 {
		ver := strings.NewReplacer(".", "_", "-", "_").Replace(m[1])
		if m[2] != "" {
			return "V" + ver + "_" + strings.ToUpper(m[2])
		}
		return "V" + ver
	}
	return ""
}

func extractRawKieModelMapping(a *Account) (entries map[string]string, hasWildcard bool) {
	if a == nil {
		return nil, false
	}
	entries = map[string]string{}
	add := func(k, v string) {
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if k == "*" {
			hasWildcard = true
			return
		}
		if k == "" || v == "" || isKieImageModel(k) || IsBatchImageModel(k) {
			return
		}
		entries[k] = v
	}
	switch m := a.Credentials["model_mapping"].(type) {
	case map[string]any:
		for k, v := range m {
			if s, ok := v.(string); ok {
				add(k, s)
			}
		}
	case map[string]string:
		for k, v := range m {
			add(k, v)
		}
	}
	return entries, hasWildcard
}

// isKieSunoUnrestricted reports whether the Kie.ai account allows all Suno models
// (i.e. no explicit Suno model_mapping allowlist, empty map, wildcard "*", or
// image-only mapping entries).
func isKieSunoUnrestricted(a *Account) bool {
	if !isKieSunoAccount(a) {
		return false
	}
	entries, hasWildcard := extractRawKieModelMapping(a)
	return hasWildcard || len(entries) == 0
}

func kieModelMap(a *Account) map[string]string {
	// An explicit non-wildcard Suno map is an allowlist; unrestricted ("allow all")
	// accounts expose our curated flagship model (Suno V6.1) only, avoiding redundant
	// legacy versions or same-price variants unless explicitly allowlisted by admin.
	entries, hasWildcard := extractRawKieModelMapping(a)
	if len(entries) > 0 && !hasWildcard {
		return entries
	}
	models := map[string]string{}
	if v, _ := a.Extra["bgm_default_model"].(string); strings.TrimSpace(v) != "" {
		up := strings.TrimSpace(v)
		switch strings.ToUpper(up) {
		case "V6_1":
			models["suno-v6.1"] = up
		case "V6_MINI":
			models["suno-v6-mini"] = up
		default:
			models["suno-v6"] = up
		}
		return models
	}
	models["suno-v6.1"] = "V6_1"
	return models
}

// kieUpstreamModel resolves the upstream Suno model string for a requested model ID.
// Unrestricted ("allow all") accounts can route any recognized Suno model (such as
// site-allowlisted models or legacy suno-v6 callers) without exposing them by default.
func kieUpstreamModel(a *Account, modelID string) string {
	id := strings.ToLower(strings.TrimSpace(modelID))
	if id == "" {
		return ""
	}
	if mapped := kieModelMap(a)[id]; mapped != "" {
		return mapped
	}
	if isKieSunoUnrestricted(a) {
		return resolveDefaultKieSunoUpstream(id)
	}
	return ""
}

func formatKieSunoModelName(upstream string) string {
	clean := strings.TrimSpace(upstream)
	if clean == "" {
		return "Suno"
	}
	switch strings.ToUpper(clean) {
	case "V6_1":
		return "Suno V6.1"
	case "V6_1_WILD":
		return "Suno V6.1 Wild"
	case "V6":
		return "Suno V6"
	case "V6_WILD":
		return "Suno V6 Wild"
	case "V6_MINI":
		return "Suno V6 Mini"
	case "V5_5":
		return "Suno V5.5"
	default:
		return "Suno " + strings.ReplaceAll(clean, "_", " ")
	}
}

func (p *KieSunoBGMProvider) eligible(ctx context.Context) ([]Account, error) {
	if p == nil || p.accounts == nil {
		return nil, nil
	}
	var as []Account
	var err error
	if source, ok := p.accounts.(interface {
		ListSchedulableKieBGM(context.Context) ([]Account, error)
	}); ok {
		as, err = source.ListSchedulableKieBGM(ctx)
	} else {
		as, err = p.accounts.ListSchedulable(ctx)
	}
	if err != nil {
		return nil, err
	}
	out := make([]Account, 0, len(as))
	for _, a := range as {
		if isKieSunoAccount(&a) && a.IsSchedulable() && a.Concurrency > 0 && a.GetCredential("api_key") != "" {
			if _, err := kieBaseURL(&a); err == nil {
				out = append(out, a)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (p *KieSunoBGMProvider) CatalogModels(ctx context.Context) []AudioStudioModel {
	return p.CatalogModelsWithAllowlist(ctx, nil)
}

// CatalogModelsWithAllowlist builds the visible Kie.ai Suno model catalog.
// When siteAllowlist is non-empty, only explicitly allowlisted models supported by
// eligible accounts are exposed (including allowlisted models on "allow all" keys).
// When siteAllowlist is empty, legacy suno-v6 and unpriced suno-v6-mini are hidden
// once suno-v6.1 is available so users only see the flagship model by default.
func (p *KieSunoBGMProvider) CatalogModelsWithAllowlist(ctx context.Context, siteAllowlist []string) []AudioStudioModel {
	as, _ := p.eligible(ctx)
	allowSet := make(map[string]struct{}, len(siteAllowlist))
	for _, raw := range siteAllowlist {
		if id := strings.ToLower(strings.TrimSpace(raw)); id != "" {
			allowSet[id] = struct{}{}
		}
	}
	seen := map[string]bool{}
	out := []AudioStudioModel{}
	addModel := func(id, upstream string) {
		if id == "" || upstream == "" || seen[id] {
			return
		}
		if len(allowSet) > 0 {
			if _, ok := allowSet[id]; !ok {
				return
			}
		}
		out = append(out, AudioStudioModel{ID: id, Name: formatKieSunoModelName(upstream), Provider: p.ID(), PricePerRequest: kieDefaultFallbackPriceUSD, Currency: "USD"})
		seen[id] = true
	}
	for i := range as {
		a := &as[i]
		for id, upstream := range kieModelMap(a) {
			addModel(id, upstream)
		}
		if len(allowSet) > 0 {
			for id := range allowSet {
				if upstream := kieUpstreamModel(a, id); upstream != "" {
					addModel(id, upstream)
				}
			}
		}
	}
	if len(allowSet) == 0 && seen["suno-v6.1"] && (seen["suno-v6"] || seen["suno-v6-mini"]) {
		filtered := make([]AudioStudioModel, 0, len(out))
		for _, m := range out {
			if m.ID == "suno-v6" || m.ID == "suno-v6-mini" {
				continue
			}
			filtered = append(filtered, m)
		}
		out = filtered
	}
	sortByPriority(out, bgmDefaultPriority, func(m AudioStudioModel) string { return m.ID }, func(m AudioStudioModel) bool { return m.Recommended })
	return out
}

func kieBaseURL(a *Account) (string, error) {
	u := strings.TrimRight(strings.TrimSpace(a.GetCredential("base_url")), "/")
	if u == "" {
		u = "https://api.kie.ai"
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed == nil || parsed.Scheme != "https" || parsed.RawQuery != "" || parsed.Fragment != "" || validateMuseReferenceURL(parsed) != nil {
		return "", errors.New("kie.ai 账号的 HTTPS 地址无效")
	}
	return u, nil
}

type kieEnvelope struct {
	Code              int             `json:"code"`
	Data              json.RawMessage `json:"data"`
	explicitRejection bool
}

func kieRequest(ctx context.Context, client *http.Client, a *Account, method, endpoint string, body any) (httpCode int, result kieEnvelope, err error) {
	base, err := kieBaseURL(a)
	if err != nil {
		return 0, result, err
	}
	var input io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return 0, result, e
		}
		input = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+endpoint, input)
	if err != nil {
		return 0, result, errors.New("kie.ai request invalid")
	}
	key := strings.TrimSpace(a.GetCredential("api_key"))
	if key == "" {
		return 0, result, errors.New("kie.ai 账号未配置密钥")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, result, errors.New("kie.ai transport unavailable")
	}
	defer func() { _ = resp.Body.Close() }()
	const limit = 1 << 20
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if readErr != nil || len(raw) > limit || json.Unmarshal(raw, &result) != nil {
		return resp.StatusCode, result, errors.New("kie.ai returned malformed response")
	}
	if method == http.MethodPost {
		var fields map[string]any
		if !utf8.Valid(raw) || json.Unmarshal(raw, &fields) != nil || fields == nil || ambiguousReceiptJSON(gjson.ParseBytes(raw), 0) {
			return resp.StatusCode, result, errKieBGMUnknown
		}
		// An HTTP refusal cannot override a successful/unknown business code.
		_, hasCode := fields["code"]
		refused := kieExplicitRejection(result.Code) && (resp.StatusCode == http.StatusOK || kieExplicitRejection(resp.StatusCode))
		if !hasCode && result.Code == 0 && kieExplicitRejection(resp.StatusCode) {
			if detail, ok := fields["error"].(map[string]any); ok {
				message, _ := detail["message"].(string)
				refused = strings.TrimSpace(message) != ""
			}
			for _, key := range []string{"msg", "message", "error", "detail"} {
				if v, ok := fields[key].(string); ok && strings.TrimSpace(v) != "" {
					refused = true
				}
			}
		}
		result.explicitRejection = refused && !kieTaskEvidence(fields)
	}
	return resp.StatusCode, result, nil
}

func kieTaskEvidence(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		for key, child := range x {
			switch strings.ToLower(key) {
			case "success", "accepted", "queued", "processing", "created", "running", "pending":
				if kieAffirmativeOrUnknownFlag(child) {
					return true
				}
			case "taskid", "task_id", "jobid", "job_id", "id", "audiourl", "audio_url":
				if child != nil && child != "" {
					return true
				}
			case "status", "state", "message", "msg", "error", "detail":
				if text, ok := child.(string); ok && text != "" && isCCAmbiguousOrAcceptedText(text) {
					return true
				}
			}
			if kieTaskEvidence(child) {
				return true
			}
		}
	case []any:
		for _, child := range x {
			if kieTaskEvidence(child) {
				return true
			}
		}
	}
	return false
}

// kieAffirmativeOrUnknownFlag fails closed on truthy, case-insensitive truthy,
// or non-empty ambiguous acceptance flags so contradictory receipts never rotate.
func kieAffirmativeOrUnknownFlag(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		lower := strings.ToLower(strings.TrimSpace(x))
		return lower != "" && lower != "false" && lower != "0" && lower != "no"
	case float64:
		return x != 0
	default:
		return true
	}
}

func kieCredits(ctx context.Context, client *http.Client, a *Account) (float64, error) {
	code, env, err := kieRequest(ctx, client, a, http.MethodGet, "/api/v1/chat/credit", nil)
	if err != nil || code != 200 || env.Code != 200 {
		return 0, errors.New("kie.ai 余额查询失败")
	}
	var credits *float64
	if json.Unmarshal(env.Data, &credits) != nil || credits == nil || *credits < 0 || math.IsNaN(*credits) || math.IsInf(*credits, 0) {
		return 0, errors.New("kie.ai 返回了无效余额")
	}
	return *credits, nil
}

func kieExplicitRejection(code int) bool {
	switch code {
	case 400, 401, 402, 403, 404, 422, 429, 455:
		return true
	}
	return false
}

func (p *KieSunoBGMProvider) Submit(ctx context.Context, r BGMGenerationRequest) (string, error) {
	as, err := p.eligible(ctx)
	if err != nil {
		return "", err
	}
	for i := range as {
		a := &as[i]
		model := kieUpstreamModel(a, r.Model)
		if model == "" || !containsAccountID(r.accounts, a.ID) {
			continue
		}
		if p.slots != nil && r.assetID != "" {
			ok, e := p.slots.TryBGMAccount(ctx, r.assetID, a.ID, a.Concurrency)
			if e != nil {
				return "", e
			}
			if !ok {
				continue
			}
		}
		credits, e := kieCredits(ctx, p.api, a)
		if e != nil || credits < kieMinimumCredits {
			continue
		}
		style, negative := bgmPromptStyle(r)
		prompt := r.Prompt
		if r.Lyrics != "" && !r.Instrumental {
			prompt = r.Lyrics
		}
		// This is the provisioned legacy Suno contract. Do not retry a paid POST
		// through any other account/endpoint after an ambiguous response.
		callback, _ := a.Extra["bgm_callback_url"].(string)
		if u, e := url.Parse(callback); e != nil || u.Scheme != "https" || validateMuseReferenceURL(u) != nil {
			callback = "https://example.com/sub2-bgm-callback"
		}
		body := map[string]any{"customMode": true, "instrumental": r.Instrumental, "model": model, "style": style,
			"title": firstBGMRuneString(r.Title, 80), "prompt": prompt, "negativeTags": negative, "callBackUrl": callback}
		if !r.Instrumental && r.VocalGender != "" {
			body["vocalGender"] = r.VocalGender
		}
		if r.DurationSec >= 10 {
			body["duration"] = r.DurationSec
		}
		code, env, e := kieRequest(ctx, p.api, a, http.MethodPost, "/api/v1/generate", body)
		if e == nil && env.explicitRejection {
			continue
		}
		if e != nil || code != 200 || env.Code != 200 {
			return "", errKieBGMUnknown
		}
		var d struct {
			TaskID string `json:"taskId"`
		}
		if json.Unmarshal(env.Data, &d) != nil || strings.TrimSpace(d.TaskID) == "" || len(d.TaskID) > 200 {
			return "", errKieBGMUnknown
		}
		return fmt.Sprintf("%d:%s", a.ID, d.TaskID), nil
	}
	return "", errKieBGMBusy
}

func containsAccountID(ids []int64, id int64) bool {
	if ids == nil {
		return true
	}
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

func (p *KieSunoBGMProvider) Poll(ctx context.Context, ref string) (BGMTaskStatus, error) {
	return p.pollTakes(ctx, ref, 2)
}

func (p *KieSunoBGMProvider) pollTakes(ctx context.Context, ref string, takeLimit int) (BGMTaskStatus, error) {
	aID, task, ok := strings.Cut(ref, ":")
	id, err := strconv.ParseInt(aID, 10, 64)
	if !ok || err != nil || id <= 0 || task == "" {
		return BGMTaskStatus{}, errors.New("invalid Suno task reference")
	}
	a, err := p.accounts.GetByID(ctx, id)
	if err != nil || !isKieSunoAccount(a) {
		return BGMTaskStatus{}, errors.New("suno task account unavailable")
	}
	code, env, err := kieRequest(ctx, p.api, a, http.MethodGet, "/api/v1/generate/record-info?taskId="+url.QueryEscape(task), nil)
	if err != nil || code != 200 || env.Code != 200 {
		return BGMTaskStatus{}, errors.New("kie.ai task status temporarily unavailable")
	}
	var d struct {
		Status   string `json:"status"`
		Response struct {
			SunoData []struct {
				AudioURL string  `json:"audioUrl"`
				Duration float64 `json:"duration"`
				Model    string  `json:"modelName"`
				Title    string  `json:"title"`
			} `json:"sunoData"`
		} `json:"response"`
	}
	if json.Unmarshal(env.Data, &d) != nil {
		return BGMTaskStatus{}, errors.New("invalid Suno task status")
	}
	switch d.Status {
	case "PENDING", "TEXT_SUCCESS", "FIRST_SUCCESS", "PROCESSING":
		return BGMTaskStatus{Status: CanvasAudioStatusProcessing}, nil
	case "SUCCESS":
		out := BGMTaskStatus{Status: CanvasAudioStatusCompleted}
		seen := map[string]bool{}
		var unavailable bool
		takes := d.Response.SunoData
		if takeLimit == 1 && len(takes) > 1 {
			// Private single orders must not fetch or promote B even if A
			// is unavailable; B is outside this delivery contract.
			takes = takes[:1]
		}
		for _, t := range takes {
			if t.AudioURL == "" || seen[t.AudioURL] {
				continue
			}
			seen[t.AudioURL] = true
			data, e := downloadKieTake(ctx, p.audio, t.AudioURL)
			if e != nil {
				if errors.Is(e, errKieTakeUnavailable) {
					unavailable = true
				}
				continue
			}
			duration := 0
			if t.Duration > 0 && t.Duration <= 3600 {
				duration = int(math.Round(t.Duration * 1000))
			}
			out.Takes = append(out.Takes, BGMTake{AudioBytes: data, MimeType: "audio/mpeg", DurationMS: duration, Model: t.Model, Title: t.Title})
			if len(out.Takes) == takeLimit {
				break
			}
		}
		if unavailable && len(out.Takes) < takeLimit {
			return BGMTaskStatus{}, errKieTakeUnavailable
		}
		if len(out.Takes) == 0 && takeLimit == 1 {
			return BGMTaskStatus{Status: CanvasAudioStatusFailed, ErrorMessage: "Kie.ai 没有返回可用的 MP3"}, nil
		}
		return out, nil
	case "CREATE_TASK_FAILED", "GENERATE_AUDIO_FAILED", "CALLBACK_EXCEPTION", "SENSITIVE_WORD_ERROR", "FAILED", "ERROR", "CANCELED", "CANCELLED":
		return BGMTaskStatus{Status: CanvasAudioStatusFailed, ErrorMessage: "Kie.ai BGM 生成失败（" + d.Status + "）"}, nil
	default:
		return BGMTaskStatus{}, errors.New("unrecognized Suno task status")
	}
}

var errKieTakeUnavailable = errors.New("kie.ai audio temporarily unavailable")

func downloadKieTake(ctx context.Context, client *http.Client, raw string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil || validateMuseReferenceURL(req.URL) != nil {
		return nil, ErrAudioAssetUnsupportedMedia
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errKieTakeUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		return nil, errKieTakeUnavailable
	}
	if resp.ContentLength > AudioStudioMaxGeneratedBytes {
		return nil, ErrAudioAssetTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, AudioStudioMaxGeneratedBytes+1))
	if err != nil {
		return nil, errKieTakeUnavailable
	}
	if len(data) > AudioStudioMaxGeneratedBytes {
		return nil, ErrAudioAssetTooLarge
	}
	if !canvasrender.LooksLikeMP3(data) {
		return nil, ErrAudioAssetUnsupportedMedia
	}
	return data, nil
}

func (s *AccountTestService) testKieSunoBGM(c *gin.Context, a *Account) error {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	s.sendEvent(c, TestEvent{Type: "test_start", Model: "suno-v6"})
	credits, err := kieCredits(c.Request.Context(), kieAPIClient, a)
	if err != nil {
		return s.sendErrorAndEnd(c, err.Error())
	}
	msg := fmt.Sprintf("Kie.ai Suno BGM 连通正常，当前余额：%.1f credits（约可生成 %.0f 次）", credits, math.Floor(credits/kieMinimumCredits))
	if credits < kieMinimumCredits {
		msg += "；余额不足预警"
	}
	s.sendEvent(c, TestEvent{Type: "content", Text: msg})
	s.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	return nil
}

// GoogleLyriaBGMProvider reserves the extension point without advertising an
// unconfigured engine or silently redirecting a paid Suno request.
type GoogleLyriaBGMProvider struct{}

func (GoogleLyriaBGMProvider) ID() string { return "google_lyria" }
func (GoogleLyriaBGMProvider) CatalogModels(context.Context) []AudioStudioModel {
	return []AudioStudioModel{}
}
func (GoogleLyriaBGMProvider) Submit(context.Context, BGMGenerationRequest) (string, error) {
	return "", ErrBGMProviderNotConfigured
}
func (GoogleLyriaBGMProvider) Poll(context.Context, string) (BGMTaskStatus, error) {
	return BGMTaskStatus{}, ErrBGMProviderNotConfigured
}

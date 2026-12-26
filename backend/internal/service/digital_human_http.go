package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

var dhClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var dhJobID = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9._-]{0,159}$`)
var dhSHA256Pattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)

// Allowlist of fixed non-sensitive provider error codes permitted in logs.
var dhAllowedLogErrorCodes = map[string]struct{}{
	"COLAB_DH_BOOT_503":                 {},
	"COLAB_DH_BOOT_TIMEOUT":             {},
	"COLAB_DH_COOLDOWN":                 {},
	"COLAB_DH_DISABLED":                 {},
	"COLAB_DH_LOW_BALANCE":              {},
	"COLAB_DH_BACKPRESSURE":             {},
	"COLAB_DH_WORKER_ERROR":             {},
	"COLAB_DH_OUTPUT_INVALID":           {},
	"COLAB_DH_INVALID_REQUEST":          {},
	"COLAB_DH_DUPLICATE":                {},
	"COLAB_DH_TIMEOUT":                  {},
	"COLAB_DH_CANCELLED":                {},
	"COLAB_DH_DOWNLOAD_ERROR":           {},
	"COLAB_DH_INFER_ERROR":              {},
	"COLAB_DH_MUX_ERROR":                {},
	"COLAB_DH_UPLOAD_ERROR":             {},
	"MODAL_DEADLINE_EXCEEDED":           {},
	"MODAL_JOB_LOST":                    {},
	"MODAL_INPUT_CANCELLED":             {},
	"MODAL_EXECUTION_ERROR":             {},
	"MODAL_STATE_UNAVAILABLE":           {},
	"MODAL_PIPELINE_UNAVAILABLE":        {},
	"MODAL_ARTIFACT_INVALID":            {},
	"MODAL_SUBMIT_FAILED":               {},
	"MODAL_QUERY_UNAVAILABLE":           {},
	"MODAL_CUDA_ERROR":                  {},
	"MODAL_SUBPROCESS_TIMEOUT":          {},
	"MODAL_SUBPROCESS_FAILED":           {},
	"MODAL_NO_FACE_DETECTED":            {},
	"MODAL_FFMPEG_FAILED":               {},
	"MODAL_WEIGHTS_NOT_READY":           {},
	dhPostUploadFailure:                 {},
	"UNAUTHORIZED":                      {},
	"FORBIDDEN":                         {},
	"RATE_LIMITED":                      {},
	"OVERLOADED":                        {},
	"TIMEOUT":                           {},
	"BAD_REQUEST":                       {},
	"REALISTIC_HUMAN_VIDEO_NOT_ALLOWED": {},
	"INVALID_INPUT":                     {},
	"INVALID_REQUEST":                   {},
	"INTERNAL_ERROR":                    {},
	"SERVICE_UNAVAILABLE":               {},
	"BAD_GATEWAY":                       {},
	"GATEWAY_TIMEOUT":                   {},
	"QUOTA_EXCEEDED":                    {},
	"NOT_FOUND":                         {},
	"AUDIT_REJECTED":                    {},
	"CREDIT_INSUFFICIENT":               {},
	"VIDU_FAILED":                       {},
}

type dhAdapter struct {
	cfg                           *config.DigitalHumanConfig
	name                          string
	enabled                       bool
	engine                        DigitalHumanEngine // empty for dual-engine workers
	timeout, cooldown             time.Duration
	pollInterval, transientBudget time.Duration
	loadColabToken                imageUpscaleAPIKeyLoader
	run                           func(*dhAdapter, context.Context, DigitalHumanRequest) (*DigitalHumanResult, error)
}

func dhColabTokenLoader(c config.DigitalHumanConfig) imageUpscaleAPIKeyLoader {
	if strings.TrimSpace(c.ColabToken) != "" {
		return nil
	}
	socket := strings.TrimSpace(c.ColabAgentSocket)
	ref := strings.TrimSpace(c.ColabTokenVaultRef)
	if socket == "" || ref == "" {
		return nil
	}
	return newImageUpscaleVaultLoader(socket, ref)
}

func dhProviders(c config.DigitalHumanConfig) map[string]DigitalHumanProvider {
	colabLoader := dhColabTokenLoader(c)
	colab := c.ColabEnabled && c.ColabBaseURL != "" && (c.ColabToken != "" || colabLoader != nil)
	rh := hasAnyRunningHubRoute(c)
	sec := func(n int) time.Duration { return time.Duration(n) * time.Second }
	viduTimeout, viduCooldown, viduPollMs := c.ViduTimeoutSeconds, c.ViduCooldownSeconds, c.ViduPollIntervalMillis
	if viduTimeout <= 0 {
		viduTimeout = 900
	}
	if viduCooldown <= 0 {
		viduCooldown = 60
	}
	if viduPollMs <= 0 {
		viduPollMs = 4000
	}
	heygenPollMs := c.HeyGenPollIntervalMillis
	if heygenPollMs <= 0 {
		heygenPollMs = 4000
	}
	providers := map[string]DigitalHumanProvider{}
	for _, a := range []*dhAdapter{
		{&c, "colab_l4", colab, DigitalHumanLatentSync, sec(c.ColabRequestTimeoutSeconds), sec(c.ColabL4CooldownSeconds), 0, 0, colabLoader, (*dhAdapter).colab},
		{&c, "colab_big", colab, DigitalHumanInfiniteTalk, sec(c.ColabRequestTimeoutSeconds), sec(c.ColabBigCooldownSeconds), 0, 0, colabLoader, (*dhAdapter).colab},
		{&c, "modal", c.ModalEnabled && c.ModalEndpointURL != "" && c.ModalToken != "", "", sec(c.ModalTimeoutSeconds), sec(c.ModalCooldownSeconds), 0, 0, nil, (*dhAdapter).modal},
		{&c, "runninghub", rh, "", sec(c.RunningHubTimeoutSeconds), sec(c.RunningHubCooldownSeconds), 0, 0, nil, (*dhAdapter).runningHub},
		{&c, "ppio", c.PPIOEnabled && c.PPIOEndpointURL != "" && c.PPIOAPIKey != "", "", sec(c.PPIOTimeoutSeconds), sec(c.PPIOCooldownSeconds), 0, 0, nil, (*dhAdapter).ppio},
		{&c, "heygen", heygenReady(c), DigitalHumanHeyGenAvatar6, sec(c.HeyGenTimeoutSeconds), sec(c.HeyGenCooldownSeconds), time.Duration(heygenPollMs) * time.Millisecond, 10 * time.Minute, nil, (*dhAdapter).heygen},
		{&c, "vidu", c.ViduEnabled && c.ViduBaseURL != "" && strings.TrimSpace(c.ViduAPIKey) != "", DigitalHumanViduS3, sec(viduTimeout), sec(viduCooldown), time.Duration(viduPollMs) * time.Millisecond, 10 * time.Minute, nil, (*dhAdapter).vidu},
		{&c, "ai302", c.AI302Enabled && c.AI302BaseURL != "" && c.AI302APIKey != "", DigitalHumanInfiniteTalk, sec(c.AI302TimeoutSeconds), 0, 0, 0, nil, (*dhAdapter).ai302},
	} {
		providers[a.name] = a
	}
	return providers
}

func (a *dhAdapter) Name() string  { return a.name }
func (a *dhAdapter) Enabled() bool { return a.cfg.Enabled && a.enabled }
func (a *dhAdapter) SupportsEngine(e DigitalHumanEngine) bool {
	if e == DigitalHumanViduS3 || e == DigitalHumanHeyGenAvatar6 {
		return a.engine == e
	}
	return (e == DigitalHumanLatentSync || e == DigitalHumanInfiniteTalk) && (a.engine == "" || a.engine == e)
}
func (a *dhAdapter) Execute(ctx context.Context, r DigitalHumanRequest) (*DigitalHumanResult, error) {
	if !a.Enabled() {
		return nil, a.refusal("DISABLED")
	}
	if !a.SupportsEngine(r.Engine) {
		return nil, &DigitalHumanError{Provider: a.name, Code: "INVALID_ENGINE"}
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	return a.run(a, ctx, r)
}

func (a *dhAdapter) refusal(code string) *DigitalHumanError {
	return &DigitalHumanError{Provider: a.name, Code: code, RetryableNextProvider: true, CooldownHint: a.cooldown}
}

func (a *dhAdapter) failure(code, id string) *DigitalHumanError {
	return &DigitalHumanError{Provider: a.name, Code: code, ExternalJobID: id, UncertainPaidSubmission: a.name != "colab_l4" && a.name != "colab_big"}
}

type dhResponse struct {
	body         []byte
	status       int
	location, id string
}

// Only provider job identifiers are retained, never response messages or URLs.
func (a *dhAdapter) safeID(raw string, dynamic ...string) string {
	if !dhJobID.MatchString(raw) {
		return ""
	}
	c := a.cfg
	for _, secret := range append([]string{c.TokyoIngestSecret, c.ColabToken, c.ModalToken, c.RunningHubAPIKey, c.PPIOAPIKey, c.AI302APIKey, c.ViduAPIKey, c.HeyGenAPIKey}, dynamic...) {
		if secret != "" && strings.Contains(raw, secret) {
			return ""
		}
	}
	return raw
}

type dhIDs struct {
	ID        string `json:"id"`
	TaskID    string `json:"taskId"`
	Task      string `json:"task_id"`
	JobID     string `json:"job_id"`
	RequestID string `json:"request_id"`
}

func (ids dhIDs) first() string {
	for _, v := range []string{ids.TaskID, ids.Task, ids.JobID, ids.ID, ids.RequestID} {
		if v != "" {
			return v
		}
	}
	return ""
}

func (a *dhAdapter) safeErrorCode(body []byte, _ ...string) string {
	if len(body) == 0 || len(body) > 1<<20 {
		return ""
	}
	var reply struct {
		Code      string `json:"code"`
		ErrorCode string `json:"error_code"`
		Error     struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return ""
	}
	for _, raw := range []string{reply.Code, reply.ErrorCode, reply.Error.Code} {
		upper := strings.ToUpper(strings.TrimSpace(raw))
		if upper == "" {
			continue
		}
		if _, ok := dhAllowedLogErrorCodes[upper]; ok {
			return upper
		}
		return "OTHER"
	}
	return ""
}

func dhTransportErrorKind(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline"
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return "dial"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	return "transport"
}

// A nonempty acceptedID marks every subsequent call as observation only. A
// transport error after writing a paid POST is ambiguous, even without an ID.
func (a *dhAdapter) call(ctx context.Context, endpoint, token string, payload any, acceptedID string) (dhResponse, error) {
	var out dhResponse
	method := http.MethodGet
	var reader io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return out, &DigitalHumanError{Code: "INVALID_INPUT", Provider: a.name}
		}
		method = http.MethodPost
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return out, a.failure("INVALID_ENDPOINT", acceptedID)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := dhClient.Do(req)
	if err != nil {
		slog.Warn("digital_human.provider_transport_error",
			"provider", a.name,
			"method", method,
			"err_kind", dhTransportErrorKind(err),
			"has_receipt", acceptedID != "",
		)
		var op *net.OpError
		if acceptedID == "" && errors.As(err, &op) && op.Op == "dial" && ctx.Err() == nil {
			return out, a.refusal("UNREACHABLE")
		}
		return out, a.failure("TRANSPORT_ERROR", acceptedID)
	}
	defer func() { _ = resp.Body.Close() }()
	const limit = 1 << 20
	out.status, out.location = resp.StatusCode, resp.Header.Get("Location")
	out.body, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return out, a.failure("TRANSPORT_ERROR", acceptedID)
	}
	if len(out.body) > limit {
		return out, a.failure("INVALID_RESPONSE", acceptedID)
	}
	var envelope struct {
		dhIDs
		Data json.RawMessage `json:"data"`
	}
	parseErr := json.Unmarshal(out.body, &envelope)
	raw := envelope.first()
	if len(envelope.Data) > 0 && envelope.Data[0] == '{' {
		var nested dhIDs
		if e := json.Unmarshal(envelope.Data, &nested); e != nil {
			parseErr = e
		}
		if nested.first() != "" {
			raw = nested.first()
		}
	}
	out.id = a.safeID(raw, token)
	if acceptedID != "" {
		out.id = acceptedID
	}
	if out.status < 200 || out.status >= 300 {
		slog.Warn("digital_human.provider_http_error",
			"provider", a.name,
			"method", method,
			"status", out.status,
			"upstream_code", a.safeErrorCode(out.body, token),
			"has_receipt", acceptedID != "" || out.id != "",
		)
		// A receipt overrides even a conflicting capacity status. A malformed
		// structured receipt cannot safely be interpreted as a refusal either.
		if acceptedID == "" && raw == "" && out.location == "" && (parseErr == nil || !bytes.HasPrefix(bytes.TrimSpace(out.body), []byte("{"))) {
			ct := strings.ToLower(resp.Header.Get("Content-Type"))
			body := bytes.TrimSpace(out.body)
			if a.name == "modal" && (out.status == 500 || out.status == 503) && (ct == "" || strings.HasPrefix(ct, "text/plain")) && len(body) > 0 && !bytes.ContainsAny(body, "{}[]<>") && !bytes.Contains(bytes.ToLower(body), []byte("job_id")) {
				return out, a.refusal("SUBMIT_REJECTED")
			}
			switch out.status {
			case 429:
				return out, a.refusal("429")
			case 503:
				return out, a.refusal("503")
			}
		}
		return out, a.failure("HTTP_ERROR", out.id)
	}
	if parseErr != nil || raw != "" && out.id == "" {
		return out, a.failure("INVALID_RESPONSE", out.id)
	}
	return out, nil
}

func (a *dhAdapter) wait(ctx context.Context, id string, ms int) error {
	timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return a.failure("POLL_TIMEOUT", id)
	case <-timer.C:
		return nil
	}
}

func dhWorkerDeadline(ctx context.Context) int {
	deadline, ok := ctx.Deadline()
	if !ok {
		return 2400
	}
	return clampInt(int(time.Until(deadline).Seconds())-60, 1, 3*3600)
}

func dhWorkerInput(r DigitalHumanRequest) map[string]any {
	b := map[string]any{"engine": r.Engine, "audio_url": r.AudioURL, "video_url": r.VideoURL, "audio_guide_scale": r.AudioGuideScale, "inference_steps": r.InferenceSteps, "fps": r.FPS, "loop_video": r.LoopVideo}
	if r.Engine == DigitalHumanInfiniteTalk {
		b["lora"] = "lightx2v_i2v_r64"
		b["sample_shift"] = 5.0
		b["color_correction_strength"] = 0.0
		b["smooth_anchor"] = true
		b["audio_room_tone_dither"] = true
		if r.CropMode != "" {
			b["crop_mode"] = r.CropMode
			if r.CropMode == "avatar_square" && r.CropYRatio > 0 {
				b["crop_y_ratio"] = r.CropYRatio
			}
		}
		if r.TargetSize != "" {
			b["target_size"] = r.TargetSize
		}
	}
	if r.RequestID != "" {
		b["request_id"] = r.RequestID
	}
	if r.Prompt != "" {
		b["prompt"] = r.Prompt
	}
	if r.OutputPutURL != "" {
		b["output_put_url"] = r.OutputPutURL
	}
	return b
}

func (a *dhAdapter) workerResult(out dhResponse, fallbackOutputURL string) (*DigitalHumanResult, error) {
	var v struct {
		Output     string   `json:"output_url"`
		Duration   float64  `json:"duration_sec"`
		Bytes      int64    `json:"bytes"`
		SHA256     string   `json:"sha256"`
		Infer      int64    `json:"infer_ms"`
		Billed     *float64 `json:"billed_sec"`
		GPU        string   `json:"gpu_name"`
		Worker     string   `json:"worker"`
		WorkerName string   `json:"worker_name"`
		Cold       bool     `json:"cold_start"`
		USD        float64  `json:"estimated_cost_usd"`
		CNY        float64  `json:"estimated_cost_cny"`
	}
	if json.Unmarshal(out.body, &v) != nil {
		return nil, a.failure("INVALID_RESPONSE", out.id)
	}
	output := v.Output
	if output == "" && fallbackOutputURL != "" && (v.Duration > 0 || v.Bytes > 0) {
		output = strings.SplitN(fallbackOutputURL, "?", 2)[0]
	}
	if u, err := url.Parse(output); err == nil && strings.HasPrefix(u.Path, DigitalHumanUploadPrefix) {
		output = u.Scheme + "://" + u.Host + DigitalHumanUploadPrefix + "redacted"
	}
	if !dhMediaURL(output) || a.name == "modal" && v.Billed == nil || v.Billed != nil && (*v.Billed < 0 || *v.Billed > 86400) || math.IsNaN(v.USD) || math.IsInf(v.USD, 0) || v.USD < 0 || v.USD > 1000 || v.Bytes < 0 {
		return nil, a.failure("INVALID_RESPONSE", out.id)
	}
	sha := strings.ToLower(strings.TrimSpace(v.SHA256))
	if sha != "" && !dhSHA256Pattern.MatchString(sha) {
		return nil, a.failure("INVALID_RESPONSE", out.id)
	}
	requireIntegrity := a.name == "colab_l4" || a.name == "colab_big" || a.name == "modal" || fallbackOutputURL != ""
	if requireIntegrity && (v.Bytes <= 0 || !dhSHA256Pattern.MatchString(sha)) {
		return nil, a.failure("INVALID_RESPONSE", out.id)
	}
	res := &DigitalHumanResult{
		OutputURL:        output,
		OutputBytes:      v.Bytes,
		OutputSHA256:     sha,
		ExternalJobID:    out.id,
		DurationSec:      v.Duration,
		InferMs:          v.Infer,
		GPUName:          a.safeRuntimeLabel(v.GPU),
		Worker:           a.safeRuntimeLabel(firstNonEmpty(v.WorkerName, v.Worker)),
		ColdStart:        v.Cold,
		EstimatedCostUSD: v.USD,
		EstimatedCostCNY: v.CNY,
	}
	if v.Billed != nil {
		res.BilledSec = *v.Billed
	}
	return res, nil
}

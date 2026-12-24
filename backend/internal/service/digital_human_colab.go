package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var colabSafeRequestID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

var dhRuntimeLabel = regexp.MustCompile(`^[\pL\pN][\pL\pN ._:()+-]{0,95}$`)

func (a *dhAdapter) safeRuntimeLabel(raw string, dynamic ...string) string {
	raw = strings.TrimSpace(raw)
	if !dhRuntimeLabel.MatchString(raw) {
		return ""
	}
	c := a.cfg
	for _, secret := range append([]string{c.ColabToken, c.ModalToken, c.RunningHubAPIKey, c.PPIOAPIKey, c.AI302APIKey}, dynamic...) {
		if secret != "" && strings.Contains(raw, secret) {
			return ""
		}
	}
	return raw
}

type DigitalHumanColabLiveStatus struct {
	GPUName, WorkerName, Stage string
	ColdStart                  bool
	StartedAt                  *time.Time
}

// ProbeColabActiveRuntime must never call Execute, acquire a slot or follow a
// redirect. Older schedulers have no status endpoint; absence is not a failure.
func (d *DigitalHumanDispatcher) ProbeColabActiveRuntime(ctx context.Context, requestID string) (*DigitalHumanColabLiveStatus, error) {
	c := d.Config()
	if !c.ColabEnabled || c.ColabBaseURL == "" || !colabSafeRequestID.MatchString(requestID) {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	a := &dhAdapter{cfg: &c, loadColabToken: dhColabTokenLoader(c)}
	token, err := a.resolveColabBearer(ctx)
	if err != nil {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.ColabBaseURL, "/")+"/v1/digital-human/status?request_id="+requestID, nil)
	if err != nil {
		return nil, nil
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := dhClient.Do(req)
	if err != nil {
		return nil, nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, nil
	}
	var v struct {
		GPUName                             string `json:"gpu_name"`
		GPU, Machine, Worker, Stage, Status string
		WorkerName                          string          `json:"worker_name"`
		ColdStart                           bool            `json:"cold_start"`
		StartedAt                           json.RawMessage `json:"started_at"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&v) != nil {
		return nil, nil
	}
	out := &DigitalHumanColabLiveStatus{
		GPUName:    a.safeRuntimeLabel(firstNonEmpty(v.GPUName, v.GPU, v.Machine), token),
		WorkerName: a.safeRuntimeLabel(firstNonEmpty(v.WorkerName, v.Worker), token),
		Stage:      a.safeRuntimeLabel(firstNonEmpty(v.Stage, v.Status), token), ColdStart: v.ColdStart,
	}
	var start time.Time
	var unix int64
	if json.Unmarshal(v.StartedAt, &start) == nil && !start.IsZero() {
		out.StartedAt = &start
	} else if json.Unmarshal(v.StartedAt, &unix) == nil && unix > 0 && unix < 1e10 {
		start = time.Unix(unix, 0).UTC()
		out.StartedAt = &start
	}
	return out, nil
}

func colabProtocolExtended(mode string) bool {
	return strings.EqualFold(strings.TrimSpace(mode), "extended")
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (a *dhAdapter) resolveColabBearer(ctx context.Context) (string, error) {
	if tok := strings.TrimSpace(a.cfg.ColabToken); tok != "" {
		return tok, nil
	}
	if a.loadColabToken == nil {
		return "", a.refusal("DISABLED")
	}
	raw, err := a.loadColabToken(ctx)
	if err != nil {
		return "", a.refusal("UNREACHABLE")
	}
	tok := strings.TrimSpace(string(raw))
	for i := range raw {
		raw[i] = 0
	}
	if tok == "" {
		return "", a.refusal("DISABLED")
	}
	return tok, nil
}

func (a *dhAdapter) colab(ctx context.Context, r DigitalHumanRequest) (*DigitalHumanResult, error) {
	extended := colabProtocolExtended(a.cfg.ColabProtocolMode)
	// Both compat and extended colab-video-scheduler LipsyncRequest require a
	// presigned output_put_url; skip cleanly with zero cooldown when absent.
	if strings.TrimSpace(r.OutputPutURL) == "" {
		return nil, &DigitalHumanError{Provider: a.name, Code: "UNSUPPORTED_INPUT", RetryableNextProvider: true}
	}
	if !extended {
		// Compat scheduler also lacks portrait image and avatar_square/target_size support.
		if r.InputKind == DigitalHumanInputPortraitImage || r.CropMode == "avatar_square" || (r.TargetSize != "" && r.TargetSize != DigitalHumanSizeOriginal) {
			return nil, &DigitalHumanError{Provider: a.name, Code: "UNSUPPORTED_INPUT", RetryableNextProvider: true}
		}
	}

	token, err := a.resolveColabBearer(ctx)
	if err != nil {
		return nil, err
	}

	// Enforce colab-video-scheduler LipsyncRequest Pydantic field bounds in both
	// compat and extended modes so valid Go requests never trigger spurious 422s.
	steps := clampInt(r.InferenceSteps, 4, 50)
	scale := clampFloat(r.AudioGuideScale, 1.0, 6.0)
	fps := clampInt(r.FPS, 24, 30)

	// Match colab-video-scheduler LipsyncRequest (Pydantic extra="forbid").
	body := map[string]any{
		"engine":          r.Engine,
		"video_url":       r.VideoURL,
		"audio_url":       r.AudioURL,
		"output_put_url":  r.OutputPutURL,
		"guidance_scale":  scale,
		"inference_steps": steps,
		"fps":             fps,
		"loop_video":      r.LoopVideo,
	}
	if extended {
		body["deadline_sec"] = dhWorkerDeadline(ctx)
	}
	if r.Prompt != "" {
		prompt := r.Prompt
		if len(prompt) > 2000 {
			prompt = prompt[:2000]
		}
		body["prompt"] = prompt
	}
	if r.RequestID != "" && colabSafeRequestID.MatchString(r.RequestID) {
		body["request_id"] = r.RequestID
	}

	switch {
	case a.name == "colab_big" && r.Engine == DigitalHumanInfiniteTalk:
		if extended {
			body["gpu_tier"] = "big_only"
			body["boot_timeout_seconds"] = clampInt(a.cfg.ColabBigBootTimeoutSeconds, 5, 600)
			body["lora"] = "lightx2v_i2v_r64"
			body["sample_shift"] = 5.0
			body["color_correction_strength"] = 0.0
			body["smooth_anchor"] = true
			body["audio_room_tone_dither"] = true
			if r.CropMode != "" {
				body["crop_mode"] = r.CropMode
				if r.CropMode == "avatar_square" && r.CropYRatio > 0 {
					body["crop_y_ratio"] = r.CropYRatio
				}
			}
			if r.TargetSize != "" {
				body["target_size"] = r.TargetSize
			}
		} else {
			chunkSec := a.cfg.ColabChunkSeconds
			if chunkSec == 0 {
				chunkSec = 20
			}
			body["chunk_seconds"] = clampInt(chunkSec, 8, 60)
		}
	case a.name == "colab_l4" && r.Engine == DigitalHumanLatentSync:
		if extended {
			body["gpu_tier"] = "any"
		} else {
			chunkSec := a.cfg.ColabChunkSeconds
			if chunkSec == 0 {
				chunkSec = 20
			}
			body["chunk_seconds"] = clampInt(chunkSec, 8, 60)
			if bundleURL := strings.TrimSpace(a.cfg.ColabLatentSyncBundleURL); bundleURL != "" {
				body["bundle_url"] = bundleURL
				if sum := strings.TrimSpace(a.cfg.ColabLatentSyncBundleSHA256); sum != "" {
					body["bundle_sha256"] = sum
				}
			}
		}
	default:
		return nil, &DigitalHumanError{Provider: a.name, Code: "INVALID_ENGINE"}
	}
	out, err := a.call(ctx, strings.TrimRight(a.cfg.ColabBaseURL, "/")+"/v1/digital-human/lipsync", token, body, "")
	var reply struct {
		Code      string `json:"code"`
		ErrorCode string `json:"error_code"`
		Error     struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if out.id == "" && len(out.body) <= 1<<20 {
		_ = json.Unmarshal(out.body, &reply)
		for _, code := range []string{reply.Code, reply.ErrorCode, reply.Error.Code} {
			switch code {
			case "COLAB_DH_BOOT_503", "COLAB_DH_BOOT_TIMEOUT":
				return nil, a.refusal("BOOT_503")
			case "COLAB_DH_COOLDOWN":
				return nil, a.refusal("COOLDOWN")
			case "COLAB_DH_DISABLED", "COLAB_DH_LOW_BALANCE", "COLAB_DH_BACKPRESSURE":
				return nil, a.refusal("503")
			}
		}
	}
	if err != nil {
		var de *DigitalHumanError
		if errors.As(err, &de) && de.RetryableNextProvider {
			return nil, err
		}
		if out.id == "" {
			if out.status == http.StatusUnprocessableEntity {
				return nil, &DigitalHumanError{Provider: a.name, Code: "UNSUPPORTED_INPUT", RetryableNextProvider: true}
			}
			if out.status == http.StatusUnauthorized || out.status == http.StatusForbidden {
				return nil, a.refusal("COLAB_FAILED")
			}
			// Runtime 5xx/timeout/transport failures may leave a late Colab job
			// still uploading to its assigned output_put_url. Only fail over to
			// Modal/RunningHub when this attempt wrote to an isolated output key
			// (so late Colab uploads cannot overwrite the winning provider's output).
			if r.isolatedOutputAttempt && (out.status == 0 || out.status >= http.StatusInternalServerError || out.status == http.StatusRequestTimeout) {
				return nil, a.refusal("COLAB_FAILED")
			}
		}
		return nil, err
	}
	res, resErr := a.workerResult(out, r.OutputPutURL)
	if res != nil {
		res.GPUName = a.safeRuntimeLabel(res.GPUName, token)
		res.Worker = a.safeRuntimeLabel(res.Worker, token)
	}
	if resErr != nil && out.id == "" && r.isolatedOutputAttempt {
		return nil, a.refusal("COLAB_FAILED")
	}
	return res, resErr
}

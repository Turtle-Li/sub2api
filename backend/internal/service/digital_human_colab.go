package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

var colabSafeRequestID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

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
	if !extended {
		// Live colab-video-scheduler LipsyncRequest requires a video plate and
		// a presigned output_put_url; skip cleanly with zero cooldown so portrait
		// images or non-PUT callers fall through to Modal / RunningHub I2V.
		if r.InputKind == DigitalHumanInputPortraitImage || strings.TrimSpace(r.OutputPutURL) == "" || r.CropMode == "avatar_square" || (r.TargetSize != "" && r.TargetSize != DigitalHumanSizeOriginal) {
			return nil, &DigitalHumanError{Provider: a.name, Code: "UNSUPPORTED_INPUT", RetryableNextProvider: true}
		}
	}

	token, err := a.resolveColabBearer(ctx)
	if err != nil {
		return nil, err
	}

	steps := r.InferenceSteps
	scale := r.AudioGuideScale
	fps := r.FPS
	if !extended {
		steps = clampInt(steps, 4, 50)
		scale = clampFloat(scale, 1.0, 6.0)
		fps = clampInt(fps, 24, 30)
	}

	// Match colab-video-scheduler LipsyncRequest (Pydantic extra="forbid").
	body := map[string]any{
		"engine":          r.Engine,
		"video_url":       r.VideoURL,
		"audio_url":       r.AudioURL,
		"guidance_scale":  scale,
		"inference_steps": steps,
		"fps":             fps,
		"loop_video":      r.LoopVideo,
	}
	if r.OutputPutURL != "" {
		body["output_put_url"] = r.OutputPutURL
	}
	if r.Prompt != "" {
		body["prompt"] = r.Prompt
	}
	if r.RequestID != "" && (extended || colabSafeRequestID.MatchString(r.RequestID)) {
		body["request_id"] = r.RequestID
	}

	switch {
	case a.name == "colab_big" && r.Engine == DigitalHumanInfiniteTalk:
		if extended {
			body["gpu_tier"] = "big_only"
			body["boot_timeout_seconds"] = a.cfg.ColabBigBootTimeoutSeconds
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
			// Self-hosted free Colab has no external billing receipt; allow
			// server/runtime/transport/auth failures to fall through to Modal/RunningHub.
			if out.status == 0 || out.status >= http.StatusInternalServerError || out.status == http.StatusRequestTimeout || out.status == http.StatusUnauthorized || out.status == http.StatusForbidden {
				return nil, a.refusal("COLAB_FAILED")
			}
		}
		return nil, err
	}
	res, resErr := a.workerResult(out, r.OutputPutURL)
	if resErr != nil && out.id == "" {
		return nil, a.refusal("COLAB_FAILED")
	}
	return res, resErr
}

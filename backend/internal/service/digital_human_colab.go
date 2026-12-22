package service

import (
	"context"
	"encoding/json"
	"strings"
)

func (a *dhAdapter) colab(ctx context.Context, r DigitalHumanRequest) (*DigitalHumanResult, error) {
	// Match colab-video-scheduler LipsyncRequest (Pydantic extra="forbid").
	body := map[string]any{
		"engine":          r.Engine,
		"video_url":       r.VideoURL,
		"audio_url":       r.AudioURL,
		"guidance_scale":  r.AudioGuideScale,
		"inference_steps": r.InferenceSteps,
		"fps":             r.FPS,
		"loop_video":      r.LoopVideo,
	}
	if r.OutputPutURL != "" {
		body["output_put_url"] = r.OutputPutURL
	}
	if r.Prompt != "" {
		body["prompt"] = r.Prompt
	}
	if r.RequestID != "" {
		body["request_id"] = r.RequestID
	}
	switch {
	case a.name == "colab_big" && r.Engine == DigitalHumanInfiniteTalk:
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
	case a.name == "colab_l4" && r.Engine == DigitalHumanLatentSync:
		body["gpu_tier"] = "any"
	default:
		return nil, &DigitalHumanError{Provider: a.name, Code: "INVALID_ENGINE"}
	}
	out, err := a.call(ctx, strings.TrimRight(a.cfg.ColabBaseURL, "/")+"/v1/digital-human/lipsync", a.cfg.ColabToken, body, "")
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
		return nil, err
	}
	return a.workerResult(out, r.OutputPutURL)
}

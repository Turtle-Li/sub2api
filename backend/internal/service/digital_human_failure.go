package service

import (
	"context"
	"encoding/json"
	"strings"
)

// Only protocol enums cross the trust boundary. Never persist free-form worker diagnostics.
func dhSafeStage(raw string) string {
	switch stage := strings.ToLower(strings.TrimSpace(raw)); stage {
	case "queue", "submit", "poll", "download", "download_input", "prepare", "boot", "load", "inference", "infer", "generate", "encode", "upload", "upload_output", "stitch", "archive", "settlement", "worker", "runtime", "function", "dispatch", "reconcile",
		"inftalk_init", "inftalk_download_video", "inftalk_download_audio", "inftalk_prep_audio", "inftalk_prep_video",
		"inftalk_inference", "inftalk_mux_output", "inftalk_stage_output", "inftalk_upload_output",
		"latentsync_init", "latentsync_download_video", "latentsync_download_audio", "latentsync_prep_audio", "latentsync_prep_video",
		"latentsync_prep_chunk", "latentsync_inference", "latentsync_stitch_output", "latentsync_mux_output", "latentsync_stage_output", "latentsync_upload_output",
		"gpu_running", "uploading", "remote_worker":
		return stage
	}
	return ""
}
func dhSafeUpstreamCode(raw string) string {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if _, ok := dhAllowedLogErrorCodes[code]; ok {
		return code
	}
	switch code {
	case "HEYGEN_FAILED", "MODAL_UPLOAD_TIMEOUT", "MODAL_FUNCTION_TIMEOUT", "MODAL_UPLOAD_FAILED", "MODAL_DOWNLOAD_TIMEOUT", "MODAL_DOWNLOAD_FAILED", "MODAL_INFERENCE_FAILED", "MODAL_FUNCTION_FAILED", "MODAL_RUNTIME_ERROR", "MODAL_WORKER_ERROR", "MODAL_OOM", "MODAL_LOST", "MODAL_OUTPUT_INVALID", "MODAL_NO_OUTPUT", "MODAL_OUTPUT_MISSING", "MODAL_REMOTE_ERROR", "MODAL_INPUT_INVALID", "MODAL_INVALID_INPUT", "MODAL_GPU_OOM", "MODAL_CUDA_OOM", "MODAL_INTERNAL_ERROR", "MODAL_UPLOAD_ERROR", "MODAL_DOWNLOAD_ERROR", "MODAL_INFERENCE_TIMEOUT", "MODAL_BOOT_TIMEOUT", "MODAL_FUNCTION_ERROR", "MODAL_WORKER_FAILED", "CUDA_OOM", "UPLOAD_TIMEOUT", "DOWNLOAD_TIMEOUT", "NO_OUTPUT":
		return code
	}
	return ""
}
func (a *dhAdapter) terminalFailure(out dhResponse) *DigitalHumanError {
	var v struct {
		Code   string  `json:"error_code"`
		Stage  string  `json:"stage"`
		Billed float64 `json:"billed_sec"`
	}
	_ = json.Unmarshal(out.body, &v)
	code := dhSafeUpstreamCode(v.Code)
	stage := dhSafeStage(v.Stage)
	if stage == "" {
		stage = "worker"
	}
	e := &DigitalHumanError{Provider: a.name, Code: "JOB_ERROR", ExternalJobID: out.id, RefundEligible: true, Stage: stage, UpstreamCode: code}
	if code != "" {
		e.Code = code
	}
	if v.Billed > 0 && v.Billed <= 86400 {
		e.billedSec = v.Billed
	}
	e.normalize()
	return e
}
func (e *DigitalHumanError) normalize() {
	e.Stage = dhSafeStage(e.Stage)
	e.UpstreamCode = dhSafeUpstreamCode(e.UpstreamCode)
	if e.Stage == "" {
		switch {
		case strings.Contains(e.Code, "POLL") || e.ExternalJobID != "":
			e.Stage = "poll"
		case strings.Contains(strings.ToUpper(e.Code), "ARCHIVE"):
			e.Stage = "archive"
		case strings.Contains(strings.ToUpper(e.Code), "SETTLEMENT"):
			e.Stage = "settlement"
		default:
			e.Stage = "submit"
		}
	}
	code := strings.ToUpper(e.Code)
	switch {
	case strings.Contains(code, "INVALID_INPUT"), strings.Contains(code, "INVALID_REQUEST"), code == "UNSUPPORTED_INPUT", code == "BAD_REQUEST", code == "MODAL_NO_FACE_DETECTED", code == "AUDIT_REJECTED", code == "REALISTIC_HUMAN_VIDEO_NOT_ALLOWED":
		e.Category = "user_input"
	case code == "MODAL_SUBMIT_FAILED", code == "MODAL_QUERY_UNAVAILABLE", code == "MODAL_STATE_UNAVAILABLE", code == "MODAL_PIPELINE_UNAVAILABLE", code == "MODAL_WEIGHTS_NOT_READY", code == "COLAB_DH_DUPLICATE",
		code == "CREDIT_INSUFFICIENT", code == "429", code == "503", code == "BOOT_503", code == "SUBMIT_REJECTED", strings.Contains(code, "CAPACITY"), strings.Contains(code, "QUOTA"), strings.Contains(code, "OVERLOAD"), strings.Contains(code, "BACKPRESSURE"), strings.Contains(code, "RATE_LIMIT"), strings.Contains(code, "BUDGET"):
		e.Category = "upstream_capacity"
	case strings.Contains(code, "UPLOAD"), strings.Contains(code, "DOWNLOAD"), strings.Contains(code, "TRANSPORT"), code == "POLL_TIMEOUT", code == "UNREACHABLE", strings.Contains(e.Stage, "upload"), strings.Contains(e.Stage, "download"):
		e.Category = "transfer_network"
	case e.Stage == "settlement", e.Stage == "archive", e.Stage == "stitch", code == "PRESIGN_FAILED", code == "SUBMISSION_PERSIST_FAILED", code == "DIGITAL_HUMAN_FAILED", code == "EXECUTION_EXPIRED", code == "OWNER_LOST":
		e.Category = "our_code"
	default:
		e.Category = "upstream_runtime"
	}
	e.Detail = e.Category + ":" + e.Stage + ":" + e.UpstreamCode
}

type dhFailureKey struct{}

func withDHFailure(ctx context.Context, e *DigitalHumanError) context.Context {
	return context.WithValue(ctx, dhFailureKey{}, *e)
}

// DigitalHumanFailureInfo supplies sanitized columns in the settlement transaction.
func DigitalHumanFailureInfo(ctx context.Context, code string) DigitalHumanError {
	if code == "" {
		return DigitalHumanError{}
	}
	e, _ := ctx.Value(dhFailureKey{}).(DigitalHumanError)
	e.Code = code
	if e.UpstreamCode == "" {
		e.UpstreamCode = dhSafeUpstreamCode(code)
	}
	e.normalize()
	return e
}

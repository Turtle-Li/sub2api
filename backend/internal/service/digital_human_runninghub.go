package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const (
	rhMaxVideoUploadBytes = 120 << 20 // 120 MiB
	rhMaxImageUploadBytes = 20 << 20  // 20 MiB
	rhMaxAudioUploadBytes = 30 << 20  // 30 MiB
	rhUploadRespLimit     = 1 << 20   // 1 MiB
)

type rhRoute struct {
	targetID           string
	visualNodeSpec     string
	visualDefaultField string
	audioNodeSpec      string
	promptNodeSpec     string
	widthNodeSpec      string
	heightNodeSpec     string
	stepsNodeSpec      string
	audioScaleNodeSpec string
	isA1               bool
}

func rhFirstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func rhNormalizedAPIMode(c config.DigitalHumanConfig) string {
	if strings.EqualFold(strings.TrimSpace(c.RunningHubAPIMode), "v2") {
		return "v2"
	}
	return "v1"
}

func rhNormalizedTargetType(c config.DigitalHumanConfig) string {
	if strings.EqualFold(strings.TrimSpace(c.RunningHubTargetType), "ai_app") {
		return "ai_app"
	}
	return "workflow"
}

func hasAnyRunningHubRoute(c config.DigitalHumanConfig) bool {
	if !c.RunningHubEnabled || strings.TrimSpace(c.RunningHubBaseURL) == "" || strings.TrimSpace(c.RunningHubAPIKey) == "" {
		return false
	}
	for _, probe := range []DigitalHumanRequest{
		{Tier: DigitalHumanTierB1, InputKind: DigitalHumanInputPlateVideo},
		{Tier: DigitalHumanTierB1Fast, InputKind: DigitalHumanInputPlateVideo},
		{Tier: DigitalHumanTierB1, InputKind: DigitalHumanInputPortraitImage},
		{Tier: DigitalHumanTierB1Fast, InputKind: DigitalHumanInputPortraitImage},
		{Tier: DigitalHumanTierA1, InputKind: DigitalHumanInputPlateVideo},
	} {
		if _, ok := resolveRunningHubRoute(c, probe); ok {
			return true
		}
	}
	return false
}

func resolveRunningHubRoute(c config.DigitalHumanConfig, r DigitalHumanRequest) (rhRoute, bool) {
	inputKind := strings.ToLower(strings.TrimSpace(r.InputKind))
	if inputKind == "" {
		inputKind = DigitalHumanInputPlateVideo
	}
	switch r.Tier {
	case DigitalHumanTierA1:
		if inputKind != DigitalHumanInputPlateVideo {
			return rhRoute{}, false
		}
		targetID := strings.TrimSpace(c.RunningHubA1WorkflowID)
		visualNode := rhFirstNonEmpty(c.RunningHubA1VideoNodeID, c.RunningHubVideoNodeID)
		audioNode := rhFirstNonEmpty(c.RunningHubA1AudioNodeID, c.RunningHubAudioNodeID)
		if targetID == "" || visualNode == "" || audioNode == "" {
			return rhRoute{}, false
		}
		return rhRoute{
			targetID:           targetID,
			visualNodeSpec:     visualNode,
			visualDefaultField: "video",
			audioNodeSpec:      audioNode,
			isA1:               true,
		}, true

	case DigitalHumanTierB1Fast, DigitalHumanTierB1:
		if inputKind == DigitalHumanInputPortraitImage {
			audioNode := rhFirstNonEmpty(c.RunningHubImageAudioNodeID, c.RunningHubAudioNodeID)
			if audioNode == "" {
				return rhRoute{}, false
			}
			promptNode := rhFirstNonEmpty(c.RunningHubImagePromptNodeID, c.RunningHubPromptNodeID)
			widthNode := rhFirstNonEmpty(c.RunningHubImageWidthNodeID, c.RunningHubWidthNodeID)
			heightNode := rhFirstNonEmpty(c.RunningHubImageHeightNodeID, c.RunningHubHeightNodeID)
			stepsNode := rhFirstNonEmpty(c.RunningHubImageStepsNodeID, c.RunningHubStepsNodeID)
			audioScaleNode := rhFirstNonEmpty(c.RunningHubImageAudioScaleNodeID, c.RunningHubAudioScaleNodeID)
			dedicatedTarget := strings.TrimSpace(c.RunningHubImageWorkflowID)
			if r.Tier == DigitalHumanTierB1Fast {
				dedicatedTarget = rhFirstNonEmpty(c.RunningHubFastImageWorkflowID, c.RunningHubImageWorkflowID)
			}
			imageNode := strings.TrimSpace(c.RunningHubImageNodeID)
			if dedicatedTarget != "" {
				visualNode := rhFirstNonEmpty(imageNode, c.RunningHubVideoNodeID)
				if visualNode == "" {
					return rhRoute{}, false
				}
				return rhRoute{
					targetID:           dedicatedTarget,
					visualNodeSpec:     visualNode,
					visualDefaultField: "image",
					audioNodeSpec:      audioNode,
					promptNodeSpec:     promptNode,
					widthNodeSpec:      widthNode,
					heightNodeSpec:     heightNode,
					stepsNodeSpec:      stepsNode,
					audioScaleNodeSpec: audioScaleNode,
				}, true
			}
			// Fallback to primary workflow ONLY when an explicit image node is configured,
			// preventing single portraits from being fed into a video-only LoadVideo node.
			fallbackTarget := strings.TrimSpace(c.RunningHubWorkflowID)
			if r.Tier == DigitalHumanTierB1Fast {
				fallbackTarget = rhFirstNonEmpty(c.RunningHubFastWorkflowID, c.RunningHubWorkflowID)
			}
			if fallbackTarget == "" || imageNode == "" {
				return rhRoute{}, false
			}
			return rhRoute{
				targetID:           fallbackTarget,
				visualNodeSpec:     imageNode,
				visualDefaultField: "image",
				audioNodeSpec:      audioNode,
				promptNodeSpec:     promptNode,
				widthNodeSpec:      widthNode,
				heightNodeSpec:     heightNode,
				stepsNodeSpec:      stepsNode,
				audioScaleNodeSpec: audioScaleNode,
			}, true
		}

		// Plate video (V2V)
		audioNode := strings.TrimSpace(c.RunningHubAudioNodeID)
		targetID := strings.TrimSpace(c.RunningHubWorkflowID)
		if r.Tier == DigitalHumanTierB1Fast {
			targetID = rhFirstNonEmpty(c.RunningHubFastWorkflowID, c.RunningHubWorkflowID)
		}
		visualNode := strings.TrimSpace(c.RunningHubVideoNodeID)
		if targetID == "" || visualNode == "" || audioNode == "" {
			return rhRoute{}, false
		}
		return rhRoute{
			targetID:           targetID,
			visualNodeSpec:     visualNode,
			visualDefaultField: "video",
			audioNodeSpec:      audioNode,
			promptNodeSpec:     strings.TrimSpace(c.RunningHubPromptNodeID),
			widthNodeSpec:      strings.TrimSpace(c.RunningHubWidthNodeID),
			heightNodeSpec:     strings.TrimSpace(c.RunningHubHeightNodeID),
			stepsNodeSpec:      strings.TrimSpace(c.RunningHubStepsNodeID),
			audioScaleNodeSpec: strings.TrimSpace(c.RunningHubAudioScaleNodeID),
		}, true
	default:
		return rhRoute{}, false
	}
}

func parseRHNodeSpec(spec, defaultField string) (string, string) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return "", ""
	}
	if nodeID, fieldName, ok := strings.Cut(trimmed, ":"); ok {
		nodeID = strings.TrimSpace(nodeID)
		fieldName = strings.TrimSpace(fieldName)
		if fieldName == "" {
			fieldName = defaultField
		}
		return nodeID, fieldName
	}
	return trimmed, defaultField
}

func appendRHNode(nodes []map[string]string, spec, defaultField, value string) []map[string]string {
	if value == "" {
		return nodes
	}
	nodeID, fieldName := parseRHNodeSpec(spec, defaultField)
	if nodeID == "" || fieldName == "" {
		return nodes
	}
	return append(nodes, map[string]string{
		"nodeId":     nodeID,
		"fieldName":  fieldName,
		"fieldValue": value,
	})
}

func buildRunningHubNodes(c config.DigitalHumanConfig, route rhRoute, r DigitalHumanRequest, visualValue, audioValue string) []map[string]string {
	nodes := make([]map[string]string, 0, 10)
	nodes = appendRHNode(nodes, route.visualNodeSpec, route.visualDefaultField, visualValue)
	nodes = appendRHNode(nodes, route.audioNodeSpec, "audio", audioValue)
	if r.Prompt != "" {
		nodes = appendRHNode(nodes, route.promptNodeSpec, "text", r.Prompt)
	}
	if !route.isA1 && r.TargetSize != "" {
		if w, h, ok := strings.Cut(strings.ToLower(r.TargetSize), "x"); ok {
			nodes = appendRHNode(nodes, route.widthNodeSpec, "width", w)
			nodes = appendRHNode(nodes, route.heightNodeSpec, "height", h)
		}
	}
	if r.InferenceSteps > 0 {
		nodes = appendRHNode(nodes, route.stepsNodeSpec, "steps", strconv.Itoa(r.InferenceSteps))
	}
	if !route.isA1 && r.CropMode != "" {
		nodes = appendRHNode(nodes, c.RunningHubCropModeNodeID, "crop_mode", r.CropMode)
	}
	if r.AudioGuideScale > 0 {
		nodes = appendRHNode(nodes, route.audioScaleNodeSpec, "audio_guide_scale", strconv.FormatFloat(r.AudioGuideScale, 'f', -1, 64))
	}
	if r.FPS > 0 {
		nodes = appendRHNode(nodes, c.RunningHubFPSNodeID, "fps", strconv.Itoa(r.FPS))
	}
	return nodes
}

func resolveRunningHubInstanceType(configured, targetSize string) string {
	inst := strings.ToLower(strings.TrimSpace(configured))
	if inst == "" {
		inst = "default"
	}
	if inst == "default" && targetSize != "" {
		if wStr, hStr, ok := strings.Cut(strings.ToLower(strings.TrimSpace(targetSize)), "x"); ok {
			w, errW := strconv.Atoi(strings.TrimSpace(wStr))
			h, errH := strconv.Atoi(strings.TrimSpace(hStr))
			// 480p tiers (480x480=230400, 448x832=372736) run most cost-effectively on 24GB default;
			// 720p HD tiers (720x720=518400, 720x1280=921600) auto-upgrade to 48GB plus to prevent OOM.
			if errW == nil && errH == nil && w > 0 && h > 0 && w*h > 480*864 {
				return "plus"
			}
		}
	}
	return inst
}

func rhCapacityCode(code int, errCode string) string {
	switch code {
	case 416, 605:
		return "INSUFFICIENT_BALANCE"
	case 421, 429, 801, 802:
		return "429"
	case 503:
		return "503"
	}
	switch strings.ToUpper(strings.TrimSpace(errCode)) {
	case "416", "605", "TASK_CREATE_FAILED_BY_NOT_ENOUGH_WALLET", "INSUFFICIENT_BALANCE":
		return "INSUFFICIENT_BALANCE"
	case "421", "429", "TASK_QUEUE_MAXED", "QUEUE_FULL", "RATE_LIMIT", "CONCURRENCY_LIMIT":
		return "429"
	case "503", "SERVICE_UNAVAILABLE", "SERVER_BUSY":
		return "503"
	}
	return ""
}

func rhVideoResultURL(urlStr, fileType string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(fileType)) {
	case "", "mp4", "webm", "mov", "video", "video/mp4", "video/webm", "video/quicktime":
		if dhMediaURL(urlStr) {
			return urlStr, true
		}
	}
	return "", false
}

func rhSafeUploadRef(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" || len(v) > 1024 {
		return "", false
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
		if !dhMediaURL(v) {
			return "", false
		}
	}
	return v, true
}

func rhUploadFilename(role, sourceURL, contentType string) string {
	defaultBase, defaultExt := "plate", ".mp4"
	switch role {
	case "image":
		defaultBase, defaultExt = "portrait", ".png"
	case "audio":
		defaultBase, defaultExt = "audio", ".wav"
	}
	ext := ""
	if u, err := url.Parse(sourceURL); err == nil {
		if candidate := strings.ToLower(path.Ext(u.Path)); len(candidate) >= 2 && len(candidate) <= 6 {
			switch candidate {
			case ".mp4", ".mov", ".webm", ".mkv", ".png", ".jpg", ".jpeg", ".webp", ".wav", ".mp3", ".m4a", ".aac", ".ogg", ".flac":
				ext = candidate
			}
		}
	}
	if ext == "" && contentType != "" {
		if mt, _, err := mime.ParseMediaType(contentType); err == nil {
			switch strings.ToLower(mt) {
			case "video/mp4":
				ext = ".mp4"
			case "video/quicktime":
				ext = ".mov"
			case "video/webm":
				ext = ".webm"
			case "image/png":
				ext = ".png"
			case "image/jpeg":
				ext = ".jpg"
			case "image/webp":
				ext = ".webp"
			case "audio/wav", "audio/x-wav", "audio/wave":
				ext = ".wav"
			case "audio/mpeg", "audio/mp3":
				ext = ".mp3"
			case "audio/mp4", "audio/x-m4a", "audio/aac":
				ext = ".m4a"
			case "audio/ogg":
				ext = ".ogg"
			case "audio/flac":
				ext = ".flac"
			}
		}
	}
	if ext == "" {
		ext = defaultExt
	}
	return defaultBase + ext
}

func (a *dhAdapter) uploadRunningHubMedia(ctx context.Context, apiMode, sourceURL, role string) (string, error) {
	maxBytes := int64(rhMaxVideoUploadBytes)
	switch role {
	case "image":
		maxBytes = rhMaxImageUploadBytes
	case "audio":
		maxBytes = rhMaxAudioUploadBytes
	}
	fetchReq, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}
	fetchResp, err := dhMediaFetch(fetchReq)
	if err != nil {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}
	defer func() { _ = fetchResp.Body.Close() }()
	if fetchResp.StatusCode < 200 || fetchResp.StatusCode >= 300 {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}
	raw, err := io.ReadAll(io.LimitReader(fetchResp.Body, maxBytes+1))
	if err != nil || len(raw) == 0 || int64(len(raw)) > maxBytes {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}

	filename := rhUploadFilename(role, sourceURL, fetchResp.Header.Get("Content-Type"))
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if apiMode == "v1" {
		if err := writer.WriteField("apiKey", a.cfg.RunningHubAPIKey); err != nil {
			return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
		}
		if err := writer.WriteField("fileType", "input"); err != nil {
			return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
		}
	}
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}
	if _, err := part.Write(raw); err != nil {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}
	if err := writer.Close(); err != nil {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}

	base := strings.TrimRight(a.cfg.RunningHubBaseURL, "/")
	endpoint := base + "/task/openapi/upload"
	if apiMode == "v2" {
		endpoint = base + "/openapi/v2/media/upload/binary"
	}
	uploadReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}
	uploadReq.Header.Set("Content-Type", writer.FormDataContentType())
	if apiMode == "v2" {
		uploadReq.Header.Set("Authorization", "Bearer "+a.cfg.RunningHubAPIKey)
	}
	uploadResp, err := dhClient.Do(uploadReq)
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" && ctx.Err() == nil {
			return "", a.refusal("UNREACHABLE")
		}
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}
	defer func() { _ = uploadResp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(uploadResp.Body, rhUploadRespLimit+1))
	if err != nil || len(respBody) > rhUploadRespLimit {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}
	if uploadResp.StatusCode == http.StatusTooManyRequests {
		return "", a.refusal("429")
	}
	if uploadResp.StatusCode == http.StatusServiceUnavailable {
		return "", a.refusal("503")
	}
	if uploadResp.StatusCode < 200 || uploadResp.StatusCode >= 300 {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}

	var parsed struct {
		Code        *int   `json:"code"`
		ErrorCode   string `json:"errorCode"`
		FileName    string `json:"fileName"`
		DownloadURL string `json:"download_url"`
		Data        struct {
			FileName    string `json:"fileName"`
			DownloadURL string `json:"download_url"`
		} `json:"data"`
	}
	if json.Unmarshal(respBody, &parsed) != nil {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}
	code := 0
	if parsed.Code != nil {
		code = *parsed.Code
	}
	if capCode := rhCapacityCode(code, parsed.ErrorCode); capCode != "" {
		return "", a.refusal(capCode)
	}
	if code != 0 || strings.TrimSpace(parsed.ErrorCode) != "" {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}
	candidate := rhFirstNonEmpty(parsed.Data.FileName, parsed.FileName, parsed.Data.DownloadURL, parsed.DownloadURL)
	ref, ok := rhSafeUploadRef(candidate)
	if !ok {
		return "", &DigitalHumanError{Provider: a.name, Code: "UPLOAD_ERROR"}
	}
	return ref, nil
}

// runningHub executes a digital human task on RunningHub via either OpenAPI v1
// (/task/openapi/create or /task/openapi/ai-app/run) or OpenAPI v2
// (/openapi/v2/run/workflow/{id} or /openapi/v2/run/ai-app/{id} + /openapi/v2/query).
func (a *dhAdapter) runningHub(ctx context.Context, r DigitalHumanRequest) (*DigitalHumanResult, error) {
	c := *a.cfg
	route, ok := resolveRunningHubRoute(c, r)
	if !ok {
		// Unconfigured tier/input route is skipped cleanly without triggering cooldown on other routes.
		return nil, &DigitalHumanError{Provider: a.name, Code: "DISABLED", RetryableNextProvider: true}
	}

	apiMode := rhNormalizedAPIMode(c)
	targetType := rhNormalizedTargetType(c)

	visualValue, audioValue := r.VideoURL, r.AudioURL
	if c.RunningHubUploadMedia {
		visualRole := "video"
		if route.visualDefaultField == "image" {
			visualRole = "image"
		}
		var err error
		visualValue, err = a.uploadRunningHubMedia(ctx, apiMode, r.VideoURL, visualRole)
		if err != nil {
			return nil, err
		}
		audioValue, err = a.uploadRunningHubMedia(ctx, apiMode, r.AudioURL, "audio")
		if err != nil {
			return nil, err
		}
	}

	nodes := buildRunningHubNodes(c, route, r, visualValue, audioValue)
	instanceType := resolveRunningHubInstanceType(c.RunningHubInstanceType, r.TargetSize)
	if apiMode == "v2" {
		return a.runningHubV2(ctx, targetType, route.targetID, instanceType, nodes, r.onSubmission)
	}
	return a.runningHubV1(ctx, targetType, route.targetID, instanceType, nodes, r.onSubmission)
}

func (a *dhAdapter) runningHubV1(ctx context.Context, targetType, targetID, instanceType string, nodes []map[string]string, record func(string, string, string) error) (*DigitalHumanResult, error) {
	c := a.cfg
	base := strings.TrimRight(c.RunningHubBaseURL, "/") + "/task/openapi/"
	submitPath := base + "create"
	body := map[string]any{
		"apiKey":       c.RunningHubAPIKey,
		"nodeInfoList": nodes,
	}
	if inst := strings.TrimSpace(instanceType); inst != "" && !strings.EqualFold(inst, "default") {
		body["instanceType"] = inst
	}
	if targetType == "ai_app" {
		submitPath = base + "ai-app/run"
		body["webappId"] = targetID
	} else {
		body["workflowId"] = targetID
	}

	out, err := a.call(ctx, submitPath, "", body, "")
	id := out.id
	if id != "" && !rhMatchingIDs(out.body, id) {
		return nil, a.failure("SUBMIT_ERROR", "")
	}
	if id != "" && record != nil && record(a.name, id, "") != nil {
		return nil, a.failure("RECEIPT_WRITE_ERROR", id)
	}
	if err != nil {
		return nil, err
	}
	var create struct {
		Code *int `json:"code"`
		Data struct {
			TaskID string `json:"taskId"`
		} `json:"data"`
	}
	if json.Unmarshal(out.body, &create) != nil {
		return nil, a.failure("SUBMIT_ERROR", id)
	}
	code := 0
	if create.Code != nil {
		code = *create.Code
	}
	if id == "" && create.Data.TaskID == "" {
		if capCode := rhCapacityCode(code, ""); capCode != "" {
			return nil, a.refusal(capCode)
		}
		return nil, a.failure("SUBMIT_ERROR", "")
	}
	if id == "" || create.Data.TaskID != id || code != 0 {
		return nil, a.failure("SUBMIT_ERROR", id)
	}

	query := map[string]string{"apiKey": c.RunningHubAPIKey, "taskId": id}
	pollOutputsOnly := false
	for {
		if err := a.wait(ctx, id, c.RunningHubPollIntervalMillis); err != nil {
			return nil, err
		}
		if pollOutputsOnly {
			res, pending, err := a.pollRunningHubV1Outputs(ctx, base, query, id)
			if err != nil {
				return nil, err
			}
			if pending {
				continue
			}
			return res, nil
		}

		out, err = a.call(ctx, base+"status", "", query, id)
		if err != nil {
			// RunningHub marked /task/openapi/status deprecated; fall back cleanly to /outputs polling on 404/410.
			if out.status == http.StatusNotFound || out.status == http.StatusGone {
				pollOutputsOnly = true
				res, pending, outErr := a.pollRunningHubV1Outputs(ctx, base, query, id)
				if outErr != nil {
					return nil, outErr
				}
				if pending {
					continue
				}
				return res, nil
			}
			return nil, err
		}
		var status struct {
			Code int    `json:"code"`
			Data string `json:"data"`
		}
		if !rhMatchingIDs(out.body, id) || json.Unmarshal(out.body, &status) != nil || status.Code != 0 {
			return nil, a.failure("POLL_ERROR", id)
		}
		switch strings.ToUpper(strings.TrimSpace(status.Data)) {
		case "RUNNING", "QUEUED", "CREATE", "PENDING":
			continue
		case "SUCCESS":
		default:
			return nil, a.failure("JOB_ERROR", id)
		}
		break
	}

	res, pending, err := a.pollRunningHubV1Outputs(ctx, base, query, id)
	if err != nil {
		return nil, err
	}
	if pending {
		return nil, a.failure("INVALID_OUTPUT", id)
	}
	return res, nil
}

func (a *dhAdapter) pollRunningHubV1Outputs(ctx context.Context, base string, query map[string]string, id string) (*DigitalHumanResult, bool, error) {
	out, err := a.call(ctx, base+"outputs", "", query, id)
	if err != nil {
		return nil, false, err
	}
	var outputs struct {
		ErrorCode string `json:"errorCode"`
		Status    string `json:"status"`
		Code      int    `json:"code"`
		Data      []struct {
			URL  string `json:"fileUrl"`
			Type string `json:"fileType"`
		} `json:"data"`
	}
	if !rhMatchingIDs(out.body, id) || json.Unmarshal(out.body, &outputs) != nil {
		return nil, false, a.failure("INVALID_OUTPUT", id)
	}
	// RunningHub /task/openapi/outputs returns 804 (running) or 813 (queued) while still in flight.
	if outputs.Code == 804 || outputs.Code == 813 {
		return nil, true, nil
	}
	if outputs.Code != 0 || rhHasError(outputs.ErrorCode) || (outputs.Status != "" && !strings.EqualFold(outputs.Status, "SUCCESS")) {
		return nil, false, a.failure("JOB_ERROR", id)
	}
	for _, file := range outputs.Data {
		if u, ok := rhVideoResultURL(file.URL, file.Type); ok {
			return &DigitalHumanResult{ExternalJobID: id, OutputURL: u}, false, nil
		}
	}
	return nil, false, a.failure("INVALID_OUTPUT", id)
}

func (a *dhAdapter) runningHubV2(ctx context.Context, targetType, targetID, instanceType string, nodes []map[string]string, record func(string, string, string) error) (*DigitalHumanResult, error) {
	c := a.cfg
	base := strings.TrimRight(c.RunningHubBaseURL, "/") + "/openapi/v2/"
	submitPath := base + "run/workflow/" + url.PathEscape(targetID)
	if targetType == "ai_app" {
		submitPath = base + "run/ai-app/" + url.PathEscape(targetID)
	}
	body := map[string]any{
		"nodeInfoList": nodes,
	}
	if inst := strings.TrimSpace(instanceType); inst != "" && !strings.EqualFold(inst, "default") {
		body["instanceType"] = inst
	}

	out, err := a.call(ctx, submitPath, c.RunningHubAPIKey, body, "")
	id := out.id
	if id != "" && !rhMatchingIDs(out.body, id) {
		return nil, a.failure("SUBMIT_ERROR", "")
	}
	if id != "" && record != nil && record(a.name, id, "") != nil {
		return nil, a.failure("RECEIPT_WRITE_ERROR", id)
	}
	if err != nil {
		return nil, err
	}

	type rhV2SubmitData struct {
		TaskID    string `json:"taskId"`
		Status    string `json:"status"`
		ErrorCode string `json:"errorCode"`
	}
	var submit struct {
		Code      *int            `json:"code"`
		TaskID    string          `json:"taskId"`
		Status    string          `json:"status"`
		ErrorCode string          `json:"errorCode"`
		Data      json.RawMessage `json:"data"`
	}
	if json.Unmarshal(out.body, &submit) != nil {
		return nil, a.failure("SUBMIT_ERROR", id)
	}
	var nested rhV2SubmitData
	if len(submit.Data) > 0 && submit.Data[0] == '{' {
		if json.Unmarshal(submit.Data, &nested) != nil {
			return nil, a.failure("SUBMIT_ERROR", id)
		}
	}
	code := 0
	if submit.Code != nil {
		code = *submit.Code
	}
	errCode := rhFirstNonEmpty(nested.ErrorCode, submit.ErrorCode)
	respTaskID := rhFirstNonEmpty(nested.TaskID, submit.TaskID)
	if id == "" && respTaskID == "" {
		if capCode := rhCapacityCode(code, errCode); capCode != "" {
			return nil, a.refusal(capCode)
		}
		return nil, a.failure("SUBMIT_ERROR", "")
	}
	if id == "" || respTaskID != id || code != 0 || rhHasError(errCode) {
		return nil, a.failure("SUBMIT_ERROR", id)
	}

	for {
		if err := a.wait(ctx, id, c.RunningHubPollIntervalMillis); err != nil {
			return nil, err
		}
		snap, err := a.queryRunningHubV2Once(ctx, id)
		if err != nil {
			return nil, err
		}
		switch snap.State {
		case RunningHubTaskStateRunning:
			continue
		case RunningHubTaskStateSuccess:
			return &DigitalHumanResult{ExternalJobID: id, OutputURL: snap.OutputURL}, nil
		default:
			return nil, a.failure("JOB_ERROR", id)
		}
	}
}

func rhRawScalarString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if dec.Decode(&n) == nil {
		return n.String()
	}
	return ""
}

// ProbeRunningHubAccount performs a read-only zero-cost call to RunningHub's
// /uc/openapi/accountStatus endpoint to verify API key connectivity and coin balance.
func (d *DigitalHumanDispatcher) ProbeRunningHubAccount(ctx context.Context) (*RunningHubAccountStatus, error) {
	if d == nil {
		return nil, &DigitalHumanError{Provider: "runninghub", Code: "DISABLED"}
	}
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if !c.Enabled || !c.RunningHubEnabled || strings.TrimSpace(c.RunningHubBaseURL) == "" || strings.TrimSpace(c.RunningHubAPIKey) == "" {
		return nil, &DigitalHumanError{Provider: "runninghub", Code: "DISABLED"}
	}
	adapter := &dhAdapter{cfg: &c, name: "runninghub"}
	endpoint := strings.TrimRight(c.RunningHubBaseURL, "/") + "/uc/openapi/accountStatus"
	out, err := adapter.call(ctx, endpoint, c.RunningHubAPIKey, map[string]string{"apikey": c.RunningHubAPIKey}, "")
	if err != nil {
		var de *DigitalHumanError
		if errors.As(err, &de) {
			return nil, &DigitalHumanError{Provider: "runninghub", Code: de.Code}
		}
		return nil, &DigitalHumanError{Provider: "runninghub", Code: "ACCOUNT_PROBE_ERROR"}
	}
	var parsed struct {
		Code *int `json:"code"`
		Data struct {
			RemainCoins       json.RawMessage `json:"remainCoins"`
			CurrentTaskCounts json.RawMessage `json:"currentTaskCounts"`
			RemainMoney       json.RawMessage `json:"remainMoney"`
			Currency          json.RawMessage `json:"currency"`
			APIType           json.RawMessage `json:"apiType"`
			RemainPoint       json.RawMessage `json:"remainPoint"`
		} `json:"data"`
	}
	if json.Unmarshal(out.body, &parsed) != nil || (parsed.Code != nil && *parsed.Code != 0) {
		return nil, &DigitalHumanError{Provider: "runninghub", Code: "ACCOUNT_PROBE_ERROR"}
	}
	return &RunningHubAccountStatus{
		RemainCoins:       rhRawScalarString(parsed.Data.RemainCoins),
		CurrentTaskCounts: rhRawScalarString(parsed.Data.CurrentTaskCounts),
		RemainMoney:       rhRawScalarString(parsed.Data.RemainMoney),
		Currency:          rhRawScalarString(parsed.Data.Currency),
		APIType:           rhRawScalarString(parsed.Data.APIType),
		RemainPoint:       rhRawScalarString(parsed.Data.RemainPoint),
	}, nil
}

// RunningHubTaskState represents the observed terminal or active state of an
// upstream RunningHub task during read-only reconciliation.
type RunningHubTaskState string

const (
	RunningHubTaskStateRunning RunningHubTaskState = "running"
	RunningHubTaskStateSuccess RunningHubTaskState = "success"
	RunningHubTaskStateFailed  RunningHubTaskState = "failed"
	RunningHubTaskStateUnknown RunningHubTaskState = "unknown"
)

// RunningHubTaskSnapshot is returned by QueryRunningHubTask for safe read-only
// status reconciliation without ever resubmitting a paid job.
type RunningHubTaskSnapshot struct {
	TaskID    string
	State     RunningHubTaskState
	OutputURL string
	ErrorCode string
}

func isRunningHubTerminalFailureStatus(status string) bool {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "FAILED", "FAILURE", "CANCELLED", "CANCELED", "TIMEOUT", "TIMED_OUT", "EXPIRED":
		return true
	default:
		return false
	}
}

// QueryRunningHubTask performs a read-only status/output lookup for a previously
// submitted RunningHub taskId (supports both v2 /openapi/v2/query and v1
// /task/openapi/status + /outputs). It never submits a new job.
func (d *DigitalHumanDispatcher) QueryRunningHubTask(ctx context.Context, taskID string) (*RunningHubTaskSnapshot, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" || !dhJobID.MatchString(taskID) {
		return nil, &DigitalHumanError{Provider: "runninghub", Code: "INVALID_INPUT"}
	}
	if d == nil {
		return nil, &DigitalHumanError{Provider: "runninghub", Code: "DISABLED"}
	}
	d.mu.Lock()
	c := d.cfg
	d.mu.Unlock()
	if !c.Enabled || !c.RunningHubEnabled || strings.TrimSpace(c.RunningHubBaseURL) == "" || strings.TrimSpace(c.RunningHubAPIKey) == "" {
		return nil, &DigitalHumanError{Provider: "runninghub", Code: "DISABLED"}
	}
	adapter := &dhAdapter{cfg: &c, name: "runninghub"}
	if rhNormalizedAPIMode(c) == "v2" {
		return adapter.queryRunningHubV2Once(ctx, taskID)
	}
	return adapter.queryRunningHubV1Once(ctx, taskID)
}

func (a *dhAdapter) queryRunningHubV2Once(ctx context.Context, taskID string) (*RunningHubTaskSnapshot, error) {
	c := a.cfg
	base := strings.TrimRight(c.RunningHubBaseURL, "/") + "/openapi/v2/"
	out, err := a.call(ctx, base+"query", c.RunningHubAPIKey, map[string]string{"taskId": taskID}, taskID)
	if err != nil {
		return nil, err
	}
	if !rhMatchingIDs(out.body, taskID) {
		return rhUnknown(taskID), nil
	}
	type rhV2ResultItem struct {
		URL        string `json:"url"`
		FileURL    string `json:"fileUrl"`
		OutputType string `json:"outputType"`
		FileType   string `json:"fileType"`
	}
	type rhV2QueryPayload struct {
		Code      int              `json:"code"`
		TaskID    string           `json:"taskId"`
		Status    string           `json:"status"`
		ErrorCode string           `json:"errorCode"`
		Results   []rhV2ResultItem `json:"results"`
	}
	var resp struct {
		rhV2QueryPayload
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(out.body, &resp) != nil {
		return nil, a.failure("POLL_ERROR", taskID)
	}
	payload := resp.rhV2QueryPayload
	if len(resp.Data) > 0 && resp.Data[0] != '{' && string(resp.Data) != "null" {
		return rhUnknown(taskID), nil
	}
	if len(resp.Data) > 0 && resp.Data[0] == '{' {
		var nested rhV2QueryPayload
		if json.Unmarshal(resp.Data, &nested) != nil {
			return nil, a.failure("POLL_ERROR", taskID)
		}
		if nested.Code != 0 {
			return rhUnknown(taskID), nil
		}
		if nested.Status != "" && payload.Status != "" && !strings.EqualFold(nested.Status, payload.Status) || rhHasError(payload.ErrorCode) && nested.ErrorCode != "" && nested.ErrorCode != payload.ErrorCode {
			return rhUnknown(taskID), nil
		}
		if nested.Status != "" {
			payload.Status = nested.Status
		}
		if nested.ErrorCode != "" {
			payload.ErrorCode = nested.ErrorCode
		}
		if len(nested.Results) > 0 {
			payload.Results = nested.Results
		}
	}
	qCode := resp.Code
	if (qCode == 804 || qCode == 813) && (payload.Status == "" || strings.EqualFold(payload.Status, "running") || strings.EqualFold(payload.Status, "queued")) {
		return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateRunning}, nil
	}
	if qCode == 1006 && len(payload.Results) == 0 && (payload.Status == "" || isRunningHubTerminalFailureStatus(payload.Status)) && (!rhHasError(payload.ErrorCode) || payload.ErrorCode == "1006") {
		return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateFailed, ErrorCode: strconv.Itoa(qCode)}, nil
	}
	if qCode != 0 || (rhHasError(payload.ErrorCode) && (payload.ErrorCode != "1006" || !isRunningHubTerminalFailureStatus(payload.Status))) {
		return rhUnknown(taskID), nil
	}
	status := strings.ToUpper(strings.TrimSpace(payload.Status))
	switch {
	case status == "QUEUED" || status == "RUNNING" || status == "CREATE" || status == "PENDING":
		return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateRunning}, nil
	case status == "SUCCESS":
		if rhHasError(payload.ErrorCode) {
			return rhUnknown(taskID), nil
		}
		for _, item := range payload.Results {
			uStr := rhFirstNonEmpty(item.URL, item.FileURL)
			fType := rhFirstNonEmpty(item.OutputType, item.FileType)
			if u, ok := rhVideoResultURL(uStr, fType); ok {
				return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateSuccess, OutputURL: u}, nil
			}
		}
		return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateUnknown, ErrorCode: "INVALID_OUTPUT"}, nil
	case isRunningHubTerminalFailureStatus(status):
		if len(payload.Results) > 0 {
			return rhUnknown(taskID), nil
		}
		ec := a.safeID(strings.TrimSpace(payload.ErrorCode))
		if !rhHasError(ec) {
			ec = status
		}
		return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateFailed, ErrorCode: ec}, nil
	default:
		return rhUnknown(taskID), nil
	}
}

func (a *dhAdapter) queryRunningHubV1Once(ctx context.Context, taskID string) (*RunningHubTaskSnapshot, error) {
	c := a.cfg
	base := strings.TrimRight(c.RunningHubBaseURL, "/") + "/task/openapi/"
	query := map[string]string{"apiKey": c.RunningHubAPIKey, "taskId": taskID}
	out, err := a.call(ctx, base+"status", "", query, taskID)
	if err != nil {
		if out.status == http.StatusNotFound || out.status == http.StatusGone {
			res, pending, outErr := a.pollRunningHubV1Outputs(ctx, base, query, taskID)
			if outErr != nil {
				return rhUnknown(taskID), nil
			}
			if pending {
				return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateRunning}, nil
			}
			return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateSuccess, OutputURL: res.OutputURL}, nil
		}
		return nil, err
	}
	if !rhMatchingIDs(out.body, taskID) {
		return rhUnknown(taskID), nil
	}
	var status struct {
		ErrorCode string            `json:"errorCode"`
		Results   []json.RawMessage `json:"results"`
		Status    string            `json:"status"`
		Code      int               `json:"code"`
		Data      string            `json:"data"`
	}
	if json.Unmarshal(out.body, &status) != nil {
		return rhUnknown(taskID), nil
	}
	if (status.Code == 804 || status.Code == 813) && (status.Data == "" || strings.EqualFold(status.Data, "running") || strings.EqualFold(status.Data, "queued")) {
		return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateRunning}, nil
	}
	if len(status.Results) > 0 || (status.Status != "" && !strings.EqualFold(status.Status, status.Data)) || (rhHasError(status.ErrorCode) && (status.ErrorCode != "1006" || !isRunningHubTerminalFailureStatus(status.Data))) {
		return rhUnknown(taskID), nil
	}
	if status.Code == 1006 && (status.Data == "" || isRunningHubTerminalFailureStatus(status.Data)) {
		return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateFailed, ErrorCode: strconv.Itoa(status.Code)}, nil
	}
	if status.Code != 0 {
		return rhUnknown(taskID), nil
	}
	st := strings.ToUpper(strings.TrimSpace(status.Data))
	switch {
	case st == "RUNNING" || st == "QUEUED" || st == "CREATE" || st == "PENDING":
		return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateRunning}, nil
	case st == "SUCCESS":
		res, pending, outErr := a.pollRunningHubV1Outputs(ctx, base, query, taskID)
		if outErr != nil {
			return rhUnknown(taskID), nil
		}
		if pending {
			return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateRunning}, nil
		}
		return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateSuccess, OutputURL: res.OutputURL}, nil
	case isRunningHubTerminalFailureStatus(st):
		return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateFailed, ErrorCode: st}, nil
	default:
		return &RunningHubTaskSnapshot{TaskID: taskID, State: RunningHubTaskStateUnknown, ErrorCode: st}, nil
	}
}

func rhHasError(code string) bool { code = strings.TrimSpace(code); return code != "" && code != "0" }
func rhUnknown(id string) *RunningHubTaskSnapshot {
	return &RunningHubTaskSnapshot{TaskID: id, State: RunningHubTaskStateUnknown}
}

// Never let a nested payload silently override a conflicting outer receipt.
func rhMatchingIDs(raw []byte, id string) bool {
	// Validate before flattening the response: neither the envelope nor a
	// result item may silently override a receipt from another task.
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	var matches func(any) bool
	matches = func(v any) bool {
		switch x := v.(type) {
		case map[string]any:
			for key, child := range x {
				if strings.EqualFold(key, "taskId") && child != nil && child != "" && child != id {
					return false
				}
				if !matches(child) {
					return false
				}
			}
		case []any:
			for _, item := range x {
				if !matches(item) {
					return false
				}
			}
		}
		return true
	}
	return matches(value)
}

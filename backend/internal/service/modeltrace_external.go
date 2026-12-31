package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/lmdetector"
)

const (
	ModelTraceExternalMonitorsKey = "modeltrace_external_monitors"
	modelTraceMaxExternalTargets  = 100
	modelTraceExternalMaxText     = 32768
	modelTraceExternalMaxLabel    = 80
	modelTraceExternalMaxHost     = 64
	modelTraceExternalMaxError    = 240
)

var (
	modelTraceExternalTargetIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	modelTraceExternalSecretPattern   = regexp.MustCompile(`(?i)(authorization\s*[:=]\s*(?:bearer\s+|basic\s+)?\S+|bearer\s+\S+|adm_sc_\S+|sk-\S+|(?:api[_-]?key|x-api-key|token|cookie)\s*[:=]\s*\S+)`)
)

type ModelTraceExternalChallenge struct {
	ID            string `json:"id"`
	ExpectedCount int    `json:"expected_count"`
	Prompt        string `json:"prompt"`
}

type ModelTraceExternalChallengesResponse struct {
	Detector        string                        `json:"detector"`
	Count           int                           `json:"count"`
	IntervalSeconds int                           `json:"interval_seconds"`
	ReasoningEffort string                        `json:"reasoning_effort"`
	Challenges      []ModelTraceExternalChallenge `json:"challenges"`
}

type ModelTraceExternalOutputInput struct {
	ID            string `json:"id,omitempty"`
	ExpectedCount int    `json:"expected_count"`
	Text          string `json:"text"`
	LatencyMs     int64  `json:"latency_ms,omitempty"`
	Error         string `json:"error,omitempty"`
}

type ModelTraceExternalAnalyzeRequest struct {
	TargetID        string                          `json:"target_id,omitempty"`
	AccountLabel    string                          `json:"account_label"`
	ExpectedModel   string                          `json:"expected_model"`
	ReasoningEffort string                          `json:"reasoning_effort,omitempty"`
	SourceHost      string                          `json:"source_host,omitempty"`
	Notify          *bool                           `json:"notify,omitempty"`
	Outputs         []ModelTraceExternalOutputInput `json:"outputs"`
}

type ModelTraceCandidateResult struct {
	Model       string   `json:"model"`
	DisplayName string   `json:"display_name"`
	Family      string   `json:"family"`
	FamilyName  string   `json:"family_name"`
	Score       float64  `json:"score"`
	Probability *float64 `json:"probability,omitempty"`
}

type ModelTraceExternalAnalyzeResponse struct {
	TargetID        string                      `json:"target_id"`
	AccountLabel    string                      `json:"account_label"`
	SourceHost      string                      `json:"source_host,omitempty"`
	ExpectedModel   string                      `json:"expected_model"`
	ReasoningEffort string                      `json:"reasoning_effort,omitempty"`
	Record          *ModelTraceRecord           `json:"record"`
	TopCandidates   []ModelTraceCandidateResult `json:"top_candidates,omitempty"`
	AlertTriggered  bool                        `json:"alert_triggered"`
	AlertKind       string                      `json:"alert_kind,omitempty"`
	UnhealthyStreak int                         `json:"unhealthy_streak"`
}

type ModelTraceExternalStore struct {
	Targets map[string]*ModelTraceExternalMonitor `json:"targets"`
}

type ModelTraceExternalMonitor struct {
	TargetID     string                                   `json:"target_id"`
	AccountLabel string                                   `json:"account_label"`
	SourceHost   string                                   `json:"source_host,omitempty"`
	LastRunAt    time.Time                                `json:"last_run_at"`
	Models       map[string]*ModelTraceExternalModelState `json:"models"`
}

type ModelTraceExternalModelState struct {
	ReasoningEffort  string                `json:"reasoning_effort,omitempty"`
	Latest           *ModelTraceRecord     `json:"latest,omitempty"`
	History          []ModelTraceRecord    `json:"history,omitempty"`
	Alert            *ModelTraceAlertState `json:"alert,omitempty"`
	HadAbnormalAlert bool                  `json:"had_abnormal_alert,omitempty"`
}

func (s *ModelTraceService) GenerateExternalChallenges(ctx context.Context, count int) (*ModelTraceExternalChallengesResponse, error) {
	cfg := s.GetGlobalConfig(ctx)
	if count == 0 {
		count = cfg.ProbeCount
		if count < 1 {
			count = 1
		}
		if count > 3 {
			count = 3
		}
	}
	if count < 1 || count > 3 {
		return nil, infraerrors.BadRequest("MODELTRACE_EXTERNAL_INVALID", "count must be between 1 and 3")
	}
	challenges, err := lmfpd.GenerateChallenges(count)
	if err != nil {
		return nil, err
	}
	items := make([]ModelTraceExternalChallenge, 0, len(challenges))
	for _, challenge := range challenges {
		items = append(items, ModelTraceExternalChallenge{
			ID:            challenge.ID,
			ExpectedCount: challenge.ExpectedCount,
			Prompt:        challenge.Prompt,
		})
	}
	return &ModelTraceExternalChallengesResponse{
		Detector:        modelTraceLMDetector,
		Count:           len(items),
		IntervalSeconds: cfg.IntervalSeconds,
		ReasoningEffort: cfg.ReasoningEffort,
		Challenges:      items,
	}, nil
}

func (s *ModelTraceService) AnalyzeExternalProbe(ctx context.Context, req ModelTraceExternalAnalyzeRequest) (*ModelTraceExternalAnalyzeResponse, error) {
	accountLabel := sanitizeModelTraceExternalText(req.AccountLabel, modelTraceExternalMaxLabel)
	if accountLabel == "" {
		return nil, infraerrors.BadRequest("MODELTRACE_EXTERNAL_INVALID", "account_label is required")
	}
	targetID, err := normalizeModelTraceExternalTargetID(req.TargetID, accountLabel)
	if err != nil {
		return nil, err
	}
	expectedModel := strings.ToLower(strings.TrimSpace(req.ExpectedModel))
	if !modelTracePolicyModelID(expectedModel) {
		return nil, infraerrors.BadRequest("MODELTRACE_EXTERNAL_INVALID", "expected_model is invalid")
	}
	sourceHost := sanitizeModelTraceExternalText(req.SourceHost, modelTraceExternalMaxHost)
	reasoningEffort := strings.ToLower(strings.TrimSpace(req.ReasoningEffort))
	if reasoningEffort != "" {
		switch reasoningEffort {
		case "low", "medium", "high", "xhigh", "max":
		default:
			return nil, infraerrors.BadRequest("MODELTRACE_EXTERNAL_INVALID", "reasoning_effort is invalid")
		}
	}
	if len(req.Outputs) < 1 || len(req.Outputs) > 3 {
		return nil, infraerrors.BadRequest("MODELTRACE_EXTERNAL_INVALID", "outputs must contain between 1 and 3 items")
	}

	cfg := s.GetGlobalConfig(ctx)
	record := &ModelTraceRecord{
		Detector:          modelTraceLMDetector,
		DetectedModel:     "Unknown",
		ProbabilityStatus: modelTraceProbabilityUnavailable,
		ExpectedModel:     expectedModel,
		MatchStatus:       "inconclusive",
		TestedAt:          s.now(),
	}
	lmOutputs := make([]lmfpd.Output, 0, len(req.Outputs))
	received := 0
	firstError := ""
	for index, item := range req.Outputs {
		if len(item.Text) > modelTraceExternalMaxText {
			return nil, infraerrors.BadRequest("MODELTRACE_EXTERNAL_INVALID", "output text exceeds 32768 bytes")
		}
		text := item.Text
		trimmedText := strings.TrimSpace(text)
		if trimmedText != "" {
			if item.ExpectedCount < 1 || item.ExpectedCount > 1000 {
				return nil, infraerrors.BadRequest("MODELTRACE_EXTERNAL_INVALID", "expected_count must be between 1 and 1000 for non-empty output")
			}
			received++
		} else if item.ExpectedCount < 0 || item.ExpectedCount > 1000 {
			return nil, infraerrors.BadRequest("MODELTRACE_EXTERNAL_INVALID", "expected_count must be between 0 and 1000 for empty output")
		}
		reqError := sanitizeModelTraceExternalError(item.Error)
		if firstError == "" && reqError != "" {
			firstError = reqError
		}
		latency := item.LatencyMs
		if latency < 0 {
			latency = 0
		}
		requestID := sanitizeModelTraceExternalText(item.ID, 80)
		if requestID == "" {
			requestID = fmt.Sprintf("external-%d", index+1)
		}
		record.Requests = append(record.Requests, ModelTraceRequestRecord{
			ID:          requestID,
			StartedAt:   record.TestedAt,
			LatencyMs:   latency,
			Error:       reqError,
			ValidSample: false,
		})
		record.LatencyMs += latency
		// The SDK rejects ExpectedCount == 0 even for an empty output. Keep the
		// caller's value in the persisted request record and use the smallest
		// valid detector value for the in-memory analysis input.
		detectorExpectedCount := item.ExpectedCount
		if detectorExpectedCount < 1 {
			detectorExpectedCount = 1
		}
		lmOutputs = append(lmOutputs, lmfpd.Output{Text: text, ExpectedCount: detectorExpectedCount})
	}

	if received == 0 {
		if firstError != "" {
			record.Error = firstError
		} else {
			record.Error = "no completion outputs received"
		}
	} else {
		detector, loadErr := lmdetector.Load()
		if loadErr != nil {
			record.Error = fmt.Sprintf("load LM Detector: %v", loadErr)
		} else if analysis, analyzeErr := detector.Analyze(lmOutputs, false); analyzeErr != nil {
			record.Error = analyzeErr.Error()
		} else {
			for _, diagnostic := range analysis.Diagnostics {
				if diagnostic.Index < 0 || diagnostic.Index >= len(record.Requests) {
					continue
				}
				request := &record.Requests[diagnostic.Index]
				request.ValidSample = diagnostic.Accepted
				if !diagnostic.Accepted && request.Error == "" {
					request.Error = "有效数字不足"
				}
			}
			if analysis.Prediction != "" {
				record.DetectedModel = analysis.Prediction
			}
			if analysis.Decision == "scored" && analysis.ProbabilityStatus == "reference_calibrated" && analysis.Probability != nil && *analysis.Probability > 0 && *analysis.Probability <= 1 {
				record.Probability = *analysis.Probability
				record.ProbabilityStatus = analysis.ProbabilityStatus
			}
			record.MatchStatus = modelTraceMatchStatus(record, cfg)
			if record.MatchStatus == "mismatch" {
				record.MismatchSeverity = modelTraceMismatchSeverity(record.ExpectedModel, record.DetectedModel)
			}
			response := &ModelTraceExternalAnalyzeResponse{
				TargetID:        targetID,
				AccountLabel:    accountLabel,
				SourceHost:      sourceHost,
				ExpectedModel:   expectedModel,
				ReasoningEffort: reasoningEffort,
				Record:          record,
				TopCandidates:   modelTraceExternalTopCandidates(analysis.Results),
			}
			return s.finishExternalProbe(ctx, req.Notify == nil || *req.Notify, cfg, reasoningEffort, response)
		}
	}
	record.MatchStatus = modelTraceMatchStatus(record, cfg)
	if record.MatchStatus == "mismatch" {
		record.MismatchSeverity = modelTraceMismatchSeverity(record.ExpectedModel, record.DetectedModel)
	}
	response := &ModelTraceExternalAnalyzeResponse{
		TargetID:        targetID,
		AccountLabel:    accountLabel,
		SourceHost:      sourceHost,
		ExpectedModel:   expectedModel,
		ReasoningEffort: reasoningEffort,
		Record:          record,
	}
	return s.finishExternalProbe(ctx, req.Notify == nil || *req.Notify, cfg, reasoningEffort, response)
}

func modelTraceExternalTopCandidates(results []lmfpd.AnalysisResult) []ModelTraceCandidateResult {
	limit := len(results)
	if limit > 5 {
		limit = 5
	}
	items := make([]ModelTraceCandidateResult, 0, limit)
	for _, candidate := range results[:limit] {
		item := ModelTraceCandidateResult{
			Model:       candidate.Model,
			DisplayName: candidate.DisplayName,
			Family:      candidate.Family,
			FamilyName:  candidate.FamilyName,
			Score:       candidate.Score,
		}
		if candidate.Probability != nil {
			probability := *candidate.Probability
			item.Probability = &probability
		}
		items = append(items, item)
	}
	return items
}

func (s *ModelTraceService) finishExternalProbe(ctx context.Context, shouldNotify bool, cfg ModelTraceGlobalConfig, reasoningEffort string, response *ModelTraceExternalAnalyzeResponse) (*ModelTraceExternalAnalyzeResponse, error) {
	if !shouldNotify {
		response.Record.NotificationStatus = "dry_run"
		return response, nil
	}
	if s == nil || s.settingRepo == nil {
		if response.Record.MatchStatus == "mismatch" || modelTraceUnhealthyKind(response.Record, cfg) != "" {
			response.Record.NotificationStatus = "disabled"
		}
		return response, nil
	}

	s.externalMu.Lock()
	defer s.externalMu.Unlock()
	store, err := s.loadExternalStore(ctx)
	if err != nil {
		return nil, err
	}
	monitor, exists := store.Targets[response.TargetID]
	if !exists {
		if len(store.Targets) >= modelTraceMaxExternalTargets {
			return nil, infraerrors.BadRequest("MODELTRACE_EXTERNAL_LIMIT", "external monitor target limit reached")
		}
		monitor = &ModelTraceExternalMonitor{TargetID: response.TargetID, Models: make(map[string]*ModelTraceExternalModelState)}
		store.Targets[response.TargetID] = monitor
	}
	if monitor.Models == nil {
		monitor.Models = make(map[string]*ModelTraceExternalModelState)
	}
	modelState, exists := monitor.Models[response.ExpectedModel]
	if !exists {
		if len(monitor.Models) >= modelTraceMaxModels {
			return nil, infraerrors.BadRequest("MODELTRACE_EXTERNAL_LIMIT", "external monitor model limit reached")
		}
		modelState = &ModelTraceExternalModelState{}
		monitor.Models[response.ExpectedModel] = modelState
	}
	monitor.TargetID = response.TargetID
	monitor.AccountLabel = response.AccountLabel
	monitor.SourceHost = response.SourceHost
	monitor.LastRunAt = response.Record.TestedAt
	modelState.ReasoningEffort = reasoningEffort
	if modelState.Latest != nil {
		modelState.History = append([]ModelTraceRecord{*modelState.Latest}, modelState.History...)
		if len(modelState.History) > ModelTraceMaxHistory {
			modelState.History = modelState.History[:ModelTraceMaxHistory]
		}
	}
	modelState.Latest = response.Record
	response.UnhealthyStreak = modelTraceUnhealthyStreak(response.Record, modelState.History, cfg)
	if err := s.saveExternalStore(ctx, store); err != nil {
		return nil, err
	}

	actionCtx, actionCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	alertTriggered, alertKind, mutated := s.applyExternalAlertPolicy(actionCtx, monitor, modelState, cfg, response.Record, response.UnhealthyStreak)
	actionCancel()
	response.AlertTriggered = alertTriggered
	response.AlertKind = alertKind
	if mutated {
		saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer saveCancel()
		if err := s.saveExternalStore(saveCtx, store); err != nil {
			return nil, err
		}
	}
	return response, nil
}

func (s *ModelTraceService) applyExternalAlertPolicy(ctx context.Context, monitor *ModelTraceExternalMonitor, modelState *ModelTraceExternalModelState, cfg ModelTraceGlobalConfig, record *ModelTraceRecord, unhealthyStreak int) (bool, string, bool) {
	if record == nil || modelState == nil {
		return false, "", false
	}
	if !cfg.NotifyOnMismatch {
		mutated := false
		if record.MatchStatus == "match" && modelState.Alert != nil {
			modelState.Alert = nil
			mutated = true
		}
		if record.MatchStatus != "match" && (record.MatchStatus == "mismatch" || modelTraceUnhealthyKind(record, cfg) != "") {
			record.NotificationStatus = "disabled"
			mutated = true
		}
		return false, "", mutated
	}
	if record.MatchStatus == "match" {
		mutated := modelState.Alert != nil
		modelState.Alert = nil
		if !modelState.HadAbnormalAlert {
			return false, "", mutated
		}
		message := modelTraceExternalRecoveryMessage(monitor, record, s.formatAlertTime(record.TestedAt))
		if s.notificationSender == nil || s.notificationSender.SendText(ctx, message) != nil {
			record.NotificationStatus = "failed"
			return false, "", true
		}
		record.NotificationStatus = "sent"
		modelState.HadAbnormalAlert = false
		return true, "recovered", true
	}

	var kind string
	var message string
	switch {
	case record.MatchStatus == "mismatch" && record.MismatchSeverity == modelTraceSeveritySevere:
		kind = modelTraceAlertKindMismatch
		message = modelTraceExternalSevereMessage(monitor, modelState, record, s.formatAlertTime(record.TestedAt))
	case record.MatchStatus == "mismatch" && record.MismatchSeverity == modelTraceSeverityMinor:
		kind = modelTraceAlertKindMinorMismatch
		message = modelTraceExternalMinorMessage(monitor, record, s.formatAlertTime(record.TestedAt))
	default:
		kind = modelTraceUnhealthyKind(record, cfg)
		if kind == "" || unhealthyStreak < modelTraceConsecutiveFailureThreshold {
			return false, "", false
		}
		message = modelTraceExternalUnhealthyMessage(monitor, record, kind, unhealthyStreak, s.formatAlertTime(record.TestedAt))
	}
	if modelTraceExternalAlertInCooldown(modelState.Alert, kind, record, cfg) {
		record.NotificationStatus = "cooldown"
		return false, kind, true
	}
	if s.notificationSender == nil || s.notificationSender.SendText(ctx, message) != nil {
		record.NotificationStatus = "failed"
		return false, kind, true
	}
	record.NotificationStatus = "sent"
	modelState.Alert = &ModelTraceAlertState{
		Kind:          kind,
		ExpectedModel: strings.ToLower(strings.TrimSpace(record.ExpectedModel)),
		DetectedModel: strings.ToLower(strings.TrimSpace(record.DetectedModel)),
		NotifiedAt:    record.TestedAt,
	}
	if kind == modelTraceAlertKindMismatch || kind == modelTraceAlertKindSuspectedDegradation || kind == modelTraceAlertKindProbeError {
		modelState.HadAbnormalAlert = true
	}
	return true, kind, true
}

func modelTraceExternalAlertInCooldown(alert *ModelTraceAlertState, kind string, record *ModelTraceRecord, cfg ModelTraceGlobalConfig) bool {
	if alert == nil || record == nil || alert.effectiveKind() != kind {
		return false
	}
	expected := strings.ToLower(strings.TrimSpace(record.ExpectedModel))
	detected := strings.ToLower(strings.TrimSpace(record.DetectedModel))
	if strings.ToLower(strings.TrimSpace(alert.ExpectedModel)) != expected || strings.ToLower(strings.TrimSpace(alert.DetectedModel)) != detected {
		return false
	}
	return record.TestedAt.Before(alert.NotifiedAt.Add(time.Duration(cfg.NotificationCooldownMinutes) * time.Minute))
}

func modelTraceExternalAccountLine(monitor *ModelTraceExternalMonitor) string {
	if monitor == nil || monitor.SourceHost == "" {
		return fmt.Sprintf("账号：%s", monitorAccountLabel(monitor))
	}
	return fmt.Sprintf("账号：%s（来源：%s）", monitor.AccountLabel, monitor.SourceHost)
}

func monitorAccountLabel(monitor *ModelTraceExternalMonitor) string {
	if monitor == nil {
		return "未知账号"
	}
	return monitor.AccountLabel
}

func modelTraceExternalReasoningLine(reasoning string) string {
	if reasoning == "" {
		reasoning = "默认"
	}
	return fmt.Sprintf("推理档位：%s", reasoning)
}

func modelTraceExternalSevereMessage(monitor *ModelTraceExternalMonitor, modelState *ModelTraceExternalModelState, record *ModelTraceRecord, at string) string {
	reasoning := ""
	if modelState != nil {
		reasoning = modelState.ReasoningEffort
	}
	return fmt.Sprintf("【Sub2】ModelTrace 本地账号严重指纹异常\n%s\n预期模型：%q\n检测指纹：%q\n归因概率：%.1f%%\n%s\n处理：本地直连账号检出 %s 严重降智，请立即暂停使用或切换代理/账号\n检测时间：%s", modelTraceExternalAccountLine(monitor), record.ExpectedModel, record.DetectedModel, record.Probability*100, modelTraceExternalReasoningLine(reasoning), modelTraceSeverePauseFingerprint, at)
}

func modelTraceExternalMinorMessage(monitor *ModelTraceExternalMonitor, record *ModelTraceRecord, at string) string {
	return fmt.Sprintf("【Sub2】ModelTrace 本地账号轻度指纹漂移\n%s\n预期模型：%q\n检测指纹：%q\n归因概率：%.1f%%\n处理：非 %s 指纹波动，仅提醒请留意\n检测时间：%s", modelTraceExternalAccountLine(monitor), record.ExpectedModel, record.DetectedModel, record.Probability*100, modelTraceSeverePauseFingerprint, at)
}

func modelTraceExternalUnhealthyMessage(monitor *ModelTraceExternalMonitor, record *ModelTraceRecord, kind string, streak int, at string) string {
	valid, total := modelTraceSampleCounts(record)
	if kind == modelTraceAlertKindSuspectedDegradation {
		return fmt.Sprintf("【Sub2】ModelTrace 本地账号疑似降质/探测异常\n%s\n预期模型：%q\n疑似指纹：%q（未校准，有效样本 %d/%d）\n连续异常：%d 轮\n本轮报错：%s\n处理：仅提醒未自动暂停调度，请人工排查\n检测时间：%s", modelTraceExternalAccountLine(monitor), record.ExpectedModel, record.DetectedModel, valid, total, streak, modelTracePrimaryError(record), at)
	}
	return fmt.Sprintf("【Sub2】ModelTrace 本地账号探测连续失败\n%s\n预期模型：%q\n连续异常：%d 轮（本轮有效样本 %d/%d）\n失败原因：%s\n处理：仅提醒未自动暂停调度，请人工排查\n检测时间：%s", modelTraceExternalAccountLine(monitor), record.ExpectedModel, streak, valid, total, modelTracePrimaryError(record), at)
}

func modelTraceExternalRecoveryMessage(monitor *ModelTraceExternalMonitor, record *ModelTraceRecord, at string) string {
	return fmt.Sprintf("【Sub2】ModelTrace 本地账号指纹恢复正常\n%s\n预期模型：%q\n复检指纹：%q\n归因概率：%.1f%%\n处理：本地账号指纹已恢复正常\n检测时间：%s", modelTraceExternalAccountLine(monitor), record.ExpectedModel, record.DetectedModel, record.Probability*100, at)
}

func (s *ModelTraceService) ListExternalMonitors(ctx context.Context) ([]ModelTraceExternalMonitor, error) {
	if s == nil || s.settingRepo == nil {
		return []ModelTraceExternalMonitor{}, nil
	}
	s.externalMu.Lock()
	defer s.externalMu.Unlock()
	store, err := s.loadExternalStore(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]ModelTraceExternalMonitor, 0, len(store.Targets))
	for _, monitor := range store.Targets {
		if monitor == nil {
			continue
		}
		items = append(items, *monitor)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].TargetID < items[j].TargetID })
	return items, nil
}

func (s *ModelTraceService) DeleteExternalMonitor(ctx context.Context, targetID string) error {
	if strings.TrimSpace(targetID) == "" {
		return infraerrors.BadRequest("MODELTRACE_EXTERNAL_INVALID", "target_id is invalid")
	}
	targetID, err := normalizeModelTraceExternalTargetID(targetID, "")
	if err != nil {
		return err
	}
	if s == nil || s.settingRepo == nil {
		return infraerrors.NotFound("MODELTRACE_EXTERNAL_NOT_FOUND", "external monitor target not found")
	}
	s.externalMu.Lock()
	defer s.externalMu.Unlock()
	store, err := s.loadExternalStore(ctx)
	if err != nil {
		return err
	}
	if _, ok := store.Targets[targetID]; !ok {
		return infraerrors.NotFound("MODELTRACE_EXTERNAL_NOT_FOUND", "external monitor target not found")
	}
	delete(store.Targets, targetID)
	return s.saveExternalStore(ctx, store)
}

func normalizeModelTraceExternalTargetID(raw, label string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		digest := sha256.Sum256([]byte(label))
		return "ext-" + hex.EncodeToString(digest[:])[:16], nil
	}
	targetID := strings.ToLower(strings.TrimSpace(raw))
	if !modelTraceExternalTargetIDPattern.MatchString(targetID) {
		return "", infraerrors.BadRequest("MODELTRACE_EXTERNAL_INVALID", "target_id is invalid")
	}
	return targetID, nil
}

func sanitizeModelTraceExternalText(value string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	var builder strings.Builder
	lastSpace := false
	runes := 0
	for _, r := range strings.TrimSpace(value) {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			if builder.Len() > 0 && !lastSpace {
				if runes >= maxRunes {
					break
				}
				_ = builder.WriteByte(' ')
				lastSpace = true
				runes++
			}
			continue
		}
		if runes >= maxRunes {
			break
		}
		_, _ = builder.WriteRune(r)
		runes++
		lastSpace = false
	}
	return strings.TrimSpace(builder.String())
}

func sanitizeModelTraceExternalError(value string) string {
	clean := sanitizeModelTraceExternalText(value, modelTraceExternalMaxError)
	if clean == "" {
		return ""
	}
	clean = modelTraceExternalSecretPattern.ReplaceAllString(clean, "[redacted]")
	return sanitizeModelTraceExternalText(clean, modelTraceExternalMaxError)
}

func (s *ModelTraceService) loadExternalStore(ctx context.Context) (ModelTraceExternalStore, error) {
	store := ModelTraceExternalStore{Targets: make(map[string]*ModelTraceExternalMonitor)}
	if s == nil || s.settingRepo == nil {
		return store, nil
	}
	raw, err := s.settingRepo.GetValue(ctx, ModelTraceExternalMonitorsKey)
	if err != nil {
		if errors.Is(err, ErrSettingNotFound) {
			return store, nil
		}
		return store, err
	}
	if strings.TrimSpace(raw) == "" {
		return store, nil
	}
	if err := json.Unmarshal([]byte(raw), &store); err != nil {
		var targets map[string]*ModelTraceExternalMonitor
		if fallbackErr := json.Unmarshal([]byte(raw), &targets); fallbackErr != nil {
			return store, fmt.Errorf("decode external modeltrace monitors: %w", err)
		}
		store.Targets = targets
	} else if store.Targets == nil {
		var targets map[string]*ModelTraceExternalMonitor
		if fallbackErr := json.Unmarshal([]byte(raw), &targets); fallbackErr != nil {
			return store, fmt.Errorf("decode external modeltrace monitors: %w", fallbackErr)
		}
		store.Targets = targets
	}
	if store.Targets == nil {
		store.Targets = make(map[string]*ModelTraceExternalMonitor)
	}
	return store, nil
}

func (s *ModelTraceService) saveExternalStore(ctx context.Context, store ModelTraceExternalStore) error {
	if s == nil || s.settingRepo == nil {
		return nil
	}
	if store.Targets == nil {
		store.Targets = make(map[string]*ModelTraceExternalMonitor)
	}
	raw, err := json.Marshal(store)
	if err != nil {
		return err
	}
	return s.settingRepo.Set(ctx, ModelTraceExternalMonitorsKey, string(raw))
}

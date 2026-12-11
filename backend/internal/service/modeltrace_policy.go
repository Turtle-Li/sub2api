package service

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/lmdetector"
	"github.com/Wei-Shaw/sub2api/internal/pkg/modeltrace"
)

const (
	modelTraceAlertKindMismatch             = "mismatch"
	modelTraceAlertKindSuspectedDegradation = "suspected_degradation"
	modelTraceAlertKindProbeError           = "probe_error"
	modelTraceConsecutiveFailureThreshold   = 2
)

type ModelTraceAlertState struct {
	Kind          string    `json:"kind,omitempty"`
	ExpectedModel string    `json:"expected_model"`
	DetectedModel string    `json:"detected_model"`
	NotifiedAt    time.Time `json:"notified_at"`
}

func (a *ModelTraceAlertState) effectiveKind() string {
	if a == nil || a.Kind == "" {
		return modelTraceAlertKindMismatch
	}
	return a.Kind
}

func modelTraceLegacyBankHasModel(id string) bool {
	for _, candidate := range modeltrace.GetActiveBank().Models {
		if candidate.ID == id {
			return true
		}
	}
	return false
}

func modelTraceBankHasModel(id string) bool {
	return lmdetector.HasModel(id) || modelTraceLegacyBankHasModel(id)
}

func modelTraceAllowedMatch(expected, detected string, cfg ModelTraceGlobalConfig) bool {
	if expected == "" || detected == "" {
		return false
	}
	if expected == detected {
		return true
	}
	for _, candidate := range cfg.AllowedDetections[expected] {
		if candidate == detected {
			return true
		}
	}
	return false
}

func modelTraceMatchStatus(record *ModelTraceRecord, cfg ModelTraceGlobalConfig) string {
	if record == nil || record.Error != "" || record.Probability <= 0 || record.Probability > 1 ||
		math.IsNaN(record.Probability) || math.IsInf(record.Probability, 0) {
		return "inconclusive"
	}
	isLMDetector := record.Detector == modelTraceLMDetector
	if isLMDetector && record.ProbabilityStatus != "reference_calibrated" {
		return "inconclusive"
	}
	expected := strings.ToLower(strings.TrimSpace(record.ExpectedModel))
	detected := strings.ToLower(strings.TrimSpace(record.DetectedModel))
	hasModel := modelTraceLegacyBankHasModel
	if isLMDetector {
		hasModel = lmdetector.HasModel
	}
	if !hasModel(detected) {
		return "inconclusive"
	}
	if modelTraceAllowedMatch(expected, detected, cfg) {
		return "match"
	}
	if !hasModel(expected) && len(cfg.AllowedDetections[expected]) == 0 {
		return "uncovered"
	}
	return "mismatch"
}

func isModelTraceCanceledError(errText string) bool {
	return strings.Contains(strings.ToLower(errText), context.Canceled.Error())
}

// modelTraceUnhealthyKind classifies a non-match, non-mismatch probe that failed
// to reach a calibrated verification (e.g. upstream overload or partial samples
// drifting to an unexpected model). Pure caller cancellations are excluded.
func modelTraceUnhealthyKind(record *ModelTraceRecord, cfg ModelTraceGlobalConfig) string {
	if record == nil {
		return ""
	}
	switch record.MatchStatus {
	case "match", "mismatch", "uncovered":
		return ""
	}
	if isModelTraceCanceledError(record.Error) {
		return ""
	}
	expected := strings.ToLower(strings.TrimSpace(record.ExpectedModel))
	detected := strings.ToLower(strings.TrimSpace(record.DetectedModel))
	if record.Error == "" && detected != "" && detected != "unknown" && !modelTraceAllowedMatch(expected, detected, cfg) {
		return modelTraceAlertKindSuspectedDegradation
	}
	if record.Error != "" {
		return modelTraceAlertKindProbeError
	}
	if detected == "" || detected == "unknown" {
		return modelTraceAlertKindProbeError
	}
	for _, req := range record.Requests {
		if req.Error != "" || !req.ValidSample {
			return modelTraceAlertKindProbeError
		}
	}
	return ""
}

func modelTraceUnhealthyStreak(latest *ModelTraceRecord, history []ModelTraceRecord, cfg ModelTraceGlobalConfig) int {
	if modelTraceUnhealthyKind(latest, cfg) == "" {
		return 0
	}
	streak := 1
	for i := range history {
		if modelTraceUnhealthyKind(&history[i], cfg) == "" {
			break
		}
		streak++
	}
	return streak
}

func modelTraceSampleCounts(record *ModelTraceRecord) (valid int, total int) {
	if record == nil {
		return 0, 0
	}
	total = len(record.Requests)
	for _, req := range record.Requests {
		if req.ValidSample {
			valid++
		}
	}
	return valid, total
}

func modelTracePrimaryError(record *ModelTraceRecord) string {
	if record == nil {
		return ""
	}
	if msg := strings.TrimSpace(record.Error); msg != "" {
		return msg
	}
	for _, req := range record.Requests {
		if msg := strings.TrimSpace(req.Error); msg != "" {
			return msg
		}
	}
	return "未达到校准所需有效样本数"
}

func (s *ModelTraceService) applyMismatchPolicy(ctx context.Context, account *Account, model *ModelTraceModelConfig, cfg ModelTraceGlobalConfig) {
	record := model.Latest
	if cfg.PauseOnMismatch {
		if !account.Schedulable {
			record.AccountPaused = true
		} else if err := s.accountRepo.SetSchedulable(ctx, account.ID, false); err != nil {
			record.ActionError = "Could not pause account scheduling"
		} else {
			record.AccountPaused = true
		}
	}
	if !cfg.NotifyOnMismatch {
		return
	}
	if alert := model.Alert; alert != nil &&
		alert.effectiveKind() == modelTraceAlertKindMismatch &&
		alert.ExpectedModel == record.ExpectedModel &&
		alert.DetectedModel == record.DetectedModel &&
		record.TestedAt.Before(alert.NotifiedAt.Add(time.Duration(cfg.NotificationCooldownMinutes)*time.Minute)) {
		record.NotificationStatus = "cooldown"
		return
	}
	action := "仅记录异常"
	if record.AccountPaused {
		action = "账号业务调度已暂停，需管理员手动恢复"
	} else if record.ActionError != "" {
		action = "暂停账号失败，请人工处理"
	}
	message := fmt.Sprintf("【Sub2】ModelTrace 指纹异常\n账号 ID：%d\n预期模型：%q\n检测指纹：%q\n归因概率：%.1f%%\n处理：%s\n检测时间：%s",
		account.ID, record.ExpectedModel, record.DetectedModel, record.Probability*100, action, record.TestedAt.UTC().Format(time.RFC3339))
	if s.notificationSender == nil || s.notificationSender.SendText(ctx, message) != nil {
		record.NotificationStatus = "failed"
		return
	}
	record.NotificationStatus = "sent"
	model.Alert = &ModelTraceAlertState{
		Kind:          modelTraceAlertKindMismatch,
		ExpectedModel: record.ExpectedModel,
		DetectedModel: record.DetectedModel,
		NotifiedAt:    record.TestedAt,
	}
}

func (s *ModelTraceService) applyUnhealthyPolicy(
	ctx context.Context,
	account *Account,
	model *ModelTraceModelConfig,
	cfg ModelTraceGlobalConfig,
	kind string,
	streak int,
) {
	if !cfg.NotifyOnMismatch {
		return
	}
	record := model.Latest
	alertDetected := strings.ToLower(strings.TrimSpace(record.DetectedModel))
	if alert := model.Alert; alert != nil &&
		alert.effectiveKind() == kind &&
		alert.ExpectedModel == record.ExpectedModel &&
		alert.DetectedModel == alertDetected &&
		record.TestedAt.Before(alert.NotifiedAt.Add(time.Duration(cfg.NotificationCooldownMinutes)*time.Minute)) {
		record.NotificationStatus = "cooldown"
		return
	}
	validSamples, totalSamples := modelTraceSampleCounts(record)
	reason := modelTracePrimaryError(record)
	var message string
	if kind == modelTraceAlertKindSuspectedDegradation {
		message = fmt.Sprintf(
			"【Sub2】ModelTrace 疑似降质/探测异常\n账号 ID：%d\n预期模型：%q\n疑似指纹：%q（未校准，有效样本 %d/%d）\n连续异常：%d 轮\n本轮报错：%s\n处理：仅提醒未自动暂停调度，请人工排查\n检测时间：%s",
			account.ID, record.ExpectedModel, record.DetectedModel, validSamples, totalSamples, streak, reason, record.TestedAt.UTC().Format(time.RFC3339),
		)
	} else {
		message = fmt.Sprintf(
			"【Sub2】ModelTrace 探测连续失败\n账号 ID：%d\n预期模型：%q\n连续异常：%d 轮（本轮有效样本 %d/%d）\n失败原因：%s\n处理：仅提醒未自动暂停调度，请人工排查\n检测时间：%s",
			account.ID, record.ExpectedModel, streak, validSamples, totalSamples, reason, record.TestedAt.UTC().Format(time.RFC3339),
		)
	}
	if s.notificationSender == nil || s.notificationSender.SendText(ctx, message) != nil {
		record.NotificationStatus = "failed"
		return
	}
	record.NotificationStatus = "sent"
	model.Alert = &ModelTraceAlertState{
		Kind:          kind,
		ExpectedModel: record.ExpectedModel,
		DetectedModel: alertDetected,
		NotifiedAt:    record.TestedAt,
	}
}

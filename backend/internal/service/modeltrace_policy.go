package service

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Wei-Shaw/sub2api/internal/pkg/lmdetector"
	"github.com/Wei-Shaw/sub2api/internal/pkg/modeltrace"
)

const (
	modelTraceAlertKindMismatch             = "mismatch"
	modelTraceAlertKindMinorMismatch        = "minor_mismatch"
	modelTraceAlertKindSuspectedDegradation = "suspected_degradation"
	modelTraceAlertKindProbeError           = "probe_error"
	modelTraceConsecutiveFailureThreshold   = 2

	modelTraceSeverityMinor  = "minor"
	modelTraceSeveritySevere = "severe"

	modelTraceRecoveryFollowUpChecks     = 2
	modelTraceRecoveryConfirmTarget      = 1 + modelTraceRecoveryFollowUpChecks
	modelTraceRecoveryConfirmInterval    = 15 * time.Minute
	modelTraceResumeWriteRetryDelay      = time.Hour
	modelTraceMaxDisplayAccountNameRunes = 80
)

type ModelTraceAlertState struct {
	Kind          string    `json:"kind,omitempty"`
	ExpectedModel string    `json:"expected_model"`
	DetectedModel string    `json:"detected_model"`
	NotifiedAt    time.Time `json:"notified_at"`
}

// ModelTraceAutoPauseState tracks an account whose business traffic and regular
// fingerprint monitoring were paused due to a severe fingerprint mismatch.
type ModelTraceAutoPauseState struct {
	Active                bool      `json:"active"`
	PausedAt              time.Time `json:"paused_at"`
	NextProbeAt           time.Time `json:"next_probe_at"`
	TriggerModel          string    `json:"trigger_model"`
	ExpectedModel         string    `json:"expected_model"`
	DetectedModel         string    `json:"detected_model"`
	Severity              string    `json:"severity,omitempty"`
	RetryCount            int       `json:"retry_count,omitempty"`
	RecoveryConfirmations int       `json:"recovery_confirmations,omitempty"`
	RecoveryConfirmTarget int       `json:"recovery_confirm_target,omitempty"`
	LastRecoveryConfirmAt time.Time `json:"last_recovery_confirm_at,omitempty"`
}

func (a *ModelTraceAutoPauseState) isActive() bool {
	return a != nil && a.Active
}

func (a *ModelTraceAutoPauseState) effectiveRecoveryConfirmTarget() int {
	if a != nil && a.RecoveryConfirmTarget >= modelTraceRecoveryConfirmTarget {
		return a.RecoveryConfirmTarget
	}
	return modelTraceRecoveryConfirmTarget
}

func (a *ModelTraceAutoPauseState) isConfirmingRecovery() bool {
	return a.isActive() && a.RecoveryConfirmations > 0
}

func (a *ModelTraceAutoPauseState) resetRecoveryConfirmation() {
	if a == nil {
		return
	}
	a.RecoveryConfirmations = 0
	a.RecoveryConfirmTarget = 0
	a.LastRecoveryConfirmAt = time.Time{}
}

func (a *ModelTraceAutoPauseState) isConfirmationModel(accountCfg *ModelTraceAccountConfig, modelID string) bool {
	if a == nil || a.TriggerModel == "" || a.TriggerModel == modelID {
		return true
	}
	if accountCfg == nil || len(accountCfg.Models) == 0 {
		return true
	}
	_, triggerStillMonitored := accountCfg.Models[a.TriggerModel]
	return !triggerStillMonitored
}

func (a *ModelTraceAlertState) effectiveKind() string {
	if a == nil || a.Kind == "" {
		return modelTraceAlertKindMismatch
	}
	return a.Kind
}

func modelTraceFormatAccountLabel(account *Account) string {
	if account == nil {
		return "未知账号"
	}
	var b strings.Builder
	lastSpace := false
	runes := 0
	for _, r := range strings.TrimSpace(account.Name) {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			if b.Len() > 0 && !lastSpace {
				_ = b.WriteByte(' ')
				lastSpace = true
				runes++
			}
			continue
		}
		if runes >= modelTraceMaxDisplayAccountNameRunes {
			_, _ = b.WriteString("...")
			break
		}
		_, _ = b.WriteRune(r)
		lastSpace = false
		runes++
	}
	cleanName := strings.TrimSpace(b.String())
	if cleanName == "" {
		return fmt.Sprintf("未命名（ID：%d）", account.ID)
	}
	return fmt.Sprintf("%s（ID：%d）", cleanName, account.ID)
}

type parsedModelTraceModel struct {
	prefix string
	major  int
	minor  int
	tier   string
}

func parseModelTraceVersionedModel(modelID string) (parsedModelTraceModel, bool) {
	normalized := strings.ToLower(strings.TrimSpace(modelID))
	if normalized == "" {
		return parsedModelTraceModel{}, false
	}
	parts := strings.Split(normalized, "-")
	for i, part := range parts {
		major, minor, ok := parseModelTraceVersionToken(part)
		if !ok {
			continue
		}
		prefix := strings.Join(parts[:i], "-")
		if prefix == "" {
			return parsedModelTraceModel{}, false
		}
		tier := strings.Join(parts[i+1:], "-")
		return parsedModelTraceModel{
			prefix: prefix,
			major:  major,
			minor:  minor,
			tier:   tier,
		}, true
	}
	return parsedModelTraceModel{}, false
}

func parseModelTraceVersionToken(token string) (int, int, bool) {
	token = strings.TrimPrefix(token, "v")
	if token == "" {
		return 0, 0, false
	}
	dot := strings.IndexByte(token, '.')
	if dot < 0 {
		major, err := strconv.Atoi(token)
		if err != nil || major < 0 {
			return 0, 0, false
		}
		return major, 0, true
	}
	majorStr := token[:dot]
	minorStr := token[dot+1:]
	if majorStr == "" || minorStr == "" || strings.ContainsRune(minorStr, '.') {
		return 0, 0, false
	}
	major, err1 := strconv.Atoi(majorStr)
	minor, err2 := strconv.Atoi(minorStr)
	if err1 != nil || err2 != nil || major < 0 || minor < 0 {
		return 0, 0, false
	}
	return major, minor, true
}

// modelTraceMismatchSeverity distinguishes adjacent minor-version drift within
// the same family and tier (e.g. gpt-6.3-astra -> gpt-6.2-astra) from severe
// degradation or cross-tier/cross-generation mismatches (e.g. -> gpt-5.6-luna).
func modelTraceMismatchSeverity(expected, detected string) string {
	exp, expOK := parseModelTraceVersionedModel(expected)
	det, detOK := parseModelTraceVersionedModel(detected)
	if !expOK || !detOK {
		return modelTraceSeveritySevere
	}
	if exp.prefix != det.prefix || exp.tier != det.tier || exp.major != det.major {
		return modelTraceSeveritySevere
	}
	diff := exp.minor - det.minor
	if diff < 0 {
		diff = -diff
	}
	if diff <= 1 {
		return modelTraceSeverityMinor
	}
	return modelTraceSeveritySevere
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

func modelTraceIsSevereSuspectedDegradation(record *ModelTraceRecord, kind string) bool {
	if record == nil || kind != modelTraceAlertKindSuspectedDegradation {
		return false
	}
	return modelTraceMismatchSeverity(record.ExpectedModel, record.DetectedModel) == modelTraceSeveritySevere
}

func modelTraceHasIncompleteProbeSamples(record *ModelTraceRecord) bool {
	if record == nil {
		return false
	}
	if strings.TrimSpace(record.Error) != "" {
		return true
	}
	for _, req := range record.Requests {
		if strings.TrimSpace(req.Error) != "" || !req.ValidSample {
			return true
		}
	}
	return false
}

func modelTraceUnhealthyShouldPause(record *ModelTraceRecord, kind string, streak int) bool {
	if record == nil || kind == "" {
		return false
	}
	if modelTraceIsSevereSuspectedDegradation(record, kind) {
		return true
	}
	if streak < modelTraceConsecutiveFailureThreshold {
		return false
	}
	if kind == modelTraceAlertKindProbeError {
		return true
	}
	// Minor adjacent-version uncalibrated drift pauses after consecutive rounds only
	// when requests are actually failing/incomplete (e.g. stream_incomplete), not when
	// probe_count was intentionally configured below 3 with all samples healthy.
	return modelTraceHasIncompleteProbeSamples(record)
}

func modelTraceUnhealthyShouldAct(record *ModelTraceRecord, kind string, streak int) bool {
	if kind == "" {
		return false
	}
	return modelTraceIsSevereSuspectedDegradation(record, kind) || streak >= modelTraceConsecutiveFailureThreshold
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

func (s *ModelTraceService) formatAlertTime(t time.Time) string {
	if t.IsZero() {
		t = s.now()
	}
	if s.location != nil {
		return t.In(s.location).Format(time.RFC3339)
	}
	return t.UTC().Format(time.RFC3339)
}

func (s *ModelTraceService) hasOtherSevereModel(accountCfg *ModelTraceAccountConfig, currentModelID string) bool {
	if accountCfg == nil || !accountCfg.AutoPause.isActive() {
		return false
	}
	pausedAt := accountCfg.AutoPause.PausedAt
	for modelID, model := range accountCfg.Models {
		if modelID == currentModelID || model == nil || model.Latest == nil {
			continue
		}
		if model.Latest.TestedAt.Before(pausedAt) {
			continue
		}
		if model.Latest.MatchStatus == "mismatch" &&
			model.Latest.MismatchSeverity == modelTraceSeveritySevere {
			return true
		}
		if model.Latest.MatchStatus == "inconclusive" && model.Latest.AccountPaused {
			return true
		}
	}
	return false
}

func (s *ModelTraceService) applyAutoRecoveryIfEligible(
	ctx context.Context,
	account *Account,
	accountCfg *ModelTraceAccountConfig,
	modelID string,
	model *ModelTraceModelConfig,
	cfg ModelTraceGlobalConfig,
) bool {
	if account == nil || accountCfg == nil || !accountCfg.AutoPause.isActive() {
		return false
	}
	// If an administrator manually resumed scheduling, clear auto-pause state.
	if account.Schedulable {
		accountCfg.AutoPause = nil
		return true
	}
	if !cfg.AutoRecoverPausedAccount {
		return false
	}
	if s.hasOtherSevereModel(accountCfg, modelID) {
		return false
	}
	record := model.Latest
	if record == nil {
		return false
	}
	ap := accountCfg.AutoPause
	target := ap.effectiveRecoveryConfirmTarget()
	probeAt := record.TestedAt
	if probeAt.IsZero() {
		probeAt = s.now()
	}

	if ap.RecoveryConfirmations > 0 {
		if !ap.isConfirmationModel(accountCfg, modelID) {
			return false
		}
		// Require the 15-minute confirmation interval to elapse before advancing progress;
		// rapid manual re-tests must not bypass the 30-minute confirmation window.
		if probeAt.Before(ap.NextProbeAt) {
			record.RecoveryConfirmations = ap.RecoveryConfirmations
			record.RecoveryConfirmTarget = target
			return true
		}
	}

	nextConfirmations := ap.RecoveryConfirmations + 1
	if nextConfirmations < target {
		ap.RecoveryConfirmations = nextConfirmations
		ap.RecoveryConfirmTarget = target
		ap.LastRecoveryConfirmAt = probeAt
		ap.NextProbeAt = probeAt.Add(modelTraceRecoveryConfirmInterval)
		record.RecoveryConfirmations = nextConfirmations
		record.RecoveryConfirmTarget = target
		model.Alert = nil
		return true
	}

	if err := s.accountRepo.SetSchedulable(ctx, account.ID, true); err != nil {
		record.ActionError = "Could not resume account scheduling"
		ap.RecoveryConfirmations = target - 1
		ap.RecoveryConfirmTarget = target
		ap.NextProbeAt = probeAt.Add(modelTraceResumeWriteRetryDelay)
		return true
	}
	account.Schedulable = true
	record.AccountResumed = true
	record.RecoveryConfirmations = target
	record.RecoveryConfirmTarget = target
	accountCfg.AutoPause = nil
	model.Alert = nil

	if cfg.NotifyOnMismatch {
		detail := fmt.Sprintf(
			"指纹连续 %d 次复检正常（含 %d 次间隔 15 分钟复核），已自动恢复账号业务调度与常规指纹监控",
			target,
			modelTraceRecoveryFollowUpChecks,
		)
		if record.MatchStatus == "mismatch" && record.MismatchSeverity == modelTraceSeverityMinor {
			detail = fmt.Sprintf(
				"连续 %d 次复检通过（含 %d 次间隔 15 分钟复核，最近一次为轻度同系列版本漂移、无严重降质），已自动恢复账号业务调度与常规指纹监控",
				target,
				modelTraceRecoveryFollowUpChecks,
			)
		}
		message := fmt.Sprintf(
			"【Sub2】ModelTrace 指纹恢复正常（已自动放开）\n账号：%s\n预期模型：%q\n复检指纹：%q\n归因概率：%.1f%%\n处理：%s\n检测时间：%s",
			modelTraceFormatAccountLabel(account),
			record.ExpectedModel,
			record.DetectedModel,
			record.Probability*100,
			detail,
			s.formatAlertTime(record.TestedAt),
		)
		if s.notificationSender == nil || s.notificationSender.SendText(ctx, message) != nil {
			record.NotificationStatus = "failed"
		} else {
			record.NotificationStatus = "sent"
		}
	}
	return true
}

func (s *ModelTraceService) applySevereAutoPauseState(
	ctx context.Context,
	account *Account,
	accountCfg *ModelTraceAccountConfig,
	modelID string,
	record *ModelTraceRecord,
	detectedLabel string,
	cfg ModelTraceGlobalConfig,
) (wasAutoPaused bool, wasConfirming bool) {
	wasAutoPaused = accountCfg != nil && accountCfg.AutoPause.isActive()
	wasConfirming = wasAutoPaused && accountCfg.AutoPause.isConfirmingRecovery()
	baseTime := record.TestedAt
	if baseTime.IsZero() {
		baseTime = s.now()
	}
	cooldownHours := cfg.effectiveAutoRecoveryCooldownHours()
	nextProbeAt := baseTime.Add(time.Duration(cooldownHours) * time.Hour)

	if cfg.PauseOnMismatch {
		if !account.Schedulable {
			record.AccountPaused = true
		} else if err := s.accountRepo.SetSchedulable(ctx, account.ID, false); err != nil {
			record.ActionError = "Could not pause account scheduling"
		} else {
			account.Schedulable = false
			record.AccountPaused = true
		}
		if record.AccountPaused && accountCfg != nil {
			if wasAutoPaused {
				accountCfg.AutoPause.Active = true
				accountCfg.AutoPause.NextProbeAt = nextProbeAt
				accountCfg.AutoPause.TriggerModel = modelID
				accountCfg.AutoPause.ExpectedModel = record.ExpectedModel
				accountCfg.AutoPause.DetectedModel = detectedLabel
				accountCfg.AutoPause.Severity = modelTraceSeveritySevere
				accountCfg.AutoPause.RetryCount++
				accountCfg.AutoPause.resetRecoveryConfirmation()
			} else {
				accountCfg.AutoPause = &ModelTraceAutoPauseState{
					Active:        true,
					PausedAt:      baseTime,
					NextProbeAt:   nextProbeAt,
					TriggerModel:  modelID,
					ExpectedModel: record.ExpectedModel,
					DetectedModel: detectedLabel,
					Severity:      modelTraceSeveritySevere,
				}
			}
		}
		return wasAutoPaused, wasConfirming
	}

	if wasAutoPaused && !account.Schedulable {
		record.AccountPaused = true
		accountCfg.AutoPause.NextProbeAt = nextProbeAt
		accountCfg.AutoPause.TriggerModel = modelID
		accountCfg.AutoPause.ExpectedModel = record.ExpectedModel
		accountCfg.AutoPause.DetectedModel = detectedLabel
		accountCfg.AutoPause.Severity = modelTraceSeveritySevere
		accountCfg.AutoPause.RetryCount++
		accountCfg.AutoPause.resetRecoveryConfirmation()
	}
	return wasAutoPaused, wasConfirming
}

func (s *ModelTraceService) applyMismatchPolicy(
	ctx context.Context,
	account *Account,
	accountCfg *ModelTraceAccountConfig,
	modelID string,
	model *ModelTraceModelConfig,
	cfg ModelTraceGlobalConfig,
) {
	record := model.Latest
	severity := record.MismatchSeverity
	if severity == "" {
		severity = modelTraceMismatchSeverity(record.ExpectedModel, record.DetectedModel)
		record.MismatchSeverity = severity
	}

	// Minor adjacent-version drift (e.g. gpt-6.3-astra -> gpt-6.2-astra) never pauses the account.
	if severity == modelTraceSeverityMinor {
		if accountCfg.AutoPause.isActive() {
			if s.applyAutoRecoveryIfEligible(ctx, account, accountCfg, modelID, model, cfg) {
				return
			}
		}
		if !cfg.NotifyOnMismatch {
			return
		}
		if alert := model.Alert; alert != nil &&
			alert.effectiveKind() == modelTraceAlertKindMinorMismatch &&
			alert.ExpectedModel == record.ExpectedModel &&
			alert.DetectedModel == record.DetectedModel &&
			record.TestedAt.Before(alert.NotifiedAt.Add(time.Duration(cfg.NotificationCooldownMinutes)*time.Minute)) {
			record.NotificationStatus = "cooldown"
			return
		}
		message := fmt.Sprintf(
			"【Sub2】ModelTrace 轻度指纹漂移\n账号：%s\n预期模型：%q\n检测指纹：%q\n归因概率：%.1f%%\n处理：同系列邻近版本漂移，仅提醒未暂停账号与监控\n检测时间：%s",
			modelTraceFormatAccountLabel(account),
			record.ExpectedModel,
			record.DetectedModel,
			record.Probability*100,
			s.formatAlertTime(record.TestedAt),
		)
		if s.notificationSender == nil || s.notificationSender.SendText(ctx, message) != nil {
			record.NotificationStatus = "failed"
			return
		}
		record.NotificationStatus = "sent"
		model.Alert = &ModelTraceAlertState{
			Kind:          modelTraceAlertKindMinorMismatch,
			ExpectedModel: record.ExpectedModel,
			DetectedModel: record.DetectedModel,
			NotifiedAt:    record.TestedAt,
		}
		return
	}

	// Severe mismatch (e.g. gpt-6.3-astra -> gpt-5.6-luna).
	wasAutoPaused, wasConfirming := s.applySevereAutoPauseState(ctx, account, accountCfg, modelID, record, record.DetectedModel, cfg)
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
		if cfg.AutoRecoverPausedAccount && accountCfg != nil && accountCfg.AutoPause.isActive() {
			cooldownHours := cfg.effectiveAutoRecoveryCooldownHours()
			if wasConfirming {
				action = fmt.Sprintf(
					"复检确认期再次检出严重异常，已终止放开并继续暂停账号调用与常规监控，预计 %d 小时后（%s）再次复检",
					cooldownHours,
					s.formatAlertTime(accountCfg.AutoPause.NextProbeAt),
				)
			} else if wasAutoPaused {
				action = fmt.Sprintf(
					"复检仍为严重异常，继续暂停账号调用与常规监控，预计 %d 小时后（%s）再次复检",
					cooldownHours,
					s.formatAlertTime(accountCfg.AutoPause.NextProbeAt),
				)
			} else {
				action = fmt.Sprintf(
					"账号业务调度与常规指纹监控已暂停，预计 %d 小时后（%s）自动复检，首次正常后再按 15 分钟间隔连续复核 %d 次通过后自动放开",
					cooldownHours,
					s.formatAlertTime(accountCfg.AutoPause.NextProbeAt),
					modelTraceRecoveryFollowUpChecks,
				)
			}
		} else {
			action = "账号业务调度与常规指纹监控已暂停，需管理员手动恢复"
		}
	} else if record.ActionError != "" {
		action = "暂停账号失败，请人工处理"
	}
	message := fmt.Sprintf("【Sub2】ModelTrace 严重指纹异常\n账号：%s\n预期模型：%q\n检测指纹：%q\n归因概率：%.1f%%\n处理：%s\n检测时间：%s",
		modelTraceFormatAccountLabel(account), record.ExpectedModel, record.DetectedModel, record.Probability*100, action, s.formatAlertTime(record.TestedAt))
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
	accountCfg *ModelTraceAccountConfig,
	modelID string,
	model *ModelTraceModelConfig,
	cfg ModelTraceGlobalConfig,
	kind string,
	streak int,
	extendExistingPause bool,
) bool {
	record := model.Latest
	if record == nil {
		return false
	}

	shouldPause := extendExistingPause || modelTraceUnhealthyShouldPause(record, kind, streak)
	wasAutoPaused := accountCfg != nil && accountCfg.AutoPause.isActive()
	wasConfirming := wasAutoPaused && accountCfg.AutoPause.isConfirmingRecovery()
	actionExecuted := false

	if shouldPause && (cfg.PauseOnMismatch || (wasAutoPaused && !account.Schedulable)) {
		detectedLabel := strings.TrimSpace(record.DetectedModel)
		if detectedLabel == "" {
			detectedLabel = "Unknown"
		}
		wasAutoPaused, wasConfirming = s.applySevereAutoPauseState(ctx, account, accountCfg, modelID, record, detectedLabel, cfg)
		actionExecuted = true
	}

	if !cfg.NotifyOnMismatch {
		return actionExecuted
	}

	alertDetected := strings.ToLower(strings.TrimSpace(record.DetectedModel))
	if alert := model.Alert; alert != nil &&
		alert.effectiveKind() == kind &&
		alert.ExpectedModel == record.ExpectedModel &&
		alert.DetectedModel == alertDetected &&
		record.TestedAt.Before(alert.NotifiedAt.Add(time.Duration(cfg.NotificationCooldownMinutes)*time.Minute)) {
		record.NotificationStatus = "cooldown"
		return true
	}

	action := "仅提醒未自动暂停调度，请人工排查"
	if record.AccountPaused {
		if cfg.AutoRecoverPausedAccount && accountCfg != nil && accountCfg.AutoPause.isActive() {
			cooldownHours := cfg.effectiveAutoRecoveryCooldownHours()
			if wasConfirming {
				action = fmt.Sprintf(
					"复检确认期探测异常，已终止放开并继续暂停账号调用与常规监控，预计 %d 小时后（%s）再次复检",
					cooldownHours,
					s.formatAlertTime(accountCfg.AutoPause.NextProbeAt),
				)
			} else if wasAutoPaused {
				action = fmt.Sprintf(
					"复检仍探测异常，继续暂停账号调用与常规监控，预计 %d 小时后（%s）再次复检",
					cooldownHours,
					s.formatAlertTime(accountCfg.AutoPause.NextProbeAt),
				)
			} else {
				action = fmt.Sprintf(
					"账号业务调度与常规指纹监控已暂停，预计 %d 小时后（%s）自动复检，首次正常后再按 15 分钟间隔连续复核 %d 次通过后自动放开",
					cooldownHours,
					s.formatAlertTime(accountCfg.AutoPause.NextProbeAt),
					modelTraceRecoveryFollowUpChecks,
				)
			}
		} else {
			action = "账号业务调度与常规指纹监控已暂停，需管理员手动恢复"
		}
	} else if record.ActionError != "" {
		action = "暂停账号失败，请人工处理"
	}

	validSamples, totalSamples := modelTraceSampleCounts(record)
	reason := modelTracePrimaryError(record)
	accountLabel := modelTraceFormatAccountLabel(account)
	var message string
	if kind == modelTraceAlertKindSuspectedDegradation {
		message = fmt.Sprintf(
			"【Sub2】ModelTrace 疑似降质/探测异常\n账号：%s\n预期模型：%q\n疑似指纹：%q（未校准，有效样本 %d/%d）\n连续异常：%d 轮\n本轮报错：%s\n处理：%s\n检测时间：%s",
			accountLabel, record.ExpectedModel, record.DetectedModel, validSamples, totalSamples, streak, reason, action, s.formatAlertTime(record.TestedAt),
		)
	} else if streak < modelTraceConsecutiveFailureThreshold && wasAutoPaused {
		message = fmt.Sprintf(
			"【Sub2】ModelTrace 复检探测异常\n账号：%s\n预期模型：%q\n本轮有效样本：%d/%d\n失败原因：%s\n处理：%s\n检测时间：%s",
			accountLabel, record.ExpectedModel, validSamples, totalSamples, reason, action, s.formatAlertTime(record.TestedAt),
		)
	} else {
		message = fmt.Sprintf(
			"【Sub2】ModelTrace 探测连续失败\n账号：%s\n预期模型：%q\n连续异常：%d 轮（本轮有效样本 %d/%d）\n失败原因：%s\n处理：%s\n检测时间：%s",
			accountLabel, record.ExpectedModel, streak, validSamples, totalSamples, reason, action, s.formatAlertTime(record.TestedAt),
		)
	}
	if s.notificationSender == nil || s.notificationSender.SendText(ctx, message) != nil {
		record.NotificationStatus = "failed"
		return true
	}
	record.NotificationStatus = "sent"
	model.Alert = &ModelTraceAlertState{
		Kind:          kind,
		ExpectedModel: record.ExpectedModel,
		DetectedModel: alertDetected,
		NotifiedAt:    record.TestedAt,
	}
	return true
}

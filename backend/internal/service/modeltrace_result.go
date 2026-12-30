package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

func (s *ModelTraceService) saveProbeResult(ctx context.Context, accountID int64, modelID string, record *ModelTraceRecord) (*ModelTraceRecord, error) {
	ctx = context.WithoutCancel(ctx)
	saveCtx, saveCancel := context.WithTimeout(ctx, 5*time.Second)
	defer saveCancel()
	mu := s.getConfigLock(accountID)
	mu.Lock()
	defer mu.Unlock()
	account, err := s.accountRepo.GetByID(saveCtx, accountID)
	if err != nil {
		return nil, err
	}
	cfg := DecodeModelTraceConfig(account.Extra)
	if cfg == nil {
		logger.FromContext(ctx).Info("modeltrace.result_discarded", zap.String("reason", "monitor_removed"))
		return record, nil
	}
	model, exists := cfg.Models[modelID]
	if !exists {
		logger.FromContext(ctx).Info("modeltrace.result_discarded", zap.String("reason", "model_removed"))
		return record, nil
	}
	if model == nil {
		model = &ModelTraceModelConfig{}
		cfg.Models[modelID] = model
	}
	policy := s.GetGlobalConfig(saveCtx)
	record.MatchStatus = modelTraceMatchStatus(record, policy)
	if record.MatchStatus == "mismatch" {
		record.MismatchSeverity = modelTraceMismatchSeverity(record.ExpectedModel, record.DetectedModel)
	}
	mappingChanged := !modelTraceAccountSupported(account) || !strings.EqualFold(strings.TrimSpace(account.GetMappedModel(modelID)), record.ExpectedModel)
	if mappingChanged {
		record.MatchStatus = "inconclusive"
		record.MismatchSeverity = ""
		record.ActionError = "Model mapping changed during probe; repeat the probe"
	}
	if model.Latest != nil {
		model.History = append([]ModelTraceRecord{*model.Latest}, model.History...)
		if len(model.History) > ModelTraceMaxHistory {
			model.History = model.History[:ModelTraceMaxHistory]
		}
	}
	model.Latest = record
	if record.MatchStatus == "match" {
		model.Alert = nil
	}
	now := s.now()
	cfg.LastRunAt = &now
	if err := s.accountRepo.UpdateExtra(saveCtx, accountID, map[string]any{ModelTraceExtraKey: cfg}); err != nil {
		return nil, fmt.Errorf("save modeltrace result: %w", err)
	}
	if !mappingChanged && cfg.IsEnabled() {
		actionExecuted := false
		switch {
		case record.MatchStatus == "match" && cfg.AutoPause.isActive():
			actionCtx, actionCancel := context.WithTimeout(ctx, 15*time.Second)
			actionExecuted = s.applyAutoRecoveryIfEligible(actionCtx, account, cfg, modelID, model, policy)
			actionCancel()
		case record.MatchStatus == "mismatch" && (policy.NotifyOnMismatch || policy.PauseOnMismatch || cfg.AutoPause.isActive()):
			actionCtx, actionCancel := context.WithTimeout(ctx, 15*time.Second)
			s.applyMismatchPolicy(actionCtx, account, cfg, modelID, model, policy)
			actionCancel()
			actionExecuted = true
		default:
			extendExistingPause := false
			if cfg.AutoPause.isActive() {
				if account.Schedulable {
					cfg.AutoPause = nil
					actionExecuted = true
				} else if record.MatchStatus == "inconclusive" && policy.AutoRecoverPausedAccount && !isModelTraceCanceledError(record.Error) {
					probeAt := record.TestedAt
					if probeAt.IsZero() {
						probeAt = now
					}
					if cfg.AutoPause.isConfirmingRecovery() && cfg.AutoPause.isConfirmationModel(cfg, modelID) {
						extendExistingPause = true
					} else if !cfg.AutoPause.isConfirmingRecovery() && !probeAt.Before(cfg.AutoPause.NextProbeAt) {
						extendExistingPause = true
					}
				}
			}
			kind := modelTraceUnhealthyKind(record, policy)
			streak := 0
			if kind != "" {
				streak = modelTraceUnhealthyStreak(record, model.History, policy)
			}
			if extendExistingPause {
				// Recovery reprobe or confirmation returned inconclusive (not canceled):
				// treat it as an abnormal recovery attempt and restart the full cooldown
				// (e.g. 24h) instead of retrying hourly.
				if kind == "" {
					kind = modelTraceAlertKindProbeError
					streak = 1
				}
				actionCtx, actionCancel := context.WithTimeout(ctx, 15*time.Second)
				if s.applyUnhealthyPolicy(actionCtx, account, cfg, modelID, model, policy, kind, streak, true) {
					actionExecuted = true
				}
				actionCancel()
			} else if (policy.NotifyOnMismatch || policy.PauseOnMismatch || cfg.AutoPause.isActive()) && modelTraceUnhealthyShouldAct(record, kind, streak) {
				actionCtx, actionCancel := context.WithTimeout(ctx, 15*time.Second)
				if s.applyUnhealthyPolicy(actionCtx, account, cfg, modelID, model, policy, kind, streak, false) {
					actionExecuted = true
				}
				actionCancel()
			}
		}
		if actionExecuted {
			outcomeCtx, outcomeCancel := context.WithTimeout(ctx, 5*time.Second)
			defer outcomeCancel()
			if err := s.accountRepo.UpdateExtra(outcomeCtx, accountID, map[string]any{ModelTraceExtraKey: cfg}); err != nil {
				return nil, fmt.Errorf("save modeltrace action outcome: %w", err)
			}
		}
	}
	logger.FromContext(ctx).Info("modeltrace.result_saved", zap.Bool("success", record.Error == ""),
		zap.String("match_status", record.MatchStatus), zap.String("mismatch_severity", record.MismatchSeverity),
		zap.Bool("account_paused", record.AccountPaused), zap.Bool("account_resumed", record.AccountResumed),
		zap.String("notification_status", record.NotificationStatus), zap.String("action_error", record.ActionError))
	return record, nil
}

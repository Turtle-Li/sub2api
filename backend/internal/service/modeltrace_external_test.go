package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type modelTraceExternalSettingsStub struct {
	SettingRepository
	mu       sync.Mutex
	values   map[string]string
	setCalls int
}

func (s *modelTraceExternalSettingsStub) GetValue(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if value, ok := s.values[key]; ok {
		return value, nil
	}
	return "", ErrSettingNotFound
}

func (s *modelTraceExternalSettingsStub) Set(_ context.Context, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values == nil {
		s.values = make(map[string]string)
	}
	s.values[key] = value
	s.setCalls++
	return nil
}

type modelTraceExternalSenderStub struct {
	mu       sync.Mutex
	calls    int
	messages []string
	err      error
}

func (s *modelTraceExternalSenderStub) SendText(_ context.Context, message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.messages = append(s.messages, message)
	return s.err
}

func TestModelTraceExternalChallenges(t *testing.T) {
	svc := NewModelTraceService(nil, &modelTraceExternalSettingsStub{}, nil, nil)
	defaultResponse, err := svc.GenerateExternalChallenges(context.Background(), 0)
	require.NoError(t, err)
	require.Equal(t, 3, defaultResponse.Count)
	require.Equal(t, modelTraceLMDetector, defaultResponse.Detector)
	customResponse, err := svc.GenerateExternalChallenges(context.Background(), 1)
	require.NoError(t, err)
	require.Len(t, customResponse.Challenges, 1)
	_, err = svc.GenerateExternalChallenges(context.Background(), 4)
	require.Error(t, err)
	require.Contains(t, err.Error(), "MODELTRACE_EXTERNAL_INVALID")
}

func TestModelTraceExternalValidation(t *testing.T) {
	svc := NewModelTraceService(nil, &modelTraceExternalSettingsStub{}, nil, nil)
	base := ModelTraceExternalAnalyzeRequest{
		AccountLabel:  "local",
		ExpectedModel: "gpt-6-astra",
		Outputs:       []ModelTraceExternalOutputInput{{ExpectedCount: 1, Text: "1"}},
	}
	cases := []struct {
		name string
		edit func(*ModelTraceExternalAnalyzeRequest)
	}{
		{name: "empty label", edit: func(req *ModelTraceExternalAnalyzeRequest) { req.AccountLabel = "\t\n" }},
		{name: "invalid target", edit: func(req *ModelTraceExternalAnalyzeRequest) { req.TargetID = "bad target" }},
		{name: "invalid model", edit: func(req *ModelTraceExternalAnalyzeRequest) { req.ExpectedModel = "gpt model" }},
		{name: "invalid effort", edit: func(req *ModelTraceExternalAnalyzeRequest) { req.ReasoningEffort = "turbo" }},
		{name: "too many outputs", edit: func(req *ModelTraceExternalAnalyzeRequest) {
			req.Outputs = []ModelTraceExternalOutputInput{{}, {}, {}, {}}
		}},
		{name: "oversized output", edit: func(req *ModelTraceExternalAnalyzeRequest) {
			req.Outputs[0].Text = strings.Repeat("x", modelTraceExternalMaxText+1)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			req.Outputs = append([]ModelTraceExternalOutputInput(nil), base.Outputs...)
			tc.edit(&req)
			_, err := svc.AnalyzeExternalProbe(context.Background(), req)
			require.Error(t, err)
			require.Contains(t, err.Error(), "MODELTRACE_EXTERNAL_INVALID")
		})
	}
}

func TestModelTraceExternalDryRunDoesNotPersistOrNotify(t *testing.T) {
	settings := &modelTraceExternalSettingsStub{}
	sender := &modelTraceExternalSenderStub{}
	svc := NewModelTraceService(nil, settings, nil, nil)
	svc.notificationSender = sender
	notify := false
	response, err := svc.AnalyzeExternalProbe(context.Background(), ModelTraceExternalAnalyzeRequest{
		AccountLabel:  "local\taccount",
		ExpectedModel: "gpt-6-astra",
		Notify:        &notify,
		Outputs:       []ModelTraceExternalOutputInput{{ExpectedCount: 0, Text: "", Error: "upstream failed"}},
	})
	require.NoError(t, err)
	require.Equal(t, "local account", response.AccountLabel)
	require.Equal(t, "dry_run", response.Record.NotificationStatus)
	require.Equal(t, 0, settings.setCalls)
	require.Zero(t, sender.calls)
}

func TestModelTraceExternalErrorSanitizationRedactsSecrets(t *testing.T) {
	raw := "HTTP 401 Authorization: Bearer tok123 adm_sc_secret999 sk-live-abc api_key=xyz999 cookie: sid=1"
	sanitized := sanitizeModelTraceExternalError(raw)
	for _, forbidden := range []string{"tok123", "adm_sc_secret999", "sk-live-abc", "xyz999", "sid=1"} {
		require.NotContains(t, sanitized, forbidden)
	}
	require.Contains(t, sanitized, "[redacted]")
}

func TestModelTraceExternalAlertStateMachine(t *testing.T) {
	now := time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)
	cfgJSON, err := json.Marshal(ModelTraceGlobalConfig{
		Enabled:                     true,
		ProbeCount:                  3,
		IntervalSeconds:             1,
		ReasoningEffort:             "low",
		NotifyOnMismatch:            true,
		NotificationCooldownMinutes: 60,
		AllowedDetections:           defaultModelTraceAllowedDetections(),
	})
	require.NoError(t, err)

	settings := &modelTraceExternalSettingsStub{
		values: map[string]string{ModelTraceGlobalConfigKey: string(cfgJSON)},
	}
	sender := &modelTraceExternalSenderStub{}
	svc := NewModelTraceService(nil, settings, nil, nil)
	svc.notificationSender = sender
	svc.nowFunc = func() time.Time { return now }

	makeResp := func(expected, detected, status, severity string, prob float64, errMsg string) *ModelTraceExternalAnalyzeResponse {
		return &ModelTraceExternalAnalyzeResponse{
			TargetID:        "mac-main",
			AccountLabel:    "本地主力号",
			SourceHost:      "macbook",
			ExpectedModel:   expected,
			ReasoningEffort: "low",
			Record: &ModelTraceRecord{
				Detector:          modelTraceLMDetector,
				ExpectedModel:     expected,
				DetectedModel:     detected,
				Probability:       prob,
				ProbabilityStatus: "reference_calibrated",
				MatchStatus:       status,
				MismatchSeverity:  severity,
				Error:             errMsg,
				TestedAt:          now,
			},
		}
	}

	cfg := svc.GetGlobalConfig(context.Background())

	// 1. Healthy baseline stays silent and writes only once.
	res, err := svc.finishExternalProbe(context.Background(), true, cfg, "low", makeResp("gpt-6.3-astra", "gpt-6.3-astra", "match", "", 0.99, ""))
	require.NoError(t, err)
	require.False(t, res.AlertTriggered)
	require.Equal(t, 0, sender.calls)
	require.Equal(t, 1, settings.setCalls)

	// 2. Severe mismatch alerts Feishu immediately.
	now = now.Add(30 * time.Minute)
	res, err = svc.finishExternalProbe(context.Background(), true, cfg, "low", makeResp("gpt-6.3-astra", "gpt-5.6-luna", "mismatch", modelTraceSeveritySevere, 0.95, ""))
	require.NoError(t, err)
	require.True(t, res.AlertTriggered)
	require.Equal(t, modelTraceAlertKindMismatch, res.AlertKind)
	require.Equal(t, "sent", res.Record.NotificationStatus)
	require.Equal(t, 1, sender.calls)
	require.Contains(t, sender.messages[0], "本地账号严重指纹异常")
	require.Contains(t, sender.messages[0], "本地主力号（来源：macbook）")

	// 3. Repeated severe mismatch inside 60m cooldown is deduplicated.
	now = now.Add(30 * time.Minute)
	res, err = svc.finishExternalProbe(context.Background(), true, cfg, "low", makeResp("gpt-6.3-astra", "gpt-5.6-luna", "mismatch", modelTraceSeveritySevere, 0.94, ""))
	require.NoError(t, err)
	require.False(t, res.AlertTriggered)
	require.Equal(t, "cooldown", res.Record.NotificationStatus)
	require.Equal(t, 1, sender.calls)

	// 4. Recovery notice failure keeps HadAbnormalAlert so next healthy check retries.
	now = now.Add(30 * time.Minute)
	sender.err = errors.New("feishu timeout")
	res, err = svc.finishExternalProbe(context.Background(), true, cfg, "low", makeResp("gpt-6.3-astra", "gpt-6.3-astra", "match", "", 0.99, ""))
	require.NoError(t, err)
	require.False(t, res.AlertTriggered)
	require.Equal(t, "failed", res.Record.NotificationStatus)
	require.Equal(t, 2, sender.calls)

	// 5. Next healthy check succeeds in delivering recovery notice; subsequent healthy check stays silent.
	now = now.Add(30 * time.Minute)
	sender.err = nil
	res, err = svc.finishExternalProbe(context.Background(), true, cfg, "low", makeResp("gpt-6.3-astra", "gpt-6.3-astra", "match", "", 0.99, ""))
	require.NoError(t, err)
	require.True(t, res.AlertTriggered)
	require.Equal(t, "recovered", res.AlertKind)
	require.Equal(t, "sent", res.Record.NotificationStatus)
	require.Equal(t, 3, sender.calls)
	require.Contains(t, sender.messages[2], "本地账号指纹恢复正常")

	now = now.Add(30 * time.Minute)
	res, err = svc.finishExternalProbe(context.Background(), true, cfg, "low", makeResp("gpt-6.3-astra", "gpt-6.3-astra", "match", "", 0.99, ""))
	require.NoError(t, err)
	require.False(t, res.AlertTriggered)
	require.Equal(t, 3, sender.calls)

	// 6. Non-gpt-5.6-luna drift (e.g. gpt-6.2-astra or gpt-6-astra) classifies as minor,
	// alerts once, and does NOT trigger severe recovery notice when returning to match.
	now = now.Add(30 * time.Minute)
	require.Equal(t, modelTraceSeverityMinor, modelTraceMismatchSeverity("gpt-6.3-astra", "gpt-6-astra"))
	res, err = svc.finishExternalProbe(context.Background(), true, cfg, "low", makeResp("gpt-6.3-astra", "gpt-6-astra", "mismatch", modelTraceSeverityMinor, 0.91, ""))
	require.NoError(t, err)
	require.True(t, res.AlertTriggered)
	require.Equal(t, modelTraceAlertKindMinorMismatch, res.AlertKind)
	require.Equal(t, 4, sender.calls)
	require.Contains(t, sender.messages[3], "本地账号轻度指纹漂移")
	require.Contains(t, sender.messages[3], "非 gpt-5.6-luna 指纹波动")

	now = now.Add(30 * time.Minute)
	res, err = svc.finishExternalProbe(context.Background(), true, cfg, "low", makeResp("gpt-6.3-astra", "gpt-6.3-astra", "match", "", 0.99, ""))
	require.NoError(t, err)
	require.False(t, res.AlertTriggered)
	require.Equal(t, 4, sender.calls)
}

func TestModelTraceExternalConsecutiveFailureAlertsOnSecondRoundAndRecovers(t *testing.T) {
	now := time.Date(2026, 12, 30, 16, 0, 0, 0, time.UTC)
	cfgJSON, err := json.Marshal(ModelTraceGlobalConfig{
		Enabled:                     true,
		ProbeCount:                  3,
		IntervalSeconds:             1,
		ReasoningEffort:             "low",
		NotifyOnMismatch:            true,
		NotificationCooldownMinutes: 60,
		AllowedDetections:           defaultModelTraceAllowedDetections(),
	})
	require.NoError(t, err)
	settings := &modelTraceExternalSettingsStub{
		values: map[string]string{ModelTraceGlobalConfigKey: string(cfgJSON)},
	}
	sender := &modelTraceExternalSenderStub{}
	svc := NewModelTraceService(nil, settings, nil, nil)
	svc.notificationSender = sender
	svc.nowFunc = func() time.Time { return now }

	// Round 1 probe failure: streak=1 -> no alert.
	res, err := svc.AnalyzeExternalProbe(context.Background(), ModelTraceExternalAnalyzeRequest{
		TargetID:      "mac-fail",
		AccountLabel:  "本地异常号",
		ExpectedModel: "gpt-6.3-astra",
		Outputs:       []ModelTraceExternalOutputInput{{ExpectedCount: 300, Text: "", Error: "codex timeout"}},
	})
	require.NoError(t, err)
	require.Equal(t, 1, res.UnhealthyStreak)
	require.False(t, res.AlertTriggered)
	require.Equal(t, 0, sender.calls)

	// Round 2 consecutive failure: streak=2 -> Feishu alert sent.
	now = now.Add(30 * time.Minute)
	res, err = svc.AnalyzeExternalProbe(context.Background(), ModelTraceExternalAnalyzeRequest{
		TargetID:      "mac-fail",
		AccountLabel:  "本地异常号",
		ExpectedModel: "gpt-6.3-astra",
		Outputs:       []ModelTraceExternalOutputInput{{ExpectedCount: 300, Text: "", Error: "codex timeout"}},
	})
	require.NoError(t, err)
	require.Equal(t, 2, res.UnhealthyStreak)
	require.True(t, res.AlertTriggered)
	require.Equal(t, modelTraceAlertKindProbeError, res.AlertKind)
	require.Equal(t, "sent", res.Record.NotificationStatus)
	require.Equal(t, 1, sender.calls)
	require.Contains(t, sender.messages[0], "本地账号探测连续失败")

	// Global NotifyOnMismatch disabled returns disabled and does not send.
	disabledJSON, err := json.Marshal(ModelTraceGlobalConfig{NotifyOnMismatch: false})
	require.NoError(t, err)
	settings.values[ModelTraceGlobalConfigKey] = string(disabledJSON)
	now = now.Add(90 * time.Minute)
	res, err = svc.AnalyzeExternalProbe(context.Background(), ModelTraceExternalAnalyzeRequest{
		TargetID:      "mac-fail",
		AccountLabel:  "本地异常号",
		ExpectedModel: "gpt-6.3-astra",
		Outputs:       []ModelTraceExternalOutputInput{{ExpectedCount: 300, Text: "", Error: "codex timeout"}},
	})
	require.NoError(t, err)
	require.False(t, res.AlertTriggered)
	require.Equal(t, "disabled", res.Record.NotificationStatus)
	require.Equal(t, 1, sender.calls)
}

func TestModelTraceExternalPersistsSanitizedRecordAndListsInOrder(t *testing.T) {
	settings := &modelTraceExternalSettingsStub{}
	svc := NewModelTraceService(nil, settings, nil, nil)
	for _, label := range []string{"zeta", "alpha"} {
		_, err := svc.AnalyzeExternalProbe(context.Background(), ModelTraceExternalAnalyzeRequest{
			TargetID:      label,
			AccountLabel:  label,
			ExpectedModel: "gpt-6-astra",
			Outputs:       []ModelTraceExternalOutputInput{{ExpectedCount: 1, Text: "never-persist-this-output"}},
		})
		require.NoError(t, err)
	}
	settings.mu.Lock()
	raw := settings.values[ModelTraceExternalMonitorsKey]
	settings.mu.Unlock()
	require.NotContains(t, raw, "never-persist-this-output")
	monitors, err := svc.ListExternalMonitors(context.Background())
	require.NoError(t, err)
	require.Len(t, monitors, 2)
	require.Equal(t, "alpha", monitors[0].TargetID)
	require.Equal(t, "zeta", monitors[1].TargetID)
	require.NoError(t, svc.DeleteExternalMonitor(context.Background(), "alpha"))
	_, err = svc.ListExternalMonitors(context.Background())
	require.NoError(t, err)
	require.Error(t, svc.DeleteExternalMonitor(context.Background(), "missing"))
}

func TestModelTraceExternalStoreErrorsAreReturned(t *testing.T) {
	settings := &modelTraceExternalSettingsStub{values: map[string]string{ModelTraceExternalMonitorsKey: "{"}}
	svc := NewModelTraceService(nil, settings, nil, nil)
	_, err := svc.ListExternalMonitors(context.Background())
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrSettingNotFound))
}

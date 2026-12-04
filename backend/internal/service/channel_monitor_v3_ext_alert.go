package service

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/google/uuid"
)

const extMonitorEmailSourcePrefix = "ext_monitor_v3:"

type extMonitorOpsPrefs interface {
	GetEmailNotificationConfig(context.Context) (*OpsEmailNotificationConfig, error)
}

type extMonitorEmailSender interface {
	Send(context.Context, NotificationEmailSendInput) error
}

type ExtMonitorAlert struct {
	SourceType       string    `json:"source_type"`
	SourceID         string    `json:"source_id"`
	RuleName         string    `json:"rule_name"`
	Severity         string    `json:"severity"`
	AlertStatus      string    `json:"alert_status"`
	MetricType       string    `json:"metric_type"`
	AlertDescription string    `json:"alert_description"`
	TriggeredAt      time.Time `json:"triggered_at"`
}

type ExtMonitorAlertReceipt struct {
	Accepted   int `json:"accepted"`
	Suppressed int `json:"suppressed"`
}

var (
	extMonitorAlertIdentifier    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)
	errExtMonitorAlertSuppressed = errors.New("extension monitor alert suppressed by Core preference or quota")
)

func (s *ChannelMonitorV3Service) NotifyExtAlert(ctx context.Context, alert ExtMonitorAlert) (ExtMonitorAlertReceipt, error) {
	var receipt ExtMonitorAlertReceipt
	m := s.ext
	if m == nil || m.ops == nil || m.email == nil {
		return receipt, infraerrors.ServiceUnavailable("MONITOR_ALERT_UNAVAILABLE", "Core alert delivery is unavailable")
	}
	if m.ModuleState() != "ext" || !runtimegate.SharedWorkAllowed() {
		return receipt, infraerrors.ServiceUnavailable("MAINTENANCE_WINDOW", "Extension monitor alert delivery is paused")
	}
	if !extMonitorAlertIdentifier.MatchString(alert.SourceType) || len(alert.SourceType) > 48 ||
		!extMonitorAlertIdentifier.MatchString(alert.SourceID) || !extMonitorAlertIdentifier.MatchString(alert.MetricType) || len(alert.MetricType) > 64 ||
		!slices.Contains([]string{"P0", "P1", "P2", "P3"}, alert.Severity) ||
		!slices.Contains([]string{OpsAlertStatusFiring, OpsAlertStatusResolved}, alert.AlertStatus) ||
		strings.TrimSpace(alert.RuleName) == "" || utf8.RuneCountInString(alert.RuleName) > 128 ||
		strings.TrimSpace(alert.AlertDescription) == "" || utf8.RuneCountInString(alert.AlertDescription) > OpsAlertCustomMessageMaxRunes ||
		alert.TriggeredAt.IsZero() || alert.TriggeredAt.After(m.now().Add(2*time.Minute)) {
		return receipt, channelMonitorV3Invalid("Invalid monitor alert")
	}
	prefs, err := m.ops.GetEmailNotificationConfig(ctx)
	if err != nil {
		return receipt, err
	}
	if !alert.emailAllowed(prefs) {
		return receipt, nil
	}
	// Serialize the Core delivery/dedup check across blue/green processes. Core
	// owns both the recipient list and the shared rolling email rate budget.
	lock := newSingletonJobLock(nil, m.db, "ext-monitor-v3-email", time.Minute)
	ctx, release, ok := lock.try(ctx)
	if !ok {
		return receipt, infraerrors.ServiceUnavailable("MONITOR_ALERT_BUSY", "Core alert delivery is busy")
	}
	defer release()
	seen := map[string]bool{}
	failed := false
	for _, candidate := range prefs.Alert.Recipients {
		recipient, err := parseOpsAlertEmail(candidate)
		if err != nil || seen[strings.ToLower(recipient)] {
			continue
		}
		seen[strings.ToLower(recipient)] = true
		err = m.email.Send(ctx, NotificationEmailSendInput{
			Event: NotificationEmailEventOpsAlert, SourceType: extMonitorEmailSourcePrefix + alert.SourceType,
			SourceID: alert.SourceID, ReminderKey: alert.AlertStatus, RecipientEmail: recipient,
			Variables: map[string]string{
				"rule_name": OpsAlertSafeNotificationText(alert.RuleName, 128), "severity": opsEmailSeverityForOps(alert.Severity),
				"alert_status": alert.AlertStatus, "metric_type": alert.MetricType,
				"alert_description": OpsAlertSafeNotificationText(alert.AlertDescription, OpsAlertCustomMessageMaxRunes), "triggered_at": alert.TriggeredAt.UTC().Format(time.RFC3339),
			},
			BeforeSend: func(sendCtx context.Context) error { return m.authorizeAlertEmail(sendCtx, alert, recipient) },
		})
		switch {
		case err == nil:
			receipt.Accepted++
		case errors.Is(err, errExtMonitorAlertSuppressed):
			receipt.Suppressed++
		default:
			failed = true
		}
	}
	if failed {
		slog.Warn("ext_monitor_alert_delivery_failed")
		return receipt, infraerrors.ServiceUnavailable("MONITOR_ALERT_DELIVERY_FAILED", "Core did not accept one or more alert deliveries")
	}
	return receipt, nil
}

func (a ExtMonitorAlert) emailAllowed(cfg *OpsEmailNotificationConfig) bool {
	return cfg != nil && cfg.Alert.Enabled && shouldSendOpsAlertEmailByMinSeverity(cfg.Alert.MinSeverity, a.Severity) &&
		(a.AlertStatus != OpsAlertStatusResolved || cfg.Alert.IncludeResolvedAlerts)
}

func (m *ExtMonitorV3) authorizeAlertEmail(ctx context.Context, alert ExtMonitorAlert, recipient string) error {
	cfg, err := m.ops.GetEmailNotificationConfig(ctx)
	if err != nil {
		return err
	}
	if !alert.emailAllowed(cfg) || !slices.ContainsFunc(cfg.Alert.Recipients, func(email string) bool { return strings.EqualFold(strings.TrimSpace(email), recipient) }) {
		return errExtMonitorAlertSuppressed
	}
	if cfg.Alert.RateLimitPerHour <= 0 {
		return nil
	}
	if m.redis == nil {
		return errors.New("Core alert rate limiter is unavailable")
	}
	allowed, err := opsAlertDeliveryRateScript.Run(ctx, m.redis, []string{"ops:alert:delivery-rate:" + OpsAlertDeliveryEmail}, m.now().UnixMilli(), cfg.Alert.RateLimitPerHour, uuid.NewString()).Int()
	if err != nil {
		return err
	}
	if allowed != 1 {
		return errExtMonitorAlertSuppressed
	}
	return nil
}

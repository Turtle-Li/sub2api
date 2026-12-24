package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPaidFallbackDeliveryDecision(t *testing.T) {
	base := time.Date(2026, 12, 25, 3, 10, 43, 0, time.UTC)
	settings := service.PaidFallbackNotificationSettings{
		Enabled:              true,
		ReminderMinutes:      30,
		RecoveryQuietSeconds: 60,
	}

	t.Run("opens on first alert within reminder interval", func(t *testing.T) {
		kind, key, ok := paidFallbackDeliveryDecision("inc-1", base, base.Add(-30*time.Second), nil, settings)
		require.True(t, ok)
		require.Equal(t, "open", kind)
		require.Equal(t, "open:inc-1", key)
	})

	t.Run("suppresses stale reminder when fallback stopped 27 minutes ago", func(t *testing.T) {
		rem := base
		last := base.Add(3*time.Minute + 40*time.Second) // 03:14:23
		now := base.Add(30*time.Minute + 29*time.Second) // 03:41:12
		kind, key, ok := paidFallbackDeliveryDecision("inc-1", now, last, &rem, settings)
		require.False(t, ok)
		require.Empty(t, kind)
		require.Empty(t, key)
	})

	t.Run("suppresses reminder when no new attempt occurred after last reminder", func(t *testing.T) {
		rem := base
		last := base.Add(-5 * time.Second)
		now := base.Add(31 * time.Minute)
		_, _, ok := paidFallbackDeliveryDecision("inc-1", now, last, &rem, settings)
		require.False(t, ok)
	})

	t.Run("suppresses reminder before reminder interval elapses", func(t *testing.T) {
		rem := base
		last := base.Add(25 * time.Minute)
		now := base.Add(26 * time.Minute)
		_, _, ok := paidFallbackDeliveryDecision("inc-1", now, last, &rem, settings)
		require.False(t, ok)
	})

	t.Run("emits reminder when fallback is genuinely ongoing", func(t *testing.T) {
		rem := base
		last := base.Add(29 * time.Minute)
		now := base.Add(31 * time.Minute)
		kind, key, ok := paidFallbackDeliveryDecision("inc-1", now, last, &rem, settings)
		require.True(t, ok)
		require.Equal(t, "reminder", kind)
		require.Contains(t, key, "reminder:inc-1:")
	})

	t.Run("active window clamps cleanly for small and large settings", func(t *testing.T) {
		require.Equal(t, 10*time.Minute, paidFallbackReminderActiveWindow(settings))
		require.Equal(t, 10*time.Minute, paidFallbackReminderActiveWindow(service.PaidFallbackNotificationSettings{
			ReminderMinutes:      120,
			RecoveryQuietSeconds: 60,
		}))
		require.Equal(t, 100*time.Second, paidFallbackReminderActiveWindow(service.PaidFallbackNotificationSettings{
			ReminderMinutes:      5,
			RecoveryQuietSeconds: 30,
		}))
		require.Equal(t, 5*time.Minute, paidFallbackReminderActiveWindow(service.PaidFallbackNotificationSettings{
			ReminderMinutes:      5,
			RecoveryQuietSeconds: 600,
		}))
	})
}

func TestPaidFallbackAccountSupportsModel(t *testing.T) {
	t.Run("ordinary full-model OpenAI apikey account supports other models in group", func(t *testing.T) {
		acc := &service.Account{
			ID:          249,
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
		}
		require.True(t, paidFallbackAccountSupportsModel(acc, []byte(`{}`), []byte(`{}`), "gpt-6.2-sol"))
	})

	t.Run("image-only mapped account does not falsely mark text model recovered", func(t *testing.T) {
		acc := &service.Account{
			ID:          251,
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
		}
		creds := []byte(`{"model_mapping":{"gpt-image-1":"gpt-image-1"}}`)
		require.False(t, paidFallbackAccountSupportsModel(acc, creds, []byte(`{}`), "gpt-6.2-sol"))
		require.True(t, paidFallbackAccountSupportsModel(acc, creds, []byte(`{}`), "gpt-image-1"))
	})

	t.Run("wildcard mapped account supports matching model", func(t *testing.T) {
		acc := &service.Account{
			ID:          260,
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
		}
		creds := []byte(`{"model_mapping":{"gpt-6.*":"gpt-6.*"}}`)
		require.True(t, paidFallbackAccountSupportsModel(acc, creds, []byte(`{}`), "gpt-6.2-sol"))
		require.False(t, paidFallbackAccountSupportsModel(acc, creds, []byte(`{}`), "claude-opus-5-5"))
	})

	t.Run("paid fallback account or non-schedulable account cannot mark recovery", func(t *testing.T) {
		paidAcc := &service.Account{
			ID:          67,
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
		}
		require.False(t, paidFallbackAccountSupportsModel(paidAcc, []byte(`{}`), []byte(`{"paid_fallback":true}`), "gpt-6.2-sol"))

		pausedAcc := &service.Account{
			ID:          269,
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: false,
		}
		require.False(t, paidFallbackAccountSupportsModel(pausedAcc, []byte(`{}`), []byte(`{}`), "gpt-6.2-sol"))
	})
}

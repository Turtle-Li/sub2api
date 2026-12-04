package metrics

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/Turtle-Li/sub2-ext/internal/outbox"
	"github.com/stretchr/testify/require"
)

func TestMetricsExposition(t *testing.T) {
	m := New()
	m.Rejected("scope")
	m.Rejected("scope")
	m.DeadLetter("grant")
	m.Alert("grant", "authorization_or_throttle")
	m.Compensation("grant", "manual")
	m.MonitorLag(12)
	m.Pending = func(context.Context) ([]outbox.PendingStat, error) {
		return []outbox.PendingStat{{Kind: "grant", Count: 2, OldestSeconds: 7.5}}, nil
	}
	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	require.Equal(t, 200, w.Code)
	for _, line := range []string{`ext_outbox_pending_count{kind="grant"} 2`, `ext_outbox_oldest_age_seconds{kind="grant"} 7.5`, `ext_outbox_dead_letter_total{kind="grant"} 1`, `ext_outbox_alerts_total{kind="grant",reason="authorization_or_throttle"} 1`, `ext_outbox_compensations_total{kind="grant",reason="manual"} 1`, `ext_hmac_rejected_total{reason="scope"} 2`, `ext_monitor_facts_lag_seconds 12`} {
		require.Contains(t, w.Body.String(), line)
	}
}

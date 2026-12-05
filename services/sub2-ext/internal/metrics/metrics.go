package metrics

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/outbox"
)

type metricKey struct{ kind, reason string }
type Metrics struct {
	mu                   sync.Mutex
	rejected, dead, late map[string]uint64
	compensations        map[metricKey]uint64
	alerts               map[metricKey]uint64
	monitorLag           *float64
	shopWorkers          map[metricKey]uint64
	Pending              func(context.Context) ([]outbox.PendingStat, error)
}

func New() *Metrics {
	return &Metrics{rejected: make(map[string]uint64), dead: make(map[string]uint64), late: make(map[string]uint64), compensations: make(map[metricKey]uint64), alerts: make(map[metricKey]uint64), shopWorkers: make(map[metricKey]uint64)}
}
func (m *Metrics) Rejected(reason string)       { m.mu.Lock(); defer m.mu.Unlock(); m.rejected[reason]++ }
func (m *Metrics) DeadLetter(kind string)       { m.mu.Lock(); defer m.mu.Unlock(); m.dead[kind]++ }
func (m *Metrics) LateBucketClosed(kind string) { m.mu.Lock(); defer m.mu.Unlock(); m.late[kind]++ }
func (m *Metrics) Alert(kind, reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.alerts[metricKey{kind, reason}]++
}

func (m *Metrics) Compensation(kind, reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.compensations[metricKey{kind, reason}]++
}
func (m *Metrics) MonitorLag(seconds float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.monitorLag = &seconds
}

func (m *Metrics) ShopWorker(kind string, success bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := "error"
	if success {
		result = "ok"
	}
	m.shopWorkers[metricKey{kind, result}]++
}

func label(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var stats []outbox.PendingStat
	if m.Pending != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		var err error
		stats, err = m.Pending(ctx)
		cancel()
		if err != nil {
			http.Error(w, "outbox metrics unavailable", 503)
			return
		}
	}
	var b bytes.Buffer
	types := []struct{ name, kind string }{
		{"ext_outbox_pending_count", "gauge"}, {"ext_outbox_oldest_age_seconds", "gauge"}, {"ext_outbox_compensations_total", "counter"},
		{"ext_outbox_dead_letter_total", "counter"}, {"ext_outbox_late_bucket_closed_total", "counter"}, {"ext_outbox_alerts_total", "counter"}, {"ext_hmac_rejected_total", "counter"}, {"ext_monitor_facts_lag_seconds", "gauge"}, {"ext_shop_worker_cycles_total", "counter"},
	}
	m.mu.Lock()
	for _, metric := range types {
		fmt.Fprintf(&b, "# TYPE %s %s\n", metric.name, metric.kind)
		var samples []string
		switch metric.name {
		case "ext_outbox_pending_count":
			for _, s := range stats {
				samples = append(samples, fmt.Sprintf("{kind=%s} %d", label(s.Kind), s.Count))
			}
		case "ext_outbox_oldest_age_seconds":
			for _, s := range stats {
				samples = append(samples, fmt.Sprintf("{kind=%s} %g", label(s.Kind), s.OldestSeconds))
			}
		case "ext_outbox_dead_letter_total":
			for k, v := range m.dead {
				samples = append(samples, fmt.Sprintf("{kind=%s} %d", label(k), v))
			}
		case "ext_outbox_late_bucket_closed_total":
			for k, v := range m.late {
				samples = append(samples, fmt.Sprintf("{kind=%s} %d", label(k), v))
			}
		case "ext_hmac_rejected_total":
			for k, v := range m.rejected {
				samples = append(samples, fmt.Sprintf("{reason=%s} %d", label(k), v))
			}
		case "ext_outbox_alerts_total":
			for k, v := range m.alerts {
				samples = append(samples, fmt.Sprintf("{kind=%s,reason=%s} %d", label(k.kind), label(k.reason), v))
			}
		case "ext_outbox_compensations_total":
			for k, v := range m.compensations {
				samples = append(samples, fmt.Sprintf("{kind=%s,reason=%s} %d", label(k.kind), label(k.reason), v))
			}
		case "ext_shop_worker_cycles_total":
			for k, v := range m.shopWorkers {
				samples = append(samples, fmt.Sprintf("{worker=%s,result=%s} %d", label(k.kind), label(k.reason), v))
			}
		case "ext_monitor_facts_lag_seconds":
			if m.monitorLag != nil {
				samples = append(samples, fmt.Sprintf(" %g", *m.monitorLag))
			}
		}
		slices.Sort(samples)
		for _, sample := range samples {
			fmt.Fprintln(&b, metric.name+sample)
		}
	}
	m.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write(b.Bytes())
}

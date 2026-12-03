package service

import (
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const (
	upscaleMetricsRingCapacity    = 200
	upscaleLatencySampleCapacity  = 128
)

// UpscaleDispatchEvent captures one sanitized upscale routing trace for the admin dispatch monitor.
// Never store raw images, prompts, bearer tokens, or signed URLs.
type UpscaleDispatchEvent struct {
	ID           string    `json:"id"`
	Timestamp    time.Time `json:"ts"`
	WorkClass    string    `json:"work_class"`
	Scale        int       `json:"scale"`
	SourceWidth  int       `json:"source_width"`
	SourceHeight int       `json:"source_height"`
	TargetWidth  int       `json:"target_width"`
	TargetHeight int       `json:"target_height"`
	RouteTrace   []string  `json:"route_trace"`
	FinalLayer   string    `json:"final_layer"`
	Status       string    `json:"status"`
	ErrorCode    string    `json:"error_code,omitempty"`
	Fallback     bool      `json:"fallback"`
	TotalMs      int64     `json:"total_ms"`
}

// UpscaleLatencySummary reports rolling P50/P95 latencies in milliseconds.
type UpscaleLatencySummary struct {
	MiniP50Ms      int64 `json:"mini_p50_ms"`
	MiniP95Ms      int64 `json:"mini_p95_ms"`
	ColabP50Ms     int64 `json:"colab_p50_ms"`
	ColabP95Ms     int64 `json:"colab_p95_ms"`
	AliyunP50Ms    int64 `json:"aliyun_p50_ms"`
	AliyunP95Ms    int64 `json:"aliyun_p95_ms"`
}

// UpscaleMetricsStats summarizes in-process upscale routing counters.
type UpscaleMetricsStats struct {
	TotalRequests      int64                 `json:"total_requests"`
	Succeeded          int64                 `json:"succeeded"`
	ClientRejected4xx  int64                 `json:"client_rejected_4xx"`
	Failed5xx          int64                 `json:"failed_5xx"`
	ByLayer            map[string]int64      `json:"by_layer"`
	ByScale            map[string]int64      `json:"by_scale"`
	Routes             map[string]int64      `json:"routes"`
	ColabCircuitTrips  int64                 `json:"colab_circuit_trips"`
	Latency            UpscaleLatencySummary `json:"latency"`
}

// UpscaleLocalSlotState captures live in-process concurrency and circuit-breaker state.
type UpscaleLocalSlotState struct {
	MiniEnabled               bool    `json:"mini_enabled"`
	MiniInFlight              int     `json:"mini_in_flight"`
	MiniMaxConcurrent         int     `json:"mini_max_concurrent"`
	MiniQueueInteractive      int     `json:"mini_queue_interactive"`
	MiniQueueBatch            int     `json:"mini_queue_batch"`
	MiniMaxQueue              int     `json:"mini_max_queue"`
	ColabEnabled              bool    `json:"colab_enabled"`
	ColabInFlight             int     `json:"colab_in_flight"`
	ColabMaxConcurrent        int     `json:"colab_max_concurrent"`
	ColabWaiting              int64   `json:"colab_waiting"`
	ColabMaxQueue             int     `json:"colab_max_queue"`
	ColabCircuitOpen          bool    `json:"colab_circuit_open"`
	ColabCircuitRemainingSec  float64 `json:"colab_circuit_remaining_sec"`
	ColabConsecutiveErrors    int32   `json:"colab_consecutive_errors"`
	ColabPreferForBatch       bool    `json:"colab_prefer_for_batch"`
	AliyunEnabled             bool    `json:"aliyun_enabled"`
	AliyunInFlight            int     `json:"aliyun_in_flight"`
	AliyunWaiting             int64   `json:"aliyun_waiting"`
}

type rollingLatencyRing struct {
	samples [upscaleLatencySampleCapacity]int64
	next    int
	count   int
}

func (r *rollingLatencyRing) add(ms int64) {
	if ms < 0 {
		ms = 0
	}
	r.samples[r.next] = ms
	r.next = (r.next + 1) % len(r.samples)
	if r.count < len(r.samples) {
		r.count++
	}
}

func (r *rollingLatencyRing) percentiles() (p50, p95 int64) {
	if r.count == 0 {
		return 0, 0
	}
	buf := make([]int64, r.count)
	copy(buf, r.samples[:r.count])
	sort.Slice(buf, func(i, j int) bool { return buf[i] < buf[j] })
	p50Idx := (len(buf) - 1) * 50 / 100
	p95Idx := (len(buf) - 1) * 95 / 100
	return buf[p50Idx], buf[p95Idx]
}

// ImageUpscaleMetrics keeps bounded, zero-allocation hot-path counters and a fixed ring buffer.
type ImageUpscaleMetrics struct {
	seq atomic.Uint64

	totalRequests     atomic.Int64
	succeeded         atomic.Int64
	clientRejected4xx atomic.Int64
	failed5xx         atomic.Int64

	layerMini   atomic.Int64
	layerColab  atomic.Int64
	layerAliyun atomic.Int64

	scale2x atomic.Int64
	scale4x atomic.Int64

	routeMiniDirect         atomic.Int64
	routeColabBatchOverflow atomic.Int64
	routeColabCentralSteal  atomic.Int64
	routeColabFallbackMini  atomic.Int64
	routeMiniFallbackColab  atomic.Int64
	routeDualFailAliyun     atomic.Int64

	colabCircuitTrips atomic.Int64

	mu            sync.RWMutex
	ring          [upscaleMetricsRingCapacity]UpscaleDispatchEvent
	ringNext      int
	ringCount     int
	miniLatency   rollingLatencyRing
	colabLatency  rollingLatencyRing
	aliyunLatency rollingLatencyRing
}

func newImageUpscaleMetrics() *ImageUpscaleMetrics {
	return &ImageUpscaleMetrics{}
}

func (m *ImageUpscaleMetrics) RecordCircuitTrip() {
	if m == nil {
		return
	}
	m.colabCircuitTrips.Add(1)
}

func (m *ImageUpscaleMetrics) RecordEvent(ev UpscaleDispatchEvent, routeKey string) {
	if m == nil {
		return
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	seq := m.seq.Add(1)
	if ev.ID == "" {
		ev.ID = fmt.Sprintf("up-%d-%d", ev.Timestamp.UnixMilli(), seq)
	}

	m.totalRequests.Add(1)
	switch ev.Status {
	case "ok":
		m.succeeded.Add(1)
		switch ev.FinalLayer {
		case "mini":
			m.layerMini.Add(1)
		case "colab":
			m.layerColab.Add(1)
		case "aliyun":
			m.layerAliyun.Add(1)
		}
		switch ev.Scale {
		case 2:
			m.scale2x.Add(1)
		case 4:
			m.scale4x.Add(1)
		}
		switch routeKey {
		case "mini_direct":
			m.routeMiniDirect.Add(1)
		case "colab_batch_overflow":
			m.routeColabBatchOverflow.Add(1)
		case "colab_central_steal":
			m.routeColabCentralSteal.Add(1)
		case "colab_fallback_to_mini":
			m.routeColabFallbackMini.Add(1)
		case "mini_fallback_to_colab":
			m.routeMiniFallbackColab.Add(1)
		case "dual_fail_to_aliyun":
			m.routeDualFailAliyun.Add(1)
		}
	case "client_error":
		m.clientRejected4xx.Add(1)
	default:
		m.failed5xx.Add(1)
	}

	if len(ev.RouteTrace) > 0 {
		traceCopy := make([]string, len(ev.RouteTrace))
		copy(traceCopy, ev.RouteTrace)
		ev.RouteTrace = traceCopy
	}

	m.mu.Lock()
	if ev.Status == "ok" {
		switch ev.FinalLayer {
		case "mini":
			m.miniLatency.add(ev.TotalMs)
		case "colab":
			m.colabLatency.add(ev.TotalMs)
		case "aliyun":
			m.aliyunLatency.add(ev.TotalMs)
		}
	}
	m.ring[m.ringNext] = ev
	m.ringNext = (m.ringNext + 1) % len(m.ring)
	if m.ringCount < len(m.ring) {
		m.ringCount++
	}
	m.mu.Unlock()
}

func (m *ImageUpscaleMetrics) SnapshotStats() UpscaleMetricsStats {
	if m == nil {
		return UpscaleMetricsStats{
			ByLayer: map[string]int64{"mini": 0, "colab": 0, "aliyun": 0},
			ByScale: map[string]int64{"2x": 0, "4x": 0},
			Routes: map[string]int64{
				"mini_direct":            0,
				"colab_batch_overflow":   0,
				"colab_central_steal":    0,
				"colab_fallback_to_mini": 0,
				"mini_fallback_to_colab": 0,
				"dual_fail_to_aliyun":    0,
			},
		}
	}
	m.mu.RLock()
	miniP50, miniP95 := m.miniLatency.percentiles()
	colabP50, colabP95 := m.colabLatency.percentiles()
	aliyunP50, aliyunP95 := m.aliyunLatency.percentiles()
	m.mu.RUnlock()

	return UpscaleMetricsStats{
		TotalRequests:     m.totalRequests.Load(),
		Succeeded:         m.succeeded.Load(),
		ClientRejected4xx: m.clientRejected4xx.Load(),
		Failed5xx:         m.failed5xx.Load(),
		ByLayer: map[string]int64{
			"mini":   m.layerMini.Load(),
			"colab":  m.layerColab.Load(),
			"aliyun": m.layerAliyun.Load(),
		},
		ByScale: map[string]int64{
			"2x": m.scale2x.Load(),
			"4x": m.scale4x.Load(),
		},
		Routes: map[string]int64{
			"mini_direct":            m.routeMiniDirect.Load(),
			"colab_batch_overflow":   m.routeColabBatchOverflow.Load(),
			"colab_central_steal":    m.routeColabCentralSteal.Load(),
			"colab_fallback_to_mini": m.routeColabFallbackMini.Load(),
			"mini_fallback_to_colab": m.routeMiniFallbackColab.Load(),
			"dual_fail_to_aliyun":    m.routeDualFailAliyun.Load(),
		},
		ColabCircuitTrips: m.colabCircuitTrips.Load(),
		Latency: UpscaleLatencySummary{
			MiniP50Ms:   miniP50,
			MiniP95Ms:   miniP95,
			ColabP50Ms:  colabP50,
			ColabP95Ms:  colabP95,
			AliyunP50Ms: aliyunP50,
			AliyunP95Ms: aliyunP95,
		},
	}
}

// RecentEvents returns events ordered newest-first, bounded by limit.
func (m *ImageUpscaleMetrics) RecentEvents(limit int) []UpscaleDispatchEvent {
	if m == nil {
		return []UpscaleDispatchEvent{}
	}
	if limit <= 0 || limit > upscaleMetricsRingCapacity {
		limit = upscaleMetricsRingCapacity
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.ringCount == 0 {
		return []UpscaleDispatchEvent{}
	}
	n := m.ringCount
	if limit < n {
		n = limit
	}
	out := make([]UpscaleDispatchEvent, 0, n)
	for i := 0; i < n; i++ {
		idx := (m.ringNext - 1 - i + len(m.ring)) % len(m.ring)
		ev := m.ring[idx]
		if len(ev.RouteTrace) > 0 {
			cp := make([]string, len(ev.RouteTrace))
			copy(cp, ev.RouteTrace)
			ev.RouteTrace = cp
		}
		out = append(out, ev)
	}
	return out
}

// LocalSlotSnapshot returns live in-process concurrency, queue depths, and circuit state.
func (s *ImageUpscaleService) LocalSlotSnapshot() UpscaleLocalSlotState {
	if s == nil {
		return UpscaleLocalSlotState{}
	}
	s.queueMu.Lock()
	interactiveQ := len(s.interactiveQueue)
	batchQ := len(s.batchQueue)
	s.queueMu.Unlock()

	var circuitRem float64
	circuitOpen := false
	if until := s.colabCircuitUntil.Load(); until > 0 {
		if rem := time.Until(time.Unix(0, until)); rem > 0 {
			circuitOpen = true
			circuitRem = float64(rem.Milliseconds()) / 1000.0
		}
	}

	miniInFlight := len(s.slots)
	miniMaxConcurrent := cap(s.slots)
	miniMaxQueue := s.cfg.MaxQueue
	colabInFlight := len(s.colabSlots)
	colabMaxConcurrent := cap(s.colabSlots)
	colabWaiting := s.colabWaiting.Load()
	if s.cfg.CentralDispatchEnabled && s.dispatcher != nil {
		snap := s.dispatcher.Snapshot()
		miniInFlight = snap.MiniInFlight
		miniMaxConcurrent = snap.MiniMaxConcurrent
		interactiveQ = snap.CentralQueueInteractive
		batchQ = snap.CentralQueueBatch
		miniMaxQueue = snap.CentralMaxQueue
		colabInFlight = snap.ColabInFlight
		colabMaxConcurrent = snap.ColabMaxConcurrent
		colabWaiting = int64(snap.CentralQueueRequeue)
	}

	return UpscaleLocalSlotState{
		MiniEnabled:              s.Active(),
		MiniInFlight:             miniInFlight,
		MiniMaxConcurrent:        miniMaxConcurrent,
		MiniQueueInteractive:     interactiveQ,
		MiniQueueBatch:           batchQ,
		MiniMaxQueue:             miniMaxQueue,
		ColabEnabled:             s.colabUpscale != nil,
		ColabInFlight:            colabInFlight,
		ColabMaxConcurrent:       colabMaxConcurrent,
		ColabWaiting:             colabWaiting,
		ColabMaxQueue:            s.cfg.ColabMaxQueue,
		ColabCircuitOpen:         circuitOpen,
		ColabCircuitRemainingSec: circuitRem,
		ColabConsecutiveErrors:   s.colabWorkerErrors.Load(),
		ColabPreferForBatch:      s.cfg.ColabPreferForBatch,
		AliyunEnabled:            s.cloudUpscale != nil,
		AliyunInFlight:           len(s.cloudSlots),
		AliyunWaiting:            s.cloudWaiting.Load(),
	}
}

func (s *ImageUpscaleService) MetricsSnapshot() UpscaleMetricsStats {
	if s == nil {
		return newImageUpscaleMetrics().SnapshotStats()
	}
	return s.metrics.SnapshotStats()
}

func (s *ImageUpscaleService) RecentDispatchEvents(limit int) []UpscaleDispatchEvent {
	if s == nil {
		return []UpscaleDispatchEvent{}
	}
	return s.metrics.RecentEvents(limit)
}

func upscaleWorkClassName(class imageUpscaleWorkClass) string {
	if class == imageUpscaleWorkBatch {
		return "batch"
	}
	return "interactive"
}

func isUpscaleClientError(err error) bool {
	if err == nil {
		return false
	}
	code := upscaleFailureCode(err)
	switch code {
	case "INVALID_SCALE", "INVALID_SOURCE_IMAGE", "SOURCE_LIMIT_EXCEEDED", "COLAB_REJECTED":
		return true
	default:
		return false
	}
}

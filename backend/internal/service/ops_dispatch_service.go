package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"golang.org/x/sync/singleflight"
)

const (
	opsDispatchCacheTTL      = 5 * time.Second
	opsDispatchProbeTimeout  = 3 * time.Second
	opsDispatchMonthlyAliyun = 100
)

// BatchImageDispatchSummaryReader is an optional read-only extension implemented by OpsRepository.
type BatchImageDispatchSummaryReader interface {
	GetBatchImageDispatchSummary(ctx context.Context, since time.Time) (*OpsDispatchBatchImageSummary, error)
}

type OpsDispatchMiniLayer struct {
	Enabled               bool   `json:"enabled"`
	Reachable             bool   `json:"reachable"`
	ComfyUp               bool   `json:"comfy_up"`
	RemoteStatus          string `json:"remote_status"`
	RemoteQueueDepth      int    `json:"remote_queue_depth"`
	RemoteConcurrency     int    `json:"remote_concurrency"`
	LocalInFlight         int    `json:"local_in_flight"`
	LocalMaxConcurrent    int    `json:"local_max_concurrent"`
	LocalQueueInteractive int    `json:"local_queue_interactive"`
	LocalQueueBatch       int    `json:"local_queue_batch"`
	LocalMaxQueue         int    `json:"local_max_queue"`
	RTTMs                 int64  `json:"rtt_ms"`
	ProbeError            string `json:"probe_error,omitempty"`
}

type OpsDispatchColabLayer struct {
	Enabled                  bool    `json:"enabled"`
	Reachable                bool    `json:"reachable"`
	PoolState                string  `json:"pool_state"`
	Driver                   string  `json:"driver,omitempty"`
	ActiveWorker             string  `json:"active_worker,omitempty"`
	RemoteInFlight           int     `json:"remote_in_flight"`
	RemoteQueueDepth         int     `json:"remote_queue_depth"`
	IdleRemainingSec         float64 `json:"idle_remaining_sec"`
	SessionAgeSec            float64 `json:"session_age_sec"`
	RemoteCooldownSec        float64 `json:"remote_cooldown_sec"`
	RemoteTotalCompleted     int64   `json:"remote_total_completed"`
	RemoteTotalFailed        int64   `json:"remote_total_failed"`
	RemoteLastErrorCode      string  `json:"remote_last_error_code,omitempty"`
	LocalInFlight            int     `json:"local_in_flight"`
	LocalMaxConcurrent       int     `json:"local_max_concurrent"`
	LocalWaiting             int64   `json:"local_waiting"`
	LocalMaxQueue            int     `json:"local_max_queue"`
	LocalCircuitOpen         bool    `json:"local_circuit_open"`
	LocalCircuitRemainingSec float64 `json:"local_circuit_remaining_sec"`
	ConsecutiveWorkerErrors  int32   `json:"consecutive_worker_errors"`
	PreferForBatch           bool    `json:"prefer_for_batch"`
	RTTMs                    int64   `json:"rtt_ms"`
	ProbeError               string  `json:"probe_error,omitempty"`
}

type OpsDispatchAliyunLayer struct {
	Enabled          bool  `json:"enabled"`
	LocalInFlight    int   `json:"local_in_flight"`
	LocalWaiting     int64 `json:"local_waiting"`
	CallsSinceBoot   int64 `json:"calls_since_boot"`
	MonthlyFreeQuota int   `json:"monthly_free_quota"`
}

type OpsDispatchUpscaleSection struct {
	Mini       OpsDispatchMiniLayer       `json:"mini"`
	Colab      OpsDispatchColabLayer      `json:"colab"`
	Aliyun     OpsDispatchAliyunLayer     `json:"aliyun"`
	Stats      UpscaleMetricsStats        `json:"stats"`
	Dispatcher *UpscaleDispatcherSnapshot `json:"dispatcher,omitempty"`
}

type OpsDispatchBatchImageQueue struct {
	Queued                int64 `json:"queued"`
	Running               int64 `json:"running"`
	Indexing              int64 `json:"indexing"`
	Settling              int64 `json:"settling"`
	CompletedInRange      int64 `json:"completed_in_range"`
	FailedInRange         int64 `json:"failed_in_range"`
	CancelledInRange      int64 `json:"cancelled_in_range"`
	UnsettledHoldCount    int64 `json:"unsettled_hold_count"`
	ItemsSucceededInRange int64 `json:"items_succeeded_in_range"`
	ItemsFailedInRange    int64 `json:"items_failed_in_range"`
}

type OpsDispatchBatchProviderStat struct {
	Provider       string `json:"provider"`
	JobsTotal      int64  `json:"jobs_total"`
	JobsCompleted  int64  `json:"jobs_completed"`
	JobsFailed     int64  `json:"jobs_failed"`
	ItemsSucceeded int64  `json:"items_succeeded"`
	ItemsFailed    int64  `json:"items_failed"`
	AvgDurationMs  int64  `json:"avg_duration_ms"`
	TopErrorCode   string `json:"top_error_code,omitempty"`
}

type OpsDispatchBatchFailureItem struct {
	BatchID      string    `json:"batch_id"`
	Provider     string    `json:"provider"`
	Model        string    `json:"model"`
	ImageSize    string    `json:"image_size"`
	Status       string    `json:"status"`
	ItemCount    int       `json:"item_count"`
	SuccessCount int       `json:"success_count"`
	FailCount    int       `json:"fail_count"`
	ErrorCode    string    `json:"error_code,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type OpsDispatchBatchImageSummary struct {
	Available      bool                           `json:"available"`
	Queue          OpsDispatchBatchImageQueue     `json:"queue"`
	Providers      []OpsDispatchBatchProviderStat `json:"providers"`
	RecentFailures []OpsDispatchBatchFailureItem  `json:"recent_failures"`
}

type OpsDispatchDependencyItem struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Status    string `json:"status"` // ok, degraded, error, disabled
	Detail    string `json:"detail,omitempty"`
	LatencyMs int64  `json:"latency_ms,omitempty"`
}

type OpsDispatchOverview struct {
	DigitalHuman *OpsDispatchDigitalHumanSection `json:"digital_human,omitempty"`
	GeneratedAt  time.Time                       `json:"generated_at"`
	Range        string                          `json:"range"`
	Upscale      OpsDispatchUpscaleSection       `json:"upscale"`
	BatchImage   OpsDispatchBatchImageSummary    `json:"batch_image"`
	Dependencies []OpsDispatchDependencyItem     `json:"dependencies"`
}

type OpsDispatchEventsFilter struct {
	Domain    string // all, upscale, batch_image
	Status    string // all, ok, error, client_error, fallback
	Layer     string // mini, colab, aliyun
	WorkClass string // interactive, batch
	ErrorCode string
	Limit     int
}

type OpsDispatchEventsResponse struct {
	GeneratedAt   time.Time                     `json:"generated_at"`
	UpscaleEvents []UpscaleDispatchEvent        `json:"upscale_events"`
	BatchFailures []OpsDispatchBatchFailureItem `json:"batch_failures"`
}

type opsDispatchCachedEntry struct {
	expiresAt time.Time
	overview  *OpsDispatchOverview
}

type opsDispatchMonitor struct {
	digitalHuman *DigitalHumanDispatcher
	client       *http.Client
	sf           singleflight.Group
	cacheMu      sync.RWMutex
	cache        map[string]opsDispatchCachedEntry
	tokenLoad    func(ctx context.Context, cfg config.ImageUpscaleConfig) ([]byte, error)
	socketStat   func(path string) (os.FileInfo, error)
	upscalerFn   func(cfg *config.Config) *ImageUpscaleService
}

func newOpsDispatchMonitor() *opsDispatchMonitor {
	base, ok := http.DefaultTransport.(*http.Transport)
	var transport http.RoundTripper
	if ok {
		transport = base.Clone()
	} else {
		transport = &http.Transport{}
	}
	return &opsDispatchMonitor{
		client: &http.Client{
			Transport:     transport,
			Timeout:       opsDispatchProbeTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		cache:      make(map[string]opsDispatchCachedEntry),
		socketStat: os.Stat,
		upscalerFn: SharedImageUpscaleService,
		tokenLoad: func(ctx context.Context, cfg config.ImageUpscaleConfig) ([]byte, error) {
			socket := strings.TrimSpace(cfg.ColabAgentSocket)
			if socket == "" {
				socket = imageUpscaleVaultSocket
			}
			loader := newImageUpscaleVaultLoader(socket, cfg.ColabTokenVaultRef)
			if loader == nil {
				return nil, fmt.Errorf("colab vault loader unavailable")
			}
			return loader(ctx)
		},
	}
}

func (s *OpsService) getDispatchMonitor() *opsDispatchMonitor {
	s.dispatchMonitorOnce.Do(func() {
		if s.dispatchMonitor == nil {
			s.dispatchMonitor = newOpsDispatchMonitor()
		}
		if s.cfg != nil && s.cfg.DigitalHuman.Enabled && s.dispatchMonitor.digitalHuman == nil {
			// Config.Load validates this configuration; fail closed for invalid manual configs.
			if d, err := NewDigitalHumanDispatcher(s.cfg.DigitalHuman, s.cfg.ImageUpscale); err == nil && d != nil {
				// Production dispatcher always requires durable monthly ledger sync before admitting Modal.
				d.RequireModalLedger()
				s.dispatchMonitor.digitalHuman = d
			}
		}
	})
	return s.dispatchMonitor
}

// DigitalHumanDispatcher returns the shared runtime used for both dispatch and observation.
func (s *OpsService) DigitalHumanDispatcher() *DigitalHumanDispatcher {
	return s.getDispatchMonitor().digitalHuman
}

func ParseDispatchRange(raw string) (string, time.Duration) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "15m":
		return "15m", 15 * time.Minute
	case "6h":
		return "6h", 6 * time.Hour
	case "24h":
		return "24h", 24 * time.Hour
	case "7d":
		return "7d", 7 * 24 * time.Hour
	default:
		return "1h", time.Hour
	}
}

// GetDispatchOverview returns a 5s-cached live snapshot of all custom internal dispatchers.
// Read-only probes never allocate or wake a cold Colab GPU.
func (s *OpsService) GetDispatchOverview(ctx context.Context, rangeRaw string) (*OpsDispatchOverview, error) {
	if s == nil {
		return nil, fmt.Errorf("ops service unavailable")
	}
	rangeKey, window := ParseDispatchRange(rangeRaw)
	mon := s.getDispatchMonitor()

	now := time.Now()
	mon.cacheMu.RLock()
	if entry, ok := mon.cache[rangeKey]; ok && now.Before(entry.expiresAt) && entry.overview != nil {
		res := entry.overview
		mon.cacheMu.RUnlock()
		return res, nil
	}
	mon.cacheMu.RUnlock()

	val, err, _ := mon.sf.Do("overview:"+rangeKey, func() (any, error) {
		probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		overview := s.collectDispatchOverview(probeCtx, mon, rangeKey, window)
		mon.cacheMu.Lock()
		mon.cache[rangeKey] = opsDispatchCachedEntry{
			expiresAt: time.Now().Add(opsDispatchCacheTTL),
			overview:  overview,
		}
		mon.cacheMu.Unlock()
		return overview, nil
	})
	if err != nil {
		return nil, err
	}
	overview, ok := val.(*OpsDispatchOverview)
	if !ok {
		return nil, fmt.Errorf("unexpected dispatch overview result %T", val)
	}
	return overview, nil
}

func (s *OpsService) collectDispatchOverview(
	ctx context.Context,
	mon *opsDispatchMonitor,
	rangeKey string,
	window time.Duration,
) *OpsDispatchOverview {
	var upscaleCfg config.ImageUpscaleConfig
	if s.cfg != nil {
		upscaleCfg = s.cfg.ImageUpscale
	}
	upscaler := mon.upscalerFn(s.cfg)
	slots := upscaler.LocalSlotSnapshot()
	stats := upscaler.MetricsSnapshot()

	var (
		wg         sync.WaitGroup
		miniLayer  OpsDispatchMiniLayer
		colabLayer OpsDispatchColabLayer
		batchSum   OpsDispatchBatchImageSummary
	)

	// 1. Probe Office Mini /health
	wg.Add(1)
	go func() {
		defer wg.Done()
		miniLayer = probeMiniHealth(ctx, mon.client, upscaleCfg, slots)
	}()

	// 2. Probe Tokyo Colab /v1/upscale/status (pure read-only, never boots GPU)
	wg.Add(1)
	go func() {
		defer wg.Done()
		colabLayer = probeColabStatus(ctx, mon, upscaleCfg, slots)
	}()

	// 3. Query BatchImage DB summary (optional extension on OpsRepository)
	wg.Add(1)
	go func() {
		defer wg.Done()
		batchSum = OpsDispatchBatchImageSummary{
			Providers:      []OpsDispatchBatchProviderStat{},
			RecentFailures: []OpsDispatchBatchFailureItem{},
		}
		if reader, ok := s.opsRepo.(BatchImageDispatchSummaryReader); ok && reader != nil {
			since := time.Now().UTC().Add(-window)
			if summary, err := reader.GetBatchImageDispatchSummary(ctx, since); err == nil && summary != nil {
				batchSum = *summary
			}
		}
	}()

	wg.Wait()

	aliyunLayer := OpsDispatchAliyunLayer{
		Enabled:          slots.AliyunEnabled,
		LocalInFlight:    slots.AliyunInFlight,
		LocalWaiting:     slots.AliyunWaiting,
		CallsSinceBoot:   stats.ByLayer["aliyun"],
		MonthlyFreeQuota: opsDispatchMonthlyAliyun,
	}

	deps := buildDispatchDependencies(mon, upscaleCfg, miniLayer, colabLayer)
	var dispatcherSnap *UpscaleDispatcherSnapshot
	if snap := upscaler.DispatcherSnapshot(); snap.Enabled {
		dispatcherSnap = &snap
	}

	var human *OpsDispatchDigitalHumanSection
	if mon.digitalHuman != nil {
		if snap := mon.digitalHuman.Snapshot(); snap.Enabled {
			human = &snap
		}
	}
	return &OpsDispatchOverview{
		DigitalHuman: human,
		GeneratedAt:  time.Now().UTC(),
		Range:        rangeKey,
		Upscale: OpsDispatchUpscaleSection{
			Mini:       miniLayer,
			Colab:      colabLayer,
			Aliyun:     aliyunLayer,
			Stats:      stats,
			Dispatcher: dispatcherSnap,
		},
		BatchImage:   batchSum,
		Dependencies: deps,
	}
}

func probeMiniHealth(ctx context.Context, client *http.Client, cfg config.ImageUpscaleConfig, slots UpscaleLocalSlotState) OpsDispatchMiniLayer {
	layer := OpsDispatchMiniLayer{
		Enabled:               slots.MiniEnabled,
		LocalInFlight:         slots.MiniInFlight,
		LocalMaxConcurrent:    slots.MiniMaxConcurrent,
		LocalQueueInteractive: slots.MiniQueueInteractive,
		LocalQueueBatch:       slots.MiniQueueBatch,
		LocalMaxQueue:         slots.MiniMaxQueue,
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if !cfg.Enabled || baseURL == "" {
		layer.RemoteStatus = "disabled"
		return layer
	}
	probeCtx, cancel := context.WithTimeout(ctx, opsDispatchProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, baseURL+"/health", nil)
	if err != nil {
		layer.ProbeError = "INVALID_URL"
		return layer
	}
	t0 := time.Now()
	resp, err := client.Do(req)
	layer.RTTMs = time.Since(t0).Milliseconds()
	if err != nil {
		layer.ProbeError = "UNREACHABLE"
		return layer
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024))
	if err != nil || resp.StatusCode != http.StatusOK {
		layer.ProbeError = fmt.Sprintf("HTTP_%d", resp.StatusCode)
		return layer
	}
	var payload struct {
		Status            string `json:"status"`
		ComfyUp           bool   `json:"comfy_up"`
		QueueDepth        int    `json:"queue_depth"`
		WorkerConcurrency int    `json:"worker_concurrency"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		layer.ProbeError = "INVALID_JSON"
		return layer
	}
	layer.Reachable = true
	layer.RemoteStatus = payload.Status
	layer.ComfyUp = payload.ComfyUp
	layer.RemoteQueueDepth = payload.QueueDepth
	layer.RemoteConcurrency = payload.WorkerConcurrency
	return layer
}

func probeColabStatus(ctx context.Context, mon *opsDispatchMonitor, cfg config.ImageUpscaleConfig, slots UpscaleLocalSlotState) OpsDispatchColabLayer {
	layer := OpsDispatchColabLayer{
		Enabled:                  slots.ColabEnabled,
		PoolState:                "disabled",
		LocalInFlight:            slots.ColabInFlight,
		LocalMaxConcurrent:       slots.ColabMaxConcurrent,
		LocalWaiting:             slots.ColabWaiting,
		LocalMaxQueue:            slots.ColabMaxQueue,
		LocalCircuitOpen:         slots.ColabCircuitOpen,
		LocalCircuitRemainingSec: slots.ColabCircuitRemainingSec,
		ConsecutiveWorkerErrors:  slots.ColabConsecutiveErrors,
		PreferForBatch:           slots.ColabPreferForBatch,
	}
	if !cfg.ColabEnabled {
		return layer
	}
	origin, ok := cfg.ColabOrigin()
	if !ok {
		layer.PoolState = "misconfigured"
		layer.ProbeError = "INVALID_ORIGIN"
		return layer
	}
	probeCtx, cancel := context.WithTimeout(ctx, opsDispatchProbeTimeout)
	defer cancel()
	token, err := mon.tokenLoad(probeCtx, cfg)
	if err != nil || len(token) == 0 {
		clearBytes(token)
		layer.PoolState = "credential_error"
		layer.ProbeError = "CREDENTIAL_UNAVAILABLE"
		return layer
	}
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, origin+"/v1/upscale/status", nil)
	if err != nil {
		clearBytes(token)
		layer.PoolState = "error"
		layer.ProbeError = "REQUEST_BUILD_FAILED"
		return layer
	}
	req.Header.Set("Authorization", "Bearer "+string(token))
	clearBytes(token)

	t0 := time.Now()
	resp, err := mon.client.Do(req)
	layer.RTTMs = time.Since(t0).Milliseconds()
	if err != nil {
		layer.PoolState = "unreachable"
		layer.ProbeError = "UNREACHABLE"
		return layer
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024))
	if err != nil || resp.StatusCode != http.StatusOK {
		layer.PoolState = "error"
		layer.ProbeError = fmt.Sprintf("HTTP_%d", resp.StatusCode)
		return layer
	}
	var payload struct {
		Enabled              bool    `json:"enabled"`
		Driver               string  `json:"driver"`
		State                string  `json:"state"`
		ActiveWorker         *string `json:"active_worker"`
		InFlight             int     `json:"in_flight"`
		QueueDepth           int     `json:"queue_depth"`
		IdleRemainingSec     float64 `json:"idle_remaining_sec"`
		SessionAgeSec        float64 `json:"session_age_sec"`
		CooldownRemainingSec float64 `json:"cooldown_remaining_sec"`
		TotalCompleted       int64   `json:"total_completed"`
		TotalFailed          int64   `json:"total_failed"`
		LastErrorCode        *string `json:"last_error_code"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		layer.PoolState = "error"
		layer.ProbeError = "INVALID_JSON"
		return layer
	}
	layer.Reachable = true
	layer.Driver = payload.Driver
	layer.PoolState = payload.State
	if payload.ActiveWorker != nil {
		layer.ActiveWorker = *payload.ActiveWorker
	}
	layer.RemoteInFlight = payload.InFlight
	layer.RemoteQueueDepth = payload.QueueDepth
	layer.IdleRemainingSec = payload.IdleRemainingSec
	layer.SessionAgeSec = payload.SessionAgeSec
	layer.RemoteCooldownSec = payload.CooldownRemainingSec
	layer.RemoteTotalCompleted = payload.TotalCompleted
	layer.RemoteTotalFailed = payload.TotalFailed
	if payload.LastErrorCode != nil {
		layer.RemoteLastErrorCode = *payload.LastErrorCode
	}
	return layer
}

func buildDispatchDependencies(
	mon *opsDispatchMonitor,
	cfg config.ImageUpscaleConfig,
	mini OpsDispatchMiniLayer,
	colab OpsDispatchColabLayer,
) []OpsDispatchDependencyItem {
	checkSocket := func(key, label string, enabled bool, socketPath string) OpsDispatchDependencyItem {
		item := OpsDispatchDependencyItem{Key: key, Label: label}
		if !enabled {
			item.Status = "disabled"
			return item
		}
		if strings.TrimSpace(socketPath) == "" {
			item.Status = "error"
			item.Detail = "socket_unconfigured"
			return item
		}
		info, err := mon.socketStat(socketPath)
		if err != nil {
			item.Status = "error"
			item.Detail = "socket_missing"
			return item
		}
		if info.Mode()&os.ModeSocket == 0 {
			item.Status = "error"
			item.Detail = "not_unix_socket"
			return item
		}
		item.Status = "ok"
		return item
	}

	miniSocket := strings.TrimSpace(cfg.VaultAgentSocket)
	colabSocket := strings.TrimSpace(cfg.ColabAgentSocket)
	if colabSocket == "" {
		colabSocket = imageUpscaleVaultSocket
	}
	aliyunSocket := strings.TrimSpace(cfg.AliyunAgentSocket)
	if aliyunSocket == "" {
		aliyunSocket = config.ImageUpscaleAliyunHostAgentSocket
	}

	miniNet := OpsDispatchDependencyItem{Key: "mini_tailnet", Label: "Office Mini Tailnet", LatencyMs: mini.RTTMs}
	if !cfg.Enabled {
		miniNet.Status = "disabled"
	} else if mini.Reachable && mini.ComfyUp {
		miniNet.Status = "ok"
	} else if mini.Reachable {
		miniNet.Status = "degraded"
		miniNet.Detail = "comfy_down"
	} else {
		miniNet.Status = "error"
		miniNet.Detail = mini.ProbeError
	}

	colabNet := OpsDispatchDependencyItem{Key: "tokyo_colab_tailnet", Label: "Tokyo Colab Tailnet", LatencyMs: colab.RTTMs}
	if !cfg.ColabEnabled {
		colabNet.Status = "disabled"
	} else if colab.Reachable && !colab.LocalCircuitOpen && colab.PoolState != "cooldown" {
		colabNet.Status = "ok"
		colabNet.Detail = colab.PoolState
	} else if colab.Reachable {
		colabNet.Status = "degraded"
		if colab.LocalCircuitOpen {
			colabNet.Detail = "local_circuit_open"
		} else {
			colabNet.Detail = colab.PoolState
		}
	} else {
		colabNet.Status = "error"
		colabNet.Detail = colab.ProbeError
	}

	return []OpsDispatchDependencyItem{
		checkSocket("mini_vault_socket", "Office Mini Vault", cfg.Enabled, miniSocket),
		checkSocket("colab_vault_socket", "Colab Host Credential", cfg.ColabEnabled, colabSocket),
		checkSocket("aliyun_vault_socket", "Aliyun Host Credential", cfg.AliyunEnabled, aliyunSocket),
		miniNet,
		colabNet,
	}
}

// GetDispatchEvents returns sanitized recent upscale routing events and recent batch image failures.
func (s *OpsService) GetDispatchEvents(ctx context.Context, filter OpsDispatchEventsFilter) (*OpsDispatchEventsResponse, error) {
	if s == nil {
		return nil, fmt.Errorf("ops service unavailable")
	}
	limit := filter.Limit
	if limit <= 0 || limit > upscaleMetricsRingCapacity {
		limit = 100
	}
	domain := strings.ToLower(strings.TrimSpace(filter.Domain))
	if domain == "" {
		domain = "all"
	}
	statusFilter := strings.ToLower(strings.TrimSpace(filter.Status))
	layerFilter := strings.ToLower(strings.TrimSpace(filter.Layer))
	classFilter := strings.ToLower(strings.TrimSpace(filter.WorkClass))
	errFilter := strings.ToUpper(strings.TrimSpace(filter.ErrorCode))

	mon := s.getDispatchMonitor()
	out := &OpsDispatchEventsResponse{
		GeneratedAt:   time.Now().UTC(),
		UpscaleEvents: []UpscaleDispatchEvent{},
		BatchFailures: []OpsDispatchBatchFailureItem{},
	}

	if domain == "all" || domain == "upscale" {
		upscaler := mon.upscalerFn(s.cfg)
		raw := upscaler.RecentDispatchEvents(upscaleMetricsRingCapacity)
		for _, ev := range raw {
			if statusFilter != "" && statusFilter != "all" {
				switch statusFilter {
				case "fallback":
					if !ev.Fallback {
						continue
					}
				case "error":
					if ev.Status == "ok" {
						continue
					}
				default:
					if ev.Status != statusFilter {
						continue
					}
				}
			}
			if layerFilter != "" && ev.FinalLayer != layerFilter {
				continue
			}
			if classFilter != "" && ev.WorkClass != classFilter {
				continue
			}
			if errFilter != "" && !strings.Contains(strings.ToUpper(ev.ErrorCode), errFilter) {
				continue
			}
			out.UpscaleEvents = append(out.UpscaleEvents, ev)
			if len(out.UpscaleEvents) >= limit {
				break
			}
		}
	}

	if domain == "all" || domain == "batch_image" {
		if reader, ok := s.opsRepo.(BatchImageDispatchSummaryReader); ok && reader != nil {
			if sum, err := reader.GetBatchImageDispatchSummary(ctx, time.Now().UTC().Add(-24*time.Hour)); err == nil && sum != nil {
				for _, item := range sum.RecentFailures {
					if errFilter != "" && !strings.Contains(strings.ToUpper(item.ErrorCode), errFilter) {
						continue
					}
					out.BatchFailures = append(out.BatchFailures, item)
					if len(out.BatchFailures) >= limit {
						break
					}
				}
			}
		}
	}

	return out, nil
}

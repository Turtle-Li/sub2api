package coreclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type ExtMonitorSyncQuery struct {
	Watermark    *time.Time
	BucketLimit  int
	FactsCursor  string
	ProbeAfterID int64
	GroupAfterID int64
	IncludeCache bool
}

type ExtMonitorSyncPage struct {
	Mode                   string                             `json:"mode"`
	V3Active               bool                               `json:"v3_active"`
	DataThrough            *time.Time                         `json:"data_through"`
	ServerTime             time.Time                          `json:"server_time"`
	Metrics                []ExtMonitorMetricFact             `json:"metrics"`
	Errors                 []ExtMonitorErrorFact              `json:"errors"`
	Latency                []ExtMonitorLatencyFact            `json:"latency"`
	NextWatermark          *time.Time                         `json:"next_watermark"`
	NextFactsCursor        string                             `json:"next_facts_cursor"`
	HasMoreFacts           bool                               `json:"has_more_facts"`
	RequestCache           map[int64][]ExtMonitorRequestCache `json:"request_cache"`
	Probes                 []ExtMonitorDesensitizedProbe      `json:"probes"`
	NextProbeID            int64                              `json:"next_probe_id"`
	HasMoreProbes          bool                               `json:"has_more_probes"`
	ActiveGroupIDs         []int64                            `json:"active_group_ids"`
	ActiveGroupIDsComplete bool                               `json:"active_group_ids_complete"`
	Groups                 []ExtMonitorGroup                  `json:"groups"`
	NextGroupID            int64                              `json:"next_group_id"`
	HasMoreGroups          bool                               `json:"has_more_groups"`
}

type ExtMonitorMetricFact struct {
	GroupID               int64     `json:"group_id"`
	Model                 string    `json:"model"`
	Slot                  time.Time `json:"slot"`
	Success               int64     `json:"success"`
	Errors                int64     `json:"errors"`
	OpenAIFaults          int64     `json:"openai_faults"`
	OpenAICoverageMissing bool      `json:"openai_coverage_missing"`
	InputTokens           int64     `json:"input_tokens"`
	CacheCreationTokens   int64     `json:"cache_creation_tokens"`
	CacheReadTokens       int64     `json:"cache_read_tokens"`
}

type ExtMonitorErrorFact struct {
	GroupID  int64     `json:"group_id"`
	Model    string    `json:"model"`
	Slot     time.Time `json:"slot"`
	Category string    `json:"category"`
	Errors   int64     `json:"errors"`
}

type ExtMonitorLatencyFact struct {
	GroupID    int64     `json:"group_id"`
	Model      string    `json:"model"`
	Slot       time.Time `json:"slot"`
	UpperBound int64     `json:"upper_bound_ms"`
	Count      int64     `json:"count"`
}

type ExtMonitorRequestCache struct {
	HourStart           time.Time `json:"hour_start"`
	Requests            int64     `json:"requests"`
	InputTokens         int64     `json:"input_tokens"`
	CacheCreationTokens int64     `json:"cache_creation_tokens"`
	CacheReadTokens     int64     `json:"cache_read_tokens"`
}

type ExtMonitorDesensitizedProbe struct {
	ID                   int64     `json:"id"`
	GroupID              int64     `json:"group_id"`
	Model                string    `json:"model"`
	Slot                 time.Time `json:"slot"`
	FinishedAt           time.Time `json:"finished_at"`
	Outcome              string    `json:"outcome"`
	LatencyMs            int64     `json:"latency_ms"`
	TTFTMs               *int64    `json:"ttft_ms"`
	CacheInputTokens     *int64    `json:"cache_input_tokens"`
	CacheReadTokens      *int64    `json:"cache_read_tokens"`
	InputTokens          int64     `json:"input_tokens"`
	OutputTokens         int64     `json:"output_tokens"`
	AttemptCount         *int      `json:"attempt_count"`
	MissingUsageAttempts int       `json:"missing_usage_attempts"`
	ProbeMetricsVersion  int       `json:"probe_metrics_version"`
}

type ExtMonitorGroup struct {
	ID                  int64               `json:"id"`
	Name                string              `json:"name"`
	Description         string              `json:"description"`
	Platform            string              `json:"platform"`
	RateMultiplier      float64             `json:"rate_multiplier"`
	IsExclusive         bool                `json:"is_exclusive"`
	Status              string              `json:"status"`
	I18n                GroupI18n           `json:"i18n"`
	ModelAllowlist      GroupModelAllowlist `json:"model_allowlist"`
	ProbeSupported      bool                `json:"probe_supported"`
	PoolFingerprint     string              `json:"pool_fingerprint"`
	PoolQuotaState      string              `json:"pool_quota_state"`
	PoolQuotaResetsAt   *time.Time          `json:"pool_quota_resets_at"`
	PoolQuotaObservedAt *time.Time          `json:"pool_quota_observed_at"`
}

type ExtMonitorProbeConfig struct {
	Revision      int64                            `json:"revision"`
	UpdatedAt     time.Time                        `json:"updated_at"`
	PublicEnabled bool                             `json:"public_enabled"`
	GroupProbe    ChannelMonitorV3GroupProbeConfig `json:"group_probe"`
}

type ExtMonitorStatusSnapshot struct {
	PublicEnabled  bool                    `json:"public_enabled"`
	ListedGroupIDs []int64                 `json:"listed_group_ids"`
	GeneratedAt    time.Time               `json:"generated_at"`
	Groups         []ExtMonitorStatusGroup `json:"groups"`
}

type ExtMonitorStatusGroup struct {
	GroupID     int64                        `json:"group_id"`
	DisplayName string                       `json:"display_name"`
	ProbeModel  string                       `json:"probe_model"`
	Status      *ChannelMonitorV3GroupStatus `json:"status"`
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

type ChannelMonitorV3GroupProbeConfig struct {
	Enabled bool                               `json:"enabled"`
	Groups  []ChannelMonitorV3GroupProbeTarget `json:"groups"`
}

type ChannelMonitorV3GroupProbeTarget struct {
	GroupID       int64  `json:"group_id"`
	Model         string `json:"model"`
	Enabled       bool   `json:"enabled"`
	DisplayName   string `json:"display_name,omitempty"`
	Listed        *bool  `json:"listed,omitempty"`
	SourceGroupID int64  `json:"source_group_id,omitempty"`
}

// Legacy checked targets were the owner's selection. Blank/paused legacy rows
// must not publish the entire catalog when upgrading to explicit publication.
func (t ChannelMonitorV3GroupProbeTarget) IsListed() bool {
	if t.Listed != nil {
		return *t.Listed
	}
	return t.Enabled
}

type ChannelMonitorV3GroupCell struct {
	Start  time.Time `json:"start"`
	Status string    `json:"status"`
	Source string    `json:"source"`
}

// Published metrics contain no traffic volumes. Real requests and inexpensive
// scheduled checks always retain independent denominators.
type ChannelMonitorV3GroupStatus struct {
	Status                            string     `json:"status"`
	Source                            string     `json:"source"`
	CheckedAt                         *time.Time `json:"checked_at"`
	ProbeEnabled                      bool       `json:"probe_enabled"`
	SharedProbe                       bool       `json:"shared_probe,omitempty"`
	SharedProbeSourceName             string     `json:"shared_probe_source_name,omitempty"`
	ProbeModel                        string     `json:"-"`
	DisplayName                       string     `json:"-"`
	RequestSuccessRate                *float64   `json:"request_success_rate"`
	ProbeSuccessRate                  *float64   `json:"probe_success_rate"`
	ProbeMetricsVersion               int        `json:"probe_metrics_version"`
	ProbeTTFTP50Ms                    *int64     `json:"probe_ttft_p50_ms"`
	ProbeLatencyP50Ms                 *int64     `json:"probe_latency_p50_ms"`
	ProbeCacheReadRate                *float64   `json:"probe_cache_read_rate"`
	ProbeCacheState                   string     `json:"probe_cache_sample_state"`
	ProbeCacheScope                   string     `json:"probe_cache_scope"`
	ProbeCacheStatistic               string     `json:"probe_cache_statistic"`
	ProbeCacheVerifiedAt              *time.Time `json:"probe_cache_verified_at"`
	ProbeCacheVerificationVersion     int        `json:"probe_cache_verification_version"`
	ProbeCacheVerificationWindowHours int        `json:"probe_cache_verification_window_hours"`
	PoolQuotaState                    string     `json:"pool_quota_state,omitempty"`
	PoolQuotaResetsAt                 *time.Time `json:"pool_quota_resets_at,omitempty"`
	PoolQuotaObservedAt               *time.Time `json:"pool_quota_observed_at,omitempty"`
	HistoryWindowMinutes              int        `json:"history_window_minutes"`
	// Retired rolling-rate field stays null so older clients cannot mislabel a peak.
	CacheReadRate      *float64                    `json:"cache_read_rate"`
	CachePeakHourRate  *float64                    `json:"cache_peak_hour_rate"`
	CacheSampleState   string                      `json:"cache_sample_state"`
	CacheScope         string                      `json:"cache_scope"`
	CacheStatistic     string                      `json:"cache_statistic"`
	CacheLookbackHours int                         `json:"cache_lookback_hours"`
	CacheHourStart     *time.Time                  `json:"cache_hour_start"`
	CacheHourEnd       *time.Time                  `json:"cache_hour_end"`
	TTFTP50Ms          *int64                      `json:"ttft_p50_ms"`
	RequestSampleState string                      `json:"request_sample_state"`
	ProbeSampleState   string                      `json:"probe_sample_state"`
	WindowMinutes      int                         `json:"window_minutes"`
	MinRequests        int                         `json:"min_requests"`
	Cells              []ChannelMonitorV3GroupCell `json:"cells"`
}

type GroupI18n map[string]struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}
type GroupModelAllowlist struct {
	Enabled bool     `json:"enabled"`
	Models  []string `json:"models,omitempty"`
}

const monitorPath = "/internal/v1/monitor/v3/"

func (c *Client) monitor(ctx context.Context, method, route string, input, output any) error {
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return err
		}
	}
	status, data, err := c.request(ctx, method, monitorPath+route, "", body, SyncTimeout)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		var envelope struct {
			Code  string `json:"code"`
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(data, &envelope)
		if envelope.Code == "" {
			envelope.Code = envelope.Error.Code
		}
		return &HTTPError{Status: status, Code: envelope.Code}
	}
	if output != nil && json.Unmarshal(data, output) != nil {
		return fmt.Errorf("invalid Core monitor response")
	}
	return nil
}

func (c *Client) SyncMonitorProbeConfig(ctx context.Context, cfg ExtMonitorProbeConfig) error {
	return c.monitor(ctx, http.MethodPut, "probe-config-sync", cfg, nil)
}
func (c *Client) FetchMonitorSync(ctx context.Context, q ExtMonitorSyncQuery) (ExtMonitorSyncPage, error) {
	var out ExtMonitorSyncPage
	v := url.Values{}
	if q.Watermark != nil {
		v.Set("watermark", q.Watermark.UTC().Format(time.RFC3339Nano))
	}
	if q.BucketLimit != 0 {
		v.Set("bucket_limit", strconv.Itoa(q.BucketLimit))
	}
	if q.FactsCursor != "" {
		v.Set("facts_cursor", q.FactsCursor)
	}
	if q.ProbeAfterID != 0 {
		v.Set("probe_after_id", strconv.FormatInt(q.ProbeAfterID, 10))
	}
	if q.GroupAfterID != 0 {
		v.Set("group_after_id", strconv.FormatInt(q.GroupAfterID, 10))
	}
	v.Set("include_cache", strconv.FormatBool(q.IncludeCache))
	err := c.monitor(ctx, http.MethodGet, "sync?"+v.Encode(), nil, &out)
	return out, err
}
func (c *Client) WriteMonitorStatusSnapshot(ctx context.Context, snap ExtMonitorStatusSnapshot) error {
	return c.monitor(ctx, http.MethodPut, "status-snapshot", snap, nil)
}
func (c *Client) NotifyMonitorAlert(ctx context.Context, alert ExtMonitorAlert) (ExtMonitorAlertReceipt, error) {
	var out ExtMonitorAlertReceipt
	err := c.monitor(ctx, http.MethodPost, "alerts/notify", alert, &out)
	return out, err
}

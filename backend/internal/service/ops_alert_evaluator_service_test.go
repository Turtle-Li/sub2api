//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

var _ OpsRepository = (*stubOpsRepo)(nil)

type stubOpsRepo struct {
	OpsRepository
	overview *OpsDashboardOverview
	err      error
}

func (s *stubOpsRepo) GetDashboardOverview(ctx context.Context, filter *OpsDashboardFilter) (*OpsDashboardOverview, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.overview != nil {
		return s.overview, nil
	}
	return &OpsDashboardOverview{}, nil
}

func TestComputeGroupAvailableRatio(t *testing.T) {
	t.Parallel()

	t.Run("正常情况: 10个账号, 8个可用 = 80%", func(t *testing.T) {
		t.Parallel()

		got := computeGroupAvailableRatio(&GroupAvailability{
			TotalAccounts:  10,
			AvailableCount: 8,
		})
		require.InDelta(t, 80.0, got, 0.0001)
	})

	t.Run("边界情况: TotalAccounts = 0 应返回 0", func(t *testing.T) {
		t.Parallel()

		got := computeGroupAvailableRatio(&GroupAvailability{
			TotalAccounts:  0,
			AvailableCount: 8,
		})
		require.Equal(t, 0.0, got)
	})

	t.Run("边界情况: AvailableCount = 0 应返回 0%", func(t *testing.T) {
		t.Parallel()

		got := computeGroupAvailableRatio(&GroupAvailability{
			TotalAccounts:  10,
			AvailableCount: 0,
		})
		require.Equal(t, 0.0, got)
	})
}

func TestCountAccountsByCondition(t *testing.T) {
	t.Parallel()

	t.Run("测试限流账号统计: acc.IsRateLimited", func(t *testing.T) {
		t.Parallel()

		accounts := map[int64]*AccountAvailability{
			1: {IsRateLimited: true},
			2: {IsRateLimited: false},
			3: {IsRateLimited: true},
		}

		got := countAccountsByCondition(accounts, func(acc *AccountAvailability) bool {
			return acc.IsRateLimited
		})
		require.Equal(t, int64(2), got)
	})

	t.Run("测试错误账号统计（排除临时不可调度）: acc.HasError && acc.TempUnschedulableUntil == nil", func(t *testing.T) {
		t.Parallel()

		until := time.Now().UTC().Add(5 * time.Minute)
		accounts := map[int64]*AccountAvailability{
			1: {HasError: true},
			2: {HasError: true, TempUnschedulableUntil: &until},
			3: {HasError: false},
		}

		got := countAccountsByCondition(accounts, func(acc *AccountAvailability) bool {
			return acc.HasError && acc.TempUnschedulableUntil == nil
		})
		require.Equal(t, int64(1), got)
	})

	t.Run("边界情况: 空 map 应返回 0", func(t *testing.T) {
		t.Parallel()

		got := countAccountsByCondition(map[int64]*AccountAvailability{}, func(acc *AccountAvailability) bool {
			return acc.IsRateLimited
		})
		require.Equal(t, int64(0), got)
	})
}

// TestComputeRuleMetric_AccountTempUnscheduledCount verifies the new
// account_temp_unscheduled_count metric counts accounts currently in the
// temp-unscheduled window and ignores those whose window has expired or
// were never temp-unscheduled.
func TestComputeRuleMetric_AccountTempUnscheduledCount(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	futureUntil := now.Add(5 * time.Minute)
	pastUntil := now.Add(-1 * time.Minute)

	availability := &OpsAccountAvailability{
		Accounts: map[int64]*AccountAvailability{
			// currently temp-unscheduled (window active)
			1: {TempUnschedulableUntil: &futureUntil},
			2: {TempUnschedulableUntil: &futureUntil},
			// temp-unsched window already expired → should NOT count
			3: {TempUnschedulableUntil: &pastUntil},
			// never temp-unscheduled
			4: {HasError: true},
			5: {IsRateLimited: true},
		},
	}

	opsService := &OpsService{
		getAccountAvailability: func(_ context.Context, _ string, _ *int64) (*OpsAccountAvailability, error) {
			return availability, nil
		},
	}
	svc := &OpsAlertEvaluatorService{
		opsService: opsService,
		opsRepo:    &stubOpsRepo{},
	}

	rule := &OpsAlertRule{MetricType: "account_temp_unscheduled_count"}
	valMetric, err := svc.computeRuleMetric(context.Background(), rule, nil,
		now.Add(-5*time.Minute), now, "", nil)
	require.NoError(t, err)
	val, ok := valMetric.value, valMetric.available

	require.True(t, ok)
	require.InDelta(t, 2.0, val, 0.0001, "only 2 accounts have an active temp-unsched window")
}

func TestComputeRuleMetricNewIndicators(t *testing.T) {
	t.Parallel()

	groupID := int64(101)
	platform := "openai"

	availability := &OpsAccountAvailability{
		Group: &GroupAvailability{
			GroupID:        groupID,
			TotalAccounts:  10,
			AvailableCount: 8,
		},
		Accounts: map[int64]*AccountAvailability{
			1: {IsRateLimited: true},
			2: {IsRateLimited: true},
			3: {HasError: true},
			4: {HasError: true, TempUnschedulableUntil: timePtr(time.Now().UTC().Add(2 * time.Minute))},
			5: {HasError: false, IsRateLimited: false},
		},
	}

	opsService := &OpsService{
		getAccountAvailability: func(_ context.Context, _ string, _ *int64) (*OpsAccountAvailability, error) {
			return availability, nil
		},
	}

	svc := &OpsAlertEvaluatorService{
		opsService: opsService,
		opsRepo:    &stubOpsRepo{overview: &OpsDashboardOverview{}},
	}

	start := time.Now().UTC().Add(-5 * time.Minute)
	end := time.Now().UTC()
	ctx := context.Background()

	tests := []struct {
		name       string
		metricType string
		groupID    *int64
		wantValue  float64
		wantOK     bool
	}{
		{
			name:       "group_available_accounts",
			metricType: "group_available_accounts",
			groupID:    &groupID,
			wantValue:  8,
			wantOK:     true,
		},
		{
			name:       "group_available_ratio",
			metricType: "group_available_ratio",
			groupID:    &groupID,
			wantValue:  80.0,
			wantOK:     true,
		},
		{
			name:       "account_rate_limited_count",
			metricType: "account_rate_limited_count",
			groupID:    nil,
			wantValue:  2,
			wantOK:     true,
		},
		{
			name:       "account_error_count",
			metricType: "account_error_count",
			groupID:    nil,
			wantValue:  1,
			wantOK:     true,
		},
		{
			name:       "group_available_accounts without group_id returns false",
			metricType: "group_available_accounts",
			groupID:    nil,
			wantValue:  0,
			wantOK:     false,
		},
		{
			name:       "group_available_ratio without group_id returns false",
			metricType: "group_available_ratio",
			groupID:    nil,
			wantValue:  0,
			wantOK:     false,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rule := &OpsAlertRule{
				MetricType: tt.metricType,
			}
			gotValueMetric, err := svc.computeRuleMetric(ctx, rule, nil, start, end, platform, tt.groupID)
			require.NoError(t, err)
			gotValue, gotOK := gotValueMetric.value, gotValueMetric.available
			require.Equal(t, tt.wantOK, gotOK)
			if !tt.wantOK {
				return
			}
			require.InDelta(t, tt.wantValue, gotValue, 0.0001)
		})
	}
}

func TestComputeRuleMetricNetworkBandwidth(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()

	t.Run("bandwidth utilization uses the higher configured direction", func(t *testing.T) {
		t.Parallel()

		opsService := newNetworkMetricTestOpsService(t, &OpsNetworkBandwidthSettings{
			Enabled:         true,
			Iface:           "eth0",
			RXLimitMbps:     float64Ptr(20),
			TXLimitMbps:     float64Ptr(10),
			LimitSource:     opsNetworkLimitSourceManual,
			WarnPercent:     80,
			CriticalPercent: 95,
		}, opsNetworkCounters{
			RXBytes: 2_500_000,
			TXBytes: 5_000_000,
		}, opsNetworkCounters{}, now.Add(-10*time.Second), nil)

		svc := &OpsAlertEvaluatorService{opsService: opsService, opsRepo: &stubOpsRepo{}}
		gotMetric, err := svc.computeRuleMetric(context.Background(), &OpsAlertRule{MetricType: "bandwidth_utilization"}, nil, now.Add(-time.Minute), now, "", nil)
		require.NoError(t, err)
		got, ok := gotMetric.value, gotMetric.available
		require.True(t, ok)
		require.Greater(t, got, 35.0)
		require.Less(t, got, 45.0)
	})

	t.Run("bandwidth utilization is unavailable without a matching limit", func(t *testing.T) {
		t.Parallel()

		opsService := newNetworkMetricTestOpsService(t, &OpsNetworkBandwidthSettings{
			Enabled:         true,
			Iface:           "eth0",
			LimitSource:     opsNetworkLimitSourceUnknown,
			WarnPercent:     80,
			CriticalPercent: 95,
		}, opsNetworkCounters{
			RXBytes: 2_500_000,
			TXBytes: 5_000_000,
		}, opsNetworkCounters{}, now.Add(-10*time.Second), nil)

		svc := &OpsAlertEvaluatorService{opsService: opsService, opsRepo: &stubOpsRepo{}}
		gotMetric, err := svc.computeRuleMetric(context.Background(), &OpsAlertRule{MetricType: "bandwidth_utilization"}, nil, now.Add(-time.Minute), now, "", nil)
		require.NoError(t, err)
		got, ok := gotMetric.value, gotMetric.available
		require.False(t, ok)
		require.Zero(t, got)
	})

	t.Run("legacy bandwidth utilization metric remains readable", func(t *testing.T) {
		t.Parallel()

		opsService := newNetworkMetricTestOpsService(t, &OpsNetworkBandwidthSettings{
			Enabled:         true,
			Iface:           "eth0",
			RXLimitMbps:     float64Ptr(20),
			TXLimitMbps:     float64Ptr(10),
			LimitSource:     opsNetworkLimitSourceManual,
			WarnPercent:     80,
			CriticalPercent: 95,
		}, opsNetworkCounters{
			RXBytes: 2_500_000,
			TXBytes: 5_000_000,
		}, opsNetworkCounters{}, now.Add(-10*time.Second), nil)

		svc := &OpsAlertEvaluatorService{opsService: opsService, opsRepo: &stubOpsRepo{}}
		gotMetric, err := svc.computeRuleMetric(context.Background(), &OpsAlertRule{MetricType: "network_bandwidth_utilization_percent"}, nil, now.Add(-time.Minute), now, "", nil)
		require.NoError(t, err)
		got, ok := gotMetric.value, gotMetric.available
		require.True(t, ok)
		require.Greater(t, got, 35.0)
		require.Less(t, got, 45.0)
	})

	t.Run("deprecated direction-specific utilization metrics remain readable", func(t *testing.T) {
		t.Parallel()

		opsService := newNetworkMetricTestOpsService(t, &OpsNetworkBandwidthSettings{
			Enabled:         true,
			Iface:           "eth0",
			RXLimitMbps:     float64Ptr(20),
			TXLimitMbps:     float64Ptr(10),
			LimitSource:     opsNetworkLimitSourceManual,
			WarnPercent:     80,
			CriticalPercent: 95,
		}, opsNetworkCounters{
			RXBytes: 2_500_000,
			TXBytes: 5_000_000,
		}, opsNetworkCounters{}, now.Add(-10*time.Second), nil)
		svc := &OpsAlertEvaluatorService{opsService: opsService, opsRepo: &stubOpsRepo{}}
		txMetric, err := svc.computeRuleMetric(context.Background(), &OpsAlertRule{MetricType: "network_tx_utilization_percent"}, nil, now.Add(-time.Minute), now, "", nil)
		require.NoError(t, err)
		tx, ok := txMetric.value, txMetric.available
		require.True(t, ok)
		require.Greater(t, tx, 35.0)
		require.Less(t, tx, 45.0)

		rxMetric, err := svc.computeRuleMetric(context.Background(), &OpsAlertRule{MetricType: "network_rx_utilization_percent"}, nil, now.Add(-time.Minute), now, "", nil)
		require.NoError(t, err)
		rx, ok := rxMetric.value, rxMetric.available
		require.True(t, ok)
		require.Greater(t, rx, 9.0)
		require.Less(t, rx, 11.0)
	})

}

func newNetworkMetricTestOpsService(
	t *testing.T,
	cfg *OpsNetworkBandwidthSettings,
	current opsNetworkCounters,
	last opsNetworkCounters,
	lastAt time.Time,
	samples []opsNetworkSample,
) *OpsService {
	t.Helper()

	tmp := t.TempDir()
	statsDir := filepath.Join(tmp, "eth0", "statistics")
	require.NoError(t, os.MkdirAll(statsDir, 0o755))
	writeCounter := func(name string, value uint64) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(statsDir, name), []byte(fmt.Sprintf("%d\n", value)), 0o644))
	}
	writeCounter("rx_bytes", current.RXBytes)
	writeCounter("tx_bytes", current.TXBytes)
	writeCounter("rx_dropped", current.RXDropped)
	writeCounter("tx_dropped", current.TXDropped)
	writeCounter("rx_errors", current.RXErrors)
	writeCounter("tx_errors", current.TXErrors)

	rawCfg, err := json.Marshal(cfg)
	require.NoError(t, err)

	return &OpsService{
		settingRepo: &settingRepoStub{values: map[string]string{
			SettingKeyOpsMonitoringEnabled:        "true",
			SettingKeyOpsNetworkBandwidthSettings: string(rawCfg),
		}},
		networkSampler: &opsNetworkSampler{
			basePath:  tmp,
			procPath:  filepath.Join(tmp, "route"),
			lastIface: "eth0",
			last:      last,
			lastAt:    lastAt,
			samples:   samples,
		},
	}
}

type silencedRuleRepo struct {
	opsRepoMock
	filters map[string]any
	silence *OpsAlertSilence
	fired   int
}

func (r *silencedRuleRepo) ListAlertRules(context.Context) ([]*OpsAlertRule, error) {
	return []*OpsAlertRule{{ID: 1, Enabled: true, MetricType: "cpu_usage_percent", Operator: ">", Threshold: 80, Filters: r.filters}}, nil
}

func (r *silencedRuleRepo) GetLatestSystemMetrics(context.Context, int) (*OpsSystemMetricsSnapshot, error) {
	return &OpsSystemMetricsSnapshot{CPUUsagePercent: float64Ptr(95)}, nil
}

func (r *silencedRuleRepo) CreateAlertSilence(_ context.Context, input *OpsAlertSilence) (*OpsAlertSilence, error) {
	r.silence = input
	return input, nil
}

func (r *silencedRuleRepo) IsAlertSilenced(_ context.Context, ruleID int64, platform string, groupID *int64, region *string, _ time.Time) (bool, error) {
	return r.silence != nil && r.silence.RuleID == ruleID && r.silence.Platform == platform &&
		reflect.DeepEqual(r.silence.GroupID, groupID) && reflect.DeepEqual(r.silence.Region, region), nil
}

func (r *silencedRuleRepo) CreateAlertEvent(_ context.Context, event *OpsAlertEvent) (*OpsAlertEvent, error) {
	r.fired++
	return event, nil
}

func TestOpsAlertEvaluator_SilencedRuleDoesNotFire(t *testing.T) {
	for name, filters := range map[string]map[string]any{
		"no filters": nil, "platform": {"platform": PlatformOpenAI}, "group": {"group_id": 11.0}, "region": {"region": "west"},
	} {
		t.Run(name, func(t *testing.T) {
			repo := &silencedRuleRepo{filters: filters}
			ops := NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			evaluate := func() int {
				repo.fired = 0
				NewOpsAlertEvaluatorService(ops, repo, nil, nil, nil, nil, nil).evaluateOnce(time.Minute)
				return repo.fired
			}
			require.Equal(t, 1, evaluate())
			_, err := ops.CreateAlertSilence(context.Background(), &OpsAlertSilence{RuleID: 1, Until: time.Now().Add(time.Hour)})
			require.NoError(t, err)
			require.Zero(t, evaluate())
		})
	}
}

func TestOpsService_CreateAlertSilence_RuleScopeTooLong(t *testing.T) {
	for _, field := range []string{"platform", "region"} {
		t.Run(field, func(t *testing.T) {
			silence := func(length int) error {
				repo := &silencedRuleRepo{filters: map[string]any{field: strings.Repeat("é", length)}}
				ops := NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
				_, err := ops.CreateAlertSilence(context.Background(), &OpsAlertSilence{RuleID: 1, Until: time.Now().Add(time.Hour)})
				return err
			}
			require.NoError(t, silence(64))
			err := silence(65)
			require.Equal(t, 400, infraerrors.Code(err))
			require.Equal(t, "OPS_ALERT_RULE_SCOPE_TOO_LONG", infraerrors.Reason(err))
		})
	}
}

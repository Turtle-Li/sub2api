package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestFinanceLedgerFiltersUseClosedShanghaiDates(t *testing.T) {
	// 00:30 the next day in Shanghai; close/grace time for that ledger day
	// is not over yet.
	now := time.Date(2026, 12, 4, 16, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, query string
		want        service.FinanceLedgerFilter
		wantErr     bool
	}{
		{name: "defaults", want: service.FinanceLedgerFilter{From: "2026-11-27", To: "2026-12-03", Limit: 100}},
		{name: "combined scope", query: "?from=2026-11-04&to=2026-12-04&group_id=8&platform=OpenAI&currency=cny&limit=40&offset=5",
			want: service.FinanceLedgerFilter{From: "2026-11-04", To: "2026-12-04", GroupID: 8, Platform: "openai", Currency: "CNY", Limit: 40, Offset: 5}},
		{name: "ongoing day", query: "?to=2026-12-05", wantErr: true},
		{name: "inverted range", query: "?from=2026-12-03&to=2026-12-02", wantErr: true},
		{name: "over a month", query: "?from=2026-11-03&to=2026-12-04", wantErr: true},
		{name: "unsupported currency", query: "?currency=EUR", wantErr: true},
		{name: "invalid group", query: "?group_id=-1", wantErr: true},
		{name: "invalid platform", query: "?platform=openai%2Fother", wantErr: true},
		{name: "invalid page", query: "?limit=501", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/finance/ledger"+tc.query, nil)
			got, err := parseFinanceLedgerFilter(c, now)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestFinanceLedgerAlertRuleNegativeThresholdAndCurrency(t *testing.T) {
	for _, tc := range []struct {
		operator, filters string
		valid             bool
	}{
		{"<", `{"group_id":12,"currency":"USD"}`, true},
		{"<=", `{"group_id":12,"currency":"CNY","platform":"openai"}`, true},
		{">", `{"group_id":12,"currency":"USD"}`, false},
		{"<", `{"group_id":12}`, false},
		{"<", `{"group_id":12,"currency":"EUR"}`, false},
		{"<", `{"currency":"CNY"}`, false},
		{"<", `{"group_id":12,"currency":"USD","region":"any"}`, false},
	} {
		raw := map[string]json.RawMessage{"name": json.RawMessage(`"net loss"`), "metric_type": json.RawMessage(`"group_daily_gross_profit"`), "operator": json.RawMessage(`"` + tc.operator + `"`), "threshold": json.RawMessage(`-1.25`), "filters": json.RawMessage(tc.filters)}
		rule, err := validateOpsAlertRulePayload(raw)
		if !tc.valid {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, service.OpsAlertMetricGroupDailyGrossProfit, rule.MetricType)
		require.Equal(t, -1.25, rule.Threshold)
	}
}

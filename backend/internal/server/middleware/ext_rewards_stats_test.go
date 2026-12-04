package middleware

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestExtRewardsStatsSignedMergeAndDegrade(t *testing.T) {
	var result atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.RequestURI != "/ext-internal/v1/rewards/admin-activity-stats?date=2026-12-05" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected extension activity request")
		}
		h, ok := readInternalAuthHeaders(r.Header)
		digest := sha256.Sum256([]byte(r.Header.Get(ExtAssertionHeader)))
		if !ok || h.service != "core-bridge" || h.signature != signExtBridgeRequest(r.Method, r.RequestURI, h, nil, extGoldenKey) || h.onBehalfOf != "a1:"+base64.RawURLEncoding.EncodeToString(digest[:]) {
			t.Error("stats request lacks signed and bound assertion")
		}
		switch result.Load() {
		case 1:
			_, _ = io.WriteString(w, `{"today_checkin_count":3,"today_lottery_draws":4,"today_farm_exchanges":5,"today_minigame_claims":0,"daily_global_credit_budget":42}`)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		case 3:
			_, _ = io.WriteString(w, `{"today_checkin_count":3}`)
		default:
			<-r.Context().Done()
		}
	}))
	t.Cleanup(remote.Close)
	facts := extBridgeFacts{}
	proxy := NewExtBridgeProxy(extBridgeTestConfig(remote.URL, "ext"), facts, facts, facts)
	router := gin.New()
	router.GET("/stats", func(c *gin.Context) {
		c.Set(string(ContextKeyUser), AuthSubject{UserID: 42})
		c.Set(string(ContextKeyUserRole), service.RoleAdmin)
		c.Set("auth_method", "jwt")
		stats := service.RewardData{"today_date": "2026-12-05", "active_bonus_pool_total": 9, "today_checkin_count": 0}
		proxy.MergeRewardsActivity(c, stats)
		c.JSON(200, stats)
	})
	for _, value := range []int32{1, 2, 3, 4} {
		result.Store(value)
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/stats", nil)
		r.Header.Set("Authorization", "Bearer not-sent")
		r.Header.Set("Cookie", "not-sent=1")
		r.RemoteAddr = "203.0.113.10:34567"
		started := time.Now()
		router.ServeHTTP(w, r)
		require.Equal(t, 200, w.Code)
		var stats map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &stats))
		require.Equal(t, float64(9), stats["active_bonus_pool_total"])
		require.Equal(t, value != 1, stats["ext_degraded"])
		if value == 1 {
			require.Equal(t, float64(3), stats["today_checkin_count"])
			require.Equal(t, float64(42), stats["daily_global_credit_budget"])
		} else {
			require.Zero(t, stats["today_checkin_count"])
		}
		if value == 4 {
			require.Less(t, time.Since(started), 4*time.Second)
		}
	}
}

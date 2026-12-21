//go:build unit

package drain_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/sysutil"
	"github.com/Wei-Shaw/sub2api/internal/server"
	"github.com/Wei-Shaw/sub2api/internal/server/drain"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestTrafficFenceIsIndependentOfProcessDrain(t *testing.T) {
	drain.ResetForTest()
	t.Cleanup(drain.ResetForTest)
	db, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })
	dir := t.TempDir()
	state, token := filepath.Join(dir, "traffic"), filepath.Join(dir, "monitor")
	t.Setenv("SUB2API_TRAFFIC_STATE_FILE", state)
	t.Setenv("SUB2API_INTERNAL_HEALTH_TOKEN_FILE", token)
	require.NoError(t, os.WriteFile(token, []byte("test-monitor-token"), 0600))
	require.NoError(t, os.WriteFile(state, []byte("accepting\n"), 0600))
	health := server.ProvideHealthService(db, client, nil)
	r := gin.New()
	r.Use(health.TrafficAdmission())
	routes.RegisterCommonRoutes(r, health)
	r.GET("/business", func(c *gin.Context) { c.Status(http.StatusOK) })
	probe := func(method, path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		if path != "/business" {
			req.Header.Set("X-Monitor-Token", "test-monitor-token")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, "%s %s", method, path)
		if path == "/health" {
			require.NotEmpty(t, w.Header().Get("X-Sub2API-Boot-ID"))
			require.Equal(t, sysutil.BootID(), w.Header().Get("X-Sub2API-Boot-ID"))
		}
		return w
	}
	mock.ExpectPing()
	probe("GET", "/internal/readyz", 200)
	probe("GET", "/business", 200)
	require.NoError(t, os.WriteFile(state, []byte("draining\n"), 0600))
	probe("GET", "/internal/readyz", 503)
	probe("GET", "/business", 503)
	require.JSONEq(t, `{"live":true,"in_flight_requests":0}`, probe("GET", "/internal/livez", 200).Body.String())
	require.False(t, drain.Draining())
	probe("HEAD", "/health", 200)
	require.JSONEq(t, `{"status":"ok"}`, probe("GET", "/health", 200).Body.String())
	require.NoError(t, os.WriteFile(state, []byte("accepting\n"), 0600))
	// Process drain begins (e.g. ShutdownDrainSeconds window): probes fail with 503
	// so load balancers stop routing, while TrafficAdmission still serves arrivals
	// until SetAccepting(false) is flipped right before listener shutdown.
	drain.Begin()
	probe("HEAD", "/health", 503)
	require.JSONEq(t, `{"status":"draining"}`, probe("GET", "/health", 503).Body.String())
	probe("GET", "/internal/readyz", 503)
	probe("GET", "/business", 200)
	health.SetAccepting(false)
	probe("GET", "/business", 503)
	require.NoError(t, mock.ExpectationsWereMet())
}

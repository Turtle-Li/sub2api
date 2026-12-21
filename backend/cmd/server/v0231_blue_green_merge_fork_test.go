package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server"
	"github.com/Wei-Shaw/sub2api/internal/server/drain"
	"github.com/Wei-Shaw/sub2api/internal/server/graceful"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestSupervisorOnlyForStandaloneAll(t *testing.T) {
	for _, key := range []string{"SUB2API_NO_SUPERVISOR", "SUB2API_WORKER", "SUB2API_TRAFFIC_STATE_FILE", "SUB2API_BACKGROUND_STATE_FILE"} {
		t.Setenv(key, " ")
	}
	all := config.ProcessModeAll
	require.Equal(t, graceful.ShouldSupervise(), shouldSuperviseForRuntime(all, false, false, false))
	for _, mode := range []config.ProcessMode{config.ProcessModeWorker, config.ProcessModeGateway, ""} {
		require.False(t, shouldSuperviseForRuntime(mode, false, false, false))
	}
	require.False(t, shouldSuperviseForRuntime(all, true, false, false))
	require.False(t, shouldSuperviseForRuntime(all, false, true, false))
	require.False(t, shouldSuperviseForRuntime(all, false, false, true))
	for key, value := range map[string]string{
		"SUB2API_NO_SUPERVISOR": "1", "SUB2API_WORKER": "1",
		"SUB2API_TRAFFIC_STATE_FILE": " /run/traffic ", "SUB2API_BACKGROUND_STATE_FILE": "/run/background",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			require.False(t, shouldSuperviseForRuntime(all, false, false, false))
		})
	}
}

func TestLifecycleJoinsBackgroundBeforeSettlement(t *testing.T) {
	started, release, joining := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var stops atomic.Int32
	var order []string
	step := func(name string) []cleanupStep {
		return []cleanupStep{{name, func() error { order = append(order, name); return nil }}}
	}
	lifecycle := newPhasedLifecycle(func(context.Context) []cleanupStep {
		return []cleanupStep{{"timer", func() error {
			stops.Add(1)
			close(started)
			<-release
			order = append(order, "background")
			return nil
		}}}
	}, func(ctx context.Context, drained bool, join cleanupStep) error {
		close(joining)
		return executePhasedCleanup(ctx, drained, []cleanupStep{join}, step("usage"), step("flush"), step("infra"))
	})
	go lifecycle.StopBackground()
	<-started
	done := make(chan error, 1)
	go func() { done <- lifecycle.Cleanup(true) }()
	<-joining
	select {
	case err := <-done:
		t.Fatalf("cleanup returned before the producer stopped: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-done)
	lifecycle.StopBackground()
	require.NoError(t, lifecycle.Cleanup(true))
	require.EqualValues(t, 1, stops.Load())
	require.Equal(t, []string{"background", "usage", "flush", "infra"}, order)
}

func TestLifecycleRefusesUnsafeSettlementShutdown(t *testing.T) {
	for _, drained := range []bool{false, true} {
		var stopped, settled atomic.Bool
		lifecycle := newPhasedLifecycle(func(context.Context) []cleanupStep {
			return []cleanupStep{{"timer", func() error {
				stopped.Store(true)
				if drained {
					return errors.New("worker still active")
				}
				return nil
			}}}
		}, func(ctx context.Context, drained bool, join cleanupStep) error {
			steps := []cleanupStep{{"sink", func() error { settled.Store(true); return nil }}}
			return executePhasedCleanup(ctx, drained, []cleanupStep{join}, steps, steps, steps)
		})
		err := lifecycle.Cleanup(drained)
		require.Error(t, err)
		require.ErrorIs(t, lifecycle.Cleanup(true), err)
		require.True(t, stopped.Load())
		require.False(t, settled.Load())
	}
}

func TestShutdownServer_DrainWindowKeepsTrafficAdmissionOpenUntilShutdown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, _, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	dir := t.TempDir()
	stateFile := filepath.Join(dir, "traffic")
	tokenFile := filepath.Join(dir, "token")
	require.NoError(t, os.WriteFile(stateFile, []byte("accepting\n"), 0o600))
	require.NoError(t, os.WriteFile(tokenFile, []byte("tok"), 0o600))
	t.Setenv("SUB2API_TRAFFIC_STATE_FILE", stateFile)
	t.Setenv("SUB2API_INTERNAL_HEALTH_TOKEN_FILE", tokenFile)

	health := server.ProvideHealthService(db, rdb, nil)
	r := gin.New()
	r.Use(health.TrafficAdmission())
	routes.RegisterCommonRoutes(r, health)
	r.GET("/business", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := &http.Server{Handler: r, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	baseURL := "http://" + ln.Addr().String()

	forceCh := make(chan struct{})
	type result struct {
		drained  bool
		exitCode int
	}
	done := make(chan result, 1)
	go func() {
		drained, code := shutdownServer(
			&Application{Server: srv, Health: health},
			config.ServerConfig{ShutdownDrainSeconds: 60, ShutdownTimeoutSeconds: 5},
			graceful.ShutdownSignal{Mode: graceful.ModeServiceStop, PreemptCh: forceCh, ForceAbortCh: forceCh},
			nil,
		)
		done <- result{drained: drained, exitCode: code}
	}()

	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	require.Eventually(t, drain.Draining, time.Second, 10*time.Millisecond)

	// Probes report 503 during ShutdownDrainSeconds, while business requests still succeed.
	resp, err := client.Get(baseURL + "/health")
	require.NoError(t, err)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	_ = resp.Body.Close()

	req, err := http.NewRequest(http.MethodGet, baseURL+"/internal/readyz", nil)
	require.NoError(t, err)
	req.Header.Set("X-Monitor-Token", "tok")
	resp, err = client.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	_ = resp.Body.Close()

	resp, err = client.Get(baseURL + "/business")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	close(forceCh)
	res := <-done
	require.True(t, res.drained)
	require.Zero(t, res.exitCode)
}

func TestShutdownServer_AlreadyClosedForceAbortSkipsDrainDelay(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := &http.Server{Handler: r, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	closed := make(chan struct{})
	close(closed)
	start := time.Now()
	drained, code := shutdownServer(
		&Application{Server: srv},
		config.ServerConfig{ShutdownDrainSeconds: 60, ShutdownTimeoutSeconds: 5},
		graceful.ShutdownSignal{Mode: graceful.ModeServiceStop, PreemptCh: closed, ForceAbortCh: closed},
		nil,
	)
	require.True(t, drained)
	require.Zero(t, code)
	require.Less(t, time.Since(start), 2*time.Second)
}

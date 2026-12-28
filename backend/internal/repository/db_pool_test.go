package repository

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"

	_ "github.com/lib/pq"
)

func TestClampDBPoolSettings(t *testing.T) {
	tests := []struct {
		name                string
		connMaxLifetime     int
		connMaxIdleTime     int
		wantMaxLifetime     time.Duration
		wantConnMaxIdleTime time.Duration
	}{
		{
			name:                "zero values fall back to safe defaults",
			connMaxLifetime:     0,
			connMaxIdleTime:     0,
			wantMaxLifetime:     30 * time.Minute,
			wantConnMaxIdleTime: 5 * time.Minute,
		},
		{
			name:                "negative values fall back to safe defaults",
			connMaxLifetime:     -1,
			connMaxIdleTime:     -5,
			wantMaxLifetime:     30 * time.Minute,
			wantConnMaxIdleTime: 5 * time.Minute,
		},
		{
			name:                "reasonable values pass through",
			connMaxLifetime:     15,
			connMaxIdleTime:     3,
			wantMaxLifetime:     15 * time.Minute,
			wantConnMaxIdleTime: 3 * time.Minute,
		},
		{
			name:                "values over twenty four hours fall back to safe defaults",
			connMaxLifetime:     24*60 + 1,
			connMaxIdleTime:     24*60 + 1,
			wantMaxLifetime:     30 * time.Minute,
			wantConnMaxIdleTime: 5 * time.Minute,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{
				Database: config.DatabaseConfig{
					MaxOpenConns:           50,
					MaxIdleConns:           10,
					ConnMaxLifetimeMinutes: tt.connMaxLifetime,
					ConnMaxIdleTimeMinutes: tt.connMaxIdleTime,
				},
			}

			settings := clampDBPoolSettings(cfg)
			require.Equal(t, 50, settings.MaxOpenConns)
			require.Equal(t, 10, settings.MaxIdleConns)
			require.Equal(t, tt.wantMaxLifetime, settings.ConnMaxLifetime)
			require.Equal(t, tt.wantConnMaxIdleTime, settings.ConnMaxIdleTime)
		})
	}
}

func TestApplyDBPoolSettings(t *testing.T) {
	cfg := &config.Config{
		Database: config.DatabaseConfig{
			MaxOpenConns:           40,
			MaxIdleConns:           8,
			ConnMaxLifetimeMinutes: 15,
			ConnMaxIdleTimeMinutes: 3,
		},
	}

	db, err := sql.Open("postgres", "host=127.0.0.1 port=5432 user=postgres sslmode=disable")
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
	})

	applyDBPoolSettings(db, cfg)
	stats := db.Stats()
	require.Equal(t, 40, stats.MaxOpenConnections)
}

func TestPoolConfigurationLogs(t *testing.T) {
	for _, tt := range []struct {
		mode config.ProcessMode
		open int
		warn bool
	}{
		{config.ProcessModeWorker, 16, false}, {config.ProcessModeWorker, 17, true},
		{config.ProcessModeGateway, 64, false}, {config.ProcessModeGateway, 65, true},
		{config.ProcessModeAll, 64, false}, {config.ProcessModeAll, 65, true},
	} {
		t.Run(string(tt.mode), func(t *testing.T) {
			var output bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			db, err := sql.Open("postgres", "")
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			cfg := &config.Config{
				ProcessMode: string(tt.mode),
				Database: config.DatabaseConfig{MaxOpenConns: tt.open, MaxIdleConns: 2,
					ConnMaxLifetimeMinutes: 30, ConnMaxIdleTimeMinutes: 5},
				Redis: config.RedisConfig{PoolSize: 16, MinIdleConns: 0},
			}
			applyDBPoolSettings(db, cfg)
			rdb := InitRedis(cfg)
			defer func() { _ = rdb.Close() }()
			dec := json.NewDecoder(&output)
			var warnings int
			var dbLogged, redisLogged bool
			for dec.More() {
				var record map[string]any
				require.NoError(t, dec.Decode(&record))
				require.Equal(t, string(tt.mode), record["process_mode"])
				if record["level"] == "WARN" {
					warnings++
					require.Contains(t, record["msg"], "budget")
				}
				if record["max_idle_conns"] != nil {
					dbLogged = true
					require.Equal(t, float64(tt.open), record["max_open_conns"])
					require.Equal(t, float64(2), record["max_idle_conns"])
					require.Equal(t, float64(30), record["conn_max_lifetime_minutes"])
					require.Equal(t, float64(5), record["conn_max_idle_time_minutes"])
				}
				if record["redis_pool_size"] != nil {
					redisLogged = true
					require.Equal(t, float64(16), record["redis_pool_size"])
					require.Equal(t, float64(0), record["redis_min_idle_conns"])
				}
			}
			require.True(t, dbLogged && redisLogged)
			require.Equal(t, tt.warn, warnings == 1)
			require.LessOrEqual(t, warnings, 1)
		})
	}
}

func TestDBStatsSamplerDeltasAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var output bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&output, nil))
		samples := []sql.DBStats{
			{MaxOpenConnections: 10, WaitCount: 4, WaitDuration: 1500 * time.Microsecond},
			{MaxOpenConnections: 10, WaitCount: 6, WaitDuration: 4200 * time.Microsecond,
				OpenConnections: 7, InUse: 6, Idle: 1, MaxIdleClosed: 2, MaxLifetimeClosed: 3},
			{MaxOpenConnections: 10, WaitCount: 6, WaitDuration: 4200 * time.Microsecond, InUse: 7},
			{MaxOpenConnections: 10, WaitCount: 6, WaitDuration: 4200 * time.Microsecond, InUse: 8},
		}
		reads := 0
		stop := startDBStatsSampler(func() sql.DBStats {
			s := samples[reads]
			reads++
			return s
		}, config.ProcessModeWorker, time.Second, logger)
		defer stop()
		// Let the ticker run on the test clock. Read shared state only after
		// stop has joined the sampler, including under the race detector.
		time.Sleep(3500 * time.Millisecond)
		stop()
		time.Sleep(2 * time.Second)
		require.Equal(t, 4, reads, "one initial snapshot and three timed samples")
		dec := json.NewDecoder(&output)
		var first, quiet, busy map[string]any
		require.NoError(t, dec.Decode(&first))
		require.Equal(t, "WARN", first["level"])
		require.Equal(t, "worker", first["process_mode"])
		for key, want := range map[string]float64{
			"max_open": 10, "open": 7, "in_use": 6, "idle": 1,
			"wait_count": 6, "wait_count_delta": 2, "wait_duration_ms": 4,
			"wait_duration_delta_ms": 2, "max_idle_closed": 2, "max_lifetime_closed": 3,
		} {
			require.Equal(t, want, first[key], key)
		}
		require.NoError(t, dec.Decode(&quiet))
		require.Equal(t, "INFO", quiet["level"])
		require.Equal(t, float64(0), quiet["wait_count_delta"])
		require.Equal(t, float64(0), quiet["wait_duration_delta_ms"])
		require.NoError(t, dec.Decode(&busy))
		require.Equal(t, "WARN", busy["level"], "80 percent in use")
		require.False(t, dec.More())
	})
}

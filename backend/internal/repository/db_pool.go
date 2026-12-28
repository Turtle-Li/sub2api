// Package repository contains persistence infrastructure helpers.
//
// DB pool lifetimes are clamped here because lib/pq starts watchCancel
// goroutines for context-aware queries. If a cloud proxy silently drops idle
// TCP without RST/FIN, those goroutines can block in Read until database/sql
// retires the connection. This is a short-term mitigation; the long-term
// follow-up is migrating PostgreSQL access to jackc/pgx/v5/stdlib.
package repository

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const (
	defaultConnMaxLifetime = 30 * time.Minute
	defaultConnMaxIdleTime = 5 * time.Minute
	maxConfiguredConnAge   = 24 * time.Hour
)

type dbPoolSettings struct {
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

func clampDBPoolSettings(cfg *config.Config) dbPoolSettings {
	return dbPoolSettings{
		MaxOpenConns:    cfg.Database.MaxOpenConns,
		MaxIdleConns:    cfg.Database.MaxIdleConns,
		ConnMaxLifetime: clampDBPoolDuration("database.conn_max_lifetime_minutes", cfg.Database.ConnMaxLifetimeMinutes, defaultConnMaxLifetime),
		ConnMaxIdleTime: clampDBPoolDuration("database.conn_max_idle_time_minutes", cfg.Database.ConnMaxIdleTimeMinutes, defaultConnMaxIdleTime),
	}
}

func clampDBPoolDuration(key string, minutes int, fallback time.Duration) time.Duration {
	if minutes <= 0 || minutes > int(maxConfiguredConnAge/time.Minute) {
		slog.Warn("database connection pool duration clamped",
			"key", key,
			"before", minutes,
			"after", int(fallback/time.Minute),
		)
		return fallback
	}

	return time.Duration(minutes) * time.Minute
}

func applyDBPoolSettings(db *sql.DB, cfg *config.Config) {
	settings := clampDBPoolSettings(cfg)
	db.SetMaxOpenConns(settings.MaxOpenConns)
	db.SetMaxIdleConns(settings.MaxIdleConns)
	db.SetConnMaxLifetime(settings.ConnMaxLifetime)
	db.SetConnMaxIdleTime(settings.ConnMaxIdleTime)

	mode := cfg.EffectiveProcessMode()
	slog.Info("database connection pool configured",
		"process_mode", mode,
		"max_open_conns", settings.MaxOpenConns,
		"max_idle_conns", settings.MaxIdleConns,
		"conn_max_lifetime_minutes", int(settings.ConnMaxLifetime/time.Minute),
		"conn_max_idle_time_minutes", int(settings.ConnMaxIdleTime/time.Minute),
	)
	budget := 64
	if mode == config.ProcessModeWorker {
		budget = 16
	}
	if settings.MaxOpenConns > budget {
		slog.Warn("database connection pool exceeds process budget",
			"process_mode", mode, "max_open_conns", settings.MaxOpenConns, "budget", budget)
	}
}

// StartDBStatsSampler observes the existing process pool without issuing SQL.
// The returned function cancels and joins the sampler before pool teardown.
func StartDBStatsSampler(db *sql.DB, mode config.ProcessMode) func() {
	return startDBStatsSampler(db.Stats, mode, time.Minute, slog.Default())
}

func startDBStatsSampler(stats func() sql.DBStats, mode config.ProcessMode, interval time.Duration, logger *slog.Logger) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	previous := stats()
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				current := stats()
				waitDelta := current.WaitCount - previous.WaitCount
				level := slog.LevelInfo
				if waitDelta > 0 || (current.MaxOpenConnections > 0 && current.InUse*5 >= current.MaxOpenConnections*4) {
					level = slog.LevelWarn
				}
				logger.Log(ctx, level, "database connection pool stats",
					"process_mode", mode, "max_open", current.MaxOpenConnections,
					"open", current.OpenConnections, "in_use", current.InUse, "idle", current.Idle,
					"wait_count", current.WaitCount, "wait_count_delta", waitDelta,
					"wait_duration_ms", current.WaitDuration.Milliseconds(),
					"wait_duration_delta_ms", (current.WaitDuration - previous.WaitDuration).Milliseconds(),
					"max_idle_closed", current.MaxIdleClosed, "max_lifetime_closed", current.MaxLifetimeClosed)
				previous = current
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

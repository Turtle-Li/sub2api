package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/echo"
	"github.com/Turtle-Li/sub2-ext/internal/hmacauth"
	"github.com/Turtle-Li/sub2-ext/internal/metrics"
	"github.com/Turtle-Li/sub2-ext/internal/migrations"
	"github.com/Turtle-Li/sub2-ext/internal/monitorv3"
	"github.com/Turtle-Li/sub2-ext/internal/outbox"
	"github.com/Turtle-Li/sub2-ext/internal/rewards"
	"github.com/Turtle-Li/sub2-ext/internal/shop"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("sub2-ext stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	poolCfg, err := pgxpool.ParseConfig(cfg.PGDSN)
	if err != nil {
		return errors.New("invalid PG DSN")
	}
	poolCfg.MaxConns = cfg.MaxConns
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return errors.New("cannot create PG pool")
	}
	defer pool.Close()
	startup, cancel := context.WithTimeout(ctx, 20*time.Second)
	err = migrations.Apply(startup, pool)
	cancel()
	if err != nil {
		slog.Error("extension database initialization failed", "error_type", fmt.Sprintf("%T", err))
		return errors.New("extension database initialization failed")
	}
	core, err := coreclient.New(cfg)
	if err != nil {
		return err
	}
	m := metrics.New()
	rewardsSvc, jobs := rewards.New(pool, core, cfg.MaintenancePaused, m, slog.Default())
	defer rewardsSvc.Close()
	m.Pending = jobs.PendingStats
	if len(args) > 0 {
		return runCLI(ctx, jobs, args)
	}
	monitorSync, err := monitorInterval("SUB2_EXT_MONITOR_SYNC_INTERVAL", 30*time.Second)
	if err != nil {
		return err
	}
	monitorProbe, err := monitorInterval("SUB2_EXT_MONITOR_PROBE_INTERVAL", 5*time.Minute)
	if err != nil {
		return err
	}
	monitorSnapshot, err := monitorInterval("SUB2_EXT_MONITOR_SNAPSHOT_INTERVAL", 30*time.Second)
	if err != nil {
		return err
	}
	lockCfg := poolCfg.Copy()
	lockCfg.MinConns, lockCfg.MinIdleConns, lockCfg.MaxConns = 0, 0, 3
	monitorLocks, err := pgxpool.NewWithConfig(ctx, lockCfg)
	if err != nil {
		return errors.New("cannot create monitor advisory-lock pool")
	}
	defer monitorLocks.Close()
	monitor := monitorv3.New(pool, monitorLocks, core, cfg.MaintenancePaused, m, slog.Default())
	ready, cancel := context.WithTimeout(ctx, 10*time.Second)
	err = rewardsSvc.Init(ready)
	cancel()
	if err != nil {
		slog.Error("extension reward catalog initialization failed", "error_type", fmt.Sprintf("%T", err))
		return errors.New("cannot initialize rewards snapshot")
	}
	nonces := hmacauth.PGNonceStore{Pool: pool}
	verify := hmacauth.Verifier{Credentials: cfg.ReadInbound, Nonces: nonces, Window: cfg.TimeWindow, TTL: cfg.NonceTTL, Rejected: m.Rejected}
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.RedirectTrailingSlash = false
	r.RedirectFixedPath = false
	r.Use(gin.Recovery())
	r.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/readyz", func(c *gin.Context) {
		probe, cancel := context.WithTimeout(c.Request.Context(), time.Second)
		defer cancel()
		if pool.Ping(probe) != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		if _, err := cfg.ReadInbound(); err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		if _, err := cfg.ReadOutbound(); err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		c.Status(http.StatusOK)
	})
	r.GET("/metrics", gin.WrapH(m))
	echo.Register(r, verify, core)
	rewardsSvc.Register(r, verify)
	monitor.Register(r, verify)
	jobs.RegisterAdmin(r, verify)
	var shopService *shop.ShopService
	if cfg.Shop.Enabled {
		shopLocks, err := pgxpool.NewWithConfig(ctx, lockCfg)
		if err != nil {
			return errors.New("cannot create shop advisory-lock pool")
		}
		defer shopLocks.Close()
		shopService, err = shop.New(pool, shopLocks, core, cfg.Shop, cfg.MaintenancePaused, m, slog.Default())
		if err != nil {
			return err
		}
		shopService.Register(r, verify)
	}
	listener, err := net.Listen("tcp", cfg.ListenAddress)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: r, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 64 << 10}
	work, stopWork := context.WithCancel(ctx)
	var workers sync.WaitGroup
	workers.Go(func() {
		nonces.RunCleanup(work, func(err error) { slog.Warn("nonce cleanup failed", "error_type", fmt.Sprintf("%T", err)) })
	})
	workers.Go(func() { jobs.Run(work, time.Second) })
	workers.Go(func() { rewardsSvc.Run(work) })
	workers.Go(func() { monitor.Run(work, monitorSync, monitorProbe, monitorSnapshot) })
	if shopService != nil {
		workers.Go(func() { shopService.Run(work) })
	}
	defer func() { stopWork(); workers.Wait() }()
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	slog.Info("sub2-ext listening", "address", listener.Addr().String())
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 22*time.Second)
	defer cancel()
	if err = srv.Shutdown(shutdown); err != nil {
		_ = srv.Close()
		return err
	}
	if err = <-served; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runCLI(ctx context.Context, jobs *outbox.Store, args []string) error {
	if len(args) != 4 || args[0] != "outbox" || args[3] != "--ledger-checked" {
		return errors.New("usage: sub2-ext outbox replay|compensate ID --ledger-checked")
	}
	id, err := strconv.ParseInt(args[2], 10, 64)
	if err != nil || id <= 0 {
		return errors.New("invalid outbox ID")
	}
	switch args[1] {
	case "replay":
		return jobs.Replay(ctx, id)
	case "compensate":
		return jobs.Compensate(ctx, id)
	default:
		return errors.New("unknown outbox action")
	}
}

func monitorInterval(env string, fallback time.Duration) (time.Duration, error) {
	raw, ok := os.LookupEnv(env)
	if !ok {
		return fallback, nil
	}
	interval, err := time.ParseDuration(raw)
	if err != nil || interval < time.Second {
		return 0, fmt.Errorf("%s must be a duration of at least one second", env)
	}
	return interval, nil
}

package main

//go:generate go run github.com/google/wire/cmd/wire

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/sysutil"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/Wei-Shaw/sub2api/internal/server/drain"
	"github.com/Wei-Shaw/sub2api/internal/server/graceful"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/setup"
	"github.com/Wei-Shaw/sub2api/internal/web"

	"github.com/gin-gonic/gin"
)

//go:embed VERSION
var embeddedVersion string

// Build-time variables (can be set by ldflags)
var (
	Version   = ""
	Commit    = "unknown"
	Date      = "unknown"
	BuildType = "source" // "source" for manual builds, "release" for CI builds (set by ldflags)
)

func init() {
	// 如果 Version 已通过 ldflags 注入（例如 -X main.Version=...），则不要覆盖。
	if strings.TrimSpace(Version) != "" {
		return
	}

	// 默认从 embedded VERSION 文件读取版本号（编译期打包进二进制）。
	Version = strings.TrimSpace(embeddedVersion)
	if Version == "" {
		Version = "0.0.0-dev"
	}
}

// initLogger configures the default slog handler based on gin.Mode().
// In non-release mode, Debug level logs are enabled.
func main() {
	if isFeishuNotifyInvocation(os.Args[0]) {
		os.Exit(runFeishuNotifyCLI(os.Args[1:], os.Stderr))
	}

	// Parse command line flags
	setupMode := flag.Bool("setup", false, "Run setup wizard in CLI mode")
	showVersion := flag.Bool("version", false, "Show version information")
	processModeFlag := flag.String("mode", "", "Process runtime mode: all (default), gateway, or worker")
	requireStandby := flag.Bool("require-openai-standby", false, "Require explicit restricted OpenAI configuration; never start setup or claim global background work")
	checkStandby := flag.Bool("check-openai-standby", false, "Validate the effective restricted configuration and report the build and account set, without starting services")
	gracefulCheck := flag.Bool(graceful.CheckFlag, false, "Internal probe for zero-downtime reload support")
	flag.Parse()

	if *gracefulCheck {
		fmt.Println(graceful.CheckResponse)
		return
	}

	logger.InitBootstrap()
	defer logger.Sync()

	modeFlagSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "mode" {
			modeFlagSet = true
		}
	})
	modeEnvVal, modeEnvSet := os.LookupEnv(config.ProcessModeEnv)

	if *showVersion && !*checkStandby && !*requireStandby {
		log.Printf("Sub2API %s (commit: %s, built: %s)\n", Version, Commit, Date)
		return
	}

	// Authoritative single-pass mode resolution BEFORE setup wizard, auto-setup,
	// standby guards, or bootstrap secret generation (H-1).
	mode, foundConfig, err := config.ResolveProcessModeEarly(config.ProcessModeOverride{
		FlagSet: modeFlagSet,
		FlagVal: *processModeFlag,
		EnvSet:  modeEnvSet,
		EnvVal:  modeEnvVal,
	})
	if err != nil {
		log.Fatalf("Invalid process mode: %v", err)
	}
	if err := config.ValidateProcessModeOptions(mode, nil, *setupMode, *requireStandby, *checkStandby); err != nil {
		log.Fatalf("Invalid process mode combination: %v", err)
	}

	if *checkStandby || *requireStandby {
		if *setupMode || *showVersion || flag.NArg() != 0 {
			log.Fatal("standby guard cannot run in setup/version mode or with positional arguments")
		}
		cfg, err := loadRequiredOpenAIStandby(mode)
		if err != nil {
			log.Fatal(err)
		}
		if err := config.ValidateProcessModeOptions(mode, cfg, *setupMode, *requireStandby, *checkStandby); err != nil {
			log.Fatalf("Invalid process mode combination: %v", err)
		}
		cfg.ProcessMode = string(mode)
		if *checkStandby {
			fmt.Printf("openai-standby-v1 %s %s\n", Commit, cfg.Gateway.OpenAIStandby.CanonicalIDs())
			return
		}
		rt := initServerRuntime()
		defer rt.Close()
		runConfiguredServer(cfg, rt)
		return
	}

	// CLI setup mode
	if *setupMode {
		if err := setup.RunCLI(); err != nil {
			log.Fatalf("Setup failed: %v", err)
		}
		return
	}

	// Worker mode never enters the interactive setup wizard or auto-setup flow.
	if mode == config.ProcessModeWorker {
		runMainServer(mode, nil)
		return
	}

	// Resident process-level blue-green supervisor on Unix platforms (Linux, macOS, FreeBSD).
	if shouldSuperviseForRuntime(mode, *setupMode, *checkStandby, *requireStandby) {
		exePath, err := sysutil.ExecutablePath()
		if err != nil {
			log.Printf("Warning: could not resolve executable path for supervisor (%v); falling back to single-process mode", err)
		} else {
			exitCode := graceful.RunSupervisor(graceful.SupervisorConfig{
				ExecutablePath:         exePath,
				Args:                   os.Args[1:],
				ResolveAddress:         config.GetServerAddress,
				ResolveHardStopTimeout: config.GetServerShutdownHardTimeout,
			})
			if exitCode != 0 {
				logger.Sync()
				os.Exit(exitCode)
			}
			return
		}
	}

	rt := initServerRuntime()
	defer rt.Close()

	// Check if setup is needed (skip when an explicit CONFIG_FILE or discovered config already exists).
	if !foundConfig && strings.TrimSpace(os.Getenv("CONFIG_FILE")) == "" && setup.NeedsSetup() {
		// Check if auto-setup is enabled (for Docker deployment)
		if setup.AutoSetupEnabled() {
			log.Println("Auto setup mode enabled...")
			if err := setup.AutoSetupFromEnv(); err != nil {
				log.Fatalf("Auto setup failed: %v", err)
			}
			// Continue to main server after auto-setup
		} else {
			log.Println("First run detected, starting setup wizard...")
			runSetupServer(rt)
			return
		}
	}
	runMainServer(mode, rt)
}

func shouldSuperviseForRuntime(mode config.ProcessMode, setupMode, checkStandby, requireStandby bool) bool {
	return graceful.ShouldSupervise() && mode == config.ProcessModeAll &&
		!setupMode && !checkStandby && !requireStandby &&
		strings.TrimSpace(os.Getenv("SUB2API_TRAFFIC_STATE_FILE")) == "" &&
		strings.TrimSpace(os.Getenv("SUB2API_BACKGROUND_STATE_FILE")) == ""
}

func initServerRuntime() *graceful.Runtime {
	rt, err := graceful.InitRuntime()
	if err != nil {
		log.Fatalf("Failed to initialize server runtime: %v", err)
	}
	return rt
}

func runSetupServer(rt *graceful.Runtime) {
	r := gin.New()
	r.Use(middleware.Recovery())
	r.Use(middleware.CORS(config.CORSConfig{}))
	r.Use(middleware.SecurityHeaders(config.CSPConfig{Enabled: true, Policy: config.DefaultCSPPolicy}, nil))

	// Register setup routes
	setup.RegisterRoutes(r)

	// Serve embedded frontend if available
	if web.HasEmbeddedFrontend() {
		r.Use(web.ServeEmbeddedFrontend())
	}

	addr := config.GetServerAddress()
	if ln := rt.Listener(); ln != nil {
		addr = ln.Addr().String()
	}
	log.Printf("Setup wizard available at http://%s", addr)
	log.Println("Complete the setup wizard to configure Sub2API")

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)

	server := &http.Server{
		Addr:              addr,
		Handler:           r,
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       120 * time.Second,
		Protocols:         protocols,
	}

	serveErrCh := startHTTPServer(server, rt.Listener())
	if err := rt.NotifyReady(); err != nil {
		log.Printf("Warning: failed to notify supervisor of setup server readiness: %v", err)
	}

	select {
	case err := <-serveErrCh:
		if err != nil {
			log.Fatalf("Failed to start setup server: %v", err)
		}
	case sig := <-waitShutdownChan(rt):
		shutdownServer(&Application{Server: server}, config.ServerConfig{
			ShutdownTimeoutSeconds:       5,
			GracefulReloadTimeoutSeconds: 30,
		}, sig, rt)
	}
}

func runMainServer(mode config.ProcessMode, rt *graceful.Runtime) {
	cfg, err := config.LoadForBootstrapWithMode(mode)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}
	if err := config.ValidateProcessModeOptions(mode, cfg, false, false, false); err != nil {
		log.Fatalf("Invalid process mode configuration: %v", err)
	}
	cfg.ProcessMode = string(mode)
	if mode == config.ProcessModeWorker {
		runWorkerServer(cfg)
		return
	}
	runConfiguredServer(cfg, rt)
}

func runWorkerServer(cfg *config.Config) {
	if err := logger.Init(logger.OptionsFromConfig(cfg.Log)); err != nil {
		log.Fatalf("Failed to initialize logger: %v", err)
	}

	buildInfo := handler.BuildInfo{
		Version:   Version,
		BuildType: BuildType,
	}

	app, err := initializeWorkerApplication(cfg, buildInfo)
	if err != nil {
		log.Fatalf("Failed to initialize worker application: %v", err)
	}

	defer app.Dispatch.Start(buildInfo.Version, "worker")()
	// Bind the loopback health listener synchronously BEFORE starting any shared
	// background workers so port conflicts fail fast before claiming leases (H-2).
	healthAddr := app.HealthServer.Addr
	ln, err := net.Listen("tcp", healthAddr)
	if err != nil {
		log.Printf("Failed to bind worker health server on %s: %v", healthAddr, err)
		stopCtx, stopCancel := context.WithTimeout(context.Background(), workerShutdownGraceTimeout)
		_ = app.Runtime.StopAll(stopCtx)
		stopCancel()
		os.Exit(1)
	}
	// Verify the actually bound socket IP is loopback so a non-loopback /etc/hosts
	// mapping for "localhost" cannot expose internal probes off-host (H-2).
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); !ok || tcpAddr.IP == nil || !tcpAddr.IP.IsLoopback() {
		bound := ln.Addr().String()
		_ = ln.Close()
		log.Printf("Refusing non-loopback worker health listener %s (resolved from %s)", bound, healthAddr)
		stopCtx, stopCancel := context.WithTimeout(context.Background(), workerShutdownGraceTimeout)
		_ = app.Runtime.StopAll(stopCtx)
		stopCancel()
		os.Exit(1)
	}

	healthBaseCtx, cancelHealthBase := context.WithCancel(context.Background())
	defer cancelHealthBase()
	app.HealthServer.BaseContext = func(net.Listener) context.Context {
		return healthBaseCtx
	}

	healthErrCh := make(chan error, 1)
	go func() {
		healthErrCh <- app.HealthServer.Serve(ln)
	}()

	if err := app.Runtime.StartAll(context.Background()); err != nil {
		log.Printf("Failed to start worker runtime: %v", err)
		if app.Health != nil {
			app.Health.SetAccepting(false)
		}
		cancelHealthBase()
		healthCtx, healthCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = app.HealthServer.Shutdown(healthCtx)
		healthCancel()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), workerShutdownGraceTimeout)
		_ = app.Runtime.StopAll(shutdownCtx)
		cancel()
		os.Exit(1)
	}

	if app.Health != nil {
		app.Health.SetStarted(true)
	}

	stopDBStats := repository.StartDBStatsSampler(app.DB, cfg.EffectiveProcessMode())
	log.Printf("Worker started (mode=%s, health=%s, jobs=%d)", cfg.EffectiveProcessMode(), ln.Addr().String(), len(app.Runtime.Snapshots()))

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	exitCode := 0
	select {
	case <-quit:
		log.Println("Shutting down worker...")
	case serveErr := <-healthErrCh:
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			log.Printf("Worker health server stopped unexpectedly: %v", serveErr)
			exitCode = 1
		}
	}

	runtimegate.SetProcessActive(false)
	if app.Health != nil {
		app.Health.SetAccepting(false)
	}
	cancelHealthBase()

	healthCtx, healthCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := app.HealthServer.Shutdown(healthCtx); err != nil {
		log.Printf("Worker health server forced to shutdown: %v", err)
		_ = app.HealthServer.Close()
		exitCode = 1
	}
	healthCancel()

	stopDBStats()
	stopCtx, stopCancel := context.WithTimeout(context.Background(), workerShutdownGraceTimeout)
	defer stopCancel()
	if failures := app.Runtime.StopAll(stopCtx); len(failures) > 0 {
		for _, f := range failures {
			log.Printf("[WorkerCleanup] FAILED: %s", f.Error())
		}
		log.Printf("Worker exited with %d cleanup failure(s)", len(failures))
		exitCode = 1
	}

	if exitCode != 0 {
		os.Exit(exitCode)
	}
	log.Println("Worker exited cleanly")
}

func runConfiguredServer(cfg *config.Config, rt *graceful.Runtime) {
	if cfg.Gateway.OpenAIStandby.Enabled {
		// This secondary serves synchronous requests only; even durable background
		// recovery remains with the primary, independent of its blue/green state.
		runtimegate.SetProcessActive(false)
	}
	if err := logger.Init(logger.OptionsFromConfig(cfg.Log)); err != nil {
		log.Fatalf("Failed to initialize logger: %v", err)
	}
	if cfg.RunMode == config.RunModeSimple {
		log.Println("⚠️  WARNING: Running in SIMPLE mode - billing and quota checks are DISABLED")
	}

	buildInfo := handler.BuildInfo{
		Version:   Version,
		BuildType: BuildType,
	}

	app, err := initializeApplication(cfg, buildInfo)
	if err != nil {
		log.Fatalf("Failed to initialize application: %v", err)
	}
	defer app.Dispatch.Start(buildInfo.Version, string(cfg.EffectiveProcessMode()))()
	cleaned := false
	defer func() {
		if !cleaned {
			_ = app.Cleanup(false)
		}
	}()
	if app.PluginManager != nil {
		if err := app.PluginManager.Start(context.Background()); err != nil {
			log.Printf("Plugin manager started in degraded state: %v", err)
		}
	}
	if app.PromptAudit != nil {
		if err := app.PromptAudit.Start(context.Background()); err != nil {
			// Startup continues so unrelated APIs stay up. Fail-closed (unavailable)
			// applies only when a persisted blocking policy was observed; without
			// blocking intent, Prompt Audit stays ModeOff so the gateway remains
			// usable and administrators can still disable the feature (#4560).
			log.Printf("Prompt Audit started in degraded state: %v", err)
		}
	}

	listenAddr := app.Server.Addr
	if ln := rt.Listener(); ln != nil {
		listenAddr = ln.Addr().String()
	}

	serveErrCh := startHTTPServer(app.Server, rt.Listener())
	stopDBStats := repository.StartDBStatsSampler(app.DB, cfg.EffectiveProcessMode())
	if err := rt.NotifyReady(); err != nil {
		log.Printf("Warning: failed to notify supervisor of readiness: %v", err)
	}
	log.Printf("Server started on %s (pid=%d, boot_id=%s, mode=%s)", listenAddr, os.Getpid(), sysutil.BootID(), cfg.EffectiveProcessMode())

	var sig graceful.ShutdownSignal
	var serveErr error
	select {
	case serveErr = <-serveErrCh:
		closed := make(chan struct{})
		close(closed)
		sig = graceful.ShutdownSignal{
			Mode:         graceful.ModeServiceStop,
			PreemptCh:    closed,
			ForceAbortCh: closed,
		}
	case sig = <-waitShutdownChan(rt):
	}
	log.Printf("Shutting down server (pid=%d, mode=%d)...", os.Getpid(), sig.Mode)
	runtimegate.SetProcessActive(false)
	ingressDrained, exitCode := shutdownServer(app, cfg.Server, sig, rt)
	if serveErr != nil {
		log.Printf("Server stopped unexpectedly: %v", serveErr)
		exitCode = 1
	}
	stopDBStats()
	cleaned = true
	if err := app.Cleanup(ingressDrained); err != nil {
		log.Printf("Server cleanup failed: %v", err)
		exitCode = 1
	}

	if exitCode != 0 {
		os.Exit(exitCode)
	}
	log.Println("Server exited")
}

func startHTTPServer(server *http.Server, inherited net.Listener) <-chan error {
	errCh := make(chan error, 1)
	go func() {
		var err error
		if inherited != nil {
			err = server.Serve(inherited)
		} else {
			err = server.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		close(errCh)
	}()
	return errCh
}

func waitShutdownChan(rt *graceful.Runtime) <-chan graceful.ShutdownSignal {
	ch := make(chan graceful.ShutdownSignal, 1)
	go func() {
		ch <- rt.WaitShutdown()
	}()
	return ch
}

// shutdownServer gracefully drains in-flight HTTP and gateway WebSocket sessions.
//
//   - ModeBlueGreenDrain (new green worker is already READY on the shared socket):
//     stops background queue/cron consumers immediately, closes this worker's
//     listener FD so all new connections route to the green worker, and waits up to
//     GracefulReloadTimeoutSeconds (default 600s) for active HTTP/SSE/WebSocket
//     sessions to complete. If a full service stop (PreemptCh) arrives mid-drain,
//     tightens the remaining deadline to ShutdownTimeoutSeconds.
//   - ModeServiceStop (SIGTERM/SIGINT):
//     optionally serves for ShutdownDrainSeconds with /health=503 (for external
//     load balancers), closes the listener, and waits up to ShutdownTimeoutSeconds.
func shutdownServer(app *Application, cfg config.ServerConfig, sig graceful.ShutdownSignal, rt *graceful.Runtime) (bool, int) {
	drain.Begin()
	if app.Lifecycle != nil && app.Lifecycle.StopBackground != nil {
		go app.Lifecycle.StopBackground()
	}
	stopTimeout := time.Duration(cfg.ShutdownTimeoutSeconds) * time.Second
	if stopTimeout <= 0 {
		stopTimeout = 5 * time.Second
	}
	var httpErr, wsErr, fallbackErr error
	var settleCtx context.Context
	var settleCancel context.CancelFunc
	if sig.Mode == graceful.ModeBlueGreenDrain {
		// Keep TrafficAdmission accepting during the 250ms socket handoff grace window
		// so just-accepted requests on the retiring worker complete without spurious 503s.
		rt.PrepareBlueGreenDrain(app.Server, sig)
		if app.Health != nil {
			app.Health.SetAccepting(false)
		}
		drainCtx, drainCancel := reloadDrainContext(cfg, sig, stopTimeout)
		defer drainCancel()
		naturalWSCtx, naturalWSCancel := reloadNaturalWSContext(cfg, sig)
		defer naturalWSCancel()

		httpDone := make(chan error, 1)
		go func() { httpDone <- app.Server.Shutdown(drainCtx) }()

		// Wait naturally for WebSocket sessions until they finish, reloadTimeout expires,
		// or a full service stop (PreemptCh) / force abort arrives.
		open := drain.WaitWebSocketSessions(naturalWSCtx)

		// Choose the settlement budget for active billing WS closure:
		// - Under PreemptCh, drainCtx already carries the fresh stopTimeout window.
		// - If reloadTimeout expired naturally without ForceAbortCh and sessions remain,
		//   grant one bounded stopTimeout window so tracked billing WS can abort and settle.
		wsDrainCtx := drainCtx
		var wsDrainCancel context.CancelFunc
		if open > 0 && drainCtx.Err() != nil && !isSignalClosed(sig.ForceAbortCh) {
			wsDrainCtx, wsDrainCancel = abortableTimeoutContext(stopTimeout, sig.ForceAbortCh)
			defer wsDrainCancel()
		}
		wsErr = app.OpenAIHandler.DrainWebSockets(wsDrainCtx)
		if remaining := drain.WaitWebSocketSessions(wsDrainCtx); remaining > 0 {
			wsErr = errors.Join(wsErr, fmt.Errorf("reload timeout with %d WebSocket sessions still open: %w", remaining, wsDrainCtx.Err()))
		}
		httpErr = <-httpDone
		settleCtx = wsDrainCtx
	} else {
		drainDelay := time.Duration(cfg.ShutdownDrainSeconds) * time.Second
		if drainDelay > 0 && !isSignalClosed(sig.ForceAbortCh) {
			// Keep TrafficAdmission open while /health and /internal/readyz return 503
			// so external load balancers drain traffic without rejecting in-flight arrivals.
			log.Printf("Draining: /health reports 503, serving for %s before closing listener", drainDelay)
			timer := time.NewTimer(drainDelay)
			select {
			case <-timer.C:
			case <-sig.ForceAbortCh:
				timer.Stop()
			}
		}
		if app.Health != nil {
			app.Health.SetAccepting(false)
		}

		settleCtx, settleCancel = context.WithTimeout(context.Background(), stopTimeout)
		defer settleCancel()
		// Phase 0a: a service stop must close upgraded sessions concurrently with HTTP.
		httpDone := make(chan error, 1)
		go func() { httpDone <- app.Server.Shutdown(settleCtx) }()
		wsErr = app.OpenAIHandler.DrainWebSockets(settleCtx)
		httpErr = <-httpDone
	}
	// Phase 0b: only a quiescent ingress makes a zero sync-fallback count final.
	if httpErr == nil && wsErr == nil {
		fallbackErr = app.OpenAIHandler.WaitSyncUsageFallbacks(settleCtx)
	}
	return evaluateIngressDrainOutcome(httpErr, wsErr, fallbackErr, app.OpenAIHandler.DrainErrors())
}

func isSignalClosed(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func abortableTimeoutContext(timeout time.Duration, forceAbortCh <-chan struct{}) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	if forceAbortCh != nil {
		go func() {
			select {
			case <-ctx.Done():
			case <-forceAbortCh:
				cancel()
			}
		}()
	}
	return ctx, cancel
}

func reloadNaturalWSContext(cfg config.ServerConfig, sig graceful.ShutdownSignal) (context.Context, context.CancelFunc) {
	reloadTimeout := time.Duration(cfg.GracefulReloadTimeoutSeconds) * time.Second
	if reloadTimeout <= 0 {
		reloadTimeout = 600 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), reloadTimeout)
	go func() {
		select {
		case <-ctx.Done():
		case <-sig.PreemptCh:
			cancel()
		case <-sig.ForceAbortCh:
			cancel()
		}
	}()
	return ctx, cancel
}

func reloadDrainContext(cfg config.ServerConfig, sig graceful.ShutdownSignal, stopTimeout time.Duration) (context.Context, context.CancelFunc) {
	reloadTimeout := time.Duration(cfg.GracefulReloadTimeoutSeconds) * time.Second
	if reloadTimeout <= 0 {
		reloadTimeout = 600 * time.Second
	}
	// The original deadline remains in force even when preemption arrives near expiry.
	ctx, cancel := context.WithTimeout(context.Background(), reloadTimeout)
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-sig.ForceAbortCh:
			cancel()
		case <-sig.PreemptCh:
			timer := time.NewTimer(stopTimeout)
			defer timer.Stop()
			select {
			case <-ctx.Done():
			case <-timer.C:
				cancel()
			case <-sig.ForceAbortCh:
				cancel()
			}
		}
	}()
	return ctx, cancel
}

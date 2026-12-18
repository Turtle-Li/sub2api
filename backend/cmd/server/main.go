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
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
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

	logger.InitBootstrap()
	defer logger.Sync()

	// Parse command line flags
	setupMode := flag.Bool("setup", false, "Run setup wizard in CLI mode")
	showVersion := flag.Bool("version", false, "Show version information")
	processModeFlag := flag.String("mode", "", "Process runtime mode: all (default), gateway, or worker")
	requireStandby := flag.Bool("require-openai-standby", false, "Require explicit restricted OpenAI configuration; never start setup or claim global background work")
	checkStandby := flag.Bool("check-openai-standby", false, "Validate the effective restricted configuration and report the build and account set, without starting services")
	flag.Parse()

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
		runConfiguredServer(cfg)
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
		runMainServer(mode)
		return
	}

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
			runSetupServer()
			return
		}
	}

	// Normal server mode (all or gateway)
	runMainServer(mode)
}

func runSetupServer() {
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

	// Get server address from config.yaml or environment variables (SERVER_HOST, SERVER_PORT)
	// This allows users to run setup on a different address if needed
	addr := config.GetServerAddress()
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

	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("Failed to start setup server: %v", err)
	}
}

func runMainServer(mode config.ProcessMode) {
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
	runConfiguredServer(cfg)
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

func runConfiguredServer(cfg *config.Config) {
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

	// 启动服务器
	go func() {
		if err := app.Server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("Failed to start server: %v", err)
		}
	}()

	log.Printf("Server started on %s (mode=%s)", app.Server.Addr, cfg.EffectiveProcessMode())

	// 等待中断信号
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down server...")
	runtimegate.SetProcessActive(false)
	if app.Health != nil {
		app.Health.SetAccepting(false)
	}

	// Phase 0a: drain BOTH ordinary HTTP requests and all 3 billing/business gateway WebSocket
	// endpoints (ResponsesWebSocket, OpenAILive, GrokRealtime) before stopping settlement consumers/infra (H-1 / H-2 / H-3 / H-4).
	// Phase 0b: once both HTTP and WS producers have completely exited, wait for any final inline
	// synchronous usage-settlement fallbacks to reach zero (mutex-guarded counter, panic-free under concurrent transitions).
	// Note: admin/ops_ws_handler.go is a read-only QPS monitoring stream with no usage settlement.
	ingressCtx, ingressCancel := context.WithTimeout(context.Background(), 5*time.Second)
	httpDone := make(chan error, 1)
	wsDone := make(chan error, 1)
	go func() {
		httpDone <- app.Server.Shutdown(ingressCtx)
	}()
	go func() {
		if app.OpenAIHandler != nil {
			wsDone <- app.OpenAIHandler.DrainWebSockets(ingressCtx)
			return
		}
		wsDone <- nil
	}()
	httpErr := <-httpDone
	wsErr := <-wsDone
	var fallbackErr error
	if httpErr == nil && wsErr == nil && app.OpenAIHandler != nil {
		fallbackErr = app.OpenAIHandler.WaitSyncUsageFallbacks(ingressCtx)
	}
	ingressCancel()

	var wsFinalizeErr error
	if app.OpenAIHandler != nil {
		wsFinalizeErr = app.OpenAIHandler.DrainErrors()
	}
	ingressDrained, exitCode := evaluateIngressDrainOutcome(httpErr, wsErr, fallbackErr, wsFinalizeErr)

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

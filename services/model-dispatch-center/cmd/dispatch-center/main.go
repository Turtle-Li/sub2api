package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/config"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/feishu"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/kernel"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/llm"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/mediaprice"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/pricewatch"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

// A disconnected approval channel affects readiness only. Catalog polling
// and publication recovery keep running, and liveness remains available.
func approvalHealth(approvals *feishu.ApprovalChannel, ready func(context.Context) bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status := approvals.Status()
		w.Header().Set("Content-Type", "application/json")
		if ready != nil && (!ready(r.Context()) || status.State != "webhook" && status.State != "connected") {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"approval_channel": status})
	}
}

func main() {
	file := flag.String("env", "", "optional mode-0600 env file")
	health := flag.Bool("healthcheck", false, "check health endpoint")
	flag.Parse()
	if *health {
		r, e := (&http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}).Get("http://" + os.Getenv("HTTP_LISTEN_ADDR") + "/healthz")
		if e != nil || r.StatusCode != 200 {
			os.Exit(1)
		}
		r.Body.Close()
		return
	}
	syscall.Umask(0077)
	c, e := config.Load(*file)
	if e != nil {
		log.Fatal(e)
	}
	if e = run(c); e != nil {
		log.Fatal(e)
	}
}

func run(c config.Config) error {
	db, e := store.Open(c.SQLite)
	if e != nil {
		return e
	}
	defer db.Close()
	mc := mainclient.New(c.Main, c.Key, c.Secret, c.Expected, c.TTL, db)
	public := mainclient.HTTP(c.Proxy)
	c.Analyzer.HTTP = mainclient.HTTP("")
	fs := &feishu.Service{HTTP: mainclient.HTTP(""), URL: c.Webhook, Secret: c.Signing, Token: c.Token, AppID: c.FeishuAppID, AppSecret: c.FeishuAppSecret, ReceiveID: c.FeishuReceiveID, APIBase: c.FeishuBase, LongConn: c.FeishuLongConn, Allowed: c.Allowed}
	window := time.Duration(c.VideoDelistConfirmHours) * time.Hour
	sources := map[string]plugin.Source{"video.cc": &videocc.Plugin{HTTP: public, Main: mc, AI: c.Analyzer, Rules: c.Rules, Names: c.Names, ArchiveRetentionDays: c.VideoArchiveRetentionDays, DelistNoticeDays: &c.VideoDelistNoticeDays, DelistConfirmWindow: window}}
	if c.Ref != "" {
		sources["llm"] = &llm.Plugin{Main: mc, HTTP: public, Ref: c.Ref, Vendors: c.Vendors}
	}
	c.PriceWatch.SuppressCoveredPriceAlerts = c.MediaPriceDispatchEnabled
	pw := pricewatch.New(public, db, fs, c.PriceWatch)
	if c.PriceWatch.KieProxy != "" {
		pw.KieHTTP = mainclient.HTTP(c.PriceWatch.KieProxy)
	}
	if c.MediaPriceDispatchEnabled {
		sources["media.price"] = &mediaprice.Plugin{Watcher: pw, DefaultMarkup: c.Rules.DefaultMarkup}
	}
	k := &kernel.Kernel{RequireRecovery: true, DailyAuditEnabled: c.DailyAuditEnabled, DailyAuditHour: c.DailyAuditHour, DB: db, Main: mc, Sources: sources, Notify: fs, Mode: c.Mode, Samples: c.Samples, DelistConfirmWindow: window}
	var workers sync.WaitGroup
	k.Workers = &workers
	fs.Decide = k.Decide
	fs.LoadSnapshot = db.Snapshot
	fs.LoadBatch = db.Batch
	approvals := feishu.NewApprovalChannel(c.FeishuLongConn)
	mux := http.NewServeMux()
	mux.Handle("POST /webhooks/feishu/card", fs)
	mux.HandleFunc("GET /healthz", approvalHealth(approvals, nil))
	mux.HandleFunc("GET /readyz", approvalHealth(approvals, func(ctx context.Context) bool {
		return k.Ready() && db.PingContext(ctx) == nil
	}))
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"approval_channel": approvals.Status(), "storage": db.Metrics(r.Context()), "site_instance_id": mc.Site(), "leader_writable": k.Ready(), "execution_mode": c.Mode, "l1_available": k.Ready() && mc.L1() && c.Mode == "l1" && db.Automatic("video.cc", time.Now()), "llm_enabled": c.Ref != ""})
	})
	mux.HandleFunc("GET /api/video-availability", func(w http.ResponseWriter, r *http.Request) {
		var snapshot string
		if err := db.QueryRowContext(r.Context(), `SELECT value FROM meta WHERE key='availability:video.cc'`).Scan(&snapshot); err != nil || !json.Valid([]byte(snapshot)) {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(snapshot))
	})
	mux.HandleFunc("GET /api/proposals", func(w http.ResponseWriter, r *http.Request) {
		list, e := db.List()
		if e != nil {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(list)
	})
	server := &http.Server{Addr: c.Listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 100 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 << 10}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var wg sync.WaitGroup
	wg.Go(func() {
		if mc.Sync(ctx) != nil {
			log.Print("standby: waiting for identity, write enablement and lease")
		}
		mc.Run(ctx)
	})
	wg.Go(func() { k.Run(ctx, c.Poll) })
	if c.PriceWatch.Enabled {
		wg.Go(func() { pw.Run(ctx) })
	}
	if c.FeishuLongConn {
		wg.Go(func() { approvals.Supervise(ctx, fs.RunLongConn) })
	}
	ch := make(chan error, 1)
	go func() { ch <- server.ListenAndServe() }()
	select {
	case e = <-ch:
		stop()
	case <-ctx.Done():
		e = server.Shutdown(context.Background())
	}
	wg.Wait()
	workers.Wait()
	if errors.Is(e, http.ErrServerClosed) {
		return nil
	}
	return e
}

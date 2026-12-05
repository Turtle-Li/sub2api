package main

import (
	"context"
	"flag"
	"io"
	"log"
	"path/filepath"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const feishuNotifyBinaryName = "sub2api-feishu-notify"

func isFeishuNotifyInvocation(argv0 string) bool {
	return filepath.Base(argv0) == feishuNotifyBinaryName
}

// runFeishuNotifyCLI executes the synthetic Feishu payment notification check
// when /app/sub2api is invoked via the /app/sub2api-feishu-notify symlink.
// Keeping this as a multicall entrypoint avoids shipping a duplicate ~86 MiB
// Go binary in every production image while preserving exact CLI behavior.
func runFeishuNotifyCLI(args []string, errOut io.Writer) int {
	fs := flag.NewFlagSet(feishuNotifyBinaryName, flag.ContinueOnError)
	if errOut != nil {
		fs.SetOutput(errOut)
	}
	testNotification := fs.Bool("test-notification", false, "enqueue and wait for one synthetic Feishu payment notification")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if !*testNotification || fs.NArg() != 0 {
		fs.Usage()
		return 2
	}

	cfg, err := config.LoadForBootstrap()
	if err != nil {
		log.Print("unable to load notification configuration")
		return 1
	}
	if !cfg.FeishuPaymentAlerts.Enabled {
		log.Print("Feishu payment notifications are disabled")
		return 1
	}
	client, err := repository.ProvideEnt(cfg)
	if err != nil {
		log.Print("unable to initialize notification store")
		return 1
	}
	defer func() { _ = client.Close() }()
	db, err := repository.ProvideSQLDB(client)
	if err != nil {
		log.Print("unable to initialize notification store")
		return 1
	}

	incidentService := service.NewFeishuPaymentIncidentService(
		repository.NewFeishuPaymentIncidentStore(db),
		service.NewFeishuPaymentIncidentSender(),
		cfg,
		nil,
		db,
	)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := incidentService.SendTestNotification(ctx); err != nil {
		// The service deliberately returns a generic provider error so this CLI
		// cannot print a webhook URL, response body, or Vault-agent detail.
		log.Print("Feishu payment test notification was not acknowledged")
		return 1
	}
	log.Print("Feishu payment test notification acknowledged")
	return 0
}

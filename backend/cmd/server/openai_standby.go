package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

func loadRequiredOpenAIStandby(mode config.ProcessMode) (*config.Config, error) {
	if !filepath.IsAbs(os.Getenv("CONFIG_FILE")) {
		return nil, errors.New("standby requires an explicit absolute CONFIG_FILE")
	}
	cfg, err := config.LoadForBootstrapWithMode(mode)
	if err != nil || cfg == nil {
		// Full config parser diagnostics can include operational values.
		return nil, errors.New("invalid standby configuration")
	}
	if !cfg.Gateway.OpenAIStandby.Enabled || len(cfg.Gateway.OpenAIStandby.AccountIDs) == 0 || cfg.RunMode != config.RunModeStandard {
		return nil, errors.New("refusing unrestricted startup: standard billing and a nonempty OpenAI standby allowance are required")
	}
	return cfg, nil
}

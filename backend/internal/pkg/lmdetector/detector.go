package lmdetector

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
)

//go:embed data
var bundledData embed.FS

var (
	load       = sync.OnceValues(loadBundledDetector)
	loadModels = sync.OnceValue(loadBundledModelIDs)
)

func Load() (*lmfpd.Detector, error) {
	return load()
}

// HasModel reports whether id exists in the bundled LM Detector reference bank.
func HasModel(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return false
	}
	_, ok := loadModels()[id]
	return ok
}

func loadBundledModelIDs() map[string]struct{} {
	raw, err := bundledData.ReadFile("data/unified_bank.json")
	if err != nil {
		return nil
	}
	var bank struct {
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &bank); err != nil {
		return nil
	}
	models := make(map[string]struct{}, len(bank.Models))
	for _, m := range bank.Models {
		if id := strings.ToLower(strings.TrimSpace(m.ID)); id != "" {
			models[id] = struct{}{}
		}
	}
	return models
}

func loadBundledDetector() (*lmfpd.Detector, error) {
	assets, err := fs.Sub(bundledData, "data")
	if err != nil {
		return nil, fmt.Errorf("open LM Detector assets: %w", err)
	}
	stagingDir, err := os.MkdirTemp("", "sub2api-lm-detector-")
	if err != nil {
		return nil, fmt.Errorf("prepare LM Detector local data: %w", err)
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()
	if err := os.CopyFS(stagingDir, assets); err != nil {
		return nil, fmt.Errorf("stage LM Detector local data: %w", err)
	}
	return lmfpd.Load(context.Background(), lmfpd.LoadOptions{Sources: []string{stagingDir}})
}

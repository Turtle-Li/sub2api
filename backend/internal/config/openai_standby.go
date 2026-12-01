package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Node-local restriction on normal OpenAI scheduling, not a replacement for group authorization.
type OpenAIStandbyConfig struct {
	Enabled    bool    `mapstructure:"enabled"`
	AccountIDs []int64 `mapstructure:"account_ids"`
}

// CanonicalIDs is the non-secret receipt used by the deployment-owned policy.
func (p OpenAIStandbyConfig) CanonicalIDs() string {
	ids := slices.Clone(p.AccountIDs)
	slices.Sort(ids)
	fields := make([]string, len(ids))
	for i, id := range ids {
		fields[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(fields, ",")
}

func (p OpenAIStandbyConfig) validate(runMode string) error {
	if !p.Enabled && len(p.AccountIDs) == 0 {
		return nil
	}
	if !p.Enabled || len(p.AccountIDs) == 0 || runMode != RunModeStandard {
		return fmt.Errorf("gateway.openai_standby requires enabled, a nonempty account_ids list and standard mode")
	}
	seen := make(map[int64]bool, len(p.AccountIDs))
	for _, id := range p.AccountIDs {
		if id <= 0 || seen[id] {
			return fmt.Errorf("gateway.openai_standby.account_ids must contain distinct positive IDs")
		}
		seen[id] = true
	}
	return nil
}

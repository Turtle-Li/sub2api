package config

import (
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
)

type ShopConfig struct {
	Enabled                 bool              `json:"enabled"`
	EncryptionKeyFile       string            `json:"encryption_key_file"`
	SyncIntervalSec         int               `json:"sync_interval_sec"`
	NotificationIntervalSec int               `json:"notification_interval_sec"`
	ActionIntervalSec       int               `json:"action_interval_sec"`
	Daypass                 ShopDaypassConfig `json:"daypass"`
	Actions                 ShopActionsConfig `json:"actions"`
}
type ShopDaypassConfig struct {
	Enabled        bool   `json:"enabled"`
	ProductID      int64  `json:"product_id"`
	VaultSocket    string `json:"vault_socket"`
	BearerFile     string `json:"bearer_file"`
	MaxConcurrency int    `json:"max_concurrency"`
	WeeklyEnabled  bool   `json:"weekly_enabled"`
}
type ShopActionsConfig struct {
	Enabled      bool                     `json:"enabled"`
	Integrations []shopaction.Integration `json:"integrations"`
	VaultSocket  string                   `json:"vault_socket"`
	SecretFiles  map[string]string        `json:"secret_files"`
}

func shopDefaults() ShopConfig {
	return ShopConfig{SyncIntervalSec: 10, NotificationIntervalSec: 20, ActionIntervalSec: 20}
}

var ShopCredentialAlias = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

// ReadShopSecret accepts only bounded regular files. Credentials have no inline or default source.
func ReadShopSecret(path string, limit int64, mode0600 bool) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("shop secret path must be absolute")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || (mode0600 && info.Mode().Perm() != 0600) {
		return "", errors.New("shop secret file unavailable or has invalid permissions")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("shop secret file unavailable")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	defer clear(b)
	if err != nil || int64(len(b)) > limit || len(b) == 0 {
		return "", errors.New("invalid shop secret file")
	}
	return strings.TrimSpace(string(b)), nil
}
func (c ShopConfig) EncryptionKey() ([]byte, error) {
	value, err := ReadShopSecret(c.EncryptionKeyFile, 128, false)
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(value)
	if err != nil || len(key) != 32 {
		clear(key)
		return nil, errors.New("shop encryption key must contain 64 hex characters")
	}
	return key, nil
}
func (c ShopConfig) validate() error {
	if !c.Enabled {
		return nil
	}
	key, err := c.EncryptionKey()
	clear(key)
	if err != nil {
		return err
	}
	for _, i := range []int{c.SyncIntervalSec, c.NotificationIntervalSec, c.ActionIntervalSec} {
		if i < 1 || i > 3600 {
			return errors.New("shop intervals must be in [1, 3600] seconds")
		}
	}
	d := c.Daypass
	if d.Enabled && (d.ProductID <= 0 || (d.BearerFile == "" && d.VaultSocket == "")) {
		return errors.New("enabled shop Daypass requires product_id and a credential source")
	}
	if d.MaxConcurrency != 0 && d.MaxConcurrency != 2 && d.MaxConcurrency != 3 {
		return errors.New("shop Daypass max_concurrency must be 2 or 3")
	}
	for _, path := range []string{d.VaultSocket, d.BearerFile, c.Actions.VaultSocket} {
		if path != "" && !filepath.IsAbs(path) {
			return errors.New("shop credential paths must be absolute")
		}
	}
	for alias, path := range c.Actions.SecretFiles {
		if !ShopCredentialAlias.MatchString(alias) || !filepath.IsAbs(path) {
			return errors.New("invalid shop action secret file mapping")
		}
		if _, err := ReadShopSecret(path, 512, true); err != nil {
			return err
		}
	}
	byID := map[string]map[int]bool{}
	for _, i := range c.Actions.Integrations {
		if err := shopaction.ValidateIntegration(i); err != nil {
			return errors.New("invalid shop integration")
		}
		if byID[i.ID] == nil {
			byID[i.ID] = map[int]bool{}
		}
		if byID[i.ID][i.Version] {
			return errors.New("duplicate shop integration version")
		}
		byID[i.ID][i.Version] = true
		if c.Actions.Enabled && i.Enabled && i.Adapter == shopaction.HTTP && c.Actions.SecretFiles[i.CredentialAlias] == "" && c.Actions.VaultSocket == "" {
			return errors.New("enabled shop webhook requires a credential source")
		}
	}
	return nil
}

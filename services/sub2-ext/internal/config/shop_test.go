package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	"github.com/stretchr/testify/require"
)

func TestShopConfigKeyAndOptionalSources(t *testing.T) {
	c := Defaults().Shop
	require.NoError(t, c.validate())
	require.Equal(t, 10, c.SyncIntervalSec)
	require.Equal(t, 20, c.NotificationIntervalSec)
	require.Equal(t, 20, c.ActionIntervalSec)
	c.Enabled = true
	require.Error(t, c.validate())
	p := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(p, []byte(strings.Repeat("a0", 32)+"\n"), 0600))
	c.EncryptionKeyFile = p
	require.NoError(t, c.validate())
	c.Daypass = ShopDaypassConfig{Enabled: true, ProductID: 1}
	require.Error(t, c.validate())
	c.Daypass.VaultSocket = "/fixture/vault.sock"
	require.NoError(t, c.validate())
	c.Actions = ShopActionsConfig{Enabled: true, Integrations: []shopaction.Integration{{ID: "hook", Version: 1, Enabled: true, Adapter: shopaction.HTTP, Endpoint: "https://hooks.fixture.test/deliver", CredentialAlias: "hook"}}}
	require.Error(t, c.validate())
	c.Actions.SecretFiles = map[string]string{"hook": p}
	require.NoError(t, c.validate())
	require.NoError(t, os.Chmod(p, 0644))
	require.Error(t, c.validate())
}

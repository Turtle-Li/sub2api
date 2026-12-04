package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var bridgeKey = strings.Repeat("b", 32)
var webhookKey = strings.Repeat("w", 32)
var outboundKey = strings.Repeat("o", 32)

func valid() Config {
	c := Defaults()
	c.PGDSN = "postgres://local:test@localhost/ext?sslmode=disable"
	c.CoreBaseURL = "http://localhost:18079"
	c.Outbound = Keys{Secret: outboundKey}
	c.Inbound = map[string]Credential{BridgeService: {Keys: Keys{Secret: bridgeKey}, Scopes: []string{"echo:proxy"}}, WebhookService: {Keys: Keys{Secret: webhookKey}, Scopes: []string{"events:deliver"}}}
	return c
}

func TestValidateReadOnlyAndLimits(t *testing.T) {
	c := valid()
	require.Equal(t, "127.0.0.1:8090", c.ListenAddress)
	require.EqualValues(t, 10, c.MaxConns)
	require.Equal(t, time.Minute, c.TimeWindow)
	require.Equal(t, 2*time.Minute, c.NonceTTL)
	require.NoError(t, c.Validate())
	require.Equal(t, valid(), c)
	for name, apply := range map[string]func(*Config){
		"listen": func(c *Config) { c.ListenAddress = "bad" }, "dsn": func(c *Config) { c.PGDSN = "bad" }, "origin": func(c *Config) { c.CoreBaseURL = "http://user@host/path" }, "connections": func(c *Config) { c.MaxConns = 0 }, "window": func(c *Config) { c.TimeWindow = 61 * time.Second }, "ttl": func(c *Config) { c.NonceTTL = time.Second }, "bad_outbound": func(c *Config) { c.Outbound.Secret = "x" }, "both_outbound": func(c *Config) { c.OutboundFile = "/anything" }, "both_inbound": func(c *Config) { c.InboundFile = "/anything" }, "bad_service": func(c *Config) { c.Inbound["sub2-ext"] = c.Inbound[BridgeService] }, "same_directions": func(c *Config) { c.Outbound.PreviousSecret = webhookKey }, "same_inbound": func(c *Config) { c.Inbound[WebhookService] = c.Inbound[BridgeService] }, "bad_scope": func(c *Config) {
			c.Inbound[BridgeService] = Credential{Keys: Keys{Secret: bridgeKey}, Scopes: []string{"*"}}
		}, "bad_previous": func(c *Config) { c.Outbound.PreviousSecret = "short" }, "no_services": func(c *Config) { c.Inbound = nil },
	} {
		t.Run(name, func(t *testing.T) { cfg := valid(); apply(&cfg); require.Error(t, cfg.Validate()) })
	}
}

func TestFilesRotationFailsClosed(t *testing.T) {
	c := valid()
	c.Outbound = Keys{}
	c.Inbound = nil
	c.OutboundFile = filepath.Join(t.TempDir(), "out.json")
	c.InboundFile = filepath.Join(t.TempDir(), "in.json")
	write := func(path, value string) {
		t.Helper()
		replacement := path + ".new"
		require.NoError(t, os.WriteFile(replacement, []byte(value), 0600))
		require.NoError(t, os.Rename(replacement, path))
	}
	write(c.OutboundFile, `{"secret":"`+outboundKey+`"}`)
	write(c.InboundFile, `{"core-bridge":{"secret":"`+bridgeKey+`","scopes":["echo:proxy"]}}`)
	require.NoError(t, c.Validate())
	next := strings.Repeat("n", 32)
	write(c.OutboundFile, `{"secret":"`+next+`","previous_secret":"`+outboundKey+`"}`)
	k, err := c.ReadOutbound()
	require.NoError(t, err)
	require.Equal(t, Keys{next, outboundKey}, k)
	write(c.InboundFile, `{"core-bridge":{"secret":"`+next+`","previous_secret":"`+bridgeKey+`","scopes":["echo:proxy"]}}`)
	in, err := c.ReadInbound()
	require.NoError(t, err)
	require.Equal(t, Keys{next, bridgeKey}, in[BridgeService].Keys)
	for _, text := range []string{`{"secret":"` + next + `","extra":true}`, `{"secret":"` + next + `"}{}`, `{"secret":"` + next + `"}` + strings.Repeat(" ", 64<<10), `null`} {
		write(c.OutboundFile, text)
		_, err := c.ReadOutbound()
		require.Error(t, err)
	}
	write(c.InboundFile, `{"core-bridge":{"secret":"`+bridgeKey+`","extra":1,"scopes":["echo:proxy"]}}`)
	_, err = c.ReadInbound()
	require.Error(t, err)
	require.NoError(t, os.Remove(c.OutboundFile))
	_, err = c.ReadOutbound()
	require.Error(t, err)
}

func TestFromEnv(t *testing.T) {
	t.Setenv("SUB2_EXT_LISTEN_ADDRESS", "127.0.0.1:9000")
	t.Setenv("SUB2_EXT_PG_DSN", valid().PGDSN)
	t.Setenv("SUB2_EXT_CORE_BASE_URL", valid().CoreBaseURL)
	t.Setenv("SUB2_EXT_PG_MAX_CONNS", "4")
	t.Setenv("SUB2_EXT_TIME_WINDOW_SEC", "45")
	t.Setenv("SUB2_EXT_NONCE_TTL_SEC", "95")
	t.Setenv("SUB2_EXT_OUTBOUND_SECRET", outboundKey)
	t.Setenv("SUB2_EXT_INBOUND_JSON", `{"core-bridge":{"secret":"`+bridgeKey+`","scopes":["echo:proxy"]}}`)
	c, err := FromEnv()
	require.NoError(t, err)
	require.EqualValues(t, 4, c.MaxConns)
	require.Equal(t, 45*time.Second, c.TimeWindow)
	t.Setenv("SUB2_EXT_PG_MAX_CONNS", "nope")
	_, err = FromEnv()
	require.Error(t, err)
	t.Setenv("SUB2_EXT_PG_MAX_CONNS", "4")
	t.Setenv("SUB2_EXT_INBOUND_JSON", "null")
	_, err = FromEnv()
	require.Error(t, err)
}

func TestPerServiceFilesKeepKeysSeparate(t *testing.T) {
	c := valid()
	dir := t.TempDir()
	c.Inbound = nil
	c.InboundBridgeFile = filepath.Join(dir, "bridge.json")
	c.InboundWebhookFile = filepath.Join(dir, "webhook.json")
	put := func(path, key, previous, scope string) {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(`{"secret":"`+key+`","previous_secret":"`+previous+`","scopes":["`+scope+`"]}`), 0600))
	}
	put(c.InboundBridgeFile, bridgeKey, "", "echo:proxy")
	put(c.InboundWebhookFile, webhookKey, "", "events:deliver")
	require.NoError(t, c.Validate())
	put(c.InboundBridgeFile, strings.Repeat("n", 32), bridgeKey, "echo:proxy")
	snapshot, err := c.ReadInbound()
	require.NoError(t, err)
	require.Equal(t, bridgeKey, snapshot[BridgeService].PreviousSecret)
	require.Equal(t, webhookKey, snapshot[WebhookService].Secret)
	put(c.InboundWebhookFile, webhookKey, bridgeKey, "events:deliver")
	_, err = c.ReadInbound()
	require.Error(t, err)
	put(c.InboundWebhookFile, webhookKey, "", "events:deliver")
	c.InboundFile = "/unused"
	require.Error(t, c.Validate())
	c.InboundFile = ""
	c.Inbound = valid().Inbound
	require.Error(t, c.Validate())
}

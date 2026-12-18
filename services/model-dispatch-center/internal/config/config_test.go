package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfig(t *testing.T) {
	for k, v := range map[string]string{"MAIN_SITE_BASE_URL": "https://site.example", "DISPATCH_API_KEY": "adm_sc_" + strings.Repeat("x", 20), "DISPATCH_HMAC_SECRET": strings.Repeat("x", 32), "FEISHU_SIGNING_SECRET": strings.Repeat("y", 32), "FEISHU_APP_VERIFICATION_TOKEN": "faketoken", "FEISHU_WEBHOOK_URL": "https://notify.example/hook", "FEISHU_APPROVER_ALLOWLIST": "ou_test", "AI_ANALYZER_BASE_URL": "https://site.example/v1", "AI_ANALYZER_USER_API_KEY": "sk-" + strings.Repeat("x", 20), "AI_ANALYZER_MODEL": "m", "EXECUTION_MODE": "", "HTTP_LISTEN_ADDR": "127.0.0.1:9876", "SQLITE_PATH": filepath.Join(t.TempDir(), "db"), "LEASE_TTL_SECONDS": ""} {
		t.Setenv(k, v)
	}
	f := filepath.Join(t.TempDir(), "settings")
	if e := os.WriteFile(f, []byte("VIDEO_STEP_LAMBDA=0.7"), 0600); e != nil {
		t.Fatal(e)
	}
	c, e := Load(f)
	if e != nil || c.Mode != "l2" || c.TTL != 30*time.Second || c.Rules.Lambda != "0.7" {
		t.Fatal(e)
	}
	if e = os.Chmod(f, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = Load(f); e == nil {
		t.Fatal("public env")
	}
	for k, v := range map[string]string{"AI_ANALYZER_BASE_URL": "https://other.example/v1", "AI_ANALYZER_USER_API_KEY": "adm_sc_fake_value", "HTTP_LISTEN_ADDR": ":9000", "EXECUTION_MODE": "auto", "MAIN_SITE_BASE_URL": "http://site.example"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, e := Load(""); e == nil {
				t.Fatal(k)
			}
		})
	}
}

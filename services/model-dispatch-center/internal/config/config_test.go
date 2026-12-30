package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfig(t *testing.T) {
	t.Setenv("VIDEO_DAILY_AUDIT_ENABLED", "")
	t.Setenv("VIDEO_DAILY_AUDIT_HOUR", "")
	t.Setenv("VIDEO_ARCHIVE_RETENTION_DAYS", "")
	t.Setenv("DISPATCH_VIDEO_DELIST_CONFIRM_HOURS", "")
	t.Setenv("DISPATCH_VIDEO_DELIST_NOTICE_DAYS", "")
	for k, v := range map[string]string{"MAIN_SITE_BASE_URL": "https://site.example", "DISPATCH_API_KEY": "adm_sc_" + strings.Repeat("x", 20), "DISPATCH_HMAC_SECRET": strings.Repeat("x", 32), "FEISHU_SIGNING_SECRET": strings.Repeat("y", 32), "FEISHU_APP_VERIFICATION_TOKEN": "faketoken", "FEISHU_WEBHOOK_URL": "https://notify.example/hook", "FEISHU_APPROVER_ALLOWLIST": "ou_test", "AI_ANALYZER_BASE_URL": "https://site.example/v1", "AI_ANALYZER_USER_API_KEY": "sk-" + strings.Repeat("x", 20), "AI_ANALYZER_MODEL": "m", "EXECUTION_MODE": "", "HTTP_LISTEN_ADDR": "127.0.0.1:9876", "SQLITE_PATH": filepath.Join(t.TempDir(), "db"), "LEASE_TTL_SECONDS": ""} {
		t.Setenv(k, v)
	}
	f := filepath.Join(t.TempDir(), "settings")
	if e := os.WriteFile(f, []byte("VIDEO_STEP_LAMBDA=0.7"), 0600); e != nil {
		t.Fatal(e)
	}
	c, e := Load(f)
	if e != nil || c.Mode != "l2" || c.TTL != 180*time.Second || c.TTL/3 != time.Minute || c.Rules.Lambda != "0.7" || c.VideoDelistConfirmHours != 6 || c.VideoDelistNoticeDays != 14 || c.VideoArchiveRetentionDays != 7 {
		t.Fatal(e)
	}
	if !c.DailyAuditEnabled || c.DailyAuditHour != 9 {
		t.Fatal("daily audit default")
	}
	t.Run("daily audit", func(t *testing.T) {
		t.Setenv("VIDEO_DAILY_AUDIT_ENABLED", "false")
		for _, v := range []string{"0", "23", "24", "-1", "noon"} {
			t.Setenv("VIDEO_DAILY_AUDIT_HOUR", v)
			got, err := Load(f)
			if (err == nil) != (v == "0" || v == "23") || got.DailyAuditEnabled {
				t.Fatal(v, err)
			}
		}
		t.Setenv("VIDEO_DAILY_AUDIT_HOUR", "9")
		t.Setenv("VIDEO_DAILY_AUDIT_ENABLED", "invalid")
		if _, err := Load(f); err == nil {
			t.Fatal("bad audit switch")
		}
	})
	t.Run("lease bounds", func(t *testing.T) {
		for _, ttl := range []string{"30", "180", "600", "601", "5"} {
			t.Setenv("LEASE_TTL_SECONDS", ttl)
			if _, err := Load(f); (err != nil) != (ttl == "601" || ttl == "5") {
				t.Fatal(ttl, err)
			}
		}
	})
	t.Run("video lifecycle", func(t *testing.T) {
		for _, n := range []string{"7", "90"} {
			t.Setenv("VIDEO_ARCHIVE_RETENTION_DAYS", n)
			if _, err := Load(f); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("DISPATCH_VIDEO_DELIST_CONFIRM_HOURS", "1")
		t.Setenv("DISPATCH_VIDEO_DELIST_NOTICE_DAYS", "0")
		c, err := Load(f)
		if err != nil || c.VideoDelistConfirmHours != 1 || c.VideoDelistNoticeDays != 0 {
			t.Fatal("explicit zero", err)
		}
		for key, bad := range map[string][]string{"VIDEO_ARCHIVE_RETENTION_DAYS": {"-1", "0", "1", "6", "91", "bad"}, "DISPATCH_VIDEO_DELIST_CONFIRM_HOURS": {"0", "-1", "1.5", "999999999"}, "DISPATCH_VIDEO_DELIST_NOTICE_DAYS": {"-1", "91", "bad"}} {
			for _, v := range bad {
				t.Run(key+v, func(t *testing.T) {
					t.Setenv(key, v)
					if _, err := Load(f); err == nil {
						t.Fatal("accepted invalid value")
					}
				})
			}
		}
	})
	t.Run("domestic new-api analyzer endpoint", func(t *testing.T) {
		// Unrelated external host must still be rejected without allowlist.
		t.Setenv("AI_ANALYZER_BASE_URL", "https://ds.turtleligpt.com/v1")
		if _, err := Load(f); err == nil {
			t.Fatal("cross-origin analyzer")
		}
		// Same root domain sibling (api.turtleligpt.com <-> ds.turtleligpt.com) is allowed.
		t.Setenv("MAIN_SITE_BASE_URL", "https://api.turtleligpt.com")
		t.Setenv("AI_ANALYZER_MODEL", "deepseek-v4.1-flash")
		c, err := Load(f)
		if err != nil || c.Analyzer.Base != "https://ds.turtleligpt.com/v1" || c.Analyzer.Model != "deepseek-v4.1-flash" {
			t.Fatal("same-root domestic https analyzer should be allowed", err)
		}
		// Explicit host allowlist permits a dedicated HTTPS /v1 analyzer host.
		t.Setenv("MAIN_SITE_BASE_URL", "https://site.example")
		t.Setenv("AI_ANALYZER_ALLOWED_HOSTS", "ds.turtleligpt.com")
		c, err = Load(f)
		if err != nil || c.Analyzer.Base != "https://ds.turtleligpt.com/v1" {
			t.Fatal("explicitly allowlisted analyzer host should be allowed", err)
		}
	})
	t.Run("gpt-6.3-astra advisor and 30pct floor rules", func(t *testing.T) {
		t.Setenv("AI_ANALYZER_MODEL", "gpt-6.3-astra")
		t.Setenv("AI_ANALYZER_REASONING_EFFORT", "medium")
		t.Setenv("AI_PRICING_ADVISOR_ENABLED", "true")
		t.Setenv("VIDEO_FLOOR_MARKUP", "0.30")
		t.Setenv("VIDEO_DEFAULT_MARKUP", "0.80")
		t.Setenv("VIDEO_REQUEST_BASE_MARKUP", "0.60")
		t.Setenv("VIDEO_MAX_DURATION_MARKUP", "1.50")
		c, err := Load(f)
		if err != nil || c.Analyzer.ReasoningEffort != "medium" || !c.Analyzer.PricingAdvisorEnabled || c.Rules.Floor() != "0.30" || c.Rules.RequestBase() != "0.60" {
			t.Fatalf("expected valid astra/floor config, got err=%v cfg=%+v", err, c)
		}
		t.Setenv("VIDEO_FLOOR_MARKUP", "0.20")
		if _, err := Load(f); err == nil {
			t.Fatal("VIDEO_FLOOR_MARKUP below 0.30 must fail closed")
		}
		t.Setenv("VIDEO_FLOOR_MARKUP", "0.30")
		t.Setenv("AI_ANALYZER_REASONING_EFFORT", "invalid")
		if _, err := Load(f); err == nil {
			t.Fatal("invalid reasoning effort must fail closed")
		}
	})
	t.Run("feishu native app direct mode", func(t *testing.T) {
		t.Setenv("FEISHU_WEBHOOK_URL", "")
		t.Setenv("FEISHU_APP_ID", "cli_test12345")
		t.Setenv("FEISHU_APP_SECRET", strings.Repeat("a", 24))
		t.Setenv("FEISHU_RECEIVE_ID", "")
		c, err := Load(f)
		if err != nil || c.FeishuAppID != "cli_test12345" || c.FeishuReceiveID != "ou_test" {
			t.Fatalf("native app mode should default receive_id to first approver: err=%v recv=%s", err, c.FeishuReceiveID)
		}
		t.Setenv("FEISHU_RECEIVE_ID", "oc_group123")
		c, err = Load(f)
		if err != nil || c.FeishuReceiveID != "oc_group123" {
			t.Fatalf("native app group chat_id failed: err=%v recv=%s", err, c.FeishuReceiveID)
		}
	})
	t.Run("feishu long connection mode without http callback token", func(t *testing.T) {
		t.Setenv("FEISHU_WEBHOOK_URL", "")
		t.Setenv("FEISHU_APP_VERIFICATION_TOKEN", "")
		t.Setenv("FEISHU_SIGNING_SECRET", "")
		t.Setenv("FEISHU_APP_ID", "cli_test12345")
		t.Setenv("FEISHU_APP_SECRET", strings.Repeat("a", 24))
		t.Setenv("FEISHU_APPROVER_ALLOWLIST", "ou_owner1")
		t.Setenv("FEISHU_LONG_CONN", "true")
		c, err := Load(f)
		if err != nil || !c.FeishuLongConn || c.FeishuReceiveID != "ou_owner1" {
			t.Fatalf("long conn mode should load without http callback secrets: err=%v cfg=%+v", err, c)
		}
	})
	t.Run("feishu notify-only webhook mode", func(t *testing.T) {
		t.Setenv("FEISHU_APP_VERIFICATION_TOKEN", "")
		t.Setenv("FEISHU_SIGNING_SECRET", "")
		t.Setenv("FEISHU_APPROVER_ALLOWLIST", "")
		c, err := Load(f)
		if err != nil || c.Token != "" || c.Signing != "" || len(c.Allowed) != 0 {
			t.Fatalf("notify-only mode should load cleanly: err=%v", err)
		}
		// Partial callback settings must still fail closed.
		t.Setenv("FEISHU_APP_VERIFICATION_TOKEN", "faketoken")
		if _, err := Load(f); err == nil {
			t.Fatal("partial callback settings must fail closed")
		}
	})
	t.Run("media dispatch follows price watch unless explicit", func(t *testing.T) {
		for _, tc := range []struct {
			watch, override string
			want            bool
		}{{"", "", true}, {"false", "", false}, {"false", "true", true}, {"true", "false", false}} {
			t.Setenv("PRICE_WATCH_ENABLED", tc.watch)
			t.Setenv("MEDIA_PRICE_DISPATCH_ENABLED", tc.override)
			if got, e := Load(f); e != nil || got.MediaPriceDispatchEnabled != tc.want {
				t.Fatal(tc, e, got.MediaPriceDispatchEnabled)
			}
		}
		t.Setenv("MEDIA_PRICE_DISPATCH_ENABLED", "bad")
		if _, e := Load(f); e == nil {
			t.Fatal("invalid media dispatch flag")
		}
	})
	t.Run("price watch overrides and bounds", func(t *testing.T) {
		t.Setenv("PRICE_WATCH_ENABLED", "false")
		t.Setenv("GOODPUT_WATCH_ENABLED", "false")
		t.Setenv("KIE_WATCH_ENABLED", "false")
		t.Setenv("KIE_HTTP_PROXY", "http://127.0.0.1:18921")
		t.Setenv("GOODPUT_WATCH_INTERVAL", "15m")
		t.Setenv("KIE_WATCH_INTERVAL", "45m")
		t.Setenv("GOODPUT_WATCH_MODELS", "minimax/h3,wan/wan2.7-image")
		c, err := Load(f)
		if !c.PriceWatch.GoodPutDisabled {
			t.Fatal("GoodPut still enabled")
		}
		if err != nil || c.PriceWatch.Enabled || !c.PriceWatch.KieDisabled || c.PriceWatch.KieProxy != "http://127.0.0.1:18921" || c.PriceWatch.GoodPutInterval != 15*time.Minute || c.PriceWatch.KieInterval != 45*time.Minute || len(c.PriceWatch.GoodPutModels) != 2 {
			t.Fatalf("unexpected pricewatch config: err=%v cfg=%+v", err, c.PriceWatch)
		}
		t.Setenv("KIE_HTTP_PROXY", "socks5://127.0.0.1:18921")
		if _, err := Load(f); err == nil {
			t.Fatal("non-http KIE_HTTP_PROXY should fail")
		}
		t.Setenv("KIE_HTTP_PROXY", "http://127.0.0.1:18921/path")
		if _, err := Load(f); err == nil {
			t.Fatal("KIE_HTTP_PROXY with path should fail")
		}
		t.Setenv("KIE_HTTP_PROXY", "http://127.0.0.1:18921")
		t.Setenv("KIE_WATCH_ENABLED", "notabool")
		if _, err := Load(f); err == nil {
			t.Fatal("invalid KIE_WATCH_ENABLED should fail")
		}
		t.Setenv("KIE_WATCH_ENABLED", "true")
		t.Setenv("GOODPUT_WATCH_INTERVAL", "10s")
		if _, err := Load(f); err == nil {
			t.Fatal("too-short goodput watch interval should fail")
		}
	})
	if e = os.Chmod(f, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = Load(f); e == nil {
		t.Fatal("public env")
	}
	for k, v := range map[string]string{"AI_ANALYZER_BASE_URL": "http://ds.turtleligpt.com/v1", "AI_ANALYZER_USER_API_KEY": "adm_sc_fake_value", "HTTP_LISTEN_ADDR": ":9000", "EXECUTION_MODE": "auto", "MAIN_SITE_BASE_URL": "http://site.example"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, e := Load(""); e == nil {
				t.Fatal(k)
			}
		})
	}
}

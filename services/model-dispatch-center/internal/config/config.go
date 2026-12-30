package config

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/pricewatch"
)

type Config struct {
	Main, Key, Secret, Expected  string
	Mode, Proxy                  string
	Token, Signing, Webhook      string
	FeishuAppID, FeishuAppSecret string
	FeishuReceiveID, FeishuBase  string
	FeishuLongConn               bool
	SQLite, Listen, Ref, Samples string
	Allowed                      map[string]bool
	TTL, Poll                    time.Duration
	DailyAuditEnabled            bool
	DailyAuditHour               int
	VideoDelistConfirmHours      int
	VideoArchiveRetentionDays    int
	VideoDelistNoticeDays        int
	Analyzer                     videocc.Analyzer
	Vendors                      map[string]string
	Rules                        videocc.Rules
	Names                        *regexp.Regexp
	PriceWatch                   pricewatch.Config
	MediaPriceDispatchEnabled    bool
}

func file(path string) (map[string]string, error) {
	m := map[string]string{}
	if path == "" {
		return m, nil
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, errors.New("env must be regular mode 0600")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		_, dup := m[k]
		if !ok || dup || !regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`).MatchString(k) {
			return nil, errors.New("invalid or duplicate env entry")
		}
		if len(v) > 1 && v[0] == '\'' && v[len(v)-1] == '\'' {
			v = v[1 : len(v)-1]
		}
		m[k] = v
	}
	return m, sc.Err()
}

func endpoint(s string) (*url.URL, bool) {
	u, e := url.Parse(s)
	return u, e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" && u.RawQuery == "" && !u.ForceQuery && u.RawPath == ""
}

func Load(path string) (c Config, err error) {
	m, e := file(path)
	if e != nil {
		return c, e
	}
	get := func(k string) string {
		v, ok := os.LookupEnv(k)
		if !ok {
			v = m[k]
		}
		delete(m, k)
		return strings.TrimSpace(v)
	}
	c.Main = strings.TrimRight(get("MAIN_SITE_BASE_URL"), "/")
	c.Key = get("DISPATCH_API_KEY")
	c.Secret = get("DISPATCH_HMAC_SECRET")
	c.Expected = get("EXPECTED_SITE_INSTANCE_ID")
	c.Mode = get("EXECUTION_MODE")
	if c.Mode == "" {
		c.Mode = "l2"
	}
	c.Proxy = get("OUTBOUND_HTTP_PROXY")
	c.Analyzer = videocc.Analyzer{
		Base:                  strings.TrimRight(get("AI_ANALYZER_BASE_URL"), "/"),
		Key:                   get("AI_ANALYZER_USER_API_KEY"),
		Model:                 get("AI_ANALYZER_MODEL"),
		ReasoningEffort:       "medium",
		PricingAdvisorEnabled: true,
	}
	if v := strings.ToLower(get("AI_ANALYZER_REASONING_EFFORT")); v != "" {
		switch v {
		case "none", "low", "medium", "high", "xhigh":
			c.Analyzer.ReasoningEffort = v
		default:
			return c, errors.New("invalid AI_ANALYZER_REASONING_EFFORT")
		}
	}
	if v := get("AI_PRICING_ADVISOR_ENABLED"); v != "" {
		b, perr := strconv.ParseBool(v)
		if perr != nil {
			return c, errors.New("invalid AI_PRICING_ADVISOR_ENABLED")
		}
		c.Analyzer.PricingAdvisorEnabled = b
	}
	c.Token = get("FEISHU_APP_VERIFICATION_TOKEN")
	c.Signing = get("FEISHU_SIGNING_SECRET")
	c.Webhook = get("FEISHU_WEBHOOK_URL")
	c.FeishuAppID = get("FEISHU_APP_ID")
	c.FeishuAppSecret = get("FEISHU_APP_SECRET")
	c.FeishuReceiveID = get("FEISHU_RECEIVE_ID")
	c.FeishuBase = strings.TrimRight(get("FEISHU_API_BASE"), "/")
	if v := get("FEISHU_LONG_CONN"); v != "" {
		b, perr := strconv.ParseBool(v)
		if perr != nil {
			return c, errors.New("invalid FEISHU_LONG_CONN")
		}
		c.FeishuLongConn = b
	}
	c.SQLite = get("SQLITE_PATH")
	c.Listen = get("HTTP_LISTEN_ADDR")
	c.Ref = get("LLM_ACCOUNT_REF")
	c.Samples = get("SHADOW_SAMPLES_PATH")
	c.Allowed = map[string]bool{}
	allowRaw := get("FEISHU_APPROVER_ALLOWLIST")
	firstApprover := ""
	httpCallbackAny := c.Token != "" || c.Signing != ""
	if allowRaw != "" || httpCallbackAny || c.FeishuLongConn {
		for _, s := range strings.Split(allowRaw, ",") {
			s = strings.TrimSpace(s)
			if !regexp.MustCompile(`^ou_[A-Za-z0-9_-]+$`).MatchString(s) {
				return c, errors.New("invalid approver")
			}
			if firstApprover == "" {
				firstApprover = s
			}
			c.Allowed[s] = true
		}
	}
	u, ok := endpoint(c.Main)
	if !ok || u.Path != "" || !strings.HasPrefix(c.Key, "adm_sc_") || len(c.Key) < 16 || len(c.Secret) < 32 || c.Mode != "l2" && c.Mode != "l1" {
		return c, errors.New("invalid dispatch settings")
	}
	aiAllowedHosts := map[string]bool{}
	if v := get("AI_ANALYZER_ALLOWED_HOSTS"); v != "" {
		for _, h := range strings.Split(v, ",") {
			h = strings.ToLower(strings.TrimSpace(h))
			if h == "" || strings.ContainsAny(h, "/:@? ") {
				return c, errors.New("invalid AI_ANALYZER_ALLOWED_HOSTS")
			}
			aiAllowedHosts[h] = true
		}
	}
	ai, ok := endpoint(c.Analyzer.Base)
	originPort := func(u *url.URL) string {
		if u.Port() == "" {
			return "443"
		}
		return u.Port()
	}
	sameRootDomain := func(a, b string) bool {
		a, b = strings.ToLower(a), strings.ToLower(b)
		if net.ParseIP(a) != nil || net.ParseIP(b) != nil {
			return false
		}
		pa, pb := strings.Split(a, "."), strings.Split(b, ".")
		if len(pa) < 2 || len(pb) < 2 {
			return false
		}
		return pa[len(pa)-1] == pb[len(pb)-1] && pa[len(pa)-2] == pb[len(pb)-2]
	}
	aiHostAllowed := ok && ((strings.EqualFold(ai.Hostname(), u.Hostname()) && originPort(ai) == originPort(u)) ||
		(sameRootDomain(ai.Hostname(), u.Hostname()) && originPort(ai) == "443" && originPort(u) == "443") ||
		(aiAllowedHosts[strings.ToLower(ai.Hostname())] && originPort(ai) == "443"))
	if !ok || !aiHostAllowed || ai.EscapedPath() != "/v1" || !strings.HasPrefix(c.Analyzer.Key, "sk-") || len(c.Analyzer.Key) < 16 || c.Analyzer.Model == "" {
		return c, errors.New("analyzer requires a quota-limited user sk- key at an HTTPS /v1 endpoint")
	}
	nativeApp := c.FeishuLongConn || c.FeishuAppID != "" || c.FeishuAppSecret != "" || c.FeishuReceiveID != ""
	if nativeApp {
		if c.FeishuReceiveID == "" {
			c.FeishuReceiveID = firstApprover
		}
		if !regexp.MustCompile(`^cli_[A-Za-z0-9_-]+$`).MatchString(c.FeishuAppID) || len(c.FeishuAppSecret) < 16 || !regexp.MustCompile(`^(?:ou|oc)_[A-Za-z0-9_-]+$`).MatchString(c.FeishuReceiveID) {
			return c, errors.New("invalid Feishu app settings")
		}
		if c.FeishuBase != "" {
			if fb, ok := endpoint(c.FeishuBase); !ok || fb.Path != "" {
				return c, errors.New("invalid Feishu API base")
			}
		}
	} else if _, ok = endpoint(c.Webhook); !ok {
		return c, errors.New("invalid Feishu webhook")
	}
	if httpCallbackAny && (len(c.Token) < 8 || len(c.Signing) < 16 || c.Signing == c.Secret || len(c.Allowed) == 0) {
		return c, errors.New("invalid Feishu callback settings")
	}
	if !httpCallbackAny && !c.FeishuLongConn && allowRaw != "" {
		return c, errors.New("invalid Feishu callback settings")
	}
	if c.Proxy != "" {
		p, e := url.Parse(c.Proxy)
		if e != nil || p.Hostname() == "" || p.Scheme != "http" && p.Scheme != "https" || p.RawQuery != "" || p.Fragment != "" || p.Path != "" {
			return c, errors.New("invalid public proxy")
		}
	}
	host, port, e := net.SplitHostPort(c.Listen)
	n, pe := strconv.Atoi(port)
	if e != nil || pe != nil || n < 1 || n > 65535 || !net.ParseIP(host).IsLoopback() || !filepath.IsAbs(c.SQLite) || c.Samples != "" && !filepath.IsAbs(c.Samples) {
		return c, errors.New("require loopback listener and absolute paths")
	}
	c.TTL = 180 * time.Second
	if v := get("LEASE_TTL_SECONDS"); v != "" {
		n, e = strconv.Atoi(v)
		if e != nil || n < 6 || n > 600 {
			return c, errors.New("bad lease TTL")
		}
		c.TTL = time.Duration(n) * time.Second
	}
	c.DailyAuditEnabled, c.DailyAuditHour = true, 9
	if v := get("VIDEO_DAILY_AUDIT_ENABLED"); v != "" {
		c.DailyAuditEnabled, e = strconv.ParseBool(v)
		if e != nil {
			return c, errors.New("invalid VIDEO_DAILY_AUDIT_ENABLED")
		}
	}
	if v := get("VIDEO_DAILY_AUDIT_HOUR"); v != "" {
		c.DailyAuditHour, e = strconv.Atoi(v)
		if e != nil || c.DailyAuditHour < 0 || c.DailyAuditHour > 23 {
			return c, errors.New("VIDEO_DAILY_AUDIT_HOUR must be 0..23")
		}
	}
	c.VideoDelistConfirmHours, c.VideoDelistNoticeDays = 6, 14
	if v := get("DISPATCH_VIDEO_DELIST_CONFIRM_HOURS"); v != "" {
		c.VideoDelistConfirmHours, e = strconv.Atoi(v)
		if e != nil || c.VideoDelistConfirmHours < 1 || c.VideoDelistConfirmHours > int((1<<63-1)/time.Hour) {
			return c, errors.New("bad video delist confirmation hours")
		}
	}
	if v := get("DISPATCH_VIDEO_DELIST_NOTICE_DAYS"); v != "" {
		c.VideoDelistNoticeDays, e = strconv.Atoi(v)
		if e != nil || c.VideoDelistNoticeDays < 0 || c.VideoDelistNoticeDays > 90 {
			return c, errors.New("bad video delist notice days")
		}
	}
	c.VideoArchiveRetentionDays = 7
	if v := get("VIDEO_ARCHIVE_RETENTION_DAYS"); v != "" {
		c.VideoArchiveRetentionDays, e = strconv.Atoi(v)
		if e != nil || c.VideoArchiveRetentionDays < 7 || c.VideoArchiveRetentionDays > 90 {
			return c, errors.New("VIDEO_ARCHIVE_RETENTION_DAYS must be between 7 and 90")
		}
	}
	c.Poll = 10 * time.Minute
	if v := get("POLL_INTERVAL"); v != "" {
		c.Poll, e = time.ParseDuration(v)
		if e != nil || c.Poll < time.Second || c.Poll > 24*time.Hour {
			return c, errors.New("bad poll interval")
		}
	}
	if v := get("LLM_VENDOR_FEEDS"); v != "" {
		if plugin.Strict([]byte(v), &c.Vendors) != nil {
			return c, errors.New("invalid vendor feeds")
		}
		for owner, x := range c.Vendors {
			if _, ok = endpoint(x); !ok || owner == "" {
				return c, errors.New("invalid vendor URL")
			}
		}
	}
	c.Rules.Lambda = videocc.N(get("VIDEO_STEP_LAMBDA"))
	c.Rules.FloorMarkup = videocc.N(get("VIDEO_FLOOR_MARKUP"))
	c.Rules.DefaultMarkup = videocc.N(get("VIDEO_DEFAULT_MARKUP"))
	c.Rules.RequestBaseMarkup = videocc.N(get("VIDEO_REQUEST_BASE_MARKUP"))
	c.Rules.MaxDurationMarkup = videocc.N(get("VIDEO_MAX_DURATION_MARKUP"))
	c.Rules.OverpricePerSecMarkup = videocc.N(get("VIDEO_OVERPRICE_PER_SECOND_MARKUP"))
	c.Rules.OverpriceRequestMarkup = videocc.N(get("VIDEO_OVERPRICE_REQUEST_MARKUP"))
	if v := get("VIDEO_PRICE_BANDS"); v != "" && plugin.Strict([]byte(v), &c.Rules.Bands) != nil {
		return c, errors.New("invalid pricing rules")
	}
	if e = c.Rules.Validate(); e != nil {
		return c, e
	}
	if v := get("VIDEO_SKU_PATTERN"); v != "" {
		c.Names, e = regexp.Compile("^(?:" + v + ")$")
		if e != nil {
			return c, errors.New("invalid SKU regex")
		}
	}
	c.PriceWatch = pricewatch.Config{
		Enabled:           true,
		GoodPutCatalogURL: pricewatch.DefaultGoodPutCatalogURL,
		GoodPutInterval:   pricewatch.DefaultGoodPutInterval,
		GoodPutModels:     append([]string(nil), pricewatch.DefaultGoodPutModels...),
		KiePricingURL:     pricewatch.DefaultKiePricingURL,
		KieDetailBaseURL:  pricewatch.DefaultKieDetailBaseURL,
		KieInterval:       pricewatch.DefaultKieInterval,
	}
	if v := get("PRICE_WATCH_ENABLED"); v != "" {
		b, perr := strconv.ParseBool(v)
		if perr != nil {
			return c, errors.New("invalid PRICE_WATCH_ENABLED")
		}
		c.PriceWatch.Enabled = b
	}
	c.MediaPriceDispatchEnabled = c.PriceWatch.Enabled
	if v := get("MEDIA_PRICE_DISPATCH_ENABLED"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return c, errors.New("invalid MEDIA_PRICE_DISPATCH_ENABLED")
		}
		c.MediaPriceDispatchEnabled = b
	}
	if v := get("GOODPUT_WATCH_ENABLED"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return c, errors.New("invalid GOODPUT_WATCH_ENABLED")
		}
		c.PriceWatch.GoodPutDisabled = !b
	}
	if v := get("GOODPUT_CATALOG_URL"); v != "" {
		if _, ok := endpoint(v); !ok {
			return c, errors.New("invalid GOODPUT_CATALOG_URL")
		}
		c.PriceWatch.GoodPutCatalogURL = v
	}
	if v := get("GOODPUT_WATCH_INTERVAL"); v != "" {
		d, perr := time.ParseDuration(v)
		if perr != nil || d < time.Minute || d > 24*time.Hour {
			return c, errors.New("invalid GOODPUT_WATCH_INTERVAL")
		}
		c.PriceWatch.GoodPutInterval = d
	}
	if v := get("GOODPUT_WATCH_MODELS"); v != "" {
		var models []string
		for _, item := range strings.Split(v, ",") {
			if item = strings.TrimSpace(item); item != "" {
				models = append(models, item)
			}
		}
		if len(models) == 0 {
			return c, errors.New("invalid GOODPUT_WATCH_MODELS")
		}
		c.PriceWatch.GoodPutModels = models
	}
	if v := get("KIE_WATCH_ENABLED"); v != "" {
		b, perr := strconv.ParseBool(v)
		if perr != nil {
			return c, errors.New("invalid KIE_WATCH_ENABLED")
		}
		c.PriceWatch.KieDisabled = !b
	}
	if v := get("KIE_PRICING_URL"); v != "" {
		if _, ok := endpoint(v); !ok {
			return c, errors.New("invalid KIE_PRICING_URL")
		}
		c.PriceWatch.KiePricingURL = v
	}
	if v := get("KIE_DETAIL_BASE_URL"); v != "" {
		if _, ok := endpoint(v); !ok {
			return c, errors.New("invalid KIE_DETAIL_BASE_URL")
		}
		c.PriceWatch.KieDetailBaseURL = strings.TrimRight(v, "/")
	}
	if v := get("KIE_WATCH_INTERVAL"); v != "" {
		d, perr := time.ParseDuration(v)
		if perr != nil || d < time.Minute || d > 24*time.Hour {
			return c, errors.New("invalid KIE_WATCH_INTERVAL")
		}
		c.PriceWatch.KieInterval = d
	}
	if v := get("KIE_HTTP_PROXY"); v != "" {
		p, perr := url.Parse(v)
		if perr != nil || p.Hostname() == "" || p.Scheme != "http" && p.Scheme != "https" || p.RawQuery != "" || p.Fragment != "" || p.Path != "" {
			return c, errors.New("invalid KIE_HTTP_PROXY")
		}
		c.PriceWatch.KieProxy = v
	}
	for k := range m {
		if !strings.HasPrefix(k, "LITESTREAM_") {
			return c, fmt.Errorf("unknown config key %s", k)
		}
	}
	return c, nil
}

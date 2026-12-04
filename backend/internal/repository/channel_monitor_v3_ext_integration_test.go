//go:build integration

package repository

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/internalrequest"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

const (
	extMonitorIntegrationPrefix   = "/internal/v1/monitor/v3"
	extMonitorIntegrationKey      = "integration-only-monitor-key-not-used-by-any-service"
	extMonitorIntegrationSnapshot = "ext_monitor_v3_probe_config_snapshot"
)

type extMonitorFixture struct {
	settings service.SettingRepository
	runtime  *service.SettingService
	groups   service.GroupRepository
	repo     service.ChannelMonitorV3Repository
	rdb      *redis.Client
	ops      *service.OpsService
	email    *service.NotificationEmailService
	cfg      *config.Config
	monitor  *service.ChannelMonitorV3Service
	ext      *service.ExtMonitorV3
	router   *gin.Engine
}

func newExtMonitorFixture(t *testing.T) *extMonitorFixture {
	t.Helper()
	ctx := t.Context()
	client := testEntClient(t)
	settings := NewSettingRepository(client)
	require.NoError(t, settings.SetMultiple(ctx, map[string]string{service.SettingKeyChannelMonitorEnabled: "true", service.SettingKeyChannelMonitorMode: "v3"}))
	for _, key := range []string{service.SettingKeyChannelMonitorEnabled, service.SettingKeyChannelMonitorMode, extMonitorIntegrationSnapshot} {
		cleanupExtMonitorSetting(t, key)
	}
	enabled := true
	cfg := &config.Config{
		ExtBridge: config.ExtBridgeConfig{Enabled: true, Modules: map[string]config.ExtBridgeModuleConfig{service.ExtMonitorV3Module: {State: "ext"}}},
		InternalAPI: config.InternalAPIConfig{Enabled: true, AllowedCIDRs: []string{"127.0.0.0/8"}, MaxTimestampSkewSec: 60, NonceTTLSec: 120,
			Services: map[string]config.InternalServiceCredential{
				"sub2-ext":    {Enabled: &enabled, Secret: extMonitorIntegrationKey, Scopes: []string{middleware.InternalMonitorScope}},
				"wrong-scope": {Enabled: &enabled, Secret: extMonitorIntegrationKey, Scopes: []string{middleware.InternalRewardsScope}},
			}},
	}
	rdb := testRedis(t)
	groups, repo := NewGroupRepository(client, integrationDB), NewChannelMonitorV3Repository(integrationDB)
	settingsSvc := service.NewSettingService(settings, cfg)
	ops := service.NewOpsService(nil, settings, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	email := service.NewNotificationEmailService(settings, service.NewEmailService(settings, nil))
	ext := service.ProvideExtMonitorV3(cfg, integrationDB, rdb, ops, email)
	s := service.ProvideChannelMonitorV3Service(repo, groups, ext)
	h := handler.NewChannelMonitorV3Handler(s, nil, settingsSvc)
	engine := gin.New()
	routes.RegisterForkRootRoutes(routes.RootScope{Engine: engine, V1: engine.Group("/api/v1"), Cfg: cfg,
		Handlers: &handler.Handlers{ChannelMonitorV3: h}, InternalDeps: &routes.ForkInternalServerDeps{HMAC: middleware.NewInternalHMAC(cfg.InternalAPI, cfg.InternalAPI, pgRewardsNonce{rdb})}})
	model := handler.NewModelPlazaHandler(nil, nil, settingsSvc, s)
	engine.GET("/model-status", func(c *gin.Context) {
		if c.GetHeader("X-Test-Authenticated") == "yes" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
		}
		model.GetStatus(c)
	})
	return &extMonitorFixture{settings: settings, runtime: settingsSvc, groups: groups, repo: repo, rdb: rdb, ops: ops, email: email, cfg: cfg, monitor: s, ext: ext, router: engine}
}

func cleanupExtMonitorSetting(t *testing.T, key string) {
	t.Helper()
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM settings WHERE key=$1`, key)
		require.NoError(t, err)
	})
}

func (f *extMonitorFixture) request(t *testing.T, method, path, caller string, value any) *httptest.ResponseRecorder {
	t.Helper()
	var body []byte
	if b, ok := value.([]byte); ok {
		body = b
	} else if value != nil {
		var err error
		body, err = json.Marshal(value)
		require.NoError(t, err)
	}
	r := httptest.NewRequest(method, extMonitorIntegrationPrefix+path, bytes.NewReader(body))
	r.RemoteAddr = "127.0.0.1:50123"
	if caller != "" {
		require.NoError(t, internalrequest.Sign(r, body, caller, extMonitorIntegrationKey, "", time.Now()))
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w
}

func makeExtMonitorGroup(t *testing.T, platform, status string, exclusive bool) *service.Group {
	t.Helper()
	g := mustCreateGroup(t, testEntClient(t), &service.Group{Name: "ext-monitor-" + uuid.NewString(), Platform: platform, Status: status, IsExclusive: exclusive, RateMultiplier: 1})
	cleanupCommittedFixture(t, `DELETE FROM groups WHERE id=$1`, g.ID)
	return g
}

func TestInternalExtMonitorV3ProbeConfigAndFences(t *testing.T) {
	f := newExtMonitorFixture(t)
	ctx := t.Context()
	g := makeExtMonitorGroup(t, service.PlatformOpenAI, service.StatusActive, false)
	makeProber := func(ext *service.ExtMonitorV3) *service.ChannelMonitorV3GroupProber {
		// Nil gateways deliberately exercise the existing guarded executor's
		// probe_internal path. There is no real network or paid model call.
		p := service.NewChannelMonitorV3GroupProber(f.repo, f.groups, f.runtime, nil, nil, nil, integrationDB, nil, nil, ext)
		t.Cleanup(p.Stop)
		return p
	}
	p := makeProber(f.ext)
	now := time.Now().UTC().Truncate(service.ChannelMonitorV3ProbeInterval)
	p.RunDue(ctx, now)
	require.Equal(t, uint64(1), f.ext.MetricsSnapshot().ProbeConfigStaleTotal)
	check := func(w *httptest.ResponseRecorder, want int, code string) {
		t.Helper()
		require.Equal(t, want, w.Code, w.Body.String())
		if code != "" {
			require.Contains(t, w.Body.String(), `"error":{"code":"`+code+`"`)
		}
	}
	snap := service.ExtMonitorProbeConfig{Revision: 2, UpdatedAt: time.Now().UTC(), PublicEnabled: true,
		GroupProbe: service.ChannelMonitorV3GroupProbeConfig{Enabled: true, Groups: []service.ChannelMonitorV3GroupProbeTarget{{GroupID: g.ID, Model: "gpt-test", Enabled: true}}}}
	send := func(caller string, value any) *httptest.ResponseRecorder {
		return f.request(t, http.MethodPut, "/probe-config-sync", caller, value)
	}
	check(send("", snap), 401, "INTERNAL_AUTH_FAILED")
	check(send("wrong-scope", snap), 403, "INTERNAL_SCOPE_FORBIDDEN")
	check(send("sub2-ext", bytes.Repeat([]byte(" "), service.ExtMonitorV3BodyLimit)), 413, "PAYLOAD_TOO_LARGE")
	check(send("sub2-ext", snap), 200, "")
	readReceipt := func() (out time.Time) {
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT updated_at FROM settings WHERE key=$1`, extMonitorIntegrationSnapshot).Scan(&out))
		return
	}
	first := readReceipt()
	heartbeat := snap
	heartbeat.UpdatedAt = heartbeat.UpdatedAt.Add(time.Second)
	check(send("sub2-ext", heartbeat), 200, "")
	require.True(t, readReceipt().After(first))
	regressing := heartbeat
	regressing.UpdatedAt = heartbeat.UpdatedAt.Add(-time.Nanosecond)
	check(send("sub2-ext", regressing), 409, "CONFIG_REVISION_CONFLICT")
	conflict := heartbeat
	conflict.PublicEnabled = false
	check(send("sub2-ext", conflict), 409, "CONFIG_REVISION_CONFLICT")
	older := heartbeat
	older.Revision--
	check(send("sub2-ext", older), 409, "CONFIG_REVISION_CONFLICT")
	bad := heartbeat
	bad.Revision++
	bad.GroupProbe.Groups = nil
	for i := range 11 {
		bad.GroupProbe.Groups = append(bad.GroupProbe.Groups, service.ChannelMonitorV3GroupProbeTarget{GroupID: g.ID + int64(i), Model: "gpt-test", Enabled: true})
	}
	check(send("sub2-ext", bad), 400, "CHANNEL_MONITOR_V3_INVALID")
	// Another slot's lazy loading sees the committed configuration without
	// consulting channel_monitor_v3_config.
	second := service.ProvideExtMonitorV3(f.cfg, integrationDB, f.rdb, nil, nil)
	makeProber(second).RunDue(ctx, now)
	count := func(want int) {
		t.Helper()
		var n int
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM channel_monitor_v3_group_probes WHERE group_id=$1`, g.ID).Scan(&n))
		require.Equal(t, want, n)
	}
	count(1)
	_, err := integrationDB.ExecContext(ctx, `UPDATE settings SET updated_at=clock_timestamp()-interval '16 minutes' WHERE key=$1`, extMonitorIntegrationSnapshot)
	require.NoError(t, err)
	require.NoError(t, f.ext.RefreshProbeConfig(ctx))
	p.RunDue(ctx, now.Add(service.ChannelMonitorV3ProbeInterval))
	count(1)
	require.Equal(t, uint64(2), f.ext.MetricsSnapshot().ProbeConfigStaleTotal)
	newer := heartbeat
	newer.Revision++
	check(send("sub2-ext", newer), 200, "")
	*f.cfg = config.Config{ExtBridge: config.ExtBridgeConfig{Enabled: true, Modules: map[string]config.ExtBridgeModuleConfig{service.ExtMonitorV3Module: {State: "frozen"}}}}
	frozen := service.ProvideExtMonitorV3(f.cfg, integrationDB, f.rdb, nil, nil)
	makeProber(frozen).RunDue(ctx, now.Add(2*service.ChannelMonitorV3ProbeInterval))
	count(1)
	require.Zero(t, frozen.MetricsSnapshot().ProbeConfigStaleTotal)
}

func TestInternalExtMonitorV3SyncAndPublicSnapshot(t *testing.T) {
	f := newExtMonitorFixture(t)
	ctx := t.Context()
	a := makeExtMonitorGroup(t, service.PlatformAnthropic, service.StatusActive, false)
	b := makeExtMonitorGroup(t, service.PlatformAnthropic, service.StatusActive, false)
	private := makeExtMonitorGroup(t, service.PlatformAnthropic, service.StatusActive, true)
	inactive := makeExtMonitorGroup(t, service.PlatformAnthropic, "inactive", false)
	deleted := makeExtMonitorGroup(t, service.PlatformAnthropic, service.StatusActive, false)
	localized := `{"zh":{"name":"实时译名"}}`
	_, err := integrationDB.ExecContext(ctx, `UPDATE groups SET i18n=$2::jsonb WHERE id=$1`, b.ID, localized)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE groups SET deleted_at=now() WHERE id=$1`, deleted.ID)
	require.NoError(t, err)
	account := mustCreateAccount(t, testEntClient(t), &service.Account{Name: uuid.NewString(), Platform: service.PlatformAnthropic})
	cleanupCommittedFixture(t, `DELETE FROM accounts WHERE id=$1`, account.ID)
	for _, g := range []*service.Group{a, b, private} {
		mustBindAccountToGroup(t, testEntClient(t), account.ID, g.ID, 1)
	}
	user := mustCreateUser(t, testEntClient(t), &service.User{Email: uuid.NewString() + "@example.test"})
	cleanupCommittedFixture(t, `DELETE FROM users WHERE id=$1`, user.ID)
	key := mustCreateApiKey(t, testEntClient(t), &service.APIKey{UserID: user.ID, GroupID: &a.ID})
	usage := NewUsageLogRepository(testEntClient(t), integrationDB)
	model := "claude-test"
	_, err = usage.Create(ctx, &service.UsageLog{UserID: user.ID, APIKeyID: key.ID, GroupID: &a.ID, AccountID: account.ID,
		RequestID: uuid.NewString(), Model: model, RequestedModel: model, InputTokens: 123, CacheCreationTokens: 20, CacheReadTokens: 50, CreatedAt: time.Now().UTC().Truncate(time.Hour).Add(-time.Minute)})
	require.NoError(t, err)
	for _, table := range []string{"channel_monitor_v2_metrics_1m", "channel_monitor_v2_error_metrics_1m", "channel_monitor_v2_latency_histograms_1m"} {
		cleanupCommittedFixture(t, "DELETE FROM "+table+" WHERE group_id=$1", a.ID)
	}
	slot := time.Now().UTC().Truncate(time.Minute).Add(-5 * time.Minute)
	through := slot.Add(2 * time.Minute)
	_, err = integrationDB.ExecContext(ctx, `UPDATE channel_monitor_v2_watermarks SET data_through=$1 WHERE id=1`, through)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`UPDATE channel_monitor_v2_watermarks SET data_through=NULL WHERE id=1`)
		require.NoError(t, err)
	})
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO channel_monitor_v2_metrics_1m(bucket_start,platform,group_id,model,success_requests,error_requests) VALUES ($1,'anthropic',$2,$3,9,1),($1+interval '1 minute','anthropic',$2,$3,8,0),($1-interval '1 minute','anthropic',$2,$3,99,0),($1+interval '2 minute','anthropic',$2,$3,99,0)`, slot, a.ID, model)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO channel_monitor_v2_error_metrics_1m(bucket_start,platform,group_id,model,error_category,taxonomy_version,error_requests) VALUES ($1,'anthropic',$2,$3,'timeout',$4,1)`, slot, a.ID, model, service.ChannelMonitorV2TaxonomyVersion)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO channel_monitor_v2_latency_histograms_1m(bucket_start,platform,group_id,model,user_id,metric,upper_bound_ms,sample_count) VALUES ($1,'anthropic',$2,$3,0,'ttft',1000,8),($1,'anthropic',$2,$3,$4,'ttft',1000,2)`, slot, a.ID, model, user.ID)
	require.NoError(t, err)
	var probeID int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO channel_monitor_v3_group_probes(group_id,model,slot_start,finished_at,outcome,account_id,category,first_token_ms,cache_input_tokens,cache_read_tokens,attempt_count) VALUES ($1,$2,$3,$3,'success',$4,'must-not-leave-core',500,25,10,1) RETURNING id`, a.ID, model, slot, account.ID).Scan(&probeID))
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO channel_monitor_v3_group_probes(group_id,model,slot_start,finished_at,outcome,status_hidden) VALUES ($1,$2,$3::timestamptz+interval '1 minute',$3,'success',true)`, a.ID, model, slot)
	require.NoError(t, err)
	readSync := func(query string) (out service.ExtMonitorSyncPage) {
		w := f.request(t, http.MethodGet, "/sync?"+query, "sub2-ext", nil)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Less(t, w.Body.Len(), service.ExtMonitorV3BodyLimit)
		require.NotContains(t, w.Body.String(), `"account_id"`)
		require.NotContains(t, w.Body.String(), "must-not-leave-core")
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return
	}
	page := readSync("bucket_limit=1&watermark=" + url.QueryEscape(slot.Add(-time.Minute).Format(time.RFC3339)))
	require.Equal(t, "v3", page.Mode)
	require.True(t, page.V3Active)
	require.True(t, through.Equal(*page.DataThrough))
	require.True(t, slot.Equal(*page.NextWatermark))
	require.True(t, page.HasMoreFacts)
	require.Len(t, page.Metrics, 1)
	require.Equal(t, int64(9), page.Metrics[0].Success)
	require.Len(t, page.Errors, 1)
	require.Len(t, page.Latency, 1)
	require.Equal(t, int64(8), page.Latency[0].Count)
	require.Len(t, page.RequestCache[a.ID], 1)
	require.Equal(t, int64(50), page.RequestCache[a.ID][0].CacheReadTokens)
	require.Len(t, page.Probes, 1)
	require.Equal(t, probeID, page.NextProbeID)
	require.Equal(t, int64(500), *page.Probes[0].TTFTMs)
	require.True(t, slices.IsSorted(page.ActiveGroupIDs))
	require.Subset(t, page.ActiveGroupIDs, []int64{a.ID, b.ID, private.ID})
	require.NotContains(t, page.ActiveGroupIDs, inactive.ID)
	require.NotContains(t, page.ActiveGroupIDs, deleted.ID)
	require.True(t, page.ActiveGroupIDsComplete)
	meta := map[int64]service.ExtMonitorGroup{}
	for _, group := range page.Groups {
		meta[group.ID] = group
	}
	require.Len(t, meta, len(page.ActiveGroupIDs))
	require.Regexp(t, `^[0-9a-f]{64}$`, meta[a.ID].PoolFingerprint)
	require.Equal(t, meta[a.ID].PoolFingerprint, meta[b.ID].PoolFingerprint)
	require.False(t, meta[private.ID].ProbeSupported)
	require.Empty(t, meta[private.ID].PoolFingerprint)
	next := readSync("include_cache=false&probe_after_id=" + strconv.FormatInt(page.NextProbeID, 10) + "&watermark=" + url.QueryEscape(page.NextWatermark.Format(time.RFC3339)))
	require.Empty(t, next.Probes)
	require.Empty(t, next.RequestCache)
	require.False(t, next.HasMoreFacts)
	require.Len(t, next.Metrics, 1)
	require.Equal(t, int64(8), next.Metrics[0].Success)

	readPublic := func(authenticated bool, want int, substrings ...string) {
		r := httptest.NewRequest(http.MethodGet, "/model-status", nil)
		r.Header.Set("Accept-Language", "zh-CN")
		if authenticated {
			r.Header.Set("X-Test-Authenticated", "yes")
		}
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, r)
		require.Equal(t, want, w.Code, w.Body.String())
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		if want == http.StatusOK {
			require.Contains(t, w.Header().Get("Vary"), "Accept-Language")
		}
		for _, value := range substrings {
			require.Contains(t, w.Body.String(), value)
		}
		for _, g := range []*service.Group{private, inactive, deleted} {
			require.NotContains(t, w.Body.String(), fmt.Sprintf(`"id":%d,`, g.ID))
		}
		require.NotContains(t, w.Body.String(), `"display_name"`)
		require.NotContains(t, w.Body.String(), `"probe_model"`)
	}
	readPublic(false, 200, `"groups":[]`)
	status := &service.ChannelMonitorV3GroupStatus{Status: "operational", Source: "probe"}
	names := []service.ExtMonitorStatusGroup{{GroupID: a.ID, DisplayName: "Core display override", ProbeModel: model, Status: status}, {GroupID: b.ID, Status: status}}
	snapshot := service.ExtMonitorStatusSnapshot{PublicEnabled: false, GeneratedAt: time.Now().UTC(), ListedGroupIDs: []int64{a.ID, b.ID, private.ID, inactive.ID, deleted.ID}, Groups: names}
	write := func(s service.ExtMonitorStatusSnapshot, want int) {
		w := f.request(t, http.MethodPut, "/status-snapshot", "sub2-ext", s)
		require.Equal(t, want, w.Code, w.Body.String())
	}
	write(snapshot, 200)
	readPublic(false, 404, "CHANNEL_MONITOR_V3_NOT_FOUND")
	readPublic(true, 200, "Core display override", "实时译名")
	older := snapshot
	snapshot.GeneratedAt = snapshot.GeneratedAt.Add(time.Millisecond)
	snapshot.PublicEnabled = true
	write(snapshot, 200)
	write(older, 409)
	readPublic(false, 200, "Core display override", "实时译名")
	ttl, err := f.rdb.PTTL(ctx, "sub2:ext:monitor_v3:status_snapshot").Result()
	require.NoError(t, err)
	require.Positive(t, ttl)
	require.LessOrEqual(t, ttl, 5*time.Minute)
	_, err = integrationDB.ExecContext(ctx, `UPDATE groups SET status='inactive' WHERE id=$1`, a.ID)
	require.NoError(t, err)
	readPublic(false, 200, "实时译名")
	_, err = f.rdb.PExpire(ctx, "sub2:ext:monitor_v3:status_snapshot", -time.Millisecond).Result()
	require.NoError(t, err)
	readPublic(false, 200, `"groups":[]`)
}

func TestInternalExtMonitorV3AlertUsesCoreSMTPPreferences(t *testing.T) {
	f := newExtMonitorFixture(t)
	ctx := t.Context()
	port, received := extMonitorSMTP(t)
	settings := map[string]string{service.SettingKeySMTPHost: "127.0.0.1", service.SettingKeySMTPPort: strconv.Itoa(port),
		service.SettingKeySMTPUsername: "test", service.SettingKeySMTPPassword: "fixture", service.SettingKeySMTPFrom: "core@example.test", service.SettingKeySMTPUseTLS: "false"}
	for key := range settings {
		cleanupExtMonitorSetting(t, key)
	}
	cleanupExtMonitorSetting(t, service.SettingKeyOpsEmailNotificationConfig)
	require.NoError(t, f.settings.SetMultiple(ctx, settings))
	alert := service.ExtMonitorAlert{SourceType: "channel_monitor_v3", SourceID: uuid.NewString(), RuleName: "Monitor group", Severity: "P0", AlertStatus: "firing", MetricType: "availability", AlertDescription: "Synthetic alert fixture", TriggeredAt: time.Now().UTC()}
	prefs := service.OpsEmailAlertConfig{Enabled: true, MinSeverity: "critical", Recipients: []string{"core-operator@example.test"}, RateLimitPerHour: 1}
	setPrefs := func() {
		_, err := f.ops.UpdateEmailNotificationConfig(ctx, &service.OpsEmailNotificationConfigUpdateRequest{Alert: &prefs})
		require.NoError(t, err)
	}
	setPrefs()
	send := func(body any, want int) *httptest.ResponseRecorder {
		w := f.request(t, http.MethodPost, "/alerts/notify", "sub2-ext", body)
		require.Equal(t, want, w.Code, w.Body.String())
		return w
	}
	raw, err := json.Marshal(alert)
	require.NoError(t, err)
	withRecipients := append(bytes.TrimSuffix(raw, []byte("}")), []byte(`,"recipients":["caller@example.test"]}`)...)
	send(withRecipients, 400)
	low := alert
	low.Severity = "P1"
	send(low, 200)
	resolved := alert
	resolved.AlertStatus = "resolved"
	send(resolved, 200)
	require.Empty(t, received)
	sent := send(alert, 200)
	require.JSONEq(t, `{"accepted":1,"suppressed":0}`, sent.Body.String())
	select {
	case rcpt := <-received:
		require.Equal(t, "RCPT TO:<core-operator@example.test>", rcpt)
	default:
		t.Fatal("Core did not send alert to its configured SMTP recipient")
	}
	// Replay checks the native delivery receipt before allocating another rate slot.
	send(alert, 200)
	other := alert
	other.SourceID = uuid.NewString()
	rateLimited := send(other, 200)
	require.JSONEq(t, `{"accepted":0,"suppressed":1}`, rateLimited.Body.String())
	require.Empty(t, received)
	prefs.Enabled = false
	setPrefs()
	send(other, 200)
	require.Empty(t, received)
}

func extMonitorSMTP(t *testing.T) (int, <-chan string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	received := make(chan string, 10)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				smtp := textproto.NewConn(conn)
				_ = smtp.PrintfLine("220 local SMTP fixture")
				var recipient string
				for {
					line, err := smtp.ReadLine()
					if err != nil {
						return
					}
					switch {
					case strings.HasPrefix(line, "EHLO"):
						_ = smtp.PrintfLine("250-local\r\n250 AUTH PLAIN")
					case strings.HasPrefix(line, "AUTH PLAIN"):
						_ = smtp.PrintfLine("235 OK")
					case strings.HasPrefix(line, "MAIL FROM:"):
						_ = smtp.PrintfLine("250 OK")
					case strings.HasPrefix(line, "RCPT TO:"):
						recipient = line
						_ = smtp.PrintfLine("250 OK")
					case line == "DATA":
						_ = smtp.PrintfLine("354 Send")
						if _, err := smtp.ReadDotBytes(); err != nil {
							return
						}
						received <- recipient
						_ = smtp.PrintfLine("250 OK")
					case line == "QUIT":
						_ = smtp.PrintfLine("221 Bye")
						return
					default:
						_ = smtp.PrintfLine("500 Unexpected command")
					}
				}
			}()
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port, received
}

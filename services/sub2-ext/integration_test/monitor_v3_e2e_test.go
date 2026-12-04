package integration_test

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

const (
	monitorAdmin     = "/api/v1/admin/channel-monitor-v3"
	monitorPublic    = "/api/v1/public/channel-monitor-v3"
	monitorUser      = "/api/v1/channel-monitor-v3"
	monitorSync      = "/internal/v1/monitor/v3/sync"
	probeSnapshotKey = "ext_monitor_v3_probe_config_snapshot"
)

type monitorE2E struct{ *rewardsE2E }

func (h monitorE2E) startCore(t *testing.T, tag, state string) func() {
	t.Helper()
	stop := runProcess(t, h.ctx, filepath.Join(h.logs, "monitor-core-"+tag+".log"), h.coreBin, []string{"-test.run=^TestExtBridgeCoreFixtureProcess$", "-test.v"}, map[string]string{
		"PHASE1A_CORE_FIXTURE_DSN": os.Getenv("SUB2_EXT_E2E_CORE_PG_DSN"), "PHASE1A_CORE_FIXTURE_REDIS": os.Getenv("SUB2_EXT_E2E_REDIS_ADDR"),
		"PHASE1A_CORE_FIXTURE_LISTEN": h.coreAddr, "PHASE1A_CORE_FIXTURE_EXT": h.coreToExt, "PHASE1A_CORE_FIXTURE_MODE": "core",
		"PHASE1C_MONITOR_STATE": state, "GIN_MODE": "release",
	})
	waitHTTP(t, h.client, "http://"+h.coreAddr+"/fixture-tokens")
	res := h.call(t, "GET", "/fixture-tokens", "", nil)
	require.Equal(t, 200, res.status, string(res.body))
	require.NoError(t, json.Unmarshal(res.body, &h.tokens))
	return stop
}
func (h monitorE2E) startExt(t *testing.T, tag string, paused bool) func() {
	t.Helper()
	stop := runProcess(t, h.ctx, filepath.Join(h.logs, "monitor-ext-"+tag+".log"), h.extBin, nil, map[string]string{
		"GIN_MODE": "release", "SUB2_EXT_PG_DSN": os.Getenv("SUB2_EXT_TEST_PG_DSN"), "SUB2_EXT_LISTEN_ADDRESS": h.extAddr,
		"SUB2_EXT_CORE_BASE_URL": h.extToCore, "SUB2_EXT_MAINTENANCE_PAUSED": strconv.FormatBool(paused),
		"SUB2_EXT_OUTBOUND_FILE": filepath.Join(h.keys, "outbound.json"), "SUB2_EXT_INBOUND_BRIDGE_FILE": filepath.Join(h.keys, "bridge.json"),
		"SUB2_EXT_MONITOR_SYNC_INTERVAL": "2s", "SUB2_EXT_MONITOR_SNAPSHOT_INTERVAL": "2s",
	})
	waitHTTP(t, h.client, "http://"+h.extAddr+"/readyz")
	return stop
}
func (h monitorE2E) migrate(t *testing.T, tag, direction string, verify bool) {
	t.Helper()
	src, dst := os.Getenv("SUB2_EXT_E2E_MIGRATE_CORE_DSN"), os.Getenv("SUB2_EXT_E2E_MIGRATE_EXT_DSN")
	require.NotEmpty(t, src)
	require.NotEmpty(t, dst)
	if direction == "ext-to-core" {
		src, dst = dst, src
	}
	path := filepath.Join(h.logs, "monitor-migration-"+tag+".json")
	flag := "--truncate-target"
	if verify {
		flag = "--verify-only"
	}
	cmd := exec.CommandContext(h.ctx, "python3", "../../../scripts/fork/migrate_sub2ext_monitor_v3.py", "--direction", direction, "--json-report", path, flag)
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1", "SUB2_MIGRATE_SOURCE_DSN="+src, "SUB2_MIGRATE_TARGET_DSN="+dst)
	result, err := cmd.CombinedOutput()
	require.NoError(t, os.WriteFile(filepath.Join(h.logs, "monitor-migration-"+tag+".log"), result, 0600))
	require.NoError(t, err, string(result))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var report struct {
		Verified     bool   `json:"verified"`
		TargetCommit string `json:"target_commit"`
		Tables       map[string]struct {
			Source, Target json.RawMessage
			PreCommit      json.RawMessage `json:"target_before_commit"`
		} `json:"tables"`
	}
	require.NoError(t, json.Unmarshal(raw, &report))
	require.True(t, report.Verified)
	require.Len(t, report.Tables, 3)
	for _, name := range []string{"channel_monitor_v3_config", "channel_monitor_v3_categories", "channel_monitor_v3_components"} {
		entry, ok := report.Tables[name]
		require.True(t, ok)
		require.JSONEq(t, string(entry.Source), string(entry.Target), name)
		if !verify {
			require.JSONEq(t, string(entry.Source), string(entry.PreCommit), name)
		}
	}
	if !verify {
		require.Equal(t, "confirmed", report.TargetCommit)
	}
}
func (h monitorE2E) adminCall(t *testing.T, method, path string, body any) rewardMap {
	t.Helper()
	return rewardObject(t, rewardData(t, h.call(t, method, monitorAdmin+path, "admin", body)))
}
func (h monitorE2E) modelStatus(t *testing.T, who, language string) response {
	t.Helper()
	req, err := http.NewRequestWithContext(h.ctx, "GET", "http://"+h.coreAddr+"/api/v1/model-status", nil)
	require.NoError(t, err)
	req.Header.Set("Accept-Language", language)
	if who != "" {
		var tok string
		require.NoError(t, json.Unmarshal(h.tokens[who], &tok))
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	res, err := h.client.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return response{res.StatusCode, res.Header, raw}
}
func assertMonitorSequences(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	for _, table := range []string{"channel_monitor_v3_categories", "channel_monitor_v3_components"} {
		next := scalar[int64](t, db, `SELECT last_value FROM `+table+`_id_seq`)
		require.Equal(t, scalar[int64](t, db, `SELECT COALESCE(max(id),0)+1 FROM `+table), next)
		require.False(t, scalar[bool](t, db, `SELECT is_called FROM `+table+`_id_seq`))
	}
}

func TestCrossProcessMonitorV3CutoverAndRollback(t *testing.T) {
	h := monitorE2E{newRewardsE2E(t)}
	require.NoError(t, os.WriteFile(filepath.Join(h.keys, "bridge.json"), []byte(`{"secret":"`+strings.Repeat("core-bridge-", 3)+`","scopes":["monitor:proxy"]}`), 0600))
	stopCore := h.startCore(t, "native", "core")
	require.Equal(t, "v3", h.adminCall(t, "PUT", "/mode", rewardMap{"mode": "v3"})["mode"])
	stopInit := h.startExt(t, "init", true)
	stopInit()
	user := h.uid(t, "user")
	group := func(name string, exclusive bool, i18n string) int64 {
		return scalar[int64](t, h.core, `INSERT INTO groups(name,platform,is_exclusive,rate_multiplier,i18n) VALUES ($1,'anthropic',$2,1.2,$3::jsonb) RETURNING id`, name, exclusive, i18n)
	}
	publicID := group("Monitor fixture source", false, `{"zh-CN":{"name":"原始名称"}}`)
	viewerID := group("Monitor fixture follower", false, `{"zh-CN":{"name":"本地名称"}}`)
	hiddenID := group("Monitor fixture private", true, `{}`)
	account := scalar[int64](t, h.core, `INSERT INTO accounts(name,platform,type,schedulable,extra,session_window_end)
 VALUES ('Phase 1c quota fixture','anthropic','oauth',true,'{"session_window_utilization":1}',now()+interval '2 hours') RETURNING id`)
	writeSQL(t, h.core, `INSERT INTO account_groups(account_id,group_id) VALUES ($1,$2),($1,$3)`, account, publicID, viewerID)
	writeSQL(t, h.core, `INSERT INTO user_allowed_groups(user_id,group_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, user, viewerID)
	writeSQL(t, h.core, `INSERT INTO user_group_rate_multipliers(user_id,group_id,rate_multiplier) VALUES ($1,$2,0.55)`, user, viewerID)
	apiKey := scalar[int64](t, h.core, `INSERT INTO api_keys(user_id,key,name,group_id) VALUES ($1,'fixture-monitor-core-never-used','fixture',$2) RETURNING id`, user, publicID)
	// One complete cache hour, several completed buckets and an ongoing minute.
	writeSQL(t, h.core, `INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,request_id,model,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,created_at)
  SELECT $1,$2,$3,$4,'phase1c-monitor-'||i,'claude-haiku-fixture',90,1,10,100,date_trunc('hour',now())-interval '30 minutes' FROM generate_series(1,24) i`, user, apiKey, account, publicID)
	through := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute)
	bad := through.Truncate(5 * time.Minute).Add(-15 * time.Minute)
	good := bad.Add(10 * time.Minute)
	writeSQL(t, h.core, `INSERT INTO channel_monitor_v2_watermarks(id,data_through) VALUES (1,$1)
   ON CONFLICT (id) DO UPDATE SET data_through=EXCLUDED.data_through`, through)
	writeSQL(t, h.core, `INSERT INTO channel_monitor_v2_metrics_1m (bucket_start,platform,group_id,model,success_requests,error_requests)
 VALUES ($1,'anthropic',$4,'claude-haiku-fixture',0,25),($2,'anthropic',$4,'claude-haiku-fixture',0,25),($3,'anthropic',$4,'claude-haiku-fixture',80,0),($5,'anthropic',$4,'open-minute',20,0)`, bad, bad.Add(5*time.Minute), good, publicID, through)
	writeSQL(t, h.core, `INSERT INTO channel_monitor_v2_error_metrics_1m (bucket_start,platform,group_id,model,error_category,taxonomy_version,error_requests)
 VALUES ($1,'anthropic',$3,'claude-haiku-fixture','upstream_5xx',1,25),($2,'anthropic',$3,'claude-haiku-fixture','upstream_5xx',1,25)`, bad, bad.Add(5*time.Minute), publicID)
	writeSQL(t, h.core, `INSERT INTO channel_monitor_v2_latency_histograms_1m (bucket_start,platform,group_id,model,user_id,metric,upper_bound_ms,sample_count)
 VALUES ($1,'anthropic',$2,'claude-haiku-fixture',0,'ttft',2000,80),($1,'anthropic',$2,'claude-haiku-fixture',$3,'ttft',60000,1)`, good, publicID, user)
	probe := scalar[int64](t, h.core, `INSERT INTO channel_monitor_v3_group_probes (group_id,model,slot_start,finished_at,outcome,account_id,latency_ms,first_token_ms,cache_input_tokens,cache_read_tokens,input_tokens,output_tokens,attempt_count)
 VALUES ($1,'claude-haiku-fixture',$2,$3,'success',$4,45,20,200,100,200,10,1) RETURNING id`, publicID, time.Now().UTC().Truncate(10*time.Minute).Add(-10*time.Minute), through.Add(-7*time.Minute), account)
	cat := int64(h.adminCall(t, "POST", "/categories", rewardMap{"name": "Core seeded category"})["id"].(float64))
	comp := func(id int64, name, visibility string) rewardMap {
		return rewardMap{"category_id": cat, "group_id": id, "name": name, "visibility": visibility, "enabled": true, "show_multiplier": true}
	}
	shown := h.adminCall(t, "POST", "/components", comp(publicID, "Core public row", "public"))["id"]
	h.adminCall(t, "POST", "/components", comp(viewerID, "Viewer assigned row", "group"))
	h.adminCall(t, "POST", "/components", comp(hiddenID, "Private row not granted", "group"))
	cfg := h.adminCall(t, "GET", "/settings", nil)["config"].(map[string]any)
	cfg["group_probe"] = rewardMap{"enabled": true, "groups": []rewardMap{
		{"group_id": publicID, "model": "claude-haiku-fixture", "enabled": true, "listed": true, "display_name": "Fixture display override"},
		{"group_id": viewerID, "model": "claude-follower-fixture", "enabled": false, "listed": true, "source_group_id": publicID},
		{"group_id": hiddenID, "model": "", "enabled": false, "listed": true},
	}}
	cfg["featured_component_id"], cfg["public_enabled"], cfg["footer_note"] = shown, true, "Core config before cutover"
	cfg = h.adminCall(t, "PUT", "/config", cfg)
	require.Contains(t, string(rewardData(t, h.call(t, "GET", monitorPublic+"/status", "", nil))), "Core public row")
	t.Log("native Core: real groups, catalog, config, V2 facts, cache usage and probe fixture saved")

	probeFingerprint := func() string {
		return scalar[string](t, h.core, `SELECT COALESCE(jsonb_agg(to_jsonb(p) ORDER BY id)::text,'[]') FROM channel_monitor_v3_group_probes p WHERE group_id=$1`, publicID)
	}
	before := probeFingerprint()
	stopCore()
	stopCore = h.startCore(t, "freeze-forward", "frozen")
	rewardError(t, h.call(t, "POST", monitorAdmin+"/categories", "admin", rewardMap{"name": "refused"}), 503, "MAINTENANCE_WINDOW")
	rewardError(t, h.call(t, "PUT", monitorAdmin+"/mode", "admin", rewardMap{"mode": "v2"}), 503, "MAINTENANCE_WINDOW")
	require.Equal(t, 204, h.call(t, "POST", "/fixture-run-probe-due", "", nil).status)
	require.Equal(t, before, probeFingerprint())
	h.migrate(t, "forward", "core-to-ext", false)
	assertMonitorSequences(t, h.ext)
	require.Equal(t, before, probeFingerprint())
	t.Log("frozen forward copy: three pre/post SHA-256 checks and sequence alignment; Core probe table unchanged")

	stopCore()
	stopCore = h.startCore(t, "remote", "ext")
	stopExt := h.startExt(t, "remote", false)
	waitScalar(t, h.ext, true, `SELECT group_sweep>0 AND data_through=$1 FROM ext_monitor_v3_sync_state WHERE id=1`, through)
	require.EqualValues(t, 3, scalar[int64](t, h.ext, `SELECT count(*) FROM ext_monitor_v3_v2_metrics WHERE group_id=$1`, publicID))
	require.EqualValues(t, 2, scalar[int64](t, h.ext, `SELECT count(*) FROM ext_monitor_v3_v2_errors WHERE group_id=$1`, publicID))
	require.EqualValues(t, 1, scalar[int64](t, h.ext, `SELECT count(*) FROM ext_monitor_v3_v2_latency WHERE group_id=$1`, publicID))
	require.EqualValues(t, 24, scalar[int64](t, h.ext, `SELECT requests FROM ext_monitor_v3_request_cache WHERE group_id=$1`, publicID))
	require.EqualValues(t, 20, scalar[int64](t, h.ext, `SELECT ttft_ms FROM ext_monitor_v3_group_probes WHERE id=$1`, probe))
	require.Zero(t, scalar[int64](t, h.ext, `SELECT count(*) FROM information_schema.columns WHERE table_schema='public' AND table_name LIKE 'ext_monitor_v3_%' AND column_name='account_id'`))
	require.Equal(t, "exhausted", scalar[string](t, h.ext, `SELECT pool_quota_state FROM ext_monitor_v3_groups WHERE id=$1`, publicID))
	fp := scalar[string](t, h.ext, `SELECT pool_fingerprint FROM ext_monitor_v3_groups WHERE id=$1`, publicID)
	require.Len(t, fp, 64)
	require.Equal(t, fp, scalar[string](t, h.ext, `SELECT pool_fingerprint FROM ext_monitor_v3_groups WHERE id=$1`, viewerID))
	traces := h.fromExt.tracesFor(monitorSync)
	require.NotEmpty(t, traces)
	for _, tr := range traces {
		require.NotContains(t, string(tr.response), `"account_id"`)
	}
	metricsResponse, err := h.client.Get("http://" + h.extAddr + "/metrics")
	require.NoError(t, err)
	metricsRaw, err := io.ReadAll(metricsResponse.Body)
	metricsResponse.Body.Close()
	require.NoError(t, err)
	require.Regexp(t, `(?m)^ext_monitor_facts_lag_seconds [1-9][0-9.]*`, string(metricsRaw))
	// A later poll must fetch the minute previously held open.
	writeSQL(t, h.core, `UPDATE channel_monitor_v2_watermarks SET data_through=$1 WHERE id=1`, through.Add(time.Minute))
	waitScalar(t, h.ext, int64(1), `SELECT count(*) FROM ext_monitor_v3_v2_metrics WHERE group_id=$1 AND model='open-minute'`, publicID)
	t.Log("extension sync: durable watermark, no open minute, next poll advances, cache, quota, lag, no Core account IDs")

	pub := h.call(t, "GET", monitorPublic+"/status", "", nil)
	require.Contains(t, pub.header.Get("Cache-Control"), "no-store")
	pubJSON := string(rewardData(t, pub))
	require.Contains(t, pubJSON, "Core public row")
	require.NotContains(t, pubJSON, "Viewer assigned row")
	inc := h.call(t, "GET", monitorPublic+"/incidents", "", nil)
	require.Contains(t, inc.header.Get("Cache-Control"), "no-store")
	require.Contains(t, string(rewardData(t, inc)), "Core public row")
	entitled := string(rewardData(t, h.call(t, "GET", monitorUser+"/status", "user", nil)))
	require.Contains(t, entitled, "Viewer assigned row")
	require.Contains(t, entitled, `"multiplier":0.55`)
	require.NotContains(t, entitled, "Private row not granted")
	for _, identity := range []string{"user", "restricted_admin_key"} {
		rewardError(t, h.call(t, "GET", monitorAdmin+"/settings", identity, nil), 403, "")
	}
	require.Equal(t, "v2", h.adminCall(t, "PUT", "/mode", rewardMap{"mode": "v2"})["mode"])
	require.Empty(t, h.fromCore.tracesFor(monitorAdmin+"/mode"))
	require.Equal(t, "v3", h.adminCall(t, "PUT", "/mode", rewardMap{"mode": "v3"})["mode"])
	t.Log("Core bridge: anonymous status/incidents, asserted group scope/personal rate, restricted-admin denial, local /mode")

	cfg = h.adminCall(t, "GET", "/settings", nil)["config"].(map[string]any)
	cfg["footer_note"] = "Ext config survives rollback"
	cfg = h.adminCall(t, "PUT", "/config", cfg)
	rev := int64(cfg["version"].(float64))
	waitScalar(t, h.core, rev, `SELECT COALESCE((SELECT (value::jsonb->>'revision')::bigint FROM settings WHERE key=$1),0)`, probeSnapshotKey)
	claims := func() int64 {
		return scalar[int64](t, h.core, `SELECT count(*) FROM channel_monitor_v3_group_probes WHERE group_id=$1`, publicID)
	}
	n := claims()
	require.Equal(t, 204, h.call(t, "POST", "/fixture-run-probe-due", "", nil).status)
	require.Equal(t, n+1, claims())
	writeSQL(t, h.core, `UPDATE settings SET updated_at=clock_timestamp()-interval '16 minutes' WHERE key=$1`, probeSnapshotKey)
	require.Equal(t, 204, h.call(t, "POST", "/fixture-run-probe-due?offset=1", "", nil).status)
	require.Equal(t, n+1, claims())
	m := h.call(t, "GET", "/fixture-monitor-metrics", "", nil)
	require.Equal(t, 200, m.status)
	require.Positive(t, rewardObject(t, m.body)["ext_monitor_probe_config_stale_total"].(float64))
	stamp := scalar[string](t, h.core, `SELECT value::jsonb->>'updated_at' FROM settings WHERE key=$1`, probeSnapshotKey)
	stopExt()
	stopExt = h.startExt(t, "heartbeat", false)
	waitScalar(t, h.core, true, `SELECT value::jsonb->>'updated_at' > $2 AND updated_at > clock_timestamp()-interval '1 minute' FROM settings WHERE key=$1`, probeSnapshotKey, stamp)
	require.Equal(t, 204, h.call(t, "POST", "/fixture-run-probe-due?offset=1", "", nil).status)
	require.Equal(t, n+2, claims())
	t.Log("probe config sync: committed revision, real claim, stale fail-closed counter, same-revision heartbeat resumes claims")

	require.Eventually(t, func() bool {
		r := h.modelStatus(t, "", "zh-CN")
		return r.status == 200 && strings.Contains(string(r.body), "Fixture display override")
	}, 15*time.Second, 100*time.Millisecond)
	plaza := h.modelStatus(t, "", "zh-CN")
	require.Contains(t, plaza.header.Get("Cache-Control"), "no-store")
	require.Contains(t, string(plaza.body), "本地名称")
	require.NotContains(t, string(plaza.body), "Monitor fixture private")
	require.Contains(t, string(plaza.body), `"pool_quota_state":"exhausted"`)
	cfg = h.adminCall(t, "GET", "/settings", nil)["config"].(map[string]any)
	cfg["public_enabled"] = false
	h.adminCall(t, "PUT", "/config", cfg)
	require.Eventually(t, func() bool { return h.modelStatus(t, "", "zh-CN").status == 404 }, 15*time.Second, 100*time.Millisecond)
	require.Equal(t, 200, h.modelStatus(t, "user", "zh-CN").status)
	rewardError(t, h.call(t, "GET", monitorPublic+"/status", "", nil), 404, "CHANNEL_MONITOR_V3_NOT_FOUND")
	extCat := h.adminCall(t, "POST", "/categories", rewardMap{"name": "Extension-only category"})["id"]
	newComp := comp(viewerID, "Extension-only component", "group")
	newComp["category_id"] = extCat
	h.adminCall(t, "POST", "/components", newComp)
	maxCat := scalar[int64](t, h.ext, `SELECT max(id) FROM channel_monitor_v3_categories`)
	maxComp := scalar[int64](t, h.ext, `SELECT max(id) FROM channel_monitor_v3_components`)
	t.Log("Redis snapshot: real localized Model Status, override, quota, and anonymous opt-out with authenticated access")

	stopExt()
	stopExt = h.startExt(t, "paused", true)
	rewardError(t, h.call(t, "POST", monitorAdmin+"/categories", "admin", rewardMap{"name": "blocked in paused Ext"}), 503, "MAINTENANCE_WINDOW")
	stopCore()
	stopCore = h.startCore(t, "freeze-back", "frozen")
	before = probeFingerprint()
	h.migrate(t, "rollback", "ext-to-core", false)
	assertMonitorSequences(t, h.core)
	h.migrate(t, "verify-rollback", "ext-to-core", true)
	require.Equal(t, before, probeFingerprint())
	stopCore()
	stopCore = h.startCore(t, "native-rollback", "core")
	saved := string(rewardData(t, h.call(t, "GET", monitorAdmin+"/settings", "admin", nil)))
	for _, name := range []string{"Extension-only category", "Extension-only component", "Ext config survives rollback"} {
		require.Contains(t, saved, name)
	}
	require.EqualValues(t, maxCat+1, h.adminCall(t, "POST", "/categories", rewardMap{"name": "Core resumed category"})["id"])
	require.EqualValues(t, maxComp+1, h.adminCall(t, "POST", "/components", comp(publicID, "Core resumed component", "public"))["id"])
	require.Equal(t, before, probeFingerprint())
	stopExt()
	stopCore()
	t.Log("frozen rollback: three verified tables, preserved Core probe history, next native IDs above migrated maxima")
}

// Keep this assertion at the wire level: JSON tags and optional fields are the
// independent module contract, not a reference to Core Go types.
func TestMonitorWireHasSeparateDisplayMetadata(t *testing.T) {
	payload, err := json.Marshal(coreclient.ExtMonitorStatusGroup{GroupID: 1, DisplayName: "public name", ProbeModel: "model", Status: &coreclient.ChannelMonitorV3GroupStatus{Status: "unknown", Source: "none"}})
	require.NoError(t, err)
	obj := rewardObject(t, payload)
	require.Equal(t, "public name", obj["display_name"])
	require.NotContains(t, obj["status"].(map[string]any), "display_name")
}

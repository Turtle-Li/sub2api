//go:build integration

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
)

func reserveFreeLoopbackAddr(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())
	return addr, port
}

func writePhase4IntegrationConfig(
	t *testing.T,
	dir string,
	name string,
	processMode string,
	httpPort int,
	workerHealthAddr string,
	pgHost string,
	pgPort int,
	redisHost string,
	redisPort int,
	slotTTLMinutes int,
) string {
	t.Helper()
	pricingDir := filepath.Join(dir, "pricing")
	require.NoError(t, os.MkdirAll(pricingDir, 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(pricingDir, "model_pricing.json"),
		[]byte(`{"gpt-4o":{"input_cost_per_token":0.000005,"output_cost_per_token":0.000015}}`),
		0o600,
	))
	path := filepath.Join(dir, name)
	body := fmt.Sprintf(`process_mode: %s
run_mode: standard
server:
  host: 127.0.0.1
  port: %d
  mode: release
  worker_health_addr: %q
jwt:
  secret: "phase4-integration-jwt-secret-must-be-at-least-32-chars"
totp:
  encryption_key: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
pricing:
  data_dir: %q
  remote_url: ""
  hash_url: ""
database:
  host: %s
  port: %d
  user: postgres
  password: postgres
  dbname: sub2api_phase4_it
  sslmode: disable
redis:
  host: %s
  port: %d
gateway:
  concurrency_slot_ttl_minutes: %d
  scheduling:
    slot_cleanup_interval: 1s
  user_message_queue:
    cleanup_interval_seconds: 1
idempotency:
  cleanup_interval_seconds: 1
`, processMode, httpPort, workerHealthAddr, pricingDir, pgHost, pgPort, redisHost, redisPort, slotTTLMinutes)
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func startSub2APIProcess(t *testing.T, bin, workDir, cfgPath string, args ...string) (*exec.Cmd, *lockedBuffer) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = workDir
	out := &lockedBuffer{}
	cmd.Stdout = out
	cmd.Stderr = out

	baseEnv := make([]string, 0, len(os.Environ())+4)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "CONFIG_FILE", "DATA_DIR", "SUB2API_PROCESS_MODE", "PROCESS_MODE",
			"SUB2API_WORKER_HEALTH_ADDR", "SUB2API_BACKGROUND_STATE_FILE",
			"SUB2API_TRAFFIC_STATE_FILE", "AUTO_SETUP", "SKIP_SETUP":
			continue
		default:
			baseEnv = append(baseEnv, kv)
		}
	}
	baseEnv = append(baseEnv,
		"CONFIG_FILE="+cfgPath,
		"DATA_DIR="+workDir,
		"SKIP_SETUP=true",
	)
	cmd.Env = baseEnv
	require.NoError(t, cmd.Start())
	return cmd, out
}

func stopProcessWithSIGTERM(t *testing.T, cmd *exec.Cmd, out *lockedBuffer) {
	t.Helper()
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	select {
	case err := <-done:
		require.NoError(t, err, "process must exit cleanly on SIGTERM; output:\n%s", out.String())
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("process did not exit within 15s after SIGTERM; output:\n%s", out.String())
	}
}

func TestPhase4_RealPostgresRedis_WorkerGatewayHandoffAndSIGTERM(t *testing.T) {
	ctx := context.Background()
	if err := exec.CommandContext(ctx, "docker", "info").Run(); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("docker unavailable in CI: %v", err)
		}
		t.Skipf("docker unavailable locally: %v", err)
	}

	bin := buildTestServerBinary(t)

	pgContainer, err := tcpostgres.Run(
		ctx,
		"postgres:18.1-alpine3.23",
		tcpostgres.WithDatabase("sub2api_phase4_it"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		tcpostgres.BasicWaitStrategies(),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pgContainer.Terminate(context.Background()) })

	redisContainer, err := tcredis.Run(ctx, "redis:8.4-alpine")
	require.NoError(t, err)
	t.Cleanup(func() { _ = redisContainer.Terminate(context.Background()) })

	pgHost, err := pgContainer.Host(ctx)
	require.NoError(t, err)
	pgMapped, err := pgContainer.MappedPort(ctx, "5432/tcp")
	require.NoError(t, err)
	pgPort := pgMapped.Int()

	redisHost, err := redisContainer.Host(ctx)
	require.NoError(t, err)
	redisMapped, err := redisContainer.MappedPort(ctx, "6379/tcp")
	require.NoError(t, err)
	redisPort := redisMapped.Int()

	dsn, err := pgContainer.ConnectionString(ctx, "sslmode=disable", "TimeZone=UTC")
	require.NoError(t, err)
	sqlDB, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	rdb := redis.NewClient(&redis.Options{Addr: net.JoinHostPort(redisHost, strconv.Itoa(redisPort))})
	t.Cleanup(func() { _ = rdb.Close() })
	require.NoError(t, rdb.Ping(ctx).Err())

	workDir := t.TempDir()

	// 1. Empty DB: InitEntForWorker must fail closed and create ZERO tables/migrations.
	t.Run("WorkerRejectsUnmigratedDBWithZeroSchemaMutations", func(t *testing.T) {
		healthAddr, _ := reserveFreeLoopbackAddr(t)
		_, httpPort := reserveFreeLoopbackAddr(t)
		cfgPath := writePhase4IntegrationConfig(t, workDir, "worker-empty-db.yaml", "worker", httpPort, healthAddr, pgHost, pgPort, redisHost, redisPort, 15)

		out, runErr := runSub2APISubprocess(t, bin, workDir, map[string]string{
			"DATA_DIR":    workDir,
			"CONFIG_FILE": cfgPath,
		}, "--mode=worker")
		require.Error(t, runErr)
		require.Contains(t, out, "Failed to initialize worker application")

		var tableCount int
		require.NoError(t, sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'public'`).Scan(&tableCount))
		require.Zero(t, tableCount, "InitEntForWorker must never create tables or run migrations on an unmigrated DB")
	})

	// Bootstrap real production schema using repository.InitEnt with a full default-populated config.
	_, bootstrapHTTPPort := reserveFreeLoopbackAddr(t)
	bootstrapHealthAddr, _ := reserveFreeLoopbackAddr(t)
	bootstrapCfgPath := writePhase4IntegrationConfig(t, workDir, "bootstrap-init.yaml", "all", bootstrapHTTPPort, bootstrapHealthAddr, pgHost, pgPort, redisHost, redisPort, 15)
	t.Setenv("CONFIG_FILE", bootstrapCfgPath)
	initCfg, err := config.LoadForBootstrapWithMode(config.ProcessModeAll)
	require.NoError(t, err)
	entClient, initSQLDB, err := repository.InitEnt(initCfg)
	require.NoError(t, err)
	require.NoError(t, entClient.Close())
	require.NoError(t, initSQLDB.Close())

	// Seed recent synced client versions so version-sync initial cycles deterministically record
	// "skipped_recent" without depending on external GitHub network reachability.
	_, err = sqlDB.ExecContext(ctx, `
INSERT INTO settings (key, value, updated_at)
VALUES
  ('openai_codex_client_version_synced', '9.9.9', NOW()),
  ('claude_code_client_version_synced', '9.9.9', NOW())
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = EXCLUDED.updated_at
`)
	require.NoError(t, err)

	// 2. H-2: occupied worker health port must fail fast before starting workers or claiming any leader locks.
	t.Run("WorkerFailsFastOnOccupiedHealthPortBeforeClaimingLeases", func(t *testing.T) {
		require.NoError(t, rdb.FlushDB(ctx).Err())
		busyLn, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		defer func() { _ = busyLn.Close() }()

		// Insert an expired idempotency record to prove the failed-to-bind worker never executes a single job tick.
		_, err = sqlDB.ExecContext(ctx, `
INSERT INTO idempotency_records (scope, idempotency_key_hash, request_fingerprint, status, expires_at)
VALUES ('phase4-busy-port', 'busy-port-sentinel', 'fp', 'succeeded', NOW() - INTERVAL '1 hour')
ON CONFLICT (scope, idempotency_key_hash) DO NOTHING
`)
		require.NoError(t, err)

		_, httpPort := reserveFreeLoopbackAddr(t)
		cfgPath := writePhase4IntegrationConfig(t, workDir, "worker-busy-port.yaml", "worker", httpPort, busyLn.Addr().String(), pgHost, pgPort, redisHost, redisPort, 15)
		out, runErr := runSub2APISubprocess(t, bin, workDir, map[string]string{
			"DATA_DIR":    workDir,
			"CONFIG_FILE": cfgPath,
		}, "--mode=worker")
		require.Error(t, runErr)
		require.Contains(t, out, "Failed to bind worker health server")
		require.NotContains(t, out, "[IdempotencyCleanup] started", "H-2: worker must exit before StartAll launches any job")

		lockKeys, err := rdb.Keys(ctx, "leader:lock:*").Result()
		require.NoError(t, err)
		require.Empty(t, lockKeys, "H-2: port bind failure must leave zero leader:lock:* keys")

		var remaining int
		require.NoError(t, sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM idempotency_records WHERE scope='phase4-busy-port' AND idempotency_key_hash='busy-port-sentinel'`).Scan(&remaining))
		require.Equal(t, 1, remaining, "H-2: failed-to-bind worker must not execute idempotency cleanup before failing")
		_, _ = sqlDB.ExecContext(ctx, `DELETE FROM idempotency_records WHERE scope='phase4-busy-port'`)
	})

	// 3. C-1: cross-TTL contract mismatch must fail closed at worker startup.
	t.Run("WorkerFailsClosedOnClusterSlotTTLMismatch", func(t *testing.T) {
		require.NoError(t, rdb.FlushDB(ctx).Err())
		require.NoError(t, rdb.Set(ctx, "concurrency:cluster:slot_ttl_seconds:v1", "3600", 0).Err())

		healthAddr, _ := reserveFreeLoopbackAddr(t)
		_, httpPort := reserveFreeLoopbackAddr(t)
		cfgPath := writePhase4IntegrationConfig(t, workDir, "worker-ttl-mismatch.yaml", "worker", httpPort, healthAddr, pgHost, pgPort, redisHost, redisPort, 30)
		out, runErr := runSub2APISubprocess(t, bin, workDir, map[string]string{
			"DATA_DIR":    workDir,
			"CONFIG_FILE": cfgPath,
		}, "--mode=worker")
		require.Error(t, runErr)
		require.Contains(t, out, "mismatch")
	})

	// 4. Full three-stage ownership handoff: all -> gateway + worker -> fixed all,
	// proven by durable DB expired-idempotency-record cleanup ownership in each stage + clean SIGTERM exit 0.
	t.Run("ThreeStageOwnershipHandoff_All_To_GatewayWorker_To_FixedAll", func(t *testing.T) {
		require.NoError(t, rdb.FlushDB(ctx).Err())
		_, err := sqlDB.ExecContext(ctx, `DELETE FROM idempotency_records WHERE scope='phase4-handoff'`)
		require.NoError(t, err)

		insertExpiredIdempotency := func(keyHash string) {
			t.Helper()
			_, err := sqlDB.ExecContext(ctx, `
INSERT INTO idempotency_records (scope, idempotency_key_hash, request_fingerprint, status, expires_at)
VALUES ('phase4-handoff', $1, 'fp', 'succeeded', NOW() - INTERVAL '1 hour')
`, keyHash)
			require.NoError(t, err)
		}
		countExpiredIdempotency := func(keyHash string) int {
			t.Helper()
			var cnt int
			require.NoError(t, sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM idempotency_records WHERE scope='phase4-handoff' AND idempotency_key_hash=$1`, keyHash).Scan(&cnt))
			return cnt
		}

		httpClient := &http.Client{
			Timeout:   2 * time.Second,
			Transport: &http.Transport{DisableKeepAlives: true},
		}
		workerHealthAddr, _ := reserveFreeLoopbackAddr(t)

		// --- Stage 1: Baseline --mode=all owns migrated shared jobs ---
		all1Addr, all1Port := reserveFreeLoopbackAddr(t)
		all1Cfg := writePhase4IntegrationConfig(t, workDir, "stage1-all.yaml", "all", all1Port, workerHealthAddr, pgHost, pgPort, redisHost, redisPort, 15)
		all1Cmd, all1Out := startSub2APIProcess(t, bin, workDir, all1Cfg, "--mode=all")
		all1Stopped := false
		t.Cleanup(func() {
			if !all1Stopped && all1Cmd.Process != nil {
				_ = all1Cmd.Process.Kill()
				_ = all1Cmd.Wait()
			}
		})
		if !assert.Eventually(t, func() bool {
			resp, err := httpClient.Get("http://" + all1Addr + "/health")
			if err != nil {
				return false
			}
			_ = resp.Body.Close()
			return resp.StatusCode == http.StatusOK
		}, 20*time.Second, 200*time.Millisecond) {
			t.Fatalf("stage1 all /health did not become 200; output:\n%s", all1Out.String())
		}

		insertExpiredIdempotency("stage1-all-record")
		if !assert.Eventually(t, func() bool {
			return countExpiredIdempotency("stage1-all-record") == 0
		}, 10*time.Second, 150*time.Millisecond) {
			t.Fatalf("stage1 all failed to clean expired idempotency record; output:\n%s", all1Out.String())
		}

		// --- Stage 2: Bring up --mode=worker alongside all, stop all, bring up --mode=gateway ---
		gwHTTPAddr, gwHTTPPort := reserveFreeLoopbackAddr(t)
		workerCfg := writePhase4IntegrationConfig(t, workDir, "stage2-worker.yaml", "worker", gwHTTPPort, workerHealthAddr, pgHost, pgPort, redisHost, redisPort, 15)
		gwCfg := writePhase4IntegrationConfig(t, workDir, "stage2-gateway.yaml", "gateway", gwHTTPPort, workerHealthAddr, pgHost, pgPort, redisHost, redisPort, 15)

		workerCmd, workerOut := startSub2APIProcess(t, bin, workDir, workerCfg, "--mode=worker")
		workerStopped := false
		t.Cleanup(func() {
			if !workerStopped && workerCmd.Process != nil {
				_ = workerCmd.Process.Kill()
				_ = workerCmd.Wait()
			}
		})

		if !assert.Eventually(t, func() bool {
			resp, err := httpClient.Get("http://" + workerHealthAddr + "/internal/readyz")
			if err != nil {
				return false
			}
			_ = resp.Body.Close()
			return resp.StatusCode == http.StatusOK
		}, 15*time.Second, 150*time.Millisecond) {
			t.Fatalf("stage2 worker /internal/readyz did not become 200; output:\n%s", workerOut.String())
		}

		liveResp, err := httpClient.Get("http://" + workerHealthAddr + "/internal/livez")
		require.NoError(t, err)
		_ = liveResp.Body.Close()
		require.Equal(t, http.StatusOK, liveResp.StatusCode)

		// Gracefully retire stage1 all -> worker owns migrated jobs while gateway serves HTTP.
		stopProcessWithSIGTERM(t, all1Cmd, all1Out)
		all1Stopped = true

		gwCmd, gwOut := startSub2APIProcess(t, bin, workDir, gwCfg, "--mode=gateway")
		gwStopped := false
		t.Cleanup(func() {
			if !gwStopped && gwCmd.Process != nil {
				_ = gwCmd.Process.Kill()
				_ = gwCmd.Wait()
			}
		})

		if !assert.Eventually(t, func() bool {
			resp, err := httpClient.Get("http://" + gwHTTPAddr + "/health")
			if err != nil {
				return false
			}
			_ = resp.Body.Close()
			return resp.StatusCode == http.StatusOK
		}, 20*time.Second, 200*time.Millisecond) {
			t.Fatalf("stage2 gateway /health did not become 200; output:\n%s", gwOut.String())
		}

		// Acquire a live concurrency slot under the shared 15m contract, pair it with an already-expired
		// slot on the same account, and set its active-index score <= now so Worker's real periodic
		// concurrency-slot-cleanup sweep ACTUALLY visits account 8888, prunes only the expired slot,
		// refreshes the active index > now, and preserves Gateway's live slot.
		gwCache := repository.NewConcurrencyCache(rdb, 15, 30)
		ok, err := gwCache.AcquireAccountSlot(ctx, 8888, 5, "gateway-live-req-1")
		require.NoError(t, err)
		require.True(t, ok)

		redisNow, err := rdb.Time(ctx).Result()
		require.NoError(t, err)
		nowSec := redisNow.Unix()
		require.NoError(t, rdb.ZAdd(ctx, "concurrency:account:8888", redis.Z{
			Score:  float64(nowSec - 1000), // older than 15m (900s) writerTTL
			Member: "gateway-expired-req-0",
		}).Err())
		require.NoError(t, rdb.HSet(ctx, "concurrency:account:8888:exp", "gateway-expired-req-0", 900).Err())
		require.NoError(t, rdb.ZAdd(ctx, "concurrency:account:active_index", redis.Z{
			Score:  float64(nowSec - 1),
			Member: "8888",
		}).Err())

		// Prove Worker took over DB cleanup ownership while Gateway stays in gateway mode.
		insertExpiredIdempotency("stage2-worker-record")
		if !assert.Eventually(t, func() bool {
			return countExpiredIdempotency("stage2-worker-record") == 0
		}, 10*time.Second, 150*time.Millisecond) {
			t.Fatalf("stage2 worker did not clean expired idempotency record; worker output:\n%s", workerOut.String())
		}

		// Verify /internal/worker-status shows all 7 jobs running and real ticks progressing.
		if !assert.Eventually(t, func() bool {
			resp, err := httpClient.Get("http://" + workerHealthAddr + "/internal/worker-status")
			if err != nil {
				return false
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				return false
			}
			var status workerStatusPayload
			if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
				return false
			}
			if status.Mode != "worker" || !status.Ready || !status.SharedWorkAllowed {
				return false
			}
			outcomes := make(map[string]string, len(status.Jobs))
			for _, j := range status.Jobs {
				if j.LastTickAt != nil {
					outcomes[j.ID] = j.LastOutcome
				}
			}
			return outcomes["concurrency-slot-cleanup"] == "success" &&
				outcomes["user-msg-queue-cleanup"] == "success" &&
				outcomes["account-expiry"] == "success" &&
				outcomes["idempotency-cleanup"] == "success" &&
				outcomes["proxy-expiry"] == "success" &&
				outcomes["openai-codex-version-sync"] == "skipped_recent" &&
				outcomes["claude-code-version-sync"] == "skipped_recent"
		}, 15*time.Second, 200*time.Millisecond) {
			t.Fatalf("stage2 worker jobs did not progress expected ticks; worker output:\n%s", workerOut.String())
		}

		// Wait until Worker's real periodic concurrency-slot-cleanup sweep prunes gateway-expired-req-0,
		// preserves gateway-live-req-1, AND advances account 8888's active index score > now in the same
		// Eventually predicate so separate Redis steps never cause a transient assertion race (L-1).
		if !assert.Eventually(t, func() bool {
			members, err := rdb.ZRange(ctx, "concurrency:account:8888", 0, -1).Result()
			if err != nil || len(members) != 1 || members[0] != "gateway-live-req-1" {
				return false
			}
			score, err := rdb.ZScore(ctx, "concurrency:account:active_index", "8888").Result()
			if err != nil {
				return false
			}
			return int64(score) > nowSec
		}, 15*time.Second, 200*time.Millisecond) {
			members, _ := rdb.ZRange(ctx, "concurrency:account:8888", 0, -1).Result()
			score, scoreErr := rdb.ZScore(ctx, "concurrency:account:active_index", "8888").Result()
			t.Fatalf("stage2 worker concurrency-slot-cleanup did not sweep expired slot + refresh index while preserving live slot; members=%v, score=%v (err=%v), worker output:\n%s", members, score, scoreErr, workerOut.String())
		}

		cur, err := gwCache.GetAccountConcurrency(ctx, 8888)
		require.NoError(t, err)
		require.Equal(t, 1, cur, "Worker cleanup must preserve Gateway's live concurrency slot")

		// --- Stage 3: Safe rollback per design/runbook: stop Worker first, then switch Gateway back to fixed --mode=all ---
		stopProcessWithSIGTERM(t, workerCmd, workerOut)
		workerStopped = true
		stopProcessWithSIGTERM(t, gwCmd, gwOut)
		gwStopped = true

		all2Addr, all2Port := reserveFreeLoopbackAddr(t)
		all2Cfg := writePhase4IntegrationConfig(t, workDir, "stage3-all-rollback.yaml", "all", all2Port, workerHealthAddr, pgHost, pgPort, redisHost, redisPort, 15)
		all2Cmd, all2Out := startSub2APIProcess(t, bin, workDir, all2Cfg, "--mode=all")
		all2Stopped := false
		t.Cleanup(func() {
			if !all2Stopped && all2Cmd.Process != nil {
				_ = all2Cmd.Process.Kill()
				_ = all2Cmd.Wait()
			}
		})
		if !assert.Eventually(t, func() bool {
			resp, err := httpClient.Get("http://" + all2Addr + "/health")
			if err != nil {
				return false
			}
			_ = resp.Body.Close()
			return resp.StatusCode == http.StatusOK
		}, 20*time.Second, 200*time.Millisecond) {
			t.Fatalf("stage3 all rollback /health did not become 200; output:\n%s", all2Out.String())
		}

		// Prove rolled-back fixed --mode=all reclaims DB cleanup ownership cleanly.
		insertExpiredIdempotency("stage3-all-rollback-record")
		if !assert.Eventually(t, func() bool {
			return countExpiredIdempotency("stage3-all-rollback-record") == 0
		}, 10*time.Second, 150*time.Millisecond) {
			t.Fatalf("stage3 rolled-back all did not reclaim idempotency cleanup; output:\n%s", all2Out.String())
		}

		stopProcessWithSIGTERM(t, all2Cmd, all2Out)
		all2Stopped = true
	})
}

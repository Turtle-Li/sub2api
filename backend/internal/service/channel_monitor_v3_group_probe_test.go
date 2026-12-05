package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func probeTimingPtr(value int64) *int64 { return &value }

type monitorV3GroupsFake map[int64]Group

func (g monitorV3GroupsFake) GetByID(_ context.Context, id int64) (*Group, error) {
	group, ok := g[id]
	if !ok {
		return nil, ErrGroupNotFound
	}
	copyGroup := group
	return &copyGroup, nil
}

type groupProbeRepoFake struct {
	ChannelMonitorV3Repository
	mu           sync.Mutex
	claims       map[time.Time]map[int64]bool
	results      []ChannelMonitorV3GroupProbeResult
	queried      []int64
	progress     []ChannelMonitorV3GroupProbeResult
	failProgress bool
}

func (r *groupProbeRepoFake) ClaimGroupProbe(_ context.Context, target ChannelMonitorV3GroupProbeTarget, slot time.Time) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.claims == nil {
		r.claims = map[time.Time]map[int64]bool{}
	}
	if r.claims[slot] == nil {
		r.claims[slot] = map[int64]bool{}
	}
	if r.claims[slot][target.GroupID] {
		return 0, nil
	}
	r.claims[slot][target.GroupID] = true
	return int64(len(r.results) + 1), nil
}

func (r *groupProbeRepoFake) FinishGroupProbe(_ context.Context, p ChannelMonitorV3GroupProbeResult) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.results = append(r.results, p)
	return nil
}

func (r *groupProbeRepoFake) RecordGroupProbeAttempt(_ context.Context, p ChannelMonitorV3GroupProbeResult) error {
	if r.failProgress {
		return errors.New("progress unavailable")
	}
	r.progress = append(r.progress, p)
	return nil
}

func (r *groupProbeRepoFake) GroupProbes(_ context.Context, ids []int64, from, to time.Time) ([]ChannelMonitorV3GroupProbeResult, error) {
	r.queried = append([]int64(nil), ids...)
	out := []ChannelMonitorV3GroupProbeResult{}
	for _, p := range r.results {
		for _, id := range ids {
			if p.GroupID == id && !p.Slot.Before(from) && p.Slot.Before(to) {
				out = append(out, p)
				break
			}
		}
	}
	return out, nil
}

func (*groupProbeRepoFake) PruneGroupProbes(context.Context, time.Time) error { return nil }

type groupProbeRuntime struct{ enabled bool }

func (r groupProbeRuntime) GetChannelMonitorRuntime(context.Context) ChannelMonitorRuntime {
	return ChannelMonitorRuntime{Enabled: r.enabled, Mode: ChannelMonitorModeV3}
}

type groupProbeExec struct {
	calls  int
	cancel context.CancelFunc
	steps  []ChannelMonitorV3GroupProbeResult
	after  func()
}

func (e *groupProbeExec) Check(_ context.Context, _ *Group, _ string) ChannelMonitorV3GroupProbeResult {
	e.calls++
	if e.cancel != nil {
		e.cancel()
	}
	if e.after != nil {
		e.after()
	}
	if len(e.steps) >= e.calls {
		return e.steps[e.calls-1]
	}
	return ChannelMonitorV3GroupProbeResult{Outcome: "success"}
}

func storeTestExtProbeConfig(ext *ExtMonitorV3, cfg *ChannelMonitorV3Config) {
	if cfg == nil {
		ext.probeConfig.Store(nil)
		return
	}
	cloned := *cfg
	cloned.GroupProbe.Groups = append([]ChannelMonitorV3GroupProbeTarget(nil), cfg.GroupProbe.Groups...)
	ext.probeConfig.Store(&extMonitorProbeSnapshot{revision: 1, receivedAt: time.Now(), config: cloned})
}

func groupProbeFixture() (*groupProbeRepoFake, *ChannelMonitorV3GroupProber, *groupProbeExec, *ChannelMonitorV3Config) {
	cfg := &ChannelMonitorV3Config{
		PublicEnabled: true,
		GroupProbe: ChannelMonitorV3GroupProbeConfig{
			Enabled: true,
			Groups:  []ChannelMonitorV3GroupProbeTarget{{GroupID: 4, Model: "gpt-mini", Enabled: true}},
		},
	}
	repo := &groupProbeRepoFake{}
	exec := &groupProbeExec{}
	ext := &ExtMonitorV3{state: "ext", now: time.Now}
	storeTestExtProbeConfig(ext, cfg)
	p := &ChannelMonitorV3GroupProber{
		ext:      ext,
		probes:   repo,
		groups:   monitorV3GroupsFake{4: {ID: 4, Platform: PlatformOpenAI, Status: StatusActive}},
		settings: groupProbeRuntime{true},
		executor: exec,
	}
	return repo, p, exec, cfg
}

func TestChannelMonitorV3GroupProbeRecoversWithinThreeAttempts(t *testing.T) {
	// Given a transient failure followed by a successful provider receipt.
	repo, p, exec, _ := groupProbeFixture()
	failedTTFT, successfulTTFT := int64(100), int64(1200)
	exec.steps = []ChannelMonitorV3GroupProbeResult{
		{Outcome: "failure", Category: "upstream_error", FirstTokenMs: &failedTTFT, LatencyMs: 500, InputTokens: 20, OutputTokens: 2, CacheInputTokens: probeTimingPtr(20), CacheReadTokens: probeTimingPtr(19)},
		{Outcome: "success", FirstTokenMs: &successfulTTFT, LatencyMs: 4500, InputTokens: 30, OutputTokens: 3, CacheInputTokens: probeTimingPtr(30), CacheReadTokens: probeTimingPtr(25)},
	}
	// When one scheduled slot is processed.
	p.RunDue(context.Background(), time.Now())
	// Then only the final success is published and both receipts are retained.
	require.Equal(t, 2, exec.calls)
	require.Len(t, repo.results, 1)
	require.Equal(t, "success", repo.results[0].Outcome)
	require.Equal(t, &successfulTTFT, repo.results[0].FirstTokenMs, "timing belongs only to the final successful attempt")
	require.EqualValues(t, 4500, repo.results[0].LatencyMs)
	require.EqualValues(t, 50, repo.results[0].InputTokens)
	require.Equal(t, probeTimingPtr(30), repo.results[0].CacheInputTokens, "cache uses only the final successful receipt")
	require.Equal(t, probeTimingPtr(25), repo.results[0].CacheReadTokens)
	require.EqualValues(t, 5, repo.results[0].OutputTokens)
	require.Equal(t, 2, repo.results[0].AttemptCount)
	require.Len(t, repo.progress, 2)
	require.EqualValues(t, 20, repo.progress[0].InputTokens)
	require.EqualValues(t, 50, repo.progress[1].InputTokens)
}

func TestChannelMonitorV3GroupProbeRecoveryDoesNotReuseFailedTiming(t *testing.T) {
	// Given a failed receipt with timing followed by success without native TTFT.
	repo, p, exec, _ := groupProbeFixture()
	failedTTFT := int64(100)
	exec.steps = []ChannelMonitorV3GroupProbeResult{
		{Outcome: "failure", FirstTokenMs: &failedTTFT, CacheInputTokens: probeTimingPtr(20), CacheReadTokens: probeTimingPtr(19)}, {Outcome: "success", LatencyMs: 4500},
	}
	// When the slot is finalized, unknown native timing stays unknown.
	p.RunDue(context.Background(), time.Now())
	require.Len(t, repo.results, 1)
	require.Nil(t, repo.results[0].FirstTokenMs)
	require.Nil(t, repo.results[0].CacheInputTokens)
	require.Nil(t, repo.results[0].CacheReadTokens, "a retry cannot inherit the failed attempt's cache")
	require.EqualValues(t, 4500, repo.results[0].LatencyMs)
}

func TestChannelMonitorV3GroupProbeFailsOnlyAfterThreeAttempts(t *testing.T) {
	// Given a provider that fails every attempt.
	repo, p, exec, _ := groupProbeFixture()
	exec.steps = []ChannelMonitorV3GroupProbeResult{
		{Outcome: "failure", InputTokens: 10}, {Outcome: "failure", InputTokens: 20}, {Outcome: "failure", InputTokens: 30},
	}
	// When the same scheduled slot is visited twice.
	now := time.Now()
	p.RunDue(context.Background(), now)
	p.RunDue(context.Background(), now)
	// Then three attempts share one claim and yield one final failure.
	require.Equal(t, 3, exec.calls)
	require.Len(t, repo.results, 1)
	require.Equal(t, "failure", repo.results[0].Outcome)
	require.EqualValues(t, 60, repo.results[0].InputTokens)
	require.Equal(t, 3, repo.results[0].AttemptCount)
}

func TestChannelMonitorV3GroupProbeRetryDelayWaitsOutSchedulerCooldown(t *testing.T) {
	// Given the production retry policy.
	_, p, _, _ := groupProbeFixture()
	// Then a scheduler cooldown waits past the default 429 fallback cooldown,
	// while any other failure keeps the tight retry.
	require.Equal(t, channelMonitorV3ProbeCooldownRetryWait, p.retryDelay("no_available_account"))
	require.Equal(t, channelMonitorV3ProbeRetryBaseDelay, p.retryDelay("upstream_error"))
	require.Equal(t, channelMonitorV3ProbeRetryBaseDelay, p.retryDelay(""))
}

func TestChannelMonitorV3GroupProbeRecoversAfterSchedulerCooldown(t *testing.T) {
	// Given a group whose only account cools down after an upstream 429, so the
	// next attempt cannot select any account.
	repo, p, exec, _ := groupProbeFixture()
	p.retryBase, p.retryCooldown = time.Millisecond, 2*time.Millisecond
	exec.steps = []ChannelMonitorV3GroupProbeResult{
		{Outcome: "failure", Category: "no_available_account", LatencyMs: 160},
		{Outcome: "success", LatencyMs: 900, InputTokens: 12, OutputTokens: 2},
	}
	// When one scheduled slot is processed.
	p.RunDue(context.Background(), time.Now())
	// Then the probe spends the cooldown and publishes the recovered slot
	// instead of a false availability failure.
	require.Equal(t, 2, exec.calls)
	require.Len(t, repo.results, 1)
	require.Equal(t, "success", repo.results[0].Outcome)
	require.Equal(t, 2, repo.results[0].AttemptCount)
}

func TestChannelMonitorV3GroupProbeStopsWhenProgressCannotBeSaved(t *testing.T) {
	// Given a failed attempt whose consumption receipt cannot be saved.
	repo, p, exec, _ := groupProbeFixture()
	repo.failProgress = true
	exec.steps = []ChannelMonitorV3GroupProbeResult{{Outcome: "failure", InputTokens: 17}}
	// When the scheduled slot is checked.
	p.RunDue(context.Background(), time.Now())
	// Then spending stops; finalization can retain the receipt as unknown status.
	require.Equal(t, 1, exec.calls)
	require.Len(t, repo.results, 1)
	require.Equal(t, "cancelled", repo.results[0].Outcome)
	require.EqualValues(t, 17, repo.results[0].InputTokens)
}

func TestChannelMonitorV3GroupProbeRetainsMissingUsageAcrossRecovery(t *testing.T) {
	// Given a failed attempt without a receipt and two subsequent attempts.
	repo, p, exec, _ := groupProbeFixture()
	exec.steps = []ChannelMonitorV3GroupProbeResult{
		{Outcome: "failure"}, {Outcome: "failure", InputTokens: 10}, {Outcome: "success", InputTokens: 20},
	}
	// When the scheduled slot is checked.
	p.RunDue(context.Background(), time.Now())
	// Then the recovered status does not erase unknown consumption.
	require.Len(t, repo.results, 1)
	require.Equal(t, "success", repo.results[0].Outcome)
	require.Equal(t, 3, repo.results[0].AttemptCount)
	require.Equal(t, 1, repo.results[0].MissingUsageAttempts)
	require.EqualValues(t, 30, repo.results[0].InputTokens)
}

func TestChannelMonitorV3GroupProbeWithdrawalStopsRetries(t *testing.T) {
	// Given an operator disabling checks during a failed attempt.
	repo, p, exec, cfg := groupProbeFixture()
	exec.steps = []ChannelMonitorV3GroupProbeResult{{Outcome: "failure", InputTokens: 17}}
	exec.after = func() {
		cfg.GroupProbe.Enabled = false
		storeTestExtProbeConfig(p.ext, cfg)
	}
	// When the slot is checked.
	p.RunDue(context.Background(), time.Now())
	// Then no retry is sent, consumption remains recorded and status is unknown.
	require.Equal(t, 1, exec.calls)
	require.Len(t, repo.results, 1)
	require.Equal(t, "cancelled", repo.results[0].Outcome)
	require.EqualValues(t, 17, repo.results[0].InputTokens)
}

func TestChannelMonitorV3GroupProbeClaimsAtMostOneAttempt(t *testing.T) {
	repo, p, exec, cfg := groupProbeFixture()
	now := time.Date(2026, 11, 7, 2, 12, 0, 0, time.UTC)
	p.RunDue(context.Background(), now)
	p.RunDue(context.Background(), now.Add(time.Minute))
	require.Equal(t, 1, exec.calls)
	require.Len(t, repo.results, 1)
	p.RunDue(context.Background(), now.Add(10*time.Minute))
	require.Equal(t, 2, exec.calls)
	cfg.GroupProbe.Enabled = false
	storeTestExtProbeConfig(p.ext, cfg)
	p.RunDue(context.Background(), now.Add(20*time.Minute))
	require.Equal(t, 2, exec.calls)
	cfg.GroupProbe.Enabled = true
	storeTestExtProbeConfig(p.ext, nil)
	p.RunDue(context.Background(), now.Add(30*time.Minute))
	require.Equal(t, 2, exec.calls)
}

func TestChannelMonitorV3GroupProbeShutdownIsUnknown(t *testing.T) {
	repo, p, exec, _ := groupProbeFixture()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	exec.cancel = cancel
	p.RunDue(ctx, time.Now())
	require.Len(t, repo.results, 1)
	require.Equal(t, "cancelled", repo.results[0].Outcome)
}

func TestChannelMonitorV3GroupProbeMinimalPayloadAndResponseValidation(t *testing.T) {
	claude := channelMonitorV3ProbeBody(PlatformAnthropic, "claude-haiku")
	require.Equal(t, int64(1), gjson.GetBytes(claude, "max_tokens").Int())
	openai := channelMonitorV3ProbeBody(PlatformOpenAI, "gpt-mini")
	require.Equal(t, int64(16), gjson.GetBytes(openai, "max_completion_tokens").Int())
	require.False(t, gjson.GetBytes(openai, "tools").Exists())
	for _, body := range []string{
		`data: {"choices":[{"delta":{"content":"1"}}]}` + "\n" + `data: {"choices":[{"finish_reason":"length"}]}`,
		`data: {"choices":[{"delta":{"reasoning_content":"reasoning"}}]}` + "\n" + `data: {"choices":[{"finish_reason":"length"}]}`,
		`data: {"type":"content_block_delta","delta":{"text":"1"}}` + "\n" + `data: {"type":"message_stop"}`,
	} {
		require.True(t, channelMonitorV3ProbeResponseOK([]byte(body)), body)
	}
	for _, body := range []string{"", `data: [DONE]`, `data: {"choices":[{"delta":{"content":"1"}}]}`,
		`data: {"choices":[{"delta":{"reasoning_content":"reasoning"}}]}` + "\n" + `data: [DONE]`,
		`data: {"choices":[{"delta":{"reasoning_content":"reasoning"}}]}` + "\n" + `data: {"error":{"type":"upstream_error"}}` + "\n" + `data: {"choices":[{"finish_reason":"length"}]}`,
		`data: {"type":"response.output_text.delta","delta":"1"}` + "\n" + `data: {"type":"response.failed"}`,
	} {
		require.False(t, channelMonitorV3ProbeResponseOK([]byte(body)), body)
	}
}

func TestChannelMonitorV3GroupProbeConfigurationBoundaries(t *testing.T) {
	_, p, _, _ := groupProbeFixture()
	svc := NewChannelMonitorV3Service(nil, p.groups)
	noPrev := func(context.Context) (*ChannelMonitorV3Config, error) { return nil, nil }
	valid := ChannelMonitorV3GroupProbeConfig{Enabled: true, Groups: []ChannelMonitorV3GroupProbeTarget{{GroupID: 4, Model: "gpt-mini", Enabled: true}}}
	require.NoError(t, svc.validateGroupProbesWithPrevious(context.Background(), &valid, noPrev))
	valid.Groups[0].Model = "gpt-image-2"
	require.Error(t, svc.validateGroupProbesWithPrevious(context.Background(), &valid, noPrev))
	valid.Groups[0].Model = "gpt-mini"
	valid.Groups = append(valid.Groups, valid.Groups[0])
	require.Error(t, svc.validateGroupProbesWithPrevious(context.Background(), &valid, noPrev))
	valid.Groups = valid.Groups[:1]
	valid.Enabled = false
	valid.Groups[0].GroupID = 999
	require.NoError(t, svc.validateGroupProbesWithPrevious(context.Background(), &valid, noPrev), "turning the global switch off must remain possible after group removal")
}

func TestChannelMonitorV3ProbeNotificationTargetFence(t *testing.T) {
	_, _, _, cfg := groupProbeFixture()
	require.True(t, channelMonitorV3ProbeTargetEnabled(cfg, 4, "gpt-mini"))
	require.False(t, channelMonitorV3ProbeTargetEnabled(cfg, 4, "other-model"))
	cfg.GroupProbe.Groups[0].Enabled = false
	require.False(t, channelMonitorV3ProbeTargetEnabled(cfg, 4, "gpt-mini"))
}

func TestChannelMonitorV3ProbeFailureAndRecoveryEmail(t *testing.T) {
	runtimegate.SetProcessActive(true)
	t.Cleanup(func() { runtimegate.SetProcessActive(true) })
	ctx := context.Background()
	smtp := startNotificationEmailTestSMTPServer(t)
	settings := newNotificationEmailMemorySettingRepo()
	require.NoError(t, settings.SetMultiple(ctx, smtp.settings()))
	cfg := defaultOpsEmailNotificationConfig()
	cfg.Alert.Enabled, cfg.Alert.IncludeResolvedAlerts, cfg.Alert.MinSeverity = true, true, "warning"
	cfg.Alert.Recipients = []string{"operator@example.test"}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, settings.Set(ctx, SettingKeyOpsEmailNotificationConfig, string(raw)))
	repo, p, _, _ := groupProbeFixture()
	p.ops = &OpsService{settingRepo: settings}
	p.email = NewNotificationEmailService(settings, NewEmailService(settings, nil))
	p.emailLimiter = newSlidingWindowLimiter(0, time.Hour)
	slot := time.Now().UTC().Truncate(ChannelMonitorV3ProbeInterval)
	failure := ChannelMonitorV3GroupProbeResult{GroupID: 4, Model: "gpt-mini", Slot: slot, Outcome: "failure"}
	p.notify(ctx, failure)
	require.EqualValues(t, 1, smtp.messageCount())
	p.notify(ctx, failure)
	require.EqualValues(t, 1, smtp.messageCount(), "the same group/outcome/hour must not send twice")
	repo.results = append(repo.results, failure)
	recovery := failure
	recovery.Slot, recovery.Outcome = slot.Add(ChannelMonitorV3ProbeInterval), "success"
	p.notify(ctx, recovery)
	require.EqualValues(t, 2, smtp.messageCount(), "a successful check after failure sends the existing recovery notice")
}

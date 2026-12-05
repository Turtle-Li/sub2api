package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type sharedProbeRepoFake struct {
	*groupProbeRepoFake
	pools   map[int64][]int64
	poolErr error
}

func (r *sharedProbeRepoFake) GroupProbePools(context.Context, []int64) (map[int64][]int64, error) {
	return r.pools, r.poolErr
}

func sharedProbeFixture() (*sharedProbeRepoFake, *ChannelMonitorV3Service, *ChannelMonitorV3Config) {
	r, _, _, cfg := groupProbeFixture()
	listed := true
	cfg.GroupProbe.Groups = []ChannelMonitorV3GroupProbeTarget{
		{GroupID: 4, Model: "deepseek-small", Enabled: true, Listed: &listed, DisplayName: "Upstream check"},
		{GroupID: 5, Model: "kimi-saved", Listed: &listed, SourceGroupID: 4},
	}
	repo := &sharedProbeRepoFake{groupProbeRepoFake: r, pools: map[int64][]int64{4: {246}, 5: {246}}}
	s := NewChannelMonitorV3Service(repo, monitorV3GroupsFake{
		4: {ID: 4, Name: "DeepSeek", Platform: PlatformDeepseek, Status: StatusActive},
		5: {ID: 5, Name: "Kimi", Platform: PlatformKimi, Status: StatusActive},
	})
	return repo, s, cfg
}

func TestChannelMonitorV3SharedProbeRunnerNeverSubmitsFollower(t *testing.T) {
	r, p, exec, cfg := groupProbeFixture()
	// A malformed configuration still cannot start a follower's independent check.
	for id := int64(5); id < 17; id++ {
		cfg.GroupProbe.Groups = append(cfg.GroupProbe.Groups, ChannelMonitorV3GroupProbeTarget{GroupID: id, Model: "retained", Enabled: true, SourceGroupID: 4})
	}
	storeTestExtProbeConfig(p.ext, cfg)
	p.groups = monitorV3GroupsFake{4: {ID: 4, Platform: PlatformOpenAI, Status: StatusActive}, 5: {ID: 5, Platform: PlatformKimi, Status: StatusActive}}
	p.RunDue(context.Background(), time.Now())
	require.Equal(t, 1, exec.calls)
	require.Len(t, r.results, 1)
	require.Equal(t, int64(4), r.results[0].GroupID)
}

func TestChannelMonitorV3SharedProbeConfigAcceptsMatchingPools(t *testing.T) {
	_, s, cfg := sharedProbeFixture()
	prev := func(context.Context) (*ChannelMonitorV3Config, error) { return cfg, nil }
	require.NoError(t, s.validateGroupProbesWithPrevious(context.Background(), &cfg.GroupProbe, prev))
	require.Equal(t, "kimi-saved", cfg.GroupProbe.Groups[1].Model)
	require.False(t, cfg.GroupProbe.Groups[1].Enabled)
}

func TestChannelMonitorV3SharedProbeRemovedReferenceCannotBlockSave(t *testing.T) {
	_, s, cfg := sharedProbeFixture()
	hidden := false
	cfg.GroupProbe.Groups[1].Listed = &hidden
	cfg.GroupProbe.Groups[0].SourceGroupID = 6
	cfg.GroupProbe.Groups[0].Enabled = false
	cfg.GroupProbe.Groups = append(cfg.GroupProbe.Groups, ChannelMonitorV3GroupProbeTarget{GroupID: 6, Enabled: false})
	prev := func(context.Context) (*ChannelMonitorV3Config, error) { return cfg, nil }
	require.NoError(t, s.validateGroupProbesWithPrevious(context.Background(), &cfg.GroupProbe, prev))
}

func TestChannelMonitorV3SharedProbeRetainsRevokedBindingWithoutBlockingSave(t *testing.T) {
	r, s, cfg := sharedProbeFixture()
	r.pools[5] = []int64{247}
	input := cfg.GroupProbe
	input.Groups = append([]ChannelMonitorV3GroupProbeTarget(nil), input.Groups...)
	input.Groups[1].DisplayName = "Renamed"
	prev := func(context.Context) (*ChannelMonitorV3Config, error) { return cfg, nil }
	require.NoError(t, s.validateGroupProbesWithPrevious(context.Background(), &input, prev))
}

func TestChannelMonitorV3SharedProbeReactivationRechecksPools(t *testing.T) {
	for _, paused := range []string{"master", "source", "follower"} {
		t.Run(paused, func(t *testing.T) {
			r, s, cfg := sharedProbeFixture()
			input := cfg.GroupProbe
			input.Groups = append([]ChannelMonitorV3GroupProbeTarget(nil), input.Groups...)
			r.pools[5] = nil
			switch paused {
			case "master":
				cfg.GroupProbe.Enabled = false
			case "source":
				cfg.GroupProbe.Groups[0].Enabled = false
			case "follower":
				hidden := false
				cfg.GroupProbe.Groups[1].Listed = &hidden
			}
			prev := func(context.Context) (*ChannelMonitorV3Config, error) { return cfg, nil }
			require.Error(t, s.validateGroupProbesWithPrevious(context.Background(), &input, prev))
		})
	}
}

func TestChannelMonitorV3SharedProbeConfigRejectsInvalidReferences(t *testing.T) {
	for _, name := range []string{"self", "chain", "missing", "different pool", "also independent", "negative"} {
		t.Run(name, func(t *testing.T) {
			r, s, cfg := sharedProbeFixture()
			input := cfg.GroupProbe
			input.Groups = append([]ChannelMonitorV3GroupProbeTarget(nil), input.Groups...)
			cfg.GroupProbe.Groups[1].SourceGroupID = 0
			switch name {
			case "self":
				input.Groups[1].SourceGroupID = 5
			case "chain":
				input.Groups[0].SourceGroupID = 5
				input.Groups[0].Enabled = false
			case "missing":
				input.Groups[1].SourceGroupID = 99
			case "different pool":
				r.pools[5] = []int64{247}
			case "also independent":
				input.Groups[1].Enabled = true
			case "negative":
				input.Groups[1].SourceGroupID = -1
			}
			prev := func(context.Context) (*ChannelMonitorV3Config, error) { return cfg, nil }
			require.Error(t, s.validateGroupProbesWithPrevious(context.Background(), &input, prev))
		})
	}
}

func TestChannelMonitorV3SharedProbeCannotContinueOldIndependentRetry(t *testing.T) {
	r, p, exec, cfg := groupProbeFixture()
	exec.steps = []ChannelMonitorV3GroupProbeResult{{Outcome: "failure", Category: "upstream_error"}}
	exec.after = func() {
		cfg.GroupProbe.Groups[0].SourceGroupID = 99
		storeTestExtProbeConfig(p.ext, cfg)
	}
	p.RunDue(context.Background(), time.Now())
	require.Equal(t, 1, exec.calls, "a changed source invalidates the retry snapshot even before other flags change")
	require.Equal(t, "cancelled", r.results[0].Outcome)
}

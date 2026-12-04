package monitorv3

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSustainedIncidentDoesNotEndUntilRecoveryIsObserved(t *testing.T) {
	first := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cells := []*ChannelMonitorV3Cell{{Start: first, Status: "down"}, {Start: first.Add(5 * time.Minute), Status: "down"}, nil}
	all := channelMonitorV3RunsFromCells(ChannelMonitorV3Component{}, cells, 5*time.Minute, first.Add(20*time.Minute), true)
	require.Len(t, all, 1)
	require.Nil(t, all[0].EndedAt)
	cells = append(cells, &ChannelMonitorV3Cell{Start: first.Add(15 * time.Minute), Status: "operational"})
	all = channelMonitorV3RunsFromCells(ChannelMonitorV3Component{}, cells, 5*time.Minute, first.Add(20*time.Minute), false)
	require.Len(t, all, 1)
	require.Equal(t, *all[0].EndedAt, cells[3].Start)
}

func TestOpenAIScoringKeepsFaultsSeparateFromDiagnosticErrors(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	cfg := ChannelMonitorV3Config{MinRequests: 1, DownErrorRate: .2, DegradedErrorRate: .05, DegradedTTFTMs: 10000}
	component := ChannelMonitorV3Component{GroupID: 1}
	facts := &ChannelMonitorV3Facts{Metrics: []ChannelMonitorV3Fact{{GroupID: 1, Slot: now, Success: 20, Errors: 20, OpenAIFaults: 1}}, Latency: []ChannelMonitorV3LatencyFact{{GroupID: 1, Slot: now, UpperBound: 30000, Count: 20}}}
	for _, tt := range []struct {
		policy channelMonitorV3ScorePolicy
		status string
	}{{channelMonitorV3Diagnostic, "down"}, {channelMonitorV3OpenAIFaults, "operational"}} {
		a := tt.policy.accumulate(cfg, component, facts, now, 1, time.Minute)
		require.Equal(t, tt.status, tt.policy.cells(cfg, component, a, now, time.Minute, false)[0].Status)
	}
}

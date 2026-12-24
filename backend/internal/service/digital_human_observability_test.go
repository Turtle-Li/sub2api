package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type failingDHObserver struct {
	DigitalHumanVideoJobRepository
	started, release chan struct{}
	done             chan DigitalHumanDispatchPatch
}

func (f *failingDHObserver) UpdateDigitalHumanDispatchTrace(ctx context.Context, _ string, _ int, p DigitalHumanDispatchPatch) error {
	if p.Stage == "preparing" {
		close(f.started)
		select {
		case <-f.release:
		case <-ctx.Done():
		}
		return context.DeadlineExceeded
	}
	f.done <- p
	return nil
}

func TestDigitalHumanObserverDoesNotWaitForStorage(t *testing.T) {
	f := &failingDHObserver{started: make(chan struct{}), release: make(chan struct{}), done: make(chan DigitalHumanDispatchPatch, 1)}
	emit, finish := observeDigitalHumanJob(f, "job")
	emit(DigitalHumanAttemptEvent{Phase: "preparing"})
	select {
	case <-f.started:
	case <-time.After(time.Second):
		t.Fatal("writer did not start")
	}
	emit(DigitalHumanAttemptEvent{Phase: "start", Provider: "modal", At: time.Now()})
	finish()
	close(f.release)
	select {
	case p := <-f.done:
		require.Equal(t, "modal", p.Current.Provider)
	case <-time.After(time.Second):
		t.Fatal("failed write interrupted observation")
	}
}

func TestDigitalHumanFailedAttemptRetainsWorker(t *testing.T) {
	var p DigitalHumanDispatchPatch
	now := time.Now()
	p.apply(DigitalHumanAttemptEvent{Phase: "start", Provider: "colab_l4", At: now, ColdStart: true})
	p.apply(DigitalHumanAttemptEvent{Phase: "submitted", Provider: "colab_l4", At: now.Add(time.Second), WorkerName: "worker1"})
	p.apply(DigitalHumanAttemptEvent{Phase: "failed", Provider: "colab_l4", At: now.Add(2 * time.Second), Code: "TIMEOUT"})
	require.Len(t, p.Trace, 1)
	require.Equal(t, "worker1", p.Current.WorkerName)
	require.True(t, p.Current.ColdStart)
	require.Equal(t, p.Current, p.Trace[0])
	p.apply(DigitalHumanAttemptEvent{Phase: "start", Provider: "modal", At: now.Add(3 * time.Second)})
	require.Empty(t, p.Current.WorkerName)
	require.False(t, p.Current.ColdStart)
}

func TestDigitalHumanConcurrentSegmentTrace(t *testing.T) {
	var p DigitalHumanDispatchPatch
	now := time.Now()
	a, b := 0, 1
	p.apply(DigitalHumanAttemptEvent{Phase: "start", Provider: "colab_big", At: now, SegmentIndex: &a})
	p.apply(DigitalHumanAttemptEvent{Phase: "start", Provider: "colab_big", At: now, SegmentIndex: &b})
	p.apply(DigitalHumanAttemptEvent{Phase: "succeeded", Provider: "colab_big", At: now.Add(time.Second), SegmentIndex: &b, GPUName: "G4"})
	require.Equal(t, "running", p.Stage)
	require.Equal(t, "G4", p.Segment.GPUName)
	require.Empty(t, p.Current.GPUName)
	d := MediaActivityDigitalHumanDispatch{JobID: "job", State: "pending", ActiveProvider: "colab_big", IsSegmented: true, FallbackTrace: p.Trace, Segments: []MediaActivityDigitalHumanSegment{{Index: 0}, {Index: 1, GPUName: "G4"}}}
	require.Equal(t, "job_s00", d.ActiveRequestID())
	d.ApplyLiveStatus(&DigitalHumanColabLiveStatus{GPUName: "A100"}, now)
	require.Equal(t, "A100", d.Segments[0].GPUName)
	require.Equal(t, "G4", d.Segments[1].GPUName)
}

func TestDigitalHumanActivityOperation(t *testing.T) {
	for _, label := range []string{"digital_human", "dh", "7"} {
		op, ok := ParseMediaActivityOp(label)
		require.True(t, ok)
		require.Equal(t, int16(7), op)
		require.Equal(t, "digital_human", MediaActivityOpName(op))
	}
	for _, m := range DigitalHumanModels() {
		e := MediaActivityEntry{Operation: MediaActivityOpVideo, Model: m}
		e.NormalizeVideoOperation()
		require.Equal(t, MediaActivityOpDigitalHuman, e.Operation)
	}
}

func TestEstimateDigitalHumanDuration(t *testing.T) {
	now := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC)
	start := now.Add(-100 * time.Second)
	for _, tc := range []struct {
		tier                      DigitalHumanTier
		provider, gpu, resolution string
		seconds, expected         int
	}{
		{DigitalHumanTierA1, "modal", "", "480p", 7, 475}, {DigitalHumanTierA1, "modal", "NVIDIA L4", "480p", 9, 585},
		{DigitalHumanTierA1, "modal", "", "480p", 16, 970}, {DigitalHumanTierA1, "colab_l4", "NVIDIA L4", "480p", 9, 1230},
		{DigitalHumanTierA1, "colab_l4", "G4", "480p", 9, 915}, {DigitalHumanTierA1, "colab_l4", "A100:highmem", "480p", 9, 690},
		{DigitalHumanTierA1, "colab_l4", "H100", "480p", 9, 555},
		{DigitalHumanTierA1, "runninghub", "", "480p", 9, 465}, {DigitalHumanTierB1Fast, "modal", "", "480p", 7, 300},
		{DigitalHumanTierB1Fast, "colab_big", "A100", "720p", 10, 1088}, {DigitalHumanTierB1, "colab_big", "G4", "1080p", 10, 3138},
		{DigitalHumanTierB1Fast, "runninghub", "", "480p", 7, 166}, {DigitalHumanTierB1Fast, "runninghub", "48GB GPU (plus)", "480p", 10, 193},
	} {
		d := EstimateDigitalHumanDuration(MediaActivityDigitalHumanDispatch{Tier: tc.tier, ActiveProvider: tc.provider, GPUName: tc.gpu, Resolution: tc.resolution, Seconds: tc.seconds, State: "pending", CreatedAt: now.Add(-200 * time.Second), ProviderStartedAt: &start}, now)
		require.Equal(t, tc.expected, d.EstimatedSec, "%+v", tc)
		require.True(t, d.GPUConfirmed)
		require.Equal(t, 100, d.ElapsedSec)
		require.Equal(t, 200, d.TotalElapsedSec)
		require.Equal(t, d.EstimatedMaxSec-100, d.RemainingMaxSec)
	}
	d := MediaActivityDigitalHumanDispatch{Tier: DigitalHumanTierA1, ActiveProvider: "colab_l4", Seconds: 9, Resolution: "480p", CreatedAt: now.Add(-2000 * time.Second), State: "pending"}
	d = EstimateDigitalHumanDuration(d, now)
	require.Equal(t, 552, d.EstimatedMinSec)
	require.Equal(t, 1476, d.EstimatedMaxSec)
	require.Contains(t, d.EstimateBasis, "A100 ~ L4")
	require.True(t, d.Overdue)
	require.Zero(t, d.RemainingMaxSec)
	d.Tier = DigitalHumanTierB1Fast
	d.ActiveProvider = "colab_big"
	d.Seconds = 7
	d.State = "completed"
	d.UpdatedAt = d.CreatedAt.Add(320 * time.Second)
	d = EstimateDigitalHumanDuration(d, now)
	require.Equal(t, 240, d.EstimatedMinSec)
	require.Equal(t, 930, d.EstimatedMaxSec)
	require.Equal(t, 320, d.ElapsedSec)
	require.False(t, d.Overdue)
	require.Zero(t, d.RemainingMaxSec)
	d.Seconds = 120
	d.ActiveProvider = "modal"
	d.IsSegmented = true
	require.Equal(t, 2625, EstimateDigitalHumanDuration(d, now).EstimatedSec)
	d.InputKind = DigitalHumanInputPortraitImage
	require.Equal(t, 3915, EstimateDigitalHumanDuration(d, now).EstimatedSec)
}

func TestEstimateDigitalHumanModalA1OverdueBoundary(t *testing.T) {
	now := time.Now()
	d := MediaActivityDigitalHumanDispatch{Tier: DigitalHumanTierA1, ActiveProvider: "modal", Seconds: 16, CreatedAt: now, State: "pending"}
	d = EstimateDigitalHumanDuration(d, now.Add(1164*time.Second))
	require.Equal(t, 776, d.EstimatedMinSec)
	require.Equal(t, 1164, d.EstimatedMaxSec)
	require.Zero(t, d.RemainingMaxSec)
	require.False(t, d.Overdue)
	require.True(t, EstimateDigitalHumanDuration(d, now.Add(1165*time.Second)).Overdue)
}

func TestDigitalHumanReadOnlyRuntimeProbe(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/digital-human/status" || r.Header.Get("Authorization") != "Bearer local-test" {
			t.Error("unexpected probe")
			w.WriteHeader(403)
			return
		}
		switch r.URL.Query().Get("request_id") {
		case "missing":
			w.WriteHeader(404)
		case "unsupported":
			w.WriteHeader(501)
		case "slow":
			<-r.Context().Done()
		default:
			fmt.Fprint(w, `{"machine":"NVIDIA A100","worker":"w1","cold_start":true,"status":"busy","started_at":"2026-12-25T00:00:00Z"}`)
		}
	}))
	defer srv.Close()
	d := &DigitalHumanDispatcher{cfg: config.DigitalHumanConfig{ColabEnabled: true, ColabBaseURL: srv.URL, ColabToken: "local-test"}}
	for _, id := range []string{"unsafe?q=1", "missing", "unsupported", "slow"} {
		v, err := d.ProbeColabActiveRuntime(t.Context(), id)
		require.NoError(t, err)
		require.Nil(t, v)
	}
	v, err := d.ProbeColabActiveRuntime(t.Context(), "job_s00")
	require.NoError(t, err)
	require.NotNil(t, v)
	require.Equal(t, "NVIDIA A100", v.GPUName)
	require.Equal(t, "w1", v.WorkerName)
	require.True(t, v.ColdStart)
	require.NotNil(t, v.StartedAt)
	require.Equal(t, "busy", v.Stage)
	require.Equal(t, int32(4), calls.Load())
}

func TestDigitalHumanAttemptWaterfall(t *testing.T) {
	c := config.DefaultDigitalHumanConfig()
	c.Enabled = true
	c.B1Providers = []string{"colab_big", "modal", "runninghub"}
	c.ModalMonthlyFreeBudgetUSD = 1000
	d := &DigitalHumanDispatcher{cfg: c, now: time.Now, providers: dhProviders(c), states: map[string]*dhProviderState{}}
	for _, p := range c.B1Providers {
		d.states[p] = &dhProviderState{}
	}
	modal, ok := d.providers["modal"].(*dhAdapter)
	require.True(t, ok)
	modal.enabled = true
	modal.run = func(a *dhAdapter, _ context.Context, _ DigitalHumanRequest) (*DigitalHumanResult, error) {
		return nil, a.refusal("COOLDOWN")
	}
	rh, ok := d.providers["runninghub"].(*dhAdapter)
	require.True(t, ok)
	rh.enabled = true
	rh.run = func(a *dhAdapter, _ context.Context, r DigitalHumanRequest) (*DigitalHumanResult, error) {
		require.NoError(t, r.onSubmission(a.name, "job1", ""))
		return &DigitalHumanResult{ExternalJobID: "job1", Worker: "worker1", ColdStart: true}, nil
	}
	var phases []string
	var patch DigitalHumanDispatchPatch
	req := DigitalHumanRequest{Tier: DigitalHumanTierB1, TargetSize: "720x1280", VideoURL: "https://media.example/v", AudioURL: "https://media.example/a", onAttempt: func(ev DigitalHumanAttemptEvent) { phases = append(phases, ev.Phase); patch.apply(ev) }}
	_, err := d.Dispatch(t.Context(), req)
	require.NoError(t, err)
	require.Equal(t, []string{"skipped", "start", "failed", "start", "submitted", "succeeded"}, phases)
	require.Len(t, patch.Trace, 3)
	require.Equal(t, "DISABLED", patch.Trace[0].Code)
	require.Equal(t, "NVIDIA H100 80GB", patch.Trace[1].GPUName)
	require.Equal(t, "COOLDOWN", patch.Trace[1].Code)
	require.Equal(t, "48GB GPU (plus)", patch.Current.GPUName)
	require.True(t, patch.Current.ColdStart)
	require.Equal(t, "worker1", patch.Current.WorkerName)
	require.Equal(t, "job1", patch.Current.ExternalJobID)
}

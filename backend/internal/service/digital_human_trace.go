package service

import (
	"context"
	"log/slog"
	"time"
)

type DigitalHumanAttemptEvent struct {
	Phase, Provider, Code, ExternalJobID, GPUName, WorkerName string
	ColdStart                                                 bool
	At                                                        time.Time
	DurationMs                                                int64
	SegmentIndex                                              *int
}

type DigitalHumanDispatchPatch struct {
	Stage            string
	Current, Segment MediaActivityDigitalHumanAttempt
	Trace            []MediaActivityDigitalHumanAttempt
}

type digitalHumanDispatchObserver interface {
	UpdateDigitalHumanDispatchTrace(context.Context, string, int, DigitalHumanDispatchPatch) error
}

// One writer per job orders parallel segment events. It owns the trace and
// never makes dispatch wait on the database (even at shutdown).
func observeDigitalHumanJob(repo DigitalHumanVideoJobRepository, id string) (func(DigitalHumanAttemptEvent), func()) {
	observer, ok := repo.(digitalHumanDispatchObserver)
	if !ok {
		return nil, func() {}
	}
	events := make(chan DigitalHumanAttemptEvent, 256)
	go func() {
		var patch DigitalHumanDispatchPatch
		for ev := range events {
			idx := patch.apply(ev)
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			err := observer.UpdateDigitalHumanDispatchTrace(ctx, id, idx, patch)
			cancel()
			if err != nil {
				slog.Warn("digital human telemetry write failed", "segment", idx)
			}
		}
	}()
	return func(ev DigitalHumanAttemptEvent) {
		select {
		case events <- ev:
		default:
			slog.Warn("digital human telemetry queue full")
		}
	}, func() { close(events) }
}

func (p *DigitalHumanDispatchPatch) apply(ev DigitalHumanAttemptEvent) int {
	if ev.Provider == "" {
		p.Stage = ev.Phase
		return -1
	}
	idx := -1
	if ev.SegmentIndex != nil {
		idx = *ev.SegmentIndex
	}
	var a *MediaActivityDigitalHumanAttempt
	if ev.Phase != "start" && ev.Phase != "skipped" {
		for i := len(p.Trace) - 1; i >= 0; i-- {
			t := &p.Trace[i]
			if t.EndedAt == nil && t.Provider == ev.Provider && ((idx < 0 && t.SegmentIndex == nil) || (t.SegmentIndex != nil && *t.SegmentIndex == idx)) {
				a = t
				break
			}
		}
	}
	if a == nil {
		p.Trace = append(p.Trace, MediaActivityDigitalHumanAttempt{Provider: ev.Provider, StartedAt: &ev.At, SegmentIndex: ev.SegmentIndex})
		a = &p.Trace[len(p.Trace)-1]
	}
	a.Status, a.Code, a.DurationMs = ev.Phase, ev.Code, ev.DurationMs
	a.ExternalJobID = firstNonEmpty(ev.ExternalJobID, a.ExternalJobID)
	a.GPUName = firstNonEmpty(ev.GPUName, a.GPUName)
	a.WorkerName = firstNonEmpty(ev.WorkerName, a.WorkerName)
	a.ColdStart = a.ColdStart || ev.ColdStart
	if ev.Phase == "skipped" || ev.Phase == "failed" || ev.Phase == "succeeded" {
		a.EndedAt = &ev.At
	}
	p.Stage = "dispatching"
	if ev.Phase == "skipped" {
		idx = -1
	} else {
		p.Current, p.Segment = *a, *a
	}
	// A completed segment must not hide a sibling that is still running.
	for i := len(p.Trace) - 1; i >= 0; i-- {
		t := p.Trace[i]
		if t.EndedAt == nil {
			p.Current = t
			if t.Status == "submitted" || t.Provider == "colab_l4" || t.Provider == "colab_big" {
				p.Stage = "running"
			}
			break
		}
	}
	if p.Current.Status == "succeeded" {
		p.Stage = "archiving"
	}
	return idx
}

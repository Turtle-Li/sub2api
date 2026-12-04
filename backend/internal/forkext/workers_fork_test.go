package forkext

import (
	"context"
	"slices"
	"testing"
)

type testStopper struct {
	name  string
	calls *[]string
}

func (s *testStopper) Stop() { *s.calls = append(*s.calls, s.name) }

func TestWorkerRegistryTypedNilSnapshotsAndStageOrder(t *testing.T) {
	var absent *WorkerRegistry
	absent.Register("ignored", StageParallel, nil)
	RegisterStopper(absent, "ignored", StageParallel, &testStopper{})
	if absent.Steps(StageParallel) != nil {
		t.Fatal("nil registry returned steps")
	}
	r := NewWorkerRegistry()
	var nilWorker *testStopper
	RegisterStopper(r, "ignored", StageParallel, nilWorker)
	var calls []string
	RegisterStopper(r, "infra-bound", StagePreInfra, &testStopper{"infra-bound", &calls})
	RegisterStopper(r, "first", StageParallel, &testStopper{"first", &calls})
	RegisterStopper(r, "second", StageParallel, &testStopper{"second", &calls})
	snapshot := r.Steps(StageParallel)
	snapshot[0].Name = "modification must not escape"
	for _, stage := range []StopStage{StageParallel, StagePreInfra} {
		for _, step := range r.Steps(stage) {
			if err := step.Fn(t.Context()); err != nil {
				t.Fatal(err)
			}
			if step.Name != calls[len(calls)-1] {
				t.Fatalf("returned modified snapshot: %v", step.Name)
			}
		}
	}
	if !slices.Equal(calls, []string{"first", "second", "infra-bound"}) {
		t.Fatalf("cleanup order: %v", calls)
	}
	r.Register("direct", StagePreInfra, func(context.Context) error { return nil })
}

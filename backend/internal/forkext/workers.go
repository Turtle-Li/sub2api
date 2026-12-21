package forkext

import (
	"context"
	"slices"
	"sync"
)

type StopStage int

const (
	// StageParallel stops alongside the other application workers.
	StageParallel StopStage = iota
	// StagePreInfra stops in registration order before Redis and Ent close.
	StagePreInfra
	// StagePostIngress is for services whose Stop also cancels request-owned work.
	StagePostIngress
)

type CleanupStep struct {
	Name string
	Fn   func(context.Context) error
}

type WorkerRegistry struct {
	mu    sync.RWMutex
	steps map[StopStage][]CleanupStep
}

func NewWorkerRegistry() *WorkerRegistry { return &WorkerRegistry{} }

func (r *WorkerRegistry) Register(name string, stage StopStage, fn func(context.Context) error) {
	if r == nil || fn == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.steps == nil {
		r.steps = make(map[StopStage][]CleanupStep)
	}
	r.steps[stage] = append(r.steps[stage], CleanupStep{Name: name, Fn: fn})
}

func (r *WorkerRegistry) Steps(stage StopStage) []CleanupStep {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.steps[stage])
}

func RegisterStopper[T any, PT interface {
	*T
	Stop()
}](r *WorkerRegistry, name string, stage StopStage, svc PT) {
	if r == nil || svc == nil {
		return
	}
	r.Register(name, stage, func(context.Context) error {
		svc.Stop()
		return nil
	})
}

package service

import (
	"context"
	"errors"
	"time"
)

// Observe, never publish, a full revision vector. Per-user FOR SHARE + CAS,
// mutation tokens and atomic Lua admission remain the ordinary strict path.
func observeStandbyAuthorizationFence(ctx context.Context, cache UserConcurrencyAuthorizationFenceCache,
	snapshot func(context.Context) (map[int64]UserConcurrencyAuthorizationFenceProjection, error),
) error {
	reader, ok := cache.(interface {
		MatchUserConcurrencyProjections(context.Context, map[int64]UserConcurrencyAuthorizationFenceProjection) (bool, error)
	})
	if !ok {
		return errors.New("standby: authorization projection reader unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ready := func() error {
		up, err := cache.UserConcurrencyAuthorizationFenceReady(ctx)
		if err != nil {
			return err
		}
		if !up {
			return ErrUserConcurrencyAuthorizationFenceNotReady
		}
		return nil
	}
	if err := ready(); err != nil {
		return err
	}
	before, err := snapshot(ctx)
	if err != nil {
		return err
	}
	match, err := reader.MatchUserConcurrencyProjections(ctx, before)
	if err != nil {
		return err
	}
	if !match {
		return ErrUserConcurrencyAuthorizationFenceNotReady
	}
	after, err := snapshot(ctx)
	if err != nil {
		return err
	}
	if !sameUserConcurrencyAuthorizationFenceProjectionMap(before, after) {
		return ErrUserConcurrencyAuthorizationFenceNotReady
	}
	return ready()
}

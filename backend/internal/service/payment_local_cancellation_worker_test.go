package service

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLocalCancellationWorkerFreshSequentialClaims(t *testing.T) {
	var claimed, completed int
	var preferred []string
	wantErr := errors.New("provider outcome unknown")
	claim := func(kind string) ([]localCancellationWork, error) {
		require.Equal(t, completed, claimed, "previous work must finish before the next lease")
		if claimed == 4 {
			return nil, nil
		}
		claimed++
		preferred = append(preferred, kind)
		now := time.Now()
		return []localCancellationWork{{OrderID: int64(claimed), ClaimedAt: &now, WorkKind: kind}}, nil
	}
	process := func(_ context.Context, work localCancellationWork) error {
		completed++
		require.Equal(t, int64(completed), work.OrderID)
		if completed == 2 {
			return wantErr
		}
		return nil
	}
	n, err := runLocalCancellationTick(context.Background(), claim, process, nil)
	require.ErrorIs(t, err, wantErr)
	require.Equal(t, 3, n)
	require.Equal(t, []string{"DIRECT_REFUND", "CLOSE", "DIRECT_REFUND", "CLOSE"}, preferred)
}

func TestLocalCancellationWorkerLimitsAndBudget(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	claims := 0
	claim := func(string) ([]localCancellationWork, error) {
		claims++
		return []localCancellationWork{{OrderID: int64(claims)}}, nil
	}
	process := func(context.Context, localCancellationWork) error { return nil }
	n, err := runLocalCancellationTick(ctx, claim, process, nil)
	require.NoError(t, err)
	require.Zero(t, n)
	require.Zero(t, claims)
	n, err = runLocalCancellationTick(context.Background(), claim, process, nil)
	require.NoError(t, err)
	require.Equal(t, 10, n)
	require.Equal(t, 10, claims)

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	released := false
	n, err = runLocalCancellationTick(ctx, func(kind string) ([]localCancellationWork, error) {
		stop()
		return claim(kind)
	}, process, func(_ context.Context, work localCancellationWork) error {
		released = true
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, n)
	require.True(t, released)
}

func TestLocalCancellationWorkerStopsBeforeNextLeaseWhenBudgetRunsLow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), expiryCheckTimeout)
		defer cancel()
		claims := 0
		n, err := runLocalCancellationTick(ctx, func(string) ([]localCancellationWork, error) {
			claims++
			return []localCancellationWork{{OrderID: int64(claims)}}, nil
		}, func(context.Context, localCancellationWork) error {
			time.Sleep(16 * time.Second)
			return nil
		}, nil)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		require.Equal(t, 1, claims)
		require.NoError(t, ctx.Err())
	})
}

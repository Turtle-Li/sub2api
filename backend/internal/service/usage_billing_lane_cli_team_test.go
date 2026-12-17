package service

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type cliTeamLaneStubRepo struct {
	applyCalls      atomic.Int64
	applyBatchCalls atomic.Int64
	delay           time.Duration
}

func (r *cliTeamLaneStubRepo) Apply(_ context.Context, cmd *UsageBillingCommand) (*UsageBillingApplyResult, error) {
	r.applyCalls.Add(1)
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	bal := 99.0
	return &UsageBillingApplyResult{Applied: true, NewBalance: &bal}, nil
}

func (r *cliTeamLaneStubRepo) ApplyBatch(_ context.Context, cmds []*UsageBillingCommand) ([]UsageBillingBatchOutcome, error) {
	r.applyBatchCalls.Add(1)
	out := make([]UsageBillingBatchOutcome, len(cmds))
	for i := range cmds {
		bal := 88.0
		out[i] = UsageBillingBatchOutcome{Result: &UsageBillingApplyResult{Applied: true, NewBalance: &bal}}
	}
	return out, nil
}

func (r *cliTeamLaneStubRepo) ReserveBatchImageBalance(context.Context, *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	return nil, nil
}

func (r *cliTeamLaneStubRepo) CaptureBatchImageBalance(context.Context, *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	return nil, nil
}

func (r *cliTeamLaneStubRepo) ReleaseBatchImageBalance(context.Context, *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	return nil, nil
}

func TestUsageBillingLaneCombiner_ConcurrentCLITeamCommandsBypassPersonalBatch(t *testing.T) {
	repo := &cliTeamLaneStubRepo{delay: 15 * time.Millisecond}
	combiner := NewUsageBillingLaneCombiner(repo)
	defer combiner.Stop()

	teamID := int64(7)
	const concurrency = 8

	var wg sync.WaitGroup
	errs := make(chan error, concurrency)
	for i := 0; i < concurrency; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := combiner.Apply(context.Background(), &UsageBillingCommand{
				RequestID:            fmt.Sprintf("cli-team-req-%d", i),
				APIKeyID:             0,
				UserID:               42,
				BalanceCost:          0.25,
				CLITeamID:            &teamID,
				CLITeamBillingUserID: 900,
			})
			if err != nil {
				errs <- err
				return
			}
			if res == nil || !res.Applied {
				errs <- fmt.Errorf("expected applied result")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	require.Equal(t, int64(concurrency), repo.applyCalls.Load(), "every CLI team command must execute via single Apply")
	require.Equal(t, int64(0), repo.applyBatchCalls.Load(), "CLI team commands must never enter personal ApplyBatch lane")
}

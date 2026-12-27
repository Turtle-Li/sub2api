package service

import (
	"context"
	"sync"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

func TestOpenAIWSClientSessionProcessQueueBudget(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	budget := &openAIWSQueueBudget{limit: 8}
	a, ca := newWave1SessionPair(t, nil, nil)
	b, cb := newWave1SessionPair(t, nil, nil)
	for _, s := range []*OpenAIWSClientSession{a, b} {
		s.mu.Lock()
		s.budget = budget
		s.mu.Unlock()
	}
	waitUsed := func(n int64) {
		t.Helper()
		require.Eventually(t, func() bool { return budget.used.Load() == n }, time.Second, time.Millisecond)
	}
	require.NoError(t, ca.Write(ctx, coderws.MessageText, []byte("12345")))
	require.NoError(t, cb.Write(ctx, coderws.MessageText, []byte("abc")))
	waitUsed(8)
	_, data, err := a.Next(ctx)
	require.NoError(t, err)
	require.Equal(t, "12345", string(data))
	waitUsed(3)
	require.NoError(t, ca.Write(ctx, coderws.MessageText, []byte("67890")))
	waitUsed(8)
	require.NoError(t, cb.Write(ctx, coderws.MessageText, []byte("!")))
	wave1Receive(t, b.PeerDone(), time.Second)
	var closeErr *OpenAIWSClientCloseError
	require.ErrorAs(t, b.PeerErr(), &closeErr)
	require.Equal(t, coderws.StatusPolicyViolation, closeErr.StatusCode())
	require.ErrorIs(t, closeErr, errOpenAIWSClientQueueFull)
	waitUsed(5)
	var wg sync.WaitGroup
	wg.Go(func() { _, _, _ = a.Next(ctx) })
	wg.Go(a.CloseAndJoin)
	wg.Go(func() { a.signalPeer(context.Canceled, false) })
	wg.Go(b.CloseAndJoin)
	wg.Wait()
	require.Zero(t, budget.used.Load())
}

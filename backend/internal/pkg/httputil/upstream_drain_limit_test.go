package httputil

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestUpstreamDrainConcurrentLimit(t *testing.T) {
	slots := make(chan struct{}, 1)
	makeAttempt := func(timeout time.Duration) (context.Context, context.CancelFunc, context.CancelFunc) {
		client, leave := context.WithCancel(t.Context())
		ctx, release := newUpstreamAttemptContext(DetachUpstreamContext(client), timeout, slots)
		t.Cleanup(release)
		return ctx, leave, release
	}
	a, leaveA, releaseA := makeAttempt(time.Second)
	b, leaveB, _ := makeAttempt(time.Second)
	require.Empty(t, slots)
	leaveA()
	require.Eventually(t, func() bool { return len(slots) == 1 }, time.Second, time.Millisecond)
	leaveB()
	select {
	case <-b.Done():
	case <-time.After(200 * time.Millisecond):
		t.Fatal("saturated drain was not interrupted")
	}
	require.NoError(t, a.Err())
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(releaseA)
	}
	wg.Wait()
	require.Empty(t, slots)
	c, leaveC, _ := makeAttempt(20 * time.Millisecond)
	leaveC()
	select {
	case <-c.Done():
	case <-time.After(time.Second):
		t.Fatal("no drain deadline")
	}
	require.Eventually(t, func() bool { return len(slots) == 0 }, time.Second, time.Millisecond)
}

func TestUpstreamDrainSaturationClosesStreamingResponse(t *testing.T) {
	closed := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusOK)
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush streaming response: %v", err)
			return
		}
		<-req.Context().Done()
		close(closed)
	}))
	defer upstream.Close()

	slots := make(chan struct{}, 1)
	slots <- struct{}{}
	client, disconnect := context.WithCancel(t.Context())
	defer disconnect()
	parent := DetachUpstreamContext(client)
	attempt, release := newUpstreamAttemptContext(parent, time.Minute, slots)
	defer release()
	req, err := http.NewRequestWithContext(attempt, http.MethodGet, upstream.URL, nil)
	require.NoError(t, err)
	resp, err := upstream.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	disconnect()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("response still open on saturated disconnect")
	}
	_, err = io.ReadAll(resp.Body)
	require.Error(t, err)
	retry, stop := newUpstreamAttemptContext(parent, time.Minute, slots)
	defer stop()
	require.ErrorIs(t, retry.Err(), context.Canceled)
	require.Len(t, slots, 1)
}

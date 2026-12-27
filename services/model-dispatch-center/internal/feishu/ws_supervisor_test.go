package feishu

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestApprovalChannelRestartAndHealth(t *testing.T) {
	if NewApprovalChannel(false).Status().State != "webhook" {
		t.Fatal("webhook")
	}
	c := NewApprovalChannel(true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n := 0
	c.supervise(ctx, func(ctx context.Context, ready func()) error {
		if c.Status().State != "connecting" {
			t.Fatal(c.Status())
		}
		n++
		if n == 10 {
			ready()
			if c.Status().State != "connected" || c.Status().LastConnectedAt == nil {
				t.Fatal(c.Status())
			}
			cancel()
			return nil
		}
		return errors.New("failed")
	}, func(_ context.Context, d time.Duration) {
		maxDelay := min(time.Second<<(n-1), time.Minute)
		if d < maxDelay/2 || d > maxDelay || c.Status().State != "disconnected" || c.Status().LastErrorAt == nil {
			t.Fatal(d, c.Status())
		}
	})
	if n != 10 || c.Status().State != "stopped" || c.Status().LastConnectedAt == nil || c.Status().LastErrorAt == nil {
		t.Fatal(n, c.Status())
	}
}
func TestApprovalChannelCancelDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := NewApprovalChannel(true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Supervise(ctx, func(context.Context, func()) error { return errors.New("disconnect") })
	}()
	deadline := time.After(time.Second)
	for c.Status().State != "disconnected" {
		select {
		case <-deadline:
			t.Fatal("no backoff")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
		t.Fatal("shutdown blocked by backoff")
	}
}

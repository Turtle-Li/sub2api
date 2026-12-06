package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestGatewayCacheLiveCallIdentityAndController(t *testing.T) {
	redisServer := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	cache, ok := NewGatewayCache(client).(service.LiveCallStore)
	require.True(t, ok)
	otherInstance, ok := NewGatewayCache(client).(service.LiveCallStore)
	require.True(t, ok)
	record := &service.LiveCallRecord{
		CallID:                "call_secret",
		CallHash:              HashLiveCallID("call_secret"),
		AccountID:             11,
		APIKeyID:              22,
		UserID:                33,
		GroupID:               44,
		LeaseID:               "lease",
		Model:                 "gpt-live-test",
		AttestationCiphertext: "encrypted-attestation",
		CreatedAt:             time.Now(),
		ExpiresAt:             time.Now().Add(time.Hour),
		Controller:            service.LiveControllerPending,
	}
	require.NoError(t, cache.SaveLiveCall(context.Background(), record, time.Hour))

	loaded, err := otherInstance.GetLiveCall(context.Background(), record.CallHash)
	require.NoError(t, err)
	require.Equal(t, record.CallID, loaded.CallID)
	require.Equal(t, record.AccountID, loaded.AccountID)
	require.Equal(t, record.AttestationCiphertext, loaded.AttestationCiphertext)

	claimed, err := cache.ClaimLiveController(context.Background(), record.CallHash, service.LiveControllerObserver, "observer-1")
	require.NoError(t, err)
	require.True(t, claimed)
	claimed, err = cache.ClaimLiveController(context.Background(), record.CallHash, service.LiveControllerProxy, "proxy-1")
	require.NoError(t, err)
	require.True(t, claimed)
	controller, err := cache.GetLiveController(context.Background(), record.CallHash)
	require.NoError(t, err)
	require.Equal(t, service.LiveControllerProxy, controller)

	released, err := cache.ReleaseLiveController(context.Background(), record.CallHash, "proxy-1")
	require.NoError(t, err)
	require.True(t, released)
	closed, err := cache.MarkLiveCallClosed(context.Background(), record.CallHash, time.Hour)
	require.NoError(t, err)
	require.True(t, closed)
	closed, err = cache.MarkLiveCallClosed(context.Background(), record.CallHash, time.Hour)
	require.NoError(t, err)
	require.False(t, closed)

	// M-2: CloseLiveCallAsOwner atomically transitions (controller, owner) -> closed without passing through pending.
	ownerStore, ok := cache.(interface {
		CloseLiveCallAsOwner(ctx context.Context, callHash, expectedController, owner string, ttl time.Duration) (bool, error)
	})
	require.True(t, ok)
	record2 := *record
	record2.CallID = "call_owner_close"
	record2.CallHash = HashLiveCallID("call_owner_close")
	record2.Controller = service.LiveControllerPending
	require.NoError(t, cache.SaveLiveCall(context.Background(), &record2, time.Hour))
	claimed, err = cache.ClaimLiveController(context.Background(), record2.CallHash, service.LiveControllerProxy, "proxy-owner-A")
	require.NoError(t, err)
	require.True(t, claimed)

	// Wrong owner or wrong controller state must fail without mutating controller.
	closed, err = ownerStore.CloseLiveCallAsOwner(context.Background(), record2.CallHash, service.LiveControllerProxy, "proxy-owner-B", time.Hour)
	require.NoError(t, err)
	require.False(t, closed)
	closed, err = ownerStore.CloseLiveCallAsOwner(context.Background(), record2.CallHash, service.LiveControllerPending, "", time.Hour)
	require.NoError(t, err)
	require.False(t, closed)

	// Matching owner atomically closes and prevents any subsequent claim or duplicate close.
	closed, err = ownerStore.CloseLiveCallAsOwner(context.Background(), record2.CallHash, service.LiveControllerProxy, "proxy-owner-A", time.Hour)
	require.NoError(t, err)
	require.True(t, closed)
	closed, err = ownerStore.CloseLiveCallAsOwner(context.Background(), record2.CallHash, service.LiveControllerProxy, "proxy-owner-A", time.Hour)
	require.NoError(t, err)
	require.False(t, closed)
	claimed, err = cache.ClaimLiveController(context.Background(), record2.CallHash, service.LiveControllerObserver, "observer-late")
	require.NoError(t, err)
	require.False(t, claimed)

	// R8-H2: CloseLiveCallWithToken allows idempotent retry by the same closeToken
	// while settled!=1 (lost Redis reply recovery), rejects other callers, and stops
	// re-entering once MarkLiveCallSettled marks settled=1.
	tokenStore, ok := cache.(interface {
		CloseLiveCallWithToken(ctx context.Context, callHash, expectedController, owner, closeToken string, ttl time.Duration) (bool, error)
		MarkLiveCallSettled(ctx context.Context, callHash, closeToken string) error
	})
	require.True(t, ok)
	record3 := *record
	record3.CallID = "call_token_retry"
	record3.CallHash = HashLiveCallID("call_token_retry")
	record3.Controller = service.LiveControllerPending
	require.NoError(t, cache.SaveLiveCall(context.Background(), &record3, time.Hour))
	claimed, err = cache.ClaimLiveController(context.Background(), record3.CallHash, service.LiveControllerProxy, "proxy-owner-C")
	require.NoError(t, err)
	require.True(t, claimed)

	closed, err = tokenStore.CloseLiveCallWithToken(context.Background(), record3.CallHash, service.LiveControllerProxy, "proxy-owner-C", "tok-1", time.Hour)
	require.NoError(t, err)
	require.True(t, closed)
	// Same closeToken before settled=1 (simulated go-redis retry after lost reply) MUST still return true.
	closed, err = tokenStore.CloseLiveCallWithToken(context.Background(), record3.CallHash, service.LiveControllerProxy, "proxy-owner-C", "tok-1", time.Hour)
	require.NoError(t, err)
	require.True(t, closed)
	// R9-H2: A recovery caller with a NEW closeToken observing (closed + settled=0) MUST be
	// allowed to take over idempotent settlement instead of stranding the record unsettled forever.
	closed, err = tokenStore.CloseLiveCallWithToken(context.Background(), record3.CallHash, service.LiveControllerProxy, "proxy-owner-C", "tok-recovery", time.Hour)
	require.NoError(t, err)
	require.True(t, closed)
	// Loaded record exposes updated CloseToken and Settled=false before MarkLiveCallSettled.
	loaded3, err := cache.GetLiveCall(context.Background(), record3.CallHash)
	require.NoError(t, err)
	require.Equal(t, service.LiveControllerClosed, loaded3.Controller)
	require.Equal(t, "tok-recovery", loaded3.CloseToken)
	require.False(t, loaded3.Settled)
	// After MarkLiveCallSettled, BOTH same token and any other token MUST return false (idempotent completion).
	require.NoError(t, tokenStore.MarkLiveCallSettled(context.Background(), record3.CallHash, "tok-recovery"))
	closed, err = tokenStore.CloseLiveCallWithToken(context.Background(), record3.CallHash, service.LiveControllerProxy, "proxy-owner-C", "tok-recovery", time.Hour)
	require.NoError(t, err)
	require.False(t, closed)
	closed, err = tokenStore.CloseLiveCallWithToken(context.Background(), record3.CallHash, service.LiveControllerProxy, "proxy-owner-C", "tok-third", time.Hour)
	require.NoError(t, err)
	require.False(t, closed)
	loaded3, err = cache.GetLiveCall(context.Background(), record3.CallHash)
	require.NoError(t, err)
	require.True(t, loaded3.Settled)

	// R10-H2: MarkLiveCallClosed / MarkLiveCallClosedWithToken taking over a closed+settled=0
	// record MUST NOT prematurely mark settled=1 before lease release & usage log complete.
	markTokenStore, ok := cache.(interface {
		MarkLiveCallClosedWithToken(ctx context.Context, callHash, closeToken string, ttl time.Duration) (bool, error)
	})
	require.True(t, ok)
	record4 := *record
	record4.CallID = "call_mark_closed_no_premature_settled"
	record4.CallHash = HashLiveCallID("call_mark_closed_no_premature_settled")
	record4.Controller = service.LiveControllerPending
	require.NoError(t, cache.SaveLiveCall(context.Background(), &record4, time.Hour))
	closed, err = tokenStore.CloseLiveCallWithToken(context.Background(), record4.CallHash, service.LiveControllerPending, "", "tok-init", time.Hour)
	require.NoError(t, err)
	require.True(t, closed)

	// Legacy MarkLiveCallClosed takeover keeps settled=false.
	closed, err = cache.MarkLiveCallClosed(context.Background(), record4.CallHash, time.Hour)
	require.NoError(t, err)
	require.True(t, closed)
	loaded4, err := cache.GetLiveCall(context.Background(), record4.CallHash)
	require.NoError(t, err)
	require.False(t, loaded4.Settled, "R10-H2: MarkLiveCallClosed must NOT mark settled=1 before side effects succeed")

	// Tokenized MarkLiveCallClosedWithToken takeover also keeps settled=false until MarkLiveCallSettled.
	closed, err = markTokenStore.MarkLiveCallClosedWithToken(context.Background(), record4.CallHash, "tok-mark-2", time.Hour)
	require.NoError(t, err)
	require.True(t, closed)
	loaded4, err = cache.GetLiveCall(context.Background(), record4.CallHash)
	require.NoError(t, err)
	require.Equal(t, "tok-mark-2", loaded4.CloseToken)
	require.False(t, loaded4.Settled)
	require.NoError(t, tokenStore.MarkLiveCallSettled(context.Background(), record4.CallHash, "tok-mark-2"))
	closed, err = markTokenStore.MarkLiveCallClosedWithToken(context.Background(), record4.CallHash, "tok-mark-3", time.Hour)
	require.NoError(t, err)
	require.False(t, closed)
}

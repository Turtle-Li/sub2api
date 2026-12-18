package handler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAcquireUserSlotForAPIKeyWithWait_ImmediateAcquireSkipsWaitQueue(t *testing.T) {
	cache := &helperConcurrencyCacheStub{userSeq: []bool{true}}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)

	release, err := helper.acquireUserSlotForAPIKeyWithWait(context.Background(), context.Background(), 7, 3, 42, nil, time.Second, nil)
	require.NoError(t, err)
	require.NotNil(t, release)
	release()

	require.Equal(t, 1, cache.userAcquireCalls)
	require.Zero(t, cache.waitIncrementCalls)
	require.Zero(t, cache.waitDecrementCalls)
	require.Equal(t, 1, cache.userReleaseCalls)
	require.Equal(t, []int64{42}, cache.apiKeyTrackIDs)
	require.Equal(t, 1, cache.apiKeyReleaseCalls)
}

func TestAcquireUserSlotForAPIKeyWithWait_WaitsForFreedSlot(t *testing.T) {
	cache := &helperConcurrencyCacheStub{
		userSeq:     []bool{false, false, true},
		waitAllowed: true,
	}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)

	release, err := helper.acquireUserSlotForAPIKeyWithWait(context.Background(), context.Background(), 7, 3, 42, nil, 2*time.Second, nil)
	require.NoError(t, err)
	require.NotNil(t, release)

	require.Equal(t, 3, cache.userAcquireCalls)
	require.Equal(t, 1, cache.waitIncrementCalls)
	require.Equal(t, 1, cache.waitDecrementCalls, "the queue entry is released once the slot is acquired")
	require.Equal(t, service.CalculateMaxWait(3)-3, cache.waitMaxWait)

	release()
	require.Equal(t, 1, cache.userReleaseCalls)
	require.Equal(t, []int64{42}, cache.apiKeyTrackIDs)
	require.Equal(t, 1, cache.apiKeyReleaseCalls)
}

func TestAcquireUserSlotForAPIKeyWithWait_TimesOut(t *testing.T) {
	cache := &helperConcurrencyCacheStub{waitAllowed: true}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)

	start := time.Now()
	release, err := helper.acquireUserSlotForAPIKeyWithWait(context.Background(), context.Background(), 7, 3, 42, nil, 250*time.Millisecond, nil)
	require.Nil(t, release)
	var concurrencyErr *ConcurrencyError
	require.ErrorAs(t, err, &concurrencyErr)
	require.True(t, concurrencyErr.IsTimeout)
	require.Equal(t, "user", concurrencyErr.SlotType)
	require.Less(t, time.Since(start), 2*time.Second)

	require.GreaterOrEqual(t, cache.userAcquireCalls, 2, "the slot is retried while waiting")
	require.Equal(t, 1, cache.waitDecrementCalls)
	require.Zero(t, cache.userReleaseCalls)
	require.Empty(t, cache.apiKeyTrackIDs)
}

func TestAcquireUserSlotForAPIKeyWithWait_QueueFull(t *testing.T) {
	cache := &helperConcurrencyCacheStub{waitAllowed: false}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)

	release, err := helper.acquireUserSlotForAPIKeyWithWait(context.Background(), context.Background(), 7, 3, 42, nil, time.Second, nil)
	require.Nil(t, release)
	var queueFullErr *WaitQueueFullError
	require.ErrorAs(t, err, &queueFullErr)
	require.Equal(t, "user", queueFullErr.SlotType)

	require.Equal(t, 1, cache.userAcquireCalls, "a full queue fails without polling")
	require.Equal(t, 1, cache.waitIncrementCalls)
	require.Zero(t, cache.waitDecrementCalls)
}

func TestAcquireUserSlotForAPIKeyWithWait_StopsWhenContextEnds(t *testing.T) {
	cache := &helperConcurrencyCacheStub{waitAllowed: true}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)

	start := time.Now()
	release, err := helper.acquireUserSlotForAPIKeyWithWait(ctx, context.Background(), 7, 3, 42, nil, 10*time.Second, nil)
	require.Nil(t, release)
	require.True(t, errors.Is(err, context.Canceled), "got %v", err)
	require.Less(t, time.Since(start), 2*time.Second, nil)
	require.Equal(t, 1, cache.waitDecrementCalls)
}

type wsTeamSlotWaitCache struct {
	helperConcurrencyCacheStub
	acquireTeam func(int64, []service.TeamRequestScope, string) bool
	releases    chan string
}

func (c *wsTeamSlotWaitCache) AcquireTeamSlots(_ context.Context, id int64, scopes []service.TeamRequestScope, token string) (bool, error) {
	return c.acquireTeam(id, scopes, token), nil
}

func (c *wsTeamSlotWaitCache) RenewTeamSlots(context.Context, int64, []service.TeamRequestScope, string) (bool, error) {
	return true, nil
}

func (c *wsTeamSlotWaitCache) ReleaseTeamSlots(_ context.Context, _ int64, _ []service.TeamRequestScope, token string) error {
	c.releases <- token
	return nil
}

func TestAcquireUserSlotForAPIKeyWithWait_ReleasesPartialSlotAndRetriesTeamScopes(t *testing.T) {
	const teamID, userID, keyID = 5, 7, 42
	member := int64(userID)
	key := &service.APIKey{ID: keyID, Team: &service.APIKeyTeamSnapshot{
		TeamID:                    teamID,
		MemberUserID:              &member,
		MemberPersonalConcurrency: 1,
		Member:                    service.TeamScopeLimits{ConcurrencyLimit: 2},
		Binding:                   service.TeamScopeLimits{ConcurrencyLimit: 1},
	}}
	var attempts int
	var admittedToken string
	cache := &wsTeamSlotWaitCache{
		helperConcurrencyCacheStub: helperConcurrencyCacheStub{userSeq: []bool{true, true}, waitAllowed: true},
		releases:                   make(chan string, 2),
		acquireTeam: func(id int64, scopes []service.TeamRequestScope, token string) bool {
			require.EqualValues(t, teamID, id)
			require.Equal(t, []service.TeamRequestScope{
				{Scope: "member", ID: userID, Limit: 2},
				{Scope: "api_key", ID: keyID, Limit: 1},
			}, scopes)
			require.NotEmpty(t, token)
			attempts++
			if attempts == 1 {
				return false
			}
			admittedToken = token
			return true
		},
	}
	helper := NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second)
	admission, stopAdmission := context.WithCancel(context.Background())
	defer stopAdmission()
	owner, stopOwner := context.WithCancel(context.Background())
	defer stopOwner()
	release, err := helper.acquireUserSlotForAPIKeyWithWait(admission, owner, userID, 3, keyID, key, time.Second, func() {
		require.Equal(t, 1, cache.userReleaseCalls, "Team rejection releases the partial user slot before queuing")
		require.Zero(t, cache.apiKeyTrackCalls)
		require.Empty(t, cache.releases)
	})
	require.NoError(t, err)
	require.NotNil(t, release)
	defer release()
	require.Equal(t, 2, attempts)
	require.Equal(t, 1, cache.waitIncrementCalls)
	require.Equal(t, 1, cache.waitDecrementCalls)
	require.Equal(t, 1, cache.apiKeyTrackCalls)
	stopAdmission()
	select {
	case <-cache.releases:
		t.Fatal("an admitted Team slot was released before settlement")
	case <-time.After(20 * time.Millisecond):
	}
	release()
	require.Equal(t, admittedToken, <-cache.releases)
	stopOwner()
	require.Empty(t, cache.releases)
	require.Equal(t, 2, cache.userReleaseCalls)
	require.Equal(t, 1, cache.apiKeyReleaseCalls)
}

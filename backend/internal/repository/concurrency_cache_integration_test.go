//go:build integration

package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

// 测试用 TTL 配置（15 分钟，与默认值一致）
const testSlotTTLMinutes = 15

// 测试用 TTL Duration，用于 TTL 断言
var testSlotTTL = time.Duration(testSlotTTLMinutes) * time.Minute

type ConcurrencyCacheSuite struct {
	IntegrationRedisSuite
	cache    service.ConcurrencyCache
	rawCache *concurrencyCache
}

func TestConcurrencyCacheSuite(t *testing.T) {
	suite.Run(t, new(ConcurrencyCacheSuite))
}

func (s *ConcurrencyCacheSuite) SetupTest() {
	s.IntegrationRedisSuite.SetupTest()
	s.rawCache = NewConcurrencyCache(s.rdb, testSlotTTLMinutes, int(testSlotTTL.Seconds())).(*concurrencyCache)
	s.cache = s.rawCache
}

type apiKeyConcurrencyCacheForTest interface {
	TrackAPIKeySlot(ctx context.Context, apiKeyID int64, requestID string) error
	ReleaseAPIKeySlot(ctx context.Context, apiKeyID int64, requestID string) error
	GetAPIKeyConcurrencyBatch(ctx context.Context, apiKeyIDs []int64) (map[int64]int, error)
}

func (s *ConcurrencyCacheSuite) apiKeyConcurrencyCache() apiKeyConcurrencyCacheForTest {
	cache, ok := s.cache.(apiKeyConcurrencyCacheForTest)
	require.True(s.T(), ok)
	return cache
}

func (s *ConcurrencyCacheSuite) TestOpenAIWSIngressAPIKeySlot_HardLimitRefreshAndRelease() {
	apiKeyID := int64(9011)
	firstLeaseID := "ingress-first"
	secondLeaseID := "ingress-second"

	ok, err := s.rawCache.AcquireOpenAIWSIngressLease(s.ctx, apiKeyID, 1, firstLeaseID)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	ok, err = s.rawCache.AcquireOpenAIWSIngressLease(s.ctx, apiKeyID, 1, secondLeaseID)
	require.NoError(s.T(), err)
	require.False(s.T(), ok, "a second live session must not exceed the API key limit")

	ok, err = s.rawCache.RefreshOpenAIWSIngressLease(s.ctx, apiKeyID, firstLeaseID)
	require.NoError(s.T(), err)
	require.True(s.T(), ok, "the current owner must be able to refresh its lease")

	require.NoError(s.T(), s.rawCache.ReleaseOpenAIWSIngressLease(s.ctx, apiKeyID, firstLeaseID))
	ok, err = s.rawCache.AcquireOpenAIWSIngressLease(s.ctx, apiKeyID, 1, secondLeaseID)
	require.NoError(s.T(), err)
	require.True(s.T(), ok, "released capacity must become available immediately")
}

func (s *ConcurrencyCacheSuite) TestOpenAIWSIngressAPIKeySlot_ReapsCrashedLeaseWithoutDeletingLiveOtherInstance() {
	apiKeyID := int64(9012)
	key := openAIWSIngressLeaseKey(apiKeyID)
	now, err := s.rawCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, key,
		redis.Z{Score: float64(now - openAIWSIngressLeaseTTLSeconds - 1), Member: "crashed-instance"},
		redis.Z{Score: float64(now), Member: "live-other-instance"},
	).Err())
	require.NoError(s.T(), s.rdb.Expire(s.ctx, key, time.Duration(openAIWSIngressLeaseTTLSeconds)*time.Second).Err())

	ok, err := s.rawCache.AcquireOpenAIWSIngressLease(s.ctx, apiKeyID, 2, "new-instance")
	require.NoError(s.T(), err)
	require.True(s.T(), ok, "the crashed member should be reaped before enforcing the limit")

	_, err = s.rdb.ZScore(s.ctx, key, "crashed-instance").Result()
	require.ErrorIs(s.T(), err, redis.Nil)
	_, err = s.rdb.ZScore(s.ctx, key, "live-other-instance").Result()
	require.NoError(s.T(), err, "a live lease owned by another instance must be preserved")
	count, err := s.rdb.ZCard(s.ctx, key).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), int64(2), count)
}

func (s *ConcurrencyCacheSuite) TestLiveLease_CountsTowardRegularAccountAndUserLimits() {
	liveCache, ok := s.cache.(service.LiveConcurrencyCache)
	require.True(s.T(), ok)

	accountID := int64(9101)
	userID := int64(9102)
	apiKeyID := int64(9103)
	acquired, err := liveCache.AcquireLiveLease(
		s.ctx,
		accountID,
		1,
		userID,
		1,
		apiKeyID,
		"live-integration",
		false,
	)
	require.NoError(s.T(), err)
	require.True(s.T(), acquired)

	regularAccount, err := s.cache.AcquireAccountSlot(s.ctx, accountID, 1, "regular-account")
	require.NoError(s.T(), err)
	require.False(s.T(), regularAccount)
	regularUser, err := s.cache.AcquireUserSlot(s.ctx, userID, 1, "regular-user")
	require.NoError(s.T(), err)
	require.False(s.T(), regularUser)

	refreshed, err := liveCache.RefreshLiveLease(s.ctx, accountID, userID, apiKeyID, "live-integration")
	require.NoError(s.T(), err)
	require.True(s.T(), refreshed)
	require.NoError(s.T(), liveCache.ReleaseLiveLease(s.ctx, accountID, userID, apiKeyID, "live-integration"))
	regularAccount, err = s.cache.AcquireAccountSlot(s.ctx, accountID, 1, "regular-account")
	require.NoError(s.T(), err)
	require.True(s.T(), regularAccount)
}

func (s *ConcurrencyCacheSuite) TestAccountSlot_AcquireAndRelease() {
	accountID := int64(10)
	reqID1, reqID2, reqID3 := "req1", "req2", "req3"

	ok, err := s.cache.AcquireAccountSlot(s.ctx, accountID, 2, reqID1)
	require.NoError(s.T(), err, "AcquireAccountSlot 1")
	require.True(s.T(), ok)

	ok, err = s.cache.AcquireAccountSlot(s.ctx, accountID, 2, reqID2)
	require.NoError(s.T(), err, "AcquireAccountSlot 2")
	require.True(s.T(), ok)

	ok, err = s.cache.AcquireAccountSlot(s.ctx, accountID, 2, reqID3)
	require.NoError(s.T(), err, "AcquireAccountSlot 3")
	require.False(s.T(), ok, "expected third acquire to fail")

	cur, err := s.cache.GetAccountConcurrency(s.ctx, accountID)
	require.NoError(s.T(), err, "GetAccountConcurrency")
	require.Equal(s.T(), 2, cur, "concurrency mismatch")

	require.NoError(s.T(), s.cache.ReleaseAccountSlot(s.ctx, accountID, reqID1), "ReleaseAccountSlot")

	cur, err = s.cache.GetAccountConcurrency(s.ctx, accountID)
	require.NoError(s.T(), err, "GetAccountConcurrency after release")
	require.Equal(s.T(), 1, cur, "expected 1 after release")
}

func (s *ConcurrencyCacheSuite) TestAccountActiveIndex_AcquireAndRelease() {
	accountID := int64(610)
	member := strconv.FormatInt(accountID, 10)
	reqID := "active-index-req"

	now, err := s.rawCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)

	ok, err := s.cache.AcquireAccountSlot(s.ctx, accountID, 2, reqID)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	score, err := s.rdb.ZScore(s.ctx, accountActiveIndexKey, member).Result()
	require.NoError(s.T(), err)
	require.Greater(s.T(), int64(score), now, "index score should be a future expiry")

	require.NoError(s.T(), s.cache.ReleaseAccountSlot(s.ctx, accountID, reqID))

	_, err = s.rdb.ZScore(s.ctx, accountActiveIndexKey, member).Result()
	require.ErrorIs(s.T(), err, redis.Nil, "index member should be removed after load drops to zero")
}

func (s *ConcurrencyCacheSuite) TestAccountActiveIndex_WaitLifecycle() {
	accountID := int64(611)
	member := strconv.FormatInt(accountID, 10)

	ok, err := s.cache.IncrementAccountWaitCount(s.ctx, accountID, 2)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	_, err = s.rdb.ZScore(s.ctx, accountActiveIndexKey, member).Result()
	require.NoError(s.T(), err, "wait increment should register index member")

	require.NoError(s.T(), s.cache.DecrementAccountWaitCount(s.ctx, accountID))

	_, err = s.rdb.ZScore(s.ctx, accountActiveIndexKey, member).Result()
	require.ErrorIs(s.T(), err, redis.Nil, "index member should be removed after wait drops to zero")
}

func (s *ConcurrencyCacheSuite) TestUserActiveIndex_AcquireAndRelease() {
	userID := int64(612)
	member := strconv.FormatInt(userID, 10)
	reqID := "user-active-index-req"

	ok, err := s.cache.AcquireUserSlot(s.ctx, userID, 2, reqID)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	_, err = s.rdb.ZScore(s.ctx, userActiveIndexKey, member).Result()
	require.NoError(s.T(), err, "acquire should register user index member")

	require.NoError(s.T(), s.cache.ReleaseUserSlot(s.ctx, userID, reqID))

	_, err = s.rdb.ZScore(s.ctx, userActiveIndexKey, member).Result()
	require.ErrorIs(s.T(), err, redis.Nil, "user index member should be removed after release")
}

func (s *ConcurrencyCacheSuite) TestAccountSlot_TTL() {
	accountID := int64(11)
	reqID := "req_ttl_test"
	slotKey := fmt.Sprintf("%s%d", accountSlotKeyPrefix, accountID)

	ok, err := s.cache.AcquireAccountSlot(s.ctx, accountID, 5, reqID)
	require.NoError(s.T(), err, "AcquireAccountSlot")
	require.True(s.T(), ok)

	ttl, err := s.rdb.TTL(s.ctx, slotKey).Result()
	require.NoError(s.T(), err, "TTL")
	s.AssertTTLWithin(ttl, 1*time.Second, testSlotTTL)
}

func (s *ConcurrencyCacheSuite) TestAccountSlot_DuplicateReqID() {
	accountID := int64(12)
	reqID := "dup-req"

	ok, err := s.cache.AcquireAccountSlot(s.ctx, accountID, 2, reqID)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	// Acquiring with same reqID should be idempotent
	ok, err = s.cache.AcquireAccountSlot(s.ctx, accountID, 2, reqID)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	cur, err := s.cache.GetAccountConcurrency(s.ctx, accountID)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 1, cur, "expected concurrency=1 (idempotent)")
}

func (s *ConcurrencyCacheSuite) TestAccountSlot_ReleaseIdempotent() {
	accountID := int64(13)
	reqID := "release-test"

	ok, err := s.cache.AcquireAccountSlot(s.ctx, accountID, 1, reqID)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	require.NoError(s.T(), s.cache.ReleaseAccountSlot(s.ctx, accountID, reqID), "ReleaseAccountSlot")
	// Releasing again should not error
	require.NoError(s.T(), s.cache.ReleaseAccountSlot(s.ctx, accountID, reqID), "ReleaseAccountSlot again")
	// Releasing non-existent should not error
	require.NoError(s.T(), s.cache.ReleaseAccountSlot(s.ctx, accountID, "non-existent"), "ReleaseAccountSlot non-existent")

	cur, err := s.cache.GetAccountConcurrency(s.ctx, accountID)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 0, cur)
}

func (s *ConcurrencyCacheSuite) TestAccountSlot_MaxZero() {
	accountID := int64(14)
	reqID := "max-zero-test"

	ok, err := s.cache.AcquireAccountSlot(s.ctx, accountID, 0, reqID)
	require.NoError(s.T(), err)
	require.False(s.T(), ok, "expected acquire to fail with max=0")
}

func (s *ConcurrencyCacheSuite) TestUserSlot_AcquireAndRelease() {
	userID := int64(42)
	reqID1, reqID2 := "req1", "req2"

	ok, err := s.cache.AcquireUserSlot(s.ctx, userID, 1, reqID1)
	require.NoError(s.T(), err, "AcquireUserSlot")
	require.True(s.T(), ok)

	ok, err = s.cache.AcquireUserSlot(s.ctx, userID, 1, reqID2)
	require.NoError(s.T(), err, "AcquireUserSlot 2")
	require.False(s.T(), ok, "expected second acquire to fail at max=1")

	cur, err := s.cache.GetUserConcurrency(s.ctx, userID)
	require.NoError(s.T(), err, "GetUserConcurrency")
	require.Equal(s.T(), 1, cur, "expected concurrency=1")

	require.NoError(s.T(), s.cache.ReleaseUserSlot(s.ctx, userID, reqID1), "ReleaseUserSlot")
	// Releasing a non-existent slot should not error
	require.NoError(s.T(), s.cache.ReleaseUserSlot(s.ctx, userID, "non-existent"), "ReleaseUserSlot non-existent")

	cur, err = s.cache.GetUserConcurrency(s.ctx, userID)
	require.NoError(s.T(), err, "GetUserConcurrency after release")
	require.Equal(s.T(), 0, cur, "expected concurrency=0 after release")
}

func (s *ConcurrencyCacheSuite) TestUserSlot_TTL() {
	userID := int64(200)
	reqID := "req_ttl_test"
	slotKey := fmt.Sprintf("%s%d", userSlotKeyPrefix, userID)

	ok, err := s.cache.AcquireUserSlot(s.ctx, userID, 5, reqID)
	require.NoError(s.T(), err, "AcquireUserSlot")
	require.True(s.T(), ok)

	ttl, err := s.rdb.TTL(s.ctx, slotKey).Result()
	require.NoError(s.T(), err, "TTL")
	s.AssertTTLWithin(ttl, 1*time.Second, testSlotTTL)
}

func (s *ConcurrencyCacheSuite) TestAPIKeySlot_TrackReleaseAndBatchCount() {
	cache := s.apiKeyConcurrencyCache()
	apiKeyID := int64(300)
	emptyAPIKeyID := int64(301)
	slotKey := fmt.Sprintf("%s%d", apiKeySlotKeyPrefix, apiKeyID)

	require.NoError(s.T(), cache.TrackAPIKeySlot(s.ctx, apiKeyID, "req1"))
	require.NoError(s.T(), cache.TrackAPIKeySlot(s.ctx, apiKeyID, "req2"))

	counts, err := cache.GetAPIKeyConcurrencyBatch(s.ctx, []int64{apiKeyID, emptyAPIKeyID})
	require.NoError(s.T(), err)
	require.Equal(s.T(), map[int64]int{apiKeyID: 2, emptyAPIKeyID: 0}, counts)

	ttl, err := s.rdb.TTL(s.ctx, slotKey).Result()
	require.NoError(s.T(), err, "TTL")
	s.AssertTTLWithin(ttl, 1*time.Second, testSlotTTL)

	require.NoError(s.T(), cache.ReleaseAPIKeySlot(s.ctx, apiKeyID, "req1"))
	counts, err = cache.GetAPIKeyConcurrencyBatch(s.ctx, []int64{apiKeyID})
	require.NoError(s.T(), err)
	require.Equal(s.T(), 1, counts[apiKeyID])

	require.NoError(s.T(), cache.ReleaseAPIKeySlot(s.ctx, apiKeyID, "req2"))
	counts, err = cache.GetAPIKeyConcurrencyBatch(s.ctx, []int64{apiKeyID})
	require.NoError(s.T(), err)
	require.Equal(s.T(), 0, counts[apiKeyID])
}

func (s *ConcurrencyCacheSuite) TestWaitQueue_IncrementAndDecrement() {
	userID := int64(20)
	waitKey := fmt.Sprintf("%s%d", waitQueueKeyPrefix, userID)

	ok, err := s.cache.IncrementWaitCount(s.ctx, userID, 2)
	require.NoError(s.T(), err, "IncrementWaitCount 1")
	require.True(s.T(), ok)

	ok, err = s.cache.IncrementWaitCount(s.ctx, userID, 2)
	require.NoError(s.T(), err, "IncrementWaitCount 2")
	require.True(s.T(), ok)

	ok, err = s.cache.IncrementWaitCount(s.ctx, userID, 2)
	require.NoError(s.T(), err, "IncrementWaitCount 3")
	require.False(s.T(), ok, "expected wait increment over max to fail")

	ttl, err := s.rdb.TTL(s.ctx, waitKey).Result()
	require.NoError(s.T(), err, "TTL waitKey")
	s.AssertTTLWithin(ttl, 1*time.Second, testSlotTTL)

	require.NoError(s.T(), s.cache.DecrementWaitCount(s.ctx, userID), "DecrementWaitCount")

	val, err := s.rdb.Get(s.ctx, waitKey).Int()
	if !errors.Is(err, redis.Nil) {
		require.NoError(s.T(), err, "Get waitKey")
	}
	require.Equal(s.T(), 1, val, "expected wait count 1")
}

func (s *ConcurrencyCacheSuite) TestWaitQueue_DecrementNoNegative() {
	userID := int64(300)
	waitKey := fmt.Sprintf("%s%d", waitQueueKeyPrefix, userID)

	// Test decrement on non-existent key - should not error and should not create negative value
	require.NoError(s.T(), s.cache.DecrementWaitCount(s.ctx, userID), "DecrementWaitCount on non-existent key")

	// Verify no key was created or it's not negative
	val, err := s.rdb.Get(s.ctx, waitKey).Int()
	if !errors.Is(err, redis.Nil) {
		require.NoError(s.T(), err, "Get waitKey")
	}
	require.GreaterOrEqual(s.T(), val, 0, "expected non-negative wait count after decrement on empty")

	// Set count to 1, then decrement twice
	ok, err := s.cache.IncrementWaitCount(s.ctx, userID, 5)
	require.NoError(s.T(), err, "IncrementWaitCount")
	require.True(s.T(), ok)

	// Decrement once (1 -> 0)
	require.NoError(s.T(), s.cache.DecrementWaitCount(s.ctx, userID), "DecrementWaitCount")

	// Decrement again on 0 - should not go negative
	require.NoError(s.T(), s.cache.DecrementWaitCount(s.ctx, userID), "DecrementWaitCount on zero")

	// Verify count is 0, not negative
	val, err = s.rdb.Get(s.ctx, waitKey).Int()
	if !errors.Is(err, redis.Nil) {
		require.NoError(s.T(), err, "Get waitKey after double decrement")
	}
	require.GreaterOrEqual(s.T(), val, 0, "expected non-negative wait count")
}

func (s *ConcurrencyCacheSuite) TestAccountWaitQueue_IncrementAndDecrement() {
	accountID := int64(30)
	waitKey := fmt.Sprintf("%s%d", accountWaitKeyPrefix, accountID)

	ok, err := s.cache.IncrementAccountWaitCount(s.ctx, accountID, 2)
	require.NoError(s.T(), err, "IncrementAccountWaitCount 1")
	require.True(s.T(), ok)

	ok, err = s.cache.IncrementAccountWaitCount(s.ctx, accountID, 2)
	require.NoError(s.T(), err, "IncrementAccountWaitCount 2")
	require.True(s.T(), ok)

	ok, err = s.cache.IncrementAccountWaitCount(s.ctx, accountID, 2)
	require.NoError(s.T(), err, "IncrementAccountWaitCount 3")
	require.False(s.T(), ok, "expected account wait increment over max to fail")

	ttl, err := s.rdb.TTL(s.ctx, waitKey).Result()
	require.NoError(s.T(), err, "TTL account waitKey")
	s.AssertTTLWithin(ttl, 1*time.Second, testSlotTTL)

	require.NoError(s.T(), s.cache.DecrementAccountWaitCount(s.ctx, accountID), "DecrementAccountWaitCount")

	val, err := s.rdb.Get(s.ctx, waitKey).Int()
	if !errors.Is(err, redis.Nil) {
		require.NoError(s.T(), err, "Get waitKey")
	}
	require.Equal(s.T(), 1, val, "expected account wait count 1")
}

func (s *ConcurrencyCacheSuite) TestCleanupStaleProcessSlots() {
	// 多进程安全契约：严禁按异进程前缀删除活同伴的未过期槽位与等待计数；
	// 仅回收 score <= now - slotTTLSeconds 的已过期残留成员。
	accountID := int64(901)
	userID := int64(902)
	apiKeyID := int64(903)
	unindexedAccountID := int64(1901)
	accountKey := fmt.Sprintf("%s%d", accountSlotKeyPrefix, accountID)
	userKey := fmt.Sprintf("%s%d", userSlotKeyPrefix, userID)
	apiKeyKey := fmt.Sprintf("%s%d", apiKeySlotKeyPrefix, apiKeyID)
	unindexedAccountKey := fmt.Sprintf("%s%d", accountSlotKeyPrefix, unindexedAccountID)
	userWaitKey := fmt.Sprintf("%s%d", waitQueueKeyPrefix, userID)
	accountWaitKey := fmt.Sprintf("%s%d", accountWaitKeyPrefix, accountID)
	unindexedAccountWaitKey := fmt.Sprintf("%s%d", accountWaitKeyPrefix, unindexedAccountID)

	require.NoError(s.T(), s.rawCache.VerifyClusterSlotTTL(s.ctx))
	now, err := s.rawCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	expiredScore := float64(now - int64(s.rawCache.slotTTLSeconds) - 10)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountKey,
		redis.Z{Score: expiredScore, Member: "crashed-expired-1"},
		redis.Z{Score: float64(now), Member: "peer-live-1"},
		redis.Z{Score: float64(now), Member: "keep-1"},
	).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, userKey,
		redis.Z{Score: expiredScore, Member: "crashed-expired-2"},
		redis.Z{Score: float64(now), Member: "peer-live-2"},
		redis.Z{Score: float64(now), Member: "keep-2"},
	).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, unindexedAccountKey,
		redis.Z{Score: float64(now), Member: "peer-unindexed"},
	).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, apiKeyKey,
		redis.Z{Score: float64(now), Member: "peer-live-3"},
		redis.Z{Score: float64(now), Member: "keep-3"},
	).Err())
	require.NoError(s.T(), s.rdb.Set(s.ctx, userWaitKey, 3, time.Minute).Err())
	require.NoError(s.T(), s.rdb.Set(s.ctx, accountWaitKey, 2, time.Minute).Err())
	require.NoError(s.T(), s.rdb.Set(s.ctx, unindexedAccountWaitKey, 2, time.Minute).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountActiveIndexKey, redis.Z{
		Score:  float64(now + 60),
		Member: strconv.FormatInt(accountID, 10),
	}).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, userActiveIndexKey, redis.Z{
		Score:  float64(now + 60),
		Member: strconv.FormatInt(userID, 10),
	}).Err())

	require.NoError(s.T(), s.cache.CleanupStaleProcessSlots(s.ctx, "keep-"))

	accountMembers, err := s.rdb.ZRange(s.ctx, accountKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.ElementsMatch(s.T(), []string{"peer-live-1", "keep-1"}, accountMembers, "live peer account slots must be preserved")

	userMembers, err := s.rdb.ZRange(s.ctx, userKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.ElementsMatch(s.T(), []string{"peer-live-2", "keep-2"}, userMembers, "live peer user slots must be preserved")

	apiKeyMembers, err := s.rdb.ZRange(s.ctx, apiKeyKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.ElementsMatch(s.T(), []string{"keep-3", "peer-live-3"}, apiKeyMembers)

	userWait, err := s.rdb.Get(s.ctx, userWaitKey).Int()
	require.NoError(s.T(), err, "live user wait counter must not be deleted")
	require.Equal(s.T(), 3, userWait)

	accountWait, err := s.rdb.Get(s.ctx, accountWaitKey).Int()
	require.NoError(s.T(), err, "live account wait counter must not be deleted")
	require.Equal(s.T(), 2, accountWait)

	unindexedMembers, err := s.rdb.ZRange(s.ctx, unindexedAccountKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), []string{"peer-unindexed"}, unindexedMembers)
	_, err = s.rdb.Get(s.ctx, unindexedAccountWaitKey).Result()
	require.NoError(s.T(), err)
}

func (s *ConcurrencyCacheSuite) TestGetAccountConcurrency_Missing() {
	// When no slots exist, GetAccountConcurrency should return 0
	cur, err := s.cache.GetAccountConcurrency(s.ctx, 999)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 0, cur)
}

func (s *ConcurrencyCacheSuite) TestGetUserConcurrency_Missing() {
	// When no slots exist, GetUserConcurrency should return 0
	cur, err := s.cache.GetUserConcurrency(s.ctx, 999)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 0, cur)
}

func (s *ConcurrencyCacheSuite) TestGetAccountsLoadBatch() {
	s.T().Skip("TODO: Fix this test - CurrentConcurrency returns 0 instead of expected value in CI")
	// Setup: Create accounts with different load states
	account1 := int64(100)
	account2 := int64(101)
	account3 := int64(102)

	// Account 1: 2/3 slots used, 1 waiting
	ok, err := s.cache.AcquireAccountSlot(s.ctx, account1, 3, "req1")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	ok, err = s.cache.AcquireAccountSlot(s.ctx, account1, 3, "req2")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	ok, err = s.cache.IncrementAccountWaitCount(s.ctx, account1, 5)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	// Account 2: 1/2 slots used, 0 waiting
	ok, err = s.cache.AcquireAccountSlot(s.ctx, account2, 2, "req3")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	// Account 3: 0/1 slots used, 0 waiting (idle)

	// Query batch load
	accounts := []service.AccountWithConcurrency{
		{ID: account1, MaxConcurrency: 3},
		{ID: account2, MaxConcurrency: 2},
		{ID: account3, MaxConcurrency: 1},
	}

	loadMap, err := s.cache.GetAccountsLoadBatch(s.ctx, accounts)
	require.NoError(s.T(), err)
	require.Len(s.T(), loadMap, 3)

	// Verify account1: (2 + 1) / 3 = 100%
	load1 := loadMap[account1]
	require.NotNil(s.T(), load1)
	require.Equal(s.T(), account1, load1.AccountID)
	require.Equal(s.T(), 2, load1.CurrentConcurrency)
	require.Equal(s.T(), 1, load1.WaitingCount)
	require.Equal(s.T(), 100, load1.LoadRate)

	// Verify account2: (1 + 0) / 2 = 50%
	load2 := loadMap[account2]
	require.NotNil(s.T(), load2)
	require.Equal(s.T(), account2, load2.AccountID)
	require.Equal(s.T(), 1, load2.CurrentConcurrency)
	require.Equal(s.T(), 0, load2.WaitingCount)
	require.Equal(s.T(), 50, load2.LoadRate)

	// Verify account3: (0 + 0) / 1 = 0%
	load3 := loadMap[account3]
	require.NotNil(s.T(), load3)
	require.Equal(s.T(), account3, load3.AccountID)
	require.Equal(s.T(), 0, load3.CurrentConcurrency)
	require.Equal(s.T(), 0, load3.WaitingCount)
	require.Equal(s.T(), 0, load3.LoadRate)
}

func (s *ConcurrencyCacheSuite) TestGetAccountsLoadBatch_Empty() {
	// Test with empty account list
	loadMap, err := s.cache.GetAccountsLoadBatch(s.ctx, []service.AccountWithConcurrency{})
	require.NoError(s.T(), err)
	require.Empty(s.T(), loadMap)
}

func (s *ConcurrencyCacheSuite) TestCleanupExpiredAccountSlots() {
	accountID := int64(200)
	slotKey := fmt.Sprintf("%s%d", accountSlotKeyPrefix, accountID)

	// Acquire 3 slots
	ok, err := s.cache.AcquireAccountSlot(s.ctx, accountID, 5, "req1")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	ok, err = s.cache.AcquireAccountSlot(s.ctx, accountID, 5, "req2")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	ok, err = s.cache.AcquireAccountSlot(s.ctx, accountID, 5, "req3")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	// Verify 3 slots exist
	cur, err := s.cache.GetAccountConcurrency(s.ctx, accountID)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 3, cur)

	// Manually set old timestamps for req1 and req2 (simulate expired slots)
	now := time.Now().Unix()
	expiredTime := now - int64(testSlotTTL.Seconds()) - 10 // 10 seconds past TTL
	err = s.rdb.ZAdd(s.ctx, slotKey, redis.Z{Score: float64(expiredTime), Member: "req1"}).Err()
	require.NoError(s.T(), err)
	err = s.rdb.ZAdd(s.ctx, slotKey, redis.Z{Score: float64(expiredTime), Member: "req2"}).Err()
	require.NoError(s.T(), err)

	// Run cleanup
	err = s.cache.CleanupExpiredAccountSlots(s.ctx, accountID)
	require.NoError(s.T(), err)

	// Verify only 1 slot remains (req3)
	cur, err = s.cache.GetAccountConcurrency(s.ctx, accountID)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 1, cur)

	// Verify req3 still exists
	members, err := s.rdb.ZRange(s.ctx, slotKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.Len(s.T(), members, 1)
	require.Equal(s.T(), "req3", members[0])
}

func (s *ConcurrencyCacheSuite) TestCleanupExpiredAccountSlots_NoExpired() {
	accountID := int64(201)

	// Acquire 2 fresh slots
	ok, err := s.cache.AcquireAccountSlot(s.ctx, accountID, 5, "req1")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	ok, err = s.cache.AcquireAccountSlot(s.ctx, accountID, 5, "req2")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	// Run cleanup (should not remove anything)
	err = s.cache.CleanupExpiredAccountSlots(s.ctx, accountID)
	require.NoError(s.T(), err)

	// Verify both slots still exist
	cur, err := s.cache.GetAccountConcurrency(s.ctx, accountID)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 2, cur)
}

func (s *ConcurrencyCacheSuite) TestCleanupExpiredAccountSlotKeys() {
	require.NoError(s.T(), s.rawCache.VerifyClusterSlotTTL(s.ctx))
	now, err := s.rawCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	expiredTime := now - int64(testSlotTTL.Seconds()) - 10
	accountKeyWithFresh := fmt.Sprintf("%s%d", accountSlotKeyPrefix, 301)
	accountKeyExpiredOnly := fmt.Sprintf("%s%d", accountSlotKeyPrefix, 302)
	userKey := fmt.Sprintf("%s%d", userSlotKeyPrefix, 303)
	unindexedAccountKey := fmt.Sprintf("%s%d", accountSlotKeyPrefix, 304)

	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountKeyWithFresh,
		redis.Z{Score: float64(expiredTime), Member: "expired"},
		redis.Z{Score: float64(now), Member: "fresh"},
	).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountKeyExpiredOnly,
		redis.Z{Score: float64(expiredTime), Member: "expired-only"},
	).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, userKey,
		redis.Z{Score: float64(expiredTime), Member: "user-expired"},
	).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, unindexedAccountKey,
		redis.Z{Score: float64(expiredTime), Member: "unindexed-expired"},
	).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountActiveIndexKey,
		redis.Z{Score: float64(now), Member: "301"},
		redis.Z{Score: float64(now), Member: "302"},
	).Err())

	require.NoError(s.T(), s.cache.CleanupExpiredAccountSlotKeys(s.ctx))

	accountMembers, err := s.rdb.ZRange(s.ctx, accountKeyWithFresh, 0, -1).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), []string{"fresh"}, accountMembers)

	exists, err := s.rdb.Exists(s.ctx, accountKeyExpiredOnly).Result()
	require.NoError(s.T(), err)
	require.EqualValues(s.T(), 0, exists)

	userMembers, err := s.rdb.ZRange(s.ctx, userKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), []string{"user-expired"}, userMembers)

	unindexedMembers, err := s.rdb.ZRange(s.ctx, unindexedAccountKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), []string{"unindexed-expired"}, unindexedMembers)

	score, err := s.rdb.ZScore(s.ctx, accountActiveIndexKey, "301").Result()
	require.NoError(s.T(), err)
	require.Greater(s.T(), int64(score), now)
	_, err = s.rdb.ZScore(s.ctx, accountActiveIndexKey, "302").Result()
	require.ErrorIs(s.T(), err, redis.Nil)
}

func (s *ConcurrencyCacheSuite) TestCleanupExpiredAccountSlotKeys_ReapsUserIndex() {
	require.NoError(s.T(), s.rawCache.VerifyClusterSlotTTL(s.ctx))
	now, err := s.rawCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	expiredScore := float64(now - 10)
	userKeyWithFresh := fmt.Sprintf("%s%d", userSlotKeyPrefix, 401)

	// 401 有真实负载但索引 score 已过期：应刷新而不是删除。
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, userKeyWithFresh,
		redis.Z{Score: float64(now), Member: "fresh"},
	).Err())
	// 402 无任何负载：过期索引 member 应被回收。
	// 非法 member 也应随过期候选一并清除。
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, userActiveIndexKey,
		redis.Z{Score: expiredScore, Member: "401"},
		redis.Z{Score: expiredScore, Member: "402"},
		redis.Z{Score: expiredScore, Member: "not-a-user-id"},
	).Err())

	require.NoError(s.T(), s.cache.CleanupExpiredAccountSlotKeys(s.ctx))

	score, err := s.rdb.ZScore(s.ctx, userActiveIndexKey, "401").Result()
	require.NoError(s.T(), err)
	require.Greater(s.T(), int64(score), now, "loaded user should be re-scheduled, not dropped")

	_, err = s.rdb.ZScore(s.ctx, userActiveIndexKey, "402").Result()
	require.ErrorIs(s.T(), err, redis.Nil, "idle expired user member should be reaped")

	_, err = s.rdb.ZScore(s.ctx, userActiveIndexKey, "not-a-user-id").Result()
	require.ErrorIs(s.T(), err, redis.Nil, "invalid member should be reaped")
}

func (s *ConcurrencyCacheSuite) TestCleanupStaleProcessSlots_PreservesActivePeerWaitKeys() {
	unindexedAccountWaitKey := fmt.Sprintf("%s%d", accountWaitKeyPrefix, 2901)
	unindexedUserWaitKey := fmt.Sprintf("%s%d", waitQueueKeyPrefix, 2902)
	require.NoError(s.T(), s.rdb.Set(s.ctx, unindexedAccountWaitKey, 5, time.Minute).Err())
	require.NoError(s.T(), s.rdb.Set(s.ctx, unindexedUserWaitKey, 3, time.Minute).Err())

	// 多进程下不得无条件清扫未过期的等待计数，否则启动同伴进程会破坏活进程的队列计数。
	require.NoError(s.T(), s.cache.CleanupStaleProcessSlots(s.ctx, "keep-"))

	val, err := s.rdb.Get(s.ctx, unindexedAccountWaitKey).Int()
	require.NoError(s.T(), err)
	require.Equal(s.T(), 5, val)
	val, err = s.rdb.Get(s.ctx, unindexedUserWaitKey).Int()
	require.NoError(s.T(), err)
	require.Equal(s.T(), 3, val)
}

func (s *ConcurrencyCacheSuite) TestCleanupStaleProcessSlots_ProcessesExpiredIndexMembers() {
	// 崩溃后超过 slotTTLSeconds 的过期槽位必须被回收，同时移除已到期的空索引项；
	// 活等待计数不应被无条件删除。
	require.NoError(s.T(), s.rawCache.VerifyClusterSlotTTL(s.ctx))
	accountID := int64(3901)
	userID := int64(3902)
	accountKey := fmt.Sprintf("%s%d", accountSlotKeyPrefix, accountID)
	userKey := fmt.Sprintf("%s%d", userSlotKeyPrefix, userID)

	require.NoError(s.T(), s.rawCache.VerifyClusterSlotTTL(s.ctx))
	now, err := s.rawCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	expiredScore := float64(now - int64(s.rawCache.slotTTLSeconds) - 10)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountKey,
		redis.Z{Score: expiredScore, Member: "crashed-1"},
	).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, userKey,
		redis.Z{Score: expiredScore, Member: "crashed-2"},
	).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountActiveIndexKey, redis.Z{
		Score:  float64(now - 100),
		Member: strconv.FormatInt(accountID, 10),
	}).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, userActiveIndexKey, redis.Z{
		Score:  float64(now - 100),
		Member: strconv.FormatInt(userID, 10),
	}).Err())

	require.NoError(s.T(), s.cache.CleanupStaleProcessSlots(s.ctx, "keep-"))

	exists, err := s.rdb.Exists(s.ctx, accountKey).Result()
	require.NoError(s.T(), err)
	require.EqualValues(s.T(), 0, exists, "expired slot key should be purged")

	exists, err = s.rdb.Exists(s.ctx, userKey).Result()
	require.NoError(s.T(), err)
	require.EqualValues(s.T(), 0, exists)

	_, err = s.rdb.ZScore(s.ctx, accountActiveIndexKey, strconv.FormatInt(accountID, 10)).Result()
	require.ErrorIs(s.T(), err, redis.Nil, "emptied expired index member should be removed")
	_, err = s.rdb.ZScore(s.ctx, userActiveIndexKey, strconv.FormatInt(userID, 10)).Result()
	require.ErrorIs(s.T(), err, redis.Nil)
}

func (s *ConcurrencyCacheSuite) TestCleanupStaleProcessSlots_PreservesPeerPrefixesAndWaitCounters() {
	require.NoError(s.T(), s.rawCache.VerifyClusterSlotTTL(s.ctx))
	accountID := int64(901)
	userID := int64(902)
	accountSlotKey := fmt.Sprintf("%s%d", accountSlotKeyPrefix, accountID)
	userSlotKey := fmt.Sprintf("%s%d", userSlotKeyPrefix, userID)
	userWaitKey := fmt.Sprintf("%s%d", waitQueueKeyPrefix, userID)
	accountWaitKey := fmt.Sprintf("%s%d", accountWaitKeyPrefix, accountID)

	now, err := s.rawCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	expiredScore := float64(now - int64(s.rawCache.slotTTLSeconds) - 10)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountSlotKey,
		redis.Z{Score: expiredScore, Member: "dead-1"},
		redis.Z{Score: float64(now), Member: "peerproc-1"},
		redis.Z{Score: float64(now), Member: "activeproc-1"},
	).Err())
	require.NoError(s.T(), s.rdb.HSet(s.ctx, slotExpiryKey(accountSlotKey),
		"dead-1", s.rawCache.slotTTLSeconds,
		"peerproc-1", s.rawCache.slotTTLSeconds,
		"activeproc-1", s.rawCache.slotTTLSeconds,
	).Err())
	require.NoError(s.T(), s.rdb.Expire(s.ctx, accountSlotKey, testSlotTTL).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, userSlotKey,
		redis.Z{Score: expiredScore, Member: "dead-2"},
		redis.Z{Score: float64(now), Member: "peerproc-2"},
		redis.Z{Score: float64(now), Member: "activeproc-2"},
	).Err())
	require.NoError(s.T(), s.rdb.HSet(s.ctx, slotExpiryKey(userSlotKey),
		"dead-2", s.rawCache.slotTTLSeconds,
		"peerproc-2", s.rawCache.slotTTLSeconds,
		"activeproc-2", s.rawCache.slotTTLSeconds,
	).Err())
	require.NoError(s.T(), s.rdb.Expire(s.ctx, userSlotKey, testSlotTTL).Err())
	require.NoError(s.T(), s.rdb.Set(s.ctx, userWaitKey, 3, testSlotTTL).Err())
	require.NoError(s.T(), s.rdb.Set(s.ctx, accountWaitKey, 2, testSlotTTL).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountActiveIndexKey, redis.Z{
		Score:  float64(now + 60),
		Member: strconv.FormatInt(accountID, 10),
	}).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, userActiveIndexKey, redis.Z{
		Score:  float64(now + 60),
		Member: strconv.FormatInt(userID, 10),
	}).Err())

	require.NoError(s.T(), s.cache.CleanupStaleProcessSlots(s.ctx, "activeproc-"))

	accountMembers, err := s.rdb.ZRange(s.ctx, accountSlotKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.ElementsMatch(s.T(), []string{"peerproc-1", "activeproc-1"}, accountMembers)

	userMembers, err := s.rdb.ZRange(s.ctx, userSlotKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.ElementsMatch(s.T(), []string{"peerproc-2", "activeproc-2"}, userMembers)

	val, err := s.rdb.Get(s.ctx, userWaitKey).Int()
	require.NoError(s.T(), err)
	require.Equal(s.T(), 3, val)
	val, err = s.rdb.Get(s.ctx, accountWaitKey).Int()
	require.NoError(s.T(), err)
	require.Equal(s.T(), 2, val)
}

func (s *ConcurrencyCacheSuite) TestCleanupStaleProcessSlots_DeletesExpiredEmptySlotKeys() {
	require.NoError(s.T(), s.rawCache.VerifyClusterSlotTTL(s.ctx))
	accountID := int64(903)
	accountSlotKey := fmt.Sprintf("%s%d", accountSlotKeyPrefix, accountID)
	now, err := s.rawCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	expiredScore := float64(now - int64(s.rawCache.slotTTLSeconds) - 10)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountSlotKey, redis.Z{Score: expiredScore, Member: "crashed-1"}).Err())
	require.NoError(s.T(), s.rdb.HSet(s.ctx, slotExpiryKey(accountSlotKey), "crashed-1", s.rawCache.slotTTLSeconds).Err())
	require.NoError(s.T(), s.rdb.Expire(s.ctx, accountSlotKey, testSlotTTL).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountActiveIndexKey, redis.Z{
		Score:  float64(now - 10),
		Member: strconv.FormatInt(accountID, 10),
	}).Err())

	require.NoError(s.T(), s.cache.CleanupStaleProcessSlots(s.ctx, "activeproc-"))

	exists, err := s.rdb.Exists(s.ctx, accountSlotKey).Result()
	require.NoError(s.T(), err)
	require.EqualValues(s.T(), 0, exists)
}

func (s *ConcurrencyCacheSuite) TestRemoveActiveIndexMembersIfStalePreservesConcurrentNewSlot() {
	now, err := s.rawCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)

	futureScore := float64(now + 120)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountActiveIndexKey, redis.Z{
		Score:  futureScore,
		Member: "904",
	}).Err())

	// A stale sweep pass using cutoff=now must not remove the concurrently refreshed index member.
	s.rawCache.removeActiveIndexMembersIfStale(s.ctx, accountActiveIndexKey, []string{"904"}, now)

	score, err := s.rdb.ZScore(s.ctx, accountActiveIndexKey, "904").Result()
	require.NoError(s.T(), err, "concurrently refreshed active index member must be preserved")
	require.Equal(s.T(), futureScore, score)

	// Once cutoff >= score, removal succeeds.
	s.rawCache.removeActiveIndexMembersIfStale(s.ctx, accountActiveIndexKey, []string{"904"}, now+200)
	_, err = s.rdb.ZScore(s.ctx, accountActiveIndexKey, "904").Result()
	require.ErrorIs(s.T(), err, redis.Nil)
}

func (s *ConcurrencyCacheSuite) TestClusterSlotTTLContract_RejectsCrossTTLWorkerAndPreservesLiveSlots() {
	// Gateway uses 60m slot TTL with 30s wait-queue TTL.
	gwCache := NewConcurrencyCache(s.rdb, 60, 30).(*concurrencyCache)
	// Misconfigured Worker or Standby uses 30m slot TTL on the same Redis namespace.
	shortCache := NewConcurrencyCache(s.rdb, 30, 30).(*concurrencyCache)

	accountID := int64(950)
	slotKey := fmt.Sprintf("%s%d", accountSlotKeyPrefix, accountID)
	expKey := slotExpiryKey(slotKey)

	require.NoError(s.T(), gwCache.VerifyClusterSlotTTL(s.ctx))

	// C-1: Contract key must persist with NO expiry (TTL == -1) so it cannot lapse after 24h.
	contractTTL, err := s.rdb.TTL(s.ctx, clusterSlotTTLContractKey).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), time.Duration(-1), contractTTL, "C-1: cluster slot TTL contract key must have no expiry")

	// Gateway acquires a slot (sets index to now + 3600) and then increments wait count (now + 30).
	// Monotonic GT indexing must keep the index score >= now + 3500 so wait queue never downgrades slot TTL.
	ok, err := gwCache.AcquireAccountSlot(s.ctx, accountID, 5, "gw-live-req-1")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	_, err = gwCache.IncrementAccountWaitCount(s.ctx, accountID, 5)
	require.NoError(s.T(), err)

	now, err := gwCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	indexScore, err := s.rdb.ZScore(s.ctx, accountActiveIndexKey, strconv.FormatInt(accountID, 10)).Result()
	require.NoError(s.T(), err)
	require.GreaterOrEqual(s.T(), int64(indexScore), now+3500, "M-1/C-1: shorter waitQueueTTL must not overwrite longer slotTTL index score")

	// Simulate an active long-running stream acquired by Gateway (60m TTL) 35 minutes ago
	// (writerTTL = 3600s in :exp hash -> remaining lifetime = 25m; would be pruned under 30m TTL).
	live35mAgo := float64(now - 35*60)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, slotKey, redis.Z{Score: live35mAgo, Member: "gw-long-stream-35m"}).Err())
	require.NoError(s.T(), s.rdb.HSet(s.ctx, expKey, "gw-long-stream-35m", 60*60).Err())

	// 1. With contract key present, EVERY slot-pruning path on the 30m standby/worker MUST fail closed
	// with zero slot deletions (startup check, hot-path Acquire, GetCount, BatchLoad, and Cleanup).
	require.Error(s.T(), shortCache.VerifyClusterSlotTTL(s.ctx))
	_, err = shortCache.AcquireAccountSlot(s.ctx, accountID, 5, "standby-30m-req")
	require.Error(s.T(), err, "C-1: 30m standby/gateway hot-path AcquireAccountSlot must fail closed on TTL mismatch")
	_, err = shortCache.GetAccountConcurrency(s.ctx, accountID)
	require.Error(s.T(), err, "C-1: 30m GetAccountConcurrency must fail closed on TTL mismatch")
	_, err = shortCache.GetAccountsLoadBatch(s.ctx, []service.AccountWithConcurrency{{ID: accountID, MaxConcurrency: 5}})
	require.Error(s.T(), err, "C-1: 30m GetAccountsLoadBatch must fail closed on TTL mismatch")
	require.Error(s.T(), shortCache.CleanupExpiredAccountSlotKeys(s.ctx))
	require.Error(s.T(), shortCache.CleanupStaleProcessSlots(s.ctx, "short-"))

	members, err := s.rdb.ZRange(s.ctx, slotKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.ElementsMatch(s.T(), []string{"gw-live-req-1", "gw-long-stream-35m"}, members, "C-1: Gateway live slot must remain untouched")

	// 2. Contract-key-loss regression: simulate accidental DEL of clusterSlotTTLContractKey.
	require.NoError(s.T(), s.rdb.Del(s.ctx, clusterSlotTTLContractKey).Err())

	// VerifyClusterSlotTTL MUST refuse to silently recreate the contract while active versioned slots exist.
	err = shortCache.VerifyClusterSlotTTL(s.ctx)
	require.Error(s.T(), err)
	require.Contains(s.T(), err.Error(), "contract key missing")

	// Even if a 30m process executes Acquire / GetCount / BatchLoad / Cleanup directly while contract key is missing,
	// per-slot write-time expiry (:exp) MUST preserve Gateway's 35m-old live slot (25m remaining).
	ok, err = shortCache.AcquireAccountSlot(s.ctx, accountID, 5, "short-after-del")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	count, err := shortCache.GetAccountConcurrency(s.ctx, accountID)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 3, count, "C-1: Gateway 35m live slot must remain counted after contract key loss")

	loads, err := shortCache.GetAccountsLoadBatch(s.ctx, []service.AccountWithConcurrency{{ID: accountID, MaxConcurrency: 5}})
	require.NoError(s.T(), err)
	require.Equal(s.T(), 3, loads[accountID].CurrentConcurrency)

	members, err = s.rdb.ZRange(s.ctx, slotKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.ElementsMatch(s.T(), []string{"gw-live-req-1", "gw-long-stream-35m", "short-after-del"}, members,
		"C-1: per-slot write-time expiry must prevent 30m process from pruning 60m Gateway's 35m live slot even if contract key is lost")
}

func (s *ConcurrencyCacheSuite) TestClusterSlotTTLContract_PersistsLegacyTTLAndGuardsEpochAndAPIKeyAndOver100() {
	gwCache := NewConcurrencyCache(s.rdb, 60, 30).(*concurrencyCache)
	shortCache := NewConcurrencyCache(s.rdb, 30, 30).(*concurrencyCache)

	// 1. Pre-existing legacy contract key with a 24h TTL must be upgraded in-place via PERSIST.
	require.NoError(s.T(), s.rdb.Set(s.ctx, clusterSlotTTLContractKey, "3600", 24*time.Hour).Err())
	require.NoError(s.T(), gwCache.VerifyClusterSlotTTL(s.ctx))
	ttl, err := s.rdb.TTL(s.ctx, clusterSlotTTLContractKey).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), time.Duration(-1), ttl, "C-1: matching contract key with legacy expiry must be PERSISTed")

	// 2. Even with >100 active accounts and a legacy slot (no :exp) at index >100, deleting contractKey
	// must still fail closed on VerifyClusterSlotTTL (O(1) epoch guard) AND refuse legacy fallback pruning.
	now, err := gwCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	for id := int64(5000); id < 5105; id++ {
		ok, err := gwCache.AcquireAccountSlot(s.ctx, id, 5, "req-bulk")
		require.NoError(s.T(), err)
		require.True(s.T(), ok)
	}
	// Legacy slot (no :exp hash) created 35m ago on account 5200.
	legacyKey := accountSlotKey(5200)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, legacyKey, redis.Z{Score: float64(now - 35*60), Member: "legacy-60m-slot"}).Err())

	require.NoError(s.T(), s.rdb.Del(s.ctx, clusterSlotTTLContractKey).Err())
	err = shortCache.VerifyClusterSlotTTL(s.ctx)
	require.Error(s.T(), err)
	require.Contains(s.T(), err.Error(), "contract key missing")

	// While contract key is missing and epoch exists, 30m process must NOT prune legacy no-:exp slot.
	cnt, err := shortCache.GetAccountConcurrency(s.ctx, 5200)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 1, cnt, "C-1: legacy no-:exp slot must not be pruned by 30m process while contract key is missing and epoch exists")

	// 3. API-key-only workload: even if Redis only ever had TrackAPIKeySlot (no account/user active index),
	// epoch marker still prevents silent contract recreation with a conflicting TTL.
	require.NoError(s.T(), s.rdb.Del(s.ctx, clusterSlotTTLContractKey, clusterSlotTTLEpochKey, accountActiveIndexKey, userActiveIndexKey).Err())
	require.NoError(s.T(), gwCache.TrackAPIKeySlot(s.ctx, 9001, "apikey-req-1"))
	err = shortCache.VerifyClusterSlotTTL(s.ctx)
	require.Error(s.T(), err)
	require.Contains(s.T(), err.Error(), "contract key missing", "C-1: API-key-only versioned slots must block silent contract recreation")
}

func (s *ConcurrencyCacheSuite) TestBatchLoadPipeline_DoesNotSwallowCommandErrorAfterWaitKeyNil() {
	gwCache := NewConcurrencyCache(s.rdb, 60, 30).(*concurrencyCache)
	require.NoError(s.T(), gwCache.VerifyClusterSlotTTL(s.ctx))

	// Item 1 has no wait key -> pipe.Get(waitKey) returns redis.Nil as the FIRST error in pipe.Exec.
	// Item 2 has a corrupted WRONGTYPE at its slot key -> pruneAndCountSlotScript returns a Lua error.
	// Pipeline must surface item 2's error instead of masking it behind item 1's redis.Nil.
	ok, err := gwCache.AcquireAccountSlot(s.ctx, 6101, 5, "ok-req")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	require.NoError(s.T(), s.rdb.Set(s.ctx, accountSlotKey(6102), "wrongtype-string", time.Minute).Err())

	_, err = gwCache.GetAccountsLoadBatch(s.ctx, []service.AccountWithConcurrency{
		{ID: 6101, MaxConcurrency: 5},
		{ID: 6102, MaxConcurrency: 5},
	})
	require.Error(s.T(), err, "batch pipeline must propagate item-2 Lua error even when item-1 waitKey returns redis.Nil")

	now, err := gwCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	_, _, err = gwCache.readIndexLoads(s.ctx, accountSlotIndex, []string{"6101", "6102"}, now)
	require.Error(s.T(), err, "readIndexLoads must propagate item-2 Lua error even when item-1 waitKey returns redis.Nil")
}

func (s *ConcurrencyCacheSuite) TestClusterSlotTTLContract_LegacyNoEpochFailClosedAndAPIKeyOrphanAndIndexWrongtype() {
	gwCache := NewConcurrencyCache(s.rdb, 60, 30).(*concurrencyCache)
	shortCache := NewConcurrencyCache(s.rdb, 30, 30).(*concurrencyCache)
	fortyCache := NewConcurrencyCache(s.rdb, 40, 30).(*concurrencyCache)

	// Failure Injection 1a (C-1): Legacy pre-WP4-1 namespace (NO contractKey, NO epochKey, NO :exp)
	// holding a 35m-old live slot written by a 60m baseline process.
	// BOTH a misconfigured 30m process AND a 60m process MUST fail closed on VerifyClusterSlotTTL
	// without heuristic key-TTL inference; zero legacy slots may be pruned before explicit contract init.
	now, err := gwCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	legacyAccID := int64(7701)
	legacySlotKey := accountSlotKey(legacyAccID)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, legacySlotKey, redis.Z{
		Score:  float64(now - 35*60),
		Member: "legacy-60m-35m-live",
	}).Err())
	require.NoError(s.T(), s.rdb.Expire(s.ctx, legacySlotKey, 25*time.Minute).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountActiveIndexKey, redis.Z{
		Score:  float64(now - 1),
		Member: strconv.FormatInt(legacyAccID, 10),
	}).Err())

	err = shortCache.VerifyClusterSlotTTL(s.ctx)
	require.Error(s.T(), err, "C-1: 30m process must NOT auto-register contract on legacy non-empty namespace")
	require.Contains(s.T(), err.Error(), "legacy non-empty")
	exists, err := s.rdb.Exists(s.ctx, clusterSlotTTLContractKey).Result()
	require.NoError(s.T(), err)
	require.Zero(s.T(), exists, "C-1: rejected process must leave contract key absent")

	// Without contract, direct GetAccountConcurrency/AcquireAccountSlot must NOT prune unversioned legacy live slot.
	cnt, err := shortCache.GetAccountConcurrency(s.ctx, legacyAccID)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 1, cnt, "C-1: 30m direct read must not prune legacy no-:exp live slot without contract")
	require.Error(s.T(), shortCache.CleanupExpiredAccountSlotKeys(s.ctx))

	members, err := s.rdb.ZRange(s.ctx, legacySlotKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), []string{"legacy-60m-35m-live"}, members, "C-1: legacy 60m live slot must remain untouched")

	// Counterexample regression (C-1 R5): old 30m process wrote A (now-10m), later B refreshed key TTL to 30m
	// and B was removed -> key TTL is 30m while maxScore is now-10m (key-TTL heuristic would infer ~40m!).
	// Neither 40m nor 30m may auto-register on a non-empty legacy namespace without explicit operator contract.
	require.NoError(s.T(), s.rdb.Del(s.ctx, legacySlotKey, accountActiveIndexKey).Err())
	counterExKey := accountSlotKey(7703)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, counterExKey, redis.Z{
		Score:  float64(now - 10*60),
		Member: "legacy-30m-A",
	}).Err())
	require.NoError(s.T(), s.rdb.Expire(s.ctx, counterExKey, 30*time.Minute).Err())
	require.Error(s.T(), fortyCache.VerifyClusterSlotTTL(s.ctx), "C-1: 40m process must NOT pass via key-TTL heuristic")
	require.Error(s.T(), shortCache.VerifyClusterSlotTTL(s.ctx), "C-1: non-empty legacy namespace requires explicit contract init")
	exists, err = s.rdb.Exists(s.ctx, clusterSlotTTLContractKey).Result()
	require.NoError(s.T(), err)
	require.Zero(s.T(), exists)

	// Explicit operator-trusted contract initialization (runbook: SET concurrency:cluster:slot_ttl_seconds:v1 3600 NX)
	// lets matching 60m instances take over O(1) while rejecting misconfigured 30m instances and preserving live slots.
	require.NoError(s.T(), s.rdb.Del(s.ctx, counterExKey).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, legacySlotKey, redis.Z{
		Score:  float64(now - 35*60),
		Member: "legacy-60m-35m-live",
	}).Err())
	require.NoError(s.T(), s.rdb.SetNX(s.ctx, clusterSlotTTLContractKey, "3600", 0).Err())
	require.NoError(s.T(), gwCache.VerifyClusterSlotTTL(s.ctx))
	require.Error(s.T(), shortCache.VerifyClusterSlotTTL(s.ctx))
	members, err = s.rdb.ZRange(s.ctx, legacySlotKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), []string{"legacy-60m-35m-live"}, members)

	// Failure Injection 1b (C-1): Concurrent legacy writers writing unindexed/indexed 60m slots while 30m probes
	// VerifyClusterSlotTTL on a non-empty legacy namespace: atomic Lua SCAN+check rejects every 30m registration.
	require.NoError(s.T(), s.rdb.Del(s.ctx, clusterSlotTTLContractKey, clusterSlotTTLEpochKey, legacySlotKey, accountActiveIndexKey).Err())
	pinnedLegacyKey := accountSlotKey(7704)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, pinnedLegacyKey, redis.Z{
		Score:  float64(now - 35*60),
		Member: "concurrent-legacy-60m-live",
	}).Err())
	var legacyWG sync.WaitGroup
	stopLegacy := make(chan struct{})
	legacyWG.Add(1)
	go func() {
		defer legacyWG.Done()
		for i := 0; ; i++ {
			select {
			case <-stopLegacy:
				return
			default:
				k := apiKeySlotKey(int64(8000 + (i % 8)))
				_ = s.rdb.ZAdd(s.ctx, k, redis.Z{Score: float64(now - 35*60), Member: fmt.Sprintf("legacy-%d", i)}).Err()
			}
		}
	}()
	for range 15 {
		require.Error(s.T(), shortCache.VerifyClusterSlotTTL(s.ctx),
			"C-1: concurrent legacy writes must never allow 30m process to commit conflicting contract")
	}
	close(stopLegacy)
	legacyWG.Wait()
	exists, err = s.rdb.Exists(s.ctx, clusterSlotTTLContractKey).Result()
	require.NoError(s.T(), err)
	require.Zero(s.T(), exists)
	members, err = s.rdb.ZRange(s.ctx, pinnedLegacyKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), []string{"concurrent-legacy-60m-live"}, members)

	// Clean up temporary concurrent keys for next sub-check.
	for i := int64(8000); i < 8008; i++ {
		_ = s.rdb.Del(s.ctx, apiKeySlotKey(i)).Err()
	}
	_ = s.rdb.Del(s.ctx, pinnedLegacyKey).Err()

	// Failure Injection 1c (C-1): Legacy 24h contract expired, NO epochKey, empty account/user indices,
	// ONLY an orphaned legacy API-key :exp key remains in Redis (written directly without new epoch code).
	require.NoError(s.T(), s.rdb.Del(s.ctx, clusterSlotTTLContractKey, clusterSlotTTLEpochKey, accountActiveIndexKey, userActiveIndexKey).Err())
	orphanAPIKeySlot := apiKeySlotKey(9901)
	require.NoError(s.T(), s.rdb.HSet(s.ctx, slotExpiryKey(orphanAPIKeySlot), "api-key-60m-live", 3600).Err())

	err = shortCache.VerifyClusterSlotTTL(s.ctx)
	require.Error(s.T(), err, "C-1: orphaned legacy API-key :exp key without epoch must block conflicting contract registration")
	require.Contains(s.T(), err.Error(), "contract key missing")
	exists, err = s.rdb.Exists(s.ctx, clusterSlotTTLContractKey).Result()
	require.NoError(s.T(), err)
	require.Zero(s.T(), exists)

	// Failure Injection 1d (M-1): Corrupted active index WRONGTYPE must fail BEFORE writing any slot or :exp
	// so AcquireAccountSlot leaves zero orphaned slot consuming concurrency capacity.
	require.NoError(s.T(), s.rdb.Del(s.ctx, orphanAPIKeySlot, slotExpiryKey(orphanAPIKeySlot)).Err())
	require.NoError(s.T(), gwCache.VerifyClusterSlotTTL(s.ctx))
	require.NoError(s.T(), s.rdb.Set(s.ctx, accountActiveIndexKey, "corrupted-wrongtype", time.Minute).Err())

	wrongTypeAccID := int64(7705)
	acquired, err := gwCache.AcquireAccountSlot(s.ctx, wrongTypeAccID, 5, "orphan-check-req")
	require.Error(s.T(), err, "M-1: corrupted active index must fail AcquireAccountSlot")
	require.False(s.T(), acquired)
	card, err := s.rdb.ZCard(s.ctx, accountSlotKey(wrongTypeAccID)).Result()
	require.NoError(s.T(), err)
	require.Zero(s.T(), card, "M-1: failed AcquireAccountSlot must leave zero orphaned slot in ZSET")
	expExists, err := s.rdb.Exists(s.ctx, slotExpiryKey(accountSlotKey(wrongTypeAccID))).Result()
	require.NoError(s.T(), err)
	require.Zero(s.T(), expExists, "M-1: failed AcquireAccountSlot must leave zero orphaned :exp hash")
}

func (s *ConcurrencyCacheSuite) TestConcurrencySlotAndCleanup_ConcurrentInterleaving() {
	accountID := int64(951)
	slotKey := fmt.Sprintf("%s%d", accountSlotKeyPrefix, accountID)
	require.NoError(s.T(), s.rawCache.VerifyClusterSlotTTL(s.ctx))

	// Hold a pinned live slot throughout concurrent acquire/release/wait/cleanup interleaving.
	ok, err := s.cache.AcquireAccountSlot(s.ctx, accountID, 100, "pinned-live-slot")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	var wg sync.WaitGroup
	errCh := make(chan error, 64)

	for g := range 6 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 20 {
				reqID := fmt.Sprintf("interleave-%d-%d", worker, i)
				acquired, err := s.cache.AcquireAccountSlot(s.ctx, accountID, 100, reqID)
				if err != nil {
					errCh <- err
					return
				}
				if acquired {
					if _, err := s.cache.IncrementAccountWaitCount(s.ctx, accountID, 100); err != nil {
						errCh <- err
						return
					}
					_ = s.cache.DecrementAccountWaitCount(s.ctx, accountID)
					if err := s.cache.ReleaseAccountSlot(s.ctx, accountID, reqID); err != nil {
						errCh <- err
						return
					}
				}
			}
		}(g)
	}

	// Concurrent cleanup sweeps running alongside live traffic.
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 15 {
				if err := s.cache.CleanupExpiredAccountSlotKeys(s.ctx); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		require.NoError(s.T(), err)
	}

	// The pinned live slot and active index entry must still be intact.
	members, err := s.rdb.ZRange(s.ctx, slotKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), []string{"pinned-live-slot"}, members)
	_, err = s.rdb.ZScore(s.ctx, accountActiveIndexKey, strconv.FormatInt(accountID, 10)).Result()
	require.NoError(s.T(), err, "active index entry must remain while pinned live slot exists")

	require.NoError(s.T(), s.cache.ReleaseAccountSlot(s.ctx, accountID, "pinned-live-slot"))
}

func (s *ConcurrencyCacheSuite) TestClusterSlotTTLContract_EmptyAutoInitStillPreservesStrayPreWP41SlotAndBoundedIndex() {
	shortCache := NewConcurrencyCache(s.rdb, 30, 30).(*concurrencyCache)

	// Step 1: 30m process auto-registers contract=1800 on a momentarily empty Redis namespace.
	require.NoError(s.T(), shortCache.VerifyClusterSlotTTL(s.ctx))

	// Step 2 (C-1 R6 counterexample): a stray un-upgraded pre-WP4-1 60m writer later writes
	// an unversioned (no :exp) slot with Redis EXPIRE 25m remaining (score = now - 35m).
	now, err := shortCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	strayAccID := int64(9801)
	strayKey := accountSlotKey(strayAccID)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, strayKey, redis.Z{
		Score:  float64(now - 35*60),
		Member: "stray-pre-wp41-60m-live",
	}).Err())
	require.NoError(s.T(), s.rdb.Expire(s.ctx, strayKey, 25*time.Minute).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountActiveIndexKey, redis.Z{
		Score:  float64(now - 1),
		Member: strconv.FormatInt(strayAccID, 10),
	}).Err())

	// Even though contractKey == 1800 matches shortCache, verifyAndPruneSlots MUST NOT prune
	// a no-:exp member while TTL(slotKey) > 0 across read, acquire, batch-load, and cleanup paths.
	cnt, err := shortCache.GetAccountConcurrency(s.ctx, strayAccID)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 1, cnt, "C-1: 30m read must not prune stray pre-WP4-1 60m live slot")

	loads, err := shortCache.GetAccountsLoadBatch(s.ctx, []service.AccountWithConcurrency{{ID: strayAccID, MaxConcurrency: 5}})
	require.NoError(s.T(), err)
	require.Equal(s.T(), 1, loads[strayAccID].CurrentConcurrency)

	acquired, err := shortCache.AcquireAccountSlot(s.ctx, strayAccID, 5, "short-30m-coexist")
	require.NoError(s.T(), err)
	require.True(s.T(), acquired)

	require.NoError(s.T(), shortCache.CleanupExpiredAccountSlotKeys(s.ctx))
	require.NoError(s.T(), shortCache.CleanupStaleProcessSlots(s.ctx, "short-"))

	members, err := s.rdb.ZRange(s.ctx, strayKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.ElementsMatch(s.T(), []string{"stray-pre-wp41-60m-live", "short-30m-coexist"}, members,
		"C-1: stray pre-WP4-1 60m live slot with positive Redis EXPIRE must survive 30m pruning")

	// Step 3 (C-1 Medium perf bound): large active index (>200 entries) with contract/epoch absent
	// must fail closed via bounded sampling (<=200 probes) without full ZRANGE 0 -1 traversal.
	require.NoError(s.T(), s.rdb.Del(s.ctx, clusterSlotTTLContractKey, clusterSlotTTLEpochKey, strayKey, slotExpiryKey(strayKey), accountActiveIndexKey).Err())
	bulkMembers := make([]redis.Z, 0, 260)
	for i := 0; i < 260; i++ {
		bulkMembers = append(bulkMembers, redis.Z{
			Score:  float64(now + 60),
			Member: strconv.Itoa(20000 + i),
		})
	}
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, accountActiveIndexKey, bulkMembers...).Err())
	err = shortCache.VerifyClusterSlotTTL(s.ctx)
	require.Error(s.T(), err, "C-1: non-empty large active index must fail closed without auto-registering contract")
	exists, err := s.rdb.Exists(s.ctx, clusterSlotTTLContractKey).Result()
	require.NoError(s.T(), err)
	require.Zero(s.T(), exists)

	// Step 4 (R7-M1): a crashed unversioned (no-:exp) legacy slot with short remaining TTL
	// MUST NOT leak capacity permanently even when newer WP4-1+ slots keep refreshing slotKey's EXPIRE.
	require.NoError(s.T(), s.rdb.Del(s.ctx, accountActiveIndexKey).Err())
	require.NoError(s.T(), shortCache.VerifyClusterSlotTTL(s.ctx))
	crashedAccID := int64(9802)
	crashedKey := accountSlotKey(crashedAccID)
	now, err = shortCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	// Legacy crashed slot has only 2 seconds remaining out of a 60m lifetime.
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, crashedKey, redis.Z{
		Score:  float64(now - 3598),
		Member: "crashed-legacy-60m-slot",
	}).Err())
	require.NoError(s.T(), s.rdb.Expire(s.ctx, crashedKey, 2*time.Second).Err())

	// Concurrency max=2: WP4-1+ slot acquires the 2nd slot and refreshes slotKey EXPIRE to 30m,
	// anchoring crashed-legacy-60m-slot's remaining 2s TTL in :exp before extending slotKey.
	ok, err := shortCache.AcquireAccountSlot(s.ctx, crashedAccID, 2, "wp41-churn-1")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	// Before 2s elapse, legacy slot is still live (2/2 occupied, 3rd rejected).
	ok, err = shortCache.AcquireAccountSlot(s.ctx, crashedAccID, 2, "wp41-churn-denied")
	require.NoError(s.T(), err)
	require.False(s.T(), ok, "R7-M1: anchored legacy slot must remain protected before its true remaining TTL elapses")

	// Churn new slots across the 2s expiry boundary so slotKey's EXPIRE stays refreshed at ~30m.
	require.NoError(s.T(), shortCache.ReleaseAccountSlot(s.ctx, crashedAccID, "wp41-churn-1"))
	time.Sleep(3 * time.Second)

	// Now crashed-legacy-60m-slot's anchored remaining TTL has expired -> MUST be pruned,
	// restoring full capacity=2 even though slotKey still has ~30m EXPIRE!
	ok, err = shortCache.AcquireAccountSlot(s.ctx, crashedAccID, 2, "wp41-reclaimed-1")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	ok, err = shortCache.AcquireAccountSlot(s.ctx, crashedAccID, 2, "wp41-reclaimed-2")
	require.NoError(s.T(), err)
	require.True(s.T(), ok, "R7-M1: crashed unversioned legacy slot must be reclaimed once its anchored remaining TTL expires")
	members, err = s.rdb.ZRange(s.ctx, crashedKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.ElementsMatch(s.T(), []string{"wp41-reclaimed-1", "wp41-reclaimed-2"}, members)

	// Step 5 (R8-M1): an orphan :exp field left by a legacy ZREM-only release makes HLEN == ZCARD
	// even while another unversioned crashed slot remains in the ZSET. verifyAndPruneSlots MUST
	// still detect hasUnversioned=true and anchor that crashed slot before extending slotKey's EXPIRE.
	orphanAccID := int64(9803)
	orphanKey := accountSlotKey(orphanAccID)
	now, err = shortCache.redisUnixSeconds(s.ctx)
	require.NoError(s.T(), err)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, orphanKey, redis.Z{
		Score:  float64(now - 3598),
		Member: "masked-crashed-legacy-slot",
	}).Err())
	// Inject an orphan field in :exp so HLEN == ZCARD == 1 (masking the missing entry for masked-crashed-legacy-slot).
	require.NoError(s.T(), s.rdb.HSet(s.ctx, slotExpiryKey(orphanKey), "orphan-released-by-legacy", 3600).Err())
	require.NoError(s.T(), s.rdb.Expire(s.ctx, orphanKey, 2*time.Second).Err())
	require.NoError(s.T(), s.rdb.Expire(s.ctx, slotExpiryKey(orphanKey), 2*time.Second).Err())

	ok, err = shortCache.AcquireAccountSlot(s.ctx, orphanAccID, 2, "wp41-orphan-mask-1")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	require.NoError(s.T(), shortCache.ReleaseAccountSlot(s.ctx, orphanAccID, "wp41-orphan-mask-1"))
	time.Sleep(3 * time.Second)

	ok, err = shortCache.AcquireAccountSlot(s.ctx, orphanAccID, 2, "wp41-orphan-reclaimed-1")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	ok, err = shortCache.AcquireAccountSlot(s.ctx, orphanAccID, 2, "wp41-orphan-reclaimed-2")
	require.NoError(s.T(), err)
	require.True(s.T(), ok, "R8-M1: orphan :exp field must NOT mask unversioned crashed slot from TTL anchoring")
	members, err = s.rdb.ZRange(s.ctx, orphanKey, 0, -1).Result()
	require.NoError(s.T(), err)
	require.ElementsMatch(s.T(), []string{"wp41-orphan-reclaimed-1", "wp41-orphan-reclaimed-2"}, members)

	// Step 6 (R9-M1 / R10-M1): cross-second sub-second remaining TTL (e.g. at S.750s with
	// PExpire 450ms -> true expiry at S+1.200s -> integer TTL == 0 in Redis 8.4) MUST include
	// Redis TIME's fractional milliseconds when rounding up (anchored expiry >= S+2, NEVER S+1
	// which would prematurely prune at S+1.000s), and MUST still reclaim within ~3s.
	subsecAccID := int64(9804)
	subsecKey := accountSlotKey(subsecAccID)
	var baseSec int64
	for {
		tNow, timeErr := s.rdb.Time(s.ctx).Result()
		require.NoError(s.T(), timeErr)
		ms := tNow.Nanosecond() / int(time.Millisecond)
		if ms >= 700 && ms <= 880 {
			baseSec = tNow.Unix()
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	legacyScore := baseSec - 3599
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, subsecKey, redis.Z{
		Score:  float64(legacyScore),
		Member: "subsec-live-legacy-slot",
	}).Err())
	require.NoError(s.T(), s.rdb.PExpire(s.ctx, subsecKey, 450*time.Millisecond).Err())

	// Acquire 2nd slot immediately at ~baseSec.700-880s while ~450ms remain (true expiry > baseSec+1.15s):
	// anchored expiry (legacyScore + writerTTL) MUST be >= baseSec+2 so it CANNOT prune at baseSec+1.000s.
	ok, err = shortCache.AcquireAccountSlot(s.ctx, subsecAccID, 2, "wp41-subsec-1")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	anchoredStr, err := s.rdb.HGet(s.ctx, slotExpiryKey(subsecKey), "subsec-live-legacy-slot").Result()
	require.NoError(s.T(), err)
	anchoredTTL, err := strconv.ParseInt(anchoredStr, 10, 64)
	require.NoError(s.T(), err)
	require.GreaterOrEqual(s.T(), legacyScore+anchoredTTL, baseSec+2,
		"R10-M1: cross-second 450ms PTTL anchored at >=.700s must not expire early at baseSec+1.000s")
	ok, err = shortCache.AcquireAccountSlot(s.ctx, subsecAccID, 2, "wp41-subsec-denied")
	require.NoError(s.T(), err)
	require.False(s.T(), ok, "R9-M1: legacy slot with 450ms remaining (TTL==0) must NOT be pruned prematurely")

	// After 3 seconds elapse, anchored expiry (baseSec+2) has passed -> MUST be reclaimed even though slotKey has ~30m EXPIRE.
	require.NoError(s.T(), shortCache.ReleaseAccountSlot(s.ctx, subsecAccID, "wp41-subsec-1"))
	time.Sleep(3 * time.Second)
	ok, err = shortCache.AcquireAccountSlot(s.ctx, subsecAccID, 2, "wp41-subsec-reclaimed-1")
	require.NoError(s.T(), err)
	require.True(s.T(), ok)
	ok, err = shortCache.AcquireAccountSlot(s.ctx, subsecAccID, 2, "wp41-subsec-reclaimed-2")
	require.NoError(s.T(), err)
	require.True(s.T(), ok, "R9-M1/R10-M1: sub-second anchored legacy slot must be reclaimed once its conservative anchor expires")
}

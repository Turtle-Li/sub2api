//go:build integration

package repository

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type UserMsgQueueCacheSuite struct {
	IntegrationRedisSuite
	cache *userMsgQueueCache
}

func TestUserMsgQueueCacheSuite(t *testing.T) {
	suite.Run(t, new(UserMsgQueueCacheSuite))
}

func (s *UserMsgQueueCacheSuite) SetupTest() {
	s.IntegrationRedisSuite.SetupTest()
	s.cache = NewUserMsgQueueCache(s.rdb).(*userMsgQueueCache)
}

func (s *UserMsgQueueCacheSuite) TestAcquireLockWritesIndexAndReleaseRemovesIt() {
	accountID := int64(701)
	nowMs, err := s.cache.GetCurrentTimeMs(s.ctx)
	require.NoError(s.T(), err)

	acquired, err := s.cache.AcquireLock(s.ctx, accountID, "req-701", 10_000)
	require.NoError(s.T(), err)
	require.True(s.T(), acquired)

	score, err := s.rdb.ZScore(s.ctx, umqLockIndexKey, "701").Result()
	require.NoError(s.T(), err)
	require.Greater(s.T(), int64(score), nowMs)

	released, err := s.cache.ReleaseLock(s.ctx, accountID, "req-701")
	require.NoError(s.T(), err)
	require.True(s.T(), released)

	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, "701").Result()
	require.ErrorIs(s.T(), err, redis.Nil)
}

func (s *UserMsgQueueCacheSuite) TestReconcileExpiredLockCandidatesRemovesNaturallyExpiredLockIndex() {
	accountID := int64(702)
	acquired, err := s.cache.AcquireLock(s.ctx, accountID, "req-702", 20)
	require.NoError(s.T(), err)
	require.True(s.T(), acquired)

	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, "702").Result()
	require.NoError(s.T(), err)
	require.Eventually(s.T(), func() bool {
		_, err := s.rdb.Get(s.ctx, umqLockKey(accountID)).Result()
		return errors.Is(err, redis.Nil)
	}, time.Second, 10*time.Millisecond)

	cleaned, err := s.cache.ReconcileExpiredLockCandidates(s.ctx, 1000)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 0, cleaned)

	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, "702").Result()
	require.ErrorIs(s.T(), err, redis.Nil)
}

func (s *UserMsgQueueCacheSuite) TestReconcileExpiredLockCandidatesRefreshesLiveLockIndex() {
	accountID := int64(703)
	nowMs, err := s.cache.GetCurrentTimeMs(s.ctx)
	require.NoError(s.T(), err)
	require.NoError(s.T(), s.rdb.Set(s.ctx, umqLockKey(accountID), "req-703", time.Minute).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, umqLockIndexKey, redis.Z{
		Score:  float64(nowMs - 1),
		Member: "703",
	}).Err())

	cleaned, err := s.cache.ReconcileExpiredLockCandidates(s.ctx, 1000)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 0, cleaned)

	score, err := s.rdb.ZScore(s.ctx, umqLockIndexKey, "703").Result()
	require.NoError(s.T(), err)
	require.Greater(s.T(), int64(score), nowMs)
	exists, err := s.rdb.Exists(s.ctx, umqLockKey(accountID)).Result()
	require.NoError(s.T(), err)
	require.EqualValues(s.T(), 1, exists)
}

func (s *UserMsgQueueCacheSuite) TestReconcileExpiredLockCandidatesDeletesNoTTLLock() {
	accountID := int64(704)
	nowMs, err := s.cache.GetCurrentTimeMs(s.ctx)
	require.NoError(s.T(), err)
	require.NoError(s.T(), s.rdb.Set(s.ctx, umqLockKey(accountID), "req-704", 0).Err())
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, umqLockIndexKey, redis.Z{
		Score:  float64(nowMs),
		Member: "704",
	}).Err())

	cleaned, err := s.cache.ReconcileExpiredLockCandidates(s.ctx, 1000)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 1, cleaned)

	exists, err := s.rdb.Exists(s.ctx, umqLockKey(accountID)).Result()
	require.NoError(s.T(), err)
	require.EqualValues(s.T(), 0, exists)
	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, "704").Result()
	require.ErrorIs(s.T(), err, redis.Nil)
}

func (s *UserMsgQueueCacheSuite) TestReconcileExpiredLockCandidatesRemovesInvalidMember() {
	nowMs, err := s.cache.GetCurrentTimeMs(s.ctx)
	require.NoError(s.T(), err)
	require.NoError(s.T(), s.rdb.ZAdd(s.ctx, umqLockIndexKey, redis.Z{
		Score:  float64(nowMs),
		Member: "not-an-account-id",
	}).Err())

	cleaned, err := s.cache.ReconcileExpiredLockCandidates(s.ctx, 1000)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 0, cleaned)

	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, "not-an-account-id").Result()
	require.True(s.T(), errors.Is(err, redis.Nil))
}

func (s *UserMsgQueueCacheSuite) TestAcquireLockBusyPathReindexesUnindexedLiveLock() {
	// 模拟索引丢失的存量锁（升级窗口/索引写失败/释放竞态误删）：
	// 锁存在且有 TTL，但索引里没有对应 member。
	accountID := int64(705)
	nowMs, err := s.cache.GetCurrentTimeMs(s.ctx)
	require.NoError(s.T(), err)
	require.NoError(s.T(), s.rdb.Set(s.ctx, umqLockKey(accountID), "holder-705", time.Minute).Err())

	// 另一个请求争锁失败，应顺手把观测到的持有者锁回填进索引。
	acquired, err := s.cache.AcquireLock(s.ctx, accountID, "contender-705", 10_000)
	require.NoError(s.T(), err)
	require.False(s.T(), acquired)

	score, err := s.rdb.ZScore(s.ctx, umqLockIndexKey, "705").Result()
	require.NoError(s.T(), err, "busy acquire should re-index the observed live lock")
	require.Greater(s.T(), int64(score), nowMs)
	// 锁本身不应被争锁方改动。
	val, err := s.rdb.Get(s.ctx, umqLockKey(accountID)).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), "holder-705", val)
}

func (s *UserMsgQueueCacheSuite) TestAcquireLockBusyPathMakesNoTTLLockReconcilable() {
	// PTTL == -1 的异常锁若不在索引中，永远不会被 reconcile 发现；
	// 争锁失败路径必须以“已到期候选”的 score 回填它，形成自愈闭环。
	accountID := int64(706)
	require.NoError(s.T(), s.rdb.Set(s.ctx, umqLockKey(accountID), "holder-706", 0).Err())

	acquired, err := s.cache.AcquireLock(s.ctx, accountID, "contender-706", 10_000)
	require.NoError(s.T(), err)
	require.False(s.T(), acquired)

	nowMs, err := s.cache.GetCurrentTimeMs(s.ctx)
	require.NoError(s.T(), err)
	score, err := s.rdb.ZScore(s.ctx, umqLockIndexKey, "706").Result()
	require.NoError(s.T(), err, "busy acquire should index the anomalous lock")
	require.LessOrEqual(s.T(), int64(score), nowMs, "anomalous lock should be an immediately-expired candidate")

	cleaned, err := s.cache.ReconcileExpiredLockCandidates(s.ctx, 1000)
	require.NoError(s.T(), err)
	require.Equal(s.T(), 1, cleaned, "reconcile should delete the no-TTL lock")

	exists, err := s.rdb.Exists(s.ctx, umqLockKey(accountID)).Result()
	require.NoError(s.T(), err)
	require.EqualValues(s.T(), 0, exists, "queue is unblocked after reconcile")
	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, "706").Result()
	require.ErrorIs(s.T(), err, redis.Nil)
}

func (s *UserMsgQueueCacheSuite) TestReconcileLockScriptPreservesNewerReacquiredLockAndCleansOrphan() {
	accountID := int64(707)
	member := "707"

	// Simulate another gateway re-acquiring the lock with a fresh 30s TTL after
	// an older sweep pass already observed member "707" as a stale candidate.
	ok, err := s.cache.AcquireLock(s.ctx, accountID, "req-reacquired", 30_000)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	nowMs, err := s.cache.GetCurrentTimeMs(s.ctx)
	require.NoError(s.T(), err)

	res, err := reconcileLockScript.Run(s.ctx, s.rdb, []string{umqLockKey(accountID), umqLockIndexKey}, member).Result()
	require.NoError(s.T(), err)
	status, err := redisScriptInt64At(res, 0)
	require.NoError(s.T(), err)
	require.EqualValues(s.T(), 1, status, "reconcileLockScript must preserve live re-acquired lock")

	score, err := s.rdb.ZScore(s.ctx, umqLockIndexKey, member).Result()
	require.NoError(s.T(), err, "newer re-acquired lock index entry must not be removed by stale sweep")
	require.Greater(s.T(), int64(score), nowMs+15_000)

	// Once the lock key is gone, atomic reconcile removes the orphan index entry.
	require.NoError(s.T(), s.rdb.Del(s.ctx, umqLockKey(accountID)).Err())
	res, err = reconcileLockScript.Run(s.ctx, s.rdb, []string{umqLockKey(accountID), umqLockIndexKey}, member).Result()
	require.NoError(s.T(), err)
	status, err = redisScriptInt64At(res, 0)
	require.NoError(s.T(), err)
	require.EqualValues(s.T(), -2, status)

	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, member).Result()
	require.ErrorIs(s.T(), err, redis.Nil)
}

func (s *UserMsgQueueCacheSuite) TestCrossGenerationLongShortTTLReleasePreservesShorterNewLockIndex() {
	accountID := int64(710)
	member := "710"

	// Generation 1: lock A acquired with long 60s TTL.
	ok, err := s.cache.AcquireLock(s.ctx, accountID, "gen1-long-60s", 60_000)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	// Generation 1 releases atomically (DEL lock + ZREM index in single Lua).
	released, err := s.cache.ReleaseLock(s.ctx, accountID, "gen1-long-60s")
	require.NoError(s.T(), err)
	require.True(s.T(), released)

	// Generation 2: lock B immediately re-acquires with much shorter 5s TTL.
	nowMs, err := s.cache.GetCurrentTimeMs(s.ctx)
	require.NoError(s.T(), err)
	ok, err = s.cache.AcquireLock(s.ctx, accountID, "gen2-short-5s", 5_000)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	// Index score MUST reflect Generation 2's 5s deadline (not stale Generation 1's 60s score).
	score, err := s.rdb.ZScore(s.ctx, umqLockIndexKey, member).Result()
	require.NoError(s.T(), err, "M-1: Generation 2 lock must stay indexed")
	require.GreaterOrEqual(s.T(), int64(score), nowMs+2_000)
	require.LessOrEqual(s.T(), int64(score), nowMs+8_000, "M-1: Generation 2 index must not retain stale 60s score from Generation 1")

	// Late/duplicate release from Generation 1 must be a no-op and must NOT delete Generation 2's lock or index.
	released, err = s.cache.ReleaseLock(s.ctx, accountID, "gen1-long-60s")
	require.NoError(s.T(), err)
	require.False(s.T(), released)

	holder, err := s.rdb.Get(s.ctx, umqLockKey(accountID)).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), "gen2-short-5s", holder)

	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, member).Result()
	require.NoError(s.T(), err, "M-1: stale Generation 1 release must never remove Generation 2's index")

	// Background reconcile must also preserve Generation 2's live lock and index.
	cleaned, err := s.cache.ReconcileExpiredLockCandidates(s.ctx, 100)
	require.NoError(s.T(), err)
	require.Zero(s.T(), cleaned)
	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, member).Result()
	require.NoError(s.T(), err)

	released, err = s.cache.ReleaseLock(s.ctx, accountID, "gen2-short-5s")
	require.NoError(s.T(), err)
	require.True(s.T(), released)
	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, member).Result()
	require.ErrorIs(s.T(), err, redis.Nil)
}

func (s *UserMsgQueueCacheSuite) TestAcquireReleaseAndReconcile_ConcurrentInterleaving() {
	accountID := int64(708)
	pinnedAccountID := int64(709)

	// Hold a pinned live lock BEFORE concurrency storm begins, without re-acquiring at the end,
	// to prove concurrent reconcile/contention never strips its tracking index.
	ok, err := s.cache.AcquireLock(s.ctx, pinnedAccountID, "pinned-live-holder", 15_000)
	require.NoError(s.T(), err)
	require.True(s.T(), ok)

	var wg sync.WaitGroup
	errCh := make(chan error, 64)

	for g := range 4 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 25 {
				// Contend on pinnedAccountID (must fail to acquire, must not drop index).
				if got, err := s.cache.AcquireLock(s.ctx, pinnedAccountID, fmt.Sprintf("contender-%d-%d", worker, i), 2000); err != nil {
					errCh <- err
					return
				} else if got {
					errCh <- fmt.Errorf("contender unexpectedly stole pinned lock")
					return
				}

				// Churn long/short TTL locks on accountID.
				ttlMs := 60_000
				if i%2 == 1 {
					ttlMs = 3_000
				}
				reqID := fmt.Sprintf("umq-%d-%d", worker, i)
				acquired, err := s.cache.AcquireLock(s.ctx, accountID, reqID, ttlMs)
				if err != nil {
					errCh <- err
					return
				}
				if acquired {
					if _, err := s.cache.ReleaseLock(s.ctx, accountID, reqID); err != nil {
						errCh <- err
						return
					}
				}
			}
		}(g)
	}

	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				if _, err := s.cache.ReconcileExpiredLockCandidates(s.ctx, 100); err != nil {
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

	// Verify pinned live lock and its tracking index survived the storm WITHOUT re-acquiring.
	holder, err := s.rdb.Get(s.ctx, umqLockKey(pinnedAccountID)).Result()
	require.NoError(s.T(), err)
	require.Equal(s.T(), "pinned-live-holder", holder)
	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, "709").Result()
	require.NoError(s.T(), err, "M-1: pre-existing live UMQ lock must remain indexed without re-acquisition")

	// Churned accountID has released all locks and must leave zero stale index residue.
	_, err = s.rdb.ZScore(s.ctx, umqLockIndexKey, "708").Result()
	require.ErrorIs(s.T(), err, redis.Nil, "M-1: fully released account must not leave stale index entry")

	released, err := s.cache.ReleaseLock(s.ctx, pinnedAccountID, "pinned-live-holder")
	require.NoError(s.T(), err)
	require.True(s.T(), released)
}

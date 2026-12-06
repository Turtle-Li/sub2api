package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// Redis Key 模式（使用 hash tag 确保 Redis Cluster 下同一 accountID 的 key 落入同一 slot）
// 格式: umq:{accountID}:lock / umq:{accountID}:last
const (
	umqKeyPrefix  = "umq:"
	umqLockSuffix = ":lock" // STRING (requestID), PX lockTtlMs
	umqLastSuffix = ":last" // STRING (毫秒时间戳), EX 60s

	// 锁索引用来替代后台清理对 umq:*:lock 的全量 SCAN。
	// member 是 accountID，score 是锁预计过期的 Redis Unix 毫秒时间戳。
	umqLockIndexKey              = "umq:lock:index" // ZSET member=accountID, score=lockExpireAtUnixMs
	umqLockIndexCleanupBatchSize = 1000
)

// Lua 脚本：原子获取串行锁并同步维护锁索引（M-1）：
// KEYS[1] = lockKey, KEYS[2] = umqLockIndexKey
// ARGV[1] = requestID, ARGV[2] = lockTtlMs, ARGV[3] = member (accountID)
// 抢到新锁或重入续租时在同一原子脚本内精确写入本代锁的到期毫秒（避免跨代际旧分数残留）；
// 锁被他人持有时回填当前持有者的真实 PTTL 作为自愈索引（PTTL == -1 写当前毫秒以便 reconcile 清理）。
var acquireLockScript = redis.NewScript(`
redis.replicate_commands()
local lockKey = KEYS[1]
local indexKey = KEYS[2]
local reqID = ARGV[1]
local ttl = tonumber(ARGV[2])
local member = ARGV[3]

local t = redis.call('TIME')
local ms = tonumber(t[1])*1000 + math.floor(tonumber(t[2])/1000)

local cur = redis.call('GET', lockKey)
if cur == reqID then
    redis.call('PEXPIRE', lockKey, ttl)
    local expireAt = ms + ttl
    redis.call('ZADD', indexKey, expireAt, member)
    return {1, expireAt}
end
if cur ~= false then
    local pttl = redis.call('PTTL', lockKey)
    local expireAt = ms
    if pttl and pttl > 0 then
        expireAt = ms + pttl
    end
    redis.call('ZADD', indexKey, expireAt, member)
    return {0, expireAt}
end
redis.call('SET', lockKey, reqID, 'PX', ttl)
local expireAt = ms + ttl
redis.call('ZADD', indexKey, expireAt, member)
return {1, expireAt}
`)

// Lua 脚本：原子释放锁、记录完成时间并同步移除锁索引（M-1）：
// KEYS[1] = lockKey, KEYS[2] = lastKey, KEYS[3] = umqLockIndexKey
// ARGV[1] = requestID, ARGV[2] = member (accountID)
// DEL lockKey 与 ZREM indexKey 在同一 Redis 原子步骤内执行，新锁绝不可能夹在两者之间导致索引误删。
var releaseLockScript = redis.NewScript(`
-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
redis.replicate_commands()
local lockKey = KEYS[1]
local lastKey = KEYS[2]
local indexKey = KEYS[3]
local reqID = ARGV[1]
local member = ARGV[2]

local cur = redis.call('GET', lockKey)
if cur == reqID then
    redis.call('DEL', lockKey)
    redis.call('ZREM', indexKey, member)
    local t = redis.call('TIME')
    local ms = tonumber(t[1])*1000 + math.floor(tonumber(t[2])/1000)
    redis.call('SET', lastKey, ms, 'EX', 60)
    return 1
end
return 0
`)

// Lua 脚本：原子对账候选锁状态并同步更新/清理索引（M-1）：
// KEYS[1] = lockKey, KEYS[2] = umqLockIndexKey
// ARGV[1] = member (accountID)
// 返回状态: -2=锁不存在且已原子移除索引，-1=无 TTL 异常锁已原子删锁并移除索引，1=锁存活且已更新真实到期时间。
var reconcileLockScript = redis.NewScript(`
redis.replicate_commands()
local lockKey = KEYS[1]
local indexKey = KEYS[2]
local member = ARGV[1]

local pttl = redis.call('PTTL', lockKey)
if pttl == -2 then
    redis.call('ZREM', indexKey, member)
    return {-2, 0}
end
if pttl == -1 then
    redis.call('DEL', lockKey)
    redis.call('ZREM', indexKey, member)
    return {-1, 0}
end
local t = redis.call('TIME')
local ms = tonumber(t[1])*1000 + math.floor(tonumber(t[2])/1000)
redis.call('ZADD', indexKey, ms + pttl, member)
return {1, pttl}
`)

type userMsgQueueCache struct {
	rdb *redis.Client
}

// NewUserMsgQueueCache 创建用户消息队列缓存
func NewUserMsgQueueCache(rdb *redis.Client) service.UserMsgQueueCache {
	return &userMsgQueueCache{rdb: rdb}
}

func umqLockKey(accountID int64) string {
	// 格式: umq:{123}:lock — 花括号确保 Redis Cluster hash tag 生效
	return umqKeyPrefix + "{" + strconv.FormatInt(accountID, 10) + "}" + umqLockSuffix
}

func umqLastKey(accountID int64) string {
	// 格式: umq:{123}:last — 与 lockKey 同一 hash slot
	return umqKeyPrefix + "{" + strconv.FormatInt(accountID, 10) + "}" + umqLastSuffix
}

// AcquireLock 尝试获取账号级串行锁，并在同一原子 Lua 中同步维护锁索引。
func (c *userMsgQueueCache) AcquireLock(ctx context.Context, accountID int64, requestID string, lockTtlMs int) (bool, error) {
	key := umqLockKey(accountID)
	member := strconv.FormatInt(accountID, 10)
	result, err := acquireLockScript.Run(ctx, c.rdb, []string{key, umqLockIndexKey}, requestID, lockTtlMs, member).Result()
	if err != nil {
		return false, fmt.Errorf("umq acquire lock: %w", err)
	}
	acquired, err := redisScriptInt64At(result, 0)
	if err != nil {
		return false, fmt.Errorf("umq parse acquire lock result: %w", err)
	}
	return acquired == 1, nil
}

// ReleaseLock 原子释放锁、记录完成时间并移除本代锁索引，消除跨代际锁索引误删竞态（M-1）。
func (c *userMsgQueueCache) ReleaseLock(ctx context.Context, accountID int64, requestID string) (bool, error) {
	lockKey := umqLockKey(accountID)
	lastKey := umqLastKey(accountID)
	member := strconv.FormatInt(accountID, 10)
	released, err := releaseLockScript.Run(ctx, c.rdb, []string{lockKey, lastKey, umqLockIndexKey}, requestID, member).Int64()
	if err != nil {
		return false, fmt.Errorf("umq release lock: %w", err)
	}
	return released == 1, nil
}

// GetLastCompletedMs 获取上次完成时间（毫秒时间戳）
func (c *userMsgQueueCache) GetLastCompletedMs(ctx context.Context, accountID int64) (int64, error) {
	key := umqLastKey(accountID)
	val, err := c.rdb.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("umq get last completed: %w", err)
	}
	ms, err := strconv.ParseInt(val, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("umq parse last completed: %w", err)
	}
	return ms, nil
}

// GetCurrentTimeMs 通过 Redis TIME 命令获取当前服务器时间（毫秒），确保与锁记录的时间源一致
func (c *userMsgQueueCache) GetCurrentTimeMs(ctx context.Context) (int64, error) {
	t, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return 0, fmt.Errorf("umq get redis time: %w", err)
	}
	return t.UnixMilli(), nil
}

// ReconcileExpiredLockCandidates 只处理索引里已经到期的候选锁。
// 候选到期不等于锁一定失效：可能是续租后索引滞后，所以必须再用 PTTL 二次确认。
func (c *userMsgQueueCache) ReconcileExpiredLockCandidates(ctx context.Context, maxCount int) (int, error) {
	if maxCount <= 0 {
		maxCount = umqLockIndexCleanupBatchSize
	}
	nowMs, err := c.GetCurrentTimeMs(ctx)
	if err != nil {
		return 0, err
	}
	members, err := c.rdb.ZRangeArgs(ctx, redis.ZRangeArgs{
		Key:     umqLockIndexKey,
		Start:   "-inf",
		Stop:    strconv.FormatInt(nowMs, 10),
		ByScore: true,
		Count:   int64(maxCount),
	}).Result()
	if err != nil {
		return 0, fmt.Errorf("umq read lock index: %w", err)
	}

	cleaned := 0
	for _, member := range members {
		accountID, err := strconv.ParseInt(member, 10, 64)
		if err != nil || accountID <= 0 {
			c.removeLockIndexMember(ctx, member)
			continue
		}

		result, err := reconcileLockScript.Run(ctx, c.rdb, []string{umqLockKey(accountID), umqLockIndexKey}, member).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return cleaned, fmt.Errorf("umq reconcile lock: %w", err)
		}
		status, err := redisScriptInt64At(result, 0)
		if err != nil {
			return cleaned, fmt.Errorf("umq parse reconcile status: %w", err)
		}
		if status == -1 {
			cleaned++
		}
	}
	return cleaned, nil
}

// removeStaleUMQLockIndexScript 仅移除 ZSCORE <= cutoffMs 的锁索引成员，避免误删并发新上锁写入的索引。
var removeStaleUMQLockIndexScript = redis.NewScript(`
	local key = KEYS[1]
	local member = ARGV[1]
	local cutoff = tonumber(ARGV[2])
	local score = tonumber(redis.call('ZSCORE', key, member))
	if score ~= nil and score <= cutoff then
		return redis.call('ZREM', key, member)
	end
	return 0
`)

func (c *userMsgQueueCache) removeLockIndexMemberIfStale(ctx context.Context, member string, cutoffMs int64) {
	if err := removeStaleUMQLockIndexScript.Run(ctx, c.rdb, []string{umqLockIndexKey}, member, cutoffMs).Err(); err != nil && !errors.Is(err, redis.Nil) {
		logger.LegacyPrintf("repository.umq", "Warning: conditional remove lock index member %s failed: %v", member, err)
	}
}

// removeLockIndexMember 移除无效格式的锁索引残留；索引维护是 best-effort，失败只记日志。
func (c *userMsgQueueCache) removeLockIndexMember(ctx context.Context, member string) {
	if err := c.rdb.ZRem(ctx, umqLockIndexKey, member).Err(); err != nil {
		logger.LegacyPrintf("repository.umq", "Warning: remove lock index member %s failed: %v", member, err)
	}
}

// redisScriptInt64At 兼容 go-redis 对 Lua 数组元素的不同返回类型。
func redisScriptInt64At(result any, index int) (int64, error) {
	values, ok := result.([]any)
	if !ok {
		return 0, fmt.Errorf("expected redis script array, got %T", result)
	}
	if index < 0 || index >= len(values) {
		return 0, fmt.Errorf("redis script array missing index %d", index)
	}
	switch v := values[index].(type) {
	case int64:
		return v, nil
	case int:
		return int64(v), nil
	case string:
		return strconv.ParseInt(v, 10, 64)
	case []byte:
		return strconv.ParseInt(string(v), 10, 64)
	default:
		return 0, fmt.Errorf("unexpected redis script value %T", v)
	}
}

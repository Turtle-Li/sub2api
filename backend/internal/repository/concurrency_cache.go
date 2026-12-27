package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// 并发控制缓存常量定义
//
// 性能优化说明：
// 原实现使用 SCAN 命令遍历独立的槽位键（concurrency:account:{id}:{requestID}），
// 在高并发场景下 SCAN 需要多次往返，且遍历大量键时性能下降明显。
//
// 新实现改用 Redis 有序集合（Sorted Set）：
// 1. 每个账号/用户只有一个键，成员为 requestID，分数为时间戳
// 2. 使用 ZCARD 原子获取并发数，时间复杂度 O(1)
// 3. 使用 ZREMRANGEBYSCORE 清理过期槽位，避免手动管理 TTL
// 4. 单次 Redis 调用完成计数，减少网络往返
const (
	// 并发槽位键前缀（有序集合）
	// 格式: concurrency:account:{accountID}
	accountSlotKeyPrefix = "concurrency:account:"
	// 格式: concurrency:user:{userID}
	userSlotKeyPrefix = "concurrency:user:"
	// P19 stores a revisioned hash per user. A zero ceiling means no extra
	// ceiling (the ordinary stored cap still applies); keeping that zero hash
	// prevents an old positive snapshot from recreating a revoked restriction.
	userAuthorizationCeilingKeyPrefix  = "concurrency:authorization_ceiling:user:"
	userAuthorizationCeilingUsersKey   = "concurrency:authorization_ceiling:users"
	userAuthorizationFenceReadyKey     = "concurrency:authorization_ceiling:ready"
	userAuthorizationFenceReconcileKey = "concurrency:authorization_ceiling:reconcile"
	// A mutation marker is persistent until a transaction completion or a
	// locked durable lookup resolves it. Do not give it a TTL: expiry could
	// silently reopen an old ceiling after a worker crash.
	userAuthorizationFenceMutationKeyPrefix = "concurrency:authorization_ceiling:mutation:user:"
	userAuthorizationFenceMutationUsersKey  = "concurrency:authorization_ceiling:mutation:users"
	// 格式: concurrency:api_key:{apiKeyID}
	apiKeySlotKeyPrefix      = "concurrency:api_key:"
	liveAccountSlotKeyPrefix = "concurrency:live:account:"
	liveUserSlotKeyPrefix    = "concurrency:live:user:"
	liveAPIKeySlotKeyPrefix  = "concurrency:live:api_key:"
	// API-key-scoped client WebSocket ingress leases use a shorter TTL than
	// ordinary request slots, because idle ingress sessions do not hold a turn slot.
	openAIWSIngressLeaseKeyPrefix  = "concurrency:openai_ws_ingress:api_key:"
	openAIWSIngressLeaseTTLSeconds = 60
	liveLeaseTTLSeconds            = 60
	// 等待队列计数器格式: concurrency:wait:{userID}
	waitQueueKeyPrefix = "concurrency:wait:"
	// 账号级等待队列计数器格式: wait:account:{accountID}
	accountWaitKeyPrefix = "wait:account:"

	// 默认槽位过期时间（分钟），可通过配置覆盖
	defaultSlotTTLMinutes = 15

	// 活跃索引用来替代后台任务全量 SCAN 槽位键。
	// member 是账号/用户 ID，score 是“预计仍需关注到”的 Redis Unix 秒时间戳。
	accountActiveIndexKey = "concurrency:account:active_index" // ZSET member=accountID, score=expireAtUnixSeconds
	userActiveIndexKey    = "concurrency:user:active_index"    // ZSET member=userID, score=expireAtUnixSeconds

	// 后台清理只按批处理索引候选，避免单次任务占用 Redis 太久。
	activeIndexCleanupBatchSize  = 1000
	activeIndexPipelineChunkSize = 500

	// 共享 Redis 命名空间的永久槽位 TTL 契约键：强制同一集群内 Gateway、Worker、Standby 使用
	// 完全一致的 slotTTLSeconds，配合 per-slot 写入期到期哈希（:exp）与永久哨兵键（epoch）
	// 防止异 TTL 进程或契约键丢失后误删长 TTL 活槽（C-1）。均不设过期时间，彻底消除契约自然过期窗口。
	clusterSlotTTLContractKey = "concurrency:cluster:slot_ttl_seconds:v1"
	clusterSlotTTLEpochKey    = "concurrency:cluster:slot_ttl_epoch:v1"
)

// luaPruneSlotsHelper 是所有普通槽位裁剪路径共享的原子 Lua 守卫（C-1）：
//  1. 若全局契约键存在且与本地 ttl 不一致，零删槽直接报错 ERR_CLUSTER_SLOT_TTL_MISMATCH；
//  2. 若槽位在 :exp 哈希中记录了写入者的 TTL（秒），严格按 score + writerTTL <= now 判定过期
//     （所有 WP4-1+ 写入的槽位均带有 :exp，完全不受本地短 TTL 影响，即使契约键丢失也绝不误删长 TTL 活槽）；
//  3. 对于缺失 :exp 记录的遗留成员（仅可能来自未升级的 pre-WP4-1 旧写入者或无 TTL 遗留键）：
//     - 若槽位键当前带有正向 Redis EXPIRE（TTL > 0），严禁用本地 ttl 提前裁剪（让 Redis 原生 EXPIRE
//     按旧写入者自己的真实 TTL 自然过期，即使空库自动登记短契约后仍有漏网旧 60m 进程继续写入也绝不误删活槽）；
//     - 仅当全局契约键存在且匹配本机 ttl 且槽位键无过期时间（TTL < 0）时，才按 score <= now - ttl 裁剪；
//  4. expireMonotonic 确保任何写路径只能延长而不能缩短现有槽位键的 EXPIRE。
const luaPruneSlotsHelper = `
	local function expireMonotonic(key, ttl)
		local cur = tonumber(redis.call('TTL', key))
		if cur == nil or cur < ttl then
			redis.call('EXPIRE', key, ttl)
		end
	end
	-- An older node can retime a slot without updating expz or changing its
	-- cardinality. Check the oldest score (including a backwards retime) and
	-- the latest insert (including a legacy ZREM + ZADD with an orphan hash).
	local function indexedSlotMatches(slotKey, expKey, index, rank)
		local row = redis.call('ZRANGE', slotKey, rank, rank, 'WITHSCORES')
		local ttl = tonumber(redis.call('HGET', expKey, row[1]))
		return ttl and tonumber(row[2]) + ttl == tonumber(redis.call('ZSCORE', index, row[1]))
	end
	local function verifyAndPruneSlots(slotKey, expKey, contractKey, epochKey, now, ttl)
		local rawContract = redis.call('GET', contractKey)
		if rawContract ~= false and tonumber(rawContract) ~= ttl then
			return nil, false, 'ERR_CLUSTER_SLOT_TTL_MISMATCH: redis namespace expects ' .. rawContract .. 's, local process configured ' .. tostring(ttl) .. 's'
		end
		local contractMatched = (rawContract ~= false and tonumber(rawContract) == ttl)
		local index = slotKey .. ':expz'
		local count = redis.call('ZCARD', slotKey)
		if count == 0 then
			redis.call('DEL', expKey, index)
			return 0, false, nil
		end
		local versioned = redis.call('HLEN', expKey)
		local removed = 0
		if count == versioned and count == redis.call('ZCARD', index)
			and indexedSlotMatches(slotKey, expKey, index, 0)
			and (count == 1 or indexedSlotMatches(slotKey, expKey, index, -1)) then
			-- Old writers can refresh without updating the index. Never prune
			-- solely on its score, even when all cardinalities still match.
			local consistent = true
			for _, member in ipairs(redis.call('ZRANGEBYSCORE', index, '-inf', now)) do
				local score = tonumber(redis.call('ZSCORE', slotKey, member))
				local writerTTL = tonumber(redis.call('HGET', expKey, member))
				if not score or not writerTTL then
					consistent = false
					break
				elseif score + writerTTL <= now then
					redis.call('ZREM', slotKey, member)
					redis.call('HDEL', expKey, member)
					redis.call('ZREM', index, member)
					removed = removed + 1
				else
					redis.call('ZADD', index, score + writerTTL, member)
				end
			end
			if consistent then return removed, false, nil end
		end
		-- A missing index, old node or orphan hash field forces the legacy
		-- scan. Index only survivors with an authoritative writer TTL.
		local hasExpHash = versioned > 0
		local slotRemPTTL = tonumber(redis.call('PTTL', slotKey))
		local indexRemPTTL = tonumber(redis.call('PTTL', index))
		local members = redis.call('ZRANGE', slotKey, 0, -1, 'WITHSCORES')
		redis.call('DEL', index)
		local hasUnversioned = false
		for i = 1, #members, 2 do
			local member = members[i]
			local score = tonumber(members[i + 1])
			local rawWriterTTL = false
			if hasExpHash then
				rawWriterTTL = redis.call('HGET', expKey, member)
			end
			local expired = false
			if rawWriterTTL ~= false then
				local writerTTL = tonumber(rawWriterTTL)
				if writerTTL ~= nil and score ~= nil and (score + writerTTL) <= now then
					expired = true
				end
			elseif contractMatched and (slotRemPTTL == nil or slotRemPTTL < 0) then
				if score ~= nil and score <= (now - ttl) then
					expired = true
				end
			end
			if expired then
				redis.call('ZREM', slotKey, member)
				if hasExpHash then
					redis.call('HDEL', expKey, member)
				end
				removed = removed + 1
			elseif rawWriterTTL == false then
				hasUnversioned = true
			elseif tonumber(rawWriterTTL) and score then
				redis.call('ZADD', index, score + tonumber(rawWriterTTL), member)
			end
		end
		if redis.call('ZCARD', slotKey) == 0 then
			redis.call('DEL', expKey, index)
			hasUnversioned = false
		else
			expireMonotonic(index, math.max(ttl, math.ceil(math.max(slotRemPTTL, indexRemPTTL) / 1000)))
			-- A legacy ZREM may leave orphan :exp fields. Remove only those
			-- with no matching slot so the next call can use the fast path.
			if redis.call('HLEN', expKey) > redis.call('ZCARD', index) then
				for _, member in ipairs(redis.call('HKEYS', expKey)) do
					if not redis.call('ZSCORE', slotKey, member) then
						redis.call('HDEL', expKey, member)
					end
				end
			end
		end
		return removed, hasUnversioned, nil
	end
	-- R7-M1 / R8-M1 / R9-M1 / R10-M1: before extending slotKey's Redis EXPIRE, anchor any
	-- surviving unversioned (no-:exp) legacy members using millisecond PTTL PLUS the fractional
	-- millisecond part of Redis TIME (e.g. at 100.800s with 450ms PTTL -> true expiry 101.250s
	-- -> ceil((800 + 450) / 1000) = 2 -> anchored to integer second 102, NEVER prematurely
	-- pruning across the second boundary at 101.000s). Normal WP4-1+ keys skip in O(1).
	local function extendSlotTTL(slotKey, expKey, now, ttl, hasUnversioned)
		local curPTTL = tonumber(redis.call('PTTL', slotKey))
		local remSecs = 0
		local anchorNow = now
		if curPTTL ~= nil and curPTTL > 0 then
			local nowTime = redis.call('TIME')
			anchorNow = tonumber(nowTime[1]) or now
			local nowUsec = tonumber(nowTime[2]) or 0
			local nowFracMs = math.ceil(nowUsec / 1000)
			remSecs = math.ceil((nowFracMs + curPTTL) / 1000)
		end
		if hasUnversioned and remSecs > 0 then
			local members = redis.call('ZRANGE', slotKey, 0, -1, 'WITHSCORES')
			for i = 1, #members, 2 do
				local member = members[i]
				if redis.call('HEXISTS', expKey, member) == 0 then
					local score = tonumber(members[i + 1])
					if score ~= nil then
						local anchoredTTL = (anchorNow - score) + remSecs
						if anchoredTTL < 1 then
							anchoredTTL = 1
						end
						redis.call('HSET', expKey, member, anchoredTTL)
						redis.call('ZADD', slotKey .. ':expz', score + anchoredTTL, member)
					end
				end
			end
		end
		expireMonotonic(slotKey, ttl)
		if redis.call('EXISTS', expKey) == 1 then
			local expTTL = ttl
			if remSecs > expTTL then
				expTTL = remSecs
			end
			expireMonotonic(expKey, expTTL)
			expireMonotonic(slotKey .. ':expz', expTTL)
		end
	end
`

var (
	// acquireScript 使用有序集合计数并在未达上限时添加槽位
	// 使用 Redis TIME 命令获取服务器时间，避免多实例时钟不同步问题
	// KEYS[1] = 普通槽位键，KEYS[2] = 对应 Live 槽位键
	// KEYS[3] = revisioned user refund-ceiling hash, KEYS[4] = strict-fence ready marker,
	// KEYS[5] = per-user in-flight durable mutation marker
	// KEYS[6] = per-slot 写入期到期哈希键 (slotKey:exp)
	// KEYS[7] = 集群 slot TTL 契约键
	// KEYS[8] = 集群版本化槽位永久哨兵键 (epoch)
	// KEYS[9] = 对应活跃索引键 (accountActiveIndexKey / userActiveIndexKey)
	// ARGV[1] = maxConcurrency
	// ARGV[2] = TTL（秒）
	// ARGV[3] = requestID
	// ARGV[4] = strict fence enabled for this process
	// ARGV[5] = 活跃索引成员 ID（accountID / userID），与槽位写入原子更新活跃索引，消除非原子窗口
	// 返回 {是否成功, Redis 当前秒}。
	acquireScript = redis.NewScript(luaPruneSlotsHelper + `
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local key = KEYS[1]
		local liveKey = KEYS[2]
		local expKey = KEYS[6]
		local contractKey = KEYS[7]
		local epochKey = KEYS[8]
		local indexKey = KEYS[9]
		local maxConcurrency = tonumber(ARGV[1])
		local ttl = tonumber(ARGV[2])
		local requestID = ARGV[3]
		local strictFence = tonumber(ARGV[4]) or 0
		local indexMember = ARGV[5] or ''

		-- M-1: 在修改槽位键之前先校验活跃索引键类型，防止末尾 ZADD 因 WRONGTYPE 失败而留下无主槽。
		if indexKey ~= nil and indexKey ~= '' and indexMember ~= '' then
			local idxType = redis.call('TYPE', indexKey)['ok']
			if idxType ~= 'none' and idxType ~= 'zset' then
				return redis.error_reply('WRONGTYPE active index key ' .. indexKey .. ' has type ' .. tostring(idxType))
			end
		end

		-- 使用 Redis 服务器时间，确保多实例时钟一致
		local timeResult = redis.call('TIME')
		local now = tonumber(timeResult[1])

		-- 先原子校验契约并按写入期到期时间清理过期槽位，异 TTL 错配直接报错且零删槽
		local _, hasUnversioned, pruneErr = verifyAndPruneSlots(key, expKey, contractKey, epochKey, now, ttl)
		if pruneErr ~= nil then
			return redis.error_reply(pruneErr)
		end
		redis.call('ZREMRANGEBYSCORE', liveKey, '-inf', now - 60)

		-- 检查是否已存在（支持重试场景刷新时间戳）
		local exists = redis.call('ZSCORE', key, requestID)
		if exists ~= false then
			redis.call('ZADD', key, now, requestID)
			redis.call('HSET', expKey, requestID, ttl)
			redis.call('ZADD', key .. ':expz', now + ttl, requestID)
			redis.call('SET', epochKey, '1')
			extendSlotTTL(key, expKey, now, ttl, hasUnversioned)
			if indexKey ~= nil and indexKey ~= '' and indexMember ~= '' then
				redis.call('ZADD', indexKey, 'GT', now + ttl, indexMember)
			end
			return {1, now}
		end

		-- A lost Redis-ready marker is fail-closed only for a newly admitted
		-- request. Existing slots above deliberately remain alive while the
		-- application rebuilds ceilings from durable benefit sources.
		if strictFence == 1 and redis.call('GET', KEYS[4]) == false then
			return {-1, now}
		end
		-- The mutation marker is created only after the writer holds the user
		-- row FOR UPDATE. It blocks new slots until the committed durable
		-- projection is published; existing slots above intentionally refresh.
		if strictFence == 1 and redis.call('EXISTS', KEYS[5]) == 1 then
			return {-2, now}
		end

		local effectiveMax = maxConcurrency
		if strictFence == 1 then
			local rawCeiling = redis.call('HGET', KEYS[3], 'ceiling')
			if rawCeiling ~= false then
				local ceiling = tonumber(rawCeiling)
				if ceiling == nil or ceiling < 0 then
					return {-1, now}
				end
				if ceiling > 0 and (effectiveMax <= 0 or ceiling < effectiveMax) then
					effectiveMax = ceiling
				end
			end
		end

		-- Zero/negative is the existing unlimited semantic. Return a distinct
		-- success so Go avoids adding a pointless ZSET member and active index.
		if effectiveMax <= 0 then
			return {2, now}
		end

		-- 检查是否达到并发上限
		local count = redis.call('ZCARD', key) + redis.call('ZCARD', liveKey)
		if count < effectiveMax then
			redis.call('ZADD', key, now, requestID)
			redis.call('HSET', expKey, requestID, ttl)
			redis.call('ZADD', key .. ':expz', now + ttl, requestID)
			redis.call('SET', epochKey, '1')
			extendSlotTTL(key, expKey, now, ttl, hasUnversioned)
			if indexKey ~= nil and indexKey ~= '' and indexMember ~= '' then
				redis.call('ZADD', indexKey, 'GT', now + ttl, indexMember)
			end
			return {1, now}
		end

		return {0, now}
	`)

	// releaseSlotScript 原子释放普通槽位并同步清理 :exp 哈希。
	releaseSlotScript = redis.NewScript(`
		local key = KEYS[1]
		local expKey = KEYS[2]
		local requestID = ARGV[1]
		redis.call('ZREM', key, requestID)
		redis.call('HDEL', expKey, requestID)
		redis.call('ZREM', key .. ':expz', requestID)
		if redis.call('ZCARD', key) == 0 then
			redis.call('DEL', expKey, key .. ':expz')
		end
		return 1
	`)

	// setUserAuthorizationCeilingScript stores a durable projection only when
	// its revision is strictly newer. A clear is represented by ceiling=0
	// rather than DEL so a stale positive writer cannot revive it.
	setUserAuthorizationCeilingScript = redis.NewScript(`
		local key = KEYS[1]
		local usersKey = KEYS[2]
		local userID = ARGV[1]
		local incomingRevision = tonumber(ARGV[2])
		local incomingCeiling = tonumber(ARGV[3])
		if incomingRevision == nil or incomingRevision < 0
			or incomingCeiling == nil or incomingCeiling < 0 then
			return redis.error_reply('invalid user authorization ceiling projection')
		end
		local currentRevision = tonumber(redis.call('HGET', key, 'revision'))
		if currentRevision ~= nil and currentRevision >= incomingRevision then
			return 0
		end
		redis.call('HSET', key, 'revision', incomingRevision)
		redis.call('HSET', key, 'ceiling', incomingCeiling)
		redis.call('SADD', usersKey, userID)
		return 1
	`)

	beginUserAuthorizationFenceReconcileScript = redis.NewScript(`
		redis.call('DEL', KEYS[1])
		redis.call('SET', KEYS[2], ARGV[1])
		return 1
	`)

	finishUserAuthorizationFenceReconcileScript = redis.NewScript(`
		if redis.call('GET', KEYS[1]) ~= ARGV[1] then
			return 0
		end
		redis.call('SET', KEYS[2], '1')
		redis.call('DEL', KEYS[1])
		return 1
	`)

	// A mutation marker stores both its owner token and the next durable
	// projection revision expected from that writer. When callers do not have
	// a database revision at the marker boundary, Redis derives it atomically
	// from the current projection, so reconcile can still distinguish an
	// already committed marker from an uncommitted one.
	beginUserAuthorizationFenceMutationScript = redis.NewScript(`
		local projectionKey = KEYS[2]
		local currentRevision = tonumber(redis.call('HGET', projectionKey, 'revision')) or 0
		local expectedRevision = tonumber(ARGV[2]) or 0
		if expectedRevision <= 0 then
			expectedRevision = currentRevision + 1
		end
		if expectedRevision <= 0 then
			return redis.error_reply('invalid user authorization mutation revision')
		end
		redis.call('DEL', KEYS[1])
		redis.call('HSET', KEYS[1], 'token', ARGV[1], 'expected_revision', expectedRevision)
		redis.call('SADD', KEYS[3], ARGV[3])
		return expectedRevision
	`)

	finishUserAuthorizationFenceMutationScript = redis.NewScript(`
		if redis.call('HGET', KEYS[1], 'token') ~= ARGV[1] then
			return 0
		end
		redis.call('DEL', KEYS[1])
		redis.call('SREM', KEYS[2], ARGV[2])
		return 1
	`)

	captureUserAuthorizationFenceMutationScript = redis.NewScript(`
		local token = redis.call('HGET', KEYS[1], 'token')
		if token == false then
			return {'', '0'}
		end
		local expectedRevision = redis.call('HGET', KEYS[1], 'expected_revision') or '0'
		return {token, expectedRevision}
	`)

	clearUserAuthorizationFenceMutationIfUnchangedScript = redis.NewScript(`
		if redis.call('HGET', KEYS[1], 'token') ~= ARGV[1] then
			return 0
		end
		local storedExpectedRevision = tonumber(redis.call('HGET', KEYS[1], 'expected_revision')) or 0
		local capturedExpectedRevision = tonumber(ARGV[3]) or 0
		local observedRevision = tonumber(ARGV[4]) or -1
		if storedExpectedRevision <= 0 or capturedExpectedRevision <= 0
			or storedExpectedRevision ~= capturedExpectedRevision
			or observedRevision < capturedExpectedRevision then
			return 0
		end
		redis.call('DEL', KEYS[1])
		redis.call('SREM', KEYS[2], ARGV[2])
		return 1
	`)

	// getCountScript 统计有序集合中的槽位数量并按契约/写入期到期时间清理过期条目
	// 使用 Redis TIME 命令获取服务器时间
	// KEYS[1] = 普通槽位键，KEYS[2] = 对应 Live 槽位键
	// KEYS[3] = per-slot 写入期到期哈希键 (slotKey:exp)，KEYS[4] = 集群 slot TTL 契约键
	// KEYS[5] = 集群版本化槽位永久哨兵键 (epoch)
	// ARGV[1] = TTL（秒）
	getCountScript = redis.NewScript(luaPruneSlotsHelper + `
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local key = KEYS[1]
		local liveKey = KEYS[2]
		local expKey = KEYS[3]
		local contractKey = KEYS[4]
		local epochKey = KEYS[5]
		local ttl = tonumber(ARGV[1])

		-- 使用 Redis 服务器时间
		local timeResult = redis.call('TIME')
		local now = tonumber(timeResult[1])

		local _, _, pruneErr = verifyAndPruneSlots(key, expKey, contractKey, epochKey, now, ttl)
		if pruneErr ~= nil then
			return redis.error_reply(pruneErr)
		end
		redis.call('ZREMRANGEBYSCORE', liveKey, '-inf', now - 60)
		return redis.call('ZCARD', key) + redis.call('ZCARD', liveKey)
	`)

	acquireLiveLeaseScript = redis.NewScript(`
		redis.replicate_commands()
		local accountRegular = KEYS[1]
		local accountLive = KEYS[2]
		local userRegular = KEYS[3]
		local userLive = KEYS[4]
		local apiLive = KEYS[5]
		local userCeilingKey = KEYS[6]
		local readyKey = KEYS[7]
		local mutationKey = KEYS[8]
		local accountMax = tonumber(ARGV[1])
		local userMax = tonumber(ARGV[2])
		local ttl = tonumber(ARGV[3])
		local leaseID = ARGV[4]
		local replacing = tonumber(ARGV[5])
		local strictFence = tonumber(ARGV[6]) or 0
		local now = tonumber(redis.call('TIME')[1])
		local liveExpireBefore = now - ttl
		redis.call('ZREMRANGEBYSCORE', accountLive, '-inf', liveExpireBefore)
		redis.call('ZREMRANGEBYSCORE', userLive, '-inf', liveExpireBefore)
		redis.call('ZREMRANGEBYSCORE', apiLive, '-inf', liveExpireBefore)
		if redis.call('ZSCORE', accountLive, leaseID) ~= false then
			return 1
		end
		if strictFence == 1 and redis.call('GET', readyKey) == false then return -1 end
		if strictFence == 1 and redis.call('EXISTS', mutationKey) == 1 then return -2 end
		local accountCount = redis.call('ZCARD', accountRegular) + redis.call('ZCARD', accountLive)
		local userCount = redis.call('ZCARD', userRegular) + redis.call('ZCARD', userLive)
		if strictFence == 1 then
			local rawCeiling = redis.call('HGET', userCeilingKey, 'ceiling')
			if rawCeiling ~= false then
				local ceiling = tonumber(rawCeiling)
				if ceiling == nil or ceiling < 0 then return -1 end
				if ceiling > 0 and (userMax <= 0 or ceiling < userMax) then userMax = ceiling end
			end
		end
		local allowance = 0
		if replacing == 1 then allowance = 1 end
		if accountMax > 0 and accountCount >= accountMax + allowance then return 0 end
		if userMax > 0 and userCount >= userMax + allowance then return 0 end
		redis.call('ZADD', accountLive, now, leaseID)
		redis.call('ZADD', userLive, now, leaseID)
		redis.call('ZADD', apiLive, now, leaseID)
		redis.call('EXPIRE', accountLive, ttl)
		redis.call('EXPIRE', userLive, ttl)
		redis.call('EXPIRE', apiLive, ttl)
		return 1
	`)

	refreshLiveLeaseScript = redis.NewScript(`
		redis.replicate_commands()
		local ttl = tonumber(ARGV[1])
		local leaseID = ARGV[2]
		local now = tonumber(redis.call('TIME')[1])
		local expireBefore = now - ttl
		for _, key in ipairs(KEYS) do
			redis.call('ZREMRANGEBYSCORE', key, '-inf', expireBefore)
			if redis.call('ZSCORE', key, leaseID) == false then return 0 end
		end
		for _, key in ipairs(KEYS) do
			redis.call('ZADD', key, now, leaseID)
			redis.call('EXPIRE', key, ttl)
		end
		return 1
	`)

	// trackSlotScript 记录 stats-only 槽位，不做并发上限判断。
	// KEYS[1] = 有序集合键, KEYS[2] = per-slot 到期哈希键, KEYS[3] = 集群 slot TTL 契约键,
	// KEYS[4] = 集群版本化槽位永久哨兵键 (epoch)
	// ARGV[1] = TTL（秒）
	// ARGV[2] = requestID
	trackSlotScript = redis.NewScript(luaPruneSlotsHelper + `
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local key = KEYS[1]
		local expKey = KEYS[2]
		local contractKey = KEYS[3]
		local epochKey = KEYS[4]
		local ttl = tonumber(ARGV[1])
		local requestID = ARGV[2]

		local timeResult = redis.call('TIME')
		local now = tonumber(timeResult[1])

		local _, hasUnversioned, pruneErr = verifyAndPruneSlots(key, expKey, contractKey, epochKey, now, ttl)
		if pruneErr ~= nil then
			return redis.error_reply(pruneErr)
		end
		redis.call('ZADD', key, now, requestID)
		redis.call('HSET', expKey, requestID, ttl)
		redis.call('ZADD', key .. ':expz', now + ttl, requestID)
		redis.call('SET', epochKey, '1')
		extendSlotTTL(key, expKey, now, ttl, hasUnversioned)
		return 1
	`)

	// acquireOpenAIWSIngressLeaseScript atomically reaps crashed members and
	// acquires or refreshes one API-key-scoped ingress lease using Redis TIME.
	acquireOpenAIWSIngressLeaseScript = redis.NewScript(`
		redis.replicate_commands()
		local key = KEYS[1]
		local maxConnections = tonumber(ARGV[1])
		local ttl = tonumber(ARGV[2])
		local leaseID = ARGV[3]
		local now = tonumber(redis.call('TIME')[1])
		local expireBefore = now - ttl
		redis.call('ZREMRANGEBYSCORE', key, '-inf', expireBefore)
		if redis.call('ZSCORE', key, leaseID) ~= false then
			redis.call('ZADD', key, now, leaseID)
			redis.call('EXPIRE', key, ttl)
			return 1
		end
		if redis.call('ZCARD', key) < maxConnections then
			redis.call('ZADD', key, now, leaseID)
			redis.call('EXPIRE', key, ttl)
			return 1
		end
		return 0
	`)

	// refreshOpenAIWSIngressLeaseScript does not recreate a missing member: a
	// process that lost its lease must terminate its local WebSocket instead of
	// silently continuing beyond the distributed cap.
	refreshOpenAIWSIngressLeaseScript = redis.NewScript(`
		redis.replicate_commands()
		local key = KEYS[1]
		local ttl = tonumber(ARGV[1])
		local leaseID = ARGV[2]
		local now = tonumber(redis.call('TIME')[1])
		local expireBefore = now - ttl
		redis.call('ZREMRANGEBYSCORE', key, '-inf', expireBefore)
		if redis.call('ZSCORE', key, leaseID) == false then
			return 0
		end
		redis.call('ZADD', key, now, leaseID)
		redis.call('EXPIRE', key, ttl)
		return 1
	`)

	// incrementWaitScript - refreshes TTL on each increment to keep queue depth accurate
	// KEYS[1] = wait queue key
	// ARGV[1] = maxWait
	// ARGV[2] = TTL in seconds
	// 返回 {是否成功, Redis 当前秒}，供 Go 侧免额外 TIME 往返写活跃索引。
	incrementWaitScript = redis.NewScript(`
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local current = redis.call('GET', KEYS[1])
		if current == false then
			current = 0
		else
			current = tonumber(current)
		end
		local now = tonumber(redis.call('TIME')[1])

		if current >= tonumber(ARGV[1]) then
			return {0, now}
		end

		redis.call('INCR', KEYS[1])

		-- Refresh TTL so long-running traffic doesn't expire active queue counters.
		redis.call('EXPIRE', KEYS[1], ARGV[2])

		return {1, now}
	`)

	// incrementAccountWaitScript - account-level wait queue count (refresh TTL on each increment)
	// 返回值同 incrementWaitScript：{是否成功, Redis 当前秒}。
	incrementAccountWaitScript = redis.NewScript(`
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local current = redis.call('GET', KEYS[1])
		if current == false then
			current = 0
		else
			current = tonumber(current)
		end
		local now = tonumber(redis.call('TIME')[1])

		if current >= tonumber(ARGV[1]) then
			return {0, now}
		end

		redis.call('INCR', KEYS[1])

		-- Refresh TTL so long-running traffic doesn't expire active queue counters.
		redis.call('EXPIRE', KEYS[1], ARGV[2])

		return {1, now}
	`)

	// decrementWaitScript - same as before
	decrementWaitScript = redis.NewScript(`
			local current = redis.call('GET', KEYS[1])
			if current ~= false and tonumber(current) > 0 then
				redis.call('DECR', KEYS[1])
			end
			return 1
		`)

	// cleanupExpiredSlotsScript 清理单个账号/用户有序集合中过期槽位（C-1 全守卫）
	// KEYS[1] = 有序集合键, KEYS[2] = per-slot 到期哈希键, KEYS[3] = 集群 slot TTL 契约键,
	// KEYS[4] = 集群版本化槽位永久哨兵键 (epoch)
	// ARGV[1] = TTL（秒）
	cleanupExpiredSlotsScript = redis.NewScript(luaPruneSlotsHelper + `
		-- Redis 3.2-4.x compat: opt into effects replication so redis.call('TIME')
		-- replicates correctly. No-op on Redis 5.0+ (effects replication is default).
		redis.replicate_commands()
		local key = KEYS[1]
		local expKey = KEYS[2]
		local contractKey = KEYS[3]
		local epochKey = KEYS[4]
		local ttl = tonumber(ARGV[1])
		local timeResult = redis.call('TIME')
		local now = tonumber(timeResult[1])
		local _, hasUnversioned, pruneErr = verifyAndPruneSlots(key, expKey, contractKey, epochKey, now, ttl)
		if pruneErr ~= nil then
			return redis.error_reply(pruneErr)
		end
		if redis.call('ZCARD', key) == 0 then
			redis.call('DEL', key, expKey, key .. ':expz')
		else
			extendSlotTTL(key, expKey, now, ttl, hasUnversioned)
		end
		return 1
	`)

	// pruneAndCountSlotScript 供所有批量负载/并发读取 pipeline 复用，杜绝绕过契约与 :exp 哈希的裸 ZREMRANGEBYSCORE（C-1）。
	// KEYS[1] = 普通槽位键, KEYS[2] = per-slot 到期哈希键, KEYS[3] = 集群 slot TTL 契约键,
	// KEYS[4] = 集群版本化槽位永久哨兵键 (epoch)
	// ARGV[1] = TTL（秒）
	pruneAndCountSlotScript = redis.NewScript(luaPruneSlotsHelper + `
		redis.replicate_commands()
		local key = KEYS[1]
		local expKey = KEYS[2]
		local contractKey = KEYS[3]
		local epochKey = KEYS[4]
		local ttl = tonumber(ARGV[1])
		local now = tonumber(redis.call('TIME')[1])
		local _, _, pruneErr = verifyAndPruneSlots(key, expKey, contractKey, epochKey, now, ttl)
		if pruneErr ~= nil then
			return redis.error_reply(pruneErr)
		end
		return redis.call('ZCARD', key)
	`)

	// removeStaleIndexMembersScript 仅移除 ZSCORE <= cutoff 的索引成员，
	// 防止并发进程在扫描与写回之间新写入的活跃槽位/等待计数索引被误删。
	// KEYS[1] = 活跃索引键，ARGV[1] = cutoff（秒），ARGV[2..] = 待检查成员。
	removeStaleIndexMembersScript = redis.NewScript(`
		local key = KEYS[1]
		local cutoff = tonumber(ARGV[1])
		local removed = 0
		for i = 2, #ARGV do
			local score = tonumber(redis.call('ZSCORE', key, ARGV[i]))
			if score ~= nil and score <= cutoff then
				removed = removed + redis.call('ZREM', key, ARGV[i])
			end
		end
		return removed
	`)

	// verifyClusterSlotTTLScript 在单条 Redis Lua 原子事务内校验并初始化共享槽位 TTL 契约（C-1）：
	//  - 热路径（O(1)）：契约键存在且匹配 → 原地 PERSIST 升级（消除旧 24h TTL）+ 写入永久 epoch 哨兵 → 返回 {1, cur}；
	//    契约键存在但不匹配 → 返回 {0, cur}。
	//  - 契约键缺失时：
	//    1) 若永久 epoch 哨兵存在 → O(1) 返回 {-1, 0}（契约键异常丢失，严禁重建）；
	//    2) 若账号/用户活跃索引存在，或单条 Lua 内有界原子 SCAN（最多 200 步）在 account/user/api_key
	//       槽位命名空间中发现任意键：
	//       - 命中任意 :exp 键 → 返回 {-1, 0}（版本化契约丢失，含旧 24h 契约过期后残留 API-Key :exp）；
	//       - 命中任意遗留无 :exp 槽键 → 返回 {-2, 0}（遗留非空命名空间，绝不靠整键 TTL 启发式猜测，
	//         必须由运维按现网一致配置显式预置 concurrency:cluster:slot_ttl_seconds:v1）；
	//       - 超过 200 步 SCAN 仍未证空 → 返回 {-3, 0}（防止阻塞大 Redis，fail-closed 要求显式预置契约键）；
	//    3) 仅在单条原子 Lua 内 100% 证明三个槽位命名空间全空时，才原子写入契约键与永久 epoch 哨兵，
	//       彻底消除“扫描完成到提交前旧进程并发写入”的竞态窗口。
	// KEYS[1] = 契约键, KEYS[2] = epoch 键, KEYS[3] = 账号活跃索引键, KEYS[4] = 用户活跃索引键
	// ARGV[1] = want (slotTTLSeconds), ARGV[2] = accountSlotKeyPrefix, ARGV[3] = userSlotKeyPrefix,
	// ARGV[4] = apiKeySlotKeyPrefix, ARGV[5] = raw accountActiveIndexKey, ARGV[6] = raw userActiveIndexKey
	verifyClusterSlotTTLScript = redis.NewScript(`
		redis.replicate_commands()
		local key = KEYS[1]
		local epochKey = KEYS[2]
		local accIdxKey = KEYS[3]
		local userIdxKey = KEYS[4]
		local want = tonumber(ARGV[1])
		local accPrefix = ARGV[2]
		local userPrefix = ARGV[3]
		local apiKeyPrefix = ARGV[4]
		local rawAccIdxKey = ARGV[5]
		local rawUserIdxKey = ARGV[6]

		local current = redis.call('GET', key)
		if current ~= false then
			local cur = tonumber(current)
			if cur == want then
				redis.call('PERSIST', key)
				redis.call('SET', epochKey, '1')
				return {1, cur}
			end
			return {0, cur or -1}
		end

		if redis.call('EXISTS', epochKey) == 1 then
			return {-1, 0}
		end

		local nsPrefix = ''
		if #accIdxKey > #rawAccIdxKey then
			nsPrefix = string.sub(accIdxKey, 1, #accIdxKey - #rawAccIdxKey)
		end

		local function endsWithExp(k)
			return #k >= 4 and string.sub(k, -4) == ':exp'
		end

		-- 快速检查两个活跃索引（严格有界 O(1) 上限：ZCARD 判空，非空时最多采样前 200 个成员辨识 :exp，
		-- 彻底消除无界 ZRANGE 0 -1 在大集群冷启动时阻塞 Redis 的隐患；只要 ZCARD > 0 必 fail-closed）。
		local maxIndexProbes = 200
		local function checkIndexNotEmpty(idxKey, prefix)
			if redis.call('EXISTS', idxKey) == 0 then
				return 0
			end
			if redis.call('TYPE', idxKey)['ok'] ~= 'zset' then
				return -2
			end
			if redis.call('ZCARD', idxKey) == 0 then
				return 0
			end
			local sample = redis.call('ZRANGE', idxKey, 0, maxIndexProbes - 1)
			for _, m in ipairs(sample) do
				if redis.call('EXISTS', nsPrefix .. prefix .. m .. ':exp') == 1 then
					return -1
				end
			end
			return -2
		end

		local idxStatus = checkIndexNotEmpty(accIdxKey, accPrefix)
		if idxStatus ~= 0 then
			return {idxStatus, 0}
		end
		idxStatus = checkIndexNotEmpty(userIdxKey, userPrefix)
		if idxStatus ~= 0 then
			return {idxStatus, 0}
		end

		-- 单条原子 Lua 内对 account/user/api_key 槽位前缀做有界 SCAN（总步数上限 200），
		-- 既彻底消除扫描与提交之间的旧进程并发写窗口，又避免在大 Redis 上长时间阻塞。
		local fullAccIdxKey = nsPrefix .. rawAccIdxKey
		local fullUserIdxKey = nsPrefix .. rawUserIdxKey
		local prefixes = {accPrefix, userPrefix, apiKeyPrefix}
		local maxScanSteps = 200
		local steps = 0

		for _, prefix in ipairs(prefixes) do
			local cursor = '0'
			local pattern = nsPrefix .. prefix .. '*'
			repeat
				steps = steps + 1
				if steps > maxScanSteps then
					return {-3, 0}
				end
				local res = redis.call('SCAN', cursor, 'MATCH', pattern, 'COUNT', 500)
				cursor = res[1]
				local keys = res[2]
				for _, k in ipairs(keys) do
					if k ~= fullAccIdxKey and k ~= fullUserIdxKey then
						if endsWithExp(k) then
							return {-1, 0}
						end
						-- expz is derived, never a lease or TTL authority. Old releases
						-- can leave it behind after both authoritative keys disappear.
						if string.sub(k, -5) ~= ':expz' then return {-2, 0} end
						local base = string.sub(k, 1, -6)
						if redis.call('EXISTS', base, base .. ':exp') ~= 0 then return {-2, 0} end
					end
				end
			until cursor == '0'
		end

		-- 已在单条原子事务内 100% 证实空库，安全登记永久契约键与永久 epoch 哨兵。
		redis.call('SET', key, tostring(want))
		redis.call('SET', epochKey, '1')
		return {1, want}
	`)

	// refreshActiveIndexScript 原子检查单个槽位键与等待计数并同步活跃索引（C-1 / M-1）：
	// 在单条 Lua 中完成契约/到期时间校验、计数判定与 ZREM / ZADD GT，避免并发 Acquire/IncrementWait
	// 夹在“观测归零”和“删除索引”之间被误删，同时确保负载归零后立即清理索引成员。
	// KEYS[1] = 活跃索引键, KEYS[2] = 槽位 ZSET 键, KEYS[3] = 等待计数键,
	// KEYS[4] = per-slot 到期哈希键, KEYS[5] = 集群 slot TTL 契约键, KEYS[6] = 集群版本化槽位永久哨兵键 (epoch)
	// ARGV[1] = 成员 ID, ARGV[2] = slotTTLSeconds, ARGV[3] = waitQueueTTLSeconds
	refreshActiveIndexScript = redis.NewScript(luaPruneSlotsHelper + `
		redis.replicate_commands()
		local indexKey = KEYS[1]
		local slotKey = KEYS[2]
		local waitKey = KEYS[3]
		local expKey = KEYS[4]
		local contractKey = KEYS[5]
		local epochKey = KEYS[6]
		local member = ARGV[1]
		local slotTTL = tonumber(ARGV[2]) or 0
		local waitTTL = tonumber(ARGV[3]) or 0

		local now = tonumber(redis.call('TIME')[1])
		local _, _, pruneErr = verifyAndPruneSlots(slotKey, expKey, contractKey, epochKey, now, slotTTL)
		if pruneErr ~= nil then
			return redis.error_reply(pruneErr)
		end
		local slotCount = tonumber(redis.call('ZCARD', slotKey)) or 0
		local rawWait = redis.call('GET', waitKey)
		local waitCount = 0
		if rawWait ~= false then
			waitCount = tonumber(rawWait) or 0
		end

		if slotCount <= 0 and waitCount <= 0 then
			redis.call('ZREM', indexKey, member)
			return 0
		end

		local ttl = 0
		if slotCount > 0 then
			ttl = slotTTL
		end
		if waitCount > 0 and waitTTL > ttl then
			ttl = waitTTL
		end
		if ttl > 0 then
			redis.call('ZADD', indexKey, 'GT', now + ttl, member)
		end
		return 1
	`)
)

type concurrencyCache struct {
	rdb                           *redis.Client
	slotTTLSeconds                int // 槽位过期时间（秒）
	waitQueueTTLSeconds           int // 等待队列过期时间（秒）
	userAuthorizationFenceEnabled atomic.Bool
}

func slotExpiryKey(slotKey string) string {
	return slotKey + ":exp"
}

// execPrunePipeline runs a pipeline containing pruneAndCountSlotScript commands.
// go-redis Script.Run on a Pipeliner queues EVALSHA without automatic EVAL fallback,
// so on cold Redis or after SCRIPT FLUSH we Load the script once and retry once.
func (c *concurrencyCache) execPrunePipeline(ctx context.Context, run func() error) error {
	err := run()
	if err != nil && strings.Contains(err.Error(), "NOSCRIPT") {
		if loadErr := pruneAndCountSlotScript.Load(ctx, c.rdb).Err(); loadErr != nil {
			return fmt.Errorf("load prune slot script: %w", loadErr)
		}
		err = run()
	}
	return err
}

// NewConcurrencyCache 创建并发控制缓存
// slotTTLMinutes: 槽位过期时间（分钟），0 或负数使用默认值 15 分钟
// waitQueueTTLSeconds: 等待队列过期时间（秒），0 或负数使用 slot TTL
func NewConcurrencyCache(rdb *redis.Client, slotTTLMinutes int, waitQueueTTLSeconds int) service.ConcurrencyCache {
	if slotTTLMinutes <= 0 {
		slotTTLMinutes = defaultSlotTTLMinutes
	}
	if waitQueueTTLSeconds <= 0 {
		waitQueueTTLSeconds = slotTTLMinutes * 60
	}
	return &concurrencyCache{
		rdb:                 rdb,
		slotTTLSeconds:      slotTTLMinutes * 60,
		waitQueueTTLSeconds: waitQueueTTLSeconds,
	}
}

// Helper functions for key generation
func accountSlotKey(accountID int64) string {
	return fmt.Sprintf("%s%d", accountSlotKeyPrefix, accountID)
}

func userSlotKey(userID int64) string {
	return fmt.Sprintf("%s%d", userSlotKeyPrefix, userID)
}

func userAuthorizationCeilingKey(userID int64) string {
	return fmt.Sprintf("%s%d", userAuthorizationCeilingKeyPrefix, userID)
}

func userAuthorizationFenceMutationKey(userID int64) string {
	return fmt.Sprintf("%s%d", userAuthorizationFenceMutationKeyPrefix, userID)
}

func apiKeySlotKey(apiKeyID int64) string {
	return fmt.Sprintf("%s%d", apiKeySlotKeyPrefix, apiKeyID)
}

func liveAccountSlotKey(accountID int64) string {
	return fmt.Sprintf("%s%d", liveAccountSlotKeyPrefix, accountID)
}

func liveUserSlotKey(userID int64) string {
	return fmt.Sprintf("%s%d", liveUserSlotKeyPrefix, userID)
}

func liveAPIKeySlotKey(apiKeyID int64) string {
	return fmt.Sprintf("%s%d", liveAPIKeySlotKeyPrefix, apiKeyID)
}

func openAIWSIngressLeaseKey(apiKeyID int64) string {
	return fmt.Sprintf("%s%d", openAIWSIngressLeaseKeyPrefix, apiKeyID)
}

func waitQueueKey(userID int64) string {
	return fmt.Sprintf("%s%d", waitQueueKeyPrefix, userID)
}

func accountWaitKey(accountID int64) string {
	return fmt.Sprintf("%s%d", accountWaitKeyPrefix, accountID)
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (c *concurrencyCache) EnableUserConcurrencyAuthorizationFence() {
	if c != nil {
		c.userAuthorizationFenceEnabled.Store(true)
	}
}

func (c *concurrencyCache) SetUserConcurrencyAuthorizationCeiling(
	ctx context.Context,
	userID int64,
	projection service.UserConcurrencyAuthorizationFenceProjection,
) (bool, error) {
	if c == nil || c.rdb == nil || userID <= 0 {
		return false, errors.New("user concurrency authorization fence cache is unavailable")
	}
	if projection.Ceiling < 0 || projection.Revision < 0 {
		return false, errors.New("user concurrency authorization fence projection is invalid")
	}
	result, err := setUserAuthorizationCeilingScript.Run(ctx, c.rdb,
		[]string{userAuthorizationCeilingKey(userID), userAuthorizationCeilingUsersKey},
		strconv.FormatInt(userID, 10), projection.Revision, projection.Ceiling,
	).Int()
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

func (c *concurrencyCache) UserConcurrencyAuthorizationFenceReady(ctx context.Context) (bool, error) {
	if c == nil || c.rdb == nil {
		return false, errors.New("user concurrency authorization fence cache is unavailable")
	}
	value, err := c.rdb.Get(ctx, userAuthorizationFenceReadyKey).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return value == "1", nil
}

// BeginUserConcurrencyAuthorizationFenceReconcile removes the ready marker
// before rebuilding. The opaque token detects a Redis restart or a competing
// rebuild, so a snapshot can never mark ready after losing its own projection.
func (c *concurrencyCache) BeginUserConcurrencyAuthorizationFenceReconcile(ctx context.Context) (string, error) {
	if c == nil || c.rdb == nil {
		return "", errors.New("user concurrency authorization fence cache is unavailable")
	}
	token := uuid.NewString()
	if _, err := beginUserAuthorizationFenceReconcileScript.Run(ctx, c.rdb,
		[]string{userAuthorizationFenceReadyKey, userAuthorizationFenceReconcileKey}, token,
	).Result(); err != nil {
		return "", err
	}
	return token, nil
}

// FinishUserConcurrencyAuthorizationFenceReconcile sets ready only if the
// begin token still exists. Redis loss clears the token, keeping new admission
// fail-closed until a fresh projection is completed.
func (c *concurrencyCache) FinishUserConcurrencyAuthorizationFenceReconcile(ctx context.Context, token string) (bool, error) {
	if c == nil || c.rdb == nil || token == "" {
		return false, errors.New("user concurrency authorization fence cache is unavailable")
	}
	result, err := finishUserAuthorizationFenceReconcileScript.Run(ctx, c.rdb,
		[]string{userAuthorizationFenceReconcileKey, userAuthorizationFenceReadyKey}, token,
	).Int()
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

// BeginUserConcurrencyAuthorizationFenceMutation installs a persistent marker
// after the caller holds users.id FOR UPDATE. The lack of a TTL is deliberate:
// silent expiry could re-admit stale auth snapshots after a crashed writer.
// expectedRevision is the next durable projection revision when the caller
// already knows it; zero asks Redis to derive current projection revision+1
// atomically in the same marker-install script.
func (c *concurrencyCache) BeginUserConcurrencyAuthorizationFenceMutation(
	ctx context.Context,
	userID int64,
	token string,
	expectedRevision int64,
) error {
	if c == nil || c.rdb == nil || userID <= 0 || token == "" || expectedRevision < 0 {
		return errors.New("user concurrency authorization fence cache is unavailable")
	}
	_, err := beginUserAuthorizationFenceMutationScript.Run(ctx, c.rdb,
		[]string{
			userAuthorizationFenceMutationKey(userID),
			userAuthorizationCeilingKey(userID),
			userAuthorizationFenceMutationUsersKey,
		}, token, expectedRevision, strconv.FormatInt(userID, 10)).Result()
	return err
}

// FinishUserConcurrencyAuthorizationFenceMutation removes only the caller's
// marker. A later mutation may already own the key and must remain fail-closed.
func (c *concurrencyCache) FinishUserConcurrencyAuthorizationFenceMutation(ctx context.Context, userID int64, token string) (bool, error) {
	if c == nil || c.rdb == nil || userID <= 0 || token == "" {
		return false, errors.New("user concurrency authorization fence cache is unavailable")
	}
	result, err := finishUserAuthorizationFenceMutationScript.Run(ctx, c.rdb,
		[]string{userAuthorizationFenceMutationKey(userID), userAuthorizationFenceMutationUsersKey}, token, strconv.FormatInt(userID, 10)).Int()
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

// CaptureUserConcurrencyAuthorizationFenceMutation reads one marker's owner
// and expected revision atomically. The caller must retain the returned token
// and use it for any later cleanup; a fresh writer can safely replace it.
func (c *concurrencyCache) CaptureUserConcurrencyAuthorizationFenceMutation(
	ctx context.Context,
	userID int64,
) (service.UserConcurrencyAuthorizationFenceMutationMarker, bool, error) {
	if c == nil || c.rdb == nil || userID <= 0 {
		return service.UserConcurrencyAuthorizationFenceMutationMarker{}, false, errors.New("user concurrency authorization fence cache is unavailable")
	}
	raw, err := captureUserAuthorizationFenceMutationScript.Run(ctx, c.rdb,
		[]string{userAuthorizationFenceMutationKey(userID)}).Result()
	if err != nil {
		return service.UserConcurrencyAuthorizationFenceMutationMarker{}, false, err
	}
	token, err := redisScriptStringAt(raw, 0)
	if err != nil {
		return service.UserConcurrencyAuthorizationFenceMutationMarker{}, false, fmt.Errorf("parse mutation token: %w", err)
	}
	if token == "" {
		return service.UserConcurrencyAuthorizationFenceMutationMarker{}, false, nil
	}
	expectedRevision, err := redisScriptInt64At(raw, 1)
	if err != nil {
		return service.UserConcurrencyAuthorizationFenceMutationMarker{}, false, fmt.Errorf("parse mutation expected revision: %w", err)
	}
	return service.UserConcurrencyAuthorizationFenceMutationMarker{
		Token:            token,
		ExpectedRevision: expectedRevision,
	}, true, nil
}

// CaptureUserConcurrencyAuthorizationFenceMutations captures the currently
// indexed markers. The index is advisory; each marker is read atomically and
// later cleanup still performs an owner-token/version CAS.
func (c *concurrencyCache) CaptureUserConcurrencyAuthorizationFenceMutations(
	ctx context.Context,
) (map[int64]service.UserConcurrencyAuthorizationFenceMutationMarker, error) {
	if c == nil || c.rdb == nil {
		return nil, errors.New("user concurrency authorization fence cache is unavailable")
	}
	ids, err := c.rdb.SMembers(ctx, userAuthorizationFenceMutationUsersKey).Result()
	if err != nil {
		return nil, err
	}
	markers := make(map[int64]service.UserConcurrencyAuthorizationFenceMutationMarker, len(ids))
	for _, rawUserID := range ids {
		userID, err := strconv.ParseInt(rawUserID, 10, 64)
		if err != nil || userID <= 0 {
			continue
		}
		marker, ok, err := c.CaptureUserConcurrencyAuthorizationFenceMutation(ctx, userID)
		if err != nil {
			return nil, err
		}
		if ok {
			markers[userID] = marker
		}
	}
	return markers, nil
}

// ClearUserConcurrencyAuthorizationFenceMutationIfUnchanged removes a marker
// only when the captured token and expected revision still own the Redis key,
// and the durable snapshot has reached that expected revision. An in-flight
// writer therefore survives reconciliation, while a newer writer can never
// be deleted by an older callback.
func (c *concurrencyCache) ClearUserConcurrencyAuthorizationFenceMutationIfUnchanged(
	ctx context.Context,
	userID int64,
	marker service.UserConcurrencyAuthorizationFenceMutationMarker,
	observedRevision int64,
) (bool, error) {
	if c == nil || c.rdb == nil || userID <= 0 || marker.Token == "" || marker.ExpectedRevision <= 0 || observedRevision < 0 {
		return false, errors.New("user concurrency authorization fence cache is unavailable")
	}
	result, err := clearUserAuthorizationFenceMutationIfUnchangedScript.Run(ctx, c.rdb,
		[]string{userAuthorizationFenceMutationKey(userID), userAuthorizationFenceMutationUsersKey},
		marker.Token, strconv.FormatInt(userID, 10), marker.ExpectedRevision, observedRevision,
	).Int()
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

// redisUnixSeconds 统一使用 Redis 服务器时间，避免多实例本地时钟漂移导致索引提前/延后过期。
func (c *concurrencyCache) redisUnixSeconds(ctx context.Context) (int64, error) {
	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return 0, fmt.Errorf("redis TIME: %w", err)
	}
	return now.Unix(), nil
}

// slotIndexSpec 描述一个活跃索引及其对应的槽位/等待键构造方式。
// 用具名字段避免把 slotKey/waitKey 两个同签名函数按位置传参时写反。
type slotIndexSpec struct {
	indexKey string
	slotKey  func(int64) string
	waitKey  func(int64) string
}

var (
	accountSlotIndex = slotIndexSpec{indexKey: accountActiveIndexKey, slotKey: accountSlotKey, waitKey: accountWaitKey}
	userSlotIndex    = slotIndexSpec{indexKey: userActiveIndexKey, slotKey: userSlotKey, waitKey: waitQueueKey}
)

// VerifyClusterSlotTTL enforces that every process sharing this Redis namespace
// agrees on the exact same slotTTLSeconds before starting or sweeping slots (C-1).
//
// All checks and cold-start registration happen inside a SINGLE atomic Redis Lua
// script (verifyClusterSlotTTLScript) so legacy processes can never race between
// scanning and committing the contract:
//   - Existing contract matches -> PERSIST contract + SET permanent epoch (O(1)).
//   - Existing contract mismatches -> fail closed immediately (O(1)).
//   - Missing contract while epoch or any :exp key exists -> fail closed (contract key missing).
//   - Missing contract while any legacy non-empty slot/index exists -> fail closed without
//     guessing legacy writer TTL from key TTL; operator must explicitly initialize
//     `SET concurrency:cluster:slot_ttl_seconds:v1 <exact_seconds> NX` after verifying
//     cluster-wide gateway.concurrency_slot_ttl_minutes alignment.
//   - Verified empty namespace -> atomically registers contract + epoch.
func (c *concurrencyCache) VerifyClusterSlotTTL(ctx context.Context) error {
	if c == nil || c.rdb == nil {
		return nil
	}
	status, existing, err := runScriptInt64Pair(
		ctx,
		c.rdb,
		verifyClusterSlotTTLScript,
		[]string{clusterSlotTTLContractKey, clusterSlotTTLEpochKey, accountActiveIndexKey, userActiveIndexKey},
		c.slotTTLSeconds,
		accountSlotKeyPrefix,
		userSlotKeyPrefix,
		apiKeySlotKeyPrefix,
		accountActiveIndexKey,
		userActiveIndexKey,
	)
	if err != nil {
		return fmt.Errorf("verify cluster slot ttl contract: %w", err)
	}
	switch status {
	case 1:
		return nil
	case -1:
		return fmt.Errorf("cluster slot TTL contract key missing while active versioned slots exist (refusing silent recreation with %ds)", c.slotTTLSeconds)
	case -2:
		return fmt.Errorf("legacy non-empty slot namespace detected without cluster TTL contract (refusing auto-registration with %ds; verify cluster config and explicitly run SET %s <seconds> NX)", c.slotTTLSeconds, clusterSlotTTLContractKey)
	case -3:
		return fmt.Errorf("redis keyspace too large to atomically verify empty for auto-registering %ds slot TTL contract (explicitly run SET %s <seconds> NX)", c.slotTTLSeconds, clusterSlotTTLContractKey)
	default:
		return fmt.Errorf("cluster slot TTL mismatch: redis namespace expects %ds, local process configured %ds (refusing cross-TTL slot mutation)", existing, c.slotTTLSeconds)
	}
}

// touchActiveIndexAt 是写路径上的单调标记：主操作已成功时，使用 GT 仅在更大时更新
// 活跃索引的过期时间，防止较短的等待计数 TTL 把更长的槽位到期时间覆盖变小（C-1 / M-1）。
func (c *concurrencyCache) touchActiveIndexAt(ctx context.Context, indexKey string, id int64, expireAt int64) {
	if c == nil || c.rdb == nil || id <= 0 || expireAt <= 0 {
		return
	}
	if err := c.rdb.ZAddArgs(ctx, indexKey, redis.ZAddArgs{
		GT: true,
		Members: []redis.Z{{
			Score:  float64(expireAt),
			Member: strconv.FormatInt(id, 10),
		}},
	}).Err(); err != nil {
		logger.LegacyPrintf("repository.concurrency", "Warning: touch active index %s for %d failed: %v", indexKey, id, err)
	}
}

func (c *concurrencyCache) refreshAccountActiveIndex(ctx context.Context, accountID int64) {
	c.refreshActiveIndex(ctx, accountActiveIndexKey, accountID, accountSlotKey(accountID), accountWaitKey(accountID))
}

func (c *concurrencyCache) refreshUserActiveIndex(ctx context.Context, userID int64) {
	c.refreshActiveIndex(ctx, userActiveIndexKey, userID, userSlotKey(userID), waitQueueKey(userID))
}

// refreshActiveIndex 以 Redis 中的真实槽位/等待数为准原子重建索引状态。
// 释放槽位、等待计数减少、清理过期成员后都会调用它，防止索引残留。
// 检查负载归零与 ZREM/ZADD GT 在单条 Lua 脚本中原子执行，既确保归零后即时清理，
// 又避免并发 Acquire/IncrementWait 夹在读零与 ZREM 之间被误删（M-1）。
func (c *concurrencyCache) refreshActiveIndex(ctx context.Context, indexKey string, id int64, slotKey, waitKey string) {
	if c == nil || c.rdb == nil || id <= 0 {
		return
	}
	member := strconv.FormatInt(id, 10)
	if err := refreshActiveIndexScript.Run(
		ctx,
		c.rdb,
		[]string{indexKey, slotKey, waitKey, slotExpiryKey(slotKey), clusterSlotTTLContractKey, clusterSlotTTLEpochKey},
		member,
		c.slotTTLSeconds,
		c.waitQueueTTLSeconds,
	).Err(); err != nil {
		logger.LegacyPrintf("repository.concurrency", "Warning: refresh active index %s for %d failed: %v", indexKey, id, err)
	}
}

type activeIndexLoad struct {
	id        int64
	member    string
	slotCount int
	waitCount int
}

// activeIndexTTL 取槽位 TTL 与等待队列 TTL 中仍然需要关注的较大值。
// 只要并发槽位或等待计数还有负载，就保留索引；两者都为 0 时调用方会删除索引。
func (c *concurrencyCache) activeIndexTTL(slotCount int, waitCount int) int {
	ttlSeconds := 0
	if slotCount > 0 {
		ttlSeconds = c.slotTTLSeconds
	}
	if waitCount > 0 && c.waitQueueTTLSeconds > ttlSeconds {
		ttlSeconds = c.waitQueueTTLSeconds
	}
	return ttlSeconds
}

// readIndexLoads 批量读取索引候选的真实负载（账号/用户通用）。
// 分块 Pipeline 可以减少 Redis 往返，同时避免一次 Pipeline 塞入过多命令。
func (c *concurrencyCache) readIndexLoads(ctx context.Context, spec slotIndexSpec, members []string, now int64) ([]activeIndexLoad, []string, error) {
	loads := make([]activeIndexLoad, 0, len(members))
	staleMembers := make([]string, 0)
	candidates := make([]activeIndexLoad, 0, len(members))
	for _, member := range members {
		id, err := strconv.ParseInt(member, 10, 64)
		if err != nil || id <= 0 {
			staleMembers = append(staleMembers, member)
			continue
		}
		candidates = append(candidates, activeIndexLoad{id: id, member: member})
	}

	for start := 0; start < len(candidates); start += activeIndexPipelineChunkSize {
		end := start + activeIndexPipelineChunkSize
		if end > len(candidates) {
			end = len(candidates)
		}
		chunk := candidates[start:end]

		type loadCmd struct {
			activeIndexLoad
			countCmd *redis.Cmd
			getCmd   *redis.StringCmd
		}
		var cmds []loadCmd
		if err := c.execPrunePipeline(ctx, func() error {
			pipe := c.rdb.Pipeline()
			cmds = make([]loadCmd, 0, len(chunk))
			for _, candidate := range chunk {
				slotKey := spec.slotKey(candidate.id)
				waitKey := spec.waitKey(candidate.id)
				cmds = append(cmds, loadCmd{
					activeIndexLoad: candidate,
					countCmd:        pruneAndCountSlotScript.Run(ctx, pipe, []string{slotKey, slotExpiryKey(slotKey), clusterSlotTTLContractKey, clusterSlotTTLEpochKey}, c.slotTTLSeconds),
					getCmd:          pipe.Get(ctx, waitKey),
				})
			}
			_, execErr := pipe.Exec(ctx)
			for _, cmd := range cmds {
				if err := cmd.countCmd.Err(); err != nil {
					return err
				}
				if err := cmd.getCmd.Err(); err != nil && !errors.Is(err, redis.Nil) {
					return err
				}
			}
			if execErr != nil && !errors.Is(execErr, redis.Nil) {
				return execErr
			}
			return nil
		}); err != nil {
			return nil, nil, fmt.Errorf("pipeline exec: %w", err)
		}
		for _, cmd := range cmds {
			slotCount, _ := cmd.countCmd.Int()
			waitCount := 0
			if v, err := cmd.getCmd.Int(); err == nil && v > 0 {
				waitCount = v
			}
			loads = append(loads, activeIndexLoad{
				id:        cmd.id,
				member:    cmd.member,
				slotCount: slotCount,
				waitCount: waitCount,
			})
		}
	}

	return loads, staleMembers, nil
}

// removeActiveIndexMembersIfStale 仅移除当前 ZSCORE <= cutoff 的陈旧成员，
// 避免并发新入队/获取槽位写入的新索引被旧扫尾误删。
func (c *concurrencyCache) removeActiveIndexMembersIfStale(ctx context.Context, indexKey string, members []string, cutoff int64) {
	if len(members) == 0 {
		return
	}
	const chunkSize = 100
	for start := 0; start < len(members); start += chunkSize {
		end := start + chunkSize
		if end > len(members) {
			end = len(members)
		}
		chunk := members[start:end]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, cutoff)
		for _, member := range chunk {
			args = append(args, member)
		}
		if err := removeStaleIndexMembersScript.Run(ctx, c.rdb, []string{indexKey}, args...).Err(); err != nil && !errors.Is(err, redis.Nil) {
			logger.LegacyPrintf("repository.concurrency", "Warning: conditional remove %d active index members from %s failed: %v", len(chunk), indexKey, err)
		}
	}
}

// runScriptInt64Pair 执行返回两元素整数数组的 Lua 脚本并解析（如 {result, now}、{removed, remaining}）。
func runScriptInt64Pair(ctx context.Context, rdb *redis.Client, script *redis.Script, keys []string, args ...any) (int64, int64, error) {
	raw, err := script.Run(ctx, rdb, keys, args...).Result()
	if err != nil {
		return 0, 0, err
	}
	first, err := redisScriptInt64At(raw, 0)
	if err != nil {
		return 0, 0, fmt.Errorf("parse script value 0: %w", err)
	}
	second, err := redisScriptInt64At(raw, 1)
	if err != nil {
		return 0, 0, fmt.Errorf("parse script value 1: %w", err)
	}
	return first, second, nil
}

// redisScriptStringAt parses one string element from a Redis Lua array.
func redisScriptStringAt(result any, index int) (string, error) {
	values, ok := result.([]any)
	if !ok {
		return "", fmt.Errorf("expected redis script array, got %T", result)
	}
	if index < 0 || index >= len(values) {
		return "", fmt.Errorf("redis script array missing index %d", index)
	}
	switch value := values[index].(type) {
	case string:
		return value, nil
	case []byte:
		return string(value), nil
	case nil:
		return "", nil
	default:
		return "", fmt.Errorf("unexpected redis script value %T", value)
	}
}

// Account slot operations

func (c *concurrencyCache) AcquireAccountSlot(ctx context.Context, accountID int64, maxConcurrency int, requestID string) (bool, error) {
	key := accountSlotKey(accountID)
	// 时间戳在 Lua 脚本内使用 Redis TIME 命令获取，确保多实例时钟一致；
	// 契约校验、按写入期到期时间裁剪、写入永久哨兵与更新活跃索引在 acquireScript 内原子完成（C-1）。
	result, _, err := runScriptInt64Pair(
		ctx,
		c.rdb,
		acquireScript,
		[]string{key, liveAccountSlotKey(accountID), "", "", "", slotExpiryKey(key), clusterSlotTTLContractKey, clusterSlotTTLEpochKey, accountActiveIndexKey},
		maxConcurrency,
		c.slotTTLSeconds,
		requestID,
		0,
		strconv.FormatInt(accountID, 10),
	)
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

func (c *concurrencyCache) ReleaseAccountSlot(ctx context.Context, accountID int64, requestID string) error {
	key := accountSlotKey(accountID)
	if err := releaseSlotScript.Run(ctx, c.rdb, []string{key, slotExpiryKey(key)}, requestID).Err(); err != nil {
		return err
	}
	// 释放后用真实负载刷新索引；若没有槽位和等待计数，会移除索引 member。
	c.refreshAccountActiveIndex(ctx, accountID)
	return nil
}

func (c *concurrencyCache) GetAccountConcurrency(ctx context.Context, accountID int64) (int, error) {
	key := accountSlotKey(accountID)
	// 时间戳在 Lua 脚本内使用 Redis TIME 命令获取
	result, err := getCountScript.Run(ctx, c.rdb, []string{key, liveAccountSlotKey(accountID), slotExpiryKey(key), clusterSlotTTLContractKey, clusterSlotTTLEpochKey}, c.slotTTLSeconds).Int()
	if err != nil {
		return 0, err
	}
	return result, nil
}

func (c *concurrencyCache) GetAccountConcurrencyBatch(ctx context.Context, accountIDs []int64) (map[int64]int, error) {
	if len(accountIDs) == 0 {
		return map[int64]int{}, nil
	}

	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}

	type accountCmd struct {
		accountID int64
		remCmd    *redis.IntCmd
		countCmd  *redis.Cmd
		liveCmd   *redis.IntCmd
	}
	var cmds []accountCmd
	if err := c.execPrunePipeline(ctx, func() error {
		pipe := c.rdb.Pipeline()
		cmds = make([]accountCmd, 0, len(accountIDs))
		for _, accountID := range accountIDs {
			slotKey := accountSlotKeyPrefix + strconv.FormatInt(accountID, 10)
			liveKey := liveAccountSlotKeyPrefix + strconv.FormatInt(accountID, 10)
			remCmd := pipe.ZRemRangeByScore(ctx, liveKey, "-inf", strconv.FormatInt(now.Unix()-liveLeaseTTLSeconds, 10))
			cmds = append(cmds, accountCmd{
				accountID: accountID,
				remCmd:    remCmd,
				countCmd:  pruneAndCountSlotScript.Run(ctx, pipe, []string{slotKey, slotExpiryKey(slotKey), clusterSlotTTLContractKey, clusterSlotTTLEpochKey}, c.slotTTLSeconds),
				liveCmd:   pipe.ZCard(ctx, liveKey),
			})
		}
		_, execErr := pipe.Exec(ctx)
		for _, cmd := range cmds {
			if err := cmd.remCmd.Err(); err != nil {
				return err
			}
			if err := cmd.countCmd.Err(); err != nil {
				return err
			}
			if err := cmd.liveCmd.Err(); err != nil {
				return err
			}
		}
		if execErr != nil && !errors.Is(execErr, redis.Nil) {
			return execErr
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("pipeline exec: %w", err)
	}

	result := make(map[int64]int, len(accountIDs))
	for _, cmd := range cmds {
		slotCount, _ := cmd.countCmd.Int64()
		result[cmd.accountID] = int(slotCount + cmd.liveCmd.Val())
	}
	return result, nil
}

// User slot operations

func (c *concurrencyCache) AcquireUserSlot(ctx context.Context, userID int64, maxConcurrency int, requestID string) (bool, error) {
	key := userSlotKey(userID)
	// 时间戳在 Lua 脚本内使用 Redis TIME 命令获取，确保多实例时钟一致；
	// 槽位写入与用户活跃索引更新在 acquireScript 内原子完成（C-1）。
	strictFence := 0
	if c.userAuthorizationFenceEnabled.Load() {
		strictFence = 1
	}
	result, _, err := runScriptInt64Pair(ctx, c.rdb, acquireScript,
		[]string{
			key,
			liveUserSlotKey(userID),
			userAuthorizationCeilingKey(userID),
			userAuthorizationFenceReadyKey,
			userAuthorizationFenceMutationKey(userID),
			slotExpiryKey(key),
			clusterSlotTTLContractKey,
			clusterSlotTTLEpochKey,
			userActiveIndexKey,
		},
		maxConcurrency, c.slotTTLSeconds, requestID, strictFence, strconv.FormatInt(userID, 10))
	if err != nil {
		return false, err
	}
	if result == -1 {
		return false, service.ErrUserConcurrencyAuthorizationFenceNotReady
	}
	if result == -2 {
		return false, service.ErrUserConcurrencyAuthorizationFenceMutationInFlight
	}
	return result == 1 || result == 2, nil
}

func (c *concurrencyCache) ReleaseUserSlot(ctx context.Context, userID int64, requestID string) error {
	key := userSlotKey(userID)
	if err := releaseSlotScript.Run(ctx, c.rdb, []string{key, slotExpiryKey(key)}, requestID).Err(); err != nil {
		return err
	}
	// 释放后按 Redis 中剩余负载修正索引状态。
	c.refreshUserActiveIndex(ctx, userID)
	return nil
}

func (c *concurrencyCache) GetUserConcurrency(ctx context.Context, userID int64) (int, error) {
	key := userSlotKey(userID)
	// 时间戳在 Lua 脚本内使用 Redis TIME 命令获取
	result, err := getCountScript.Run(ctx, c.rdb, []string{key, liveUserSlotKey(userID), slotExpiryKey(key), clusterSlotTTLContractKey, clusterSlotTTLEpochKey}, c.slotTTLSeconds).Int()
	if err != nil {
		return 0, err
	}
	return result, nil
}

func (c *concurrencyCache) TrackAPIKeySlot(ctx context.Context, apiKeyID int64, requestID string) error {
	key := apiKeySlotKey(apiKeyID)
	_, err := trackSlotScript.Run(ctx, c.rdb, []string{key, slotExpiryKey(key), clusterSlotTTLContractKey, clusterSlotTTLEpochKey}, c.slotTTLSeconds, requestID).Result()
	return err
}

func (c *concurrencyCache) ReleaseAPIKeySlot(ctx context.Context, apiKeyID int64, requestID string) error {
	key := apiKeySlotKey(apiKeyID)
	return releaseSlotScript.Run(ctx, c.rdb, []string{key, slotExpiryKey(key)}, requestID).Err()
}

func (c *concurrencyCache) AcquireOpenAIWSIngressLease(ctx context.Context, apiKeyID int64, maxConnections int, leaseID string) (bool, error) {
	if c == nil || c.rdb == nil || apiKeyID <= 0 || maxConnections <= 0 || leaseID == "" {
		return false, nil
	}
	result, err := acquireOpenAIWSIngressLeaseScript.Run(
		ctx,
		c.rdb,
		[]string{openAIWSIngressLeaseKey(apiKeyID)},
		maxConnections,
		openAIWSIngressLeaseTTLSeconds,
		leaseID,
	).Int()
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

func (c *concurrencyCache) RefreshOpenAIWSIngressLease(ctx context.Context, apiKeyID int64, leaseID string) (bool, error) {
	if c == nil || c.rdb == nil || apiKeyID <= 0 || leaseID == "" {
		return false, nil
	}
	result, err := refreshOpenAIWSIngressLeaseScript.Run(
		ctx,
		c.rdb,
		[]string{openAIWSIngressLeaseKey(apiKeyID)},
		openAIWSIngressLeaseTTLSeconds,
		leaseID,
	).Int()
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

func (c *concurrencyCache) ReleaseOpenAIWSIngressLease(ctx context.Context, apiKeyID int64, leaseID string) error {
	if c == nil || c.rdb == nil || apiKeyID <= 0 || leaseID == "" {
		return nil
	}
	return c.rdb.ZRem(ctx, openAIWSIngressLeaseKey(apiKeyID), leaseID).Err()
}

func (c *concurrencyCache) AcquireLiveLease(
	ctx context.Context,
	accountID int64,
	accountMax int,
	userID int64,
	userMax int,
	apiKeyID int64,
	leaseID string,
	replacingRegularSlots bool,
) (bool, error) {
	if c == nil || c.rdb == nil || accountID <= 0 || userID <= 0 || apiKeyID <= 0 || leaseID == "" {
		return false, nil
	}
	replacing := 0
	if replacingRegularSlots {
		replacing = 1
	}
	result, err := acquireLiveLeaseScript.Run(ctx, c.rdb, []string{
		accountSlotKey(accountID),
		liveAccountSlotKey(accountID),
		userSlotKey(userID),
		liveUserSlotKey(userID),
		liveAPIKeySlotKey(apiKeyID),
		userAuthorizationCeilingKey(userID),
		userAuthorizationFenceReadyKey,
		userAuthorizationFenceMutationKey(userID),
	}, accountMax, userMax, liveLeaseTTLSeconds, leaseID, replacing, boolToInt(c.userAuthorizationFenceEnabled.Load())).Int()
	if err != nil {
		return false, err
	}
	if result == -1 {
		return false, service.ErrUserConcurrencyAuthorizationFenceNotReady
	}
	if result == -2 {
		return false, service.ErrUserConcurrencyAuthorizationFenceMutationInFlight
	}
	return result == 1, nil
}

func (c *concurrencyCache) RefreshLiveLease(ctx context.Context, accountID, userID, apiKeyID int64, leaseID string) (bool, error) {
	if c == nil || c.rdb == nil || leaseID == "" {
		return false, nil
	}
	result, err := refreshLiveLeaseScript.Run(ctx, c.rdb, []string{
		liveAccountSlotKey(accountID),
		liveUserSlotKey(userID),
		liveAPIKeySlotKey(apiKeyID),
	}, liveLeaseTTLSeconds, leaseID).Int()
	return result == 1, err
}

func (c *concurrencyCache) ReleaseLiveLease(ctx context.Context, accountID, userID, apiKeyID int64, leaseID string) error {
	if c == nil || c.rdb == nil || leaseID == "" {
		return nil
	}
	pipe := c.rdb.TxPipeline()
	pipe.ZRem(ctx, liveAccountSlotKey(accountID), leaseID)
	pipe.ZRem(ctx, liveUserSlotKey(userID), leaseID)
	pipe.ZRem(ctx, liveAPIKeySlotKey(apiKeyID), leaseID)
	_, err := pipe.Exec(ctx)
	return err
}

func (c *concurrencyCache) GetAPIKeyConcurrencyBatch(ctx context.Context, apiKeyIDs []int64) (map[int64]int, error) {
	if len(apiKeyIDs) == 0 {
		return map[int64]int{}, nil
	}

	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}

	type apiKeyCmd struct {
		apiKeyID int64
		remCmd   *redis.IntCmd
		countCmd *redis.Cmd
		liveCmd  *redis.IntCmd
	}
	var cmds []apiKeyCmd
	if err := c.execPrunePipeline(ctx, func() error {
		pipe := c.rdb.Pipeline()
		cmds = make([]apiKeyCmd, 0, len(apiKeyIDs))
		for _, apiKeyID := range apiKeyIDs {
			slotKey := apiKeySlotKeyPrefix + strconv.FormatInt(apiKeyID, 10)
			liveKey := liveAPIKeySlotKeyPrefix + strconv.FormatInt(apiKeyID, 10)
			remCmd := pipe.ZRemRangeByScore(ctx, liveKey, "-inf", strconv.FormatInt(now.Unix()-liveLeaseTTLSeconds, 10))
			cmds = append(cmds, apiKeyCmd{
				apiKeyID: apiKeyID,
				remCmd:   remCmd,
				countCmd: pruneAndCountSlotScript.Run(ctx, pipe, []string{slotKey, slotExpiryKey(slotKey), clusterSlotTTLContractKey, clusterSlotTTLEpochKey}, c.slotTTLSeconds),
				liveCmd:  pipe.ZCard(ctx, liveKey),
			})
		}
		_, execErr := pipe.Exec(ctx)
		for _, cmd := range cmds {
			if err := cmd.remCmd.Err(); err != nil {
				return err
			}
			if err := cmd.countCmd.Err(); err != nil {
				return err
			}
			if err := cmd.liveCmd.Err(); err != nil {
				return err
			}
		}
		if execErr != nil && !errors.Is(execErr, redis.Nil) {
			return execErr
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("pipeline exec: %w", err)
	}

	result := make(map[int64]int, len(apiKeyIDs))
	for _, cmd := range cmds {
		slotCount, _ := cmd.countCmd.Int64()
		result[cmd.apiKeyID] = int(slotCount + cmd.liveCmd.Val())
	}
	return result, nil
}

// Wait queue operations

func (c *concurrencyCache) IncrementWaitCount(ctx context.Context, userID int64, maxWait int) (bool, error) {
	key := waitQueueKey(userID)
	result, now, err := runScriptInt64Pair(ctx, c.rdb, incrementWaitScript, []string{key}, maxWait, c.waitQueueTTLSeconds)
	if err != nil {
		return false, err
	}
	if result == 1 {
		// 等待队列也会让用户保持“活跃”，否则槽位为 0 时后台任务可能漏看等待计数。
		c.touchActiveIndexAt(ctx, userActiveIndexKey, userID, now+int64(c.waitQueueTTLSeconds))
	}
	return result == 1, nil
}

func (c *concurrencyCache) DecrementWaitCount(ctx context.Context, userID int64) error {
	key := waitQueueKey(userID)
	_, err := decrementWaitScript.Run(ctx, c.rdb, []string{key}).Result()
	if err == nil {
		// 等待数减少后重新判断是否还需要保留索引。
		c.refreshUserActiveIndex(ctx, userID)
	}
	return err
}

// Account wait queue operations

func (c *concurrencyCache) IncrementAccountWaitCount(ctx context.Context, accountID int64, maxWait int) (bool, error) {
	key := accountWaitKey(accountID)
	result, now, err := runScriptInt64Pair(ctx, c.rdb, incrementAccountWaitScript, []string{key}, maxWait, c.waitQueueTTLSeconds)
	if err != nil {
		return false, err
	}
	if result == 1 {
		// 账号级等待队列同样写入账号活跃索引，供负载查询和清理任务使用。
		c.touchActiveIndexAt(ctx, accountActiveIndexKey, accountID, now+int64(c.waitQueueTTLSeconds))
	}
	return result == 1, nil
}

func (c *concurrencyCache) DecrementAccountWaitCount(ctx context.Context, accountID int64) error {
	key := accountWaitKey(accountID)
	_, err := decrementWaitScript.Run(ctx, c.rdb, []string{key}).Result()
	if err == nil {
		// 等待计数归零后索引需要同步删除，避免后台任务反复处理空账号。
		c.refreshAccountActiveIndex(ctx, accountID)
	}
	return err
}

func (c *concurrencyCache) GetAccountWaitingCount(ctx context.Context, accountID int64) (int, error) {
	key := accountWaitKey(accountID)
	val, err := c.rdb.Get(ctx, key).Int()
	if err != nil && !errors.Is(err, redis.Nil) {
		return 0, err
	}
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return val, nil
}

func (c *concurrencyCache) GetAccountsLoadBatch(ctx context.Context, accounts []service.AccountWithConcurrency) (map[int64]*service.AccountLoadInfo, error) {
	if len(accounts) == 0 {
		return map[int64]*service.AccountLoadInfo{}, nil
	}

	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}

	type accountCmds struct {
		id             int64
		maxConcurrency int
		remCmd         *redis.IntCmd
		countCmd       *redis.Cmd
		liveCmd        *redis.IntCmd
		getCmd         *redis.StringCmd
	}
	var cmds []accountCmds
	if err := c.execPrunePipeline(ctx, func() error {
		pipe := c.rdb.Pipeline()
		cmds = make([]accountCmds, 0, len(accounts))
		for _, acc := range accounts {
			slotKey := accountSlotKeyPrefix + strconv.FormatInt(acc.ID, 10)
			liveKey := liveAccountSlotKeyPrefix + strconv.FormatInt(acc.ID, 10)
			waitKey := accountWaitKeyPrefix + strconv.FormatInt(acc.ID, 10)
			remCmd := pipe.ZRemRangeByScore(ctx, liveKey, "-inf", strconv.FormatInt(now.Unix()-liveLeaseTTLSeconds, 10))
			ac := accountCmds{
				id:             acc.ID,
				maxConcurrency: acc.MaxConcurrency,
				remCmd:         remCmd,
				countCmd:       pruneAndCountSlotScript.Run(ctx, pipe, []string{slotKey, slotExpiryKey(slotKey), clusterSlotTTLContractKey, clusterSlotTTLEpochKey}, c.slotTTLSeconds),
				liveCmd:        pipe.ZCard(ctx, liveKey),
				getCmd:         pipe.Get(ctx, waitKey),
			}
			cmds = append(cmds, ac)
		}
		_, execErr := pipe.Exec(ctx)
		for _, ac := range cmds {
			if err := ac.remCmd.Err(); err != nil {
				return err
			}
			if err := ac.countCmd.Err(); err != nil {
				return err
			}
			if err := ac.liveCmd.Err(); err != nil {
				return err
			}
			if err := ac.getCmd.Err(); err != nil && !errors.Is(err, redis.Nil) {
				return err
			}
		}
		if execErr != nil && !errors.Is(execErr, redis.Nil) {
			return execErr
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("pipeline exec: %w", err)
	}

	loadMap := make(map[int64]*service.AccountLoadInfo, len(accounts))
	for _, ac := range cmds {
		slotCount, _ := ac.countCmd.Int64()
		currentConcurrency := int(slotCount + ac.liveCmd.Val())
		waitingCount := 0
		if v, err := ac.getCmd.Int(); err == nil {
			waitingCount = v
		}
		loadRate := 0
		if ac.maxConcurrency > 0 {
			loadRate = (currentConcurrency + waitingCount) * 100 / ac.maxConcurrency
		}
		loadMap[ac.id] = &service.AccountLoadInfo{
			AccountID:          ac.id,
			CurrentConcurrency: currentConcurrency,
			WaitingCount:       waitingCount,
			LoadRate:           loadRate,
		}
	}

	return loadMap, nil
}

func (c *concurrencyCache) GetUsersLoadBatch(ctx context.Context, users []service.UserWithConcurrency) (map[int64]*service.UserLoadInfo, error) {
	if len(users) == 0 {
		return map[int64]*service.UserLoadInfo{}, nil
	}

	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis TIME: %w", err)
	}

	type userCmds struct {
		id             int64
		maxConcurrency int
		remCmd         *redis.IntCmd
		countCmd       *redis.Cmd
		liveCmd        *redis.IntCmd
		getCmd         *redis.StringCmd
	}
	var cmds []userCmds
	if err := c.execPrunePipeline(ctx, func() error {
		pipe := c.rdb.Pipeline()
		cmds = make([]userCmds, 0, len(users))
		for _, u := range users {
			slotKey := userSlotKeyPrefix + strconv.FormatInt(u.ID, 10)
			liveKey := liveUserSlotKeyPrefix + strconv.FormatInt(u.ID, 10)
			waitKey := waitQueueKeyPrefix + strconv.FormatInt(u.ID, 10)
			remCmd := pipe.ZRemRangeByScore(ctx, liveKey, "-inf", strconv.FormatInt(now.Unix()-liveLeaseTTLSeconds, 10))
			uc := userCmds{
				id:             u.ID,
				maxConcurrency: u.MaxConcurrency,
				remCmd:         remCmd,
				countCmd:       pruneAndCountSlotScript.Run(ctx, pipe, []string{slotKey, slotExpiryKey(slotKey), clusterSlotTTLContractKey, clusterSlotTTLEpochKey}, c.slotTTLSeconds),
				liveCmd:        pipe.ZCard(ctx, liveKey),
				getCmd:         pipe.Get(ctx, waitKey),
			}
			cmds = append(cmds, uc)
		}
		_, execErr := pipe.Exec(ctx)
		for _, uc := range cmds {
			if err := uc.remCmd.Err(); err != nil {
				return err
			}
			if err := uc.countCmd.Err(); err != nil {
				return err
			}
			if err := uc.liveCmd.Err(); err != nil {
				return err
			}
			if err := uc.getCmd.Err(); err != nil && !errors.Is(err, redis.Nil) {
				return err
			}
		}
		if execErr != nil && !errors.Is(execErr, redis.Nil) {
			return execErr
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("pipeline exec: %w", err)
	}

	loadMap := make(map[int64]*service.UserLoadInfo, len(users))
	for _, uc := range cmds {
		slotCount, _ := uc.countCmd.Int64()
		currentConcurrency := int(slotCount + uc.liveCmd.Val())
		waitingCount := 0
		if v, err := uc.getCmd.Int(); err == nil {
			waitingCount = v
		}
		loadRate := 0
		if uc.maxConcurrency > 0 {
			loadRate = (currentConcurrency + waitingCount) * 100 / uc.maxConcurrency
		}
		loadMap[uc.id] = &service.UserLoadInfo{
			UserID:             uc.id,
			CurrentConcurrency: currentConcurrency,
			WaitingCount:       waitingCount,
			LoadRate:           loadRate,
		}
	}

	return loadMap, nil
}

func (c *concurrencyCache) CleanupExpiredAccountSlots(ctx context.Context, accountID int64) error {
	key := accountSlotKey(accountID)
	_, err := cleanupExpiredSlotsScript.Run(ctx, c.rdb, []string{key, slotExpiryKey(key), clusterSlotTTLContractKey, clusterSlotTTLEpochKey}, c.slotTTLSeconds).Result()
	if err == nil {
		// 单账号清理后同步索引，保持后台批量清理的候选集准确。
		c.refreshAccountActiveIndex(ctx, accountID)
	}
	return err
}

// CleanupExpiredAccountSlotKeys 处理账号与用户两个活跃索引中已到期的候选。
// （方法名中的 Account 是历史遗留，保留以避免接口变更；实际同时回收两个索引，
// 否则 user 索引的过期成员没有任何清理路径，会无界累积。）
func (c *concurrencyCache) CleanupExpiredAccountSlotKeys(ctx context.Context) error {
	if err := c.VerifyClusterSlotTTL(ctx); err != nil {
		return err
	}
	if err := c.reconcileExpiredIndexCandidates(ctx, accountSlotIndex); err != nil {
		return err
	}
	return c.reconcileExpiredIndexCandidates(ctx, userSlotIndex)
}

// reconcileExpiredIndexCandidates 处理单个活跃索引中 score 已到期的候选：
// 无真实负载则移除 member；仍有负载则按真实负载批量刷新 score。
func (c *concurrencyCache) reconcileExpiredIndexCandidates(ctx context.Context, spec slotIndexSpec) error {
	now, err := c.redisUnixSeconds(ctx)
	if err != nil {
		return err
	}
	members, err := c.rdb.ZRangeArgs(ctx, redis.ZRangeArgs{
		Key:     spec.indexKey,
		Start:   "-inf",
		Stop:    strconv.FormatInt(now, 10),
		ByScore: true,
		Count:   activeIndexCleanupBatchSize,
	}).Result()
	if err != nil {
		return fmt.Errorf("read expired index %s: %w", spec.indexKey, err)
	}

	loads, staleMembers, err := c.readIndexLoads(ctx, spec, members, now)
	if err != nil {
		return err
	}
	refreshed := make([]redis.Z, 0, len(loads))
	for _, load := range loads {
		if load.slotCount == 0 && load.waitCount <= 0 {
			// 真实槽位和等待数都为空，说明这个索引 member 已经完成使命。
			staleMembers = append(staleMembers, load.member)
			continue
		}
		refreshed = append(refreshed, redis.Z{
			Score:  float64(now + int64(c.activeIndexTTL(load.slotCount, load.waitCount))),
			Member: load.member,
		})
	}
	if len(refreshed) > 0 {
		if err := c.rdb.ZAddArgs(ctx, spec.indexKey, redis.ZAddArgs{
			XX:      true,
			GT:      true,
			Members: refreshed,
		}).Err(); err != nil {
			logger.LegacyPrintf("repository.concurrency", "Warning: refresh %d active index members in %s failed: %v", len(refreshed), spec.indexKey, err)
		}
	}
	c.removeActiveIndexMembersIfStale(ctx, spec.indexKey, staleMembers, now)
	return nil
}

// CleanupStaleProcessSlots 执行多进程安全的到期槽位清扫。
// 该方法严禁按进程前缀删除其他活跃同伴持有的未过期槽位或活跃等待计数，
// 仅在通过集群槽位 TTL 契约校验后，依据槽位过期时间戳（now - slotTTLSeconds）回收已过期成员并整理已到期索引。
func (c *concurrencyCache) CleanupStaleProcessSlots(ctx context.Context, _ string) error {
	if err := c.VerifyClusterSlotTTL(ctx); err != nil {
		return err
	}
	now, err := c.redisUnixSeconds(ctx)
	if err != nil {
		return err
	}

	accountMembers, err := c.allIndexMembersWithScores(ctx, accountActiveIndexKey)
	if err != nil {
		return err
	}
	if err := c.cleanupExpiredSlotsForIndex(ctx, accountSlotIndex, accountMembers, now); err != nil {
		return err
	}

	userMembers, err := c.allIndexMembersWithScores(ctx, userActiveIndexKey)
	if err != nil {
		return err
	}
	return c.cleanupExpiredSlotsForIndex(ctx, userSlotIndex, userMembers, now)
}

// allIndexMembersWithScores 返回索引中全部 member 及其当前 score（含已到期成员）。
func (c *concurrencyCache) allIndexMembersWithScores(ctx context.Context, indexKey string) ([]redis.Z, error) {
	members, err := c.rdb.ZRangeWithScores(ctx, indexKey, 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("read active index %s: %w", indexKey, err)
	}
	return members, nil
}

// cleanupExpiredSlotsForIndex 仅按槽位 TTL 回收已过期槽位成员，绝不删除活进程槽位或活跃等待计数。
func (c *concurrencyCache) cleanupExpiredSlotsForIndex(
	ctx context.Context,
	spec slotIndexSpec,
	entries []redis.Z,
	now int64,
) error {
	invalidMembers := make([]any, 0)
	staleExpiredMembers := make([]string, 0)
	refreshed := make([]redis.Z, 0)

	for _, entry := range entries {
		member, ok := entry.Member.(string)
		if !ok {
			member = fmt.Sprint(entry.Member)
		}
		id, err := strconv.ParseInt(member, 10, 64)
		if err != nil || id <= 0 {
			invalidMembers = append(invalidMembers, member)
			continue
		}

		slotKey := spec.slotKey(id)
		if _, err := cleanupExpiredSlotsScript.Run(ctx, c.rdb, []string{slotKey, slotExpiryKey(slotKey), clusterSlotTTLContractKey, clusterSlotTTLEpochKey}, c.slotTTLSeconds).Result(); err != nil {
			return fmt.Errorf("cleanup expired slots %s: %w", slotKey, err)
		}

		pipe := c.rdb.Pipeline()
		zcardCmd := pipe.ZCard(ctx, slotKey)
		waitCmd := pipe.Get(ctx, spec.waitKey(id))
		_, execErr := pipe.Exec(ctx)
		if err := zcardCmd.Err(); err != nil {
			return fmt.Errorf("read post-cleanup zcard %s: %w", slotKey, err)
		}
		if err := waitCmd.Err(); err != nil && !errors.Is(err, redis.Nil) {
			return fmt.Errorf("read post-cleanup wait %s: %w", slotKey, err)
		}
		if execErr != nil && !errors.Is(execErr, redis.Nil) {
			return fmt.Errorf("read post-cleanup load %s: %w", slotKey, execErr)
		}
		slotCount := int(zcardCmd.Val())
		waitCount := 0
		if v, err := waitCmd.Int(); err == nil && v > 0 {
			waitCount = v
		}

		if slotCount > 0 || waitCount > 0 {
			refreshed = append(refreshed, redis.Z{
				Score:  float64(now + int64(c.activeIndexTTL(slotCount, waitCount))),
				Member: member,
			})
		} else if int64(entry.Score) <= now {
			staleExpiredMembers = append(staleExpiredMembers, member)
		}
	}

	if len(invalidMembers) > 0 {
		if err := c.rdb.ZRem(ctx, spec.indexKey, invalidMembers...).Err(); err != nil {
			logger.LegacyPrintf("repository.concurrency", "Warning: remove %d invalid index members in %s failed: %v", len(invalidMembers), spec.indexKey, err)
		}
	}
	if len(refreshed) > 0 {
		if err := c.rdb.ZAddArgs(ctx, spec.indexKey, redis.ZAddArgs{
			XX:      true,
			GT:      true,
			Members: refreshed,
		}).Err(); err != nil {
			logger.LegacyPrintf("repository.concurrency", "Warning: refresh %d active index members in %s failed: %v", len(refreshed), spec.indexKey, err)
		}
	}
	c.removeActiveIndexMembersIfStale(ctx, spec.indexKey, staleExpiredMembers, now)
	return nil
}

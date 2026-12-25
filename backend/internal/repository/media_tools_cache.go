package repository

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

type mediaToolsQuotaCache struct {
	rdb *redis.Client
}

// NewMediaToolsQuotaCache returns a Redis-backed quota store for free media tools.
func NewMediaToolsQuotaCache(rdb *redis.Client) service.MediaToolsQuotaCache {
	if rdb == nil {
		return nil
	}
	return &mediaToolsQuotaCache{rdb: rdb}
}

// One admission decision for both windows. Refunding the daily slot never
// refunds the burst counter: an unhealthy upstream must not invite a retry storm.
var mediaToolsReserveScript = redis.NewScript(`
local burst = tonumber(redis.call('GET',KEYS[1]) or '0')
local used = tonumber(redis.call('GET',KEYS[2]) or '0')
if burst < 0 or used < 0 then return redis.error_reply('invalid counter') end
if burst >= tonumber(ARGV[1]) then return -1 end
if used >= tonumber(ARGV[2]) then return -2 end
redis.call('INCR',KEYS[1])
redis.call('EXPIRE',KEYS[1],90)
local n = redis.call('INCR',KEYS[2])
redis.call('EXPIREAT',KEYS[2],ARGV[3])
return n`)

var mediaToolsRefundScript = redis.NewScript(`
if tonumber(redis.call('GET',KEYS[1]) or '0') > 0 then return redis.call('DECR',KEYS[1]) end
return 0`)

func (c *mediaToolsQuotaCache) GetUsed(ctx context.Context, imageKey, sttKey string) (int, int, error) {
	values, err := c.rdb.MGet(ctx, imageKey, sttKey).Result()
	if err != nil {
		return 0, 0, err
	}
	var out [2]int
	for i := 0; i < 2 && i < len(values); i++ {
		if values[i] == nil {
			continue
		}
		n, parseErr := strconv.Atoi(fmt.Sprint(values[i]))
		if parseErr != nil || n < 0 {
			return 0, 0, fmt.Errorf("invalid media tools quota counter")
		}
		out[i] = n
	}
	return out[0], out[1], nil
}

func (c *mediaToolsQuotaCache) Reserve(ctx context.Context, minuteKey, dailyKey string, perMinuteLimit, dailyLimit int, expireAtUnix int64) (int, error) {
	return mediaToolsReserveScript.Run(ctx, c.rdb, []string{minuteKey, dailyKey}, perMinuteLimit, dailyLimit, expireAtUnix).Int()
}

func (c *mediaToolsQuotaCache) Refund(ctx context.Context, dailyKey string) error {
	// The HTTP request may already be cancelled. Use the original reservation
	// key even when inference straddles midnight.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return mediaToolsRefundScript.Run(cleanup, c.rdb, []string{dailyKey}).Err()
}

package repository

import (
	"context"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// MatchUserConcurrencyProjections only reads fields used by the primary CAS.
// Chunk pipelines to bound memory; missing or malformed hashes cannot pass.
func (c *concurrencyCache) MatchUserConcurrencyProjections(ctx context.Context, want map[int64]service.UserConcurrencyAuthorizationFenceProjection) (bool, error) {
	const batchSize = 128
	jobs := make(map[int64]*redis.SliceCmd, batchSize)
	pipe := c.rdb.Pipeline()
	flush := func() (bool, error) {
		if _, err := pipe.Exec(ctx); err != nil {
			return false, err
		}
		for id, cmd := range jobs {
			v, err := cmd.Result()
			if err != nil {
				return false, err
			}
			p := want[id]
			if len(v) != 2 || v[0] != strconv.FormatInt(p.Revision, 10) || v[1] != strconv.Itoa(p.Ceiling) {
				return false, nil
			}
		}
		clear(jobs)
		return true, nil
	}
	for id, p := range want {
		if id <= 0 || p.Revision < 0 || p.Ceiling < 0 {
			return false, nil
		}
		jobs[id] = pipe.HMGet(ctx, userAuthorizationCeilingKey(id), "revision", "ceiling")
		if len(jobs) == batchSize {
			if ok, err := flush(); !ok || err != nil {
				return false, err
			}
		}
	}
	if len(jobs) > 0 {
		return flush()
	}
	return true, nil
}

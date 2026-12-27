package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrBreakdownRedisNil marks a missing Redis key without importing go-redis in service.
var ErrBreakdownRedisNil = errors.New("video breakdown redis nil")

// VideoBreakdownRedis isolates Redis operations for video breakdown jobs outside service.
type VideoBreakdownRedis interface {
	EvalText(ctx context.Context, script string, keys []string, args ...any) (string, error)
	EvalErr(ctx context.Context, script string, keys []string, args ...any) error
	GetInt(ctx context.Context, key string) (int, error)
	GetBytes(ctx context.Context, key string) ([]byte, error)
	LRange(ctx context.Context, key string, start, stop int64) ([]string, error)
	MGet(ctx context.Context, keys ...string) ([]any, error)
}

// A nil Redis client selects local mode. Never switch stores following a network
// error: doing so could admit a duplicate paid analysis or bypass quota.
type breakdownStore struct {
	redis    VideoBreakdownRedis
	ttl      time.Duration
	mu       sync.Mutex
	jobs     map[string]VideoBreakdownJob
	counts   map[string]int
	receipts map[string]string
}

func breakdownPrefix(uid int64) string { return fmt.Sprintf("video_breakdown:{%d}:", uid) }
func breakdownDayKey(uid int64, now time.Time) string {
	return breakdownPrefix(uid) + "day:" + now.UTC().Add(8*time.Hour).Format("20060102")
}

// Publish the initial job, receipt and index together with the quota reservation.
const breakdownReserve = `
local old = redis.call('GET',KEYS[1])
if old then return old end
if ARGV[8]=='0' then return 'busy' end
if tonumber(redis.call('GET',KEYS[2]) or '0')>=tonumber(ARGV[1]) or
   tonumber(redis.call('GET',KEYS[3]) or '0')>=tonumber(ARGV[2]) then return 'quota' end
redis.call('INCR',KEYS[2]); redis.call('EXPIRE',KEYS[2],90)
redis.call('INCR',KEYS[3]); redis.call('EXPIRE',KEYS[3],90000)
redis.call('SET',KEYS[1],ARGV[3],'EX',ARGV[4])
redis.call('SET',KEYS[4],ARGV[5],'EX',ARGV[4])
redis.call('SET',KEYS[5],ARGV[5],'EX',ARGV[4])
redis.call('LPUSH',KEYS[6],ARGV[6]); redis.call('LTRIM',KEYS[6],0,19); redis.call('EXPIRE',KEYS[6],ARGV[4])
return ARGV[7]`

func (s *VideoBreakdownService) reserve(ctx context.Context, j VideoBreakdownJob, key, digest string, space bool) (string, error) {
	b := s.store
	prefix := breakdownPrefix(j.UserID)
	minute := fmt.Sprintf("%sminute:%d", prefix, j.CreatedAt.Unix()/60)
	day := breakdownDayKey(j.UserID, j.CreatedAt)
	receipt := prefix + "idem:" + key
	value := digest + ":" + j.JobID
	var old string
	if b.redis != nil {
		raw, _ := json.Marshal(j)
		v, err := b.redis.EvalText(ctx, breakdownReserve, []string{receipt, minute, day, prefix + "job:" + j.JobID, prefix + "summary:" + j.JobID, prefix + "recent"}, s.cfg.PerMinuteLimit, s.cfg.DailyLimit, value, int64(b.ttl.Seconds()), raw, j.JobID, "new", space)
		if err != nil {
			return "", ErrBreakdownUnavailable
		}
		switch v {
		case "new":
			return j.JobID, nil
		case "busy":
			return "", errBreakdownBusy
		case "quota":
			return "", errBreakdownQuota
		}
		old = v
	} else {
		b.mu.Lock()
		defer b.mu.Unlock()
		old = b.receipts[receipt]
		if old == "" {
			if !space {
				return "", errBreakdownBusy
			}
			if b.counts[minute] >= s.cfg.PerMinuteLimit || b.counts[day] >= s.cfg.DailyLimit {
				return "", errBreakdownQuota
			}
			b.increment(minute, 90*time.Second)
			b.increment(day, 25*time.Hour)
			b.receipts[receipt] = value
			b.jobs[j.JobID] = j
			time.AfterFunc(b.ttl, func() { b.mu.Lock(); defer b.mu.Unlock(); delete(b.receipts, receipt); delete(b.jobs, j.JobID) })
			return j.JobID, nil
		}
	}
	hash, id, ok := strings.Cut(old, ":")
	if !ok || hash != digest {
		return "", errBreakdownConflict
	}
	return id, nil
}

func (b *breakdownStore) increment(key string, ttl time.Duration) {
	if _, ok := b.counts[key]; !ok {
		time.AfterFunc(ttl, func() { b.mu.Lock(); defer b.mu.Unlock(); delete(b.counts, key) })
	}
	b.counts[key]++
}

func (b *breakdownStore) used(ctx context.Context, uid int64) (int, error) {
	key := breakdownDayKey(uid, time.Now())
	if b.redis != nil {
		n, e := b.redis.GetInt(ctx, key)
		if e != nil && !errors.Is(e, ErrBreakdownRedisNil) {
			return 0, ErrBreakdownUnavailable
		}
		return n, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.counts[key], nil
}

// Atomically finalize and refund a failed job once. The minute counter is never refunded.
const breakdownSave = `
local current=redis.call('GET',KEYS[1])
if not current then return 0 end
local status=cjson.decode(current).status
if status=='completed' or status=='failed' then return 0 end
if ARGV[3]=='failed' and tonumber(redis.call('GET',KEYS[3]) or '0')>0 then redis.call('DECR',KEYS[3]) end
redis.call('SET',KEYS[1],ARGV[1],'KEEPTTL'); redis.call('SET',KEYS[2],ARGV[2],'KEEPTTL'); return 1`

func (b *breakdownStore) save(j VideoBreakdownJob) error {
	j.UpdatedAt = time.Now()
	day := breakdownDayKey(j.UserID, j.CreatedAt)
	if b.redis != nil {
		prefix := breakdownPrefix(j.UserID)
		raw, e := json.Marshal(j)
		if e != nil {
			return e
		}
		summary, _ := json.Marshal(j.summary())
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return b.redis.EvalErr(ctx, breakdownSave, []string{prefix + "job:" + j.JobID, prefix + "summary:" + j.JobID, day}, raw, summary, j.Status)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if old, ok := b.jobs[j.JobID]; ok && old.Status != "failed" && old.Status != "completed" {
		if j.Status == "failed" && b.counts[day] > 0 {
			b.counts[day]--
		}
		b.jobs[j.JobID] = j
	}
	return nil
}

func (s *VideoBreakdownService) GetJob(ctx context.Context, uid int64, id string) (*VideoBreakdownJob, error) {
	if !s.cfg.Enabled || uid <= 0 || !CanvasID(id) {
		return nil, ErrBreakdownNotFound
	}
	b := s.store
	var j VideoBreakdownJob
	if b.redis != nil {
		raw, e := b.redis.GetBytes(ctx, breakdownPrefix(uid)+"job:"+id)
		if errors.Is(e, ErrBreakdownRedisNil) {
			return nil, ErrBreakdownNotFound
		}
		if e != nil || json.Unmarshal(raw, &j) != nil {
			return nil, ErrBreakdownUnavailable
		}
	} else {
		b.mu.Lock()
		j = b.jobs[id]
		b.mu.Unlock()
	}
	if j.UserID != uid || j.JobID != id {
		return nil, ErrBreakdownNotFound
	}
	return &j, nil
}

func (s *VideoBreakdownService) ListJobs(ctx context.Context, uid int64) ([]VideoBreakdownJob, error) {
	if !s.cfg.Enabled || uid <= 0 {
		return nil, ErrBreakdownUnavailable
	}
	b := s.store
	out := []VideoBreakdownJob{}
	if b.redis == nil {
		b.mu.Lock()
		for _, j := range b.jobs {
			if j.UserID == uid {
				out = append(out, j.summary())
			}
		}
		b.mu.Unlock()
		sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
		return out[:min(len(out), 20)], nil
	}
	prefix := breakdownPrefix(uid)
	keys, e := b.redis.LRange(ctx, prefix+"recent", 0, 19)
	if e != nil {
		return nil, ErrBreakdownUnavailable
	}
	if len(keys) == 0 {
		return out, nil
	}
	for i := range keys {
		keys[i] = prefix + "summary:" + keys[i]
	}
	items, e := b.redis.MGet(ctx, keys...)
	if e != nil {
		return nil, ErrBreakdownUnavailable
	}
	for _, raw := range items {
		var j VideoBreakdownJob
		if str, ok := raw.(string); ok && json.Unmarshal([]byte(str), &j) == nil && j.UserID == uid {
			out = append(out, j.summary())
		}
	}
	return out, nil
}

package service

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type MediaToolsAllowance struct {
	Used      int      `json:"used"`
	Limit     int      `json:"limit"`
	Remaining int      `json:"remaining"`
	MaxBytes  int64    `json:"max_bytes"`
	Tools     []string `json:"tools,omitempty"`
	Engines   []string `json:"engines,omitempty"`
}

type MediaToolsQuota struct {
	Enabled        bool                `json:"enabled"`
	Available      bool                `json:"available"`
	ResetAt        time.Time           `json:"reset_at"`
	QueueDepth     int                 `json:"queue_depth"`
	MaxQueue       int                 `json:"max_queue"`
	PerMinuteLimit int                 `json:"per_minute_limit"`
	Image          MediaToolsAllowance `json:"image"`
	STT            MediaToolsAllowance `json:"stt"`
}

var mediaToolsZone = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return loc
}()

type mediaWindow struct {
	now, reset         time.Time
	image, stt, minute string
}

func (s *MediaToolsService) window(userID int64) mediaWindow {
	now := s.now().In(mediaToolsZone)
	suffix := fmt.Sprintf("%d:%s", userID, now.Format("20060102"))
	return mediaWindow{now: now, reset: time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, mediaToolsZone),
		image: "media_tools:quota:image:" + suffix, stt: "media_tools:quota:stt:" + suffix,
		minute: fmt.Sprintf("media_tools:rl:min:%d:%d", userID, now.Unix()/60)}
}

type mediaCounter struct {
	used   int
	expiry time.Time
}

func (s *MediaToolsService) QuotaSnapshot(ctx context.Context, userID int64) (MediaToolsQuota, error) {
	w := s.window(userID)
	cfg := s.cfg
	q := MediaToolsQuota{Enabled: cfg.Enabled, Available: s.ready, ResetAt: w.reset,
		QueueDepth: max(0, len(s.slots)-cap(s.running)), MaxQueue: cfg.MaxQueue, PerMinuteLimit: cfg.PerMinuteLimit,
		Image: MediaToolsAllowance{Limit: cfg.ImageDailyLimit, MaxBytes: cfg.MaxImageBytes, Tools: []string{"remove-bg", "inpaint", "face-restore"}},
		STT:   MediaToolsAllowance{Limit: cfg.STTDailyLimit, MaxBytes: cfg.MaxAudioBytes, Engines: []string{"whisper", "sensevoice"}}}
	if s.rdb != nil {
		values, err := s.rdb.MGet(ctx, w.image, w.stt).Result()
		if err != nil {
			return MediaToolsQuota{}, ErrMediaToolsUnavailable
		}
		for i, a := range []*MediaToolsAllowance{&q.Image, &q.STT} {
			if values[i] != nil {
				a.Used, err = strconv.Atoi(fmt.Sprint(values[i]))
				if err != nil || a.Used < 0 {
					return MediaToolsQuota{}, ErrMediaToolsUnavailable
				}
			}
		}
	} else {
		s.mu.Lock()
		q.Image.Used = s.counts[w.image].used
		q.STT.Used = s.counts[w.stt].used
		s.mu.Unlock()
	}
	q.Image.Remaining = max(0, q.Image.Limit-q.Image.Used)
	q.STT.Remaining = max(0, q.STT.Limit-q.STT.Used)
	return q, nil
}

// One admission decision for both windows. Refunding the daily slot never
// refunds the burst counter: an unhealthy upstream must not invite a retry storm.
var mediaReserve = redis.NewScript(`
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

var mediaRefund = redis.NewScript(`
if tonumber(redis.call('GET',KEYS[1]) or '0') > 0 then return redis.call('DECR',KEYS[1]) end
return 0`)

func (s *MediaToolsService) reserve(ctx context.Context, userID int64, stt bool) (string, MediaToolsAllowance, error) {
	w := s.window(userID)
	key, limit := w.image, s.cfg.ImageDailyLimit
	if stt {
		key, limit = w.stt, s.cfg.STTDailyLimit
	}
	expiry := w.reset.Add(time.Hour)
	var used int
	if s.rdb != nil {
		n, err := mediaReserve.Run(ctx, s.rdb, []string{w.minute, key}, s.cfg.PerMinuteLimit, limit, expiry.Unix()).Int()
		if err != nil {
			return "", MediaToolsAllowance{}, ErrMediaToolsUnavailable
		}
		used = n
	} else {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !w.now.Before(s.nextSweep) {
			for k, c := range s.counts {
				if !w.now.Before(c.expiry) {
					delete(s.counts, k)
				}
			}
			s.nextSweep = w.now.Add(time.Minute)
		}
		burst := s.counts[w.minute].used
		switch {
		case burst >= s.cfg.PerMinuteLimit:
			used = -1
		case s.counts[key].used >= limit:
			used = -2
		default:
			used = s.counts[key].used + 1
			s.counts[w.minute] = mediaCounter{burst + 1, w.now.Add(90 * time.Second)}
			s.counts[key] = mediaCounter{used, expiry}
		}
	}
	switch used {
	case -1:
		return "", MediaToolsAllowance{}, ErrMediaToolsRateLimited
	case -2:
		return "", MediaToolsAllowance{}, ErrMediaToolsQuotaExceeded
	}
	return key, MediaToolsAllowance{Used: used, Limit: limit, Remaining: limit - used}, nil
}

func (s *MediaToolsService) refund(ctx context.Context, key string) error {
	if s.rdb != nil {
		// The HTTP request may already be cancelled. Use the original reservation
		// key even when inference straddles midnight.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		return mediaRefund.Run(cleanup, s.rdb, []string{key}).Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.counts[key]; c.used > 0 {
		c.used--
		s.counts[key] = c
	}
	return nil
}

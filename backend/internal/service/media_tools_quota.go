package service

import (
	"context"
	"fmt"
	"time"
)

// MediaToolsQuotaCache abstracts shared quota counters so service stays decoupled from Redis.
type MediaToolsQuotaCache interface {
	GetUsed(ctx context.Context, imageKey, sttKey string) (imageUsed, sttUsed int, err error)
	Reserve(ctx context.Context, minuteKey, dailyKey string, perMinuteLimit, dailyLimit int, expireAtUnix int64) (int, error)
	Refund(ctx context.Context, dailyKey string) error
}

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
	if s.cache != nil {
		imgUsed, sttUsed, err := s.cache.GetUsed(ctx, w.image, w.stt)
		if err != nil || imgUsed < 0 || sttUsed < 0 {
			return MediaToolsQuota{}, ErrMediaToolsUnavailable
		}
		q.Image.Used = imgUsed
		q.STT.Used = sttUsed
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

func (s *MediaToolsService) reserve(ctx context.Context, userID int64, stt bool) (string, MediaToolsAllowance, error) {
	w := s.window(userID)
	key, limit := w.image, s.cfg.ImageDailyLimit
	if stt {
		key, limit = w.stt, s.cfg.STTDailyLimit
	}
	expiry := w.reset.Add(time.Hour)
	var used int
	if s.cache != nil {
		n, err := s.cache.Reserve(ctx, w.minute, key, s.cfg.PerMinuteLimit, limit, expiry.Unix())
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
	if s.cache != nil {
		return s.cache.Refund(ctx, key)
	}
	s.mu.Lock()
	if c := s.counts[key]; c.used > 0 {
		c.used--
		s.counts[key] = c
	}
	s.mu.Unlock()
	return nil
}

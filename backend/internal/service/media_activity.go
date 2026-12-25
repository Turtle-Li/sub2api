package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Media activity enum constants (compact SMALLINT storage).
const (
	MediaActivitySourceCLI       int16 = 1
	MediaActivitySourceWebStudio int16 = 2
	MediaActivitySourceCanvas    int16 = 3

	MediaActivityOpImage        int16 = 1
	MediaActivityOpVideo        int16 = 2
	MediaActivityOpTTS          int16 = 3
	MediaActivityOpBGM          int16 = 4
	MediaActivityOpVoiceEnroll  int16 = 5
	MediaActivityOpDirector     int16 = 6
	MediaActivityOpDigitalHuman int16 = 7
	MediaActivityOpOther        int16 = 99

	MediaActivityStatusInProgress       int16 = 1
	MediaActivityStatusSucceeded        int16 = 2
	MediaActivityStatusFailed           int16 = 3
	MediaActivityStatusPendingReconcile int16 = 4
	MediaActivityStatusReview           int16 = 5

	MediaActivityRefundNone    int16 = 0
	MediaActivityRefundPartial int16 = 1
	MediaActivityRefundFull    int16 = 2
)

const (
	mediaActivityQueueCapacity   = 8192
	mediaActivityBatchMaxRows    = 200
	mediaActivityFlushInterval   = 500 * time.Millisecond
	mediaActivityWriteTimeout    = 2 * time.Second
	mediaActivityDedupeWindow    = 60 * time.Second
	mediaActivityReconcilePeriod = 3 * time.Minute
	mediaActivityPartitionPeriod = 12 * time.Hour
	mediaActivityRetentionDays   = 90
)

// MediaActivityMeta holds non-sensitive, lightweight execution parameters
// captured at request time for UI badges and expanded details (never prompts).
type MediaActivityMeta struct {
	ImageCount        int    `json:"image_count,omitempty"`
	Resolution        string `json:"resolution,omitempty"`
	AspectRatio       string `json:"aspect_ratio,omitempty"`
	HasReferenceImage bool   `json:"has_reference_image,omitempty"`
	Mode              string `json:"mode,omitempty"`
	DurationSec       int    `json:"duration_sec,omitempty"`
	BilledChars       int    `json:"billed_chars,omitempty"`
	VoiceName         string `json:"voice_name,omitempty"`
	CustomVoice       bool   `json:"custom_voice,omitempty"`
	Instrumental      *bool  `json:"instrumental,omitempty"`
	Style             string `json:"style,omitempty"`
	PersonalFallback  bool   `json:"personal_fallback,omitempty"`
}

// IsEmpty reports whether no metadata attribute is populated.
func (m *MediaActivityMeta) IsEmpty() bool {
	if m == nil {
		return true
	}
	return m.ImageCount == 0 &&
		m.Resolution == "" &&
		m.AspectRatio == "" &&
		!m.HasReferenceImage &&
		m.Mode == "" &&
		m.DurationSec == 0 &&
		m.BilledChars == 0 &&
		m.VoiceName == "" &&
		!m.CustomVoice &&
		m.Instrumental == nil &&
		m.Style == "" &&
		!m.PersonalFallback
}

// MediaActivityEntry is one observability row for a CLI or Studio media operation.
type MediaActivityEntry struct {
	DigitalHumanDispatch *MediaActivityDigitalHumanDispatch `json:"digital_human_dispatch,omitempty"`
	ID                   int64                              `json:"id"`
	CreatedAt            time.Time                          `json:"created_at"`
	UpdatedAt            time.Time                          `json:"updated_at"`
	FinishedAt           *time.Time                         `json:"finished_at,omitempty"`
	UserID               int64                              `json:"user_id"`
	UserEmail            string                             `json:"user_email,omitempty"`
	Username             string                             `json:"username,omitempty"`
	TeamID               *int64                             `json:"team_id,omitempty"`
	TeamName             string                             `json:"team_name,omitempty"`
	WalletScope          string                             `json:"wallet_scope,omitempty"`
	Source               int16                              `json:"source"`
	SourceLabel          string                             `json:"source_label"`
	Operation            int16                              `json:"operation"`
	OpLabel              string                             `json:"operation_label"`
	GrantID              string                             `json:"grant_id,omitempty"`
	DeviceName           string                             `json:"device_name,omitempty"`
	OperationID          string                             `json:"operation_id,omitempty"`
	ResourceID           string                             `json:"resource_id,omitempty"`
	Model                string                             `json:"model,omitempty"`
	Status               int16                              `json:"status"`
	StatusLabel          string                             `json:"status_label"`
	HTTPStatus           int16                              `json:"http_status"`
	ErrorCode            string                             `json:"error_code,omitempty"`
	ErrorDetail          string                             `json:"error_detail,omitempty"`
	UserErrorHint        string                             `json:"user_error_hint,omitempty"`
	HoldAmount           *float64                           `json:"hold_amount,omitempty"`
	ChargedAmount        *float64                           `json:"charged_amount,omitempty"`
	Currency             string                             `json:"currency,omitempty"`
	RefundState          int16                              `json:"refund_state"`
	RefundLabel          string                             `json:"refund_label"`
	DurationMs           int32                              `json:"duration_ms"`
	RepeatCount          int32                              `json:"repeat_count"`
	Meta                 *MediaActivityMeta                 `json:"meta,omitempty"`
}

// MediaActivityTerminalUpdate updates an earlier in_progress / pending_reconcile activity row.
type MediaActivityTerminalUpdate struct {
	OperationID   string
	ResourceID    string
	Operation     int16
	Source        int16
	UserID        int64
	CreatedHint   time.Time
	Status        int16
	HTTPStatus    int16
	ErrorCode     string
	ErrorDetail   string
	ChargedAmount *float64
	Currency      string
	RefundState   int16
	FinishedAt    time.Time
	DurationMs    int32
}

// MediaActivityHourlyDelta updates the compact hourly rollup table.
type MediaActivityHourlyDelta struct {
	BucketHour    time.Time
	Source        int16
	Operation     int16
	Status        int16
	ErrorCode     string
	RequestCount  int64
	RepeatSum     int64
	ChargedSum    float64
	DurationMsSum int64
}

// MediaActivityCursor encodes (created_at, id) for keyset pagination.
type MediaActivityCursor struct {
	CreatedAt time.Time
	ID        int64
}

func EncodeMediaActivityCursor(createdAt time.Time, id int64) string {
	raw := strconv.FormatInt(createdAt.UTC().UnixNano(), 10) + ":" + strconv.FormatInt(id, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func DecodeMediaActivityCursor(token string) (*MediaActivityCursor, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, fmt.Errorf("invalid cursor")
	}
	tsStr, idStr, ok := strings.Cut(string(b), ":")
	if !ok {
		return nil, fmt.Errorf("invalid cursor")
	}
	ns, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid cursor")
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		return nil, fmt.Errorf("invalid cursor")
	}
	return &MediaActivityCursor{CreatedAt: time.Unix(0, ns).UTC(), ID: id}, nil
}

// MediaActivityListFilter defines bounded keyset query filters.
type MediaActivityListFilter struct {
	StartTime    time.Time
	EndTime      time.Time
	UserID       *int64
	TeamID       *int64
	WalletScope  string
	Source       *int16
	Operation    *int16
	Status       *int16
	FailuresOnly bool
	ErrorCode    string
	GrantID      string
	ResourceID   string
	Cursor       *MediaActivityCursor
	Limit        int
	AdminView    bool
}

type MediaActivityListResult struct {
	Items      []MediaActivityEntry `json:"items"`
	NextCursor string               `json:"next_cursor,omitempty"`
	HasMore    bool                 `json:"has_more"`
}

type MediaActivityOpBreakdown struct {
	Operation  int16   `json:"operation"`
	Label      string  `json:"label"`
	Total      int64   `json:"total"`
	Succeeded  int64   `json:"succeeded"`
	Failed     int64   `json:"failed"`
	ChargedSum float64 `json:"charged_sum"`
}

type MediaActivityErrorBucket struct {
	ErrorCode string `json:"error_code"`
	Count     int64  `json:"count"`
}

type MediaActivityStats struct {
	TotalRequests   int64                      `json:"total_requests"`
	SucceededCount  int64                      `json:"succeeded_count"`
	FailedCount     int64                      `json:"failed_count"`
	InProgressCount int64                      `json:"in_progress_count"`
	ReviewCount     int64                      `json:"review_count"`
	SuccessRate     float64                    `json:"success_rate"`
	TotalCharged    float64                    `json:"total_charged"`
	AvgDurationMs   int64                      `json:"avg_duration_ms"`
	ByOperation     []MediaActivityOpBreakdown `json:"by_operation"`
	TopErrorCodes   []MediaActivityErrorBucket `json:"top_error_codes"`
	Degraded        bool                       `json:"degraded,omitempty"`
	FromRollup      bool                       `json:"from_rollup,omitempty"`
}

// MediaActivityRepository is the storage contract for activity logs.
type MediaActivityRepository interface {
	InsertBatch(ctx context.Context, entries []MediaActivityEntry) error
	UpdateTerminalBatch(ctx context.Context, updates []MediaActivityTerminalUpdate) ([]MediaActivityHourlyDelta, error)
	UpsertHourlyBatch(ctx context.Context, deltas []MediaActivityHourlyDelta) error
	List(ctx context.Context, filter MediaActivityListFilter) (*MediaActivityListResult, error)
	Stats(ctx context.Context, filter MediaActivityListFilter) (*MediaActivityStats, error)
	GetDetail(ctx context.Context, createdAt time.Time, id int64, userID *int64, adminView bool) (*MediaActivityEntry, error)
	ReconcileOpenBatch(ctx context.Context, olderThan time.Duration, limit int) (int, error)
	MaintainPartitions(ctx context.Context, now time.Time, keepDays int) error
}

func MediaActivitySourceName(s int16) string {
	switch s {
	case MediaActivitySourceCLI:
		return "cli"
	case MediaActivitySourceWebStudio:
		return "web_studio"
	case MediaActivitySourceCanvas:
		return "canvas"
	default:
		return "unknown"
	}
}

func ParseMediaActivitySource(s string) (int16, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "cli", "1":
		return MediaActivitySourceCLI, true
	case "web_studio", "web", "studio", "2":
		return MediaActivitySourceWebStudio, true
	case "canvas", "3":
		return MediaActivitySourceCanvas, true
	default:
		return 0, false
	}
}

func MediaActivityOpName(op int16) string {
	switch op {
	case MediaActivityOpImage:
		return "image"
	case MediaActivityOpVideo:
		return "video"
	case MediaActivityOpDigitalHuman:
		return "digital_human"
	case MediaActivityOpTTS:
		return "tts"
	case MediaActivityOpBGM:
		return "bgm"
	case MediaActivityOpVoiceEnroll:
		return "voice_enroll"
	case MediaActivityOpDirector:
		return "director"
	default:
		return "other"
	}
}

func ParseMediaActivityOp(s string) (int16, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "image", "image:create", "1":
		return MediaActivityOpImage, true
	case "video", "video:create", "2":
		return MediaActivityOpVideo, true
	case "digital_human", "dh", "7":
		return MediaActivityOpDigitalHuman, true
	case "tts", "audio:tts", "3":
		return MediaActivityOpTTS, true
	case "bgm", "bgm:generate", "4":
		return MediaActivityOpBGM, true
	case "voice_enroll", "voice:enroll", "voice", "5":
		return MediaActivityOpVoiceEnroll, true
	case "director", "director:run", "6":
		return MediaActivityOpDirector, true
	case "other", "99":
		return MediaActivityOpOther, true
	default:
		return 0, false
	}
}

func MediaActivityStatusName(st int16) string {
	switch st {
	case MediaActivityStatusInProgress:
		return "in_progress"
	case MediaActivityStatusSucceeded:
		return "succeeded"
	case MediaActivityStatusFailed:
		return "failed"
	case MediaActivityStatusPendingReconcile:
		return "pending_reconcile"
	case MediaActivityStatusReview:
		return "review"
	default:
		return "unknown"
	}
}

func ParseMediaActivityStatus(s string) (int16, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "in_progress", "processing", "queued", "running", "1":
		return MediaActivityStatusInProgress, true
	case "succeeded", "completed", "success", "2":
		return MediaActivityStatusSucceeded, true
	case "failed", "error", "3":
		return MediaActivityStatusFailed, true
	case "pending_reconcile", "4":
		return MediaActivityStatusPendingReconcile, true
	case "review", "uncertain", "5":
		return MediaActivityStatusReview, true
	default:
		return 0, false
	}
}

func MediaActivityRefundName(r int16) string {
	switch r {
	case MediaActivityRefundPartial:
		return "partial"
	case MediaActivityRefundFull:
		return "full"
	default:
		return "none"
	}
}

var (
	mediaActivityURLQueryRe = regexp.MustCompile(`(https?://[^\s?]+)\?[^\s"']+`)
	mediaActivitySecretRe   = regexp.MustCompile(`(?i)\b(Bearer\s+\S+|sk-[A-Za-z0-9_-]{8,}|(?:ttapi|ttai|s2cli)_[a-z]{2,4}_[A-Za-z0-9_-]{8,}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})`)
)

// SanitizeMediaActivityErrorDetail strips URL query strings (signed links) and
// bearer/key credentials, collapses whitespace, and caps output to 256 runes.
func SanitizeMediaActivityErrorDetail(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = mediaActivityURLQueryRe.ReplaceAllString(s, "$1?<redacted>")
	s = mediaActivitySecretRe.ReplaceAllString(s, "<redacted>")
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > 256 {
		return string(runes[:253]) + "..."
	}
	return s
}

// UserSafeMediaActivityError maps known error codes to safe, non-leaky messages for end users.
func UserSafeMediaActivityError(code string, httpStatus int16) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "":
		if httpStatus >= 400 {
			return "请求未能完成，请稍后重试或检查参数。"
		}
		return ""
	case "INSUFFICIENT_BALANCE":
		return "可用余额不足，请充值后重试。"
	case "TEAM_BALANCE_INSUFFICIENT":
		return "团队可用余额不足（可在团队设置中开启余额不足时自动回退个人余额）。"
	case "TEAM_BUDGET_EXCEEDED":
		return "已超出团队或成员预算上限。"
	case "TEAM_POLICY_DENIED":
		return "团队策略暂未开放此分组或模型权限。"
	case "CLI_SCOPE_REQUIRED":
		return "当前 CLI 授权缺少所需权限，请重新授权登录。"
	case "CLI_GROUP_NOT_DELEGABLE", "GROUP_NOT_ALLOWED":
		return "当前账号暂未开通对应通道分组权限。"
	case "IDEMPOTENCY_KEY_REQUIRED":
		return "缺少有效的 Idempotency-Key 请求头。"
	case "IDEMPOTENCY_CONFLICT":
		return "相同的 Idempotency-Key 与先前请求参数不一致。"
	case "INVALID_IMAGE_REQUEST", "INVALID_VIDEO_REQUEST", "INVALID_QUERY", "BAD_REQUEST":
		return "请求参数无效，请检查模型、分辨率或入参格式。"
	case "RATE_LIMIT_EXCEEDED", "TOO_MANY_REQUESTS":
		return "请求过于频繁，请稍后再试。"
	case "AUDIO_TTS_PENDING_RECONCILE", "VOICE_ENROLL_PENDING_RECONCILE":
		return "请求正在对账确认中，请勿重复提交。"
	case "UPSTREAM_FAILED", "JOB_FAILED":
		return "上游生成失败，如已冻结额度将自动退还。"
	default:
		if httpStatus == 402 {
			return "余额不足，请充值后重试。"
		}
		if httpStatus == 429 {
			return "请求过于频繁，请稍后再试。"
		}
		if httpStatus >= 500 {
			return "服务暂时不可用，请稍后重试。"
		}
		if digitalHumanPrivateCode.MatchString(code) {
			return "生成失败，请检查素材或稍后重试。"
		}
		return "请求失败（" + strings.ToUpper(strings.TrimSpace(code)) + "）。"
	}
}

func SanitizeErrorCode(code string, httpStatus int16) string {
	c := strings.TrimSpace(code)
	if c == "" && httpStatus >= 400 {
		c = "HTTP_" + strconv.Itoa(int(httpStatus))
	}
	if len(c) > 48 {
		c = c[:48]
	}
	return c
}

type mediaActivityEvent struct {
	entry  *MediaActivityEntry
	update *MediaActivityTerminalUpdate
}

type mediaActivityDedupeKey struct {
	UserID    int64
	Source    int16
	Operation int16
	ErrorCode string
}

type mediaActivityDedupeBucket struct {
	entry     MediaActivityEntry
	firstSeen time.Time
}

// MediaActivityRecorder is a dedicated, drop-on-full async batching writer for
// media_activity_logs. It never shares UsageRecordWorkerPool and never blocks
// the request path or enters billing transactions.
type MediaActivityRecorder struct {
	repo    MediaActivityRepository
	ch      chan mediaActivityEvent
	stopCh  chan struct{}
	doneCh  chan struct{}
	dropped atomic.Int64
	closed  atomic.Bool
	once    sync.Once
}

var (
	globalMediaActivityMu       sync.RWMutex
	globalMediaActivityRecorder *MediaActivityRecorder
)

// SetGlobalMediaActivityRecorder registers the process-wide activity recorder
// so media settlement hooks can emit best-effort events without changing DI signatures.
func SetGlobalMediaActivityRecorder(r *MediaActivityRecorder) {
	globalMediaActivityMu.Lock()
	globalMediaActivityRecorder = r
	globalMediaActivityMu.Unlock()
}

// GlobalMediaActivityRecorder returns the process-wide recorder (may be nil in unit tests).
func GlobalMediaActivityRecorder() *MediaActivityRecorder {
	globalMediaActivityMu.RLock()
	r := globalMediaActivityRecorder
	globalMediaActivityMu.RUnlock()
	return r
}

func NewMediaActivityRecorder(repo MediaActivityRepository) *MediaActivityRecorder {
	if repo == nil {
		return nil
	}
	r := &MediaActivityRecorder{
		repo:   repo,
		ch:     make(chan mediaActivityEvent, mediaActivityQueueCapacity),
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	SetGlobalMediaActivityRecorder(r)
	go r.run()
	return r
}

// DroppedCount returns the total number of dropped observability events due to backpressure.
func (r *MediaActivityRecorder) DroppedCount() int64 {
	if r == nil {
		return 0
	}
	return r.dropped.Load()
}

func sanitizeUTF8Runes(s string, maxRunes int) string {
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return s
}

// Record queues a new media/CLI activity entry. Never blocks; drops on full queue or shutdown.
func (r *MediaActivityRecorder) Record(entry MediaActivityEntry) {
	if r == nil || r.closed.Load() || entry.UserID <= 0 {
		return
	}
	now := time.Now().UTC()
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = now
	}
	if entry.UpdatedAt.IsZero() {
		entry.UpdatedAt = entry.CreatedAt
	}
	if entry.RepeatCount <= 0 {
		entry.RepeatCount = 1
	}
	entry.ErrorCode = sanitizeUTF8Runes(SanitizeErrorCode(entry.ErrorCode, entry.HTTPStatus), 48)
	entry.ErrorDetail = sanitizeUTF8Runes(SanitizeMediaActivityErrorDetail(entry.ErrorDetail), 256)
	entry.Model = sanitizeUTF8Runes(entry.Model, 64)
	entry.ResourceID = sanitizeUTF8Runes(entry.ResourceID, 128)
	entry.OperationID = sanitizeUTF8Runes(entry.OperationID, 64)
	entry.GrantID = sanitizeUTF8Runes(entry.GrantID, 43)
	entry.Currency = sanitizeUTF8Runes(entry.Currency, 8)

	entry.NormalizeVideoOperation()
	eCopy := entry
	select {
	case r.ch <- mediaActivityEvent{entry: &eCopy}:
	default:
		r.dropped.Add(1)
	}
}

// RecordTerminal queues a terminal-state update for an earlier asynchronous operation.
func (r *MediaActivityRecorder) RecordTerminal(update MediaActivityTerminalUpdate) {
	if r == nil || r.closed.Load() {
		return
	}
	update.OperationID = sanitizeUTF8Runes(update.OperationID, 64)
	update.ResourceID = sanitizeUTF8Runes(update.ResourceID, 128)
	if update.OperationID == "" && update.ResourceID == "" {
		return
	}
	if update.FinishedAt.IsZero() {
		update.FinishedAt = time.Now().UTC()
	}
	update.ErrorCode = sanitizeUTF8Runes(SanitizeErrorCode(update.ErrorCode, update.HTTPStatus), 48)
	update.ErrorDetail = sanitizeUTF8Runes(SanitizeMediaActivityErrorDetail(update.ErrorDetail), 256)
	update.Currency = sanitizeUTF8Runes(update.Currency, 8)
	uCopy := update
	select {
	case r.ch <- mediaActivityEvent{update: &uCopy}:
	default:
		r.dropped.Add(1)
	}
}

// Stop flushes pending events (bounded by ctx) and shuts down background loops.
func (r *MediaActivityRecorder) Stop(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.once.Do(func() {
		r.closed.Store(true)
		close(r.stopCh)
	})
	select {
	case <-r.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *MediaActivityRecorder) run() {
	defer close(r.doneCh)

	flushTicker := time.NewTicker(mediaActivityFlushInterval)
	defer flushTicker.Stop()

	reconcileTicker := time.NewTicker(mediaActivityReconcilePeriod)
	defer reconcileTicker.Stop()

	partitionTicker := time.NewTicker(mediaActivityPartitionPeriod)
	defer partitionTicker.Stop()

	// Ensure partitions are healthy right after startup (best-effort, non-blocking).
	r.maintainPartitionsBestEffort()

	inserts := make([]MediaActivityEntry, 0, mediaActivityBatchMaxRows)
	updates := make([]MediaActivityTerminalUpdate, 0, mediaActivityBatchMaxRows)
	dedupe := make(map[mediaActivityDedupeKey]*mediaActivityDedupeBucket)

	flushDedupe := func(now time.Time, force bool) {
		for k, bucket := range dedupe {
			if force || now.Sub(bucket.firstSeen) >= mediaActivityDedupeWindow {
				inserts = append(inserts, bucket.entry)
				delete(dedupe, k)
			}
		}
	}

	flush := func(force bool) {
		flushDedupe(time.Now().UTC(), force)
		if len(inserts) == 0 && len(updates) == 0 {
			return
		}
		r.writeBatch(inserts, updates)
		inserts = inserts[:0]
		updates = updates[:0]
	}

	consumeEvent := func(ev mediaActivityEvent) {
		if ev.entry != nil {
			e := *ev.entry
			// Aggregate noisy pre-claim / immediate client failures within 60s window
			// so abusive 4xx loops cannot amplify write IOPS.
			if e.Status == MediaActivityStatusFailed && e.OperationID == "" && e.ResourceID == "" && e.ErrorCode != "" {
				key := mediaActivityDedupeKey{
					UserID:    e.UserID,
					Source:    e.Source,
					Operation: e.Operation,
					ErrorCode: e.ErrorCode,
				}
				if b, exists := dedupe[key]; exists && e.CreatedAt.Sub(b.firstSeen) < mediaActivityDedupeWindow {
					b.entry.RepeatCount += e.RepeatCount
					b.entry.UpdatedAt = e.CreatedAt
					if e.ErrorDetail != "" {
						b.entry.ErrorDetail = e.ErrorDetail
					}
					return
				} else if exists {
					inserts = append(inserts, b.entry)
					delete(dedupe, key)
				}
				dedupe[key] = &mediaActivityDedupeBucket{entry: e, firstSeen: e.CreatedAt}
				if len(dedupe) >= mediaActivityBatchMaxRows {
					flush(true)
				}
				return
			}
			inserts = append(inserts, e)
		}
		if ev.update != nil {
			updates = append(updates, *ev.update)
		}
		if len(inserts)+len(updates) >= mediaActivityBatchMaxRows {
			flush(false)
		}
	}

	for {
		select {
		case ev := <-r.ch:
			consumeEvent(ev)
		case <-flushTicker.C:
			flush(false)
		case <-reconcileTicker.C:
			r.reconcileOpenBestEffort()
		case <-partitionTicker.C:
			r.maintainPartitionsBestEffort()
		case <-r.stopCh:
			// Drain bounded queued items on graceful shutdown, then force-flush dedupe buckets.
			for {
				select {
				case ev := <-r.ch:
					consumeEvent(ev)
				default:
					flush(true)
					return
				}
			}
		}
	}
}

func (r *MediaActivityRecorder) writeBatch(inserts []MediaActivityEntry, updates []MediaActivityTerminalUpdate) {
	ctx, cancel := context.WithTimeout(context.Background(), mediaActivityWriteTimeout)
	defer cancel()

	if len(inserts) > 0 {
		if err := r.repo.InsertBatch(ctx, inserts); err != nil {
			slog.Warn("media_activity_insert_batch_failed", "rows", len(inserts), "error", err)
		}
	}
	var matchedTermDeltas []MediaActivityHourlyDelta
	if len(updates) > 0 {
		var err error
		matchedTermDeltas, err = r.repo.UpdateTerminalBatch(ctx, updates)
		if err != nil {
			slog.Warn("media_activity_update_terminal_failed", "rows", len(updates), "error", err)
		}
	}

	deltas := buildHourlyDeltas(inserts, matchedTermDeltas)
	if len(deltas) > 0 {
		if err := r.repo.UpsertHourlyBatch(ctx, deltas); err != nil {
			slog.Warn("media_activity_hourly_upsert_failed", "rows", len(deltas), "error", err)
		}
	}
}

func buildHourlyDeltas(inserts []MediaActivityEntry, matchedTermDeltas []MediaActivityHourlyDelta) []MediaActivityHourlyDelta {
	type key struct {
		hour   int64
		source int16
		op     int16
		status int16
		code   string
	}
	agg := make(map[key]*MediaActivityHourlyDelta)
	add := func(ts time.Time, source, op, status int16, code string, reqCnt, repeatCnt int64, charged float64, durMs int64) {
		bucket := ts.UTC().Truncate(time.Hour)
		k := key{hour: bucket.Unix(), source: source, op: op, status: status, code: code}
		d, ok := agg[k]
		if !ok {
			d = &MediaActivityHourlyDelta{
				BucketHour: bucket,
				Source:     source,
				Operation:  op,
				Status:     status,
				ErrorCode:  code,
			}
			agg[k] = d
		}
		d.RequestCount += reqCnt
		d.RepeatSum += repeatCnt
		d.ChargedSum += charged
		d.DurationMsSum += durMs
	}

	for _, e := range inserts {
		// Only roll up terminal events at insert time; in_progress and pending_reconcile rows
		// roll up once when they reach a terminal state via UpdateTerminalBatch or ReconcileOpenBatch.
		if e.Status == MediaActivityStatusInProgress || e.Status == MediaActivityStatusPendingReconcile {
			continue
		}
		var charged float64
		if e.ChargedAmount != nil {
			charged = *e.ChargedAmount
		}
		add(e.CreatedAt, e.Source, e.Operation, e.Status, e.ErrorCode, 1, int64(e.RepeatCount), charged, int64(e.DurationMs))
	}
	for _, d := range matchedTermDeltas {
		if d.Status == MediaActivityStatusInProgress || d.Status == MediaActivityStatusPendingReconcile {
			continue
		}
		add(d.BucketHour, d.Source, d.Operation, d.Status, d.ErrorCode, d.RequestCount, d.RepeatSum, d.ChargedSum, d.DurationMsSum)
	}
	if len(agg) == 0 {
		return nil
	}
	out := make([]MediaActivityHourlyDelta, 0, len(agg))
	for _, d := range agg {
		out = append(out, *d)
	}
	return out
}

func (r *MediaActivityRecorder) reconcileOpenBestEffort() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := r.repo.ReconcileOpenBatch(ctx, 2*time.Minute, 100); err != nil {
		slog.Warn("media_activity_reconcile_failed", "error", err)
	}
}

func (r *MediaActivityRecorder) maintainPartitionsBestEffort() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.repo.MaintainPartitions(ctx, time.Now().UTC(), mediaActivityRetentionDays); err != nil {
		slog.Warn("media_activity_partition_maintain_failed", "error", err)
	}
}

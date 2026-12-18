package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
)

// ConcurrencyCache 定义并发控制的缓存接口
// 使用有序集合存储槽位，按时间戳清理过期条目
type ConcurrencyCache interface {
	// 账号槽位管理
	// 键格式: concurrency:account:{accountID}（有序集合，成员为 requestID）
	AcquireAccountSlot(ctx context.Context, accountID int64, maxConcurrency int, requestID string) (bool, error)
	ReleaseAccountSlot(ctx context.Context, accountID int64, requestID string) error
	GetAccountConcurrency(ctx context.Context, accountID int64) (int, error)
	GetAccountConcurrencyBatch(ctx context.Context, accountIDs []int64) (map[int64]int, error)

	// 账号等待队列（账号级）
	IncrementAccountWaitCount(ctx context.Context, accountID int64, maxWait int) (bool, error)
	DecrementAccountWaitCount(ctx context.Context, accountID int64) error
	GetAccountWaitingCount(ctx context.Context, accountID int64) (int, error)

	// 用户槽位管理
	// 键格式: concurrency:user:{userID}（有序集合，成员为 requestID）
	AcquireUserSlot(ctx context.Context, userID int64, maxConcurrency int, requestID string) (bool, error)
	ReleaseUserSlot(ctx context.Context, userID int64, requestID string) error
	GetUserConcurrency(ctx context.Context, userID int64) (int, error)

	// 等待队列计数（每次入队都会刷新 TTL，避免长时间排队时计数提前过期）
	IncrementWaitCount(ctx context.Context, userID int64, maxWait int) (bool, error)
	DecrementWaitCount(ctx context.Context, userID int64) error

	// 批量负载查询（只读）
	GetAccountsLoadBatch(ctx context.Context, accounts []AccountWithConcurrency) (map[int64]*AccountLoadInfo, error)
	GetUsersLoadBatch(ctx context.Context, users []UserWithConcurrency) (map[int64]*UserLoadInfo, error)

	// 清理过期槽位（后台任务）
	CleanupExpiredAccountSlots(ctx context.Context, accountID int64) error
	CleanupExpiredAccountSlotKeys(ctx context.Context) error

	// 启动时清理旧进程遗留槽位与等待计数
	CleanupStaleProcessSlots(ctx context.Context, activeRequestPrefix string) error
}

type APIKeyConcurrencyCache interface {
	TrackAPIKeySlot(ctx context.Context, apiKeyID int64, requestID string) error
	ReleaseAPIKeySlot(ctx context.Context, apiKeyID int64, requestID string) error
	GetAPIKeyConcurrencyBatch(ctx context.Context, apiKeyIDs []int64) (map[int64]int, error)
}

// ErrUserConcurrencyAuthorizationFenceNotReady means the Redis-side strict
// ceiling has been lost (for example after a Redis restart). New admissions
// must wait for a durable DB-to-Redis reconciliation; existing slots and live
// leases are deliberately allowed to finish.
var ErrUserConcurrencyAuthorizationFenceNotReady = errors.New("user concurrency authorization fence is not ready")

// ErrUserConcurrencyAuthorizationFenceMutationInFlight means a durable
// concurrency write has not yet published its committed authorization
// projection. New admissions must retry; existing slots continue normally.
var ErrUserConcurrencyAuthorizationFenceMutationInFlight = errors.New("user concurrency authorization fence mutation is in flight")

// UserConcurrencyAuthorizationFenceProjection is the durable value mirrored
// into Redis for one user. Revision is monotonic in PostgreSQL and advances on
// every relevant user-concurrency event and benefit-source lifecycle change.
// Ceiling zero deliberately means the stored cap is unlimited / has no extra
// refund ceiling; it is still projected so a newer clear cannot be overwritten
// by a stale positive value.
type UserConcurrencyAuthorizationFenceProjection struct {
	Ceiling  int
	Revision int64
}

// UserConcurrencyAuthorizationFenceCache is intentionally optional so legacy
// concurrency cache implementations remain valid. The concrete Redis cache
// enforces a temporary ceiling inside the same Lua operation that counts
// ordinary and Live slots. Projection writes are compare-and-set by revision.
type UserConcurrencyAuthorizationFenceCache interface {
	EnableUserConcurrencyAuthorizationFence()
	SetUserConcurrencyAuthorizationCeiling(ctx context.Context, userID int64, projection UserConcurrencyAuthorizationFenceProjection) (applied bool, err error)
	UserConcurrencyAuthorizationFenceReady(ctx context.Context) (bool, error)
	BeginUserConcurrencyAuthorizationFenceReconcile(ctx context.Context) (token string, err error)
	FinishUserConcurrencyAuthorizationFenceReconcile(ctx context.Context, token string) (ready bool, err error)
}

// UserConcurrencyAuthorizationFenceMutationMarker identifies one durable
// writer's fail-closed Redis marker. ExpectedRevision is the next durable
// baseline revision while the writer still holds users.id FOR UPDATE. It lets
// full reconciliation distinguish a committed stale marker from a live or
// rolled-back writer without deleting a newer owner.
type UserConcurrencyAuthorizationFenceMutationMarker struct {
	Token            string
	ExpectedRevision int64
}

// UserConcurrencyAuthorizationFenceMutationCache provides a short-lived,
// per-user fail-closed marker around a durable concurrency mutation. Every
// removal is ownership-aware: a completion may remove only its own token, and
// full reconciliation may remove only a marker captured before its snapshot
// whose expected revision is present in the revisioned projection.
type UserConcurrencyAuthorizationFenceMutationCache interface {
	BeginUserConcurrencyAuthorizationFenceMutation(ctx context.Context, userID int64, token string, expectedRevision int64) error
	FinishUserConcurrencyAuthorizationFenceMutation(ctx context.Context, userID int64, token string) (finished bool, err error)
	CaptureUserConcurrencyAuthorizationFenceMutation(ctx context.Context, userID int64) (UserConcurrencyAuthorizationFenceMutationMarker, bool, error)
	CaptureUserConcurrencyAuthorizationFenceMutations(ctx context.Context) (map[int64]UserConcurrencyAuthorizationFenceMutationMarker, error)
	ClearUserConcurrencyAuthorizationFenceMutationIfUnchanged(ctx context.Context, userID int64, marker UserConcurrencyAuthorizationFenceMutationMarker, observedRevision int64) (cleared bool, err error)
}

// OpenAIWSIngressLeaseCache owns the short-lived distributed lease used to
// bound live client WebSocket sessions. It is deliberately independent of the
// request-slot namespace: idle ingress connections do not occupy turn slots.
type OpenAIWSIngressLeaseCache interface {
	AcquireOpenAIWSIngressLease(ctx context.Context, apiKeyID int64, maxConnections int, leaseID string) (bool, error)
	RefreshOpenAIWSIngressLease(ctx context.Context, apiKeyID int64, leaseID string) (bool, error)
	ReleaseOpenAIWSIngressLease(ctx context.Context, apiKeyID int64, leaseID string) error
}

const (
	openAIWSIngressLeaseTTL             = 60 * time.Second
	openAIWSIngressLeaseRefreshInterval = 20 * time.Second
	openAIWSIngressLeaseOperationTO     = 2 * time.Second
)

var ErrOpenAIWSIngressLeaseLost = errors.New("openai websocket ingress lease lost")

// OpenAIWSIngressLease keeps a Redis-backed ingress lease alive and cancels
// its context if Redis cannot confirm ownership for a full lease lifetime.
// Call Release on every handler exit to reclaim capacity immediately.
type OpenAIWSIngressLease struct {
	ctx      context.Context
	cancel   context.CancelCauseFunc
	cache    OpenAIWSIngressLeaseCache
	apiKeyID int64
	leaseID  string

	stopOnce    sync.Once
	stopCh      chan struct{}
	refreshDone chan struct{}
}

func (l *OpenAIWSIngressLease) Context() context.Context {
	if l == nil || l.ctx == nil {
		return context.Background()
	}
	return l.ctx
}

func (l *OpenAIWSIngressLease) Release() {
	if l == nil {
		return
	}
	l.stopOnce.Do(func() {
		if l.stopCh != nil {
			close(l.stopCh)
		}
		if l.cancel != nil {
			l.cancel(nil)
		}
		if l.refreshDone != nil {
			<-l.refreshDone
		}
		if l.cache == nil || l.apiKeyID <= 0 || l.leaseID == "" {
			return
		}
		releaseCtx, releaseCancel := context.WithTimeout(context.Background(), openAIWSIngressLeaseOperationTO)
		defer releaseCancel()
		if err := l.cache.ReleaseOpenAIWSIngressLease(releaseCtx, l.apiKeyID, l.leaseID); err != nil {
			logger.L().Warn("openai_ws_ingress_lease_release_failed",
				zap.Int64("api_key_id", l.apiKeyID),
				zap.Error(err),
			)
		}
	})
}

func (l *OpenAIWSIngressLease) refreshLoop() {
	defer func() {
		if l != nil && l.refreshDone != nil {
			close(l.refreshDone)
		}
	}()
	if l == nil || l.cache == nil {
		return
	}
	ticker := time.NewTicker(openAIWSIngressLeaseRefreshInterval)
	defer ticker.Stop()
	lastConfirmedAt := time.Now()
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-l.stopCh:
			return
		case <-ticker.C:
			var lost bool
			lastConfirmedAt, lost = l.refresh(lastConfirmedAt)
			if lost {
				l.cancel(ErrOpenAIWSIngressLeaseLost)
				return
			}
		}
	}
}

// refresh confirms the lease is still owned. A missing member is an immediate
// lease loss; transient Redis errors are tolerated only for one full lease TTL.
func (l *OpenAIWSIngressLease) refresh(lastConfirmedAt time.Time) (time.Time, bool) {
	refreshCtx, refreshCancel := context.WithTimeout(context.Background(), openAIWSIngressLeaseOperationTO)
	owned, err := l.cache.RefreshOpenAIWSIngressLease(refreshCtx, l.apiKeyID, l.leaseID)
	refreshCancel()
	if err == nil && owned {
		return time.Now(), false
	}
	if err == nil {
		err = ErrOpenAIWSIngressLeaseLost
	}
	elapsed := time.Since(lastConfirmedAt)
	logger.L().Warn("openai_ws_ingress_lease_refresh_failed",
		zap.Int64("api_key_id", l.apiKeyID),
		zap.Duration("unconfirmed_for", elapsed),
		zap.Error(err),
	)
	if errors.Is(err, ErrOpenAIWSIngressLeaseLost) || elapsed >= openAIWSIngressLeaseTTL {
		logger.L().Error("openai_ws_ingress_lease_lost",
			zap.Int64("api_key_id", l.apiKeyID),
			zap.Duration("unconfirmed_for", elapsed),
			zap.Error(err),
		)
		return lastConfirmedAt, true
	}
	return lastConfirmedAt, false
}

var (
	requestIDPrefix  = initRequestIDPrefix()
	requestIDCounter atomic.Uint64
)

func initRequestIDPrefix() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err == nil {
		return "r" + strconv.FormatUint(binary.BigEndian.Uint64(b), 36)
	}
	fallback := uint64(time.Now().UnixNano()) ^ (uint64(os.Getpid()) << 16)
	return "r" + strconv.FormatUint(fallback, 36)
}

func RequestIDPrefix() string {
	return requestIDPrefix
}

func generateRequestID() string {
	seq := requestIDCounter.Add(1)
	return requestIDPrefix + "-" + strconv.FormatUint(seq, 36)
}

// ClusterSlotTTLVerifier is an optional ConcurrencyCache capability enforcing
// that every process sharing a Redis concurrency namespace uses the same slot TTL (C-1).
type ClusterSlotTTLVerifier interface {
	VerifyClusterSlotTTL(ctx context.Context) error
}

// WorkerTickObserver receives detailed per-cycle outcomes (success, error,
// skipped_standby, skipped_peer_lock, skipped_unconfigured_lock, lock_error) (M-3).
type WorkerTickObserver func(outcome string, err error)

// VerifyClusterSlotTTL checks the shared Redis slot TTL contract when supported by the cache.
func (s *ConcurrencyService) VerifyClusterSlotTTL(ctx context.Context) error {
	if s == nil || s.cache == nil {
		return nil
	}
	verifier, ok := s.cache.(ClusterSlotTTLVerifier)
	if !ok {
		return nil
	}
	return verifier.VerifyClusterSlotTTL(ctx)
}

func (s *ConcurrencyService) CleanupStaleProcessSlots(ctx context.Context) error {
	if s == nil || s.cache == nil {
		return nil
	}
	return s.cache.CleanupStaleProcessSlots(ctx, RequestIDPrefix())
}

const (
	// 默认等待队列额外槽位
	defaultExtraWaitSlots = 20

	defaultAccountLoadBatchCacheTTL = 200 * time.Millisecond
	accountLoadBatchFetchTimeout    = 3 * time.Second
	maxAccountLoadBatchCacheEntries = 256
	apiKeyConcurrencyFetchTimeout   = 3 * time.Second
	apiKeySlotTrackTimeout          = 2 * time.Second
)

// ConcurrencyService 管理账号和用户的并发限制。
type ConcurrencyService struct {
	cache ConcurrencyCache

	userAuthorizationFenceEnabled atomic.Bool
	standbyFenceObserver          bool // immutable after Wire construction; global rebuild is primary-owned
	userAuthorizationFenceMu      sync.RWMutex
	userAuthorizationFenceState   func(context.Context) (map[int64]UserConcurrencyAuthorizationFenceProjection, error)
	userAuthorizationFenceUser    func(context.Context, int64) (UserConcurrencyAuthorizationFenceProjection, bool, error)
	userAuthorizationFenceGroup   singleflight.Group

	accountLoadCacheTTL atomic.Int64
	accountLoadCacheMu  sync.RWMutex
	accountLoadCache    map[string]cachedAccountLoadBatch
	accountLoadGroup    singleflight.Group

	slotCleanupLock    *singletonJobLock
	slotCleanupMu      sync.Mutex
	slotCleanupStarted bool
	slotCleanupStopped bool
	slotCleanupCtx     context.Context
	slotCleanupCancel  context.CancelFunc
	slotCleanupWG      sync.WaitGroup
	slotCleanupOnTick  WorkerTickObserver
}

type cachedAccountLoadBatch struct {
	loadMap   map[int64]*AccountLoadInfo
	expiresAt time.Time
}

// NewConcurrencyService 创建并发控制服务。
func NewConcurrencyService(cache ConcurrencyCache) *ConcurrencyService {
	svc := &ConcurrencyService{
		cache:            cache,
		accountLoadCache: make(map[string]cachedAccountLoadBatch),
	}
	svc.SetAccountLoadBatchCacheTTL(defaultAccountLoadBatchCacheTTL)
	return svc
}

// ConfigureUserConcurrencyAuthorizationFence activates the strict Lua branch
// in this process and supplies the durable projection used after Redis loses
// its ready marker. A revisioned per-user resolver lets fresh API-key auth
// snapshots restore a later legitimate SET/DELTA/purchase cap without trusting
// an older Redis writer.
func (s *ConcurrencyService) ConfigureUserConcurrencyAuthorizationFence(
	snapshot func(context.Context) (map[int64]UserConcurrencyAuthorizationFenceProjection, error),
	lookup func(context.Context, int64) (UserConcurrencyAuthorizationFenceProjection, bool, error),
) error {
	if s == nil || snapshot == nil || lookup == nil {
		return errors.New("user concurrency authorization fence is unavailable")
	}
	cache, ok := s.cache.(UserConcurrencyAuthorizationFenceCache)
	if !ok {
		return errors.New("user concurrency authorization fence cache is unsupported")
	}
	s.userAuthorizationFenceMu.Lock()
	s.userAuthorizationFenceState = snapshot
	s.userAuthorizationFenceUser = lookup
	s.userAuthorizationFenceMu.Unlock()
	cache.EnableUserConcurrencyAuthorizationFence()
	s.userAuthorizationFenceEnabled.Store(true)
	return s.reconcileUserConcurrencyAuthorizationFence(context.Background())
}

// EnsureUserConcurrencyAuthorizationCeiling publishes one committed durable
// projection before the refund provider call. A lower revision is ignored by
// Redis CAS, while a later legitimate concurrency event can raise or clear the
// ceiling with its strictly greater revision.
func (s *ConcurrencyService) EnsureUserConcurrencyAuthorizationCeiling(
	ctx context.Context,
	userID int64,
	projection UserConcurrencyAuthorizationFenceProjection,
) error {
	if s == nil || userID <= 0 || !s.userAuthorizationFenceEnabled.Load() {
		return errors.New("user concurrency authorization fence is unavailable")
	}
	if projection.Ceiling < 0 || projection.Revision < 0 {
		return errors.New("user concurrency authorization fence projection is invalid")
	}
	cache, ok := s.cache.(UserConcurrencyAuthorizationFenceCache)
	if !ok {
		return errors.New("user concurrency authorization fence cache is unsupported")
	}
	if _, err := cache.SetUserConcurrencyAuthorizationCeiling(ctx, userID, projection); err != nil {
		return err
	}
	ready, err := cache.UserConcurrencyAuthorizationFenceReady(ctx)
	if err != nil {
		return err
	}
	if ready {
		return nil
	}
	return s.reconcileUserConcurrencyAuthorizationFence(ctx)
}

// SynchronizeUserConcurrencyAuthorizationFence refreshes one user after a
// durable FOR SHARE lookup. It captures any marker before that lookup and only
// removes the exact captured token after the lookup has returned and its
// projection is in Redis. A newer writer that installs a replacement marker in
// the gap therefore remains fail-closed.
func (s *ConcurrencyService) SynchronizeUserConcurrencyAuthorizationFence(ctx context.Context, userID int64) error {
	return s.synchronizeUserConcurrencyAuthorizationFence(ctx, userID, true)
}

// synchronizeUserConcurrencyAuthorizationFence can leave marker ownership to
// a transaction completion callback. That callback must only finish its own
// token; ordinary admission and fresh auth snapshots use captureAndFinish so a
// crashed writer can be recovered after the durable user-row lookup.
func (s *ConcurrencyService) synchronizeUserConcurrencyAuthorizationFence(
	ctx context.Context,
	userID int64,
	captureAndFinish bool,
) error {
	if s == nil || userID <= 0 || !s.userAuthorizationFenceEnabled.Load() {
		return nil
	}
	s.userAuthorizationFenceMu.RLock()
	lookup := s.userAuthorizationFenceUser
	s.userAuthorizationFenceMu.RUnlock()
	if lookup == nil {
		return errors.New("user concurrency authorization fence lookup is unavailable")
	}

	var (
		marker      UserConcurrencyAuthorizationFenceMutationMarker
		hasMarker   bool
		markerCache UserConcurrencyAuthorizationFenceMutationCache
	)
	if captureAndFinish {
		var ok bool
		markerCache, ok = s.cache.(UserConcurrencyAuthorizationFenceMutationCache)
		if ok {
			var err error
			marker, hasMarker, err = markerCache.CaptureUserConcurrencyAuthorizationFenceMutation(ctx, userID)
			if err != nil {
				return err
			}
		}
	}

	// Production lookup takes users.id FOR SHARE. A marker-owning writer starts
	// after FOR UPDATE and holds that row through commit/rollback, so once this
	// call returns a captured marker can only be removed if its exact token is
	// still present. A writer that begins after this query replaces the token.
	projection, tracked, err := lookup(ctx, userID)
	if err != nil {
		return err
	}
	if tracked {
		if err := s.EnsureUserConcurrencyAuthorizationCeiling(ctx, userID, projection); err != nil {
			return err
		}
	}
	if !captureAndFinish || !hasMarker || markerCache == nil {
		return nil
	}
	_, err = markerCache.FinishUserConcurrencyAuthorizationFenceMutation(ctx, userID, marker.Token)
	return err
}

func sameUserConcurrencyAuthorizationFenceProjectionMap(
	left, right map[int64]UserConcurrencyAuthorizationFenceProjection,
) bool {
	if len(left) != len(right) {
		return false
	}
	for userID, value := range left {
		other, ok := right[userID]
		if !ok || other != value {
			return false
		}
	}
	return true
}

func sortedUserConcurrencyAuthorizationFenceProjectionIDs(values map[int64]UserConcurrencyAuthorizationFenceProjection) []int64 {
	ids := make([]int64, 0, len(values))
	for userID := range values {
		if userID > 0 {
			ids = append(ids, userID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (s *ConcurrencyService) reconcileUserConcurrencyAuthorizationFence(ctx context.Context) error {
	if s == nil || !s.userAuthorizationFenceEnabled.Load() {
		return errors.New("user concurrency authorization fence is unavailable")
	}
	cache, ok := s.cache.(UserConcurrencyAuthorizationFenceCache)
	if !ok {
		return errors.New("user concurrency authorization fence cache is unsupported")
	}
	s.userAuthorizationFenceMu.RLock()
	snapshot := s.userAuthorizationFenceState
	s.userAuthorizationFenceMu.RUnlock()
	if snapshot == nil {
		return errors.New("user concurrency authorization fence snapshot is unavailable")
	}
	if s.standbyFenceObserver {
		_, err, _ := s.userAuthorizationFenceGroup.Do("observe-primary", func() (any, error) {
			return nil, observeStandbyAuthorizationFence(ctx, cache, snapshot)
		})
		return err
	}
	_, err, _ := s.userAuthorizationFenceGroup.Do("reconcile", func() (any, error) {
		// A short bounded retry is enough to close the only unsafe window: a
		// Redis restart after a newer direct write but before an old full
		// snapshot finishes. The ready marker is never set unless both the
		// Redis reconciliation token and durable revision vector survive.
		for attempt := 0; attempt < 4; attempt++ {
			token, err := cache.BeginUserConcurrencyAuthorizationFenceReconcile(context.WithoutCancel(ctx))
			if err != nil {
				return nil, err
			}

			// Capture marker ownership before the durable snapshot. A writer that
			// starts later replaces the token, so this reconcile can never clear
			// that newer writer. Its expected revision additionally proves that
			// the captured mutation committed before a full-snapshot cleanup.
			var capturedMarkers map[int64]UserConcurrencyAuthorizationFenceMutationMarker
			mutationCache, hasMutationCache := s.cache.(UserConcurrencyAuthorizationFenceMutationCache)
			if hasMutationCache {
				capturedMarkers, err = mutationCache.CaptureUserConcurrencyAuthorizationFenceMutations(context.WithoutCancel(ctx))
				if err != nil {
					return nil, err
				}
			}

			before, err := snapshot(context.WithoutCancel(ctx))
			if err != nil {
				return nil, err
			}
			for _, userID := range sortedUserConcurrencyAuthorizationFenceProjectionIDs(before) {
				projection := before[userID]
				if projection.Ceiling < 0 || projection.Revision < 0 {
					return nil, errors.New("user concurrency authorization fence snapshot is invalid")
				}
				if _, err := cache.SetUserConcurrencyAuthorizationCeiling(context.WithoutCancel(ctx), userID, projection); err != nil {
					return nil, err
				}
			}
			after, err := snapshot(context.WithoutCancel(ctx))
			if err != nil {
				return nil, err
			}
			if !sameUserConcurrencyAuthorizationFenceProjectionMap(before, after) {
				continue
			}
			if hasMutationCache {
				for userID, marker := range capturedMarkers {
					projection, tracked := before[userID]
					if !tracked || marker.ExpectedRevision > projection.Revision {
						// An uncommitted/rolled-back or source-less marker remains
						// fail-closed until a per-user FOR SHARE recovery observes it.
						continue
					}
					if _, err := mutationCache.ClearUserConcurrencyAuthorizationFenceMutationIfUnchanged(
						context.WithoutCancel(ctx), userID, marker, projection.Revision,
					); err != nil {
						return nil, err
					}
				}
			}
			ready, err := cache.FinishUserConcurrencyAuthorizationFenceReconcile(context.WithoutCancel(ctx), token)
			if err != nil {
				return nil, err
			}
			if ready {
				return nil, nil
			}
		}
		return nil, errors.New("user concurrency authorization fence changed while reconciling")
	})
	return err
}

func (s *ConcurrencyService) acquireUserSlotWithAuthorizationFence(ctx context.Context, userID int64, maxConcurrency int, requestID string) (bool, error) {
	acquired, err := s.cache.AcquireUserSlot(ctx, userID, maxConcurrency, requestID)
	if errors.Is(err, ErrUserConcurrencyAuthorizationFenceMutationInFlight) {
		// The per-user lookup blocks behind the mutation's FOR UPDATE lock, then
		// publishes its committed (or rolled-back) durable projection before a
		// retry. This also recovers a marker left by a crashed request process.
		if syncErr := s.SynchronizeUserConcurrencyAuthorizationFence(ctx, userID); syncErr != nil {
			return false, syncErr
		}
		return s.cache.AcquireUserSlot(ctx, userID, maxConcurrency, requestID)
	}
	if !errors.Is(err, ErrUserConcurrencyAuthorizationFenceNotReady) {
		return acquired, err
	}
	if err := s.reconcileUserConcurrencyAuthorizationFence(ctx); err != nil {
		return false, err
	}
	return s.cache.AcquireUserSlot(ctx, userID, maxConcurrency, requestID)
}

// AcquireOpenAIWSIngressLease atomically reserves one live ingress connection
// for an API key. A non-positive limit explicitly disables this protection.
func (s *ConcurrencyService) AcquireOpenAIWSIngressLease(ctx context.Context, apiKeyID int64, maxConnections int) (*OpenAIWSIngressLease, bool, error) {
	if maxConnections <= 0 {
		return nil, true, nil
	}
	if s == nil || s.cache == nil || apiKeyID <= 0 {
		return nil, false, errors.New("openai websocket ingress lease cache is unavailable")
	}
	cache, ok := s.cache.(OpenAIWSIngressLeaseCache)
	if !ok {
		return nil, false, errors.New("openai websocket ingress lease cache is unsupported")
	}
	leaseID := generateRequestID()
	baseCtx := context.Background()
	if ctx != nil {
		baseCtx = context.WithoutCancel(ctx)
	}
	acquireCtx, acquireCancel := context.WithTimeout(baseCtx, openAIWSIngressLeaseOperationTO)
	acquired, err := cache.AcquireOpenAIWSIngressLease(acquireCtx, apiKeyID, maxConnections, leaseID)
	acquireCancel()
	if err != nil || !acquired {
		return nil, acquired, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	leaseCtx, leaseCancel := context.WithCancelCause(ctx)
	lease := &OpenAIWSIngressLease{
		ctx:         leaseCtx,
		cancel:      leaseCancel,
		cache:       cache,
		apiKeyID:    apiKeyID,
		leaseID:     leaseID,
		stopCh:      make(chan struct{}),
		refreshDone: make(chan struct{}),
	}
	go lease.refreshLoop()
	return lease, true, nil
}

// SetAccountLoadBatchCacheTTL 设置账号负载批量读取的极短 TTL 缓存；非正数表示禁用缓存。
func (s *ConcurrencyService) SetAccountLoadBatchCacheTTL(ttl time.Duration) {
	if s == nil {
		return
	}
	s.accountLoadCacheTTL.Store(int64(ttl))
	if ttl <= 0 {
		s.accountLoadCacheMu.Lock()
		s.accountLoadCache = make(map[string]cachedAccountLoadBatch)
		s.accountLoadCacheMu.Unlock()
	}
}

// AcquireResult represents the result of acquiring a concurrency slot
type AcquireResult struct {
	Acquired    bool
	ReleaseFunc func() // Must be called when done (typically via defer)
}

type AccountWithConcurrency struct {
	ID             int64
	MaxConcurrency int
}

type UserWithConcurrency struct {
	ID             int64
	MaxConcurrency int
}

type AccountLoadInfo struct {
	AccountID          int64
	CurrentConcurrency int
	WaitingCount       int
	LoadRate           int // 0-100+ (percent)
}

type UserLoadInfo struct {
	UserID             int64
	CurrentConcurrency int
	WaitingCount       int
	LoadRate           int // 0-100+ (percent)
}

// AcquireAccountSlot attempts to acquire a concurrency slot for an account.
// If the account is at max concurrency, it waits until a slot is available or timeout.
// Returns a release function that MUST be called when the request completes.
func (s *ConcurrencyService) AcquireAccountSlot(ctx context.Context, accountID int64, maxConcurrency int) (*AcquireResult, error) {
	// If maxConcurrency is 0 or negative, no limit
	if maxConcurrency <= 0 {
		return &AcquireResult{
			Acquired:    true,
			ReleaseFunc: func() {}, // no-op
		}, nil
	}

	// Generate unique request ID for this slot
	requestID := generateRequestID()

	acquired, err := s.cache.AcquireAccountSlot(ctx, accountID, maxConcurrency, requestID)
	if err != nil {
		return nil, err
	}

	if acquired {
		return &AcquireResult{
			Acquired: true,
			ReleaseFunc: func() {
				bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := s.cache.ReleaseAccountSlot(bgCtx, accountID, requestID); err != nil {
					logger.LegacyPrintf("service.concurrency", "Warning: failed to release account slot for %d (req=%s): %v", accountID, requestID, err)
				}
			},
		}, nil
	}

	return &AcquireResult{
		Acquired:    false,
		ReleaseFunc: nil,
	}, nil
}

// AcquireUserSlot attempts to acquire a concurrency slot for a user.
// If the user is at max concurrency, it waits until a slot is available or timeout.
// Returns a release function that MUST be called when the request completes.
func (s *ConcurrencyService) AcquireUserSlot(ctx context.Context, userID int64, maxConcurrency int) (*AcquireResult, error) {
	// A zero stored cap is unlimited. Once P19 strict authorization is wired,
	// it still enters Lua so a positive refund ceiling can constrain a stale
	// high auth snapshot without turning zero into a rejection.
	if maxConcurrency <= 0 && !s.userAuthorizationFenceEnabled.Load() {
		return &AcquireResult{
			Acquired:    true,
			ReleaseFunc: func() {}, // no-op
		}, nil
	}
	if s == nil || s.cache == nil {
		return nil, errors.New("user concurrency cache is unavailable")
	}

	// Generate unique request ID for this slot
	requestID := generateRequestID()

	acquired, err := s.acquireUserSlotWithAuthorizationFence(ctx, userID, maxConcurrency, requestID)
	if err != nil {
		return nil, err
	}

	if acquired {
		return &AcquireResult{
			Acquired: true,
			ReleaseFunc: func() {
				bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := s.cache.ReleaseUserSlot(bgCtx, userID, requestID); err != nil {
					logger.LegacyPrintf("service.concurrency", "Warning: failed to release user slot for %d (req=%s): %v", userID, requestID, err)
				}
			},
		}, nil
	}

	return &AcquireResult{
		Acquired:    false,
		ReleaseFunc: nil,
	}, nil
}

// TrackAPIKeySlot records one active request slot for an API key without
// applying key-level concurrency limits. It is fail-open: Redis errors are
// logged and return a no-op release function.
func (s *ConcurrencyService) TrackAPIKeySlot(ctx context.Context, apiKeyID int64) func() {
	baseCtx := context.Background()
	if ctx != nil {
		baseCtx = context.WithoutCancel(ctx)
	}
	return s.TrackAPIKeySlotForAdmission(baseCtx, apiKeyID)
}

// TrackAPIKeySlotForAdmission performs the same accounting without allowing
// tracking to outlive pre-send admission. The returned release is still detached.
func (s *ConcurrencyService) TrackAPIKeySlotForAdmission(ctx context.Context, apiKeyID int64) func() {
	if s == nil || s.cache == nil || apiKeyID <= 0 {
		return func() {}
	}
	cache, ok := s.cache.(APIKeyConcurrencyCache)
	if !ok {
		return func() {}
	}

	requestID := generateRequestID()
	trackCtx, cancel := context.WithTimeout(ctx, apiKeySlotTrackTimeout)
	err := cache.TrackAPIKeySlot(trackCtx, apiKeyID, requestID)
	cancel()
	if err != nil {
		logger.LegacyPrintf("service.concurrency", "Warning: failed to track api key slot for %d (req=%s): %v", apiKeyID, requestID, err)
		return func() {}
	}

	return func() {
		bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := cache.ReleaseAPIKeySlot(bgCtx, apiKeyID, requestID); err != nil {
			logger.LegacyPrintf("service.concurrency", "Warning: failed to release api key slot for %d (req=%s): %v", apiKeyID, requestID, err)
		}
	}
}

// GetAPIKeyConcurrencyBatch gets real-time active request counts for API keys.
// Stats are best-effort: missing Redis support or Redis errors return zeroes.
func (s *ConcurrencyService) GetAPIKeyConcurrencyBatch(ctx context.Context, apiKeyIDs []int64) (map[int64]int, error) {
	result := zeroAPIKeyConcurrencyMap(apiKeyIDs)
	if len(apiKeyIDs) == 0 {
		return result, nil
	}
	if s == nil || s.cache == nil {
		return result, nil
	}
	cache, ok := s.cache.(APIKeyConcurrencyCache)
	if !ok {
		return result, nil
	}

	redisCtx, cancel := context.WithTimeout(context.Background(), apiKeyConcurrencyFetchTimeout)
	defer cancel()

	counts, err := cache.GetAPIKeyConcurrencyBatch(redisCtx, apiKeyIDs)
	if err != nil {
		logger.LegacyPrintf("service.concurrency", "Warning: get api key concurrency batch failed: %v", err)
		return result, nil
	}
	for _, apiKeyID := range apiKeyIDs {
		result[apiKeyID] = counts[apiKeyID]
	}
	return result, nil
}

func zeroAPIKeyConcurrencyMap(apiKeyIDs []int64) map[int64]int {
	result := make(map[int64]int, len(apiKeyIDs))
	for _, apiKeyID := range apiKeyIDs {
		result[apiKeyID] = 0
	}
	return result
}

// ============================================
// Wait Queue Count Methods
// ============================================

// IncrementWaitCount attempts to increment the wait queue counter for a user.
// Returns true if successful, false if the wait queue is full.
// maxWait should be user.Concurrency + defaultExtraWaitSlots
func (s *ConcurrencyService) IncrementWaitCount(ctx context.Context, userID int64, maxWait int) (bool, error) {
	if s.cache == nil {
		// Redis not available, allow request
		return true, nil
	}

	result, err := s.cache.IncrementWaitCount(ctx, userID, maxWait)
	if err != nil {
		// On error, allow the request to proceed (fail open)
		logger.LegacyPrintf("service.concurrency", "Warning: increment wait count failed for user %d: %v", userID, err)
		return true, nil
	}
	return result, nil
}

// DecrementWaitCount decrements the wait queue counter for a user.
// Should be called when a request completes or exits the wait queue.
func (s *ConcurrencyService) DecrementWaitCount(ctx context.Context, userID int64) {
	if s.cache == nil {
		return
	}

	// Use background context to ensure decrement even if original context is cancelled
	bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.cache.DecrementWaitCount(bgCtx, userID); err != nil {
		logger.LegacyPrintf("service.concurrency", "Warning: decrement wait count failed for user %d: %v", userID, err)
	}
}

// IncrementAccountWaitCount increments the wait queue counter for an account.
func (s *ConcurrencyService) IncrementAccountWaitCount(ctx context.Context, accountID int64, maxWait int) (bool, error) {
	if s.cache == nil {
		return true, nil
	}

	result, err := s.cache.IncrementAccountWaitCount(ctx, accountID, maxWait)
	if err != nil {
		logger.LegacyPrintf("service.concurrency", "Warning: increment wait count failed for account %d: %v", accountID, err)
		return true, nil
	}
	return result, nil
}

// DecrementAccountWaitCount decrements the wait queue counter for an account.
func (s *ConcurrencyService) DecrementAccountWaitCount(ctx context.Context, accountID int64) {
	if s.cache == nil {
		return
	}

	bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.cache.DecrementAccountWaitCount(bgCtx, accountID); err != nil {
		logger.LegacyPrintf("service.concurrency", "Warning: decrement wait count failed for account %d: %v", accountID, err)
	}
}

// GetAccountWaitingCount gets current wait queue count for an account.
func (s *ConcurrencyService) GetAccountWaitingCount(ctx context.Context, accountID int64) (int, error) {
	if s.cache == nil {
		return 0, nil
	}
	return s.cache.GetAccountWaitingCount(ctx, accountID)
}

// CalculateMaxWait calculates the maximum wait queue size for a user
// maxWait = userConcurrency + defaultExtraWaitSlots
func CalculateMaxWait(userConcurrency int) int {
	if userConcurrency <= 0 {
		userConcurrency = 1
	}
	return userConcurrency + defaultExtraWaitSlots
}

// GetAccountsLoadBatch 批量获取账号负载信息。
func (s *ConcurrencyService) GetAccountsLoadBatch(ctx context.Context, accounts []AccountWithConcurrency) (map[int64]*AccountLoadInfo, error) {
	return s.getAccountsLoadBatch(ctx, accounts, true)
}

// GetAccountsLoadBatchFresh 绕过极短 TTL 缓存，用于抢槽失败后的实时刷新兜底。
func (s *ConcurrencyService) GetAccountsLoadBatchFresh(ctx context.Context, accounts []AccountWithConcurrency) (map[int64]*AccountLoadInfo, error) {
	return s.getAccountsLoadBatch(ctx, accounts, false)
}

func (s *ConcurrencyService) getAccountsLoadBatch(ctx context.Context, accounts []AccountWithConcurrency, allowCache bool) (map[int64]*AccountLoadInfo, error) {
	if len(accounts) == 0 {
		return map[int64]*AccountLoadInfo{}, nil
	}
	if s.cache == nil {
		return map[int64]*AccountLoadInfo{}, nil
	}

	ttl := time.Duration(s.accountLoadCacheTTL.Load())
	if !allowCache || ttl <= 0 {
		return s.fetchAccountsLoadBatch(ctx, accounts)
	}

	key := accountLoadBatchCacheKey(accounts)
	if cached, ok := s.getCachedAccountLoadBatch(key, time.Now()); ok {
		return cached, nil
	}

	value, err, _ := s.accountLoadGroup.Do(key, func() (any, error) {
		now := time.Now()
		if cached, ok := s.getCachedAccountLoadBatch(key, now); ok {
			return cached, nil
		}
		loadMap, fetchErr := s.fetchAccountsLoadBatch(ctx, accounts)
		if fetchErr != nil {
			return nil, fetchErr
		}
		cached := cloneAccountLoadMap(loadMap)
		s.storeCachedAccountLoadBatch(key, cached, now.Add(ttl))
		return cached, nil
	})
	if err != nil {
		return nil, err
	}
	loadMap, _ := value.(map[int64]*AccountLoadInfo)
	if loadMap == nil {
		return map[int64]*AccountLoadInfo{}, nil
	}
	return loadMap, nil
}

func (s *ConcurrencyService) fetchAccountsLoadBatch(ctx context.Context, accounts []AccountWithConcurrency) (map[int64]*AccountLoadInfo, error) {
	if s.cache == nil {
		return map[int64]*AccountLoadInfo{}, nil
	}
	baseCtx := context.Background()
	if ctx != nil {
		baseCtx = context.WithoutCancel(ctx)
	}
	redisCtx, cancel := context.WithTimeout(baseCtx, accountLoadBatchFetchTimeout)
	defer cancel()
	return s.cache.GetAccountsLoadBatch(redisCtx, accounts)
}

func (s *ConcurrencyService) getCachedAccountLoadBatch(key string, now time.Time) (map[int64]*AccountLoadInfo, bool) {
	s.accountLoadCacheMu.RLock()
	cached, ok := s.accountLoadCache[key]
	s.accountLoadCacheMu.RUnlock()
	if !ok {
		return nil, false
	}
	if !now.Before(cached.expiresAt) {
		s.accountLoadCacheMu.Lock()
		if current, exists := s.accountLoadCache[key]; exists && !now.Before(current.expiresAt) {
			delete(s.accountLoadCache, key)
		}
		s.accountLoadCacheMu.Unlock()
		return nil, false
	}
	return cached.loadMap, true
}

func (s *ConcurrencyService) storeCachedAccountLoadBatch(key string, loadMap map[int64]*AccountLoadInfo, expiresAt time.Time) {
	s.accountLoadCacheMu.Lock()
	if s.accountLoadCache == nil {
		s.accountLoadCache = make(map[string]cachedAccountLoadBatch)
	}
	if len(s.accountLoadCache) >= maxAccountLoadBatchCacheEntries {
		now := time.Now()
		for cacheKey, cached := range s.accountLoadCache {
			if !now.Before(cached.expiresAt) {
				delete(s.accountLoadCache, cacheKey)
			}
		}
		for len(s.accountLoadCache) >= maxAccountLoadBatchCacheEntries {
			for cacheKey := range s.accountLoadCache {
				delete(s.accountLoadCache, cacheKey)
				break
			}
		}
	}
	s.accountLoadCache[key] = cachedAccountLoadBatch{
		loadMap:   loadMap,
		expiresAt: expiresAt,
	}
	s.accountLoadCacheMu.Unlock()
}

func accountLoadBatchCacheKey(accounts []AccountWithConcurrency) string {
	hash := sha256.New()
	var buf [16]byte
	for _, account := range accounts {
		binary.LittleEndian.PutUint64(buf[:8], uint64(account.ID))
		binary.LittleEndian.PutUint64(buf[8:], uint64(int64(account.MaxConcurrency)))
		_, _ = hash.Write(buf[:])
	}
	sum := hash.Sum(nil)
	return strconv.Itoa(len(accounts)) + ":" + hex.EncodeToString(sum)
}

func cloneAccountLoadMap(loadMap map[int64]*AccountLoadInfo) map[int64]*AccountLoadInfo {
	if len(loadMap) == 0 {
		return map[int64]*AccountLoadInfo{}
	}
	clone := make(map[int64]*AccountLoadInfo, len(loadMap))
	for accountID, loadInfo := range loadMap {
		if loadInfo == nil {
			clone[accountID] = nil
			continue
		}
		copied := *loadInfo
		clone[accountID] = &copied
	}
	return clone
}

// TeamMemberConcurrencyKey identifies a member's in-flight team concurrency counter.
type TeamMemberConcurrencyKey struct {
	TeamID int64
	UserID int64
}

type teamMemberConcurrencyBatchReader interface {
	GetTeamMemberConcurrencyBatch(ctx context.Context, members []TeamMemberConcurrencyKey) (map[int64]int, error)
}

// GetUsersLoadBatch returns load info for multiple users.
func (s *ConcurrencyService) GetUsersLoadBatch(ctx context.Context, users []UserWithConcurrency) (map[int64]*UserLoadInfo, error) {
	if s.cache == nil {
		return map[int64]*UserLoadInfo{}, nil
	}
	return s.cache.GetUsersLoadBatch(ctx, users)
}

// GetTeamMemberConcurrencyBatch returns live team-channel in-flight concurrency counts keyed by user ID.
func (s *ConcurrencyService) GetTeamMemberConcurrencyBatch(ctx context.Context, members []TeamMemberConcurrencyKey) (map[int64]int, error) {
	if s == nil || s.cache == nil || len(members) == 0 {
		return map[int64]int{}, nil
	}
	reader, ok := s.cache.(teamMemberConcurrencyBatchReader)
	if !ok {
		return map[int64]int{}, nil
	}
	return reader.GetTeamMemberConcurrencyBatch(ctx, members)
}

// CleanupExpiredAccountSlots removes expired slots for one account (background task).
func (s *ConcurrencyService) CleanupExpiredAccountSlots(ctx context.Context, accountID int64) error {
	if s.cache == nil {
		return nil
	}
	return s.cache.CleanupExpiredAccountSlots(ctx, accountID)
}

// SetSlotCleanupLeaderLock configures strict cross-instance mutual exclusion for the
// shared Redis slot index cleanup worker (fails closed when no lock backend is wired).
func (s *ConcurrencyService) SetSlotCleanupLeaderLock(cache LeaderLockCache, db *sql.DB, ttl time.Duration) {
	if s == nil {
		return
	}
	if ttl < 30*time.Second {
		ttl = 30 * time.Second
	}
	s.slotCleanupLock = newStrictSingletonJobLock(cache, db, "concurrency-slot-cleanup", ttl)
}

// SetSlotCleanupObserver registers an optional tick observer for worker status reporting.
func (s *ConcurrencyService) SetSlotCleanupObserver(fn WorkerTickObserver) {
	if s == nil {
		return
	}
	s.slotCleanupOnTick = fn
}

// StartSlotCleanupWorker starts a gated, leader-coordinated background cleanup worker
// for expired account and user slot index candidates with context-propagated shutdown (H-3/M-2).
func (s *ConcurrencyService) StartSlotCleanupWorker(_ AccountRepository, interval time.Duration) {
	if s == nil || s.cache == nil || interval <= 0 {
		return
	}

	s.slotCleanupMu.Lock()
	if s.slotCleanupStarted || s.slotCleanupStopped {
		s.slotCleanupMu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(context.Background())
	s.slotCleanupCtx = runCtx
	s.slotCleanupCancel = cancel
	s.slotCleanupStarted = true
	s.slotCleanupWG.Add(1)
	s.slotCleanupMu.Unlock()

	go func() {
		defer s.slotCleanupWG.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		if runCtx.Err() != nil {
			return
		}
		s.runSlotCleanupOnce(runCtx)
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				s.runSlotCleanupOnce(runCtx)
			}
		}
	}()
}

func (s *ConcurrencyService) runSlotCleanupOnce(parent context.Context) {
	if parent == nil {
		parent = context.Background()
	}
	if parent.Err() != nil {
		return
	}
	baseCtx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()

	leaseCtx, release, outcome, lockErr := s.slotCleanupLock.tryWithOutcome(baseCtx)
	if outcome != lockOutcomeAcquired {
		if s.slotCleanupOnTick != nil {
			s.slotCleanupOnTick(string(outcome), lockErr)
		}
		return
	}
	defer release()

	err := s.cache.CleanupExpiredAccountSlotKeys(leaseCtx)
	if s.slotCleanupOnTick != nil {
		if err != nil {
			s.slotCleanupOnTick("error", err)
		} else {
			s.slotCleanupOnTick("success", nil)
		}
	}
	if err != nil {
		logger.LegacyPrintf("service.concurrency", "Warning: cleanup expired account slots failed: %v", err)
	}
}

// StopSlotCleanupWorker cancels in-flight cleanup I/O and waits for the worker to exit.
func (s *ConcurrencyService) StopSlotCleanupWorker() {
	if s == nil {
		return
	}
	s.slotCleanupMu.Lock()
	s.slotCleanupStopped = true
	cancel := s.slotCleanupCancel
	s.slotCleanupMu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.slotCleanupWG.Wait()
}

// GetAccountConcurrencyBatch gets current concurrency counts for multiple accounts.
// Uses a detached context with timeout to prevent HTTP request cancellation from
// causing the entire batch to fail (which would show all concurrency as 0).
func (s *ConcurrencyService) GetAccountConcurrencyBatch(ctx context.Context, accountIDs []int64) (map[int64]int, error) {
	if len(accountIDs) == 0 {
		return map[int64]int{}, nil
	}
	if s.cache == nil {
		result := make(map[int64]int, len(accountIDs))
		for _, accountID := range accountIDs {
			result[accountID] = 0
		}
		return result, nil
	}

	// Use a detached context so that a cancelled HTTP request doesn't cause
	// the Redis pipeline to fail and return all-zero concurrency counts.
	redisCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	return s.cache.GetAccountConcurrencyBatch(redisCtx, accountIDs)
}

// AcquireLiveLeaseWithAuthorizationFence uses the same strict projection and
// mutation-recovery path as ordinary HTTP and WebSocket user slots. Existing
// Live leases are refreshed by the Lua script before the fence check, so P19
// constrains only new admissions.
func (s *ConcurrencyService) AcquireLiveLeaseWithAuthorizationFence(
	ctx context.Context,
	accountID int64,
	accountMax int,
	userID int64,
	userMax int,
	apiKeyID int64,
	leaseID string,
	replacingRegularSlots bool,
) (bool, error) {
	if s == nil || s.cache == nil {
		return false, errors.New("live concurrency cache is unavailable")
	}
	cache, ok := s.cache.(LiveConcurrencyCache)
	if !ok {
		return false, errors.New("live concurrency cache is unsupported")
	}
	acquired, err := cache.AcquireLiveLease(ctx, accountID, accountMax, userID, userMax, apiKeyID, leaseID, replacingRegularSlots)
	if errors.Is(err, ErrUserConcurrencyAuthorizationFenceMutationInFlight) {
		if syncErr := s.SynchronizeUserConcurrencyAuthorizationFence(ctx, userID); syncErr != nil {
			return false, syncErr
		}
		return cache.AcquireLiveLease(ctx, accountID, accountMax, userID, userMax, apiKeyID, leaseID, replacingRegularSlots)
	}
	if !errors.Is(err, ErrUserConcurrencyAuthorizationFenceNotReady) {
		return acquired, err
	}
	if err := s.reconcileUserConcurrencyAuthorizationFence(ctx); err != nil {
		return false, err
	}
	return cache.AcquireLiveLease(ctx, accountID, accountMax, userID, userMax, apiKeyID, leaseID, replacingRegularSlots)
}

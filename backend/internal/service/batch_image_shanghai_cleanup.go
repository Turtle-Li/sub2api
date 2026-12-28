package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
)

const (
	shanghaiStaged        = "staged"
	shanghaiCancelPending = "cancel_pending"
	shanghaiAckPending    = "ack_pending"
)

// Signed URLs never enter the durable intent. The timestamp pair identifies
// the stage generation and, for background work, the current short lease.
type ShanghaiSlotCleanup struct {
	SlotID, BatchID, CustomID, ObjectKey, State string
	ExpectedSHA256, Reason                      string
	ExpectedBytes                               int64
	Attempts                                    int
	UpdatedAt, LeaseUntil                       time.Time
}

type shanghaiCleanupStore interface {
	PutShanghaiSlotCleanup(context.Context, *ShanghaiSlotCleanup) error
	ClaimShanghaiSlotCleanup(context.Context) (*ShanghaiSlotCleanup, error)
	ShanghaiSlotCleanupCurrent(context.Context, ShanghaiSlotCleanup) (bool, error)
	FinishShanghaiSlotCleanup(context.Context, ShanghaiSlotCleanup, string, time.Duration) error
}

func (d batchImageUpscaleDelivery) trackShanghaiSlot(ctx context.Context, slot *batchImageShanghaiSlot, batchID, customID, key string, cp *BatchImageResultCheckpoint, alreadyInCOS bool) error {
	store, ok := d.checkpoints.(shanghaiCleanupStore)
	if !ok {
		return errors.New("shanghai cleanup ledger unavailable")
	}
	sum := sha256.Sum256(cp.Data)
	task := ShanghaiSlotCleanup{SlotID: slot.id, BatchID: batchID, CustomID: customID, ObjectKey: key,
		State: shanghaiStaged, Reason: shanghaidelivery.CancelBatchAborted, ExpectedSHA256: hex.EncodeToString(sum[:]), ExpectedBytes: int64(len(cp.Data))}
	if alreadyInCOS {
		task.State = shanghaiCancelPending
		task.Reason = shanghaidelivery.CancelFallbackVerified
	}
	if err := store.PutShanghaiSlotCleanup(ctx, &task); err != nil {
		return errors.New("shanghai cleanup intent write failed")
	}
	slot.cleanup = &task
	return nil
}

func (s *batchImageShanghaiSlot) cancelStaged(ctx context.Context, t *ShanghaiSlotCleanup, signer batchImageShanghaiSigner) error {
	req := shanghaidelivery.CancelSlot{Reason: t.Reason, ExpectedSHA256: t.ExpectedSHA256, ExpectedBytes: t.ExpectedBytes}
	if signer != nil {
		if head, err := signer.PresignHead(ctx, t.ObjectKey, batchImageShanghaiSigningTTL); err == nil {
			req.HeadURL = head
		}
	}
	send := func() error { return s.send(ctx, http.MethodPost, "/cancel", req, nil) }
	err := send()
	if !errors.Is(err, shanghaiHTTPStatus(http.StatusPreconditionFailed)) {
		return err
	}
	// One fresh CAS read per claim. Another concurrent change defers to backoff.
	state, err := s.status(ctx)
	if err != nil {
		return err
	}
	if state.Image != nil {
		req.ExpectedSHA256, req.ExpectedBytes = state.Image.SHA256, state.Image.Bytes
		t.ExpectedSHA256, t.ExpectedBytes = req.ExpectedSHA256, req.ExpectedBytes
	}
	return send()
}

func (s *batchImageShanghaiSlot) finishCleanup(ctx context.Context, store shanghaiCleanupStore, signer batchImageShanghaiSigner, t ShanghaiSlotCleanup) {
	op, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var err error
	if t.State == shanghaiAckPending {
		err = s.request(op, http.MethodDelete, "", nil, "", nil)
	} else {
		if t.State == shanghaiStaged {
			t.State = shanghaiCancelPending
			t.Reason = shanghaidelivery.CancelStale
		}
		err = s.cancelStaged(op, &t, signer)
		if errors.Is(err, shanghaiHTTPStatus(http.StatusNotFound)) || errors.Is(err, shanghaiHTTPStatus(http.StatusMethodNotAllowed)) {
			slog.WarnContext(ctx, "batch_image.shanghai_cancel_upgrade_required", "slot_id", t.SlotID, "batch_id", t.BatchID)
		}
	}
	failure := ""
	var delay time.Duration
	if err != nil {
		failure = "shanghai_cleanup_unconfirmed"
		var status shanghaiHTTPStatus
		if errors.As(err, &status) {
			failure = status.Error()
		}
		delay = min(10*time.Second<<min(max(t.Attempts, 0), 9), time.Hour)
	}
	persistShanghaiCleanup(ctx, store, t, failure, delay)
}

func persistShanghaiCleanup(ctx context.Context, store shanghaiCleanupStore, t ShanghaiSlotCleanup, failure string, delay time.Duration) {
	save, done := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer done()
	if err := store.FinishShanghaiSlotCleanup(save, t, failure, delay); err != nil {
		slog.WarnContext(ctx, "batch_image.shanghai_cleanup_persist_failed", "slot_id", t.SlotID, "batch_id", t.BatchID)
	}
}

func (d batchImageUpscaleDelivery) cleanDirectSlot(ctx context.Context, slot *batchImageShanghaiSlot, reason string) {
	if slot == nil || slot.cleanup == nil {
		return
	}
	t := *slot.cleanup
	if reason == "" {
		t.State = shanghaiAckPending
	} else {
		t.State = shanghaiCancelPending
		t.Reason = reason
	}
	store, ok := d.checkpoints.(shanghaiCleanupStore)
	if !ok {
		return
	}
	signer, _ := d.store.(batchImageShanghaiSigner)
	slot.finishCleanup(context.WithoutCancel(ctx), store, signer, t)
}

func (r *BatchImageWorkerRuntime) reconcileShanghaiSlotCleanup(ctx context.Context) {
	if r.cfg == nil || r.cfg.EffectiveProcessMode() == config.ProcessModeWorker || r.shanghaiCleanup == nil || r.worker == nil || r.worker.queue == nil ||
		shanghaidelivery.ValidateControlURL(r.cfg.BatchImage.ShanghaiDeliveryURL) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	for range 16 {
		if ctx.Err() != nil || !runtimegate.SharedWorkAllowed() {
			return
		}
		t, err := r.shanghaiCleanup.ClaimShanghaiSlotCleanup(ctx)
		if err != nil {
			slog.WarnContext(ctx, "batch_image.shanghai_cleanup_claim_failed")
			return
		}
		if t == nil {
			return
		}
		r.cleanClaimedShanghaiSlot(ctx, *t)
	}
}

func (r *BatchImageWorkerRuntime) cleanClaimedShanghaiSlot(ctx context.Context, t ShanghaiSlotCleanup) {
	// Never race indexing, including a retry that starts after the SQL claim.
	lock, ok, err := r.worker.queue.TryAcquireJobLock(ctx, t.BatchID, 30*time.Second)
	if err != nil || !ok || lock == nil {
		// Move a contended batch behind other due work without changing its
		// intent. Finish checks both generation and lease before releasing it.
		failure := "shanghai_batch_lock_busy"
		if err != nil {
			failure = "shanghai_batch_lock_failed"
			slog.WarnContext(ctx, "batch_image.shanghai_cleanup_lock_failed", "slot_id", t.SlotID, "batch_id", t.BatchID)
		}
		persistShanghaiCleanup(ctx, r.shanghaiCleanup, t, failure, time.Minute)
		return
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = lock.Release(release)
	}()
	current, err := r.shanghaiCleanup.ShanghaiSlotCleanupCurrent(ctx, t)
	if err != nil || !current || !runtimegate.SharedWorkAllowed() {
		return
	}
	slot, err := batchImageShanghaiSlotForKey(r.cfg, t.ObjectKey)
	if err != nil || slot.id != t.SlotID {
		slog.WarnContext(ctx, "batch_image.shanghai_cleanup_invalid_slot", "slot_id", t.SlotID, "batch_id", t.BatchID, "attempts", t.Attempts)
		persistShanghaiCleanup(ctx, r.shanghaiCleanup, t, "shanghai_slot_invalid", time.Minute)
		return
	}
	slot.finishCleanup(ctx, r.shanghaiCleanup, r.shanghaiSigner, t)
}

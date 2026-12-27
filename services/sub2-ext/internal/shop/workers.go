package shop

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/dblock"
	"github.com/Turtle-Li/sub2-ext/internal/shoperrors"
)

const syncOverlap = 5 * time.Second
const (
	syncLock int64 = 0x7375623273687001 + iota
	notificationLock
	actionLock
)

func (s *ShopService) Notify(id int64) {
	if s.paused {
		return
	}
	select {
	case s.wake <- id:
	default:
	}
}

// Only permanent identity conflicts are safe to skip. Use a terminal
// outbox entry so a crash before the cursor update is idempotent and no
// worker will try to interpret a financial review as a delivery request.
func (s *ShopService) quarantineMirror(ctx context.Context, o coreclient.ShopOrder, cause error) error {
	var conflict *shoperrors.Error
	if !errors.As(cause, &conflict) || conflict.Status != 409 ||
		(conflict.Code != "IDEMPOTENCY_KEY_CONFLICT" && conflict.Code != "SHOP_DAYPASS_CARD_UNAVAILABLE") {
		return cause
	}
	key := fmt.Sprintf("%d:%d", o.ID, o.UpdatedAt.UnixMicro())
	_, err := s.db.Exec(ctx, `INSERT INTO ext_outbox_jobs(kind,operation_key,user_id,payload,status,last_error_code)
 VALUES('shop_mirror_review',$1,$2,jsonb_build_object('order_id',$3::bigint,'order_updated_at',$4::timestamptz),'dead_letter',$5)
 ON CONFLICT(kind,operation_key) DO NOTHING`, key, o.UserID, o.ID, o.UpdatedAt, conflict.Code)
	return err
}

func (s *ShopService) SyncPayments(ctx context.Context) error {
	var watermark *time.Time
	var durableID int64
	if err := s.db.QueryRow(ctx, `SELECT last_updated_at,last_order_id FROM ext_shop_sync_state WHERE singleton`).Scan(&watermark, &durableID); err != nil {
		return err
	}
	var cursor *time.Time
	if watermark != nil {
		overlap := watermark.Add(-syncOverlap)
		cursor = &overlap
	}
	var cursorID int64
	for {
		observed := time.Now()
		page, err := s.core.ShopSync(ctx, cursor, cursorID)
		if err != nil {
			return err
		}
		for _, o := range page.Orders {
			if cursor != nil && (o.UpdatedAt.Before(*cursor) || o.UpdatedAt.Equal(*cursor) && o.ID <= cursorID) {
				return errors.New("Core shop sync order is not after cursor")
			}
			if err = s.project(ctx, o, observed, false); err != nil {
				if err = s.quarantineMirror(ctx, o, err); err != nil {
					return fmt.Errorf("project Shop order %d: %w", o.ID, err)
				}
			}
			stamp := o.UpdatedAt
			cursor, cursorID = &stamp, o.ID
		}
		if len(page.Orders) > 0 && (page.NextUpdatedAfter == nil || !page.NextUpdatedAfter.Equal(*cursor) || page.NextAfterID != cursorID) {
			return errors.New("Core shop sync response does not match ordered page")
		}
		if len(page.Orders) > 0 && (watermark == nil || cursor.After(*watermark) || cursor.Equal(*watermark) && cursorID > durableID) {
			watermark, durableID = cursor, cursorID
		}
		if _, err = s.db.Exec(ctx, `UPDATE ext_shop_sync_state SET last_updated_at=$1,last_order_id=$2,frontend_url=$3 WHERE singleton`, watermark, durableID, page.FrontendURL); err != nil {
			return err
		}
		if !page.HasMore {
			return nil
		}
		cursor, cursorID = page.NextUpdatedAfter, page.NextAfterID
	}
}
func (s *ShopService) runLocked(ctx context.Context, id int64, kind string, fn func(context.Context) error) {
	if ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	lease, ok, err := dblock.AdvisoryLock(ctx, s.locks, id, 10*time.Second)
	if err == nil && !ok {
		return
	}
	if err == nil {
		defer lease.Release()
		err = fn(lease.Work)
	}
	if s.meters != nil {
		s.meters.ShopWorker(kind, err == nil)
	}
	if err != nil && !errors.Is(err, context.Canceled) && s.log != nil {
		s.log.Warn("shop worker cycle incomplete", "kind", kind, "error_type", fmt.Sprintf("%T", err))
	}
}
func interval(sec, fallback int) time.Duration {
	if sec <= 0 {
		sec = fallback
	}
	return time.Duration(sec) * time.Second
}
func (s *ShopService) Run(ctx context.Context) {
	if s.paused {
		return
	}
	var workers sync.WaitGroup
	workers.Go(func() {
		ticker := time.NewTicker(interval(s.cfg.SyncIntervalSec, 10))
		defer ticker.Stop()
		s.runLocked(ctx, syncLock, "sync", s.SyncPayments)
		for {
			select {
			case <-ctx.Done():
				return
			case id := <-s.wake:
				s.runLocked(ctx, syncLock, "sync", func(ctx context.Context) error { _, err := s.liveState(ctx, id); return err })
			case <-ticker.C:
				s.runLocked(ctx, syncLock, "sync", s.SyncPayments)
			}
		}
	})
	workers.Go(func() {
		s.periodic(ctx, notificationLock, "notification", interval(s.cfg.NotificationIntervalSec, 20), s.RecoverNotifications)
	})
	workers.Go(func() {
		s.periodic(ctx, actionLock, "action", interval(s.cfg.ActionIntervalSec, 20), func(ctx context.Context) error {
			manual := s.recoverManualCompletions(ctx)
			if len(s.actionsCfg.Integrations) == 0 {
				return manual
			}
			return errors.Join(manual, s.RecoverShopActions(ctx))
		})
	})
	workers.Wait()
}
func (s *ShopService) periodic(ctx context.Context, lock int64, kind string, d time.Duration, fn func(context.Context) error) {
	ticker := time.NewTicker(d)
	defer ticker.Stop()
	for {
		s.runLocked(ctx, lock, kind, fn)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

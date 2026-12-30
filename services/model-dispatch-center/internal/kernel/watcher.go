package kernel

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

type sampleCursor struct {
	Dev, Inode   uint64
	Size, Offset int64
	Tail         string
	Unterminated bool
}

// A bounded boundary check also catches truncation followed by regrowth
// between polls, even when the inode and final file size are unchanged.
func sampleTail(f *os.File, offset int64) (string, error) {
	buf := make([]byte, min(offset, 128))
	if _, err := f.ReadAt(buf, offset-int64(len(buf))); err != nil {
		return "", err
	}
	return plugin.Hash(buf), nil
}

func (k *Kernel) samples(ctx context.Context) error {
	if k.Samples == "" {
		return nil
	}
	f, err := os.Open(k.Samples)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() {
		return errors.New("invalid sample file")
	}
	cursor := sampleCursor{Dev: uint64(st.Dev), Inode: uint64(st.Ino), Size: info.Size()}
	const key = "shadow_samples_cursor"
	saved, err := k.DB.Meta(key)
	if err != nil {
		return err
	}
	var prev sampleCursor
	if json.Unmarshal([]byte(saved), &prev) == nil && prev.Dev == cursor.Dev && prev.Inode == cursor.Inode && prev.Size <= cursor.Size && prev.Offset >= 0 && prev.Offset <= prev.Size {
		tail, err := sampleTail(f, prev.Offset)
		if err != nil {
			return err
		}
		if prev.Tail == tail {
			cursor.Offset = prev.Offset
			cursor.Unterminated = prev.Unterminated
		}
	}
	if cursor.Offset == cursor.Size && prev.Offset == cursor.Offset && saved != "" {
		return nil
	}
	reader := bufio.NewReaderSize(io.NewSectionReader(f, cursor.Offset, cursor.Size-cursor.Offset), 64*1024)
	hasAlerts := false
	err = k.DB.Transaction(func(tx *sql.Tx) error {
		for cursor.Offset < cursor.Size {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !k.Main.Ready() {
				return mainclient.ErrPaused
			}
			line, err := reader.ReadSlice('\n')
			if err != nil && err != io.EOF {
				return err
			}
			if len(line) == 0 {
				return io.ErrUnexpectedEOF
			}
			// An export may end without a newline. A subsequent append
			// can supply that delimiter before the next complete record.
			if cursor.Unterminated && (bytes.Equal(line, []byte("\n")) || bytes.Equal(line, []byte("\r\n"))) {
				cursor.Offset += int64(len(line))
				cursor.Unterminated = false
				continue
			}
			cursor.Unterminated = err == io.EOF
			var s Sample
			if plugin.Strict(bytes.TrimSpace(line), &s) != nil {
				return errors.New("invalid sample data")
			}
			alert, err := reconcileSample(tx, s)
			if err != nil {
				return err
			}
			if alert {
				if err = store.QueueSampleAlert(tx, "P0 账面偏差 >10%，冻结 L2："+s.Domain+" "+s.Model); err != nil {
					return err
				}
				hasAlerts = true
			}
			cursor.Offset += int64(len(line))
		}
		tail, err := sampleTail(f, cursor.Offset)
		if err != nil {
			return err
		}
		cursor.Tail = tail
		_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO meta VALUES(?,?)", key, string(plugin.JSON(cursor)))
		return err
	})
	if err != nil {
		return err
	}
	if hasAlerts && k.retryAlerts(ctx) != nil {
		log.Print("采样告警待重试")
	}
	return nil
}

func (k *Kernel) retryPoll(ctx context.Context, read func() error) error {
	delays := k.PollRetryDelays
	if delays == nil {
		delays = []time.Duration{2 * time.Second, 4 * time.Second}
	}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := read()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var refusal *mainclient.Refusal
		if err == nil || attempt >= len(delays) || !k.Main.Ready() || errors.Is(err, mainclient.ErrPaused) || errors.Is(err, plugin.ErrPublicRejected) ||
			errors.As(err, &refusal) && refusal.HTTP < 500 && refusal.HTTP != 408 && refusal.HTTP != 429 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delays[attempt]):
		}
	}
}

func (k *Kernel) pollCatalog(ctx context.Context) (plugin.MainCatalog, error) {
	var c plugin.MainCatalog
	e := k.retryPoll(ctx, func() error {
		var err error
		c, err = k.Main.GetCatalog(ctx, "")
		return err
	})
	return c, e
}

func (k *Kernel) pollSnapshot(ctx context.Context, src plugin.Source, c plugin.MainCatalog) (plugin.UpstreamSnapshot, error) {
	var s plugin.UpstreamSnapshot
	fetchCtx := plugin.WithSingleFetchAttempt(ctx)
	err := k.retryPoll(ctx, func() error {
		var err error
		s, err = src.Fetch(fetchCtx, c)
		return err
	})
	return s, err
}

func (k *Kernel) poll(ctx context.Context, src plugin.Source) error {
	c, e := k.pollCatalog(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if e != nil {
		if k.Main.Ready() || src.Domain() == "video.cc" {
			_, _, reset := Observe(k.DB, src.Domain(), plugin.UpstreamSnapshot{}, nil, time.Now())
			return errors.Join(e, reset)
		}
		return e
	}
	if !k.Main.Ready() {
		return mainclient.ErrPaused
	}
	if e = k.DB.Set("last_registry_revision", c.Revision); e != nil {
		return e
	}
	s, e := k.pollSnapshot(ctx, src, c)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var obs []plugin.Observation
	if e == nil {
		obs, e = src.Normalize(s)
	}
	if !k.Main.Ready() {
		if src.Domain() != "video.cc" {
			return mainclient.ErrPaused
		}
		e = errors.Join(e, mainclient.ErrPaused)
	}
	if e != nil {
		_, _, reset := Observe(k.DB, src.Domain(), plugin.UpstreamSnapshot{}, nil, time.Now())
		return errors.Join(e, reset)
	}
	if view, ok := src.(interface {
		Availability(plugin.UpstreamSnapshot, []plugin.Observation) []byte
	}); ok {
		if e = k.DB.Set("availability:"+src.Domain(), string(view.Availability(s, obs))); e != nil {
			return e
		}
	}
	policy := ""
	if v, ok := src.(interface{ PolicyHash() string }); ok {
		policy = v.PolicyHash()
	}
	ready, alerts, e := Observe(k.DB, src.Domain(), s, obs, time.Now(), ObserveOptions{DelistConfirmWindow: k.DelistConfirmWindow, Policy: policy})
	if e != nil {
		if src.Domain() != "video.cc" {
			return e
		}
		_, _, reset := Observe(k.DB, src.Domain(), plugin.UpstreamSnapshot{}, nil, time.Now())
		return errors.Join(e, reset)
	}
	var missing []string
	for _, o := range obs {
		if o.Missing {
			missing = append(missing, o.Model)
		}
	}
	slices.Sort(missing)
	if src.Domain() == "video.cc" {
		if err := k.missingModelAlerts(ctx, missing, obs, ready); err != nil {
			return err
		}
	}
	if len(missing) < 2 {
		changed, err := k.DB.ResolveIncident(src.Domain() + ":missing")
		if err != nil {
			return err
		}
		if changed {
			k.alert(ctx, "已解除多个模型同时缺失的下架保护。仍缺失的模型将重新计算连续缺失时间。")
		}
	}
	for _, msg := range alerts {
		key := src.Domain() + ":" + msg
		proof := msg
		if strings.Contains(msg, "同时缺失") {
			key = src.Domain() + ":missing"
			proof = strings.Join(missing, ",")
			msg += "：" + proof
		}
		if e = k.incident(ctx, key, proof, msg); e != nil {
			return e
		}
	}
	return nil
}

func (k *Kernel) missingModelAlerts(ctx context.Context, missing []string, obs, ready []plugin.Observation) error {
	const prefix = "video.cc:missing_model:"
	keys, err := k.DB.OpenIncidentsByPrefix(prefix)
	if err != nil {
		return err
	}
	for _, key := range keys {
		model := strings.TrimPrefix(key, prefix)
		if slices.Contains(missing, model) {
			continue
		}
		changed, err := k.DB.ResolveIncident(key)
		if err != nil {
			return err
		}
		if changed && slices.ContainsFunc(obs, func(o plugin.Observation) bool {
			return o.Model == model && len(o.Costs) > 0 && !o.Restore && !o.ReenableSKU && o.RestoreRes == "" && !o.NewModel && o.Risk < plugin.L3
		}) {
			k.alert(ctx, model+" 上游通道已恢复，已解除全通道缺失预警。")
		}
	}
	// Multiple missing models use the existing L3 fuse. A confirmed delisting
	// already has its own handling in the proposal queue.
	if len(missing) != 1 || slices.ContainsFunc(ready, func(o plugin.Observation) bool { return o.Missing }) {
		return nil
	}
	model := missing[0]
	var streak int
	err = k.DB.QueryRowContext(ctx, "SELECT coalesce(max(streak),0) FROM sku_stability_state WHERE source='video.cc' AND sku=?", "missing:"+model).Scan(&streak)
	if err != nil || streak < 3 {
		return err
	}
	window := k.DelistConfirmWindow
	if window <= 0 {
		window = 6 * time.Hour
	}
	msg := fmt.Sprintf("%s 上游通道已全部消失，主站已拦截，当前不可接单。持续缺失满 %g 小时且至少 6 次采样后将推送下架审批（符合自动停售条件时由系统审批），期间恢复会自动解除预警。", model, window.Hours())
	return k.incident(ctx, prefix+model, model, msg)
}

func (k *Kernel) incident(ctx context.Context, key, proof, msg string) error {
	id, e := k.DB.QueueAlert(key, plugin.Hash([]byte(proof)), msg)
	if e != nil || id == "" {
		return e
	}
	log.Print(msg)
	if r := collection(ctx); r != nil {
		r.Attention = append(r.Attention, msg)
		r.AlertIDs = append(r.AlertIDs, id)
		return nil
	}
	// Delivery failure is retryable. Do not interrupt the safety action.
	if err := k.deliverAlerts(ctx, []string{id}, msg); err != nil {
		log.Print("alert delivery pending")
	}
	return nil
}

func (k *Kernel) deliverAlerts(ctx context.Context, ids []string, body string) error {
	err := k.Notify.Alert(ctx, body)
	return errors.Join(err, k.DB.AlertResult(ids, err == nil))
}

func (k *Kernel) retryAlerts(ctx context.Context) error {
	ids, bodies, err := k.DB.DueAlerts(ctx)
	if err != nil || len(ids) == 0 {
		return err
	}
	return k.deliverAlerts(ctx, ids, strings.Join(bodies, "\n"))
}

// Collect all policy and planning incidents from the same sample before delivery.
type roundKey struct{}

func collection(ctx context.Context) *store.Batch {
	b, _ := ctx.Value(roundKey{}).(*store.Batch)
	return b
}
func (k *Kernel) drain(ctx context.Context, src plugin.Source) error {
	r := collection(ctx)
	if r == nil {
		r = &store.Batch{}
		ctx = context.WithValue(ctx, roundKey{}, r)
	}
	r.ID = "batch_" + plugin.ID()
	r.Expires = time.Now().Add(plugin.ApprovalTTL)
	items, e := k.DB.ReadyIntents(ctx, src.Domain())
	if e != nil {
		return e
	}
	if len(items) == 0 {
		return k.sendRound(ctx, src, r)
	}
	// Execute auto-unavailable stop-loss items (delist / pure tier archive) before
	// L2 approval items so the subsequent L2 plans bind to the post-stop-loss catalog.
	isStopLoss := func(i store.Intent) bool {
		if len(i.Obs) == 0 {
			return false
		}
		if i.Obs[0].Missing {
			return true
		}
		return !slices.ContainsFunc(i.Obs, func(o plugin.Observation) bool { return o.ShrinkRes == "" })
	}
	slices.SortStableFunc(items, func(a, b store.Intent) int {
		sa, sb := isStopLoss(a), isStopLoss(b)
		if sa == sb {
			return 0
		}
		if sa {
			return -1
		}
		return 1
	})
	// Failed collection must not strand reservations or leave invisible plans.
	defer func() {
		_, err := k.DB.Exec("UPDATE proposals SET status='stale' WHERE batch_id=? AND status IN ('draft','planned')", r.ID)
		if err != nil {
			log.Print("批次清理失败")
		}
	}()
	for _, i := range items {
		if key := i.Obs[0].CleanupKey; key != "" {
			notified, err := k.DB.Meta("archive-notified:" + key)
			if err != nil {
				return err
			}
			if notified != "" {
				if _, err = k.DB.Exec("UPDATE change_intents SET state='inactive' WHERE id=? AND state IN ('queued','stale','expired','retry_wait')", i.ID); err != nil {
					return err
				}
				continue
			}
		}
		if !k.Main.Ready() {
			return mainclient.ErrPaused
		}
		c, e := k.Main.GetCatalog(ctx, "")
		if e != nil {
			return e
		}
		if i.Obs[0].Restore {
			if e = k.DB.PriorDelist(ctx, i.Model, &c); e != nil {
				return e
			}
		}
		retry := func(why string) error {
			if err := k.DB.Retry(i.ID, why); err != nil {
				return err
			}
			return k.incident(ctx, src.Domain()+":"+i.Model+":retry", why, "模型 "+i.Model+"："+why)
		}
		ps, e := src.Propose(ctx, i.Obs, c)
		if e == nil && len(ps) == 0 {
			if _, e = k.DB.Exec("UPDATE change_intents SET state='inactive' WHERE id=?", i.ID); e != nil {
				return e
			}
			continue
		}
		if e != nil || len(ps) != 1 {
			if e = retry(fmt.Sprintf("%s（SKU %s）规格提取或主站能力读取失败，未生成可审批方案。", i.Obs[0].Tier, i.Obs[0].SKU)); e != nil {
				return e
			}
			continue
		}
		p := ps[0]
		if p.Deferred {
			if e = k.deferProposal(ctx, i.ID, p); e != nil {
				return e
			}
			continue
		}
		p.IntentID = i.ID
		p.BatchID = r.ID
		if e = k.Publish(ctx, p, c); e != nil {
			var stop stopped
			if errors.As(e, &stop) {
				continue
			}
			if errors.Is(e, store.Conflict) {
				// Publish handles price cooldowns separately; only CAS conflicts retry here.
				if e = retry("版本或状态冲突，稍后重新规划。"); e != nil {
					return e
				}
				continue
			}
			return e
		}
	}
	return k.sendRound(ctx, src, r)
}

func (k *Kernel) Run(ctx context.Context, interval time.Duration) {
	var next time.Time
	startup := true
	for {
		if k.Main.Ready() && k.retryAlerts(ctx) != nil {
			log.Print("告警待重试")
		}
		if !k.Main.Ready() {
			k.reconciled.Store(false)
			startup = true
			next = time.Time{}
		} else if e := k.recover(ctx, startup); e != nil {
			k.reconciled.Store(false)
			log.Print("未完成发布对账中")
		} else {
			startup = false
			now := time.Now()
			poll := !now.Before(next)
			if k.DB.Expire(now) != nil || poll && (k.DB.CheckContinuity(now, interval) != nil || k.samples(ctx) != nil) {
				k.reconciled.Store(false)
				log.Print("数据库或采样检查失败")
			} else {
				k.reconciled.Store(true)
				if poll {
					next = now.Add(interval)
				}
				for _, domain := range slices.Sorted(maps.Keys(k.Sources)) {
					src := k.Sources[domain]
					roundCtx := context.WithValue(ctx, roundKey{}, &store.Batch{})
					if poll {
						if e := k.poll(roundCtx, src); e != nil {
							log.Printf("%s 目录检查失败", domain)
							continue
						}
						if domain == "video.cc" && k.Main.Ready() {
							if k.DB.ObserveL2(now) != nil || k.DB.Set("last_video_poll", strconv.FormatInt(now.Unix(), 10)) != nil {
								continue
							}
						}
					}
					if err := k.drain(roundCtx, src); err != nil {
						log.Printf("%s 发布队列等待处理", domain)
					}
				}
				if err := k.runDailyAudit(ctx, now); err != nil && ctx.Err() == nil {
					log.Print("每日价格审核未完成，等待重试")
				}
				if err := k.flush(ctx); err != nil {
					log.Print("审批消息待重试")
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-k.events():
		case <-time.After(min(interval, 2*time.Second)):
		}
	}
}

package kernel

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/store"
)

func (k *Kernel) samples(ctx context.Context) error {
	if k.Samples == "" {
		return nil
	}
	f, e := os.Open(k.Samples)
	if e != nil {
		return e
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if !k.Main.Ready() {
			return mainclient.ErrPaused
		}
		var s Sample
		if plugin.Strict(sc.Bytes(), &s) != nil {
			return errors.New("invalid sample data")
		}
		alert, e := Reconcile(k.DB, s)
		if e != nil {
			return e
		}
		if alert {
			k.alert(ctx, "P0 账面偏差 >10%，冻结 L2："+s.Domain+" "+s.Model)
		}
	}
	return sc.Err()
}

func (k *Kernel) poll(ctx context.Context, src plugin.Source) error {
	c, e := k.Main.GetCatalog(ctx, "")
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
	s, e := src.Fetch(ctx, c)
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
	_, alerts, e := Observe(k.DB, src.Domain(), s, obs, time.Now(), ObserveOptions{DelistConfirmWindow: k.DelistConfirmWindow, Policy: policy})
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
	if len(missing) < 2 {
		result, err := k.DB.ExecContext(ctx, `UPDATE incidents SET resolved_at=unixepoch() WHERE incident_key=? AND resolved_at IS NULL`, src.Domain()+":missing")
		if err != nil {
			return err
		}
		if n, e := result.RowsAffected(); e != nil {
			return e
		} else if n > 0 {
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

func (k *Kernel) incident(ctx context.Context, key, proof, msg string) error {
	result, e := k.DB.ExecContext(ctx, `INSERT INTO incidents VALUES(?,?,unixepoch(),unixepoch(),NULL) ON CONFLICT(incident_key) DO UPDATE SET evidence_hash=excluded.evidence_hash,opened_at=unixepoch(),last_notified_at=unixepoch(),resolved_at=NULL WHERE resolved_at IS NOT NULL OR evidence_hash<>excluded.evidence_hash OR last_notified_at<unixepoch()-86400`, key, plugin.Hash([]byte(proof)))
	if e != nil {
		return e
	}
	if n, e := result.RowsAffected(); e != nil {
		return e
	} else if n > 0 {
		k.alert(ctx, msg)
	}
	return nil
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
		if i.Obs[0].NewModel {
			var full bool
			if e = k.DB.QueryRowContext(ctx, "SELECT count(*)>=2 FROM daily_models WHERE source=? AND day=date('now') AND state!='released'", src.Domain()).Scan(&full); e != nil {
				return e
			}
			if full {
				if e = retry("今日新增模型已达 2 项上限，下一 UTC 日再试。"); e != nil {
					return e
				}
				continue
			}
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
			if e = k.DB.Defer(i.ID, p.Reason, 24*time.Hour); e != nil {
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
				why := "版本或配额冲突，稍后重新规划。"
				if len(p.RetailTiers) > 0 {
					why = "版本、配额或售价冷却期冲突，同档调价须间隔 24 小时，零售降价须间隔 7 天。"
				}
				if e = retry(why); e != nil {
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

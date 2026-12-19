package kernel

import (
	"bufio"
	"context"
	"errors"
	"log"
	"os"
	"strconv"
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
	ready, alerts, e := Observe(k.DB, src.Domain(), s, obs, time.Now(), ObserveOptions{DelistConfirmWindow: k.DelistConfirmWindow})
	if e != nil {
		if src.Domain() != "video.cc" {
			return e
		}
		_, _, reset := Observe(k.DB, src.Domain(), plugin.UpstreamSnapshot{}, nil, time.Now())
		return errors.Join(e, reset)
	}
	for _, msg := range alerts {
		k.alert(ctx, src.Domain()+" "+msg)
	}
	if len(ready) == 0 {
		return nil
	}
	if !k.Main.Ready() {
		return mainclient.ErrPaused
	}
	filtered := ready[:0]
	for _, o := range ready {
		var blocked bool // Do not spend analyzer quota while a prior proposal is outstanding.
		if e = k.DB.QueryRow(`SELECT EXISTS(
 SELECT 1 FROM proposals WHERE source=? AND model=?
 AND status IN ('draft','planned','pending_approval','approved','applied','quarantined')
) OR (? AND (SELECT count(*) FROM daily_models WHERE source=? AND day=date('now'))>=2
 AND NOT EXISTS(SELECT 1 FROM daily_models WHERE source=? AND day=date('now') AND model=?))`, src.Domain(), o.Model, o.NewModel, src.Domain(), src.Domain(), o.Model).Scan(&blocked); e != nil {
			return e
		}
		if !blocked {
			filtered = append(filtered, o)
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	ps, e := src.Propose(ctx, filtered, c)
	if e != nil {
		return e
	}
	for _, p := range ps {
		if !k.Main.Ready() {
			return mainclient.ErrPaused
		}
		if e = k.Publish(ctx, p, c); e != nil && !errors.Is(e, store.Conflict) {
			log.Printf("%s: plan or publication failed", src.Domain())
		}
	}
	return nil
}

func (k *Kernel) Run(ctx context.Context, interval time.Duration) {
	for {
		delay := interval
		if !k.Main.Ready() {
			delay = min(interval, time.Second)
		} else if k.DB.Expire(time.Now()) != nil || k.DB.CheckContinuity(time.Now(), interval) != nil || k.samples(ctx) != nil {
			log.Print("poll blocked: check database and sample input")
		} else {
			for domain, src := range k.Sources {
				if !k.Main.Ready() {
					break
				}
				if e := k.poll(ctx, src); e != nil {
					log.Printf("%s poll failed", domain)
				} else if domain == "video.cc" && k.Main.Ready() {
					if k.DB.ObserveL2(time.Now()) != nil || k.DB.Set("last_video_poll", strconv.FormatInt(time.Now().Unix(), 10)) != nil {
						log.Print("L2 observation clock unavailable")
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

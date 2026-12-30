package kernel

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugins/videocc"
)

type pollFeed struct {
	failures, calls int
	wan             bool
}

func (f *pollFeed) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls++
	status := http.StatusOK
	body := `{"success":true,"data":[{"model_name":"cc-sd2.6-720","model_price":0.3,"enable_groups":["default"]}`
	if f.wan {
		body += `,{"model_name":"w3-c1","model_price":3.5,"enable_groups":["default"],"per_second_billing":false,"description":"wan3 / 720p / 5-30s"}`
	}
	if f.failures > 0 {
		f.failures--
		status = http.StatusServiceUnavailable
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body + "]}")), Request: req}, nil
}

func missingWanFixture(t *testing.T) (*Kernel, *siteFixture, *pollFeed) {
	t.Helper()
	site := newSite(t, "")
	site.reg.Models[1] = videocc.Spec{ID: "wan-3.0", Family: "wan", Status: "active", Min: 5, Max: 30, Res: []string{"720p"}}
	site.reg.SKUs = []videocc.SKU{
		{ID: "cc-sd2.6-720", Model: "seedance-2.6", Res: "720p", Cost: "0.30", Status: "active", Unit: "second", Min: 4, Max: 30},
		{ID: "w3-c1", Model: "wan-3.0", Res: "720p", Cost: "3.50", Status: "active", Unit: "request", Min: 5, Max: 30},
	}
	k := site.kernel(filepath.Join(t.TempDir(), "db"))
	k.PollRetryDelays = []time.Duration{0, 0}
	feed := &pollFeed{}
	k.Sources["video.cc"].(*videocc.Plugin).HTTP = &http.Client{Transport: feed}
	return k, site, feed
}

func TestVideoPollRetriesPreserveStreak(t *testing.T) {
	k, site, feed := missingWanFixture(t)
	poll := func(want int, fail bool) {
		t.Helper()
		err := k.poll(t.Context(), k.Sources["video.cc"])
		if (err != nil) != fail {
			t.Fatalf("poll: %v", err)
		}
		var streak int
		if err := k.DB.QueryRow("SELECT streak FROM sku_stability_state WHERE source='video.cc' AND sku='missing:wan-3.0'").Scan(&streak); err != nil || streak != want {
			t.Fatalf("streak=%d want=%d err=%v", streak, want, err)
		}
	}
	poll(1, false)
	first := time.Now().Add(-5 * time.Hour).Unix()
	if _, err := k.DB.Exec("UPDATE sku_stability_state SET first_stable=? WHERE source='video.cc' AND sku='missing:wan-3.0'", first); err != nil {
		t.Fatal(err)
	}
	site.mu.Lock()
	site.mode = "catalog-transient"
	site.mu.Unlock()
	poll(2, false)
	feed.failures = 1
	poll(3, false)
	var gotFirst int64
	if err := k.DB.QueryRow("SELECT first_stable FROM sku_stability_state WHERE source='video.cc' AND sku='missing:wan-3.0'").Scan(&gotFirst); err != nil || gotFirst != first {
		t.Fatal("lost five hours of confirmed absence", gotFirst, err)
	}
	if feed.calls != 4 {
		t.Fatalf("got %d fetches", feed.calls)
	}
	feed.failures = 3
	poll(0, true)
	if feed.calls != 7 {
		t.Fatalf("nested fetch retries: %d", feed.calls)
	}
	poll(1, false)
}

func TestVideoPollCancellationDuringBackoff(t *testing.T) {
	k, _, _ := missingWanFixture(t)
	k.PollRetryDelays = []time.Duration{time.Hour}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	err := k.retryPoll(ctx, func() error {
		calls++
		cancel()
		return errors.New("timeout")
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestVideoMissingModelEarlyAlert(t *testing.T) {
	for _, delist := range []bool{false, true} {
		k, site, feed := missingWanFixture(t)
		k.DelistConfirmWindow = 4 * time.Hour
		poll := func(want int) {
			t.Helper()
			if err := k.poll(t.Context(), k.Sources["video.cc"]); err != nil {
				t.Fatal(err)
			}
			site.mu.Lock()
			defer site.mu.Unlock()
			if len(site.alerts) != want {
				t.Fatalf("want %d alerts, got %v", want, site.alerts)
			}
		}
		poll(0)
		poll(0)
		poll(1)
		poll(1)
		site.mu.Lock()
		msg := site.alerts[0]
		if delist {
			site.reg.Models[1].Status = "delisted"
		} else {
			feed.wan = true
		}
		site.mu.Unlock()
		if !strings.Contains(msg, "wan-3.0") || !strings.Contains(msg, "满 4 小时") {
			t.Fatal(msg)
		}
		want := 2
		if delist {
			want = 1
		}
		poll(want)
		poll(want)
		keys, err := k.DB.OpenIncidentsByPrefix("video.cc:missing_model:")
		if err != nil || len(keys) > 0 {
			t.Fatal(keys, err)
		}
		if !delist {
			site.mu.Lock()
			recovery := site.alerts[1]
			site.mu.Unlock()
			if !strings.Contains(recovery, "wan-3.0 上游通道已恢复") {
				t.Fatal(recovery)
			}
			feed.wan = false
			poll(2)
			poll(2)
			poll(3)
		}
	}
}

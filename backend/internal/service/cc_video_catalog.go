package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
)

// PriceTier identifies an existing admin card, not the SKU's media capabilities.
type ccCandidate struct {
	ID, PriceTier, Resolution, VideoScope, Unit string
	BaseUpstreamPrice                           float64
	LiveOnly                                    bool
}

var ccCandidates = map[string][]ccCandidate{
	CCVideoModel: {
		{"cc-sd2.5-nv-480", "480p:nv:second", "480p", "nv", "second", .14, false},
		{"cc-sd2.5-480", "480p:av:second", "480p", "all", "second", .19, false},
		{"cc-sd2.5-t2-480", "480p:all:request", "480p", "all", "request", 2.8, false},
		{"cc-sd2.5-t-480", "480p:all:request", "480p", "nv", "request", 2.8, true},
		{"cc-sd2.5-nv-720", "720p:nv:second", "720p", "nv", "second", .19, false},
		{"cc-sd2.5-720", "720p:av:second", "720p", "all", "second", .23, false},
		{"cc-sd2.5-t-720", "720p:all:request", "720p", "all", "request", 4.5, false},
		{"cc-sd2.5-1080", "1080p:all:second", "1080p", "all", "second", .29, false},
		{"cc-sd2.5-t-1080", "1080p:all:request", "1080p", "all", "request", 7.4, false},
	},
	CCVideoPortraitModel: {
		{"sd-2.5-d2", "480p:nv:second", "480p", "nv", "second", .25, false},
		{"cc-sd2.5-t2-480", "480p:all:request", "480p", "all", "request", 2.8, false},
		{"cc-sd2.5-t-480", "480p:all:request", "480p", "nv", "request", 2.8, true},
		{"sd-2.5-d3", "720p:nv:second", "720p", "nv", "second", .31, false},
		{"cc-sd2.5-t-720", "720p:all:request", "720p", "all", "request", 4.5, false},
	},
}

func (a *Account) supportsCCLogicalModel(model string) bool {
	return a.supportsCCVideo() && slices.ContainsFunc(ccCandidates[model], func(c ccCandidate) bool { return a.ccAllows(c.ID) })
}

const ccPricingLimit = 4 << 20

var ccNoReferenceVideo = regexp.MustCompile(`(?:^|[^\d])0\s*视频`)

type ccCatalogEntry struct {
	ModelPrice             float64
	SupportsReferenceVideo bool
}

type ccCatalogSnapshot struct {
	DefaultGroupRatio float64
	Models            map[string]ccCatalogEntry
}

func parseCCVideoPricingResponse(r io.Reader) (*ccCatalogSnapshot, error) {
	b, err := io.ReadAll(io.LimitReader(r, ccPricingLimit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > ccPricingLimit {
		return nil, errors.New("oversized CC pricing response")
	}
	// model_availability also lists historical SKUs. Only data is authoritative.
	var payload struct {
		Success    bool               `json:"success"`
		GroupRatio map[string]float64 `json:"group_ratio"`
		Data       []struct {
			Name        string   `json:"model_name"`
			Price       float64  `json:"model_price"`
			Groups      []string `json:"enable_groups"`
			Description string   `json:"description"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &payload) != nil || !payload.Success {
		return nil, errors.New("invalid CC pricing response")
	}
	ratio, ok := payload.GroupRatio["default"]
	if !ok {
		ratio = 1
	}
	if !finitePositiveVideoCost(ratio) {
		return nil, errors.New("invalid CC default group ratio")
	}
	snapshot := &ccCatalogSnapshot{DefaultGroupRatio: ratio, Models: make(map[string]ccCatalogEntry)}
	known := make(map[string]bool)
	for _, candidates := range ccCandidates {
		for _, c := range candidates {
			known[c.ID] = true
		}
	}
	for _, row := range payload.Data {
		if !known[row.Name] || !finitePositiveVideoCost(row.Price) || !slices.Contains(row.Groups, "default") {
			continue
		}
		entry := ccCatalogEntry{ModelPrice: row.Price, SupportsReferenceVideo: !ccNoReferenceVideo.MatchString(row.Description)}
		if prev, exists := snapshot.Models[row.Name]; exists && prev != entry {
			return nil, errors.New("conflicting CC pricing rows")
		}
		snapshot.Models[row.Name] = entry
	}
	if len(snapshot.Models) == 0 {
		return nil, errors.New("no active CC video models")
	}
	return snapshot, nil
}

// Snapshots are immutable once published. Cooldowns survive catalog replacement.
var ccVideoCatalog = struct {
	sync.RWMutex
	snapshot      *ccCatalogSnapshot
	cooldownUntil map[string]time.Time
}{cooldownUntil: make(map[string]time.Time)}

func currentCCVideoCatalog() (*ccCatalogSnapshot, map[string]time.Time) {
	ccVideoCatalog.RLock()
	defer ccVideoCatalog.RUnlock()
	return ccVideoCatalog.snapshot, maps.Clone(ccVideoCatalog.cooldownUntil)
}

func markCCUpstreamModelCooldown(id string, duration time.Duration) {
	ccVideoCatalog.Lock()
	defer ccVideoCatalog.Unlock()
	ccVideoCatalog.cooldownUntil[id] = time.Now().Add(duration)
}

var ccCatalogRefresh = make(chan struct{}, 1)

func triggerCCVideoCatalogRefresh() {
	select {
	case ccCatalogRefresh <- struct{}{}:
	default:
	}
}

func (s *OpenAIGatewayService) refreshCCVideoCatalog(ctx context.Context, client *http.Client) error {
	target, err := s.validateOutboundURL(CCVideoOrigin + "/api/pricing")
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("CC pricing HTTP %d", resp.StatusCode)
	}
	snapshot, err := parseCCVideoPricingResponse(resp.Body)
	if err != nil {
		return err
	}
	ccVideoCatalog.Lock()
	ccVideoCatalog.snapshot = snapshot
	ccVideoCatalog.Unlock()
	return nil
}

func (s *OpenAIGatewayService) startCCVideoCatalogSync() func() {
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runCCVideoCatalogSync(ctx, client, ccCatalogRefresh)
	}()
	return func() { cancel(); <-done }
}

func (s *OpenAIGatewayService) runCCVideoCatalogSync(ctx context.Context, client *http.Client, refresh <-chan struct{}) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	var earliest time.Time
	ready, _ := currentCCVideoCatalog()
	loaded := ready != nil
	for {
		select {
		case <-ctx.Done():
			return
		case <-refresh:
			// Coalesce bursts without losing a rejection just after a scheduled refresh.
			if delay := time.Until(earliest); delay > 0 {
				timer.Reset(delay)
				continue
			}
		case <-timer.C:
		}
		if !runtimegate.SharedWorkAllowed() {
			timer.Reset(30 * time.Second)
			continue
		}
		earliest = time.Now().Add(15 * time.Second)
		if err := s.refreshCCVideoCatalog(ctx, client); err == nil {
			loaded = true
		} else if ctx.Err() == nil {
			slog.Warn("CC video catalog refresh failed; retaining last snapshot", "error", err)
		}
		if loaded {
			timer.Reset(5 * time.Minute)
		} else {
			timer.Reset(30 * time.Second)
		}
	}
}

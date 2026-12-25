package mainclient

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

const root = "/api/v1/admin/dispatch/"

var ErrRevision = errors.New("dispatch revision conflict")
var ErrDelist = errors.New("DELIST_EVIDENCE_STALE")

type Refusal struct {
	Reason string
	HTTP   int
}

func (e *Refusal) Error() string { return fmt.Sprintf("dispatch: HTTP %d (%s)", e.HTTP, e.Reason) }

var ErrPaused = errors.New("dispatch paused: identity, lease or write gate")

type Identity struct {
	Site       string `json:"site_instance_id"`
	Writes     bool   `json:"writes_enabled"`
	L1         bool   `json:"l1_enabled"`
	Revision   string `json:"active_registry_revision"`
	Pointer    int64  `json:"pointer_version"`
	ServerTime int64  `json:"server_time_unix"`
}

type Capabilities struct {
	Video struct {
		Adapters    []string `json:"protocol_adapters"`
		Resolutions []string `json:"resolutions"`
		Ratios      []string `json:"ratios"`
		Materials   []string `json:"materials"`
		Origins     []string `json:"origins"`
		Min         int      `json:"min_seconds_bound"`
		Max         int      `json:"max_seconds_bound"`
	} `json:"video_cc"`
}

type Lease struct {
	Acquired bool
	Holder   string    `json:"holder_id"`
	Key      string    `json:"lease_key"`
	Expires  time.Time `json:"expires_at"`
	Fence    int64     `json:"fencing_token"`
}

type Models struct {
	Domain string
	Ref    string `json:"account_ref"`
	Models []struct {
		ID    string
		Owner string `json:"owned_by"`
	}
}

type Result struct {
	Status      string `json:"status"`
	Publication string `json:"publication_id"`
	Applied     bool
	New         string           `json:"new_registry_revision_id"`
	Old         string           `json:"previous_registry_revision_id"`
	Pointer     int64            `json:"new_pointer_version"`
	Revisions   map[string]int64 `json:"new_group_pricing_revisions"`
	Verified    bool             `json:"readback_verified"`
}

type Probe struct {
	Proposal string      `json:"proposal_id"`
	Domain   string      `json:"domain"`
	Model    string      `json:"model_id"`
	SKU      string      `json:"sku_id"`
	Hash     string      `json:"spec_hash"`
	Kind     string      `json:"probe_kind"`
	Budget   json.Number `json:"budget_cap_cny"`
	Key      string      `json:"idempotency_key"`
}

type ProbeResult struct {
	ID         string `json:"probe_id"`
	Status     string
	Cost       json.Number            `json:"actual_cost_cny"`
	Remaining  map[string]json.Number `json:"budget_remaining_cny"`
	Code       string                 `json:"error_code"`
	Idempotent bool
	HTTPStatus int      `json:"http_status"`
	Latency    int      `json:"latency_ms"`
	Fields     []string `json:"parsed_fields"`
	Archive    bool     `json:"archive_readable"`
}

type Metadata interface {
	Anchor(string, string) error
	Meta(string) (string, error)
	Set(string, string) error
	Mirror(Probe, ProbeResult) error
}

type Client struct {
	fence                               int64
	reacquire                           chan struct{}
	base, key, secret, expected, holder string
	ttl                                 time.Duration
	http                                *http.Client
	store                               Metadata
	gate                                sync.Mutex
	mu                                  sync.RWMutex
	site                                string
	until                               time.Time
	enabled, l1                         bool
}

func HTTP(proxy string) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	if proxy != "" {
		u, _ := url.Parse(proxy)
		tr.Proxy = http.ProxyURL(u)
	}
	return &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func New(base, key, secret, expected string, ttl time.Duration, m Metadata) *Client {
	return &Client{base: strings.TrimRight(base, "/"), key: key, secret: secret, expected: expected, holder: plugin.ID(), ttl: ttl, http: HTTP(""), store: m, reacquire: make(chan struct{}, 1)}
}

func (c *Client) call(ctx context.Context, path string, in, out any) error {
	method := "GET"
	var b []byte
	var err error
	if in != nil {
		method = "POST"
		b, err = json.Marshal(in)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	ts, nonce := strconv.FormatInt(time.Now().Unix(), 10), plugin.ID()
	mac := hmac.New(sha256.New, []byte(c.secret))
	fmt.Fprintf(mac, "%s\n%s\n%s\n%s\n%s", method, req.URL.RequestURI(), ts, nonce, plugin.Hash(b))
	req.Header.Set("x-api-key", c.key)
	req.Header.Set("X-Dispatch-Timestamp", ts)
	req.Header.Set("X-Dispatch-Nonce", nonce)
	req.Header.Set("X-Dispatch-Signature", hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("main site unavailable")
	}
	defer resp.Body.Close()
	var env struct {
		Code   *int
		Reason string
		Data   json.RawMessage
	}
	body, e := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if e != nil || json.Unmarshal(body, &env) != nil {
		return errors.New("bad dispatch response")
	}
	if resp.StatusCode == 409 && env.Reason == "STALE_FENCING_TOKEN" {
		c.mu.Lock()
		c.enabled = false
		c.until = time.Time{}
		c.fence = 0
		c.mu.Unlock()
		select {
		case c.reacquire <- struct{}{}:
		default:
		}
		return ErrPaused
	}
	if env.Reason == "DELIST_EVIDENCE_STALE" {
		return ErrDelist
	}
	if env.Reason == "DISPATCH_WRITES_DISABLED" {
		c.pause()
		return ErrPaused
	}
	if resp.StatusCode == http.StatusConflict && env.Reason == "REVISION_CONFLICT" {
		return ErrRevision
	}
	if resp.StatusCode != 200 || env.Code == nil || *env.Code != 0 || len(env.Data) == 0 || string(env.Data) == "null" {
		return &Refusal{env.Reason, resp.StatusCode}
	}
	return json.Unmarshal(env.Data, out)
}

func (c *Client) GetIdentity(ctx context.Context) (v Identity, e error) {
	e = c.call(ctx, root+"identity", nil, &v)
	if e != nil || !v.Writes || v.Site == "" || c.Site() != "" && v.Site != c.Site() {
		c.pause()
	}
	return
}

func (c *Client) GetCapabilities(ctx context.Context) (v Capabilities, e error) {
	e = c.call(ctx, root+"capabilities", nil, &v)
	return
}

func (c *Client) GetCatalog(ctx context.Context, since string) (v plugin.MainCatalog, e error) {
	p := root + "catalog"
	if since != "" {
		p += "?since=" + url.QueryEscape(since)
	}
	e = c.call(ctx, p, nil, &v)
	if e == nil && (v.Site == "" || v.Site != c.Site() || v.Revision == "") {
		c.pause()
		e = ErrPaused
	}
	return
}

func (c *Client) GetUpstreamModels(ctx context.Context, domain, ref string) (v Models, e error) {
	e = c.call(ctx, root+"upstream-models?domain="+url.QueryEscape(domain)+"&account_ref="+url.QueryEscape(ref), nil, &v)
	if e == nil && (v.Domain != domain || v.Ref != ref) {
		e = errors.New("upstream mismatch")
	}
	return
}

func (c *Client) AcquireOrRenewLease(ctx context.Context) (v Lease, e error) {
	e = c.call(ctx, root+"lease", map[string]any{"lease_key": "dispatch_leader", "holder_id": c.holder, "ttl_seconds": int(c.ttl / time.Second)}, &v)
	return
}

func (c *Client) Site() string { c.mu.RLock(); defer c.mu.RUnlock(); return c.site }
func (c *Client) LeaseReady() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.site != "" && time.Now().Before(c.until)
}
func (c *Client) Ready() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.enabled && time.Now().Before(c.until)
}

func (c *Client) L1() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.l1 && c.enabled && time.Now().Before(c.until)
}

func (c *Client) pause() { c.mu.Lock(); c.enabled = false; c.mu.Unlock() }

// Serialize renewals with pre-write identity checks. Never extend a deadline from response arrival.
func (c *Client) Sync(ctx context.Context) (err error) {
	c.gate.Lock()
	defer c.gate.Unlock()
	defer func() {
		if err != nil {
			c.pause()
		}
	}()
	id, e := c.GetIdentity(ctx)
	if e != nil {
		return e
	}
	if e = c.store.Anchor(id.Site, c.expected); e != nil {
		return e
	}
	c.mu.Lock()
	c.site = id.Site
	c.mu.Unlock()
	if !c.Ready() {
		rev, e := c.store.Meta("last_registry_revision")
		if e != nil {
			return e
		}
		cat, e := c.GetCatalog(ctx, rev)
		if e != nil {
			return e
		}
		if cat.Revision != id.Revision || cat.Pointer != id.Pointer {
			return ErrPaused
		}
		if e = c.store.Set("last_registry_revision", cat.Revision); e != nil {
			return e
		}
	}
	start := time.Now()
	l, e := c.AcquireOrRenewLease(ctx)
	if e != nil {
		return e
	}
	deadline := start.Add(c.ttl)
	if l.Expires.Before(deadline) {
		deadline = l.Expires
	}
	if !l.Acquired || l.Fence <= 0 || l.Holder != c.holder || l.Key != "dispatch_leader" || !deadline.After(time.Now()) {
		return ErrPaused
	}
	c.mu.Lock()
	c.until = deadline
	c.fence = l.Fence
	c.enabled = id.Writes
	c.l1 = id.L1
	c.mu.Unlock()
	if !id.Writes {
		return ErrPaused
	}
	return nil
}

func (c *Client) Run(ctx context.Context) {
	tick := time.NewTicker(c.ttl / 3)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			c.pause()
			return
		case <-tick.C:
			_ = c.Sync(ctx)
		case <-c.reacquire:
			_ = c.Sync(ctx)
		}
	}
}

func (c *Client) Plan(ctx context.Context, path string, body []byte) (v plugin.Plan, e error) {
	if path != plugin.PlanPath || !c.LeaseReady() {
		return v, ErrPaused
	}
	e = c.call(ctx, path, json.RawMessage(body), &v)
	return
}

func (c *Client) write(ctx context.Context, path string, l1 bool, in, out any) error {
	c.gate.Lock()
	defer c.gate.Unlock()
	if !c.Ready() {
		return ErrPaused
	}
	id, e := c.GetIdentity(ctx)
	if e != nil || id.Site != c.Site() || !id.Writes || l1 && !id.L1 {
		c.pause()
		return ErrPaused
	}
	c.mu.RLock()
	until := c.until
	if m, ok := in.(map[string]any); ok {
		m["holder_id"] = c.holder
		m["fencing_token"] = c.fence
	}
	c.mu.RUnlock()
	if !c.Ready() {
		return ErrPaused
	}
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	return c.call(ctx, root+path, in, out)
}

func (c *Client) Apply(ctx context.Context, p plugin.Proposal, plan plugin.Plan, a *plugin.Approval) (v Result, e error) {
	if plan.Site != c.Site() || plan.Domain != p.Domain || !time.Now().Before(plan.Expires) {
		return v, ErrPaused
	}
	if (p.Cleanup() || p.Domain == "media.price") && (p.Mode != "l2" || p.Risk != plugin.L2 || plan.Eligible || plan.Risk != "L2" ||
		a == nil || a.Channel != "feishu" || a.Who == "" || a.ID == "" || a.At.IsZero()) {
		return v, ErrPaused
	}
	mode := "l2_approved"
	isL1 := false
	if a == nil {
		if !plan.Eligible || p.Mode != "l1" || p.Risk != plugin.L1 || p.Domain != "video.cc" || !c.L1() {
			return v, ErrPaused
		}
		mode = "l1"
		isL1 = true
	} else if a.Channel == "auto_unavailable" {
		if p.Domain != "video.cc" || !(p.Action == "delist_model" || p.Action == "upsert_model" && p.PureArchive) || a.Who != "system" || a.ID == "" {
			return v, ErrPaused
		}
		mode = "auto_unavailable"
	}
	// Bind the complete Plan revisions on the card; only the frozen CAS fields go on the wire.
	var expected struct {
		Revision string           `json:"registry_revision_id"`
		Pointer  int64            `json:"pointer_version"`
		Groups   map[string]int64 `json:"group_pricing_revisions"`
	}
	if json.Unmarshal(plan.Revisions, &expected) != nil || expected.Revision == "" {
		return v, ErrPaused
	}
	m := map[string]any{"idempotency_key": "apply_" + p.ID, "site_instance_id": plan.Site, "proposal_id": p.ID, "plan_id": plan.ID, "plan_hash": plan.Hash, "domain": p.Domain, "execution_mode": mode, "expected_revisions": expected}
	if a != nil {
		m["approval_ref"] = a
	}
	if p.Domain == "video.cc" {
		m["video_payload"] = p.Video
	} else if p.Domain == "llm" && a != nil && p.Mode == "l2" && p.Risk == plugin.L2 {
		m["mode"] = "observe_or_l2_approved"
		m["llm_payload"] = p.LLM
	} else if p.Domain == "media.price" && a != nil && p.Mode == "l2" && p.Risk == plugin.L2 && p.Action == "update_media_price" && len(p.MediaPrice) > 0 {
		m["media_price_payload"] = p.MediaPrice
	} else {
		return v, ErrPaused
	}
	ctx, cancel := context.WithDeadline(ctx, plan.Expires)
	defer cancel()
	e = c.write(ctx, "apply", isL1, m, &v)
	return
}

func (c *Client) GetPublicationStatus(ctx context.Context, key string) (v Result, e error) {
	if key == "" || len(key) > 160 || strings.ContainsAny(key, "/\\?#") || key == "." || key == ".." || c.Site() == "" {
		return v, ErrPaused
	}
	e = c.call(ctx, root+"publications/"+url.PathEscape(key)+"?site_instance_id="+url.QueryEscape(c.Site()), nil, &v)
	return
}

func (c *Client) Rollback(ctx context.Context, id string, source Result, reason string) error {
	if source.Old == "" || source.Publication == "" || source.New != source.Publication || source.Pointer <= 0 {
		return ErrPaused
	}
	var result Result
	e := c.write(ctx, "rollback", false, map[string]any{"site_instance_id": c.Site(), "domain": "video.cc", "idempotency_key": "rb_" + id, "mode": "compensate_publication", "source_publication_id": source.Publication, "expected_current_revision_id": source.New, "expected_current_pointer_version": source.Pointer, "target_registry_revision_id": source.Old, "reason": reason}, &result)
	if e == nil && (!result.Applied || !result.Verified || result.New != source.Old || result.Pointer != source.Pointer+1) {
		return errors.New("rollback refused")
	}
	return e
}

func (c *Client) RunProbe(ctx context.Context, p Probe) (v ProbeResult, e error) {
	if p.Kind == "zero_cost_quote" && p.Budget == "" {
		p.Budget = "0"
	}
	if p.Kind != "zero_cost_quote" && (!plugin.Positive(p.Budget) ||
		p.Key == "" ||
		p.Proposal == "" ||
		p.Model == "" ||
		p.Hash == "" ||
		p.Domain != "llm" && p.Domain != "video.cc" ||
		p.Kind == "video_smoke" && p.Domain != "video.cc" ||
		p.Kind == "llm_1token" && p.Domain != "llm") {
		return v, errors.New("invalid probe")
	}
	if p.Kind != "zero_cost_quote" && p.Kind != "llm_1token" && p.Kind != "video_smoke" {
		return v, errors.New("unsupported probe")
	}
	e = c.write(ctx, "probes", false, p, &v)
	if e == nil {
		e = c.store.Mirror(p, v)
	}
	return
}

package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/google/uuid"
)

type dispatchProbe struct {
	Proposal string  `json:"proposal_id"`
	Domain   string  `json:"domain"`
	Model    string  `json:"model_id"`
	SKU      string  `json:"sku_id"`
	Hash     string  `json:"spec_hash"`
	Kind     string  `json:"probe_kind"`
	Cap      float64 `json:"budget_cap_cny"`
	Key      string  `json:"idempotency_key"`
}
type probeBudget struct {
	Daily  float64 `json:"daily"`
	Family float64 `json:"family"`
	Model  float64 `json:"model"`
}
type probeResult struct {
	ID         string      `json:"probe_id"`
	Idempotent bool        `json:"idempotent"`
	Status     string      `json:"status"`
	HTTP       int         `json:"http_status"`
	Latency    int64       `json:"latency_ms"`
	Cost       float64     `json:"actual_cost_cny"`
	Fields     []string    `json:"parsed_fields"`
	Readable   bool        `json:"archive_readable"`
	Remaining  probeBudget `json:"budget_remaining_cny"`
	Error      string      `json:"error_code"`
}
type dispatchUpstream struct {
	Domain string          `json:"domain"`
	Ref    string          `json:"account_ref"`
	Cached bool            `json:"cached"`
	At     time.Time       `json:"fetched_at"`
	Models []dispatchModel `json:"models"`
}
type dispatchModel struct {
	ID    string `json:"id"`
	Owner string `json:"owned_by"`
}

var safeDispatchModel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// A dedicated operator-selected account per domain. No client-controlled
// account identifier, endpoint, redirect, header or request body is forwarded.
func (d *DispatchRuntime) brokerAccount(ctx context.Context, domain string) (*Account, string, error) {
	env := "DISPATCH_VIDEO_ACCOUNT_ID"
	if domain == "llm" {
		env = "DISPATCH_LLM_ACCOUNT_ID"
	} else if domain != "video.cc" {
		return nil, "", invalidDispatch()
	}
	id, err := strconv.ParseInt(os.Getenv(env), 10, 64)
	unavailable := reject(503, "PROBE_ACCOUNT_UNAVAILABLE")
	if err != nil || id < 1 || d.publish == nil || d.publish.openAIGateway == nil || !runtimegate.SharedWorkAllowed() {
		return nil, "", unavailable
	}
	a, err := d.publish.accountRepo.GetByID(ctx, id)
	if err != nil || a == nil || a.ID != id || a.IsShadow() || !a.IsSchedulable() || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || a.GetCredential("api_key") == "" {
		return nil, "", unavailable
	}
	if domain == "video.cc" && !a.supportsCCVideo() {
		return nil, "", unavailable
	}
	base := strings.TrimSuffix(strings.TrimSuffix(a.GetOpenAIBaseURL(), "/"), "/v1")
	if domain == "video.cc" {
		base = CCVideoOrigin
	}
	if _, err = d.publish.openAIGateway.validateUpstreamBaseURL(base); err != nil || !strings.HasPrefix(base, "https://") {
		return nil, "", unavailable
	}
	return a, base, nil
}
func (d *DispatchRuntime) brokerHTTP(ctx context.Context, a *Account, base string, body []byte) ([]byte, int, error) {
	method, path := "GET", "/v1/models"
	if body != nil {
		method, path = "POST", "/v1/chat/completions"
	}
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(ctx))
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+a.GetCredential("api_key"))
	req.Header.Set("Content-Type", "application/json")
	proxy, err := ResolveAccountProxyURL(a)
	if err != nil {
		return nil, 0, err
	}
	resp, err := d.publish.openAIGateway.httpUpstream.Do(req, proxy, a.ID, a.Concurrency)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		return nil, resp.StatusCode, errors.New("upstream refused")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	return data, resp.StatusCode, err
}
func (d *DispatchRuntime) upstreamModels(ctx context.Context, domain, ref string) (any, error) {
	a, base, err := d.brokerAccount(ctx, domain)
	if err != nil {
		return nil, err
	}
	if ref != "acct_"+ccHash(a.ID)[:16] || ref == "" {
		return nil, reject(403, "FORBIDDEN")
	}
	key := domain + ":" + ref
	d.upstreamMu.Lock()
	cached := d.upstream[key]
	if time.Since(cached.At) < time.Minute {
		d.upstreamMu.Unlock()
		if cached.Models == nil {
			return nil, reject(429, "UPSTREAM_RATE_LIMITED")
		}
		cached.Cached = true
		return cached, nil
	}
	out := dispatchUpstream{Domain: domain, Ref: ref, At: time.Now().UTC()}
	d.upstream[key] = out
	d.upstreamMu.Unlock()
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	data, _, err := d.brokerHTTP(c, a, base, nil)
	var parsed struct {
		Data []dispatchModel `json:"data"`
	}
	if err != nil || json.Unmarshal(data, &parsed) != nil || parsed.Data == nil {
		return nil, reject(502, "UPSTREAM_UNAVAILABLE")
	}
	out.Models = []dispatchModel{}
	for _, m := range parsed.Data {
		if (safeDispatchModel.MatchString(m.ID) || domain == "llm" && dispatchLLMID.MatchString(m.ID)) && !strings.HasPrefix(strings.ToLower(m.ID), "sk-") {
			if !safeDispatchModel.MatchString(m.Owner) || strings.HasPrefix(m.Owner, "sk-") {
				m.Owner = ""
			}
			out.Models = append(out.Models, m)
		}
	}
	d.upstreamMu.Lock()
	d.upstream[key] = out
	d.upstreamMu.Unlock()
	return out, nil
}

func (b probeBudget) reserve(cost, cap float64) (probeBudget, error) {
	left := func(limit, spent float64) float64 {
		return (limit*1e8 - math.Round(spent*1e8) - math.Ceil(cost*1e8-1e-8)) / 1e8
	}
	remaining := probeBudget{left(10, b.Daily), left(3, b.Family), left(1.5, b.Model)}
	if cost < 0 || cost > cap || min(remaining.Daily, remaining.Family, remaining.Model) < 0 {
		return remaining, reject(429, "PROBE_BUDGET_EXCEEDED")
	}
	return remaining, nil
}
func (d *DispatchRuntime) reserveProbe(ctx context.Context, b dispatchProbe, family string, cost float64) (probeResult, error) {
	res := probeResult{ID: "prb_" + uuid.NewString(), Status: "pending", Fields: []string{}, Cost: cost}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()
	// A permanent row locks even the empty-ledger case and midnight rollover.
	var enabled bool
	if err = tx.QueryRowContext(ctx, `SELECT value='true' FROM settings WHERE key='dispatch_writes_enabled' FOR UPDATE`).Scan(&enabled); err != nil {
		return res, err
	}
	if !enabled {
		return res, reject(403, "DISPATCH_WRITES_DISABLED")
	}
	var raw []byte
	var hash, key string
	err = tx.QueryRowContext(ctx, `SELECT idempotency_key,request_hash,response_json FROM dispatch_probe_ledger WHERE idempotency_key=$1 OR (model_id=$2 AND sku_id=$3 AND spec_hash=$4 AND created_at>now()-interval '24 hours' AND probe_kind<>'zero_cost_quote' AND $5<>'zero_cost_quote') ORDER BY (idempotency_key=$1) DESC LIMIT 1 FOR UPDATE`, b.Key, b.Model, b.SKU, b.Hash, b.Kind).Scan(&key, &hash, &raw)
	if err == nil {
		if key == b.Key && hash != ccHash(b) {
			return res, revisionConflict()
		}
		if len(raw) == 0 || json.Unmarshal(raw, &res) != nil || res.Status == "pending" {
			return res, reject(409, "PROBE_PENDING")
		}
		res.Idempotent = true
		return res, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return res, err
	}
	var spent probeBudget
	var cooling bool
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(amount),0),COALESCE(sum(amount) FILTER(WHERE family=$1),0),COALESCE(sum(amount) FILTER(WHERE model_id=$2),0),
 (SELECT count(*)=2 AND bool_and(status='failed') AND max(finished_at)>now()-interval '24 hours' FROM (SELECT status,finished_at FROM dispatch_probe_ledger WHERE family=$1 AND probe_kind<>'zero_cost_quote' AND finished_at IS NOT NULL ORDER BY finished_at DESC LIMIT 2) last_two)
 FROM dispatch_probe_ledger WHERE created_at>=CURRENT_DATE`, family, b.Model).Scan(&spent.Daily, &spent.Family, &spent.Model, &cooling)
	if err != nil {
		return res, err
	}
	if cooling && b.Kind != "zero_cost_quote" {
		return res, reject(429, "PROBE_FAMILY_COOLDOWN")
	}
	if res.Remaining, err = spent.reserve(cost, b.Cap); err != nil {
		return res, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO dispatch_probe_ledger(probe_id,idempotency_key,request_hash,family,model_id,sku_id,spec_hash,probe_kind,amount,status) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending')`, res.ID, b.Key, ccHash(b), family, b.Model, b.SKU, b.Hash, b.Kind, cost)
	if err != nil {
		return res, err
	}
	return res, tx.Commit()
}
func (d *DispatchRuntime) probe(ctx context.Context, body []byte) (any, error) {
	var b dispatchProbe
	if decodeDispatch(body, &b) != nil || b.Proposal == "" || b.Key == "" || b.Hash == "" || b.Domain == "llm" && !dispatchLLMID.MatchString(b.Model) || b.Domain != "llm" && !dispatchID.MatchString(b.Model) || b.Cap < 0 || len(b.Key) > 160 || len(b.Hash) > 128 {
		return nil, invalidDispatch()
	}
	var cost float64
	var payload []byte
	var videoRegistry *registrySnapshot
	family := "llm"
	var err error
	if b.Domain == "video.cc" && (b.Kind == "video_smoke" || b.Kind == "zero_cost_quote") {
		r := currentRegistry()
		m, ok := r.models[b.Model]
		if !ok || !m.orderable() || m.SpecSHA256 != b.Hash {
			// Before activation only accept the exact candidate from a still-current,
			// successfully dry-run proposal. Never trust a caller-supplied cost or origin.
			var raw []byte
			if err = d.db.QueryRowContext(ctx, `SELECT response_json FROM dispatch_idempotency WHERE domain='plan' AND response_json->'Proposal'->>'proposal_id'=$1 AND created_at>now()-interval '15 minutes' ORDER BY created_at DESC LIMIT 1`, b.Proposal).Scan(&raw); err != nil {
				return nil, revisionConflict()
			}
			var plan savedDispatchPlan
			if json.Unmarshal(raw, &plan) != nil || !plan.Plan.Dry || plan.Plan.Revisions.ID != r.id || plan.Plan.Revisions.Version != r.version || plan.Proposal.Video == nil || plan.Proposal.Video.Model.ID != b.Model {
				return nil, revisionConflict()
			}
			r, err = candidateRegistry(r, plan.Proposal)
			if err != nil {
				return nil, revisionConflict()
			}
			m = r.models[b.Model]
			if !m.orderable() || m.SpecSHA256 != b.Hash {
				return nil, revisionConflict()
			}
		}
		videoRegistry = r
		if b.Kind == "zero_cost_quote" {
			a, _, e := d.brokerAccount(ctx, b.Domain)
			if e != nil || !r.allowsSKU(a, b.Model, b.SKU) {
				return nil, reject(503, "PROBE_ACCOUNT_UNAVAILABLE")
			}
		}
		if !CCVideoCatalogReady(b.SKU) {
			return nil, reject(503, "PROBE_PRICE_UNAVAILABLE")
		}
		family = m.Family
		lowest := ""
		for _, res := range registryResolutions {
			if slices.Contains(m.Resolutions, res) {
				lowest = res
				break
			}
		}
		for _, s := range r.available(m.ID, true) {
			if s.ID != b.SKU || s.Resolution != lowest || s.costUnits(m.MinSeconds) <= 0 {
				continue
			}
			if b.Kind == "video_smoke" {
				// A proposal alone cannot establish a procurement price for a paid job.
				snap, _ := currentCCVideoCatalog()
				if snap.state(s.ID) != "fresh" {
					return nil, reject(409, "PROBE_PRICE_UNAVAILABLE")
				}
				entry, ok := snap.Models[s.ID]
				if !ok {
					entry, ok = snap.Discovered[s.ID]
				}
				if !ok || ccLiveUpstreamCost(entry.ModelPrice, snap.DefaultGroupRatio) != s.UpstreamCost {
					return nil, reject(409, "PROBE_PRICE_UNAVAILABLE")
				}
				cost = float64(s.costUnits(m.MinSeconds)) / 1e8
			}
			ratio := m.Ratios[0]
			if len(s.Ratios) > 0 {
				ratio = s.Ratios[0]
			}
			plan := CCVideoPlan{LogicalModel: m.ID, ProtocolAdapter: m.ProtocolAdapter, UpstreamModel: s.ID, Resolution: lowest, Ratio: ratio, Seconds: m.MinSeconds}
			payload, err = (CCVideoRequest{Model: m.ID, Prompt: "A still blue sky", Seconds: m.MinSeconds}).body(ctx, DurableVideoJob{CCPlan: plan}, nil, "")
			break
		}
		if err != nil || len(payload) == 0 {
			return nil, invalidDispatch()
		}
	} else if b.Domain == "llm" && (b.Kind == "llm_1token" || b.Kind == "zero_cost_quote") {
		prices, e := d.settings.getCustomModelPricingMap(ctx)
		if e != nil {
			return nil, e
		}
		entry, ok := prices[strings.ToLower(b.Model)]
		if !ok || ccHash(entry) != b.Hash || b.SKU != "" && b.SKU != b.Model {
			return nil, revisionConflict()
		}
		if b.Kind == "llm_1token" {
			rate := 1.
			if entry.Currency != PricingCurrencyCNY {
				policy, e := d.settings.GetPricingCurrencySettings(ctx)
				if e != nil {
					return nil, e
				}
				rate = policy.USDToCNYRate
			}
			cost = math.Ceil((entry.InputPrice*32+entry.OutputPrice)*rate*1e8) / 1e8
			if !finitePositiveVideoCost(cost) {
				return nil, invalidDispatch()
			}
			payload, _ = json.Marshal(dispatchMap{"model": b.Model, "messages": []dispatchMap{{"role": "user", "content": "Hi"}}, "max_tokens": 1, "stream": false})
		}
	} else {
		return nil, invalidDispatch()
	}
	res, err := d.reserveProbe(ctx, b, family, cost)
	if err != nil || res.Idempotent {
		return res, err
	}
	start := time.Now()
	res.HTTP = 200
	res.Status = "dry_run_ok"
	if b.Kind != "zero_cost_quote" {
		res.Status = "failed"
		res.Error = "PROBE_FAILED"
		res.HTTP = 0
		c, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		a, base, e := d.brokerAccount(c, b.Domain)
		if e == nil && b.Kind == "llm_1token" && a.IsModelSupported(b.Model) {
			data, status, e := d.brokerHTTP(c, a, base, payload)
			res.HTTP = status
			var reply struct {
				Choices []json.RawMessage `json:"choices"`
			}
			if e == nil && json.Unmarshal(data, &reply) == nil && len(reply.Choices) > 0 {
				res.Status = "passed"
				res.Fields = []string{"choices"}
			}
		}
		if e == nil && b.Kind == "video_smoke" && CCVideoCatalogReady(b.SKU) && videoRegistry.allowsSKU(a, b.Model, b.SKU) && d.publish.openAIGateway.runSmoke(c, a, payload) {
			res.HTTP = 200
			res.Status = "passed"
			res.Readable = true
			res.Fields = []string{"task_id", "status"}
		}
		if res.Status == "passed" {
			res.Error = ""
		}
	}
	res.Latency = time.Since(start).Milliseconds()
	raw, _ := json.Marshal(res)
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err = d.db.ExecContext(finish, `UPDATE dispatch_probe_ledger SET finished_at=now(),status=$2,response_json=$3::jsonb WHERE probe_id=$1`, res.ID, res.Status, string(raw))
	return res, err
}
func (s *OpenAIGatewayService) runSmoke(ctx context.Context, a *Account, body []byte) bool {
	slot, err := s.concurrencyService.AcquireAccountSlot(ctx, a.ID, a.Concurrency)
	if err != nil || !slot.Acquired {
		return false
	}
	defer slot.ReleaseFunc()
	receipt, err := s.sendCC(ctx, a, "", body)
	if err != nil || receipt.ID == "" {
		return false
	}
	id := receipt.ID
	for {
		if receipt.Status == "SUCCEEDED" && receipt.URL != "" {
			f, e := s.downloadCCArchive(ctx, DurableVideoJob{AccountID: a.ID, NativeID: id}, a, receipt.URL)
			if e != nil {
				return false
			}
			defer func() { _ = f.Close() }()
			return f.size > 0
		}
		if receipt.Status == "FAILED" {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(5 * time.Second):
		}
		receipt, err = s.sendCC(ctx, a, id, nil)
		if err != nil {
			return false
		}
	}
}

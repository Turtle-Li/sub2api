package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
)

type dispatchMap = map[string]any
type DispatchError struct {
	Status  int
	Reason  string
	Details any
}

func (e *DispatchError) Error() string       { return e.Reason }
func reject(status int, reason string) error { return &DispatchError{status, reason, nil} }
func invalidDispatch() error                 { return reject(400, "INVALID_REQUEST") }
func revisionConflict() error                { return reject(409, "REVISION_CONFLICT") }
func decodeDispatch(raw []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) || dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return invalidDispatch()
	}
	return nil
}

type dispatchIdentity struct {
	Site     string `json:"site_instance_id"`
	Writes   bool   `json:"writes_enabled"`
	L1       bool   `json:"l1_enabled"`
	Revision string `json:"active_registry_revision"`
	Version  int64  `json:"pointer_version"`
	Now      int64  `json:"server_time_unix"`
}

func identity(ctx context.Context, q registryReader) (dispatchIdentity, error) {
	var i dispatchIdentity
	i.Now = time.Now().Unix()
	err := q.QueryRowContext(ctx, `SELECT (SELECT value FROM settings WHERE key='dispatch_site_instance_id'),
 COALESCE((SELECT value='true' FROM settings WHERE key='dispatch_writes_enabled'),false),
 COALESCE((SELECT value='true' FROM settings WHERE key='dispatch_l1_enabled'),false),active_revision_id,pointer_version FROM video_model_registry_pointer WHERE singleton`).Scan(&i.Site, &i.Writes, &i.L1, &i.Revision, &i.Version)
	if err == nil && i.Site == "" {
		err = errors.New("missing site identity")
	}
	return i, err
}

type dispatchDB interface {
	registryReader
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}
type dispatchProcess struct {
	ID         string    `json:"process_id"`
	Slot       string    `json:"slot"`
	Version    string    `json:"binary_version"`
	Capability int       `json:"registry_capability_version"`
	Seen       time.Time `json:"last_seen"`
}
type dispatchGate struct {
	OK       bool              `json:"ok"`
	Required int               `json:"required"`
	Min      int               `json:"min_online"`
	Lagging  []dispatchProcess `json:"lagging_processes"`
}

func gateFor(all []dispatchProcess, required int) dispatchGate {
	g := dispatchGate{Required: required, Min: RegistryCapability, Lagging: []dispatchProcess{}}
	for _, p := range all {
		g.Min = min(g.Min, p.Capability)
		if p.Capability < required {
			g.Lagging = append(g.Lagging, p)
		}
	}
	if len(all) == 0 {
		g.Min = 0
	}
	g.OK = required > 0 && required <= g.Min
	return g
}
func processes(ctx context.Context, q dispatchDB) ([]dispatchProcess, error) {
	rows, err := q.QueryContext(ctx, `SELECT process_id,slot,binary_version,registry_capability_version,last_seen FROM process_heartbeats WHERE last_seen>now()-interval '60 seconds' ORDER BY process_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []dispatchProcess{}
	for rows.Next() {
		var p dispatchProcess
		if err = rows.Scan(&p.ID, &p.Slot, &p.Version, &p.Capability, &p.Seen); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func capabilities(ctx context.Context, q dispatchDB) (any, error) {
	all, err := processes(ctx, q)
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for domain, env := range map[string]string{"video.cc": "DISPATCH_VIDEO_ACCOUNT_ID", "llm": "DISPATCH_LLM_ACCOUNT_ID"} {
		if id, perr := strconv.ParseInt(os.Getenv(env), 10, 64); perr == nil && id > 0 {
			refs[domain] = "acct_" + ccHash(id)[:16]
		}
	}
	return dispatchMap{"registry_capability_version": RegistryCapability, "min_online_capability_version": gateFor(all, 1).Min, "online_processes": all,
		"probe_account_refs": refs,
		"media_price":        dispatchMap{"l1_allowed": false, "mode": "l2_only"},
		"video_cc":           dispatchMap{"protocol_adapters": []string{"cc_seedance_v1", "cc_kling_v1", "cc_happywan_v1", "cc_wan_v1"}, "resolutions": registryResolutions, "ratios": ccRatios, "materials": []string{"nv", "all"}, "origins": []string{CCVideoOrigin}, "min_seconds_bound": 1, "max_seconds_bound": 120, "margin_floor_markup": CCVideoMinMarkupFloor, "margin_floor_version": CCVideoMarginFloorVersion}, "llm": dispatchMap{"l1_allowed": false, "mode": "observe_and_l2_only"}}, nil
}

type dispatchLease struct {
	Key    string `json:"lease_key"`
	Holder string `json:"holder_id"`
	TTL    int    `json:"ttl_seconds"`
}

func (d *DispatchRuntime) lease(ctx context.Context, raw []byte) (any, error) {
	var b dispatchLease
	if decodeDispatch(raw, &b) != nil || b.Key != "dispatch_leader" || b.Holder == "" || len(b.Holder) > 128 || b.TTL < 1 || b.TTL > 600 {
		return nil, invalidDispatch()
	}
	var holder string
	var expires time.Time
	var token int64
	err := d.db.QueryRowContext(ctx, `INSERT INTO dispatch_leases AS l(lease_key,holder_id,expires_at) VALUES($1,$2,now()+$3*interval '1 second')
 ON CONFLICT(lease_key) DO UPDATE SET holder_id=excluded.holder_id,expires_at=excluded.expires_at,updated_at=now(),
 fencing_token=l.fencing_token+CASE WHEN l.expires_at<=now() THEN 1 ELSE 0 END
 WHERE l.holder_id=excluded.holder_id OR l.expires_at<=now() RETURNING holder_id,expires_at,fencing_token`, b.Key, b.Holder, b.TTL).Scan(&holder, &expires, &token)
	acquired := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		err = d.db.QueryRowContext(ctx, `SELECT holder_id,expires_at,fencing_token FROM dispatch_leases WHERE lease_key=$1`, b.Key).Scan(&holder, &expires, &token)
	}
	return dispatchMap{"lease_key": b.Key, "holder_id": holder, "acquired": acquired, "expires_at": expires, "fencing_token": token}, err
}

type dispatchGroup struct {
	HybridVideoPrices       map[string]map[string]float64 `json:"hybrid_video_prices,omitempty"`
	ID                      int64
	Name                    string
	Managed, Canary         bool
	Revision                int64
	Rate, VideoRate, Factor float64
	Independent             bool
	Allow                   GroupModelAllowlist
	Cards                   []ChannelModelPricing
	Updated                 time.Time
}

func (g dispatchGroup) key(model string) string { return fmt.Sprintf("%d:%s", g.ID, model) }
func (g dispatchGroup) card(model string) *ChannelModelPricing {
	return matchGroupModelPricing(&Group{ModelPricing: g.Cards}, model)
}
func tiersOf(c *ChannelModelPricing) map[string]float64 {
	out := map[string]float64{}
	if c != nil {
		for _, t := range c.Intervals {
			if t.PerRequestPrice != nil {
				out[t.TierLabel] = *t.PerRequestPrice
			}
		}
	}
	return out
}
func dispatchGroups(ctx context.Context, q dispatchDB, lock bool) (map[int64]dispatchGroup, error) {
	query := `SELECT g.id,g.name,g.dispatch_managed,g.dispatch_canary,g.pricing_revision,g.rate_multiplier,g.video_rate_independent,COALESCE(g.video_rate_multiplier,1),
 CASE WHEN g.video_rate_independent THEN COALESCE(g.video_rate_multiplier,1) ELSE LEAST(g.rate_multiplier,(SELECT min(u.rate_multiplier) FROM user_group_rate_multipliers u WHERE u.group_id=g.id)) END,
 COALESCE(g.models_list_config,'{}'),COALESCE(g.model_pricing,'[]'),COALESCE(g.video_model_prices,'{}'),g.updated_at FROM groups g WHERE g.deleted_at IS NULL AND g.platform='openai' AND g.status='active' AND g.subscription_type='standard' AND g.allow_image_generation AND (g.dispatch_managed OR video_studio_directory_card(g) IS NOT NULL) ORDER BY g.id`
	if lock {
		query += " FOR UPDATE OF g"
	}
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	groups := map[int64]dispatchGroup{}
	for rows.Next() {
		var g dispatchGroup
		var a, c, prices []byte
		if err = rows.Scan(&g.ID, &g.Name, &g.Managed, &g.Canary, &g.Revision, &g.Rate, &g.Independent, &g.VideoRate, &g.Factor, &a, &c, &prices, &g.Updated); err != nil {
			return nil, err
		}
		if json.Unmarshal(a, &g.Allow) != nil || json.Unmarshal(c, &g.Cards) != nil || json.Unmarshal(prices, &g.HybridVideoPrices) != nil {
			return nil, errors.New("invalid group pricing")
		}
		maps.DeleteFunc(g.HybridVideoPrices, func(id string, _ map[string]float64) bool { return !IsGoodPutWanVideoModel(id) })
		groups[g.ID] = g
	}
	return groups, rows.Err()
}
func (d *DispatchRuntime) catalog(ctx context.Context, i dispatchIdentity, since string) (any, error) {
	r, err := readRegistry(ctx, d.db, i.Revision, i.Version)
	if err != nil {
		return nil, err
	}
	groups, err := dispatchGroups(ctx, d.db, false)
	if err != nil {
		return nil, err
	}
	out := []dispatchMap{}
	for _, id := range slices.Sorted(maps.Keys(groups)) {
		g := groups[id]
		cards := []dispatchMap{}
		for _, c := range g.Cards {
			for _, id := range c.Models {
				m, ok := r.models[id]
				if !ok {
					continue
				}
				owner := c.ManagedBy
				if owner == "" {
					owner = "manual"
				}
				cards = append(cards, dispatchMap{"model_id": id, "currency": c.Currency, "pricing_mode": m.PricingMode, "managed_by": owner, "pricing_revision": g.Revision, "card_revision": c.PricingRevision, "card_hash": ccHash(c), "locked_until": c.LockedUntil, "tiers": dispatchTiers(&c, m)})
			}
		}
		out = append(out, dispatchMap{"group_id": g.ID, "pricing_revision": g.Revision, "name": g.Name, "dispatch_managed": g.Managed, "dispatch_canary": g.Canary, "rate_multiplier": g.Rate, "video_rate_independent": g.Independent, "video_rate_multiplier": g.VideoRate, "min_effective_factor": g.Factor, "allowlist_enabled": g.Allow.Enabled, "allowlist_models": g.Allow.Models, "price_cards": cards, "hybrid_video_prices": g.HybridVideoPrices})
	}
	defaults, err := d.settings.GetCustomModelPricingDefaults(ctx)
	if err != nil {
		return nil, err
	}
	llm := []dispatchMap{}
	for _, c := range defaults {
		llm = append(llm, dispatchMap{"model": c.Model, "spec_hash": ccHash(c), "input_price_per_mtok": c.InputPrice * 1e6, "output_price_per_mtok": c.OutputPrice * 1e6, "updated_at": c.UpdatedAt})
	}
	media, err := dispatchMediaGroups(ctx, d.db, nil, false)
	if err != nil {
		return nil, err
	}
	views := make([]dispatchMediaGroupView, 0, len(media))
	for _, id := range slices.Sorted(maps.Keys(media)) {
		views = append(views, media[id].view())
	}
	rate, err := dispatchMediaRate(ctx, d.settings)
	if err != nil {
		return nil, err
	}
	return dispatchMap{"site_instance_id": i.Site, "registry_revision_id": r.id, "pointer_version": i.Version, "changed": since != r.id, "registry": r.payload, "video_groups": out, "llm_pricing_defaults": llm, "usd_to_cny_rate": rate, "media_groups": views}, nil
}

func (d *DispatchRuntime) Execute(ctx context.Context, op string, query url.Values, body []byte) (any, error) {
	if d == nil || d.db == nil {
		return nil, reject(503, "DISPATCH_UNAVAILABLE")
	}
	if op == "capabilities" {
		return capabilities(ctx, d.db)
	}
	if op == "lease" {
		return d.lease(ctx, body)
	}
	i, err := identity(ctx, d.db)
	if err != nil {
		return nil, err
	}
	if !i.Writes && slices.Contains([]string{"apply", "rollback", "probes"}, op) {
		return nil, reject(403, "DISPATCH_WRITES_DISABLED")
	}
	switch op {
	case "identity":
		return i, nil
	case "catalog":
		return d.catalog(ctx, i, query.Get("since"))
	case "publications":
		if site := query.Get("site_instance_id"); site != "" && site != i.Site {
			return nil, revisionConflict()
		}
		return d.publication(ctx, i.Site, query.Get("idempotency_key"))
	case "upstream-models":
		return d.upstreamModels(ctx, query.Get("domain"), query.Get("account_ref"))
	case "probes":
		return d.probe(ctx, body)
	case "plan":
		return d.plan(ctx, i, body)
	case "apply", "rollback":
		var req dispatchApply
		if decodeDispatch(body, &req) != nil {
			return nil, invalidDispatch()
		}
		// Explicit zero/empty/null guards must not select the legacy unguarded
		// rollback path. Decode presence separately to preserve old request hashes.
		if op == "rollback" && !req.compensation() {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(body, &fields); err != nil {
				return nil, invalidDispatch()
			}
			for name := range fields {
				switch strings.ToLower(name) {
				case "expected_current_revision_id", "expected_current_pointer_version", "source_publication_id":
					return nil, revisionConflict()
				}
			}
		}
		p := adminaccess.FromContext(ctx)
		permission := "dispatch.apply.video"
		if req.Domain == "media.price" {
			if op != "apply" {
				return nil, invalidDispatch()
			}
			permission = "dispatch.apply.media_price"
			if req.Execution != "l2_approved" || req.MediaPrice == nil || req.Video != nil || req.LLM != nil {
				return nil, reject(403, "FORBIDDEN")
			}
		} else if req.MediaPrice != nil {
			return nil, invalidDispatch()
		} else if req.Domain == "llm" && op == "apply" {
			permission = "dispatch.apply.llm_observe"
			if req.Execution != "l2_approved" || req.Mode != "" && req.Mode != "observe_or_l2_approved" || req.LLM == nil || req.Video != nil {
				return nil, reject(403, "FORBIDDEN")
			}
		} else if req.Domain != "video.cc" {
			return nil, invalidDispatch()
		}
		if p == nil || p.Policy.FullAccess || !slices.Contains(p.Policy.GlobalPermissions, permission) {
			return nil, reject(403, "FORBIDDEN")
		}
		if req.Site != i.Site || strings.TrimSpace(req.Key) == "" || len(req.Key) > 160 {
			return nil, invalidDispatch()
		}
		if req.Execution == "l1" && !i.L1 {
			return nil, reject(403, "DISPATCH_L1_DISABLED")
		}
		return d.apply(ctx, op, req)
	}
	return nil, invalidDispatch()
}

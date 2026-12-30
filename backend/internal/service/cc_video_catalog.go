package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"go.uber.org/zap"
)

func (a *Account) supportsCCLogicalModel(model string) bool {
	r := currentRegistry()
	return slices.ContainsFunc(r.skus[model], func(s ccSKU) bool { return r.allowsSKU(a, model, s.ID) })
}

const ccPricingLimit = 4 << 20

var ccNoReferenceVideo = regexp.MustCompile(`(?:^|[^\d])0\s*视频`)

type ccCatalogEntry struct {
	ModelPrice             float64
	SupportsReferenceVideo bool
	UpstreamUnit           string
	DescReq                bool
	DescSec                bool
}

func ccParseDescUnitFlags(description string) (hasReq, hasSec bool) {
	hasReq = strings.Contains(description, "按次") || strings.Contains(description, "/次")
	hasSec = strings.Contains(description, "按秒") || strings.Contains(description, "/秒")
	return hasReq, hasSec
}

func ccUnitFlagsConflict(unit string, hasReq, hasSec bool) bool {
	if hasReq && hasSec {
		return true
	}
	return (unit == "request" && hasSec) || (unit == "second" && hasReq)
}

func needsExplicitCCUnit(id string) bool {
	low := strings.ToLower(strings.TrimSpace(id))
	return isWanCatalogID(low) || strings.HasPrefix(low, "happywan-") || strings.HasPrefix(low, "cc-happywan-")
}

func parseCCCatalogExplicitUnit(unit, billing string, perSecond *bool) (string, bool) {
	var resolved string
	set := func(val string) bool {
		if val == "" {
			return true
		}
		if resolved != "" && resolved != val {
			return false
		}
		resolved = val
		return true
	}
	if u := strings.ToLower(strings.TrimSpace(unit)); u != "" {
		if u != "second" && u != "request" {
			return "", true
		}
		if !set(u) {
			return "", true
		}
	}
	if b := strings.ToLower(strings.TrimSpace(billing)); b != "" {
		switch b {
		case "per_second":
			if !set("second") {
				return "", true
			}
		case "per_request":
			if !set("request") {
				return "", true
			}
		default:
			return "", true
		}
	}
	if perSecond != nil {
		v := "request"
		if *perSecond {
			v = "second"
		}
		if !set(v) {
			return "", true
		}
	}
	return resolved, false
}

// ccSKUUnitAcceptable checks whether an upstream catalog entry's billing unit
// agrees with the registered SKU. Any explicit mismatch or description unit
// contradiction is rejected for all families; HappyWan and Wan additionally fail closed
// when all structured unit fields (per_second_billing, upstream_unit,
// billing_granularity) are missing.
func ccSKUUnitAcceptable(family string, sku ccSKU, entry ccCatalogEntry) bool {
	if ccUnitFlagsConflict(sku.UpstreamUnit, entry.DescReq, entry.DescSec) {
		return false
	}
	if entry.UpstreamUnit != "" {
		if ccUnitFlagsConflict(entry.UpstreamUnit, entry.DescReq, entry.DescSec) {
			return false
		}
		return entry.UpstreamUnit == sku.UpstreamUnit
	}
	return family != "happywan" && family != "wan"
}

// ccCatalogSnapshot holds the latest verified read-only snapshot from api.meaicc.com/api/pricing.
// It filters out delisted upstream SKUs, refreshes real-time upstream procurement costs
// (including default group_ratio), and enforces live "0 视频" capability restrictions for
// internal least-cost routing without altering user-facing per-second tariffs.
type ccCatalogSnapshot struct {
	Conflicts         map[string]bool
	NoRefVideo        map[string]bool
	UnitEvidence      map[string]ccCatalogEntry
	SyncedAt          time.Time
	DefaultGroupRatio float64
	Models            map[string]ccCatalogEntry
	Discovered        map[string]ccCatalogEntry
	ActiveSKUs        map[string][]ccSKU
	RemovedSKUs       map[string][]string
	NewSeedance       []string
	RawItemCount      int
	// Preserve the last non-anomalous cost so an unchanged abnormal price
	// does not appear recovered on the very next refresh.
	priceAlerts map[string]float64
}

var ErrCCCatalogUnavailable = errors.New("视频报价暂不可用，本次未提交，请稍后重试")
var ccCatalogTTL = 30 * time.Minute

func (s *ccCatalogSnapshot) state(sku string) string {
	if s == nil || s.SyncedAt.IsZero() {
		return "uninitialized"
	}
	if age := time.Since(s.SyncedAt); age < 0 || age >= ccCatalogTTL {
		return "stale"
	}
	if s.Conflicts[sku] {
		return "conflicting"
	}
	return "fresh"
}

func CCVideoCatalogReady(sku string) bool {
	ccVideoCatalog.RLock()
	defer ccVideoCatalog.RUnlock()
	return ccVideoCatalog.snapshot.state(sku) == "fresh"
}

// Only failing a particular tier's complete procurement set is a catalogue
// outage. A healthy fallback remains usable even if one price conflicts.
func CCVideoCatalogUnavailable(model, size string, video bool) bool {
	r := currentRegistry()
	m := r.models[model]
	if !m.orderable() {
		return false
	}
	snap, _ := currentCCVideoCatalog()
	if snap.state("") != "fresh" {
		return true
	}
	if len(snap.Conflicts) == 0 && !slices.ContainsFunc(r.skus[model], func(s ccSKU) bool {
		entry, ok := snap.Models[s.ID]
		if !ok {
			entry, ok = snap.Discovered[s.ID]
		}
		return ok && !ccSKUUnitAcceptable(m.Family, s, entry)
	}) {
		return false
	}
	res, ratio := m.canvas(size)
	matches := func(s ccSKU) bool { return s.matchesCanvas(res, ratio, video) }
	return !slices.ContainsFunc(r.available(model, true), matches) && slices.ContainsFunc(r.skus[model], func(s ccSKU) bool {
		if !matches(s) {
			return false
		}
		if snap.Conflicts[s.ID] {
			return true
		}
		entry, ok := snap.Models[s.ID]
		if !ok {
			entry, ok = snap.Discovered[s.ID]
		}
		return ok && !ccSKUUnitAcceptable(m.Family, s, entry)
	})
}

// NormalizeCCOffer is the procurement contract, independent of account and retail tariffs.
func NormalizeCCOffer(price, ratio float64, groups []string, description string) (cost float64, material string, eligible bool) {
	if !slices.Contains(groups, "default") {
		return 0, "", false
	}
	cost = ccLiveUpstreamCost(price, ratio)
	if cost <= 0 {
		return 0, "", false
	}
	material = "all"
	if ccNoReferenceVideo.MatchString(description) {
		material = "nv"
	}
	return cost, material, true
}

func isSeedanceCatalogName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if toleratedUnknownVideoModel.MatchString(strings.TrimPrefix(low, "cc-")) {
		return true
	}
	for _, m := range currentRegistry().models {
		if strings.Contains(low, m.Family) {
			return true
		}
	}
	return isWanCatalogID(low) || strings.Contains(low, "sd2") || strings.Contains(low, "sd-2") || strings.Contains(low, "seedance") || strings.Contains(low, "kling") || strings.Contains(low, "happywan")
}

func ccLiveUpstreamCost(price, ratio float64) float64 {
	if !finitePositiveVideoCost(price) || !finitePositiveVideoCost(ratio) {
		return 0
	}
	v := ccDecimal(price)
	v.Mul(v, ccDecimal(ratio))
	out, err := strconv.ParseFloat(v.FloatString(6), 64)
	if err != nil || !finitePositiveVideoCost(out) {
		return 0
	}
	return out
}

func parseCCVideoPricingResponse(r io.Reader) (*ccCatalogSnapshot, error) {
	snap, _, err := parseCCVideoPricingResponseWithEvidence(r)
	return snap, err
}

// parseCCVideoPricingResponseWithEvidence parses the upstream catalog. When the
// outer envelope has valid success=true and a positive default group_ratio, but
// cannot be accepted as a complete replacement (e.g. a malformed unrelated row
// or zero active registered SKUs), it still returns the collected evidence
// snapshot so callers can immediately isolate stale prices invalidated by a
// confirmed ratio increase, price hike, or unit drift.
func parseCCVideoPricingResponseWithEvidence(r io.Reader) (*ccCatalogSnapshot, *ccCatalogSnapshot, error) {
	b, err := io.ReadAll(io.LimitReader(r, ccPricingLimit+1))
	if err != nil {
		return nil, nil, err
	}
	if len(b) > ccPricingLimit {
		return nil, nil, errors.New("oversized CC pricing response")
	}
	// model_availability also lists historical SKUs. Only data is authoritative.
	// Decode group_ratio, data array, and each row's fields independently so
	// malformed group ratios (including default:null / default:"bad" / unrelated
	// group errors) or malformed price/description fields never discard confirmed
	// default ratio increases, price hikes, unit drifts, or "0视频" capability
	// downgrades.
	var payload struct {
		Success    bool            `json:"success"`
		GroupRatio json.RawMessage `json:"group_ratio"`
		Data       json.RawMessage `json:"data"`
	}
	if json.Unmarshal(b, &payload) != nil || !payload.Success {
		return nil, nil, errors.New("invalid CC pricing response")
	}
	ratio := 1.0
	validRatio := true
	var payloadParseErr error
	if trimmedGR := strings.TrimSpace(string(payload.GroupRatio)); trimmedGR != "" {
		var groupRatios map[string]json.RawMessage
		if trimmedGR == "null" || json.Unmarshal(payload.GroupRatio, &groupRatios) != nil {
			validRatio = false
			ratio = 0
			payloadParseErr = errors.New("invalid CC default group ratio")
		} else {
			if rawDefault, ok := groupRatios["default"]; ok {
				trimmedDef := strings.TrimSpace(string(rawDefault))
				var parsedRatio float64
				if trimmedDef == "" || trimmedDef == "null" || json.Unmarshal(rawDefault, &parsedRatio) != nil || !finitePositiveVideoCost(parsedRatio) {
					validRatio = false
					ratio = 0
					payloadParseErr = errors.New("invalid CC default group ratio")
				} else {
					ratio = parsedRatio
				}
			}
			for grp, rawVal := range groupRatios {
				if grp == "default" {
					continue
				}
				var ignored float64
				if json.Unmarshal(rawVal, &ignored) != nil {
					if payloadParseErr == nil {
						payloadParseErr = errors.New("invalid CC pricing response")
					}
					break
				}
			}
		}
	}
	var rawRows []json.RawMessage
	if trimmedData := strings.TrimSpace(string(payload.Data)); trimmedData != "" && trimmedData != "null" {
		if json.Unmarshal(payload.Data, &rawRows) != nil && payloadParseErr == nil {
			payloadParseErr = errors.New("invalid CC pricing response")
		}
	}
	registry := currentRegistry()
	known := make(map[string]bool, 32)
	knownUnits := make(map[string]string, 32)
	for _, list := range registry.skus {
		for _, sku := range list {
			known[sku.ID] = true
			if sku.UpstreamUnit != "" {
				knownUnits[sku.ID] = sku.UpstreamUnit
			}
		}
	}
	snapshot := &ccCatalogSnapshot{
		Conflicts:         make(map[string]bool),
		NoRefVideo:        make(map[string]bool),
		UnitEvidence:      make(map[string]ccCatalogEntry),
		SyncedAt:          time.Now().UTC(),
		DefaultGroupRatio: ratio,
		Models:            make(map[string]ccCatalogEntry),
		Discovered:        make(map[string]ccCatalogEntry),
		ActiveSKUs:        make(map[string][]ccSKU, len(registry.skus)),
		RemovedSKUs:       make(map[string][]string, len(registry.skus)),
		RawItemCount:      len(rawRows),
	}
	type ccPricingRow struct {
		NameRaw      json.RawMessage `json:"model_name"`
		PriceRaw     json.RawMessage `json:"model_price"`
		GroupsRaw    json.RawMessage `json:"enable_groups"`
		DescRaw      json.RawMessage `json:"description"`
		UnitRaw      json.RawMessage `json:"upstream_unit"`
		BillingRaw   json.RawMessage `json:"billing_granularity"`
		PerSecondRaw json.RawMessage `json:"per_second_billing"`
	}
	parseOptString := func(raw json.RawMessage) (string, bool) {
		s := strings.TrimSpace(string(raw))
		if s == "" || s == "null" {
			return "", false
		}
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return "", true
		}
		return v, false
	}
	parseOptFloat := func(raw json.RawMessage) (float64, bool) {
		s := strings.TrimSpace(string(raw))
		if s == "" || s == "null" {
			return 0, false
		}
		var v float64
		if json.Unmarshal(raw, &v) != nil {
			return 0, true
		}
		return v, false
	}
	parseOptStringSlice := func(raw json.RawMessage) ([]string, bool) {
		s := strings.TrimSpace(string(raw))
		if s == "" || s == "null" {
			return nil, false
		}
		var v []string
		if json.Unmarshal(raw, &v) != nil {
			return nil, true
		}
		return v, false
	}
	parseOptBool := func(raw json.RawMessage) (*bool, bool) {
		s := strings.TrimSpace(string(raw))
		if s == "" || s == "null" {
			return nil, false
		}
		var v bool
		if json.Unmarshal(raw, &v) != nil {
			return nil, true
		}
		return &v, false
	}
	discovered := make(map[string]struct{})
	rowParseErr := payloadParseErr
	for _, rawRow := range rawRows {
		var row ccPricingRow
		if err := json.Unmarshal(rawRow, &row); err != nil {
			if rowParseErr == nil {
				rowParseErr = errors.New("invalid CC pricing response")
			}
			continue
		}
		rawName, badName := parseOptString(row.NameRaw)
		price, badPrice := parseOptFloat(row.PriceRaw)
		groups, badGroups := parseOptStringSlice(row.GroupsRaw)
		desc, badDesc := parseOptString(row.DescRaw)
		if badName || badPrice || badGroups || badDesc {
			if rowParseErr == nil {
				rowParseErr = errors.New("invalid CC pricing response")
			}
		}
		if badName {
			continue
		}
		name := strings.TrimSpace(rawName)
		if name == "" || snapshot.Conflicts[name] {
			continue
		}
		isTracked := known[name] || isSeedanceCatalogName(name)
		// If enable_groups is validly parsed and excludes "default", this row does
		// not belong to our default procurement group.
		if !badGroups && !slices.Contains(groups, "default") {
			continue
		}
		if !isTracked {
			continue
		}
		entries := snapshot.Models
		if !known[name] {
			entries = snapshot.Discovered
		}
		markConflict := func() {
			snapshot.Conflicts[name] = true
			delete(entries, name)
			delete(discovered, name)
			delete(snapshot.NoRefVideo, name)
			delete(snapshot.UnitEvidence, name)
		}
		unitStr, badUnit := parseOptString(row.UnitRaw)
		billingStr, badBilling := parseOptString(row.BillingRaw)
		perSecondVal, badPerSecond := parseOptBool(row.PerSecondRaw)
		if badUnit || badBilling || badPerSecond {
			markConflict()
			continue
		}
		explicitUnit, unitConflict := parseCCCatalogExplicitUnit(unitStr, billingStr, perSecondVal)
		descReq, descSec := ccParseDescUnitFlags(desc)
		regUnit := knownUnits[name]
		if unitConflict ||
			ccUnitFlagsConflict(explicitUnit, descReq, descSec) ||
			(needsExplicitCCUnit(name) && explicitUnit == "") ||
			(regUnit != "" && (ccUnitFlagsConflict(regUnit, descReq, descSec) || (explicitUnit != "" && explicitUnit != regUnit))) {
			markConflict()
			continue
		}
		// Malformed description or enable_groups on a tracked default-eligible SKU
		// makes capability ("0 视频") / unit / group eligibility untrustworthy while
		// still carrying a real row for this SKU -> isolate this SKU immediately.
		if badDesc || (badGroups && !badPrice && finitePositiveVideoCost(price)) {
			markConflict()
			continue
		}
		if badGroups {
			continue
		}
		// Extract price-independent unit and "0视频" capability-degradation evidence
		// for tracked default-group SKUs whenever the row cannot form a valid
		// positive procurement cost (bad default ratio, bad price type, null/missing,
		// zero, negative, or sub-precision positive price).
		if !validRatio || badPrice || ccLiveUpstreamCost(price, ratio) <= 0 {
			if ccNoReferenceVideo.MatchString(desc) {
				if prev, exists := entries[name]; exists && prev.SupportsReferenceVideo {
					markConflict()
					continue
				}
				snapshot.NoRefVideo[name] = true
			}
			ev := ccCatalogEntry{
				UpstreamUnit: explicitUnit,
				DescReq:      descReq,
				DescSec:      descSec,
			}
			if prev, exists := entries[name]; exists {
				mergedReq := prev.DescReq || ev.DescReq
				mergedSec := prev.DescSec || ev.DescSec
				if prev.UpstreamUnit != ev.UpstreamUnit ||
					ccUnitFlagsConflict(prev.UpstreamUnit, mergedReq, mergedSec) ||
					ccUnitFlagsConflict(ev.UpstreamUnit, mergedReq, mergedSec) ||
					(regUnit != "" && ccUnitFlagsConflict(regUnit, mergedReq, mergedSec)) {
					markConflict()
					continue
				}
			}
			if prevEv, exists := snapshot.UnitEvidence[name]; exists {
				mergedReq := prevEv.DescReq || ev.DescReq
				mergedSec := prevEv.DescSec || ev.DescSec
				if prevEv.UpstreamUnit != ev.UpstreamUnit ||
					ccUnitFlagsConflict(prevEv.UpstreamUnit, mergedReq, mergedSec) ||
					ccUnitFlagsConflict(ev.UpstreamUnit, mergedReq, mergedSec) ||
					(regUnit != "" && ccUnitFlagsConflict(regUnit, mergedReq, mergedSec)) {
					markConflict()
					continue
				}
				ev.DescReq = mergedReq
				ev.DescSec = mergedSec
			}
			snapshot.UnitEvidence[name] = ev
			continue
		}
		cost, material, eligible := NormalizeCCOffer(price, ratio, groups, desc)
		if !eligible {
			continue
		}
		if material == "all" && snapshot.NoRefVideo[name] {
			markConflict()
			continue
		}
		if !known[name] {
			discovered[name] = struct{}{}
		}
		entry := ccCatalogEntry{
			ModelPrice:             price,
			SupportsReferenceVideo: material == "all",
			UpstreamUnit:           explicitUnit,
			DescReq:                descReq,
			DescSec:                descSec,
		}
		if prevEv, exists := snapshot.UnitEvidence[name]; exists {
			mergedReq := prevEv.DescReq || entry.DescReq
			mergedSec := prevEv.DescSec || entry.DescSec
			if prevEv.UpstreamUnit != entry.UpstreamUnit ||
				ccUnitFlagsConflict(prevEv.UpstreamUnit, mergedReq, mergedSec) ||
				ccUnitFlagsConflict(entry.UpstreamUnit, mergedReq, mergedSec) ||
				(regUnit != "" && ccUnitFlagsConflict(regUnit, mergedReq, mergedSec)) {
				markConflict()
				continue
			}
			entry.DescReq = mergedReq
			entry.DescSec = mergedSec
		}
		if prev, exists := entries[name]; exists {
			mergedReq := prev.DescReq || entry.DescReq
			mergedSec := prev.DescSec || entry.DescSec
			if ccLiveUpstreamCost(prev.ModelPrice, ratio) != cost ||
				prev.SupportsReferenceVideo != entry.SupportsReferenceVideo ||
				prev.UpstreamUnit != entry.UpstreamUnit ||
				ccUnitFlagsConflict(prev.UpstreamUnit, mergedReq, mergedSec) ||
				ccUnitFlagsConflict(entry.UpstreamUnit, mergedReq, mergedSec) ||
				(regUnit != "" && ccUnitFlagsConflict(regUnit, mergedReq, mergedSec)) {
				markConflict()
				continue
			}
			entry.DescReq = mergedReq
			entry.DescSec = mergedSec
		}
		entries[name] = entry
	}
	for model, baseline := range registry.skus {
		family := registry.models[model].Family
		active := make([]ccSKU, 0, len(baseline))
		var removed []string
		for _, sku := range baseline {
			entry, online := snapshot.Models[sku.ID]
			if online && !ccSKUUnitAcceptable(family, sku, entry) {
				// Mark drifted or unit-unverified SKU as conflicting even if it is
				// currently archived, so re-activating it under a retained snapshot
				// can never reopen stale pricing.
				snapshot.Conflicts[sku.ID] = true
				delete(snapshot.Models, sku.ID)
				online = false
			}
			if sku.Status == "archived" {
				continue
			}
			if !online {
				removed = append(removed, sku.ID)
				continue
			}
			cost := ccLiveUpstreamCost(entry.ModelPrice, ratio)
			if cost <= 0 {
				removed = append(removed, sku.ID)
				continue
			}
			updated := sku
			updated.UpstreamCost = cost
			if !entry.SupportsReferenceVideo {
				updated.Material = "nv"
			}
			active = append(active, updated)
		}
		snapshot.ActiveSKUs[model] = active
		if len(removed) > 0 {
			snapshot.RemovedSKUs[model] = removed
		}
	}
	if rowParseErr != nil {
		return nil, snapshot, rowParseErr
	}
	if len(snapshot.Models) == 0 && !slices.ContainsFunc(slices.Collect(maps.Keys(snapshot.Conflicts)), func(id string) bool { return known[id] }) {
		return nil, snapshot, errors.New("no active CC video models")
	}
	for name := range discovered {
		snapshot.NewSeedance = append(snapshot.NewSeedance, name)
	}
	slices.Sort(snapshot.NewSeedance)
	return snapshot, nil, nil
}

// Snapshots are immutable once published. Cooldowns survive catalog replacement.
var ccVideoCatalog = struct {
	sync.RWMutex
	snapshot      *ccCatalogSnapshot
	pendingLoss   map[string]bool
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

// No static fallback for quotes, holds, probes or dispatch.
func ccCatalogSKUs(model string) []ccSKU {
	return currentRegistry().available(model, false)
}
func ccActiveSKUs(model string) []ccSKU { return currentRegistry().available(model, true) }
func (r *registrySnapshot) available(model string, schedule bool) []ccSKU {
	model = r.backingID(model)
	if !r.models[model].orderable() {
		return nil
	}
	snap, cooldown := currentCCVideoCatalog()
	if snap.state("") != "fresh" {
		return nil
	}
	var active []ccSKU
	for _, s := range r.skus[model] {
		if s.Status != "active" && s.Status != "canary" || schedule && time.Now().Before(cooldown[s.ID]) {
			continue
		}
		if snap.Conflicts[s.ID] {
			continue
		}
		regSKU := s
		entry, ok := snap.Models[s.ID]
		if !ok {
			entry, ok = snap.Discovered[s.ID]
		}
		if ok {
			if !ccSKUUnitAcceptable(r.models[model].Family, s, entry) {
				continue
			}
			s.UpstreamCost = ccLiveUpstreamCost(entry.ModelPrice, snap.DefaultGroupRatio)
			if !entry.SupportsReferenceVideo {
				s.Material = "nv"
			}
		} else if live, known := snap.ActiveSKUs[model]; known {
			i := slices.IndexFunc(live, func(x ccSKU) bool { return x.ID == s.ID })
			if i < 0 {
				continue
			}
			s.UpstreamCost = live[i].UpstreamCost
			if live[i].Material == "nv" {
				s.Material = "nv"
			}
		} else {
			continue
		}
		if !finitePositiveVideoCost(s.UpstreamCost) {
			continue
		}
		if oldAlertBase, quarantine := snap.priceAlerts[s.ID]; quarantine {
			// Only lift a prior price_anomaly quarantine when the candidate/active registry
			// has explicitly updated the SKU's baseline & registered cost to match live cost.
			if !ccPriceAnomalyClearedByRegistry(regSKU, s.UpstreamCost, oldAlertBase) {
				continue
			}
		}
		if !ccPriceAnomaly(s, 0) {
			active = append(active, s)
		}
	}
	return active
}

func CCVideoUpstreamStatus(model string) (delisted, coolingDown bool) {
	registry := currentRegistry()
	spec, known := registry.models[model]
	if !known || spec.Status == "draft" {
		return false, false
	}
	if !spec.orderable() {
		return true, false
	}
	snap, cooldown := currentCCVideoCatalog()
	list := registry.skus[model]
	if snap != nil {
		list = snap.ActiveSKUs[model]
		if len(list) == 0 {
			return true, false
		}
	}
	now := time.Now()
	return false, len(list) > 0 && !slices.ContainsFunc(list, func(s ccSKU) bool { return !now.Before(cooldown[s.ID]) })
}

func CCVideoTierUpstreamDelisted(model, size string) (resolution string, availableResolutions []string, delisted bool) {
	resolution, _ = ccCanvas(model, size)
	if resolution == "" {
		return "", nil, false
	}
	active := ccActiveSKUs(model)
	for _, tier := range currentRegistry().models[model].Resolutions {
		if slices.ContainsFunc(active, func(s ccSKU) bool { return s.Resolution == tier }) {
			availableResolutions = append(availableResolutions, tier)
		}
	}
	return resolution, availableResolutions, !slices.Contains(availableResolutions, resolution)
}

func CCVideoSuggestedAlternatives(requestedModel string, available []VideoStudioModel) []string {
	family, _, _ := strings.Cut(requestedModel, "-")
	preferred, other := []string{}, []string{}
	seen := map[string]bool{requestedModel: true, "": true}
	for _, m := range available {
		if seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		if IsCCVideoModel(m.ID) {
			// Display-only suggestions use the caller's authorized list on cold start.
			if CCVideoCatalogReady("") && len(ccActiveSKUs(m.ID)) == 0 {
				continue
			}
			if strings.HasPrefix(m.ID, family+"-") {
				preferred = append(preferred, m.ID)
				continue
			}
		}
		other = append(other, m.ID)
	}
	return append(preferred, other...)
}

// mergeStaleIsolationConflicts computes every SKU that MUST be isolated in the
// retained snapshot based on confirmed evidence in next (ratio hike, price
// increase, price anomaly alert, unit drift/missing structured unit, description
// contradiction, or reference-video degradation across both registered and
// Discovered SKUs).
func mergeStaleIsolationConflicts(prev, next *ccCatalogSnapshot) (map[string]bool, map[string]float64) {
	mergedConflicts := make(map[string]bool)
	maps.Copy(mergedConflicts, next.Conflicts)
	nextAlerts := next.priceAlerts
	if nextAlerts == nil {
		nextAlerts = ccPriceAlerts(prev, next)
	}
	for id := range nextAlerts {
		mergedConflicts[id] = true
	}
	reg := currentRegistry()
	// If the upstream default procurement multiplier increased, EVERY cached
	// price in the retained snapshot (Models, Discovered, ActiveSKUs, and any
	// newly activated registry SKU) is now stale and too low: isolate all of
	// them until the new snapshot is confirmed.
	if next.DefaultGroupRatio > prev.DefaultGroupRatio+1e-12 {
		for id := range prev.Models {
			mergedConflicts[id] = true
		}
		for id := range prev.Discovered {
			mergedConflicts[id] = true
		}
		for _, list := range prev.ActiveSKUs {
			for _, sku := range list {
				mergedConflicts[sku.ID] = true
			}
		}
		for _, list := range reg.skus {
			for _, sku := range list {
				mergedConflicts[sku.ID] = true
			}
		}
	}
	lookupPrev := func(model, id string) (prevCost float64, prevAll bool, prevEntry ccCatalogEntry, hasEntry bool, found bool) {
		if e, ok := prev.Models[id]; ok {
			return ccLiveUpstreamCost(e.ModelPrice, prev.DefaultGroupRatio), e.SupportsReferenceVideo, e, true, true
		}
		if e, ok := prev.Discovered[id]; ok {
			return ccLiveUpstreamCost(e.ModelPrice, prev.DefaultGroupRatio), e.SupportsReferenceVideo, e, true, true
		}
		if prevList, ok := prev.ActiveSKUs[model]; ok {
			if idx := slices.IndexFunc(prevList, func(x ccSKU) bool { return x.ID == id }); idx >= 0 {
				return prevList[idx].UpstreamCost, prevList[idx].Material == "all", ccCatalogEntry{}, false, true
			}
		}
		return 0, false, ccCatalogEntry{}, false, false
	}
	registeredIDs := make(map[string]bool, 32)
	// Evaluate ALL registered SKUs regardless of current status (active, canary,
	// disabled, or archived): procurement anomaly isolation must be decoupled
	// from sellability so restoring an archived SKU under a retained snapshot
	// can never reopen an already-invalidated lower cost or drifted unit.
	for model, list := range reg.skus {
		family := reg.models[model].Family
		for _, sku := range list {
			registeredIDs[sku.ID] = true
			entry, ok := next.Models[sku.ID]
			if !ok {
				entry, ok = next.Discovered[sku.ID]
			}
			if !ok {
				continue
			}
			if !ccSKUUnitAcceptable(family, sku, entry) {
				mergedConflicts[sku.ID] = true
				continue
			}
			nextCost := ccLiveUpstreamCost(entry.ModelPrice, next.DefaultGroupRatio)
			if prevCost, prevAll, prevEntry, hasEntry, hadPrev := lookupPrev(model, sku.ID); hadPrev {
				if (prevCost > 0 && nextCost > prevCost+1e-8) || (prevAll && !entry.SupportsReferenceVideo) {
					mergedConflicts[sku.ID] = true
					continue
				}
				if hasEntry {
					mergedReq := prevEntry.DescReq || entry.DescReq
					mergedSec := prevEntry.DescSec || entry.DescSec
					explicitUnitFlipped := prevEntry.UpstreamUnit != "" && entry.UpstreamUnit != "" && prevEntry.UpstreamUnit != entry.UpstreamUnit
					descConflict := ccUnitFlagsConflict(sku.UpstreamUnit, mergedReq, mergedSec) ||
						ccUnitFlagsConflict(prevEntry.UpstreamUnit, mergedReq, mergedSec) ||
						ccUnitFlagsConflict(entry.UpstreamUnit, mergedReq, mergedSec)
					if explicitUnitFlipped || descConflict {
						mergedConflicts[sku.ID] = true
					}
				}
			}
		}
	}
	// Also compare every non-registered entry across consecutive snapshots
	// (covering both next.Discovered and any residual next.Models entry) so a SKU
	// that drifts units, drops HappyWan structured unit, contradicts descriptions,
	// hikes cost, or loses reference-video support BEFORE registry activation is
	// already isolated if the registry activates it under the retained snapshot.
	compareUnregistered := func(id string, entry ccCatalogEntry) {
		if registeredIDs[id] {
			return
		}
		if needsExplicitCCUnit(id) && entry.UpstreamUnit == "" {
			mergedConflicts[id] = true
			return
		}
		if ccUnitFlagsConflict(entry.UpstreamUnit, entry.DescReq, entry.DescSec) {
			mergedConflicts[id] = true
			return
		}
		prevEntry, hadPrev := prev.Discovered[id]
		if !hadPrev {
			prevEntry, hadPrev = prev.Models[id]
		}
		if hadPrev {
			nextCost := ccLiveUpstreamCost(entry.ModelPrice, next.DefaultGroupRatio)
			prevCost := ccLiveUpstreamCost(prevEntry.ModelPrice, prev.DefaultGroupRatio)
			unitChanged := entry.UpstreamUnit != prevEntry.UpstreamUnit
			mergedReq := prevEntry.DescReq || entry.DescReq
			mergedSec := prevEntry.DescSec || entry.DescSec
			descConflict := ccUnitFlagsConflict(prevEntry.UpstreamUnit, mergedReq, mergedSec) || ccUnitFlagsConflict(entry.UpstreamUnit, mergedReq, mergedSec)
			if unitChanged || descConflict || (prevCost > 0 && nextCost > prevCost+1e-8) || (prevEntry.SupportsReferenceVideo && !entry.SupportsReferenceVideo) {
				mergedConflicts[id] = true
			}
		}
	}
	for id, entry := range next.Discovered {
		compareUnregistered(id, entry)
	}
	for id, entry := range next.Models {
		compareUnregistered(id, entry)
	}
	// Apply price-independent "0视频" capability-degradation evidence collected
	// from rows whose price or group_ratio could not be parsed.
	prevHasRefVideo := func(id string) bool {
		if e, ok := prev.Models[id]; ok {
			return e.SupportsReferenceVideo
		}
		if e, ok := prev.Discovered[id]; ok {
			return e.SupportsReferenceVideo
		}
		for _, list := range prev.ActiveSKUs {
			if idx := slices.IndexFunc(list, func(x ccSKU) bool { return x.ID == id }); idx >= 0 {
				return list[idx].Material == "all"
			}
		}
		return false
	}
	for id := range next.NoRefVideo {
		if prevHasRefVideo(id) {
			mergedConflicts[id] = true
		}
	}
	// Apply price-independent unit/description evidence from rows whose price or
	// group_ratio could not be parsed, covering both registered and Discovered SKUs.
	regByID := make(map[string]struct {
		family string
		sku    ccSKU
	}, 32)
	for model, list := range reg.skus {
		fam := reg.models[model].Family
		for _, sku := range list {
			regByID[sku.ID] = struct {
				family string
				sku    ccSKU
			}{family: fam, sku: sku}
		}
	}
	for id, ev := range next.UnitEvidence {
		if info, isReg := regByID[id]; isReg {
			if !ccSKUUnitAcceptable(info.family, info.sku, ev) {
				mergedConflicts[id] = true
				continue
			}
			prevEntry, hasPrev := prev.Models[id]
			if !hasPrev {
				prevEntry, hasPrev = prev.Discovered[id]
			}
			if hasPrev {
				mergedReq := prevEntry.DescReq || ev.DescReq
				mergedSec := prevEntry.DescSec || ev.DescSec
				explicitUnitFlipped := prevEntry.UpstreamUnit != "" && ev.UpstreamUnit != "" && prevEntry.UpstreamUnit != ev.UpstreamUnit
				descConflict := ccUnitFlagsConflict(info.sku.UpstreamUnit, mergedReq, mergedSec) ||
					ccUnitFlagsConflict(prevEntry.UpstreamUnit, mergedReq, mergedSec) ||
					ccUnitFlagsConflict(ev.UpstreamUnit, mergedReq, mergedSec)
				if explicitUnitFlipped || descConflict {
					mergedConflicts[id] = true
				}
			}
			continue
		}
		if needsExplicitCCUnit(id) && ev.UpstreamUnit == "" {
			mergedConflicts[id] = true
			continue
		}
		if ccUnitFlagsConflict(ev.UpstreamUnit, ev.DescReq, ev.DescSec) {
			mergedConflicts[id] = true
			continue
		}
		prevEntry, hasPrev := prev.Discovered[id]
		if !hasPrev {
			prevEntry, hasPrev = prev.Models[id]
		}
		if hasPrev {
			unitChanged := ev.UpstreamUnit != prevEntry.UpstreamUnit
			mergedReq := prevEntry.DescReq || ev.DescReq
			mergedSec := prevEntry.DescSec || ev.DescSec
			descConflict := ccUnitFlagsConflict(prevEntry.UpstreamUnit, mergedReq, mergedSec) || ccUnitFlagsConflict(ev.UpstreamUnit, mergedReq, mergedSec)
			if unitChanged || descConflict {
				mergedConflicts[id] = true
			}
		}
	}
	return mergedConflicts, nextAlerts
}

func isolateStaleCCVideoPrices(evidence *ccCatalogSnapshot) {
	if evidence == nil {
		return
	}
	ccVideoCatalog.Lock()
	defer ccVideoCatalog.Unlock()
	prev := ccVideoCatalog.snapshot
	if prev == nil {
		return
	}
	mergedConflicts, nextAlerts := mergeStaleIsolationConflicts(prev, evidence)
	if len(mergedConflicts) == 0 && len(nextAlerts) == 0 {
		return
	}
	retained := *prev
	retained.Conflicts = make(map[string]bool)
	maps.Copy(retained.Conflicts, prev.Conflicts)
	maps.Copy(retained.Conflicts, mergedConflicts)
	if len(nextAlerts) > 0 || len(prev.priceAlerts) > 0 {
		retained.priceAlerts = make(map[string]float64)
		maps.Copy(retained.priceAlerts, prev.priceAlerts)
		maps.Copy(retained.priceAlerts, nextAlerts)
	}
	ccVideoCatalog.snapshot = &retained
}

func applyCCVideoCatalogSnapshot(next *ccCatalogSnapshot) {
	if next == nil {
		return
	}
	ccVideoCatalog.Lock()
	prev := ccVideoCatalog.snapshot
	if prev != nil {
		lost := make(map[string]bool)
		for id := range prev.Models {
			if _, ok := next.Models[id]; !ok && !next.Conflicts[id] {
				lost[id] = true
			}
		}
		if 2*len(lost) > len(prev.Models) && !maps.Equal(lost, ccVideoCatalog.pendingLoss) {
			ccVideoCatalog.pendingLoss = lost
			mergedConflicts, nextAlerts := mergeStaleIsolationConflicts(prev, next)
			if len(mergedConflicts) > 0 || len(nextAlerts) > 0 {
				// Retaining previous prices must never reopen a conflicting, unit-drifted,
				// capability-degraded, or price-hiked SKU.
				retained := *prev
				retained.Conflicts = make(map[string]bool)
				maps.Copy(retained.Conflicts, prev.Conflicts)
				maps.Copy(retained.Conflicts, mergedConflicts)
				if len(nextAlerts) > 0 || len(prev.priceAlerts) > 0 {
					retained.priceAlerts = make(map[string]float64)
					maps.Copy(retained.priceAlerts, prev.priceAlerts)
					maps.Copy(retained.priceAlerts, nextAlerts)
				}
				ccVideoCatalog.snapshot = &retained
			}
			ccVideoCatalog.Unlock()
			slog.Warn("CC video pricing snapshot incomplete; waiting for confirmation", "lost", len(lost), "previous", len(prev.Models))
			return
		}
	}
	if prev != nil && next.priceAlerts == nil {
		next.priceAlerts = ccPriceAlerts(prev, next)
	}
	ccVideoCatalog.pendingLoss = nil
	ccVideoCatalog.snapshot = next
	ccVideoCatalog.Unlock()

	logCatalogDiff(prev, next, currentRegistry(), logger.L())
}

func logCatalogDiff(prev, next *ccCatalogSnapshot, reg *registrySnapshot, log *zap.Logger) {
	prevCosts := map[string]float64{}
	prevRemoved := map[string]bool{}
	if prev != nil {
		for _, list := range prev.ActiveSKUs {
			for _, sku := range list {
				prevCosts[sku.ID] = sku.UpstreamCost
			}
		}
		for _, ids := range prev.RemovedSKUs {
			for _, id := range ids {
				prevRemoved[id] = true
			}
		}
	} else {
		for _, list := range reg.skus {
			for _, sku := range list {
				prevCosts[sku.ID] = sku.UpstreamCost
			}
		}
	}

	for model, spec := range reg.models {
		if !spec.orderable() {
			continue
		}
		removed := next.RemovedSKUs[model]
		newlyRemoved := make([]string, 0, len(removed))
		for _, id := range removed {
			if !prevRemoved[id] {
				newlyRemoved = append(newlyRemoved, id)
			}
		}
		if len(newlyRemoved) > 0 {
			log.Warn("cc_video.upstream_sku_removed",
				zap.String("logical_model", model),
				zap.Strings("removed_skus", newlyRemoved),
				zap.Int("remaining_skus", len(next.ActiveSKUs[model])),
			)
		}
		for _, sku := range next.ActiveSKUs[model] {
			if oldPrice, ok := prevCosts[sku.ID]; ok && math.Abs(oldPrice-sku.UpstreamCost) > 1e-8 {
				fields := []zap.Field{
					zap.String("logical_model", model),
					zap.String("upstream_sku", sku.ID),
					zap.String("upstream_unit", sku.UpstreamUnit),
					zap.Float64("old_cost", oldPrice),
					zap.Float64("new_cost", sku.UpstreamCost),
				}
				anomaly := ccPriceAnomaly(sku, oldPrice)
				if anomaly {
					log.Warn("cc_video.upstream_sku_price_anomaly", fields...)
				} else {
					log.Info("cc_video.upstream_sku_price_changed", fields...)
				}
			}
		}
		for _, res := range spec.Resolutions {
			matches := func(s ccSKU) bool { return s.Resolution == res }
			active := slices.ContainsFunc(next.ActiveSKUs[model], matches)
			if prev == nil && active || prev != nil && active == slices.ContainsFunc(prev.ActiveSKUs[model], matches) {
				continue
			}
			fields := []zap.Field{zap.String("logical_model", model), zap.String("resolution", res)}
			if active {
				log.Info("cc_video.upstream_tier_recovered", fields...)
			} else {
				log.Warn("cc_video.upstream_tier_unavailable", fields...)
			}
		}
	}
	if len(next.NewSeedance) > 0 && (prev == nil || !slices.Equal(prev.NewSeedance, next.NewSeedance)) {
		log.Info("cc_video.upstream_new_sku_discovered",
			zap.Strings("discovered_skus", next.NewSeedance),
		)
	}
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
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("CC pricing HTTP %d", resp.StatusCode)
	}
	snapshot, evidence, err := parseCCVideoPricingResponseWithEvidence(resp.Body)
	if err != nil {
		if evidence != nil {
			isolateStaleCCVideoPrices(evidence)
		}
		return err
	}
	prev, _ := currentCCVideoCatalog()
	snapshot.priceAlerts = ccPriceAlerts(prev, snapshot)
	applyCCVideoCatalogSnapshot(snapshot)
	if accepted, _ := currentCCVideoCatalog(); accepted == snapshot {
		s.saveCCHealth(ctx, "catalog", ccCatalogHealth(snapshot)...)
	}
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
	failures := 0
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
		earliest = time.Now().Add(5 * time.Second)
		if err := s.refreshCCVideoCatalog(ctx, client); err == nil {
			loaded = true
			failures = 0
			s.saveCCHealth(ctx, "catalog_sync_failed:pricing")
		} else if ctx.Err() == nil {
			failures++
			if failures >= 3 {
				s.saveCCHealth(ctx, "catalog_sync_failed:pricing", CCHealthSignal{Kind: "catalog_sync_failed", Dimension: "pricing"})
			}
			slog.Warn("CC video catalog refresh failed; retaining last snapshot", "consecutive_failures", failures)
		}
		if loaded {
			timer.Reset(5 * time.Minute)
		} else {
			timer.Reset(30 * time.Second)
		}
	}
}

// MediaStudioCCRoutingTier summarizes live upstream procurement costs and availability
// for one resolution tier so admins see real-time margins and delisting alerts.
type MediaStudioCCRoutingTier struct {
	PerSecondCost       *float64 `json:"per_second_cost,omitempty"`
	PerRequestCost      *float64 `json:"per_request_cost,omitempty"`
	RefVideoRequestCost *float64 `json:"ref_video_request_cost,omitempty"`
	MaxRequestCost      *float64 `json:"max_request_cost,omitempty"`
	ActiveSKUCount      int      `json:"active_sku_count"`
}

type MediaStudioCCRoutingStatus struct {
	VideoStudioModel
	CatalogState string                              `json:"catalog_state"`
	SKUs         []DynamicCCSKU                      `json:"skus"`
	Live         bool                                `json:"live"`
	SyncedAt     string                              `json:"synced_at,omitempty"`
	PricingModel string                              `json:"pricing_model,omitempty"`
	MinSeconds   int                                 `json:"min_seconds"`
	MaxSeconds   int                                 `json:"max_seconds"`
	Tiers        map[string]MediaStudioCCRoutingTier `json:"tiers"`
	RemovedSKUs  []string                            `json:"removed_skus,omitempty"`
}

// CCVideoAdminRoutingStatus projects the currently active upstream SKU costs and
// delisting state for a logical CC model.
func CCVideoAdminRoutingStatus(model string) *MediaStudioCCRoutingStatus {
	registry := currentRegistry()
	spec, ok := registry.models[model]
	if !ok {
		return nil
	}
	snap, _ := currentCCVideoCatalog()
	skus := registry.available(model, true)
	pricingModel := spec.PricingMode
	out := &MediaStudioCCRoutingStatus{VideoStudioModel: registry.studioModel(model), SKUs: slices.Clone(registry.skus[model]),
		CatalogState: snap.state(""),
		Live:         snap.state("") == "fresh",
		PricingModel: pricingModel,
		MinSeconds:   spec.MinSeconds,
		MaxSeconds:   spec.MaxSeconds,
		Tiers:        make(map[string]MediaStudioCCRoutingTier, len(spec.Resolutions)),
	}
	out.Currency = PricingCurrencyCNY
	for i, sku := range out.SKUs {
		if sku.Status == "archived" {
			continue
		}
		if snap != nil {
			if snap.state(sku.ID) == "conflicting" {
				out.CatalogState = "conflicting"
			}
			for _, live := range snap.ActiveSKUs[model] {
				if live.ID == sku.ID {
					sku.UpstreamCost = live.UpstreamCost
					break
				}
			}
			if _, bad := snap.priceAlerts[sku.ID]; bad || snap.Conflicts[sku.ID] {
				sku.Status = "quarantine"
			} else if slices.Contains(snap.RemovedSKUs[model], sku.ID) {
				sku.Status = "delisted"
			}
		}
		if ccPriceAnomaly(sku, 0) {
			sku.Status = "quarantine"
		}
		out.SKUs[i] = sku
	}
	if snap != nil {
		out.SyncedAt = snap.SyncedAt.Format(time.RFC3339)
		if removed := snap.RemovedSKUs[model]; len(removed) > 0 {
			out.RemovedSKUs = slices.Clone(removed)
		}
	}
	for _, res := range spec.Resolutions {
		var tier MediaStudioCCRoutingTier
		for _, sku := range skus {
			if sku.Resolution != res {
				continue
			}
			tier.ActiveSKUCount++
			c := sku.UpstreamCost
			switch sku.UpstreamUnit {
			case "second":
				if tier.PerSecondCost == nil || c < *tier.PerSecondCost {
					v := c
					tier.PerSecondCost = &v
				}
			case "request":
				if tier.PerRequestCost == nil || c < *tier.PerRequestCost {
					v := c
					tier.PerRequestCost = &v
				}
				if tier.MaxRequestCost == nil || c > *tier.MaxRequestCost {
					v := c
					tier.MaxRequestCost = &v
				}
				if sku.Material == "all" && (tier.RefVideoRequestCost == nil || c < *tier.RefVideoRequestCost) {
					v := c
					tier.RefVideoRequestCost = &v
				}
			}
		}
		out.Tiers[res] = tier
	}
	return out
}

func isWanCatalogID(id string) bool {
	return strings.HasPrefix(id, "w3-") || strings.HasPrefix(id, "cc-wan3-") || strings.HasPrefix(id, "cc-wan3.0-") || strings.HasPrefix(id, "wan3-") || strings.HasPrefix(id, "wan3.0-")
}

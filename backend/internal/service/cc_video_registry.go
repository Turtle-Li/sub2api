package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const RegistryCapability = 6
const seedRevision = "11754b45-3773-4b3d-a816-bd7fe0391dbf"

type ccQuoteBinding struct {
	user        int64
	prices      map[string]float64
	factor      float64
	route, spec string
}

func ccPriceRevision(model string, prices map[string]float64, factor float64, id string) string {
	return ccHash([]any{"cc-cny-v2", model, prices, factor, CCVideoMarginFloorVersion, CCVideoMinMarkupFloor, id})
}
func (m VideoStudioModel) quoteDigest(video bool, id string) string {
	b := m.quoteBinding
	return ccHash([]any{"cc-v3", b.user, m.GroupID, m.ID, video, ccPriceRevision(m.ID, b.prices, b.factor, id), b.route, b.spec})
}
func (m VideoStudioModel) AcceptsQuote(hash string, video bool) bool {
	if m.QuoteID == hash || (hash != "" && m.legacyDigitalHumanQuoteID == hash) {
		return true
	}
	if m.quoteBinding == nil || hash == "" {
		return false
	}
	registryCache.Lock()
	entries := slices.Clone(registryCache.entries)
	registryCache.Unlock()
	for _, r := range entries {
		if r.models[m.ID].SpecSHA256 == m.quoteBinding.spec && hash == m.quoteDigest(video, r.id) {
			return true
		}
	}
	return false
}

type registryReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readRegistry(ctx context.Context, q registryReader, id string, version int64) (*registrySnapshot, error) {
	if id == "" {
		id = seedRevision
	}
	if r := cachedRegistry(id); id != seedRevision && r != nil {
		copy := *r
		copy.version = version
		return &copy, nil
	}
	return loadRegistry(ctx, q, id, version)
}

// Always bypass the local cache for a persisted seed or a post-commit proof.
func loadRegistry(ctx context.Context, q registryReader, id string, version int64) (*registrySnapshot, error) {
	var raw []byte
	var hash string
	var required int
	if err := q.QueryRowContext(ctx, `SELECT payload,sha256,required_capability FROM video_model_registry_revisions WHERE id=$1`, id).Scan(&raw, &hash, &required); err != nil {
		return nil, err
	}
	var p VideoModelRegistryPayload
	if json.Unmarshal(raw, &p) != nil || ccHash(p) != hash || p.RequiredCapability != required || required > RegistryCapability {
		return nil, errors.New("invalid registry revision")
	}
	r, err := compileRegistry(id, version, p)
	if err != nil {
		return nil, err
	}
	// Rebuilding indexes must not silently replace historical spec digests
	// with the result of a newer binary's hashing algorithm.
	r.payload = p
	for _, m := range p.Models {
		r.models[m.ID] = m
	}
	return r, nil
}

// The transaction has locked the pointer, group, rate and account projections.
// Never swap a selected account after quota computation: a different route must retry.
func VerifyRegistryReservation(ctx context.Context, tx *sql.Tx, id string, j *DurableVideoJob, g *Group, factor float64, accounts []VideoStudioCatalogueAccount) error {
	r, err := readRegistry(ctx, tx, id, 0)
	if err != nil {
		return err
	}
	p := j.CCPlan
	if !CCVideoCatalogReady(p.UpstreamModel) {
		return ErrCCCatalogUnavailable
	}
	spec := r.models[r.backingID(j.Model)]
	idx := slices.Index(ccRatios, p.Ratio)
	if idx < 0 || idx >= len(ccSizes[j.Resolution]) || !spec.orderable() || p.SpecSHA256 != spec.SpecSHA256 || j.GroupID != g.ID || !slices.Contains(g.ModelAllowlist.Models, j.Model) || !isVideoStudioModelOnly(g) || j.Multiplier != factor || j.RelayOrigin != spec.Origin {
		return ErrCCQuoteChanged
	}
	t := r.priceTable(g, j.Model, factor, accounts, r.available(j.Model, true))
	k := &APIKey{UserID: j.UserID, Group: g}
	d, q := t.quote(k, ccSizes[j.Resolution][idx], j.Seconds, p.HasReferenceVideo)
	if d.BlockedByMarginFloor {
		return ErrCCMarginFloorBlocked
	}
	if !d.OK {
		return ErrCCQuoteChanged
	}
	if p.RegistryRevision != r.id {
		prev, e := readRegistry(ctx, tx, p.RegistryRevision, 0)
		if e != nil || prev.models[prev.backingID(j.Model)].SpecSHA256 != spec.SpecSHA256 {
			return ErrCCQuoteChanged
		}
		old := t.catalogue(k)
		q = old.quoteDigest(p.HasReferenceVideo, p.RegistryRevision)
	}
	_, ref := ccAmount(d.Plan.UnitPrice, d.Plan.BillingQuantity, 1)
	p.SpecSnapshot = d.Plan.SpecSnapshot
	p.RegistryRevision = r.id
	p.PriceRevision = d.Plan.PriceRevision
	if q != j.CCQuoteID || p != d.Plan || ref != j.ReferenceAmount || j.AccountID != p.AccountID || j.HoldAmount != p.FinalAmount || j.Currency != p.Currency {
		return ErrCCQuoteChanged
	}
	j.RegistryRevision = r.id
	j.SpecSnapshot = []byte(p.SpecSnapshot)
	j.CCPlan = p
	return nil
}

type VideoModelRegistryPayload struct {
	SchemaVersion      int                  `json:"schema_version"`
	RequiredCapability int                  `json:"required_capability"`
	Models             []DynamicCCModelSpec `json:"models"`
	SKUs               []DynamicCCSKU       `json:"skus"`
}

type registrySnapshot struct {
	id             string
	version        int64
	payload        VideoModelRegistryPayload
	models         map[string]ccModelSpec
	skus           map[string][]ccSKU
	hybridByTarget map[string]string
	catalogue      []string
}

var activeRegistry atomic.Pointer[registrySnapshot]
var registryCache struct {
	sync.Mutex
	entries []*registrySnapshot
}
var dispatchID = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,126}$`)
var registryResolutions = []string{"480p", "720p", "1080p", "4k"}

func currentRegistry() *registrySnapshot { return activeRegistry.Load() }
func (s ccModelSpec) orderable() bool    { return s.Status == "active" || s.Status == "canary" }
func IsCCVideoServable(id string) bool {
	s, ok := currentRegistry().models[id]
	return ok && s.HybridTargetModel == "" && s.Status != "draft"
}
func studioCatalogue() []string { return currentRegistry().catalogue }
func videoPriority() []string {
	return slices.Clone(studioCatalogue())
}

// Historical positions are part of the capability-2 payload, not display order.
var seedRegistryLegacyOrder = [...]string{
	GoodPutH3Model, MuseVideoModel, CCVideoModel, CCVideoKling45Model,
	CCVideoKling45RefModel, CCVideoPortraitModel, CCVideoFlashModel,
	CCVideo20Model, CCVideo20FastModel, CCVideo20MiniModel,
}

func seedRegistry() VideoModelRegistryPayload {
	// Bootstrap bytes must stay identical to the capability-2 seed.
	p := VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 2}
	for i, id := range seedRegistryLegacyOrder {
		m, ok := ccModelSpecs[id]
		if !ok {
			continue
		}
		m.Family, _, _ = strings.Cut(id, "-")
		m.ProtocolAdapter = "cc_" + m.Family + "_v1"
		m.Origin = CCVideoOrigin
		m.Status = "active"
		m.Ratios = slices.Clone(ccRatios)
		m.PricingMode = "per_second"
		m.DisplayPriority = (i - 1) * 10
		m.SupportsMedia = true
		m.FrameRefExclusive = m.SupportsFrames && !m.SupportsCombinedFramesAndReferences
		if id == CCVideoKling45Model {
			m.MaxReferenceImages = 2
		}
		switch id {
		case CCVideo20Model, CCVideo20MiniModel, CCVideo20FastModel, CCVideoKling45RefModel:
			m.PricingMode = "base_plus_second"
		}
		guide := CreativeCapabilityModel{ID: id}
		// During bootstrap compiledSeed is nil. Subsequent calls use only the
		// original seed guides, never display metadata from a live revision.
		enrichCapabilityModelGuideAt(MediaStudioVideo, &guide, compiledSeed)
		m.Tags, m.BestFor = guide.Tags, guide.BestFor
		p.Models = append(p.Models, m)
		for _, s := range ccSKUs[id] {
			s.LogicalModel = id
			s.MinSeconds = m.MinSeconds
			s.MaxSeconds = m.MaxSeconds
			s.Status = "active"
			s.BillingGranularity = "per_" + s.UpstreamUnit
			s.BaselineCostMin = s.UpstreamCost * .5
			s.BaselineCostMax = s.UpstreamCost * 1.5
			if s.Ratios == nil {
				s.Ratios = []string{}
			}
			p.SKUs = append(p.SKUs, s)
		}
	}
	return p
}

var compiledSeed *registrySnapshot

func init() {
	r, err := compileRegistry(seedRevision, 1, seedRegistry())
	if err != nil {
		panic(err)
	}
	compiledSeed = r
	installRegistry(r)
}

func subset(xs, allowed []string) bool {
	for i, x := range xs {
		if !slices.Contains(allowed, x) || slices.Contains(xs[:i], x) {
			return false
		}
	}
	return true
}

func validateCCSpec(m ccModelSpec) error {
	for res, at := range m.ArchivedResolutions {
		if at.IsZero() || !slices.Contains(registryResolutions, res) || slices.Contains(m.Resolutions, res) {
			return errors.New("invalid archived tier: " + m.ID)
		}
	}
	if m.HybridTargetModel != "" && (m.Family != "wan" || !IsGoodPutWanVideoModel(m.HybridTargetModel)) {
		return errors.New("invalid hybrid target: " + m.ID)
	}
	if !validCCFamilyV1(m) {
		return errors.New("invalid family capabilities: " + m.ID)
	}
	maxImages := CCMaxReferenceImages
	if m.Family == "happywan" {
		maxImages = CCRegistryMaxReferenceImages
	}
	if (m.Family != "wan" && !toleratedUnknownVideoModel.MatchString(m.ID)) || m.Label == "" || (m.Family == "seedance" && m.ProtocolAdapter != "cc_seedance_v1") || (m.Family == "kling" && m.ProtocolAdapter != "cc_kling_v1") || (m.Family == "happywan" && m.ProtocolAdapter != "cc_happywan_v1") ||
		(m.ProtocolAdapter == "cc_kling_v1" && (m.MaxReferenceAudios > 0 || m.MaxReferenceVideos > 0 || m.MaxReferenceImages > 6 || m.SupportsFrames && m.MaxReferenceImages > 2)) ||
		!m.SupportsMedia && (m.SupportsFrames || m.MaxReferenceImages+m.MaxReferenceAudios+m.MaxReferenceVideos > 0) || m.SupportsCombinedFramesAndReferences && !m.SupportsFrames ||
		!dispatchID.MatchString(m.ID) || !dispatchID.MatchString(m.Family) || !strings.HasPrefix(m.ID, m.Family+"-") || nonVideoStudioMarker.MatchString(m.ID) || slices.Contains(legacyVideoCatalogue[:], m.ID) || m.ID == GoodPutH3FastModel ||
		m.Origin != CCVideoOrigin || (m.ProtocolAdapter != "cc_seedance_v1" && m.ProtocolAdapter != "cc_kling_v1" && m.ProtocolAdapter != "cc_happywan_v1" && m.ProtocolAdapter != "cc_wan_v1") ||
		!slices.Contains([]string{"draft", "canary", "active", "delisted", "archived"}, m.Status) || (m.PricingMode != "per_second" && m.PricingMode != "base_plus_second") ||
		m.MinSeconds < 1 || m.MaxSeconds > 120 || m.DefaultSeconds < m.MinSeconds || m.DefaultSeconds > m.MaxSeconds ||
		len(m.Resolutions) == 0 || len(m.Ratios) == 0 || !subset(m.Resolutions, registryResolutions) || !subset(m.Ratios, ccRatios) ||
		m.MaxReferenceImages < 0 || m.MaxReferenceImages > maxImages || m.MaxReferenceAudios < 0 || m.MaxReferenceAudios > CCMaxReferenceAudios || m.MaxReferenceVideos < 0 || m.MaxReferenceVideos > CCMaxReferenceVideos || m.MaxPromptChars < 1 || m.MaxPromptChars > CCMaxPromptChars || m.FrameRefExclusive && m.SupportsCombinedFramesAndReferences {
		return errors.New("unsupported model capability: " + m.ID)
	}
	return nil
}

func validCCFamilyV1(m ccModelSpec) bool {
	if !m.SupportsMedia || m.SupportsCombinedFramesAndReferences {
		return false
	}
	switch m.Family {
	case "seedance":
		return m.ProtocolAdapter == "cc_seedance_v1" && m.SupportsFrames && m.FrameRefExclusive
	case "wan":
		return m.ProtocolAdapter == "cc_wan_v1" && m.SupportsFrames && m.FrameRefExclusive
	case "happywan":
		return m.ProtocolAdapter == "cc_happywan_v1" && m.SupportsFrames && m.FrameRefExclusive
	case "kling":
		if m.ProtocolAdapter != "cc_kling_v1" {
			return false
		}
		if strings.HasSuffix(m.ID, "-ref") {
			return !m.SupportsFrames && !m.FrameRefExclusive && m.MaxReferenceImages > 0
		}
		return m.SupportsFrames && m.FrameRefExclusive
	}
	return false
}

// Derive compatibility without mutating historical payloads (including v1 seeds).
func requiredRegistryCapability(p VideoModelRegistryPayload) int {
	required := p.RequiredCapability
	for _, m := range p.Models {
		if m.Family == "wan" || m.ProtocolAdapter == "cc_wan_v1" || m.HybridTargetModel != "" {
			required = max(required, 6)
		}
		if m.Family == "happywan" || m.ProtocolAdapter == "cc_happywan_v1" || m.MaxReferenceImages > CCMaxReferenceImages {
			required = max(5, required)
		}
		if len(m.ArchivedResolutions) > 0 {
			required = max(3, required)
		}
		if slices.Contains(m.Resolutions, "4k") || m.Status == "delisted" || m.DelistedAt != nil || m.PlazaNoticeUntil != nil || m.ReplacementModel != "" {
			required = max(2, required)
		}
	}
	for _, s := range p.SKUs {
		if s.Status == "disabled" {
			required = max(4, required)
		} else if s.Status == "archived" || s.ArchivedAt != nil {
			required = max(3, required)
		}
	}
	return required
}

func compileRegistry(id string, version int64, p VideoModelRegistryPayload) (*registrySnapshot, error) {
	if id == "" || p.SchemaVersion != 1 || p.RequiredCapability < 1 || len(p.Models) == 0 {
		return nil, errors.New("invalid registry")
	}
	p.Models = slices.Clone(p.Models)
	p.SKUs = slices.Clone(p.SKUs)
	r := &registrySnapshot{id: id, version: version, payload: p, hybridByTarget: map[string]string{}, models: map[string]ccModelSpec{}, skus: map[string][]ccSKU{}}
	var ids []string
	for _, m := range p.Models {
		if err := validateCCSpec(m); err != nil {
			return nil, err
		}
		if _, ok := r.models[m.ID]; ok {
			return nil, errors.New("duplicate model")
		}
		r.models[m.ID] = m
		if target := m.HybridTargetModel; target != "" {
			if r.hybridByTarget[target] != "" {
				return nil, errors.New("duplicate hybrid target: " + target)
			}
			r.hybridByTarget[target] = m.ID
		} else if m.orderable() {
			ids = append(ids, m.ID)
		}
	}
	for _, s := range p.SKUs {
		m, ok := r.models[s.LogicalModel]
		at, archived := m.ArchivedResolutions[s.Resolution]
		// Older revisions may have disabled individual SKUs on an active tier.
		validTier := slices.Contains(m.Resolutions, s.Resolution) && s.ArchivedAt == nil
		if archived {
			validTier = s.Status == "archived" && s.ArchivedAt != nil && at.Equal(*s.ArchivedAt)
		}
		if !ok || !dispatchID.MatchString(s.ID) || !validTier || !subset(s.Ratios, m.Ratios) ||
			(s.Material != "all" && s.Material != "nv") || (s.UpstreamUnit != "second" && s.UpstreamUnit != "request") || s.BillingGranularity != "per_"+s.UpstreamUnit ||
			!finitePositiveVideoCost(s.UpstreamCost) || s.MinSeconds < m.MinSeconds || s.MaxSeconds > m.MaxSeconds || s.MinSeconds > s.MaxSeconds ||
			s.BaselineCostMin <= 0 || s.BaselineCostMax < s.BaselineCostMin || !slices.Contains([]string{"active", "canary", "disabled", "delisted", "archived", "quarantine", "draft"}, s.Status) ||
			slices.ContainsFunc(r.skus[m.ID], func(x ccSKU) bool { return x.ID == s.ID }) {
			return nil, errors.New("unsupported sku: " + s.ID)
		}
		r.skus[m.ID] = append(r.skus[m.ID], s)
	}
	for i, m := range p.Models {
		if m.orderable() && len(r.skus[m.ID]) == 0 {
			return nil, errors.New("missing sku: " + m.ID)
		}
		// The activation clock is not a model capability. Plan and Apply
		// compile independently; the revision digest still binds the full payload.
		spec := m
		spec.SpecSHA256, spec.DelistedAt, spec.PlazaNoticeUntil = "", nil, nil
		skus := r.skus[m.ID]
		if len(m.ArchivedResolutions) > 0 {
			spec.ArchivedResolutions = maps.Clone(m.ArchivedResolutions)
			for res := range spec.ArchivedResolutions {
				if !slices.ContainsFunc(skus, func(s ccSKU) bool { return s.Resolution == res }) {
					return nil, errors.New("missing archived sku: " + m.ID)
				}
				spec.ArchivedResolutions[res] = time.Time{}
			}
			skus = slices.Clone(skus)
			for j := range skus {
				skus[j].ArchivedAt = nil
			}
		}
		m.SpecSHA256 = ccHash([]any{spec, skus})
		r.models[m.ID] = m
		r.payload.Models[i] = m
	}
	r.catalogue = append(slices.Clone(legacyVideoCatalogue[:]), ids...)
	sortVideoModels(r.catalogue, r, func(id *string) string { return *id })
	return r, nil
}

func cachedRegistry(id string) *registrySnapshot {
	registryCache.Lock()
	defer registryCache.Unlock()
	for i, r := range registryCache.entries {
		if r.id == id {
			copy(registryCache.entries[1:i+1], registryCache.entries[:i])
			registryCache.entries[0] = r
			return r
		}
	}
	return nil
}
func installRegistry(r *registrySnapshot) {
	registryCache.Lock()
	defer registryCache.Unlock()
	registryCache.entries = slices.DeleteFunc(registryCache.entries, func(x *registrySnapshot) bool { return x.id == r.id })
	registryCache.entries = append([]*registrySnapshot{r}, registryCache.entries...)
	if len(registryCache.entries) > 32 {
		registryCache.entries = registryCache.entries[:32:32]
	}
	activeRegistry.Store(r)
	recomputeCCPriceAlertsForRegistry(r)
}

func (r *registrySnapshot) backingID(model string) string {
	if id := r.hybridByTarget[model]; id != "" {
		return id
	}
	return model
}
func HybridCCBackingSpec(targetModel string) (ccModelSpec, bool) {
	r := currentRegistry()
	spec, ok := r.models[r.hybridByTarget[targetModel]]
	return spec, ok && spec.orderable()
}
func IsHybridCCBackedModel(targetModel string) bool {
	_, ok := HybridCCBackingSpec(targetModel)
	return ok
}
func resolveCCSpecForJob(model string) (ccModelSpec, bool) {
	r := currentRegistry()
	spec, ok := r.models[r.backingID(model)]
	return spec, ok && spec.orderable()
}

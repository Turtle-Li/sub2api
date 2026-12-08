package service

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	SettingKeyVirtualBundleEnabled  = "virtual_bundle_groups_enabled"
	SettingKeyVirtualBundleMaxDepth = "virtual_bundle_max_depth"
)

var (
	ErrBundleCycle            = infraerrors.BadRequest("BUNDLE_CYCLE_DETECTED", "Bundle routes form a cycle")
	ErrBundleDepth            = infraerrors.BadRequest("BUNDLE_MAX_DEPTH_EXCEEDED", "Bundle route exceeds the configured nesting depth")
	ErrBundleSubscription     = infraerrors.BadRequest("BUNDLE_SUBSCRIPTION_GROUP_FORBIDDEN", "Subscription groups cannot be used in a virtual bundle")
	ErrBundleDisabled         = infraerrors.Forbidden("BUNDLE_GROUP_DISABLED", "Virtual bundle is not available")
	ErrBundleCapabilityDenied = infraerrors.Forbidden("API_KEY_CAPABILITY_DENIED", "This key is not authorized for the capability")
	ErrBundleTeamAsync        = infraerrors.Forbidden("TEAM_ASYNC_MEDIA_NOT_SUPPORTED", "Team keys do not support asynchronous media")
	ErrBundleNoRoute          = infraerrors.NotFound("BUNDLE_CAPABILITY_NOT_CONFIGURED", "No authorized route serves this request")
	ErrBundleEndpoint         = infraerrors.NotFound("BUNDLE_ENDPOINT_NOT_SUPPORTED", "This endpoint is not supported for virtual bundles")
	ErrBundleConflict         = infraerrors.Conflict("BUNDLE_CONCURRENT_MODIFICATION", "Bundle changed; refresh and retry")
	ErrBundleNotFound         = infraerrors.NotFound("BUNDLE_NOT_FOUND", "Virtual bundle was not found")
	ErrBundleInvalid          = infraerrors.BadRequest("BUNDLE_INVALID", "Invalid virtual bundle configuration")
	ErrBundleInUse            = infraerrors.Conflict("BUNDLE_IN_USE", "Bundle is referenced by a key or route")
)

type BundleEndpoint struct {
	Capability string `json:"capability_domain"`
	Scope      string `json:"endpoint_scope"`
	Async      bool   `json:"-"`
	Directory  bool   `json:"-"`
}

var bundleEndpoints = map[string]BundleEndpoint{
	"chat_completions":     {Capability: "chat", Scope: "chat_completions"},
	"responses":            {Capability: "chat", Scope: "responses"},
	"messages":             {Capability: "chat", Scope: "messages"},
	"embeddings":           {Capability: "chat", Scope: "embeddings"},
	"gemini":               {Capability: "chat", Scope: "gemini"},
	"images_realtime":      {Capability: "image", Scope: "images_realtime"},
	"images_batch":         {Capability: "image", Scope: "images_batch", Async: true},
	"videos":               {Capability: "video", Scope: "videos", Async: true},
	"audio_speech":         {Capability: "tts", Scope: "audio_speech"},
	"audio_transcriptions": {Capability: "stt", Scope: "audio_transcriptions"},
}

var bundleCapabilities = []string{"chat", "image", "video", "tts", "stt", "bgm"}

func ClassifyBundleEndpoint(method, path string) (BundleEndpoint, bool) {
	scope := ""
	switch path {
	case "/v1/models", "/backend-api/codex/models", "/v1/capabilities":
		return BundleEndpoint{Directory: true}, method == http.MethodGet
	case "/chat/completions", "/v1/chat/completions":
		scope = "chat_completions"
	case "/responses", "/v1/responses", "/backend-api/codex/responses", "/responses/compact", "/v1/responses/compact", "/backend-api/codex/responses/compact":
		scope = "responses"
	case "/messages", "/v1/messages", "/messages/count_tokens", "/v1/messages/count_tokens":
		scope = "messages"
	case "/embeddings", "/v1/embeddings":
		scope = "embeddings"
	case "/v1/images/generations", "/v1/images/edits", "/images/generations", "/images/edits":
		scope = "images_realtime"
	case "/v1/images/generations/async", "/v1/images/edits/async", "/images/generations/async", "/images/edits/async", "/v1/images/tasks", "/images/tasks":
		ep := bundleEndpoints["images_realtime"]
		ep.Async = true
		return ep, method == http.MethodPost
	case "/v1/audio/speech", "/v1/tts", "/audio/speech", "/tts":
		scope = "audio_speech"
	case "/v1/stt", "/stt":
		scope = "audio_transcriptions"
	case "/v1beta/models":
		ep := bundleEndpoints["gemini"]
		ep.Directory = true
		return ep, method == http.MethodGet
	}
	if strings.HasPrefix(path, "/v1/images/tasks/") || strings.HasPrefix(path, "/images/tasks/") {
		ep := bundleEndpoints["images_realtime"]
		ep.Async = true
		return ep, method == http.MethodGet
	}
	if scope != "" {
		return bundleEndpoints[scope], method == http.MethodPost
	}
	for _, entry := range []struct{ prefix, scope string }{{"/v1/videos", "videos"}, {"/v1/images/batches", "images_batch"}, {"/v1/custom-voices", "audio_speech"}} {
		if path == entry.prefix || strings.HasPrefix(path, entry.prefix+"/") {
			return bundleEndpoints[entry.scope], true
		}
	}
	if modelPath, ok := strings.CutPrefix(path, "/v1beta/models/"); ok {
		model, action, hasAction := strings.Cut(modelPath, ":")
		if IsSafeGeminiModelPathSegment(model) && ((!hasAction && method == http.MethodGet) || (method == http.MethodPost && (action == "generateContent" || action == "streamGenerateContent"))) {
			return bundleEndpoints["gemini"], true
		}
	}
	return BundleEndpoint{}, false
}

func NormalizeBundleDepth(depth int) int {
	if depth < 2 {
		return 2
	}
	return min(depth, 3)
}

func ParseBundleDepth(value string) int {
	if value == "3" {
		return 3
	}
	return 2
}

type BundleRoute struct {
	ID         int64  `json:"id"`
	SlotKey    string `json:"slot_key"`
	Capability string `json:"capability_domain"`
	Endpoint   string `json:"endpoint_scope"`
	MatchType  string `json:"model_match_type"`
	Pattern    string `json:"model_pattern"`
	TargetID   int64  `json:"target_group_id"`
	Priority   int    `json:"priority"`
	Enabled    bool   `json:"enabled"`
}

func (r *BundleRoute) Normalize() error {
	if r.Endpoint == "" {
		r.Endpoint = "any"
	}
	if r.MatchType == "" {
		r.MatchType = "any"
	}
	ep, implemented := bundleEndpoints[r.Endpoint]
	endpointAllowed := r.Endpoint == "any" || (implemented && ep.Capability == r.Capability) || (r.Endpoint == "audio_music" && r.Capability == "bgm")
	if !slices.Contains(bundleCapabilities, r.Capability) || !endpointAllowed ||
		r.TargetID <= 0 || r.Priority < 0 || r.Priority > 100000 || len(r.SlotKey) > 64 || len(r.Pattern) > 128 ||
		(r.MatchType != "any" && r.MatchType != "exact" && r.MatchType != "prefix") ||
		(r.MatchType == "any" && r.Pattern != "") || (r.MatchType != "any" && strings.TrimSpace(r.Pattern) == "") {
		return ErrBundleInvalid
	}
	return nil
}

type VirtualBundle struct {
	GroupID               int64         `json:"group_id"`
	Name                  string        `json:"name"`
	Description           string        `json:"description"`
	Exclusive             bool          `json:"is_exclusive"`
	Tier                  string        `json:"tier"`
	TemplateCode          string        `json:"template_code"`
	State                 string        `json:"state"`
	Revision              int64         `json:"published_revision"`
	AllowTeam             bool          `json:"allow_team"`
	Capabilities          []string      `json:"capabilities"`
	Draft                 []BundleRoute `json:"draft_routes"`
	Published             []BundleRoute `json:"published_routes"`
	DraftCount            int           `json:"draft_route_count"`
	PublishedCount        int           `json:"published_route_count"`
	HasUnpublishedChanges bool          `json:"has_unpublished_changes"`
	ActiveKeyCount        int           `json:"active_key_count"`
	UpdatedAt             time.Time     `json:"updated_at"`
}

type VirtualBundleWrite struct {
	Name               *string        `json:"name"`
	Description        *string        `json:"description"`
	Exclusive          *bool          `json:"is_exclusive"`
	Tier               *string        `json:"tier"`
	TemplateCode       *string        `json:"template_code"`
	AllowTeam          *bool          `json:"allow_team"`
	Routes             *[]BundleRoute `json:"routes"`
	ExpectedUpdatedAt  *time.Time     `json:"expected_updated_at"`
	PublishImmediately bool           `json:"publish_immediately"`
}

func (w *VirtualBundleWrite) Validate(create bool) error {
	if create && w.Name == nil || w.Name != nil && (strings.TrimSpace(*w.Name) == "" || len(*w.Name) > 100) ||
		w.Tier != nil && *w.Tier != "domain_l1" && *w.Tier != "scenario_l2" ||
		w.TemplateCode != nil && *w.TemplateCode != "" && !IsBundleTemplate(*w.TemplateCode) {
		return ErrBundleInvalid
	}
	if !create && w.ExpectedUpdatedAt == nil {
		return ErrBundleConflict
	}
	if w.Routes != nil {
		if len(*w.Routes) > 128 {
			return ErrBundleInvalid
		}
		for i := range *w.Routes {
			if err := (*w.Routes)[i].Normalize(); err != nil {
				return err
			}
		}
	}
	return nil
}

// BundleGraph is a request/transaction-local snapshot. No pointer from a
// cached API key or group is ever changed by graph resolution.
type BundleGraph struct {
	Enabled  bool
	MaxDepth int
	Bundles  map[int64]*VirtualBundle
	Groups   map[int64]*Group
	Compiled map[int64]*CompiledBundleRoutes
}

// CompiledBundleRoutes contains only the immutable ordering of a published
// revision. Group status, policy, team grants and profiles remain live inputs.
type CompiledBundleRoutes struct{ routes map[string][]BundleRoute }

func CompileBundleRoutes(routes []BundleRoute) *CompiledBundleRoutes {
	out := &CompiledBundleRoutes{routes: make(map[string][]BundleRoute, len(bundleEndpoints))}
	for scope := range bundleEndpoints {
		out.routes[scope] = slices.Clone(routes)
		slices.SortStableFunc(out.routes[scope], func(a, b BundleRoute) int { return compareBundleRoutes(a, b, scope) })
	}
	return out
}

// Validate checks every path from every root. A child publish can lengthen a
// path starting at an ancestor, so validating the edited subtree is not enough.
func (g BundleGraph) Validate(edited int64, useDraft bool) error {
	return g.validate(edited, useDraft, false)
}

func (g BundleGraph) ValidateDrafts() error { return g.validate(0, false, true) }

func (g BundleGraph) validate(edited int64, useDraft, allDrafts bool) error {
	visiting := make(map[int64]bool)
	height := make(map[int64]int)
	var visit func(int64) (int, error)
	visit = func(id int64) (int, error) {
		if visiting[id] {
			return 0, ErrBundleCycle
		}
		if n := height[id]; n > 0 {
			return n, nil
		}
		group := g.Groups[id]
		if group == nil {
			return 0, ErrBundleInvalid
		}
		if group.IsSubscriptionType() {
			return 0, ErrBundleSubscription
		}
		visiting[id] = true
		defer delete(visiting, id)
		n := 1
		if b := g.Bundles[id]; b != nil {
			routes := b.Published
			if allDrafts || id == edited && useDraft {
				routes = b.Draft
			}
			for _, r := range routes {
				if !r.Enabled {
					continue
				}
				d, err := visit(r.TargetID)
				if err != nil {
					return 0, err
				}
				n = max(n, 1+d)
			}
		}
		height[id] = n
		return n, nil
	}
	deepest := 0
	for id := range g.Bundles {
		n, err := visit(id)
		if err != nil {
			return err
		}
		deepest = max(deepest, n)
	}
	if deepest > NormalizeBundleDepth(g.MaxDepth) {
		return ErrBundleDepth
	}
	return nil
}

// Ancestors returns transitive reverse dependencies of the published graph.
func (g BundleGraph) Ancestors(id int64) []int64 {
	reverse := make(map[int64][]int64)
	for owner, b := range g.Bundles {
		for _, r := range b.Published {
			if r.Enabled {
				reverse[r.TargetID] = append(reverse[r.TargetID], owner)
			}
		}
	}
	seen := map[int64]bool{id: true}
	pending := []int64{id}
	out := []int64{}
	for len(pending) > 0 {
		id, pending = pending[0], pending[1:]
		for _, parent := range reverse[id] {
			if !seen[parent] {
				seen[parent] = true
				out = append(out, parent)
				pending = append(pending, parent)
			}
		}
	}
	slices.Sort(out)
	return out
}

func (g BundleGraph) DeclaredCapabilities(id int64, draft bool) []string {
	out := []string{}
	for _, cap := range bundleCapabilities {
		if cap == "bgm" {
			continue
		}
		visited := map[int64]bool{}
		var reaches func(int64, int, string) bool
		reaches = func(node int64, depth int, scope string) bool {
			leaf := g.Groups[node]
			if leaf == nil || !leaf.IsActive() || leaf.IsSubscriptionType() || depth > NormalizeBundleDepth(g.MaxDepth) || visited[node] {
				return false
			}
			b := g.Bundles[node]
			if b == nil {
				return true
			}
			var routes []BundleRoute
			if draft && node == id {
				routes = b.Draft
			} else {
				if b.State != "published" {
					return false
				}
				routes = b.Published
			}
			visited[node] = true
			defer delete(visited, node)
			for _, r := range routes {
				if !r.Enabled || r.Capability != cap || r.Endpoint != "any" && scope != "any" && r.Endpoint != scope {
					continue
				}
				next := scope
				if next == "any" {
					next = r.Endpoint
				}
				if reaches(r.TargetID, depth+1, next) {
					return true
				}
			}
			return false
		}
		if reaches(id, 1, "any") {
			out = append(out, cap)
		}
	}
	return out
}

type BundleRouteStep struct {
	GroupID  int64  `json:"group_id"`
	Name     string `json:"name"`
	IsBundle bool   `json:"is_bundle"`
	RouteID  int64  `json:"matched_route_id,omitempty"`
	Revision int64  `json:"-"`
	Platform string `json:"platform,omitempty"`
}

type BundleElimination struct {
	RouteID  int64  `json:"route_id"`
	TargetID int64  `json:"target_group_id"`
	Reason   string `json:"reason"`
}

type ResolvedBundleDecision struct {
	EntryGroupID     int64               `json:"entry_group_id"`
	LeafGroupID      int64               `json:"leaf_group_id"`
	LeafGroupName    string              `json:"leaf_group_name"`
	ResolvedPlatform string              `json:"resolved_platform"`
	BundleRevision   int64               `json:"bundle_revision"`
	Endpoint         BundleEndpoint      `json:"-"`
	Model            string              `json:"-"`
	Chain            []BundleRouteStep   `json:"route_chain"`
	Eliminated       []BundleElimination `json:"eliminated_candidates"`
	Leaf             *Group              `json:"-"`
	Entry            *Group              `json:"-"`
}

type bundleDecisionContextKey struct{}

func WithBundleDecision(ctx context.Context, d ResolvedBundleDecision) context.Context {
	return context.WithValue(ctx, bundleDecisionContextKey{}, d)
}

func BundleDecisionFromContext(ctx context.Context) (ResolvedBundleDecision, bool) {
	d, ok := ctx.Value(bundleDecisionContextKey{}).(ResolvedBundleDecision)
	return d, ok
}

func BundleEntryGroupID(ctx context.Context) *int64 {
	d, ok := BundleDecisionFromContext(ctx)
	if !ok {
		return nil
	}
	return &d.EntryGroupID
}

func (g BundleGraph) Resolve(entry int64, ep BundleEndpoint, model string, draft, explain, team bool, requiredLeaf int64, allowed func(*Group) bool) (ResolvedBundleDecision, error) {
	d := ResolvedBundleDecision{EntryGroupID: entry, Entry: g.Groups[entry], Endpoint: ep, Model: model, Chain: []BundleRouteStep{}, Eliminated: []BundleElimination{}}
	b := g.Bundles[entry]
	stateBlocked := !draft && b != nil && b.State != "published" && (!explain || b.Revision <= 0)
	if b == nil || d.Entry == nil || !d.Entry.IsActive() || (!explain && !g.Enabled) || stateBlocked || (team && !b.AllowTeam) {
		return d, ErrBundleDisabled
	}
	d.BundleRevision = b.Revision
	if team && ep.Async {
		return d, ErrBundleTeamAsync
	}
	visited := make(map[int64]bool)
	var walk func(int64, int) ([]BundleRouteStep, *Group)
	walk = func(id int64, depth int) ([]BundleRouteStep, *Group) {
		group := g.Groups[id]
		if visited[id] || depth > NormalizeBundleDepth(g.MaxDepth) || group == nil || !group.IsActive() || group.IsSubscriptionType() {
			return nil, nil
		}
		step := BundleRouteStep{GroupID: id, Name: group.Name}
		child := g.Bundles[id]
		if child == nil {
			if requiredLeaf != 0 && id != requiredLeaf || !BundleGroupSupports(group, ep) || allowed != nil && !allowed(group) || model != "" && !group.ModelAllowlist.Allows(model) {
				return nil, nil
			}
			if ep.Scope == "images_batch" && model != "" {
				platform, supported := batchImageModelPlatform(model)
				if !supported || platform != group.Platform {
					return nil, nil
				}
			}
			step.Platform = group.Platform
			return []BundleRouteStep{step}, group
		}
		if (id != entry || !draft && !explain) && child.State != "published" || team && !child.AllowTeam {
			return nil, nil
		}
		visited[id] = true
		defer delete(visited, id)
		step.IsBundle = true
		step.Revision = child.Revision
		routes := child.Published
		useDraft := id == entry && draft
		if compiled := g.Compiled[id]; !useDraft && compiled != nil {
			routes = compiled.routes[ep.Scope]
		} else {
			if useDraft {
				routes = child.Draft
			}
			routes = slices.Clone(routes)
			slices.SortStableFunc(routes, func(a, b BundleRoute) int { return compareBundleRoutes(a, b, ep.Scope) })
		}
		for _, r := range routes {
			reason := r.reject(ep, model)
			if reason == "" {
				chain, leaf := walk(r.TargetID, depth+1)
				if leaf != nil {
					step.RouteID = r.ID
					return append([]BundleRouteStep{step}, chain...), leaf
				}
				reason = "target_unavailable"
			}
			if explain {
				d.Eliminated = append(d.Eliminated, BundleElimination{r.ID, r.TargetID, reason})
			}
		}
		return nil, nil
	}
	chain, leaf := walk(entry, 1)
	if leaf == nil {
		return d, ErrBundleNoRoute
	}
	if explain { // Also account for lower-priority candidates behind the winner.
		for _, step := range chain {
			if !step.IsBundle {
				continue
			}
			routes := g.Bundles[step.GroupID].Published
			if step.GroupID == entry && draft {
				routes = g.Bundles[step.GroupID].Draft
			}
			var winner BundleRoute
			for _, r := range routes {
				if r.ID == step.RouteID {
					winner = r
					break
				}
			}
			for _, r := range routes {
				if compareBundleRoutes(r, winner, ep.Scope) > 0 {
					reason := r.reject(ep, model)
					if reason == "" {
						reason = "lower_priority"
					}
					d.Eliminated = append(d.Eliminated, BundleElimination{r.ID, r.TargetID, reason})
				}
			}
		}
	}
	d.Chain = chain
	d.Leaf = leaf
	d.LeafGroupID = leaf.ID
	d.LeafGroupName = leaf.Name
	d.ResolvedPlatform = leaf.Platform
	return d, nil
}

func compareBundleRoutes(a, b BundleRoute, endpoint string) int {
	rank := func(r BundleRoute) int {
		switch r.MatchType {
		case "exact":
			return 2
		case "prefix":
			return 1
		}
		return 0
	}
	if c := cmp.Compare(rank(b), rank(a)); c != 0 {
		return c
	}
	if a.MatchType == "prefix" {
		if c := cmp.Compare(len(b.Pattern), len(a.Pattern)); c != 0 {
			return c
		}
	}
	if (a.Endpoint == endpoint) != (b.Endpoint == endpoint) {
		if a.Endpoint == endpoint {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

func (r BundleRoute) reject(ep BundleEndpoint, model string) string {
	switch {
	case !r.Enabled:
		return "route_disabled"
	case r.Capability != ep.Capability:
		return "capability_mismatch"
	case r.Endpoint != "any" && r.Endpoint != ep.Scope:
		return "endpoint_mismatch"
	case r.MatchType == "exact" && r.Pattern != model, r.MatchType == "prefix" && !strings.HasPrefix(model, r.Pattern):
		return "model_mismatch"
	}
	return ""
}

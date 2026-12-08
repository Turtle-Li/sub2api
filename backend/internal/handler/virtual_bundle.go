package handler

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type VirtualBundleHandler struct {
	Keys      *service.APIKeyService
	Settings  *service.SettingService
	Gateway   *GatewayHandler
	Composite *service.CompositeRouteResolver
}

func (h VirtualBundleHandler) modelSource() service.BundleModelSource {
	if h.Gateway == nil || h.Gateway.gatewayService == nil {
		return nil
	}
	cache := map[bundleModelSourceKey][]string{}
	return func(ctx context.Context, g *service.Group, ep service.BundleEndpoint) ([]string, error) {
		key := bundleModelSourceKey{g.ID, ep.Scope}
		if models, ok := cache[key]; ok {
			return models, nil
		}
		models, err := h.Gateway.gatewayService.VirtualBundleModels(ctx, g, ep)
		if err != nil {
			return nil, err
		}
		if g.Platform == service.PlatformComposite && h.Composite != nil && ep.Capability == "chat" {
			endpoint := bundleCompositeEndpoint(ep.Scope)
			for _, model := range models {
				decision, err := h.Composite.Resolve(ctx, g.ID, model, endpoint)
				if err != nil {
					return nil, err
				}
				if decision.Matched && !decision.OAuthAmbiguous() {
					cache[key] = append(cache[key], model)
				}
			}
			return cache[key], nil
		}
		cache[key] = models
		return models, nil
	}
}

type bundleModelSourceKey struct {
	groupID int64
	scope   string
}

func bundleCompositeEndpoint(scope string) string {
	switch scope {
	case "responses":
		return service.CompositeRouteEndpointResponses
	case "messages":
		return service.CompositeRouteEndpointMessages
	case "chat_completions":
		return service.CompositeRouteEndpointChatCompletions
	case "embeddings":
		return service.CompositeRouteEndpointEmbeddings
	case "gemini":
		return service.CompositeRouteEndpointGemini
	}
	return service.CompositeRouteEndpointAny
}

func (h VirtualBundleHandler) Directory(c *gin.Context, key *service.APIKey, g service.BundleGraph, scopes []string, policy service.MediaStudioPolicySnapshot) {
	h.serveDirectory(c, key, g, scopes, policy, h.modelSource())
}

func (h VirtualBundleHandler) serveDirectory(c *gin.Context, key *service.APIKey, g service.BundleGraph, scopes []string, policy service.MediaStudioPolicySnapshot, source service.BundleModelSource) {
	ctx := c.Request.Context()
	entry := *key.GroupID
	models, err := g.Catalog(ctx, entry, key, scopes, policy.Models, false, false, source)
	if err != nil {
		writeBundleGatewayError(c, err)
		return
	}
	if c.Request.URL.Path == "/v1beta/models" {
		type nativeModel struct {
			Name        string   `json:"name"`
			DisplayName string   `json:"displayName"`
			Methods     []string `json:"supportedGenerationMethods"`
		}
		native := []nativeModel{}
		for _, model := range models {
			if slices.Contains(model.Protocols, "gemini") && service.IsSafeGeminiModelPathSegment(model.ID) {
				native = append(native, nativeModel{"models/" + model.ID, model.ID, []string{"generateContent", "streamGenerateContent"}})
			}
		}
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, gin.H{"models": native})
		return
	}
	if c.Request.URL.Path == "/v1/capabilities" {
		b := g.Bundles[entry]
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, gin.H{"entry_group_id": entry, "entry_group": gin.H{"id": entry, "name": b.Name, "is_bundle": true, "bundle_tier": b.Tier, "bundle_template_code": b.TemplateCode}, "bundle_revision": b.Revision, "capabilities": service.BundleCapabilityDirectory(models)})
		return
	}
	profiles, err := h.Keys.VirtualBundles().BundleProfiles(ctx)
	if err != nil {
		writeBundleGatewayError(c, err)
		return
	}
	sel := service.SelectBundleClient(profiles, service.BundleClientInput{Path: c.Request.URL.Path, Query: c.Request.URL.Query(), UserAgent: c.Request.UserAgent(), Originator: c.GetHeader("originator"), Headers: c.Request.Header})
	models = service.FilterBundleCatalog(models, sel)
	body, err := bundleDirectoryBody(sel.Format, models)
	if err != nil {
		writeBundleGatewayError(c, err)
		return
	}
	profileData, _ := json.Marshal(profiles)
	graphRevision, profileRevision := g.RevisionDigest(), fmt.Sprintf("%x", sha256.Sum256(profileData))
	etag := service.BundleETag(entry, key.UserID, key.ID, graphRevision, profileRevision, policy.Revision, scopes, key.Team, sel, models, body)
	conditional := matchesBundleETag(c.GetHeader("If-None-Match"), etag)
	if conditional {
		fresh, err := h.Keys.RefreshBundleKey(ctx, key)
		if err != nil {
			writeBundleGatewayError(c, err)
			return
		}
		currentGraph, err := h.Keys.VirtualBundles().ReadBundleGraph(ctx, entry, false)
		if err != nil {
			writeBundleGatewayError(c, err)
			return
		}
		currentScopes, err := h.Keys.VirtualBundles().BundleKeyScopes(ctx, key.ID)
		if err != nil {
			writeBundleGatewayError(c, err)
			return
		}
		currentPolicy, err := h.Settings.MediaStudioPolicy(ctx)
		if err != nil {
			writeBundleGatewayError(c, err)
			return
		}
		currentProfiles, err := h.Keys.VirtualBundles().BundleProfiles(ctx)
		if err != nil {
			writeBundleGatewayError(c, err)
			return
		}
		profileBytes, _ := json.Marshal(currentProfiles)
		current := service.BundleETag(entry, fresh.UserID, fresh.ID, currentGraph.RevisionDigest(), fmt.Sprintf("%x", sha256.Sum256(profileBytes)), currentPolicy.Revision, currentScopes, fresh.Team, sel, models, body)
		if current != etag {
			writeBundleGatewayError(c, service.ErrBundleConflict)
			return
		}
		// Account mappings and scheduler eligibility do not advance a Bundle
		// revision. Re-read that inventory instead of using the first cache.
		recheck := h.modelSource()
		if recheck == nil {
			recheck = source
		}
		latest, err := currentGraph.Catalog(ctx, entry, fresh, currentScopes, currentPolicy.Models, false, false, recheck)
		if err != nil {
			writeBundleGatewayError(c, err)
			return
		}
		latest = service.FilterBundleCatalog(latest, sel)
		body, err = bundleDirectoryBody(sel.Format, latest)
		if err != nil {
			writeBundleGatewayError(c, err)
			return
		}
		etag = service.BundleETag(entry, fresh.UserID, fresh.ID, graphRevision, profileRevision, currentPolicy.Revision, currentScopes, fresh.Team, sel, latest, body)
		conditional = matchesBundleETag(c.GetHeader("If-None-Match"), etag)
	}
	c.Header("Cache-Control", "private, no-cache")
	vary := []string{"Authorization", "X-API-Key", "User-Agent", "Originator", "X-Sub2-Client-Scope", "X-Sub2-Project", "X-Team-Project"}
	for _, profile := range profiles {
		if profile.Enabled {
			for _, match := range profile.Match.Headers {
				vary = append(vary, http.CanonicalHeaderKey(match.Key))
			}
		}
	}
	slices.Sort(vary)
	c.Header("Vary", strings.Join(slices.Compact(vary), ", "))
	c.Header("ETag", etag)
	if conditional {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

func bundleDirectoryBody(format string, models []service.BundleCatalogModel) ([]byte, error) {
	if format == service.BundleCodexManifest {
		ids := []string{}
		for _, m := range models {
			ids = append(ids, m.ID)
		}
		if len(ids) == 0 {
			return []byte(`{"models":[]}`), nil
		}
		return service.BuildBundleCodexModelsManifest(ids)
	}
	return json.Marshal(gin.H{"object": "list", "data": models})
}

func matchesBundleETag(input, tag string) bool {
	for _, part := range strings.Split(input, ",") {
		if strings.TrimSpace(part) == tag {
			return true
		}
	}
	return false
}

func writeBundleGatewayError(c *gin.Context, err error) {
	status := infraerrors.Code(err)
	code, msg := infraerrors.Reason(err), infraerrors.Message(err)
	if status >= 500 {
		code, msg = "BUNDLE_UNAVAILABLE", "Virtual bundle is temporarily unavailable"
	}
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code, "message": msg}})
}

func (h VirtualBundleHandler) RegisterAdmin(r *gin.RouterGroup) {
	r.GET("/templates", h.templates)
	r.GET("", h.list)
	r.POST("", h.write(false))
	r.GET("/:group_id", h.get)
	r.PUT("/:group_id", h.write(true))
	r.DELETE("/:group_id", h.delete)
	r.POST("/:group_id/publish", h.publish)
	r.POST("/:group_id/state", h.state)
	r.POST("/:group_id/explain", h.explain)
	r.GET("/client-profiles", h.profiles)
	r.POST("/client-profiles", h.writeProfile(false))
	r.PUT("/client-profiles/:id", h.writeProfile(true))
	r.DELETE("/client-profiles/:id", h.deleteProfile)
	r.POST("/client-profiles/:id/reset", h.resetProfile)
	r.POST("/client-profiles/simulate", h.simulate)
}

func bundleParamID(c *gin.Context, param string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(param), 10, 64)
	if err != nil || id <= 0 {
		response.ErrorFrom(c, service.ErrBundleInvalid)
		return 0, false
	}
	return id, true
}

func bundleAdminResult(c *gin.Context, out any, err error) {
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, out)
}

func (h VirtualBundleHandler) templates(c *gin.Context) {
	templates, candidates, err := h.templateInventory(c.Request.Context())
	bundleAdminResult(c, gin.H{"templates": templates, "candidate_groups": candidates}, err)
}

func (h VirtualBundleHandler) templateInventory(ctx context.Context) ([]service.BundleTemplate, []service.BundleCandidateGroup, error) {
	graph, err := h.Keys.VirtualBundles().ReadBundleGraph(ctx, 0, false)
	if err != nil {
		return nil, nil, err
	}
	groups, err := h.Keys.BundleGroups(ctx)
	if err != nil {
		return nil, nil, err
	}
	policy, err := h.Settings.MediaStudioPolicy(ctx)
	if err != nil {
		return nil, nil, err
	}
	source := h.modelSource()
	modelInventory := map[int64]map[string][]string{}
	if source != nil {
		for _, g := range groups {
			if graph.Bundles[g.ID] != nil || g.IsSubscriptionType() {
				continue
			}
			modelInventory[g.ID] = map[string][]string{}
			for _, path := range []string{"/v1/chat/completions", "/v1/responses", "/v1/messages", "/v1/images/generations", "/v1/images/batches", "/v1/videos", "/v1/audio/speech", "/v1/stt"} {
				ep, _ := service.ClassifyBundleEndpoint(http.MethodPost, path)
				models, err := source(ctx, &g, ep)
				if err != nil {
					return nil, nil, err
				}
				for _, model := range models {
					if g.ModelAllowlist.Allows(model) && service.BundleAllowsModel(nil, policy.Models, ep, model) {
						modelInventory[g.ID][ep.Scope] = append(modelInventory[g.ID][ep.Scope], model)
					}
				}
			}
		}
	}
	templates, candidates := service.RecommendBundleTemplates(groups, graph.Bundles, modelInventory)
	return templates, candidates, nil
}

func (h VirtualBundleHandler) list(c *gin.Context) {
	g, err := h.Keys.VirtualBundles().ReadBundleGraph(c.Request.Context(), 0, true)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	state, tier, search := c.Query("state"), c.Query("tier"), strings.ToLower(strings.TrimSpace(c.Query("search")))
	out := []service.VirtualBundle{}
	for _, b := range g.Bundles {
		if (state == "" || state == b.State) && (tier == "" || tier == b.Tier) && (search == "" || strings.Contains(strings.ToLower(b.Name+" "+b.Description+" "+b.TemplateCode), search)) {
			out = append(out, *b)
		}
	}
	slices.SortFunc(out, func(a, b service.VirtualBundle) int {
		if n := b.UpdatedAt.Compare(a.UpdatedAt); n != 0 {
			return n
		}
		if a.GroupID < b.GroupID {
			return -1
		}
		return 1
	})
	response.Success(c, gin.H{"items": out})
}

func (h VirtualBundleHandler) get(c *gin.Context) {
	id, ok := bundleParamID(c, "group_id")
	if !ok {
		return
	}
	g, err := h.Keys.VirtualBundles().ReadBundleGraph(c.Request.Context(), id, true)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	b := g.Bundles[id]
	if b == nil {
		response.ErrorFrom(c, service.ErrBundleNotFound)
		return
	}
	type topologyNode struct {
		GroupID  int64  `json:"group_id"`
		Name     string `json:"name"`
		IsBundle bool   `json:"is_bundle"`
		Tier     string `json:"tier,omitempty"`
		Platform string `json:"platform,omitempty"`
	}
	var nodes []topologyNode
	for id, group := range g.Groups {
		n := topologyNode{GroupID: id, Name: group.Name, Platform: group.Platform}
		if child := g.Bundles[id]; child != nil {
			n.IsBundle = true
			n.Tier = child.Tier
			n.Platform = ""
		}
		nodes = append(nodes, n)
	}
	slices.SortFunc(nodes, func(a, b topologyNode) int {
		if a.GroupID < b.GroupID {
			return -1
		}
		return 1
	})
	response.Success(c, struct {
		*service.VirtualBundle
		Topology []topologyNode `json:"topology"`
	}{b, nodes})
}

func (h VirtualBundleHandler) write(update bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var id int64
		if update {
			var ok bool
			id, ok = bundleParamID(c, "group_id")
			if !ok {
				return
			}
		}
		var in service.VirtualBundleWrite
		if c.ShouldBindJSON(&in) != nil {
			response.ErrorFrom(c, service.ErrBundleInvalid)
			return
		}
		if !update && in.Routes == nil && in.TemplateCode != nil && *in.TemplateCode != "" {
			if !service.IsBundleTemplate(*in.TemplateCode) {
				response.ErrorFrom(c, service.ErrBundleInvalid)
				return
			}
			templates, _, err := h.templateInventory(c.Request.Context())
			if err != nil {
				response.ErrorFrom(c, err)
				return
			}
			for _, tmpl := range templates {
				if tmpl.Code != *in.TemplateCode {
					continue
				}
				routes, complete := service.BundleTemplateRoutes(tmpl)
				if in.PublishImmediately && !complete {
					response.ErrorFrom(c, service.ErrBundleNoRoute)
					return
				}
				in.Routes = &routes
				break
			}
		}
		result, err := h.Keys.VirtualBundles().WriteBundle(c.Request.Context(), id, in)
		bundleAdminResult(c, result, err)
	}
}

func (h VirtualBundleHandler) publish(c *gin.Context) {
	id, ok := bundleParamID(c, "group_id")
	if !ok {
		return
	}
	out, err := h.Keys.VirtualBundles().PublishBundle(c.Request.Context(), id)
	bundleAdminResult(c, out, err)
}

func (h VirtualBundleHandler) state(c *gin.Context) {
	id, ok := bundleParamID(c, "group_id")
	if !ok {
		return
	}
	var in struct {
		State string `json:"state"`
	}
	if c.ShouldBindJSON(&in) != nil {
		response.ErrorFrom(c, service.ErrBundleInvalid)
		return
	}
	out, err := h.Keys.VirtualBundles().SetBundleState(c.Request.Context(), id, in.State)
	bundleAdminResult(c, out, err)
}

func (h VirtualBundleHandler) delete(c *gin.Context) {
	id, ok := bundleParamID(c, "group_id")
	if !ok {
		return
	}
	bundleAdminResult(c, gin.H{"deleted": true}, h.Keys.VirtualBundles().DeleteBundle(c.Request.Context(), id))
}

type bundleSimulationInput struct {
	Path       string                     `json:"path"`
	Query      map[string]json.RawMessage `json:"query"`
	UserAgent  string                     `json:"user_agent"`
	Originator string                     `json:"originator"`
	Headers    map[string]string          `json:"headers"`
	Scope      string                     `json:"query_scope"`
	Format     string                     `json:"query_format"`
}

func (in bundleSimulationInput) client() service.BundleClientInput {
	q := url.Values{}
	for k, raw := range in.Query {
		var single string
		if json.Unmarshal(raw, &single) == nil {
			q.Set(k, single)
			continue
		}
		var many []string
		if json.Unmarshal(raw, &many) == nil {
			q[k] = many
		}
	}
	if in.Scope != "" {
		q.Set("scope", in.Scope)
	}
	if in.Format != "" {
		q.Set("format", in.Format)
	}
	if in.Path == "" {
		in.Path = "/v1/models"
	}
	headers := http.Header{}
	for k, v := range in.Headers {
		headers.Set(k, v)
	}
	return service.BundleClientInput{Path: in.Path, Query: q, UserAgent: in.UserAgent, Originator: in.Originator, Headers: headers}
}

func (h VirtualBundleHandler) explain(c *gin.Context) {
	id, ok := bundleParamID(c, "group_id")
	if !ok {
		return
	}
	var in struct {
		Draft  bool                   `json:"use_draft"`
		Path   string                 `json:"endpoint_path"`
		Method string                 `json:"http_method"`
		Model  string                 `json:"model"`
		Client *bundleSimulationInput `json:"simulate_client"`
	}
	if c.ShouldBindJSON(&in) != nil {
		response.ErrorFrom(c, service.ErrBundleInvalid)
		return
	}
	ctx := c.Request.Context()
	store := h.Keys.VirtualBundles()
	g, err := store.ReadBundleGraph(ctx, id, in.Draft)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if g.Bundles[id] == nil {
		response.ErrorFrom(c, service.ErrBundleNotFound)
		return
	}
	policy, err := h.Settings.MediaStudioPolicy(ctx)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	ep, supported := service.ClassifyBundleEndpoint(strings.ToUpper(in.Method), in.Path)
	d, resolveErr := g.Resolve(id, ep, in.Model, in.Draft, true, false, 0, func(*service.Group) bool { return service.BundleAllowsModel(nil, policy.Models, ep, in.Model) })
	if !supported || ep.Directory {
		resolveErr = service.ErrBundleEndpoint
	}
	if resolveErr == nil && d.ResolvedPlatform == service.PlatformComposite && h.Composite != nil && in.Model != "" {
		composite, err := h.Composite.Resolve(ctx, d.LeafGroupID, in.Model, bundleCompositeEndpoint(ep.Scope))
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if composite.OAuthAmbiguous() {
			resolveErr = service.ErrBundleNoRoute
		} else if composite.TargetPlatform != "" {
			d.ResolvedPlatform = composite.TargetPlatform
		}
	}
	type explanation struct {
		service.ResolvedBundleDecision
		Matched      bool   `json:"matched"`
		Capability   string `json:"capability_domain"`
		Endpoint     string `json:"endpoint_scope"`
		RejectReason string `json:"reject_reason"`
		Simulation   any    `json:"client_profile_simulation,omitempty"`
	}
	out := explanation{ResolvedBundleDecision: d, Matched: resolveErr == nil, Capability: ep.Capability, Endpoint: ep.Scope}
	if resolveErr != nil {
		out.RejectReason = infraerrors.Reason(resolveErr)
	}
	if in.Client != nil {
		profiles, err := store.BundleProfiles(ctx)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		sel := service.SelectBundleClient(profiles, in.Client.client())
		models, err := g.Catalog(ctx, id, nil, nil, policy.Models, in.Draft, true, h.modelSource())
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		filtered := service.FilterBundleCatalog(models, sel)
		visible, hidden := []string{}, []string{}
		for _, m := range models {
			shown := slices.ContainsFunc(filtered, func(x service.BundleCatalogModel) bool { return x.ID == m.ID })
			if shown {
				visible = append(visible, m.ID)
			} else {
				hidden = append(hidden, m.ID)
			}
		}
		out.Simulation = gin.H{"matched_profile_code": sel.Code, "matched_profile_name": sel.Name, "response_format": sel.Format, "visible_model_count": len(visible), "hidden_model_count": len(hidden), "sample_visible_models": visible[:min(10, len(visible))], "sample_hidden_models": hidden[:min(10, len(hidden))]}
	}
	response.Success(c, out)
}

func (h VirtualBundleHandler) profiles(c *gin.Context) {
	out, err := h.Keys.VirtualBundles().BundleProfiles(c.Request.Context())
	bundleAdminResult(c, gin.H{"items": out}, err)
}
func (h VirtualBundleHandler) writeProfile(update bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var id int64
		if update {
			var ok bool
			id, ok = bundleParamID(c, "id")
			if !ok {
				return
			}
		}
		var profile service.BundleClientProfile
		if c.ShouldBindJSON(&profile) != nil {
			response.ErrorFrom(c, service.ErrBundleProfile)
			return
		}
		out, err := h.Keys.VirtualBundles().SaveBundleProfile(c.Request.Context(), id, profile)
		bundleAdminResult(c, out, err)
	}
}
func (h VirtualBundleHandler) deleteProfile(c *gin.Context) {
	id, ok := bundleParamID(c, "id")
	if !ok {
		return
	}
	bundleAdminResult(c, gin.H{"deleted": true}, h.Keys.VirtualBundles().DeleteBundleProfile(c.Request.Context(), id))
}
func (h VirtualBundleHandler) resetProfile(c *gin.Context) {
	id, ok := bundleParamID(c, "id")
	if !ok {
		return
	}
	out, err := h.Keys.VirtualBundles().ResetBundleProfile(c.Request.Context(), id)
	bundleAdminResult(c, out, err)
}
func (h VirtualBundleHandler) simulate(c *gin.Context) {
	var in bundleSimulationInput
	if c.ShouldBindJSON(&in) != nil {
		response.ErrorFrom(c, service.ErrBundleProfile)
		return
	}
	profiles, err := h.Keys.VirtualBundles().BundleProfiles(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	selection := service.SelectBundleClient(profiles, in.client())
	response.Success(c, selection)
}

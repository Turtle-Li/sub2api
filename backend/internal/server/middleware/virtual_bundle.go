package middleware

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type BundleDirectoryHandler func(*gin.Context, *service.APIKey, service.BundleGraph, []string, service.MediaStudioPolicySnapshot)

type BundleMediaOwner func(context.Context, int64, int64, int64, string, string) (int64, string, error)

func BundleGateway(keys *service.APIKeyService, settings *service.SettingService, directory BundleDirectoryHandler, cachedOwner BundleMediaOwner) gin.HandlerFunc {
	return func(c *gin.Context) {
		key, ok := GetAPIKeyFromContext(c)
		if !ok || !key.IsBundleCredential {
			c.Next()
			return
		}
		if key.GroupID == nil || keys.VirtualBundles() == nil {
			abortBundle(c, service.ErrBundleDisabled)
			return
		}
		ctx := c.Request.Context()
		entry := *key.GroupID
		store := keys.VirtualBundles()
		graph, err := store.ReadBundleGraph(ctx, entry, false)
		if err != nil {
			abortBundle(c, err)
			return
		}
		bundle := graph.Bundles[entry]
		if bundle == nil || !graph.Enabled || bundle.State != "published" || graph.Groups[entry] == nil || !graph.Groups[entry].IsActive() || key.IsTeamCredential() && !bundle.AllowTeam {
			abortBundle(c, service.ErrBundleDisabled)
			return
		}
		ep, supported := service.ClassifyBundleEndpoint(c.Request.Method, c.Request.URL.Path)
		if !supported {
			abortBundle(c, service.ErrBundleEndpoint)
			return
		}
		if key.IsTeamCredential() && ep.Async {
			abortBundle(c, service.ErrBundleTeamAsync)
			return
		}
		fresh, err := keys.RefreshBundleKey(ctx, key)
		if err != nil {
			abortBundle(c, err)
			return
		}
		scopes, err := store.BundleKeyScopes(ctx, key.ID)
		if err != nil {
			abortBundle(c, err)
			return
		}
		if !ep.Directory && len(scopes) > 0 && !slices.Contains(scopes, ep.Capability) {
			abortBundle(c, service.ErrBundleCapabilityDenied)
			return
		}
		policy, err := settings.MediaStudioPolicy(ctx)
		if err != nil {
			abortBundle(c, err)
			return
		}
		if ep.Directory {
			if directory == nil {
				abortBundle(c, service.ErrBundleEndpoint)
				return
			}
			directory(c, fresh, graph, scopes, policy)
			c.Abort()
			return
		}
		if c.Request.Method == http.MethodGet && c.Request.URL.Path == "/v1/images/batches" {
			candidates, err := store.BundleBatchJobRoutes(ctx, fresh.UserID, fresh.ID, entry)
			if err != nil {
				abortBundle(c, err)
				return
			}
			listing := service.BundleBatchJobListing{EntryGroupID: entry}
			for _, candidate := range candidates {
				if !service.BundleAllowsModel(fresh, policy.Models, ep, candidate.Model) {
					continue
				}
				if _, err := graph.Resolve(entry, ep, candidate.Model, false, false, false, candidate.LeafGroupID, nil); err == nil {
					listing.Routes = append(listing.Routes, candidate)
				}
			}
			c.Set(string(ContextKeyAPIKey), fresh)
			c.Request = c.Request.WithContext(service.WithBundleBatchJobListing(ctx, listing))
			c.Next()
			return
		}
		if c.Request.Method == http.MethodGet && c.Request.URL.Path == "/v1/images/batches/models" {
			groups := []int64{}
			for id, group := range graph.Groups {
				if graph.Bundles[id] == nil && service.BundleGroupSupports(group, ep) {
					groups = append(groups, id)
				}
			}
			slices.Sort(groups)
			listing := service.BundleBatchModelListing{LeafGroups: groups, Allows: func(id int64, model string) bool {
				if !service.BundleAllowsModel(fresh, policy.Models, ep, model) {
					return false
				}
				decision, err := graph.Resolve(entry, ep, model, false, false, false, 0, nil)
				return err == nil && decision.LeafGroupID == id
			}}
			c.Set(string(ContextKeyAPIKey), fresh)
			c.Request = c.Request.WithContext(service.WithBundleBatchModelListing(ctx, listing))
			c.Next()
			return
		}
		var model string
		var requiredLeaf int64
		if task := bundleRequestTaskID(c, ep); task != "" {
			requiredLeaf, model, err = store.BundleMediaOwner(ctx, fresh.UserID, fresh.ID, entry, ep.Scope, task)
			if (ep.Scope == "images_realtime" || ep.Scope == "videos") && cachedOwner != nil && errors.Is(err, service.ErrBundleNoRoute) {
				requiredLeaf, model, err = cachedOwner(ctx, fresh.UserID, fresh.ID, entry, ep.Scope, task)
			}
			if err != nil {
				abortBundle(c, err)
				return
			}
		} else if name := groupModelAllowlistModelFromParams(c); name != "" {
			model = name
		} else if c.Request.Method == http.MethodPost || c.Request.Method == http.MethodPut || c.Request.Method == http.MethodPatch {
			candidates, done := groupModelAllowlistModelsFromBody(c)
			if !done {
				return
			}
			for _, candidate := range candidates {
				if model != "" && model != candidate {
					abortBundle(c, service.ErrBundleNoRoute)
					return
				}
				model = candidate
			}
		}
		// The native Grok STT endpoint does not require a model in multipart
		// uploads and records usage under its fixed endpoint model.
		if ep.Scope == "audio_transcriptions" {
			model = service.GrokTranscriptionModel
		}
		if model == "" && c.Request.Method == http.MethodPost && !strings.HasPrefix(c.Request.URL.Path, "/v1/custom-voices") {
			abortBundle(c, service.ErrBundleNoRoute)
			return
		}
		if fresh.IsTeamCredential() && ep.Scope == "images_realtime" && (model == service.MuseImageModel || service.IsBatchImageBridgeOrCrossPlatformModel(model) && !service.IsGeminiImageModel(model)) {
			abortBundle(c, service.ErrBundleTeamAsync)
			return
		}
		if !service.BundleAllowsModel(fresh, policy.Models, ep, model) {
			abortBundle(c, service.ErrBundleNoRoute)
			return
		}
		d, err := graph.Resolve(entry, ep, model, false, false, fresh.IsTeamCredential(), requiredLeaf, nil)
		if err != nil {
			abortBundle(c, err)
			return
		}
		leaf, err := keys.BundleLeaf(ctx, d.LeafGroupID)
		if err != nil {
			abortBundle(c, err)
			return
		}
		if !service.BundleGroupSupports(leaf, ep) || model != "" && !leaf.ModelAllowlist.Allows(model) {
			abortBundle(c, service.ErrBundleNoRoute)
			return
		}
		// A projection is private to this request. Store the decision separately
		// so entry authorization and leaf pricing never share an identity field.
		projectedGroup := *leaf
		projectedGroup.FallbackGroupID = nil
		projectedGroup.FallbackGroupIDOnInvalidRequest = nil
		d.Leaf, d.Entry = &projectedGroup, fresh.Group
		projectedKey := *fresh
		projectedKey.Group, projectedKey.GroupID = &projectedGroup, &d.LeafGroupID
		projectedKey.BundleDecision = &d
		c.Set(string(ContextKeyAPIKey), &projectedKey)
		ctx = context.WithValue(service.WithBundleDecision(ctx, d), ctxkey.Group, &projectedGroup)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func bundleRequestTaskID(c *gin.Context, ep service.BundleEndpoint) string {
	switch ep.Scope {
	case "images_realtime":
		return c.Param("task_id")
	case "images_batch":
		return c.Param("id")
	case "videos":
		return c.Param("request_id")
	}
	return ""
}

func abortBundle(c *gin.Context, err error) {
	status := infraerrors.Code(err)
	if status >= 500 {
		AbortWithError(c, status, "BUNDLE_UNAVAILABLE", "Virtual bundle is temporarily unavailable")
		return
	}
	AbortWithError(c, status, infraerrors.Reason(err), infraerrors.Message(err))
}

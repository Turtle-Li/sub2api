package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

type VirtualBundleStore interface {
	ReadBundleGraph(context.Context, int64, bool) (BundleGraph, error)
	WriteBundle(context.Context, int64, VirtualBundleWrite) (*VirtualBundle, error)
	PublishBundle(context.Context, int64) (*VirtualBundle, error)
	SetBundleState(context.Context, int64, string) (*VirtualBundle, error)
	DeleteBundle(context.Context, int64) error
	BundleProfiles(context.Context) ([]BundleClientProfile, error)
	SaveBundleProfile(context.Context, int64, BundleClientProfile) (BundleClientProfile, error)
	DeleteBundleProfile(context.Context, int64) error
	ResetBundleProfile(context.Context, int64) (BundleClientProfile, error)
	BundleKeyScopes(context.Context, int64) ([]string, error)
	BundleMediaOwner(context.Context, int64, int64, int64, string, string) (int64, string, error)
	BundleBatchJobRoutes(context.Context, int64, int64, int64) ([]BundleBatchJobRoute, error)
}

type BundleBatchJobRoute struct {
	LeafGroupID int64  `json:"leaf_group_id"`
	Model       string `json:"model"`
}

type bundleBatchJobListingKey struct{}

type BundleBatchJobListing struct {
	EntryGroupID int64
	Routes       []BundleBatchJobRoute
}

func WithBundleBatchJobListing(ctx context.Context, listing BundleBatchJobListing) context.Context {
	return context.WithValue(ctx, bundleBatchJobListingKey{}, listing)
}

func BundleBatchJobListingFromContext(ctx context.Context) (BundleBatchJobListing, bool) {
	listing, ok := ctx.Value(bundleBatchJobListingKey{}).(BundleBatchJobListing)
	return listing, ok
}

type bundleBatchModelListingKey struct{}

type BundleBatchModelListing struct {
	LeafGroups []int64
	Allows     func(leaf int64, model string) bool
}

func WithBundleBatchModelListing(ctx context.Context, listing BundleBatchModelListing) context.Context {
	return context.WithValue(ctx, bundleBatchModelListingKey{}, listing)
}

func BundleBatchModelListingFromContext(ctx context.Context) (BundleBatchModelListing, bool) {
	listing, ok := ctx.Value(bundleBatchModelListingKey{}).(BundleBatchModelListing)
	return listing, ok
}

func (s *APIKeyService) VirtualBundles() VirtualBundleStore {
	if s == nil {
		return nil
	}
	store, _ := s.apiKeyRepo.(VirtualBundleStore)
	return store
}

func (s *APIKeyService) BundleGroups(ctx context.Context) ([]Group, error) {
	return s.groupRepo.ListActive(ctx)
}

// RefreshBundleKey bypasses the auth cache when rechecking live ownership.
// Copy request-local team project attribution rather than rebuilding it from
// an untrusted header after authentication.
func (s *APIKeyService) RefreshBundleKey(ctx context.Context, current *APIKey) (*APIKey, error) {
	fresh, err := s.apiKeyRepo.GetByKeyForAuth(ctx, current.Key)
	if err != nil {
		return nil, err
	}
	if fresh.ID != current.ID || !fresh.IsBundleCredential || fresh.Group == nil || !fresh.Group.IsActive() ||
		!slices.Equal(fresh.IPWhitelist, current.IPWhitelist) || !slices.Equal(fresh.IPBlacklist, current.IPBlacklist) || (fresh.Quota > 0 && fresh.QuotaUsed >= fresh.Quota) || fresh.GroupID == nil || current.GroupID == nil || *fresh.GroupID != *current.GroupID || !fresh.IsActive() || fresh.IsExpired() || fresh.User == nil || !fresh.User.IsActive() || !fresh.User.CanBindGroup(*fresh.GroupID, fresh.Group != nil && fresh.Group.IsExclusive) {
		return nil, ErrBundleDisabled
	}
	if fresh.IsTeamCredential() {
		var headers []string
		if current.TeamAttribution != nil {
			headers = current.TeamAttribution.projectHeaders
		}
		return s.AuthorizeTeamGatewayKey(ctx, fresh, headers)
	}
	return fresh, nil
}

func (s *APIKeyService) BundleLeaf(ctx context.Context, id int64) (*Group, error) {
	return s.groupRepo.GetByIDLite(ctx, id)
}

type bundleCachedMediaOwner struct {
	Leaf  int64  `json:"leaf"`
	Model string `json:"model"`
}

func bundleScopedMediaSession(ctx context.Context, id string, user, key int64) string {
	session := GrokMediaVideoRequestSessionHash(id, user, key)
	if d, ok := BundleDecisionFromContext(ctx); ok && session != "" {
		return bundleMediaOwnerKey(session, d.EntryGroupID, d.Endpoint.Scope)
	}
	return session
}

func bundleMediaOwnerKey(session string, entry int64, scope string) string {
	return fmt.Sprintf("bundle-media:%d:%s:%s", entry, scope, session)
}

func (s *OpenAIGatewayService) BundleCachedMediaOwner(ctx context.Context, user, key, entry int64, scope, id string) (int64, string, error) {
	session := GrokMediaVideoRequestSessionHash(id, user, key)
	if s == nil || s.cache == nil || session == "" || entry <= 0 {
		return 0, "", ErrBundleNoRoute
	}
	payload, err := s.cache.GetGrokVideoPendingBilling(ctx, "bundle-owner:"+bundleMediaOwnerKey(session, entry, scope))
	if err != nil {
		return 0, "", err
	}
	if len(payload) == 0 {
		return 0, "", ErrBundleNoRoute
	}
	var owner bundleCachedMediaOwner
	if err := json.Unmarshal(payload, &owner); err != nil {
		return 0, "", err
	}
	if owner.Leaf <= 0 || owner.Model == "" {
		return 0, "", ErrBundleNoRoute
	}
	return owner.Leaf, owner.Model, nil
}

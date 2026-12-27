package handler

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *TeamWorkspaceHandler) characterCardStore(c *gin.Context) (service.DigitalAssetStore, int64) {
	actor, ok := resolveCallerUserIDForAssets(c)
	if !ok {
		response.Error(c, 401, "请先登录")
		return nil, 0
	}
	store, ok := h.repo.(service.DigitalAssetStore)
	if !ok {
		response.ErrorFrom(c, service.ErrTeamDisabled)
		return nil, 0
	}
	c.Header("Cache-Control", "private, no-store")
	return store, actor
}

// Assembly requires an explicit grant on every binding. For reads an expired grant
// only removes that binding, and an operational failure still fails the request.
func loadCharacterBindings(ctx context.Context, store service.DigitalAssetStore, actor int64, ids []string, strict bool) (service.CharacterCardBindings, error) {
	visible := make(service.CharacterCardBindings)
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := visible[id]; ok {
			continue
		}
		a, err := store.GetDigitalAssetForUser(ctx, actor, id)
		if errors.Is(err, service.ErrDigitalAssetNotFound) || errors.Is(err, service.ErrDigitalAssetForbidden) {
			if strict {
				return nil, service.ErrDigitalAssetNotFound
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		visible[id] = a
	}
	return visible, nil
}

// The SQL store preloads these in a single scoped batch. Other stores can use
// the same visibility-checked single-asset API once per distinct reference.
func hydrateCards(ctx context.Context, store service.DigitalAssetStore, actor int64, cards []service.DigitalAsset) error {
	return service.HydrateCharacterCards(cards, func(ids []string) (service.CharacterCardBindings, error) {
		return loadCharacterBindings(ctx, store, actor, ids, false)
	})
}

func (h *TeamWorkspaceHandler) ListCharacterCards(c *gin.Context) {
	store, actor := h.characterCardStore(c)
	if store == nil {
		return
	}
	scope := service.DigitalAssetAccessScope(strings.ToLower(strings.TrimSpace(c.DefaultQuery("space", c.Query("scope")))))
	switch scope {
	case "", "all":
		scope = ""
	case service.DigitalAssetAccessScopePersonal, service.DigitalAssetAccessScopeTeam, service.DigitalAssetAccessScopeTeamShared:
	default:
		response.ErrorFrom(c, service.ErrDigitalAssetInvalid)
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil || limit < 1 {
		response.ErrorFrom(c, service.ErrDigitalAssetInvalid)
		return
	}
	limit = min(limit, 100)
	filter := service.DigitalAssetListFilter{
		Query: strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c.Query("q")), "@")),
		Limit: limit, AssetType: service.DigitalAssetTypeCharacterCard, AccessScope: scope,
	}
	ctx := c.Request.Context()
	items, err := store.ListUsableDigitalAssets(ctx, actor, filter)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	cards := make([]service.DigitalAsset, 0, len(items))
	for _, a := range items {
		if a.AssetType == service.DigitalAssetTypeCharacterCard && (scope == "" || a.AccessScope == scope) {
			cards = append(cards, a)
			if len(cards) == limit {
				break
			}
		}
	}
	if err := hydrateCards(ctx, store, actor, cards); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	bundles := make([]*service.CharacterCardBundle, 0, len(cards))
	for i := range cards {
		b := cards[i].CharacterCard
		if err := (service.CharacterResolver{Store: store}).CheckVoice(ctx, actor, b); err != nil {
			response.ErrorFrom(c, err)
			return
		}
		bundles = append(bundles, b)
	}
	if isCharacterGateway(c) {
		c.JSON(200, gin.H{"object": "list", "data": bundles, "usage_guide": "使用 asset.id 或 @handle 调用 /v1/digital-assets/characters/resolve"})
		return
	}
	response.Success(c, gin.H{"items": bundles})
}

func (h *TeamWorkspaceHandler) GetCharacterCardBundle(c *gin.Context) {
	store, actor := h.characterCardStore(c)
	if store == nil {
		return
	}
	token := c.DefaultQuery("ref", c.Param("public_id"))
	b, err := (service.CharacterResolver{Store: store}).ResolveBundle(c.Request.Context(), actor, token)
	characterResult(c, b, err)
}

func isCharacterGateway(c *gin.Context) bool {
	return strings.HasPrefix(c.FullPath(), "/v1/digital-assets")
}
func characterResult(c *gin.Context, data any, err error) {
	var ambiguous *service.AmbiguousCharacterError
	if errors.As(err, &ambiguous) {
		body := gin.H{"code": 409, "reason": "CHARACTER_HANDLE_AMBIGUOUS", "message": "角色标识重复，请选择资产 ID", "candidates": ambiguous.Candidates}
		if isCharacterGateway(c) {
			c.JSON(409, gin.H{"error": body, "candidates": ambiguous.Candidates})
		} else {
			c.JSON(409, body)
		}
		return
	}
	if err != nil {
		if isCharacterGateway(c) && errors.Is(err, service.ErrCharacterNotFound) {
			c.JSON(404, gin.H{"error": gin.H{"reason": "CHARACTER_NOT_FOUND", "message": "角色不存在或无权使用"}})
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	if isCharacterGateway(c) {
		c.JSON(200, data)
		return
	}
	response.Success(c, data)
}

func (h *TeamWorkspaceHandler) ResolveCharacterCards(c *gin.Context) {
	store, actor := h.characterCardStore(c)
	if store == nil {
		return
	}
	q, ok := teamBody[service.CharacterResolveRequest](c)
	if !ok {
		return
	}
	p, err := (service.CharacterResolver{Store: store}).ResolveCharacterCards(c.Request.Context(), actor, q)
	characterResult(c, p, err)
}

func (h *TeamWorkspaceHandler) AssembleCharacterCard(c *gin.Context) {
	store, actor := h.characterCardStore(c)
	if store == nil {
		return
	}
	req, ok := teamBody[service.CharacterCardAssembleRequest](c)
	if !ok {
		return
	}
	if req.Space == "" {
		req.Space = service.DigitalAssetSpacePersonal
	}
	validScope := (req.Space == service.DigitalAssetSpacePersonal && req.TeamID == 0) ||
		(req.Space == service.DigitalAssetSpaceTeam && req.TeamID > 0)
	if !validScope {
		response.ErrorFrom(c, service.ErrDigitalAssetInvalid)
		return
	}
	in := service.DigitalAssetCreate{AssetType: service.DigitalAssetTypeCharacterCard, Name: req.Name, Description: req.Description, Tags: req.Tags, Spec: req.Spec}
	if err := in.Validate(); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	spec, err := service.NormalizeCharacterCardSpec(in.Name, in.Spec)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	ctx := c.Request.Context()
	visible, err := loadCharacterBindings(ctx, store, actor, spec.BindingIDs(), true)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if err := visible.Verify(&spec); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	in.Spec = spec.Map()
	var card *service.DigitalAsset
	if req.Space == service.DigitalAssetSpaceTeam {
		card, err = store.CreateTeamDigitalAsset(ctx, req.TeamID, actor, in)
	} else {
		card, err = store.CreatePersonalDigitalAsset(ctx, actor, in)
	}
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	bundle := card.CharacterCard
	if bundle == nil {
		bundle = service.BuildCharacterCardBundle(*card, spec, visible)
	}
	if err := (service.CharacterResolver{Store: store}).CheckVoice(ctx, actor, bundle); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Created(c, bundle)
}

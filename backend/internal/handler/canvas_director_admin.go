package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type canvasDirectorPolicyStore interface {
	CanvasDirectorGatewayConfig() *config.Config
	CanvasDirectorModelPolicy(context.Context) (service.CanvasDirectorModelPolicySnapshot, error)
	UpdateCanvasDirectorModelPolicy(context.Context, service.CanvasDirectorModelPolicyUpdate) (service.CanvasDirectorModelPolicySnapshot, error)
}

type canvasDirectorAdminGroupDTO struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	Platform       string   `json:"platform"`
	RateMultiplier float64  `json:"rate_multiplier"`
	IsExclusive    bool     `json:"is_exclusive"`
	Models         []string `json:"models"`
}

type canvasDirectorAdminCatalogDTO struct {
	CreativeCanvasEnabled bool                          `json:"creative_canvas_enabled"`
	PlaygroundEnabled     bool                          `json:"playground_enabled"`
	Groups                []canvasDirectorAdminGroupDTO `json:"groups"`
}

func (h *ModelPlazaHandler) AdminCanvasDirectorModels(store canvasDirectorPolicyStore) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		ctx := c.Request.Context()
		if c.Request.Method == http.MethodGet {
			snapshot, err := store.CanvasDirectorModelPolicy(ctx)
			if response.ErrorFrom(c, err) {
				return
			}
			cfg := store.CanvasDirectorGatewayConfig()
			groups, err := h.plazaService.ListGroups(ctx)
			if response.ErrorFrom(c, err) {
				return
			}
			catalog := buildCanvasDirectorAdminCatalog(cfg, groups, c.GetHeader("Accept-Language"))
			c.Writer.Header().Add("Vary", "Accept-Language")
			response.Success(c, gin.H{
				"revision": snapshot.Revision,
				"policy":   snapshot.Policy,
				"catalog":  catalog,
			})
			return
		}
		update, ok := decodeCanvasDirectorPolicyUpdate(c)
		if !ok {
			response.ErrorFrom(c, service.ErrCanvasDirectorPolicyInvalid)
			return
		}
		snapshot, err := store.UpdateCanvasDirectorModelPolicy(ctx, update)
		if !response.ErrorFrom(c, err) {
			response.Success(c, snapshot)
		}
	}
}

func buildCanvasDirectorAdminCatalog(cfg *config.Config, groups []service.PlazaGroup, lang string) canvasDirectorAdminCatalogDTO {
	out := canvasDirectorAdminCatalogDTO{
		CreativeCanvasEnabled: cfg != nil && cfg.Gateway.CreativeCanvasEnabled,
		PlaygroundEnabled:     cfg != nil && cfg.Gateway.PlaygroundEnabled,
		Groups:                make([]canvasDirectorAdminGroupDTO, 0, len(groups)),
	}
	for _, group := range groups {
		g := group.SourceGroup
		if !service.IsCanvasDirectorGroupEligible(cfg, g) {
			continue
		}
		models := make([]string, 0, len(group.Models))
		for _, model := range group.Models {
			if !service.IsPlaygroundTextModel(model) || !g.ModelAllowlist.Allows(model.Name) {
				continue
			}
			protocols, _, _ := playgroundModelMetadata(g.Platform, model)
			if len(protocols) == 0 {
				continue
			}
			models = append(models, model.Name)
		}
		if len(models) == 0 {
			continue
		}
		name, desc := group.I18n.Localize(lang, group.Name, group.Description)
		out.Groups = append(out.Groups, canvasDirectorAdminGroupDTO{
			ID:             g.ID,
			Name:           name,
			Description:    desc,
			Platform:       g.Platform,
			RateMultiplier: g.RateMultiplier,
			IsExclusive:    g.IsExclusive,
			Models:         models,
		})
	}
	if len(out.Groups) > 0 {
		refs := make([]service.CanvasDirectorCatalogGroupRef, len(out.Groups))
		for i, g := range out.Groups {
			refs[i] = service.CanvasDirectorCatalogGroupRef{
				GroupID:        g.ID,
				Name:           g.Name,
				Platform:       g.Platform,
				RateMultiplier: g.RateMultiplier,
				Models:         g.Models,
			}
		}
		selected := service.SelectCanvasDirectorLatestModels(refs)
		curated := make([]canvasDirectorAdminGroupDTO, 0, len(selected))
		for _, sel := range selected {
			g := out.Groups[sel.GroupIndex]
			kept := make([]string, len(sel.ModelIndices))
			for i, mi := range sel.ModelIndices {
				kept[i] = g.Models[mi]
			}
			g.Models = kept
			curated = append(curated, g)
		}
		out.Groups = curated
	}
	return out
}

func decodeCanvasDirectorPolicyUpdate(c *gin.Context) (service.CanvasDirectorModelPolicyUpdate, bool) {
	var request struct {
		ExpectedRevision string                             `json:"expected_revision"`
		Policy           *service.CanvasDirectorModelPolicy `json:"policy"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || request.Policy == nil || len(request.ExpectedRevision) != sha256.Size*2 {
		return service.CanvasDirectorModelPolicyUpdate{}, false
	}
	if _, err := hex.DecodeString(request.ExpectedRevision); err != nil {
		return service.CanvasDirectorModelPolicyUpdate{}, false
	}
	if !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return service.CanvasDirectorModelPolicyUpdate{}, false
	}
	return service.CanvasDirectorModelPolicyUpdate{
		ExpectedRevision: request.ExpectedRevision,
		Policy:           *request.Policy,
	}, true
}

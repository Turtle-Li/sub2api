package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const mediaStudioPolicyContext = "media_studio_policy_settings"

type mediaStudioPolicyReader interface {
	MediaStudioPolicy(context.Context) (service.MediaStudioPolicySnapshot, error)
}

type mediaStudioPolicyEditor interface {
	mediaStudioPolicyReader
	UpdateMediaStudioPolicy(context.Context, service.MediaStudioPolicyChange) (service.MediaStudioPolicySnapshot, error)
}

// Attach only to new-generation and catalogue routes for the two workspaces.
// Studio Agent uses this policy too. History, generic gateway calls and idempotent replays need no read.
func MediaStudioPolicyRoutes(settings *service.SettingService) gin.HandlerFunc {
	return func(c *gin.Context) {
		if settings != nil {
			c.Set(mediaStudioPolicyContext, settings)
		}
		c.Next()
	}
}

func loadMediaStudioPolicy(c *gin.Context) (service.MediaStudioPolicy, error) {
	value, _ := c.Get(mediaStudioPolicyContext)
	reader, ok := value.(mediaStudioPolicyReader)
	if !ok {
		return service.MediaStudioPolicy{}, nil
	}
	if cached, ok := reader.(interface {
		MediaCatalogueDisplay(context.Context) (service.MediaStudioPolicySnapshot, error)
	}); ok && c.Request.Method == http.MethodGet {
		snapshot, err := cached.MediaCatalogueDisplay(c.Request.Context())
		return snapshot.Models, err
	}
	snapshot, err := reader.MediaStudioPolicy(c.Request.Context())
	return snapshot.Models, err
}

func loadVideoStudioPolicy(c *gin.Context) (service.MediaStudioPolicy, error) {
	v, _ := c.Get(mediaStudioPolicyContext)
	if reader, ok := v.(interface {
		CurrentMediaCatalogueDisplay(context.Context) (service.MediaStudioPolicySnapshot, error)
	}); ok && c.Request.Method == http.MethodGet {
		snapshot, err := reader.CurrentMediaCatalogueDisplay(c.Request.Context())
		return snapshot.Models, err
	}
	return loadMediaStudioPolicy(c)
}

func (h *OpenAIGatewayHandler) AdminMediaStudioPolicy(settings mediaStudioPolicyEditor) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		ctx := c.Request.Context()
		if c.Request.Method == http.MethodGet {
			snapshot, err := settings.MediaStudioPolicy(ctx)
			if !response.ErrorFrom(c, err) {
				response.Success(c, gin.H{"policy": snapshot, "video": service.MediaStudioVideoAdminConfig(h.cfg)})
			}
			return
		}
		change, ok := decodeMediaStudioPolicyChange(c)
		if !ok {
			response.ErrorFrom(c, service.ErrMediaStudioPolicyInvalid)
			return
		}
		snapshot, err := settings.UpdateMediaStudioPolicy(ctx, change)
		if !response.ErrorFrom(c, err) {
			response.Success(c, snapshot)
		}
	}
}

func decodeMediaStudioPolicyChange(c *gin.Context) (service.MediaStudioPolicyChange, bool) {
	var request struct {
		ExpectedRevision string                  `json:"expected_revision"`
		Kind             service.MediaStudioKind `json:"kind"`
		Model            string                  `json:"model"`
		Policy           struct {
			PlazaStatus      string                                      `json:"plaza_status"`
			ReplacementModel string                                      `json:"replacement_model"`
			PlazaNoticeUntil string                                      `json:"plaza_notice_until"`
			Disabled         *bool                                       `json:"disabled"`
			OfficialPrices   map[string]service.MediaStudioOfficialPrice `json:"official_prices"`
		} `json:"policy"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || request.Policy.Disabled == nil || request.Policy.OfficialPrices == nil || len(request.ExpectedRevision) != sha256.Size*2 {
		return service.MediaStudioPolicyChange{}, false
	}
	if _, err := hex.DecodeString(request.ExpectedRevision); err != nil {
		return service.MediaStudioPolicyChange{}, false
	}
	if !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return service.MediaStudioPolicyChange{}, false
	}
	return service.MediaStudioPolicyChange{
		ExpectedRevision: request.ExpectedRevision, Kind: request.Kind, Model: request.Model,
		Policy: service.MediaStudioModelPolicy{Disabled: *request.Policy.Disabled, OfficialPrices: request.Policy.OfficialPrices,
			PlazaStatus: request.Policy.PlazaStatus, ReplacementModel: request.Policy.ReplacementModel, PlazaNoticeUntil: request.Policy.PlazaNoticeUntil},
	}, true
}

package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type studioAgentGuideReader interface {
	StudioAgentGuide(ctx context.Context, kind string) (service.StudioAgentGuideSnapshot, error)
}

type studioAgentGuideEditor interface {
	studioAgentGuideReader
	UpdateStudioAgentGuide(ctx context.Context, update service.StudioAgentGuideUpdate) (service.StudioAgentGuideSnapshot, error)
}

const studioAgentGuideMaxBodyBytes = 192 << 10

func (h *OpenAIGatewayHandler) AdminMediaStudioAgentGuide(settings studioAgentGuideEditor) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		ctx := c.Request.Context()
		if c.Request.Method == http.MethodGet {
			kind := strings.TrimSpace(c.Query("kind"))
			if !service.StudioAgentKind(kind) {
				response.ErrorFrom(c, service.ErrStudioAgentGuideInvalid)
				return
			}
			snapshot, err := settings.StudioAgentGuide(ctx, kind)
			if !response.ErrorFrom(c, err) {
				response.Success(c, snapshot)
			}
			return
		}
		update, ok := decodeStudioAgentGuideUpdate(c)
		if !ok {
			response.ErrorFrom(c, service.ErrStudioAgentGuideInvalid)
			return
		}
		snapshot, err := settings.UpdateStudioAgentGuide(ctx, update)
		if !response.ErrorFrom(c, err) {
			response.Success(c, snapshot)
		}
	}
}

func decodeStudioAgentGuideUpdate(c *gin.Context) (service.StudioAgentGuideUpdate, bool) {
	var request struct {
		Kind             string  `json:"kind"`
		Markdown         *string `json:"markdown"`
		ExpectedRevision string  `json:"expected_revision"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, studioAgentGuideMaxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return service.StudioAgentGuideUpdate{}, false
	}
	if !service.StudioAgentKind(request.Kind) || request.Markdown == nil || len(request.ExpectedRevision) != sha256.Size*2 {
		return service.StudioAgentGuideUpdate{}, false
	}
	if _, err := hex.DecodeString(request.ExpectedRevision); err != nil {
		return service.StudioAgentGuideUpdate{}, false
	}
	if !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return service.StudioAgentGuideUpdate{}, false
	}
	return service.StudioAgentGuideUpdate{
		Kind:             request.Kind,
		Markdown:         *request.Markdown,
		ExpectedRevision: request.ExpectedRevision,
	}, true
}

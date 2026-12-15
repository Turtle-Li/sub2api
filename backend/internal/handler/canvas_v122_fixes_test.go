package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCanvasErrDistinguishesConflictCodesForCLI(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name     string
		err      error
		wantCode string
	}{
		{name: "revision conflict", err: service.ErrCanvasConflict, wantCode: "CANVAS_REVISION_CONFLICT"},
		{name: "already submitted", err: service.ErrCanvasRequestAlreadySubmitted, wantCode: "CANVAS_REQUEST_ALREADY_SUBMITTED"},
		{name: "already bound", err: service.ErrCanvasRequestAlreadyBound, wantCode: "CANVAS_REQUEST_ALREADY_BOUND"},
		{name: "bound source", err: service.ErrCanvasBoundSource, wantCode: "CANVAS_BOUND_SOURCE_CONFLICT"},
		{name: "bind race", err: service.ErrCanvasBindRace, wantCode: "CANVAS_BIND_RACE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.True(t, errors.Is(tc.err, service.ErrCanvasConflict))
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/cli/canvases/test/nodes/n/attempts", nil)
			c.Set("cli_oauth_principal", &service.CLIPrincipal{})

			canvasErr(c, tc.err)
			require.Equal(t, http.StatusConflict, rec.Code)

			var body struct {
				Code    int    `json:"code"`
				Reason  string `json:"reason"`
				Message string `json:"message"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.Equal(t, tc.wantCode, body.Reason)
			require.Equal(t, tc.err.Error(), body.Message)
		})
	}
}

func TestClassifyCanvasExportDecodeErrorAndTrailingJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("unknown field includes safe field name", func(t *testing.T) {
		var req service.CanvasExportCreateRequest
		dec := json.NewDecoder(strings.NewReader(`{"assembly":{"clips":[{"transition_out":{"type":"fade"}}]}}`))
		dec.DisallowUnknownFields()
		err := dec.Decode(&req)
		require.Error(t, err)
		status, msg, code := classifyCanvasExportDecodeError(err)
		require.Equal(t, http.StatusBadRequest, status)
		require.Equal(t, "CANVAS_EXPORT_UNKNOWN_FIELD", code)
		require.Contains(t, msg, "transition_out")
	})

	t.Run("type mismatch reports field name", func(t *testing.T) {
		var req service.CanvasExportCreateRequest
		dec := json.NewDecoder(strings.NewReader(`{"assembly":{"climax_shot_index":"not-an-int"}}`))
		dec.DisallowUnknownFields()
		err := dec.Decode(&req)
		require.Error(t, err)
		status, msg, code := classifyCanvasExportDecodeError(err)
		require.Equal(t, http.StatusBadRequest, status)
		require.Equal(t, "CANVAS_EXPORT_INVALID_FIELD_TYPE", code)
		require.Contains(t, msg, "climax_shot_index")
	})

	t.Run("oversized body returns 413", func(t *testing.T) {
		status, msg, code := classifyCanvasExportDecodeError(&http.MaxBytesError{Limit: canvasExportJSONBodyLimit})
		require.Equal(t, http.StatusRequestEntityTooLarge, status)
		require.Equal(t, "CANVAS_EXPORT_BODY_TOO_LARGE", code)
		require.Contains(t, msg, "过大")
	})

	t.Run("trailing second JSON object rejected by CreateExport", func(t *testing.T) {
		cfg := &config.Config{
			Gateway: config.GatewayConfig{
				CreativeCanvasEnabled: true,
				CanvasExport:          config.CanvasExportConfig{Enabled: true},
			},
		}
		svc := service.NewCanvasExportService(nil, nil, nil, nil, nil, nil, cfg)
		h := NewCanvasExportHandler(svc, cfg)
		r := gin.New()
		r.POST("/canvases/:id/exports", func(c *gin.Context) {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
			c.Set("cli_oauth_principal", &service.CLIPrincipal{})
			h.CreateExport(c)
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/canvases/11111111-1111-1111-1111-111111111111/exports",
			bytes.NewBufferString(`{"assembly":{"aspect_ratio":"16:9"}}{"extra":true}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Contains(t, rec.Body.String(), "仅允许单个 JSON 对象")
		require.Contains(t, rec.Body.String(), "CANVAS_EXPORT_INVALID_JSON")
	})

	t.Run("oversized trailing whitespace returns 413 in CreateExport", func(t *testing.T) {
		cfg := &config.Config{
			Gateway: config.GatewayConfig{
				CreativeCanvasEnabled: true,
				CanvasExport:          config.CanvasExportConfig{Enabled: true},
			},
		}
		svc := service.NewCanvasExportService(nil, nil, nil, nil, nil, nil, cfg)
		h := NewCanvasExportHandler(svc, cfg)
		r := gin.New()
		r.POST("/canvases/:id/exports", func(c *gin.Context) {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
			c.Set("cli_oauth_principal", &service.CLIPrincipal{})
			h.CreateExport(c)
		})
		rec := httptest.NewRecorder()
		payload := `{"assembly":{"aspect_ratio":"16:9"}}` + strings.Repeat(" ", canvasExportJSONBodyLimit+64)
		req := httptest.NewRequest(http.MethodPost, "/canvases/11111111-1111-1111-1111-111111111111/exports",
			bytes.NewBufferString(payload))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		require.Contains(t, rec.Body.String(), "CANVAS_EXPORT_BODY_TOO_LARGE")
	})
}

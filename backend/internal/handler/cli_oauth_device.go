package handler

import (
	"context"
	"net/http"
	"os"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const settingKeyCLIDeviceFlowEnabled = "cli_device_flow_enabled"

func (h *CLIOAuthHandler) cliDeviceFlowEnabled(ctx context.Context) (bool, error) {
	if h == nil || h.oauth == nil || !h.oauth.DeviceFlowSupported() {
		return false, nil
	}
	for _, envKey := range []string{"TTAPI_CLI_DEVICE_FLOW_ENABLED", "TTAI_CLI_DEVICE_FLOW_ENABLED", "SUB2API_CLI_DEVICE_FLOW_ENABLED"} {
		if raw := strings.ToLower(strings.TrimSpace(os.Getenv(envKey))); raw != "" {
			if raw == "false" || raw == "0" || raw == "off" {
				return false, nil
			}
			break
		}
	}
	if h.settings != nil {
		values, err := h.settings.GetSettingsValues(ctx, []string{settingKeyCLIDeviceFlowEnabled})
		if err != nil {
			// Fail closed: never re-enable a disabled kill-switch on settings read errors.
			return false, err
		}
		if raw := strings.ToLower(strings.TrimSpace(values[settingKeyCLIDeviceFlowEnabled])); raw == "false" || raw == "0" || raw == "off" {
			return false, nil
		}
	}
	return true, nil
}

func (h *CLIOAuthHandler) resolveDeviceVerificationURI(c *gin.Context) (string, bool) {
	front, api, err := h.configuredURLs(c.Request.Context())
	if err != nil {
		return "", false
	}
	if front == "" {
		scheme := "http"
		if c.Request.TLS != nil {
			scheme = "https"
		}
		raw := scheme + "://" + c.Request.Host
		if u, ok := cliBase(raw); ok && u.Path == "" && (cliLocalHost(u.Hostname()) || (h.cfg != nil && u.Hostname() == h.cfg.Server.Host)) {
			front = raw
		} else if api != "" {
			if u, ok := cliBase(api); ok {
				front = u.Scheme + "://" + u.Host
			}
		}
	}
	f, ok := cliBase(front)
	if !ok {
		return "", false
	}
	f.Path = strings.TrimRight(f.Path, "/") + "/oauth/cli/device"
	f.RawPath = ""
	return f.String(), true
}

// DeviceAuthorize handles POST /api/v1/cli/oauth/device (RFC 8628).
// Only verification_uri (never verification_uri_complete with embedded code) is returned.
func (h *CLIOAuthHandler) DeviceAuthorize(c *gin.Context) {
	form, ok := cliPublicForm(c)
	if !ok {
		return
	}
	enabled, err := h.cliDeviceFlowEnabled(c.Request.Context())
	if err != nil {
		mcpOAuthErrorResponse(c, http.StatusServiceUnavailable, "temporarily_unavailable", "Cannot verify device authorization availability")
		return
	}
	if !enabled {
		mcpOAuthErrorResponse(c, http.StatusBadRequest, "unsupported_grant_type", "Device authorization is not enabled")
		return
	}
	for key := range form {
		switch key {
		case "client_id", "resource", "scope", "device_name":
		default:
			mcpOAuthErrorResponse(c, http.StatusBadRequest, "invalid_request", "Unsupported OAuth device authorization parameter")
			return
		}
	}
	verificationURI, ok := h.resolveDeviceVerificationURI(c)
	if !ok {
		mcpOAuthErrorResponse(c, http.StatusServiceUnavailable, "server_error", "Configure a trusted frontend URL")
		return
	}
	result, err := h.oauth.StartDeviceAuthorization(c.Request.Context(), service.CLIOAuthDeviceStartInput{
		ClientID:   form.Get("client_id"),
		Resource:   form.Get("resource"),
		Scope:      form.Get("scope"),
		DeviceName: form.Get("device_name"),
	})
	if cliOAuthHandleError(c, err, true) {
		return
	}
	result.VerificationURI = verificationURI
	c.JSON(http.StatusOK, result)
}

type cliDevicePreviewRequest struct {
	UserCode string `json:"user_code"`
}

// PreviewDevice handles POST /api/v1/user/cli/device/preview (browser session only).
func (h *CLIOAuthHandler) PreviewDevice(c *gin.Context) {
	mcpOAuthNoStore(c)
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	enabled, enabledErr := h.cliDeviceFlowEnabled(c.Request.Context())
	if enabledErr != nil || !enabled {
		response.ErrorWithDetails(c, http.StatusServiceUnavailable, "Device authorization is currently disabled or unavailable", "DEVICE_FLOW_DISABLED", nil)
		return
	}
	var req cliDevicePreviewRequest
	if !mcpOAuthReadJSON(c, &req, true) {
		return
	}
	preview, err := h.oauth.PreviewDeviceAuthorization(c.Request.Context(), subject.UserID, req.UserCode)
	if cliOAuthHandleError(c, err, false) {
		return
	}
	preview.ClientName = h.cliBrandName(c.Request.Context()) + " CLI"
	response.Success(c, preview)
}

// DecideDevice handles POST /api/v1/user/cli/device/decide (browser session only).
func (h *CLIOAuthHandler) DecideDevice(c *gin.Context) {
	mcpOAuthNoStore(c)
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	enabled, enabledErr := h.cliDeviceFlowEnabled(c.Request.Context())
	if enabledErr != nil || !enabled {
		response.ErrorWithDetails(c, http.StatusServiceUnavailable, "Device authorization is currently disabled or unavailable", "DEVICE_FLOW_DISABLED", nil)
		return
	}
	var input service.CLIOAuthDeviceDecisionInput
	if !mcpOAuthReadJSON(c, &input, true) {
		return
	}
	result, err := h.oauth.DecideDeviceAuthorization(c.Request.Context(), subject.UserID, input)
	if cliOAuthHandleError(c, err, false) {
		return
	}
	if result.Approved {
		middleware.SetAuditAction(c, "user.cli.device.authorize")
	} else {
		middleware.SetAuditAction(c, "user.cli.device.deny")
	}
	response.Success(c, result)
}

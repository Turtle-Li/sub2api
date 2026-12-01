package admin

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGeneralSettingsProjectionAndWriteBoundary(t *testing.T) {
	r := &entryRepo{values: map[string]string{"site_name": "Example", "smtp_password": "DO_NOT_RETURN", "step_up_enabled": "true", "custom_menu_items": "null", "custom_endpoints": "null"}}
	for i := range 10000 {
		r.values[fmt.Sprintf("notification_email_delivery:v2:%d", i)] = "DO_NOT_RETURN"
	}
	h := &SettingHandler{settingService: service.NewSettingService(r, &config.Config{})}
	call := func(method, body string) (int, map[string]any) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(method, "/api/v1/admin/settings/general", strings.NewReader(body))
		if method == "GET" {
			h.GetGeneralSettings(c)
		} else {
			h.UpdateGeneralSettings(c)
		}
		require.NotContains(t, w.Body.String(), "DO_NOT_RETURN")
		var env struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
		return w.Code, env.Data
	}
	status, d := call("GET", "")
	require.Equal(t, 200, status)
	require.Len(t, d, 15)
	require.Equal(t, "Example", d["site_name"])
	require.Equal(t, []any{}, d["custom_menu_items"])
	require.Equal(t, []any{}, d["custom_endpoints"])
	require.NotContains(t, d, "step_up_enabled")
	require.Equal(t, 1, r.reads)
	for _, body := range []string{`{}`, `{"step_up_enabled":false}`, `{"custom_endpoints":null}`, `{"compact_home_enabled":"true"}`, `{"custom_endpoints":[{"name":"bad","endpoint":"file:///private"}]}`, `{"site_name":"no partial","ccswitch_codex_model":"invalid model!"}`} {
		status, _ = call("PATCH", body)
		require.Equal(t, 400, status, body)
	}
	require.Zero(t, r.writes)
	before := len(r.values)
	status, d = call("PATCH", `{"custom_menu_items":[{"label":"Docs","url":"md:docs","visibility":"user"}]}`)
	require.Equal(t, 200, status)
	require.Len(t, d, 1)
	menu, ok := d["custom_menu_items"].([]any)
	require.True(t, ok)
	require.Len(t, menu, 1)
	item, ok := menu[0].(map[string]any)
	require.True(t, ok)
	require.NotEmpty(t, item["id"])
	require.Len(t, r.values, before)
	require.Equal(t, "Example", r.values["site_name"])
	require.Equal(t, "true", r.values["step_up_enabled"])
	require.Equal(t, 1, r.writes)
	require.Equal(t, 1, r.reads)
	r.fail = true
	status, d = call("PATCH", `{"site_name":"not committed"}`)
	require.Equal(t, 500, status)
	require.Empty(t, d)
	require.Equal(t, "Example", r.values["site_name"])
}

package admin

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDispatchSwitchesRejectNonJWT(t *testing.T) {
	for _, key := range []string{"dispatch_writes_enabled", "dispatch_l1_enabled", "dispatch_hmac_secret", "dispatch_site_instance_id"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("auth_method", "admin_api_key")
		c.Request = httptest.NewRequest("PUT", "/api/v1/admin/settings", strings.NewReader(`{"`+key+`":true}`))
		c.Request.Header.Set("Content-Type", "application/json")
		new(SettingHandler).UpdateSettings(c)
		require.Equal(t, 403, w.Code)
	}
}

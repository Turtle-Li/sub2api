package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type monitorModeSetterStub struct{ modes []string }

func (s *monitorModeSetterStub) SetChannelMonitorMode(_ context.Context, mode string) (string, error) {
	s.modes = append(s.modes, mode)
	if mode != "v3" {
		return "", service.ErrChannelMonitorInvalidMode
	}
	return mode, nil
}

func monitorV3Request(target string, role string, body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPut, target, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
	if role != "" {
		c.Set(string(middleware.ContextKeyUserRole), role)
	}
	return c, recorder
}

func TestChannelMonitorV3SetModeOnlyTouchesTheMode(t *testing.T) {
	setter := &monitorModeSetterStub{}
	h := &ChannelMonitorV3Handler{settings: setter}
	c, recorder := monitorV3Request("/admin/channel-monitor-v3/mode", service.RoleAdmin, `{"mode":"v3"}`)
	h.SetMode(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.JSONEq(t, `{"code":0,"message":"success","data":{"mode":"v3"}}`, recorder.Body.String())

	c, recorder = monitorV3Request("/admin/channel-monitor-v3/mode", service.RoleAdmin, `{"mode":"v9"}`)
	h.SetMode(c)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Equal(t, []string{"v3", "v9"}, setter.modes)

	c, recorder = monitorV3Request("/admin/channel-monitor-v3/mode", service.RoleAdmin, `not-json`)
	h.SetMode(c)
	require.Equal(t, http.StatusBadRequest, recorder.Code)

	c, recorder = monitorV3Request("/admin/channel-monitor-v3/mode", service.RoleAdmin, `{"mode":"v3"}`)
	(&ChannelMonitorV3Handler{}).SetMode(c)
	require.Equal(t, http.StatusInternalServerError, recorder.Code)
}

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type pendingReminderStoreStub struct {
	service.TeamWorkspaceStore

	gotActor       int64
	gotIsSiteAdmin bool
	gotIncludeTeam bool
	summary        *service.PendingRemindersSummary
}

func (s *pendingReminderStoreStub) PendingReminders(_ context.Context, actor int64, isSiteAdmin bool, includeTeam bool) (*service.PendingRemindersSummary, error) {
	s.gotActor = actor
	s.gotIsSiteAdmin = isSiteAdmin
	s.gotIncludeTeam = includeTeam
	return s.summary, nil
}

func TestTeamWorkspaceHandlerPendingRemindersSummary(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	teamID := int64(2)
	stub := &pendingReminderStoreStub{
		summary: service.BuildPendingRemindersSummary([]service.PendingReminderItem{
			{
				Key:        service.ReminderKeyTeamVoiceQuotaRequests,
				Scope:      service.ReminderScopeTeam,
				TargetPath: "/teams",
				TargetTab:  "voices",
				TeamID:     &teamID,
				Count:      2,
			},
			{
				Key:        service.ReminderKeyAdminInvoiceRequests,
				Scope:      service.ReminderScopeAdmin,
				TargetPath: "/admin/orders/invoices",
				Count:      1,
			},
		}),
	}
	h := NewTeamWorkspaceHandler(stub, nil, nil, nil)

	r := gin.New()
	r.GET("/api/v1/reminders/summary", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 77})
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		c.Next()
	}, h.PendingRemindersSummary)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/reminders/summary", nil))

	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, int64(77), stub.gotActor)
	require.True(t, stub.gotIsSiteAdmin)
	require.True(t, stub.gotIncludeTeam)

	var envelope struct {
		Code int                              `json:"code"`
		Data *service.PendingRemindersSummary `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
	require.Equal(t, 0, envelope.Code)
	require.NotNil(t, envelope.Data)
	require.Equal(t, int64(3), envelope.Data.Total)
	require.Equal(t, int64(2), envelope.Data.ByPath["/teams"])
	require.Equal(t, int64(1), envelope.Data.ByPath["/admin/orders/invoices"])
	require.Equal(t, int64(1), envelope.Data.ByPath["/admin/orders"])
}

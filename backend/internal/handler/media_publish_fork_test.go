//go:build unit

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type mediaPublishHandlerRepoStub struct {
	applyFn func(ctx context.Context, in service.MediaPublishApplyTxInput) error
}

func (r *mediaPublishHandlerRepoStub) CheckVideoDBConstraints(_ context.Context, _ string) (service.MediaPublishDBConstraintCheck, error) {
	return service.MediaPublishDBConstraintCheck{Supported: true, VideoJobsOK: true, CCJobsOK: true}, nil
}

func (r *mediaPublishHandlerRepoStub) MinUserGroupRate(_ context.Context, _ int64) (*float64, error) {
	return nil, nil
}

func (r *mediaPublishHandlerRepoStub) ListGroupAccountIDs(_ context.Context, _ int64) ([]int64, error) {
	return nil, nil
}

func (r *mediaPublishHandlerRepoStub) ApplyPublishAtomic(ctx context.Context, in service.MediaPublishApplyTxInput) error {
	if r.applyFn != nil {
		return r.applyFn(ctx, in)
	}
	return nil
}

func TestMediaPublishHandler_FeatureGateAndStatusCodes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	g50 := &service.Group{
		ID: 50, Name: "统一视频", Platform: service.PlatformOpenAI, Status: service.StatusActive,
		SubscriptionType: service.SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1.0,
		ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{service.CCVideoModel}},
		UpdatedAt:      time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC),
	}
	cfg := &config.Config{
		Gateway: config.GatewayConfig{
			VideoStudioEnabled:        true,
			VideoStudioUnifiedGroupID: 50,
			CCVideoEnabled:            true,
		},
	}
	settingRepo := &mediaHandlerSettingRepoStub{values: map[string]string{}}
	settingSvc := service.NewSettingService(settingRepo, cfg)
	groupRepo := &mediaHandlerGroupRepoStub{groups: map[int64]*service.Group{50: g50}}
	accRepo := &mediaHandlerAccountRepoStub{accounts: []service.Account{{
		ID: 262, GroupIDs: []int64{50}, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"base_url": service.CCVideoOrigin, "api_key": "cc-k"},
		Extra:       map[string]any{"openai_cc_video_supported": true},
		UpdatedAt:   g50.UpdatedAt,
	}}}
	repoStub := &mediaPublishHandlerRepoStub{}
	svc := service.NewMediaPublishService(repoStub, groupRepo, accRepo, settingSvc, nil, nil, nil, nil, nil, nil, cfg)
	h := NewMediaPublishHandler(svc)

	// 1. Default disabled: readiness succeeds with write_enabled=false; apply fails closed with 403.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/media-studio/readiness?kind=video&model=kling-4.5", nil)
	h.Readiness(c)
	require.Equal(t, http.StatusOK, w.Code)
	var readyResp struct {
		Code int                                   `json:"code"`
		Data service.MediaPublishReadinessResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &readyResp))
	require.False(t, readyResp.Data.WriteEnabled)
	require.Len(t, readyResp.Data.Items, 1)

	planBody := `{"kind":"video","model":"kling-4.5","group_id":50,"phase":"stage","pricing":{"currency":"CNY","tiers":{"480p":0.45,"1080p":1.25}}}`
	wPlan := httptest.NewRecorder()
	cPlan, _ := gin.CreateTestContext(wPlan)
	cPlan.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/media-studio/publish/plan", bytes.NewBufferString(planBody))
	cPlan.Request.Header.Set("Content-Type", "application/json")
	h.Plan(cPlan)
	require.Equal(t, http.StatusOK, wPlan.Code)
	var planResp struct {
		Code int                              `json:"code"`
		Data service.MediaPublishPlanResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wPlan.Body.Bytes(), &planResp))
	require.NotEmpty(t, planResp.Data.PlanID)

	applyPayload, _ := json.Marshal(map[string]any{
		"kind": "video", "model": "kling-4.5", "group_id": 50, "phase": "stage",
		"pricing": map[string]any{"currency": "CNY", "tiers": map[string]float64{"480p": 0.45, "1080p": 1.25}},
		"plan_id": planResp.Data.PlanID, "confirm": true,
	})

	// Apply while disabled => 403 Forbidden.
	wApply403 := httptest.NewRecorder()
	cApply403, _ := gin.CreateTestContext(wApply403)
	cApply403.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/media-studio/publish/apply", bytes.NewReader(applyPayload))
	cApply403.Request.Header.Set("Content-Type", "application/json")
	h.Apply(cApply403)
	require.Equal(t, http.StatusForbidden, wApply403.Code)

	// 2. Enable write console: stale plan_id returns 409; valid plan_id returns 200.
	settingRepo.values["media_publish_console_enabled"] = "true"
	stalePayload, _ := json.Marshal(map[string]any{
		"kind": "video", "model": "kling-4.5", "group_id": 50, "phase": "stage",
		"pricing": map[string]any{"currency": "CNY", "tiers": map[string]float64{"480p": 0.45, "1080p": 1.25}},
		"plan_id": "stale-plan-id", "confirm": true,
	})
	wApply409 := httptest.NewRecorder()
	cApply409, _ := gin.CreateTestContext(wApply409)
	cApply409.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/media-studio/publish/apply", bytes.NewReader(stalePayload))
	cApply409.Request.Header.Set("Content-Type", "application/json")
	h.Apply(cApply409)
	require.Equal(t, http.StatusConflict, wApply409.Code)

	wApply200 := httptest.NewRecorder()
	cApply200, _ := gin.CreateTestContext(wApply200)
	cApply200.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/media-studio/publish/apply", bytes.NewReader(applyPayload))
	cApply200.Request.Header.Set("Content-Type", "application/json")
	h.Apply(cApply200)
	require.Equal(t, http.StatusOK, wApply200.Code)

	// 3. Scoped (non-FullAccess) admin keys MUST be rejected by RouteAllowed for all 3 new endpoints.
	scopedPolicy := adminaccess.Policy{FullAccess: false}
	require.False(t, adminaccess.RouteAllowed(scopedPolicy, http.MethodGet, "/api/v1/admin/media-studio/readiness"))
	require.False(t, adminaccess.RouteAllowed(scopedPolicy, http.MethodPost, "/api/v1/admin/media-studio/publish/plan"))
	require.False(t, adminaccess.RouteAllowed(scopedPolicy, http.MethodPost, "/api/v1/admin/media-studio/publish/apply"))
}

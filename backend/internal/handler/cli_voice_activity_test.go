package handler

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCLIMediaActivityMiddlewareVoiceEnrollRecordsBillingAndTargetModel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("multipart voice enrollment captures charged_amount, currency, model, resource_id, and voice_name", func(t *testing.T) {
		repo := &captureMediaActivityRepo{}
		rec := service.NewMediaActivityRecorder(repo)
		t.Cleanup(func() { service.SetGlobalMediaActivityRecorder(nil) })

		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Set("cli_oauth_principal", &service.CLIPrincipal{
				User:  &service.User{ID: 89},
				Grant: &service.CLIOAuthGrant{ID: "grant-voice-1"},
			})
			c.Next()
		})
		r.POST("/api/v1/cli/v1/voices", CLIMediaActivityMiddleware(), func(c *gin.Context) {
			SetCLIActivityMeta(c, func(m *CLIActivityMeta) {
				charged := 0.5
				m.Model = "qwen-audio-3.1-tts-plus"
				m.OperationID = "op-voice-1"
				m.ResourceID = "cv_test_voice_1"
				m.ChargedAmount = &charged
				m.Currency = "CNY"
				m.Status = service.MediaActivityStatusSucceeded
				m.Meta = &service.MediaActivityMeta{
					VoiceName:   "主理人旁白",
					CustomVoice: true,
				}
			})
			c.JSON(http.StatusCreated, gin.H{
				"message": "success",
				"data": gin.H{
					"voice_id":            "cv_test_voice_1",
					"target_model":        "qwen-audio-3.1-tts-plus",
					"operation_id":        "op-voice-1",
					"enrollment_cost":     0.5,
					"enrollment_currency": "CNY",
				},
			})
		})

		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("target_model", "qwen-audio-3.1-tts-plus")
		_ = mw.WriteField("name", "主理人旁白")
		_ = mw.Close()

		req := httptest.NewRequest(http.MethodPost, "/api/v1/cli/v1/voices", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusCreated, w.Code)

		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, rec.Stop(stopCtx))

		repo.mu.Lock()
		defer repo.mu.Unlock()
		require.Len(t, repo.inserts, 1)
		got := repo.inserts[0]
		require.Equal(t, service.MediaActivityOpVoiceEnroll, got.Operation)
		require.Equal(t, service.MediaActivityStatusSucceeded, got.Status)
		require.Equal(t, "qwen-audio-3.1-tts-plus", got.Model)
		require.Equal(t, "cv_test_voice_1", got.ResourceID)
		require.Equal(t, "op-voice-1", got.OperationID)
		require.NotNil(t, got.ChargedAmount)
		require.InDelta(t, 0.5, *got.ChargedAmount, 1e-9)
		require.Equal(t, "CNY", got.Currency)
		require.NotNil(t, got.Meta)
		require.Equal(t, "主理人旁白", got.Meta.VoiceName)
		require.True(t, got.Meta.CustomVoice)
	})

	t.Run("parseCLIActivityResponse falls back to data.target_model for voice enroll", func(t *testing.T) {
		parsed := parseCLIActivityResponse([]byte(`{"message":"success","data":{"voice_id":"cv_abc","target_model":"qwen-audio-3.1-tts-plus","operation_id":"op-2"}}`))
		require.Equal(t, "cv_abc", parsed.resourceID)
		require.Equal(t, "qwen-audio-3.1-tts-plus", parsed.model)
		require.Equal(t, "op-2", parsed.operationID)
	})
}

func TestPrependVoiceQuotePriceMessage(t *testing.T) {
	b := prependVoiceQuotePriceMessage(gin.H{
		"payer":      "team",
		"sufficient": true,
		"message":    "本次预计使用团队钱包支付，当前余额充足。",
	}, 0.5, "CNY")
	require.Equal(t, "本次创建声纹预计费用 0.5 CNY/个。本次预计使用团队钱包支付，当前余额充足。", b["message"])

	// Idempotent when called again.
	b2 := prependVoiceQuotePriceMessage(b, 0.5, "CNY")
	require.Equal(t, "本次创建声纹预计费用 0.5 CNY/个。本次预计使用团队钱包支付，当前余额充足。", b2["message"])

	// Free enrollment leaves message untouched.
	free := prependVoiceQuotePriceMessage(gin.H{"message": "免费"}, 0, "CNY")
	require.Equal(t, "免费", free["message"])
}

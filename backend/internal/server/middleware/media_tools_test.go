package middleware

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestMediaToolsFreeAdmissionIsRouteScoped(t *testing.T) {
	const stt = "/v1/audio/transcriptions"
	for _, tc := range []struct {
		method, path, status string
		expired              bool
		want                 int
	}{
		{"POST", stt, service.StatusActive, false, 204},
		{"POST", stt, service.StatusActive, true, 403},
		{"POST", stt, service.StatusAPIKeyExpired, false, 403},
		{"POST", stt, service.StatusAPIKeyDisabled, false, 401},
		{"POST", stt, service.StatusAPIKeyQuotaExhausted, false, 429},
		{"POST", "/v1/responses", service.StatusActive, false, 403},
		{"GET", stt, service.StatusActive, false, 403},
	} {
		key := &service.APIKey{UserID: 1, ID: 2, Status: tc.status, User: &service.User{ID: 1, Status: service.StatusActive}}
		if tc.expired {
			past := time.Now().Add(-time.Hour)
			key.ExpiresAt = &past
		}
		r := gin.New()
		r.Handle(tc.method, tc.path, func(c *gin.Context) {
			admitLoadedAPIKey(c, key, &studioTestKeys{key: key}, nil, &config.Config{RunMode: config.RunModeStandard})
		}, func(c *gin.Context) { c.Status(204) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		require.Equal(t, tc.want, w.Code, "%+v: %s", tc, w.Body.String())
	}
}

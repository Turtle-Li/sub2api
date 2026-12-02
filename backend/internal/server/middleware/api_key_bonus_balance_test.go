package middleware

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type rewardAdmissionSpy struct{ reads int }

func (s *rewardAdmissionSpy) EffectiveBalanceForAuth(context.Context, *service.User) (float64, error) {
	s.reads++
	return .75, nil
}

func TestRewardBonusAPIAdmissionExcludesPaidMedia(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		route          string
		main, expected float64
		reads          int
	}{
		{"/v1/responses", 0, .75, 1}, {"/v1beta/models/sample:generateContent", 0, .75, 1}, {"/v1/responses", 2, 2, 0},
		{"/v1/images/batches", 0, .75, 1}, {"/v1/images/generations/async", 0, .75, 1}, {"/v1/images/edits/async", 0, .75, 1}, {"/v1/images/tasks", 0, .75, 1},
		{"/api/v1/image-studio/batches", 0, .75, 1}, {"/v1/videos", 0, 0, 0}, {"/v1/videos/generations", 0, 0, 0}, {"/api/v1/video-studio/jobs", 0, 0, 0},
	} {
		t.Run(tc.route, func(t *testing.T) {
			r := gin.New()
			s := &rewardAdmissionSpy{}
			r.POST(tc.route, func(c *gin.Context) {
				v, err := apiKeyAdmissionBalance(c, &service.APIKey{User: &service.User{Balance: tc.main}}, s)
				require.NoError(t, err)
				require.Equal(t, tc.expected, v)
			})
			r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", tc.route, nil))
			require.Equal(t, tc.reads, s.reads)
		})
	}
}

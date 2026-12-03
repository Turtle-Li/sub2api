//go:build unit

package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type fakeStudioAgentReader struct {
	channels []service.StudioAgentChannel
	bound    *service.APIKey
	plain    *service.APIKey
	err      error
	touched  []int64
}

func (f *fakeStudioAgentReader) TouchLastUsed(_ context.Context, id int64) error {
	f.touched = append(f.touched, id)
	return nil
}

func (f *fakeStudioAgentReader) StudioAgentDirectory(_ context.Context, _, _ string) ([]service.StudioAgentChannel, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.channels, nil
}

func (f *fakeStudioAgentReader) ResolveStudioAgentBinding(_ context.Context, _, _ string, _ int64) (*service.APIKey, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.bound, nil
}

func (f *fakeStudioAgentReader) ResolvePlainStudioAgentKey(_ context.Context, _, _ string, requiredGroup int64) (*service.APIKey, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.plain == nil || f.plain.GroupID == nil {
		return nil, service.ErrStudioAgentInvalid
	}
	if requiredGroup > 0 && *f.plain.GroupID != requiredGroup {
		return nil, service.ErrStudioAgentInvalid
	}
	return f.plain, nil
}

func testPlainStudioKey(groupID int64, groupName string) *service.APIKey {
	gid := groupID
	return &service.APIKey{
		ID:      77,
		UserID:  11,
		Key:     "sk-test-regular-media-key",
		Status:  service.StatusActive,
		GroupID: &gid,
		User: &service.User{
			ID:      11,
			Status:  service.StatusActive,
			Role:    service.RoleUser,
			Balance: 10,
		},
		Group: &service.Group{
			ID:               gid,
			Name:             groupName,
			Status:           service.StatusActive,
			Platform:         service.PlatformOpenAI,
			SubscriptionType: service.SubscriptionTypeStandard,
		},
	}
}

func TestServeStudioAgent_PlainAPIKeyDirectAndDirectory(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeSimple}

	t.Run("direct mode admits active regular API key without channel param", func(t *testing.T) {
		reader := &fakeStudioAgentReader{plain: testPlainStudioKey(46, "H3 视频")}
		r := gin.New()
		r.GET("/v1/media/video/models", func(c *gin.Context) {
			serveStudioAgent(c, reader, cfg, "video", studioAgentModeDirect, func() {})
		}, func(c *gin.Context) {
			k, ok := GetAPIKeyFromContext(c)
			require.True(t, ok)
			require.Equal(t, int64(77), k.ID)
			require.Equal(t, "video", c.GetString(StudioAgentKindKey))
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/v1/media/video/models", nil)
		req.Header.Set("Authorization", "Bearer sk-test-regular-media-key")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("directory mode returns single bound channel for regular API key", func(t *testing.T) {
		reader := &fakeStudioAgentReader{plain: testPlainStudioKey(46, "H3 视频")}
		r := gin.New()
		r.GET("/v1/media/video/channels", func(c *gin.Context) {
			serveStudioAgent(c, reader, cfg, "video", studioAgentModeDirectory, func() {})
		})

		req := httptest.NewRequest(http.MethodGet, "/v1/media/video/channels", nil)
		req.Header.Set("Authorization", "Bearer sk-test-regular-media-key")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Body.String(), `"id":46`)
		require.Contains(t, w.Body.String(), `"H3 视频"`)
	})

	t.Run("rejects mismatched channel, expired key, disabled key, and query/extra headers", func(t *testing.T) {
		expired := testPlainStudioKey(46, "H3 视频")
		past := time.Now().Add(-time.Hour)
		expired.ExpiresAt = &past

		disabled := testPlainStudioKey(46, "H3 视频")
		disabled.Status = service.StatusDisabled

		cases := []struct {
			name   string
			mode   studioAgentAuthMode
			path   string
			header http.Header
			reader *fakeStudioAgentReader
			want   int
		}{
			{
				name:   "wrong channel id",
				mode:   studioAgentModeChannel,
				path:   "/v1/media/video/channels/99/models",
				header: http.Header{"Authorization": {"Bearer sk-test-regular-media-key"}},
				reader: &fakeStudioAgentReader{plain: testPlainStudioKey(46, "H3 视频")},
				want:   http.StatusUnauthorized,
			},
			{
				name:   "expired regular key",
				mode:   studioAgentModeDirect,
				path:   "/v1/media/video/models",
				header: http.Header{"Authorization": {"Bearer sk-test-regular-media-key"}},
				reader: &fakeStudioAgentReader{plain: expired},
				want:   http.StatusUnauthorized,
			},
			{
				name:   "disabled regular key in directory",
				mode:   studioAgentModeDirectory,
				path:   "/v1/media/video/channels",
				header: http.Header{"Authorization": {"Bearer sk-test-regular-media-key"}},
				reader: &fakeStudioAgentReader{plain: disabled},
				want:   http.StatusUnauthorized,
			},
			{
				name:   "x-api-key header rejected",
				mode:   studioAgentModeDirect,
				path:   "/v1/media/video/models",
				header: http.Header{"Authorization": {"Bearer sk-test-regular-media-key"}, "X-API-Key": {"sk-other"}},
				reader: &fakeStudioAgentReader{plain: testPlainStudioKey(46, "H3 视频")},
				want:   http.StatusUnauthorized,
			},
			{
				name:   "multi-channel legacy stm1 key in direct mode asks for channel",
				mode:   studioAgentModeDirect,
				path:   "/v1/media/video/models",
				header: http.Header{"Authorization": {"Bearer stm1.video." + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}},
				reader: &fakeStudioAgentReader{channels: []service.StudioAgentChannel{{ID: 27, Name: "Muse"}, {ID: 46, Name: "H3"}}},
				want:   http.StatusBadRequest,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r := gin.New()
				route := tc.path
				if tc.mode == studioAgentModeChannel {
					route = "/v1/media/video/channels/:channel/models"
				}
				r.GET(route, func(c *gin.Context) {
					serveStudioAgent(c, tc.reader, cfg, "video", tc.mode, func() {})
				}, func(c *gin.Context) {
					c.Status(http.StatusOK)
				})
				req := httptest.NewRequest(http.MethodGet, tc.path, nil)
				for k, vs := range tc.header {
					for _, v := range vs {
						req.Header.Add(k, v)
					}
				}
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				require.Equal(t, tc.want, w.Code)
			})
		}
	})
}

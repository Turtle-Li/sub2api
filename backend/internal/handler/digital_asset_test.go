package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubDigitalAssetObjectStore struct {
	objects      map[string][]byte
	presignCalls int
	openCalls    int
}

func (s *stubDigitalAssetObjectStore) Put(_ context.Context, key, _ string, body io.Reader, _ int64) error {
	b, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if s.objects == nil {
		s.objects = map[string][]byte{}
	}
	s.objects[key] = b
	return nil
}

func (s *stubDigitalAssetObjectStore) Open(_ context.Context, key string) (io.ReadCloser, int64, string, error) {
	s.openCalls++
	b := s.objects[key]
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), "image/png", nil
}

func (s *stubDigitalAssetObjectStore) Delete(_ context.Context, keys []string) error {
	for _, k := range keys {
		delete(s.objects, k)
	}
	return nil
}

func (s *stubDigitalAssetObjectStore) PresignGet(_ context.Context, key, _ string, _ time.Duration) (string, error) {
	s.presignCalls++
	return "https://signed.example.test/" + key + "?sig=short", nil
}

type stubDigitalAssetRepo struct {
	service.TeamWorkspaceStore
	service.DigitalAssetStore
	assets map[string]*service.DigitalAsset
	allow  map[int64]bool
}

func (r *stubDigitalAssetRepo) GetDigitalAssetForUser(_ context.Context, userID int64, publicID string) (*service.DigitalAsset, error) {
	if !r.allow[userID] {
		return nil, service.ErrDigitalAssetNotFound
	}
	a, ok := r.assets[publicID]
	if !ok {
		return nil, service.ErrDigitalAssetNotFound
	}
	return a, nil
}

func TestResolveDigitalAssetForUser_EnforcesAuthAndObjectPrefixDefenseInDepth(t *testing.T) {
	objStore := &stubDigitalAssetObjectStore{}
	mc := service.NewMediaCloudService(nil, objStore, nil, &config.Config{})
	ownerID := int64(89)
	validKey, err := mc.BuildDigitalAssetObjectKey(service.DigitalAssetSpacePersonal, ownerID, "da_ct_1", "front", ".png")
	require.NoError(t, err)

	repo := &stubDigitalAssetRepo{
		allow: map[int64]bool{89: true, 91: true},
		assets: map[string]*service.DigitalAsset{
			"da_ct_1": {
				ID:          1,
				PublicID:    "da_ct_1",
				AssetType:   service.DigitalAssetTypeCharacterTurnaround,
				OwnerSpace:  service.DigitalAssetSpacePersonal,
				OwnerUserID: &ownerID,
				AccessScope: service.DigitalAssetAccessScopeTeamShared,
				Name:        "角色三视图",
				Items: []service.DigitalAssetItem{
					{ID: 10, Slot: "front", MimeType: "image/png", ByteSize: 1024, StorageKey: validKey},
					// Tampered cross-user key MUST be silently filtered out by defense-in-depth prefix validation.
					{ID: 11, Slot: "side", MimeType: "image/png", ByteSize: 1024, StorageKey: "digital-assets/personal/u999/da_ct_victim/side.png"},
				},
			},
		},
	}

	h := NewTeamWorkspaceHandler(repo, nil, nil, nil)
	h.SetMediaCloud(mc)

	// 1. Unauthorized outsider gets NotFound and zero object-store calls.
	_, err = h.ResolveDigitalAssetForUser(context.Background(), 500, "da_ct_1", "", 5*time.Minute)
	require.ErrorIs(t, err, service.ErrDigitalAssetNotFound)
	require.Equal(t, 0, objStore.presignCalls)

	// 2. Authorized user resolves ONLY the valid space-prefixed item, capped at 15m TTL.
	resolved, err := h.ResolveDigitalAssetForUser(context.Background(), 91, "da_ct_1", "", 2*time.Hour)
	require.NoError(t, err)
	require.Len(t, resolved.Items, 1)
	require.Equal(t, int64(10), resolved.Items[0].ItemID)
	require.Equal(t, "front", resolved.Items[0].Slot)
	require.Equal(t, 900, resolved.Items[0].ExpiresInS)
	require.Contains(t, resolved.Items[0].SignedURL, validKey)
	require.Equal(t, "/api/v1/assets/da_ct_1/items/10/content", resolved.Items[0].ContentPath)
}

func TestParseDigitalAssetURI(t *testing.T) {
	id, slot, ok := ParseDigitalAssetURI("asset://da_dh_abc123#plate_video")
	require.True(t, ok)
	require.Equal(t, "da_dh_abc123", id)
	require.Equal(t, "plate_video", slot)

	id, slot, ok = ParseDigitalAssetURI("asset://da_ct_xyz")
	require.True(t, ok)
	require.Equal(t, "da_ct_xyz", id)
	require.Equal(t, "", slot)

	_, _, ok = ParseDigitalAssetURI("https://example.com/a.png")
	require.False(t, ok)
	_, _, ok = ParseDigitalAssetURI("asset://../etc/passwd")
	require.False(t, ok)
}

func TestResolveAssetReferenceMiddleware_StrictAuthAndObjectStorageExpansion(t *testing.T) {
	gin.SetMode(gin.TestMode)

	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-png-bytes")
	objStore := &stubDigitalAssetObjectStore{objects: map[string][]byte{}}
	mc := service.NewMediaCloudService(nil, objStore, nil, &config.Config{})

	ownerID := int64(89)
	teamID := int64(7)
	imgKey, err := mc.BuildDigitalAssetObjectKey(service.DigitalAssetSpacePersonal, ownerID, "da_ct_1", "front", ".png")
	require.NoError(t, err)
	objStore.objects[imgKey] = pngBytes

	vidKey, err := mc.BuildDigitalAssetObjectKey(service.DigitalAssetSpaceTeam, teamID, "da_dh_1", "plate_video", ".mp4")
	require.NoError(t, err)
	objStore.objects[vidKey] = []byte("fake-mp4-video")

	repo := &stubDigitalAssetRepo{
		allow: map[int64]bool{89: true, 91: true},
		assets: map[string]*service.DigitalAsset{
			"da_ct_1": {
				ID:          1,
				PublicID:    "da_ct_1",
				AssetType:   service.DigitalAssetTypeCharacterTurnaround,
				OwnerSpace:  service.DigitalAssetSpacePersonal,
				OwnerUserID: &ownerID,
				AccessScope: service.DigitalAssetAccessScopePersonal,
				Name:        "角色三视图",
				Items: []service.DigitalAssetItem{
					{ID: 10, Slot: "front", MimeType: "image/png", ByteSize: int64(len(pngBytes)), StorageKey: imgKey},
				},
			},
			"da_dh_1": {
				ID:          2,
				PublicID:    "da_dh_1",
				AssetType:   service.DigitalAssetTypeDigitalHumanPlate,
				OwnerSpace:  service.DigitalAssetSpaceTeam,
				OwnerTeamID: &teamID,
				AccessScope: service.DigitalAssetAccessScopeTeam,
				Name:        "团队万能数字人底片",
				Items: []service.DigitalAssetItem{
					// Large video (> 15 MiB) forces short-lived signed HTTPS URL instead of inline base64.
					{ID: 20, Slot: "plate_video", MimeType: "video/mp4", ByteSize: 30 << 20, StorageKey: vidKey},
				},
			},
		},
	}

	h := NewTeamWorkspaceHandler(repo, nil, nil, nil)
	h.SetMediaCloud(mc)

	newRouter := func(callerID int64) *gin.Engine {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			if callerID > 0 {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: callerID})
			}
			c.Next()
		})
		r.POST("/echo", ResolveAssetReferenceMiddleware(h), func(c *gin.Context) {
			raw, _ := io.ReadAll(c.Request.Body)
			c.Data(http.StatusOK, "application/json", raw)
		})
		return r
	}

	t.Run("fast-path leaves payloads without asset:// untouched", func(t *testing.T) {
		r := newRouter(500)
		reqBody := `{"model":"gpt-image-2.6-flare","prompt":"hello"}`
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/echo", bytes.NewBufferString(reqBody))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		require.JSONEq(t, reqBody, w.Body.String())
	})

	t.Run("unauthorized user blocked fail-closed with 404", func(t *testing.T) {
		r := newRouter(500)
		reqBody := `{"model":"seedance-2.5","media":[{"type":"reference_video","url":"asset://da_dh_1#plate_video"}]}`
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/echo", bytes.NewBufferString(reqBody))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusNotFound, w.Code)
	})

	t.Run("authorized image reference_images expands asset:// into mime_type + raw base64", func(t *testing.T) {
		r := newRouter(89)
		reqBody := `{"model":"gpt-image-2.6-flare","items":[{"custom_id":"img_1","prompt":"test","reference_images":[{"id":"ref_1","type":"reference","data":"asset://da_ct_1#front"}]}]}`
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/echo", bytes.NewBufferString(reqBody))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)

		var got map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		items, ok := got["items"].([]any)
		require.True(t, ok)
		item0, ok := items[0].(map[string]any)
		require.True(t, ok)
		refs, ok := item0["reference_images"].([]any)
		require.True(t, ok)
		ref0, ok := refs[0].(map[string]any)
		require.True(t, ok)
		require.Equal(t, "image/png", ref0["mime_type"])
		require.Equal(t, base64.StdEncoding.EncodeToString(pngBytes), ref0["data"])
	})

	t.Run("authorized large digital human video expands asset:// into signed object storage URL", func(t *testing.T) {
		r := newRouter(91)
		reqBody := `{"model":"seedance-2.5","media":[{"type":"reference_video","url":"asset://da_dh_1#plate_video"}]}`
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/echo", bytes.NewBufferString(reqBody))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)

		var got map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		media, ok := got["media"].([]any)
		require.True(t, ok)
		media0, ok := media[0].(map[string]any)
		require.True(t, ok)
		urlStr, ok := media0["url"].(string)
		require.True(t, ok)
		require.Contains(t, urlStr, "https://signed.example.test/"+vidKey)
	})
}

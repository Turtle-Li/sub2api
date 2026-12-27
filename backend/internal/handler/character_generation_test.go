package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type characterIdentityStore struct{ *characterCardStoreStub }

func (s *characterIdentityStore) FindCharacterCardsByHandle(_ context.Context, actor int64, token string) ([]service.DigitalAsset, error) {
	if actor != 11 || token != "青" {
		return nil, nil
	}
	return s.list, nil
}
func TestCharacterCardHandleConflict(t *testing.T) {
	a := service.DigitalAsset{AssetType: "character_card", PublicID: "da_cc_a", Name: "A", AccessScope: "personal", Spec: map[string]any{"handle": "青"}}
	b := a
	b.PublicID = "da_cc_b"
	b.AccessScope = "team_shared"
	b.SharedTeamName = "二组"
	s := &characterIdentityStore{&characterCardStoreStub{list: []service.DigitalAsset{a, b}}}
	h := NewTeamWorkspaceHandler(s, nil, nil, nil)
	r := gin.New()
	r.GET("/api/v1/assets/:public_id/character-bundle", func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 11}) }, h.GetCharacterCardBundle)
	for _, path := range []string{"/@青/character-bundle", "/by-ref/character-bundle?ref=%40青"} {
		body := characterCardRequest(t, r, path, "", 409)
		require.Contains(t, body, "CHARACTER_HANDLE_AMBIGUOUS")
		require.Contains(t, body, "da_cc_b")
		require.Contains(t, body, "二组")
	}
	require.Contains(t, characterCardRequest(t, r, "/@missing/character-bundle", "", 404), "CHARACTER_NOT_FOUND")
}

func TestCharacterCardTeamBlockedAndRevision(t *testing.T) {
	card := &service.DigitalAsset{PublicID: "da_cc_1", AssetType: "character_card", Name: "青", AccessScope: "team_shared", Spec: map[string]any{"bound_plate_asset_id": "da_dh_denied", "bound_voice_asset_id": "da_v_1", "appearance_prompt": "短发"}}
	s := &characterCardStoreStub{gets: map[string]int{}, stubDigitalAssetRepo: stubDigitalAssetRepo{allow: map[int64]bool{11: true}, assets: map[string]*service.DigitalAsset{card.PublicID: card, "da_v_1": {PublicID: "da_v_1", AssetType: "voice", SourceRefID: "cv_1"}}}}
	r := characterCardRouter(s)
	raw := characterCardRequest(t, r, "/characters/resolve", `{"target":"tts","characters":["da_cc_1"]}`, 200)
	require.Contains(t, raw, "voice_inaccessible")
	require.Contains(t, raw, "plate_inaccessible")
	require.Contains(t, raw, `"accessible":false`)
	require.Contains(t, raw, `"tts":false`)
	require.Contains(t, characterCardRequest(t, r, "/characters/resolve", `{"characters":["da_cc_1"],"character_revision":"old"}`, 409), "CHARACTER_CHANGED")
}

func TestCharacterCardBoundMediaAndDryRun(t *testing.T) {
	owner := int64(12)
	objects := &stubDigitalAssetObjectStore{}
	cloud := service.NewMediaCloudService(nil, objects, nil, &config.Config{})
	card := &service.DigitalAsset{PublicID: "da_cc_a", AssetType: "character_card", Name: "青", Spec: map[string]any{"bound_plate_asset_id": "da_dh_x", "appearance_prompt": "白发"}}
	plate := &service.DigitalAsset{PublicID: "da_dh_x", OwnerSpace: "personal", OwnerUserID: &owner, AssetType: "digital_human_plate"}
	for i, slot := range []string{"cover_frame", "portrait_image", "plate_video"} {
		ext, mime := ".png", "image/png"
		if i == 2 {
			ext, mime = ".mp4", "video/mp4"
		}
		k, err := cloud.BuildDigitalAssetObjectKey("personal", owner, plate.PublicID, slot, ext)
		require.NoError(t, err)
		plate.Items = append(plate.Items, service.DigitalAssetItem{ID: int64(i + 1), Slot: slot, StorageKey: k, MimeType: mime})
	}
	store := &stubDigitalAssetRepo{assets: map[string]*service.DigitalAsset{card.PublicID: card, plate.PublicID: plate}, allow: map[int64]bool{11: true}}
	h := NewTeamWorkspaceHandler(store, nil, nil, nil)
	h.SetMediaCloud(cloud)
	ctx := t.Context()
	got, err := h.ResolveDigitalAssetForUser(ctx, 11, card.PublicID, "portrait", 0)
	require.NoError(t, err)
	require.Len(t, got.Items, 1)
	require.Equal(t, "/api/v1/assets/da_dh_x/items/2/content", got.Items[0].ContentPath)
	got, err = h.ResolveDigitalAssetForUser(ctx, 11, card.PublicID, "", 0)
	require.NoError(t, err)
	require.Len(t, got.Items, 2)
	v, _, err := h.resolveAssetURIToUpstreamInput(ctx, 11, "asset://da_cc_a", "video", false)
	require.NoError(t, err)
	require.Contains(t, v, "https://")
	_, _, err = h.resolveAssetURIToUpstreamInput(ctx, 11, "asset://da_cc_a#side", "image", false)
	require.ErrorIs(t, err, service.ErrDigitalAssetItemNotFound)
	_, _, err = h.resolveAssetURIToUpstreamInput(ctx, 11, "asset://da_cc_a#portrait", "video", false)
	require.ErrorIs(t, err, service.ErrDigitalAssetItemNotFound)
	router := gin.New()
	router.POST("/jobs", func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 11}) }, ExpandCharacters(h, "image"), ResolveAssetReferenceMiddleware(h), func(c *gin.Context) {
		var q service.BatchImageSubmitRequest
		require.NoError(t, json.NewDecoder(c.Request.Body).Decode(&q))
		require.Equal(t, "白发\n码头", q.Items[0].Prompt)
		require.Len(t, q.Items[0].ReferenceImages, 1)
		ref := q.Items[0].ReferenceImages[0]
		require.Equal(t, "image/png", ref.MimeType)
		require.Equal(t, ref.MimeType, http.DetectContentType(ref.Data))
		c.JSON(200, characterQuote(c, gin.H{}))
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/jobs?dry_run=true", strings.NewReader(`{"characters":["da_cc_a"],"items":[{"prompt":"码头"}]}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "character_revision")
	require.Zero(t, objects.openCalls)
}

func TestCharacterCardStableVideoFingerprint(t *testing.T) {
	hash := func(sig, id string) string {
		q := studioSubmission{Model: "echo", First: sig, References: studioReferences{sig}, Media: service.CCMediaList{{Type: "reference_video", URL: sig}}}
		ctx := context.WithValue(t.Context(), studioAssetURIsKey{}, map[string]string{sig: id})
		return q.fingerprintForContext(ctx)
	}
	require.Equal(t, hash("signed-a", "item1"), hash("signed-b", "item1"))
	require.NotEqual(t, hash("signed-a", "item1"), hash("signed-b", "item2"))
}

func TestCharacterCardPulseAcceptsPlateOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	owner := int64(11)
	card := &service.DigitalAsset{
		ID: 30, PublicID: "da_cc_plateonly", AssetType: service.DigitalAssetTypeCharacterCard,
		OwnerSpace: service.DigitalAssetSpacePersonal, OwnerUserID: &owner, AccessScope: service.DigitalAssetAccessScopePersonal,
		Name: "仅视频底片角色", Spec: map[string]any{"handle": "plateonly", "appearance_prompt": "Studio anchor"},
		Items: []service.DigitalAssetItem{{ID: 301, Slot: "plate_video", MimeType: "video/mp4", StorageKey: "k/plate.mp4", DurationMS: 8000}},
	}
	store := &stubDigitalAssetRepo{assets: map[string]*service.DigitalAsset{card.PublicID: card}, allow: map[int64]bool{11: true}}
	h := NewTeamWorkspaceHandler(store, nil, nil, nil)
	router := gin.New()
	router.POST("/api/v1/cli/v1/video/quote", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 11})
	}, ExpandCharacters(h, "video"), func(c *gin.Context) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(c.Request.Body).Decode(&body))
		media, _ := body["media"].([]any)
		require.Len(t, media, 2)
		first, _ := media[0].(map[string]any)
		require.Equal(t, "reference_video", first["type"])
		require.Equal(t, "asset://da_cc_plateonly#plate_video", first["url"])
		c.JSON(200, characterQuote(c, gin.H{"ok": true}))
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/cli/v1/video/quote", strings.NewReader(`{"model":"pulse","characters":["da_cc_plateonly"],"media":[{"type":"reference_audio","url":"data:audio/wav;base64,UklGRg=="}]}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"lang":"en"`)
}

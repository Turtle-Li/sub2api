package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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

type characterCardStoreStub struct {
	stubDigitalAssetRepo
	list        []service.DigitalAsset
	filter      service.DigitalAssetListFilter
	gets        map[string]int
	created     *service.DigitalAssetCreate
	team, actor int64
}

func (s *characterCardStoreStub) GetDigitalAssetForUser(ctx context.Context, actor int64, id string) (*service.DigitalAsset, error) {
	s.gets[id]++
	return s.stubDigitalAssetRepo.GetDigitalAssetForUser(ctx, actor, id)
}
func (s *characterCardStoreStub) ListUsableDigitalAssets(_ context.Context, actor int64, filter service.DigitalAssetListFilter) ([]service.DigitalAsset, error) {
	s.filter, s.actor = filter, actor
	return s.list, nil
}
func (s *characterCardStoreStub) CreatePersonalDigitalAsset(_ context.Context, actor int64, in service.DigitalAssetCreate) (*service.DigitalAsset, error) {
	s.created, s.actor = &in, actor
	return &service.DigitalAsset{PublicID: "da_cc_new", Name: in.Name, AssetType: in.AssetType, Spec: in.Spec}, nil
}
func (s *characterCardStoreStub) CreateTeamDigitalAsset(ctx context.Context, team, actor int64, in service.DigitalAssetCreate) (*service.DigitalAsset, error) {
	s.team = team
	if team != 7 {
		return nil, service.ErrTeamForbidden
	}
	return s.CreatePersonalDigitalAsset(ctx, actor, in)
}

func characterCardRouter(s *characterCardStoreStub) *gin.Engine {
	h := NewTeamWorkspaceHandler(s, nil, nil, nil)
	r := gin.New()
	g := r.Group("/api/v1/assets", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 11})
	})
	g.GET("/characters", h.ListCharacterCards)
	g.POST("/characters/resolve", h.ResolveCharacterCards)
	g.POST("/characters/assemble", h.AssembleCharacterCard)
	g.GET("/:public_id/character-bundle", h.GetCharacterCardBundle)
	return r
}

func characterCardRequest(t *testing.T, r http.Handler, path, body string, status int) string {
	t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
	}
	req := httptest.NewRequest(method, "/api/v1/assets"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, status, w.Code, w.Body.String())
	return w.Body.String()
}

func TestCharacterCardReadRoutes(t *testing.T) {
	a := service.DigitalAsset{PublicID: "da_cc_1", AssetType: service.DigitalAssetTypeCharacterCard, AccessScope: service.DigitalAssetAccessScopeTeamShared, Name: "阿青", Spec: map[string]any{
		"handle": " 青 ", "bound_voice_asset_id": "da_v_hidden", "bound_voice_id": "cv_secret", "bound_voice_name": "机密", "bound_turnaround_asset_id": "da_ct_1",
	}}
	b := a
	b.PublicID = "da_cc_2"
	s := &characterCardStoreStub{gets: map[string]int{}, stubDigitalAssetRepo: stubDigitalAssetRepo{
		allow: map[int64]bool{11: true}, assets: map[string]*service.DigitalAsset{
			a.PublicID: &a, "da_ct_1": {PublicID: "da_ct_1", AssetType: service.DigitalAssetTypeCharacterTurnaround, Items: []service.DigitalAssetItem{
				{ID: 41, Slot: "sheet", MimeType: "image/png", StorageKey: "private"},
			}},
		},
	}, list: []service.DigitalAsset{a, b, {AssetType: service.DigitalAssetTypeCharacterCard, Name: "其他", AccessScope: "team"}, {AssetType: "voice", AccessScope: "team_shared"}}}
	r := characterCardRouter(s)
	body := characterCardRequest(t, r, "/characters?space=team_shared&q=@青&limit=300", "", 200)
	require.Equal(t, int64(11), s.actor)
	require.Equal(t, service.DigitalAssetListFilter{AccessScope: "team_shared", AssetType: "character_card", Query: "青", Limit: 100}, s.filter)
	require.Equal(t, map[string]int{"da_v_hidden": 1, "da_ct_1": 1}, s.gets)
	for _, v := range []string{"private-key", "storage_key", "da_v_hidden", "cv_secret", "机密", "其他"} {
		require.NotContains(t, body, v)
	}
	var list struct {
		Data struct {
			Items []service.CharacterCardBundle `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &list))
	require.Len(t, list.Data.Items, 2)
	require.Equal(t, []string{"voice_inaccessible"}, list.Data.Items[0].MissingBindings)
	require.Equal(t, "asset://da_ct_1#sheet", list.Data.Items[0].CoverMedia.AssetURI)
	require.False(t, list.Data.Items[0].Asset.CanManage)
	body = characterCardRequest(t, r, "/da_cc_1/character-bundle", "", 200)
	require.Contains(t, body, `"mention_token":"@青"`)
	require.NotContains(t, body, "cv_secret")
	require.Contains(t, characterCardRequest(t, r, "/da_ct_1/character-bundle", "", 400), "DIGITAL_ASSET_INVALID")
	characterCardRequest(t, r, "/da_cc_hidden/character-bundle", "", 404)
	characterCardRequest(t, r, "/characters?space=wrong", "", 400)
	characterCardRequest(t, r, "/characters?limit=-1", "", 400)
	s.list = nil
	require.Contains(t, characterCardRequest(t, r, "/characters", "", 200), `"items":[]`)
	require.Equal(t, 50, s.filter.Limit)
}

func TestCharacterCardAssembly(t *testing.T) {
	s := &characterCardStoreStub{gets: map[string]int{}, stubDigitalAssetRepo: stubDigitalAssetRepo{
		allow: map[int64]bool{11: true}, assets: map[string]*service.DigitalAsset{
			"da_v_1":  {PublicID: "da_v_1", AssetType: "voice", SourceRefID: "cv_verified", Name: "原声"},
			"da_ct_1": {PublicID: "da_ct_1", AssetType: "character_turnaround"},
			"da_dh_1": {PublicID: "da_dh_1", AssetType: "digital_human_plate", Items: []service.DigitalAssetItem{{ID: 12, Slot: "plate_video", MimeType: "video/mp4", StorageKey: "key"}}},
		},
	}}
	r := characterCardRouter(s)
	const path = "/characters/assemble"
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"name":"A","space":"team"}`, 400},
		{`{"name":"A","space":"unknown"}`, 400},
		{`{"name":"A","spec":{"storage_key":"secret"}}`, 400},
		{`{"name":"A","spec":{"bound_voice_asset_id":"da_ct_1"}}`, 400},
		{`{"name":"A","spec":{"bound_turnaround_asset_id":"da_dh_1"}}`, 400},
		{`{"name":"A","spec":{"bound_plate_asset_id":"da_ct_1"}}`, 400},
		{`{"name":"A","spec":{"bound_voice_asset_id":"da_v_denied"}}`, 404},
		{`{"name":"A","space":"team","team_id":8}`, 403},
	} {
		characterCardRequest(t, r, path, tc.body, tc.status)
		require.Nil(t, s.created)
	}
	s.team = 0
	body := characterCardRequest(t, r, path, `{"name":" @林 雾 "}`, 201)
	require.Contains(t, body, `"mention_token":"@林雾"`)
	require.Zero(t, s.team)
	require.Equal(t, "林雾", s.created.Spec["handle"])
	s.gets = map[string]int{}
	body = characterCardRequest(t, r, path, `{"name":"阿青","space":"team","team_id":7,"spec":{"bound_turnaround_asset_id":"da_ct_1","bound_plate_asset_id":"da_dh_1","bound_voice_asset_id":"da_v_1","bound_voice_id":"cv_spoofed","bound_voice_name":"伪造"}}`, 201)
	require.Equal(t, int64(7), s.team)
	require.Equal(t, int64(11), s.actor)
	require.Equal(t, map[string]int{"da_v_1": 1, "da_ct_1": 1, "da_dh_1": 1}, s.gets)
	require.Equal(t, "cv_verified", s.created.Spec["bound_voice_id"])
	require.Equal(t, "原声", s.created.Spec["bound_voice_name"])
	require.Contains(t, body, `"voice_id":"cv_verified"`)
	require.Contains(t, body, "asset://da_dh_1#plate_video")
	require.NotContains(t, body, "cv_spoofed")
}

func TestCharacterCardGatewayAndResolution(t *testing.T) {
	store := &stubDigitalAssetObjectStore{objects: map[string][]byte{}}
	cloud := service.NewMediaCloudService(nil, store, nil, &config.Config{})
	actor := int64(11)
	card := &service.DigitalAsset{PublicID: "da_cc_1", AssetType: "character_card", Name: "角色", OwnerSpace: "personal", OwnerUserID: &actor, Spec: map[string]any{"bound_voice_id": " cv_1 "}}
	repo := &stubDigitalAssetRepo{allow: map[int64]bool{actor: true}, assets: map[string]*service.DigitalAsset{card.PublicID: card}}
	h := NewTeamWorkspaceHandler(repo, nil, nil, nil)
	h.SetMediaCloud(cloud)
	r := gin.New()
	r.POST("/", func(c *gin.Context) { c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: actor}) }, ResolveAssetReferenceMiddleware(h), func(c *gin.Context) {
		data, _ := io.ReadAll(c.Request.Body)
		c.Data(200, "application/json", data)
	})
	for i, slot := range []string{"plate_video", "front", "side", "back", "sheet", "portrait"} {
		ext, mime := ".png", "image/png"
		if slot == "plate_video" {
			ext, mime = ".mp4", "video/mp4"
		}
		key, err := cloud.BuildDigitalAssetObjectKey("personal", actor, card.PublicID, slot, ext)
		require.NoError(t, err)
		store.objects[key] = []byte("image")
		card.Items = append(card.Items, service.DigitalAssetItem{ID: int64(i + 1), Slot: slot, MimeType: mime, ByteSize: 5, StorageKey: key})
		payload, err := h.ResolveDigitalAssetForUser(context.Background(), actor, card.PublicID, slot, 0)
		require.NoError(t, err)
		require.Len(t, payload.Items, 1)
		require.Equal(t, slot, payload.Items[0].Slot)
		body := fmt.Sprintf(`{"media":[{"url":"asset://da_cc_1#%s"}]}`, slot)
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), "asset://")
		if slot == "plate_video" {
			require.Contains(t, w.Body.String(), "https://signed.example.test/")
		} else {
			require.Contains(t, w.Body.String(), "data:image/png;base64,")
		}
	}
	summary := buildAIDigitalAssetSummary(*card)
	require.Equal(t, "asset://da_cc_1#portrait", summary.DefaultURI)
	require.Equal(t, "cv_1", summary.VoiceID)
	require.Len(t, summary.Slots, 6)
	_, err := h.ResolveDigitalAssetForUser(context.Background(), 99, card.PublicID, "portrait", 0)
	require.ErrorIs(t, err, service.ErrDigitalAssetNotFound)
}

func TestCharacterCardDefaultPromoteSlotAndUpdateBindingGuard(t *testing.T) {
	require.Equal(t, "portrait", defaultPromoteSlotFor(service.DigitalAssetTypeCharacterCard, "batch_image"))
	require.Equal(t, "plate_video", defaultPromoteSlotFor(service.DigitalAssetTypeCharacterCard, "video_studio"))

	gin.SetMode(gin.TestMode)
	stub := &characterCardStoreStub{
		stubDigitalAssetRepo: stubDigitalAssetRepo{
			allow: map[int64]bool{11: true},
			assets: map[string]*service.DigitalAsset{
				"da_cc_edit": {
					PublicID:  "da_cc_edit",
					AssetType: service.DigitalAssetTypeCharacterCard,
					Name:      "林小雅",
					CanManage: true,
				},
				"da_rm_wrong": {
					PublicID:  "da_rm_wrong",
					AssetType: service.DigitalAssetTypeReferenceMedia,
					Name:      "普通参考图",
				},
			},
		},
		gets: map[string]int{},
	}
	h := NewTeamWorkspaceHandler(stub, nil, nil, nil)
	r := gin.New()
	r.PATCH("/api/v1/assets/:public_id", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 11})
	}, h.UpdateDigitalAsset)

	// Inaccessible external turnaround binding must be rejected with 404 before write.
	reqMissing := httptest.NewRequest(http.MethodPatch, "/api/v1/assets/da_cc_edit", strings.NewReader(`{"spec":{"bound_turnaround_asset_id":"da_ct_hidden"}}`))
	reqMissing.Header.Set("Content-Type", "application/json")
	wMissing := httptest.NewRecorder()
	r.ServeHTTP(wMissing, reqMissing)
	require.Equal(t, http.StatusNotFound, wMissing.Code)

	// Wrong asset type binding must be rejected with 400 before write.
	reqWrong := httptest.NewRequest(http.MethodPatch, "/api/v1/assets/da_cc_edit", strings.NewReader(`{"spec":{"bound_turnaround_asset_id":"da_rm_wrong"}}`))
	reqWrong.Header.Set("Content-Type", "application/json")
	wWrong := httptest.NewRecorder()
	r.ServeHTTP(wWrong, reqWrong)
	require.Equal(t, http.StatusBadRequest, wWrong.Code)
}

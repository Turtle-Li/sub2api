package handler

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type handlerMemAudioStore struct {
	mu     sync.Mutex
	assets map[string]*service.CanvasAudioAsset
}

func newHandlerMemAudioStore() *handlerMemAudioStore {
	return &handlerMemAudioStore{assets: make(map[string]*service.CanvasAudioAsset)}
}

func (s *handlerMemAudioStore) Create(_ context.Context, asset *service.CanvasAudioAsset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *asset
	s.assets[asset.ID] = &cp
	return nil
}

func (s *handlerMemAudioStore) GetByIDForUser(_ context.Context, userID int64, assetID string) (*service.CanvasAudioAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.assets[assetID]
	if !ok || a.UserID != userID {
		return nil, nil
	}
	cp := *a
	return &cp, nil
}

func (s *handlerMemAudioStore) GetByBillingRequestID(_ context.Context, userID int64, billingRequestID string) (*service.CanvasAudioAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.assets {
		if a.UserID == userID && a.BillingRequestID != nil && *a.BillingRequestID == billingRequestID {
			cp := *a
			return &cp, nil
		}
	}
	return nil, nil
}

func (s *handlerMemAudioStore) ListForUser(_ context.Context, userID int64, filter service.CanvasAudioAssetFilter) ([]*service.CanvasAudioAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*service.CanvasAudioAsset, 0)
	for _, a := range s.assets {
		if a.UserID != userID {
			continue
		}
		if filter.BoardID != "" && (a.BoardID == nil || *a.BoardID != filter.BoardID) {
			continue
		}
		if filter.Kind != "" && a.Kind != filter.Kind {
			continue
		}
		cp := *a
		out = append(out, &cp)
	}
	return out, nil
}

func (s *handlerMemAudioStore) UpdateStatusAndContent(_ context.Context, asset *service.CanvasAudioAsset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.assets[asset.ID]; ok && cur.UserID == asset.UserID {
		cp := *asset
		s.assets[asset.ID] = &cp
	}
	return nil
}

func (s *handlerMemAudioStore) DeleteForUser(_ context.Context, userID int64, assetID string) (*service.CanvasAudioAsset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.assets[assetID]
	if !ok || a.UserID != userID {
		return nil, nil
	}
	delete(s.assets, assetID)
	cp := *a
	return &cp, nil
}

type handlerMemBlobStore struct {
	mu    sync.Mutex
	files map[string][]byte
	mimes map[string]string
}

func newHandlerMemBlobStore() *handlerMemBlobStore {
	return &handlerMemBlobStore{files: make(map[string][]byte), mimes: make(map[string]string)}
}

func (b *handlerMemBlobStore) Put(_ context.Context, key, contentType string, data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.files[key] = append([]byte(nil), data...)
	b.mimes[key] = contentType
	return nil
}

func (b *handlerMemBlobStore) Open(_ context.Context, key string) (io.ReadCloser, int64, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	raw, ok := b.files[key]
	if !ok {
		return nil, 0, "", os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(raw)), int64(len(raw)), b.mimes[key], nil
}

func (b *handlerMemBlobStore) Delete(_ context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.files, key)
	delete(b.mimes, key)
	return nil
}

func makeMinimalWAV(seconds int) []byte {
	sampleRate := uint32(8000)
	byteRate := sampleRate * 2
	dataSize := byteRate * uint32(seconds)
	buf := &bytes.Buffer{}
	_, _ = buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	_, _ = buf.WriteString("WAVEfmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, sampleRate)
	_ = binary.Write(buf, binary.LittleEndian, byteRate)
	_ = binary.Write(buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(buf, binary.LittleEndian, uint16(16))
	_, _ = buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, dataSize)
	_, _ = buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

func newTestAudioStudioRouter(h *AudioStudioHandler, currentUser *int64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if *currentUser > 0 {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: *currentUser})
		}
		c.Next()
	})
	g := r.Group("/api/v1/audio-studio")
	g.GET("/catalog", h.Catalog)
	g.GET("/assets", h.ListAssets)
	g.GET("/assets/:id", h.GetAsset)
	g.GET("/assets/:id/content", h.AssetContent)
	g.POST("/tts", h.GenerateTTS)
	g.POST("/upload", h.Upload)
	g.POST("/bgm", h.SubmitBGM)
	g.DELETE("/assets/:id", h.DeleteAsset)
	return r
}

func TestAudioStudioUploadRangeIsolationAndReservedBGM(t *testing.T) {
	store := newHandlerMemAudioStore()
	blobs := newHandlerMemBlobStore()
	svc := service.NewAudioStudioService(store, blobs, nil)
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	h := NewAudioStudioHandler(svc, nil, nil, nil, nil, nil, nil, cfg)

	userID := int64(101)
	r := newTestAudioStudioRouter(h, &userID)

	// 1. Catalog returns system voices and bgm_enabled=false by default.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/audio-studio/catalog", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var catResp struct {
		Data service.AudioStudioCatalog `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &catResp))
	require.False(t, catResp.Data.BGMEnabled)
	require.Contains(t, w.Body.String(), `"vocal_song_enabled":false`)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/audio-studio/bgm", bytes.NewBufferString(`{"instrumental":false,"lyrics":"星光","vocal_gender":"invalid"}`)))
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.NotEmpty(t, catResp.Data.SystemVoices)

	// 2. Reserved BGM endpoint responds 501 when no BGM provider is registered.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/audio-studio/bgm", bytes.NewBufferString(`{"prompt":"cinematic ambient"}`)))
	require.Equal(t, http.StatusNotImplemented, w.Code, w.Body.String())

	// 3. Reject non-audio payload uploaded as audio/mpeg.
	var badBody bytes.Buffer
	mw := multipart.NewWriter(&badBody)
	fw, err := mw.CreateFormFile("file", "evil.mp3")
	require.NoError(t, err)
	_, _ = fw.Write([]byte("<html>not audio</html>"))
	require.NoError(t, mw.Close())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/audio-studio/upload", &badBody)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	// 4. Upload valid WAV BGM and stream with Range header.
	wavBytes := makeMinimalWAV(1)
	var goodBody bytes.Buffer
	mw2 := multipart.NewWriter(&goodBody)
	_ = mw2.WriteField("kind", "bgm")
	_ = mw2.WriteField("title", "雨夜电子乐")
	fw2, err := mw2.CreateFormFile("file", "rain.wav")
	require.NoError(t, err)
	_, _ = fw2.Write(wavBytes)
	require.NoError(t, mw2.Close())
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/audio-studio/upload", &goodBody)
	req2.Header.Set("Content-Type", mw2.FormDataContentType())
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req2)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var uploadResp struct {
		Data service.CanvasAudioAsset `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &uploadResp))
	assetID := uploadResp.Data.ID
	require.NotEmpty(t, assetID)
	require.Equal(t, "audio/wav", uploadResp.Data.MimeType)
	require.Equal(t, 1000, uploadResp.Data.DurationMS)

	// Range request succeeds with 206 Partial Content.
	rangeReq := httptest.NewRequest(http.MethodGet, "/api/v1/audio-studio/assets/"+assetID+"/content", nil)
	rangeReq.Header.Set("Range", "bytes=0-15")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, rangeReq)
	require.Equal(t, http.StatusPartialContent, w.Code)
	require.Equal(t, 16, w.Body.Len())
	require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))

	// 5. Cross-tenant isolation: another user cannot read, stream, or delete user 101's audio.
	userID = 202
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/audio-studio/assets/" + assetID},
		{http.MethodGet, "/api/v1/audio-studio/assets/" + assetID + "/content"},
		{http.MethodDelete, "/api/v1/audio-studio/assets/" + assetID},
	} {
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		require.Equal(t, http.StatusNotFound, w.Code, tc.method+" "+tc.path)
	}

	// 6. Owner can delete cleanly.
	userID = 101
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/audio-studio/assets/"+assetID, nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

func TestAudioStudioTTSIdempotencyReturnsExistingAssetWithoutRedispach(t *testing.T) {
	store := newHandlerMemAudioStore()
	blobs := newHandlerMemBlobStore()
	svc := service.NewAudioStudioService(store, blobs, nil)
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	h := NewAudioStudioHandler(svc, nil, nil, nil, nil, nil, nil, cfg)

	dispatchCount := 0
	h.SetTTSDispatcher(func(_ *gin.Context, _ *service.APIKey, _ []byte) (int, string, []byte) {
		dispatchCount++
		return http.StatusOK, "audio/wav", makeMinimalWAV(1)
	})

	// Pre-seed a completed asset for billing_request_id = "req-idem-1".
	reqID := "req-idem-1"
	existing, err := svc.SaveCompletedAudio(
		context.Background(),
		101,
		nil,
		service.CanvasAudioKindTTS,
		service.CanvasAudioSourceTTSGenerated,
		"镜1旁白",
		makeMinimalWAV(1),
		"audio/wav",
		"qwen-audio-3.1-tts-plus",
		"Cherry",
		&reqID,
		&service.CanvasAudioMetadata{Text: "暴雨夜巷"},
	)
	require.NoError(t, err)

	userID := int64(101)
	r := newTestAudioStudioRouter(h, &userID)
	body := `{"model":"qwen-audio-3.1-tts-plus","text":"暴雨夜巷","voice":"Cherry","request_id":"req-idem-1"}`
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/audio-studio/tts", bytes.NewBufferString(body)))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Zero(t, dispatchCount, "idempotent replay must not re-invoke billable TTS gateway")

	var resp struct {
		Data service.CanvasAudioAsset `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(t, existing.ID, resp.Data.ID)
}

func TestAudioStudioCatalogUsesWalletPricingAndAvoidsTokenPriceMismatch(t *testing.T) {
	store := newHandlerMemAudioStore()
	blobs := newHandlerMemBlobStore()
	svc := service.NewAudioStudioService(store, blobs, nil)
	cfg := &config.Config{}
	cfg.Gateway.CreativeCanvasEnabled = true
	h := NewAudioStudioHandler(svc, nil, nil, nil, nil, nil, nil, cfg)
	h.SetWalletTTSResolver(func(_ context.Context, user *service.User) ([]service.AudioStudioModel, error) {
		per10k := 2.0
		return []service.AudioStudioModel{
			{
				ID:                "qwen-audio-3.1-tts-plus",
				Name:              "qwen-audio-3.1-tts-plus",
				Provider:          "qwen",
				PricePer1MChars:   200.0,
				UnitPrice:         &per10k,
				PriceUnit:         "per_10k_chars",
				Currency:          "CNY",
				SupportsSpeed:     true,
				SupportsCustomVce: true,
				CharWeightMode:    "qwen_han2",
			},
		}, nil
	})

	// Token pricing on a PlazaModel must never be multiplied into a 1.1 CNY/1M fake TTS price.
	tokenInput := 0.0000011
	ttsPer1M := 200.0
	price1M, _, currency := extractTTSModelEffectivePrice(
		service.PlazaModel{
			Name:    "qwen-audio-3.1-tts-plus",
			Pricing: &service.ChannelModelPricing{BillingMode: service.BillingModeToken, InputPrice: &tokenInput},
		},
		service.PlazaGroup{
			DisplayCurrency: "CNY",
			DisplayUSDRate:  1,
			SourceGroup:     &service.Group{AudioTTSPricePerMillionChars: &ttsPer1M},
		},
		1.0,
		"CNY",
	)
	require.Equal(t, 200.0, price1M)
	require.Equal(t, "CNY", currency)

	// Catalog merges wallet TTS models when called with CLI principal.
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 101})
		c.Set("cli_oauth_principal", &service.CLIPrincipal{User: &service.User{ID: 101, Balance: 88.5}})
		c.Next()
	})
	r.GET("/catalog", h.Catalog)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/catalog", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var catResp struct {
		Data service.AudioStudioCatalog `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &catResp))
	require.Len(t, catResp.Data.Models, 1)
	require.Equal(t, "qwen-audio-3.1-tts-plus", catResp.Data.Models[0].ID)
	require.Equal(t, 200.0, catResp.Data.Models[0].PricePer1MChars)
	require.Equal(t, "CNY", catResp.Data.Models[0].Currency)
}

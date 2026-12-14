package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type customVoiceHandlerRepoStub struct {
	mu      sync.Mutex
	nextID  int64
	records []*service.UserCustomVoice
	deleted map[string]bool
}

func newCustomVoiceHandlerRepoStub() *customVoiceHandlerRepoStub {
	return &customVoiceHandlerRepoStub{nextID: 1, deleted: map[string]bool{}}
}

func (r *customVoiceHandlerRepoStub) Create(_ context.Context, voice *service.UserCustomVoice) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UTC()
	cp := *voice
	cp.ID = r.nextID
	r.nextID++
	cp.CreatedAt = now
	cp.UpdatedAt = now
	r.records = append(r.records, &cp)
	*voice = cp
	return nil
}

func (r *customVoiceHandlerRepoStub) GetForUser(_ context.Context, userID int64, voiceID string) (*service.UserCustomVoice, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.records) - 1; i >= 0; i-- {
		rec := r.records[i]
		if r.deleted[rec.PublicID] {
			continue
		}
		if rec.UserID == userID && (rec.PublicID == voiceID || rec.UpstreamVoiceID == voiceID) {
			cp := *rec
			return &cp, nil
		}
	}
	return nil, service.ErrCustomVoiceNotFound
}

func (r *customVoiceHandlerRepoStub) FindActiveOwnerByVoiceID(_ context.Context, voiceID string) (int64, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.records) - 1; i >= 0; i-- {
		rec := r.records[i]
		if r.deleted[rec.PublicID] {
			continue
		}
		if rec.PublicID == voiceID || rec.UpstreamVoiceID == voiceID {
			return rec.UserID, true, nil
		}
	}
	return 0, false, nil
}

func (r *customVoiceHandlerRepoStub) ListForUser(_ context.Context, userID int64, filter service.CustomVoiceListFilter) ([]*service.UserCustomVoice, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*service.UserCustomVoice, 0)
	for i := len(r.records) - 1; i >= 0; i-- {
		rec := r.records[i]
		if r.deleted[rec.PublicID] || rec.UserID != userID {
			continue
		}
		if filter.TargetModel != "" && rec.TargetModel != filter.TargetModel {
			continue
		}
		if filter.Provider != "" && rec.Provider != filter.Provider {
			continue
		}
		cp := *rec
		out = append(out, &cp)
	}
	return out, nil
}

func (r *customVoiceHandlerRepoStub) UpdateMetadataForUser(_ context.Context, userID int64, voiceID, preferredName, description string) (*service.UserCustomVoice, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.records {
		if r.deleted[rec.PublicID] {
			continue
		}
		if rec.UserID == userID && (rec.PublicID == voiceID || rec.UpstreamVoiceID == voiceID) {
			if preferredName != "" {
				rec.PreferredName = preferredName
			}
			if description != "" {
				rec.Description = description
			}
			rec.UpdatedAt = time.Now().UTC()
			cp := *rec
			return &cp, nil
		}
	}
	return nil, service.ErrCustomVoiceNotFound
}

func (r *customVoiceHandlerRepoStub) SoftDeleteForUser(_ context.Context, userID int64, voiceID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.records {
		if r.deleted[rec.PublicID] {
			continue
		}
		if rec.UserID == userID && (rec.PublicID == voiceID || rec.UpstreamVoiceID == voiceID) {
			r.deleted[rec.PublicID] = true
			rec.Status = "deleted"
			return nil
		}
	}
	return service.ErrCustomVoiceNotFound
}

type customVoiceAccountRepoStub struct {
	service.AccountRepository
	accounts map[int64]*service.Account
}

func (r *customVoiceAccountRepoStub) GetByID(_ context.Context, id int64) (*service.Account, error) {
	if acc, ok := r.accounts[id]; ok {
		cp := *acc
		return &cp, nil
	}
	return nil, service.ErrNoAvailableAccounts
}

func (r *customVoiceAccountRepoStub) ListSchedulableByPlatform(_ context.Context, platform string) ([]service.Account, error) {
	out := make([]service.Account, 0)
	for _, acc := range r.accounts {
		if acc.Platform == platform {
			out = append(out, *acc)
		}
	}
	return out, nil
}

func (r *customVoiceAccountRepoStub) ListSchedulableByGroupIDAndPlatform(_ context.Context, groupID int64, platform string) ([]service.Account, error) {
	out := make([]service.Account, 0)
	for _, acc := range r.accounts {
		if acc.Platform != platform {
			continue
		}
		for _, gid := range acc.GroupIDs {
			if gid == groupID {
				out = append(out, *acc)
				break
			}
		}
	}
	return out, nil
}

type customVoiceUserRepoStub struct {
	service.UserRepository
}

func (r *customVoiceUserRepoStub) GetByID(_ context.Context, id int64) (*service.User, error) {
	return &service.User{ID: id, Balance: 100, Status: service.StatusActive}, nil
}

type customVoiceConcurrencyCacheStub struct {
	service.ConcurrencyCache
}

func (c *customVoiceConcurrencyCacheStub) AcquireAccountSlot(context.Context, int64, int, string) (bool, error) {
	return true, nil
}
func (c *customVoiceConcurrencyCacheStub) ReleaseAccountSlot(context.Context, int64, string) error {
	return nil
}
func (c *customVoiceConcurrencyCacheStub) AcquireUserSlot(context.Context, int64, int, string) (bool, error) {
	return true, nil
}
func (c *customVoiceConcurrencyCacheStub) ReleaseUserSlot(context.Context, int64, string) error {
	return nil
}

type customVoiceHTTPStub struct {
	handler func(req *http.Request) (*http.Response, error)
}

func (u customVoiceHTTPStub) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	return u.handler(req)
}

func (u customVoiceHTTPStub) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.handler(req)
}

func TestCustomVoiceEndToEndMultiUserIsolationAndAccountBinding(t *testing.T) {
	gin.SetMode(gin.TestMode)

	groupID := int64(51)
	acc265 := &service.Account{
		ID:          265,
		Name:        "Qwen-Audio-3.1-TTS-Plus-A",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Concurrency: 10,
		GroupIDs:    []int64{groupID},
		Credentials: map[string]any{
			"base_url":      "https://maas.qianwenaiapi.com/compatible-mode/v1",
			"api_key":       "sk-qwen-265",
			"model_mapping": map[string]any{"qwen-audio-3.1-tts-plus": "qwen-audio-3.1-tts-plus"},
		},
	}
	acc266 := &service.Account{
		ID:          266,
		Name:        "Qwen-Audio-3.1-TTS-Plus-B",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Concurrency: 10,
		GroupIDs:    []int64{groupID},
		Credentials: map[string]any{
			"base_url":      "https://maas.qianwenaiapi.com/compatible-mode/v1",
			"api_key":       "sk-qwen-266",
			"model_mapping": map[string]any{"qwen-audio-3.1-tts-plus": "qwen-audio-3.1-tts-plus"},
		},
	}
	accRepo := &customVoiceAccountRepoStub{
		accounts: map[int64]*service.Account{265: acc265, 266: acc266},
	}

	var mu sync.Mutex
	var ttsAuthHeader string
	var ttsVoiceSent string
	var deletedVoices []string
	fakeWAV := []byte("RIFF\x24\x00\x00\x00WAVEfmt ")

	upstream := customVoiceHTTPStub{
		handler: func(req *http.Request) (*http.Response, error) {
			raw, _ := io.ReadAll(req.Body)
			mu.Lock()
			defer mu.Unlock()
			if strings.HasSuffix(req.URL.Path, "/api/v1/services/audio/tts/customization") {
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				in, _ := body["input"].(map[string]any)
				switch in["action"] {
				case "create", "create_voice":
					resp, _ := json.Marshal(map[string]any{
						"request_id": "ds-enroll-99",
						"output":     map[string]any{"voice_id": "qwen-audio-3.1-tts-plus-u101-bound265"},
					})
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(string(resp))),
					}, nil
				case "query_voice":
					resp, _ := json.Marshal(map[string]any{
						"request_id": "ds-query-99",
						"output":     map[string]any{"voice_id": in["voice_id"], "status": "OK"},
					})
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(string(resp))),
					}, nil
				default:
					voiceName, _ := in["voice_id"].(string)
					if voiceName == "" {
						voiceName, _ = in["voice"].(string)
					}
					deletedVoices = append(deletedVoices, voiceName)
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"output":{}}`)),
					}, nil
				}
			}
			// TTS synthesis endpoint
			ttsAuthHeader = req.Header.Get("Authorization")
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			in, _ := body["input"].(map[string]any)
			ttsVoiceSent, _ = in["voice"].(string)
			resp, _ := json.Marshal(map[string]any{
				"request_id": "ds-tts-1",
				"output": map[string]any{
					"audio": map[string]any{
						"data": base64.StdEncoding.EncodeToString(fakeWAV),
					},
				},
				"usage": map[string]any{"characters": 4},
			})
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(string(resp))),
			}, nil
		},
	}

	cfg := &config.Config{RunMode: config.RunModeStandard}
	gatewaySvc := service.NewOpenAIGatewayService(accRepo, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, upstream, nil, nil, nil, nil, nil, nil, nil, nil)
	billingCache := service.NewBillingCacheService(nil, &customVoiceUserRepoStub{}, nil, nil, nil, nil, cfg, nil)
	h := NewOpenAIGatewayHandler(gatewaySvc, service.NewConcurrencyService(&customVoiceConcurrencyCacheStub{}), billingCache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
	voiceRepo := newCustomVoiceHandlerRepoStub()
	voiceSvc := service.NewCustomVoiceService(voiceRepo)
	h.SetCustomVoiceService(voiceSvc)

	ttsGroup := &service.Group{ID: groupID, Name: "TTS", Platform: service.PlatformComposite, SubscriptionType: service.SubscriptionTypeStandard}
	userAKey1 := &service.APIKey{ID: 11, UserID: 101, GroupID: &groupID, Group: ttsGroup, User: &service.User{ID: 101, Balance: 100, Status: service.StatusActive}}
	userAKey2 := &service.APIKey{ID: 12, UserID: 101, GroupID: &groupID, Group: ttsGroup, User: &service.User{ID: 101, Balance: 100, Status: service.StatusActive}}
	userBKey := &service.APIKey{ID: 21, UserID: 202, GroupID: &groupID, Group: ttsGroup, User: &service.User{ID: 202, Balance: 100, Status: service.StatusActive}}

	// 1. User A enrolls a custom voice via multipart upload.
	var formBuf bytes.Buffer
	mw := multipart.NewWriter(&formBuf)
	require.NoError(t, mw.WriteField("model", "qwen-audio-3.1-tts-plus"))
	require.NoError(t, mw.WriteField("name", "主播音色"))
	fw, err := mw.CreateFormFile("file", "sample.wav")
	require.NoError(t, err)
	_, err = fw.Write(fakeWAV)
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/custom-voices", &formBuf)
	c.Request.Header.Set("Content-Type", mw.FormDataContentType())
	c.Set(string(middleware2.ContextKeyAPIKey), userAKey1)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 101, Concurrency: 5})
	h.CustomVoicesCreate(c)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	var created map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	publicID, _ := created["id"].(string)
	require.True(t, strings.HasPrefix(publicID, "cv_"))
	require.NotContains(t, rec.Body.String(), "qwen-audio-3.1-tts-plus-u101-bound265")
	require.NotContains(t, rec.Body.String(), "account_id")

	// Force the persisted binding to account 265 explicitly to verify pinned routing.
	voiceRepo.mu.Lock()
	voiceRepo.records[0].AccountID = 265
	voiceRepo.mu.Unlock()

	// 2. User A can list it using a SECOND API key (bound to User A account) AND via JWT /user/custom-voices.
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/custom-voices", nil)
	c.Set(string(middleware2.ContextKeyAPIKey), userAKey2)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 101, Concurrency: 5})
	h.CustomVoicesList(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), publicID)

	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/user/custom-voices", nil)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 101})
	h.UserListCustomVoices(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), publicID)

	// 3. User B CANNOT list, get, update, or delete User A's voice.
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/custom-voices", nil)
	c.Set(string(middleware2.ContextKeyAPIKey), userBKey)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 202, Concurrency: 5})
	h.CustomVoicesList(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), publicID)

	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodDelete, "/v1/custom-voices/"+publicID, nil)
	c.Params = gin.Params{{Key: "voice_id", Value: publicID}}
	c.Set(string(middleware2.ContextKeyAPIKey), userBKey)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 202, Concurrency: 5})
	h.CustomVoicesDelete(c)
	require.Equal(t, http.StatusNotFound, rec.Code)

	// 4. User B attempting TTS with User A's public_id OR raw upstream_voice_id is blocked with 404.
	for _, stolenVoice := range []string{publicID, "qwen-audio-3.1-tts-plus-u101-bound265"} {
		rec = httptest.NewRecorder()
		c, _ = gin.CreateTestContext(rec)
		body := `{"model":"qwen-audio-3.1-tts-plus","input":"盗用测试","voice":"` + stolenVoice + `"}`
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", strings.NewReader(body))
		c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), service.PlatformOpenAI))
		c.Set(string(middleware2.ContextKeyAPIKey), userBKey)
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 202, Concurrency: 5})
		h.AudioSpeech(c)
		require.Equal(t, http.StatusNotFound, rec.Code, "expected 404 for stolen voice %s", stolenVoice)
	}

	// 5. User A synthesizes with publicID -> routed strictly to bound account 265 with upstream voice ID.
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	body := `{"model":"qwen-audio-3.1-tts-plus","input":"你好","voice":"` + publicID + `"}`
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", strings.NewReader(body))
	c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), service.PlatformOpenAI))
	c.Set(string(middleware2.ContextKeyAPIKey), userAKey2)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 101, Concurrency: 5})
	h.AudioSpeech(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, fakeWAV, rec.Body.Bytes())
	require.Equal(t, "Bearer sk-qwen-265", ttsAuthHeader)
	require.Equal(t, "qwen-audio-3.1-tts-plus-u101-bound265", ttsVoiceSent)

	// 6. User A deletes via JWT account endpoint -> upstream DashScope delete triggered and local record soft-deleted.
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/user/custom-voices/"+publicID, nil)
	c.Params = gin.Params{{Key: "voice_id", Value: publicID}}
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 101})
	h.UserDeleteCustomVoice(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, []string{"qwen-audio-3.1-tts-plus-u101-bound265"}, deletedVoices)

	// Deleted voice can no longer be used for TTS.
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", strings.NewReader(body))
	c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), service.PlatformOpenAI))
	c.Set(string(middleware2.ContextKeyAPIKey), userAKey1)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 101, Concurrency: 5})
	h.AudioSpeech(c)
	require.Equal(t, http.StatusNotFound, rec.Code)

	// 7. When membership voice quota is 0 (e.g. Standard level), API-key voice enrollment is blocked with 422.
	h.SetVoiceQuotaResolver(func(context.Context, int64) (int, error) { return 0, nil })
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/custom-voices", strings.NewReader(`{"model":"qwen-audio-3.1-tts-plus","name":"Blocked","audio":"data:audio/wav;base64,UklGRiQAAABXQVZFZm10IBAAAAABAAEAESsAACJWAAACABAAZGF0YQAAAAA="}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware2.ContextKeyAPIKey), userBKey)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 202, Concurrency: 5})
	h.CustomVoicesCreate(c)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "voice_quota_exceeded")
}

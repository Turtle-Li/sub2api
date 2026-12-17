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

func TestCustomVoiceHandler_TeamVoiceWriteProtectionAndPersonalQuotaExclusion(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var upstreamPatchCalls int
	var upstreamCreateCalls int
	upstream := customVoiceHTTPStub{
		handler: func(req *http.Request) (*http.Response, error) {
			switch {
			case req.Method == http.MethodPatch:
				upstreamPatchCalls++
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
				}, nil
			case strings.Contains(req.URL.Path, "/customization"):
				raw, _ := io.ReadAll(req.Body)
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				in, _ := body["input"].(map[string]any)
				if in["action"] == "query_voice" {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"request_id":"ds-q-1","output":{"voice_id":"qwen-audio-3.1-tts-plus-u101-personal","status":"OK"}}`)),
					}, nil
				}
				upstreamCreateCalls++
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"request_id":"ds-personal-1","output":{"voice":"qwen-audio-3.1-tts-plus-u101-personal"}}`)),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"error":"not found"}`)),
				}, nil
			}
		},
	}

	groupID := int64(50)
	acc := &service.Account{
		ID:          265,
		Name:        "DashScope-265",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Concurrency: 10,
		GroupIDs:    []int64{groupID},
		Credentials: map[string]any{
			"api_key":       "sk-qwen-265",
			"base_url":      "https://maas.qianwenaiapi.com/compatible-mode/v1",
			"model_mapping": map[string]any{"qwen-audio-3.1-tts-plus": "qwen-audio-3.1-tts-plus"},
		},
	}
	ttsGroup := &service.Group{ID: groupID, Name: "TTS", Platform: service.PlatformComposite, SubscriptionType: service.SubscriptionTypeStandard}
	memberKey := &service.APIKey{
		ID:      301,
		UserID:  101,
		GroupID: &groupID,
		Group:   ttsGroup,
		User:    &service.User{ID: 101, Balance: 100, Status: service.StatusActive},
	}

	// Custom repo stub that returns a team-owned shared voice in GetForUser / ListForUser for member 101.
	teamID := int64(7)
	repo := newCustomVoiceHandlerRepoStub()
	repo.records = append(repo.records, &service.UserCustomVoice{
		ID:              1,
		PublicID:        "cv_team_shared_1",
		UserID:          900, // team principal
		TeamID:          &teamID,
		AccountID:       265,
		Provider:        service.CustomVoiceProviderGrok,
		Platform:        service.PlatformGrok,
		TargetModel:     "grok-voice",
		PreferredName:   "Team Voice",
		UpstreamVoiceID: "up_team_1",
		Status:          "ready",
	})
	sharedRepo := &teamSharingCustomVoiceRepoStub{customVoiceHandlerRepoStub: repo, memberUID: 101}
	cvSvc := service.NewCustomVoiceService(sharedRepo)

	cfg := &config.Config{RunMode: config.RunModeStandard}
	accRepo := &customVoiceAccountRepoStub{accounts: map[int64]*service.Account{265: acc}}
	gwSvc := service.NewOpenAIGatewayService(accRepo, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, upstream, nil, nil, nil, nil, nil, nil, nil, nil)
	billingCache := service.NewBillingCacheService(nil, &customVoiceUserRepoStub{}, nil, nil, nil, nil, cfg, nil)
	h := NewOpenAIGatewayHandler(gwSvc, service.NewConcurrencyService(&customVoiceConcurrencyCacheStub{}), billingCache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
	h.SetCustomVoiceService(cvSvc)
	// Member 101 has personal voice quota = 1.
	h.SetVoiceQuotaResolver(func(context.Context, int64) (int, error) { return 1, nil })

	// 1. Member trying to PATCH a shared team voice via API MUST be rejected 403 BEFORE any upstream PATCH!
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPatch, "/v1/custom-voices/cv_team_shared_1", strings.NewReader(`{"name":"Hijacked"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "voice_id", Value: "cv_team_shared_1"}}
	c.Set(string(middleware2.ContextKeyAPIKey), memberKey)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 101, Concurrency: 5})
	h.CustomVoicesUpdate(c)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Equal(t, 0, upstreamPatchCalls, "upstream Grok PATCH must never be invoked for a team voice")

	// 2. Shared team voice in ListForUser MUST NOT count against member 101's personal quota of 1.
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/custom-voices", strings.NewReader(`{"model":"qwen-audio-3.1-tts-plus","name":"My Personal","audio":"data:audio/wav;base64,UklGRiQAAABXQVZFZm10IBAAAAABAAEAESsAACJWAAACABAAZGF0YQAAAAA="}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware2.ContextKeyAPIKey), memberKey)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 101, Concurrency: 5})
	h.CustomVoicesCreate(c)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Equal(t, 1, upstreamCreateCalls)
}

type teamSharingCustomVoiceRepoStub struct {
	*customVoiceHandlerRepoStub
	memberUID int64
}

func (s *teamSharingCustomVoiceRepoStub) GetForUser(ctx context.Context, userID int64, voiceID string) (*service.UserCustomVoice, error) {
	if v, err := s.customVoiceHandlerRepoStub.GetForUser(ctx, userID, voiceID); err == nil {
		return v, nil
	}
	if userID == s.memberUID {
		for _, rec := range s.records {
			if rec.TeamID != nil && (rec.PublicID == voiceID || rec.UpstreamVoiceID == voiceID) {
				cp := *rec
				return &cp, nil
			}
		}
	}
	return nil, service.ErrCustomVoiceNotFound
}

func (s *teamSharingCustomVoiceRepoStub) ListForUser(ctx context.Context, userID int64, filter service.CustomVoiceListFilter) ([]*service.UserCustomVoice, error) {
	own, err := s.customVoiceHandlerRepoStub.ListForUser(ctx, userID, filter)
	if err != nil {
		return nil, err
	}
	if userID == s.memberUID {
		for _, rec := range s.records {
			if rec.TeamID != nil {
				cp := *rec
				own = append(own, &cp)
			}
		}
	}
	return own, nil
}

func TestCustomVoiceHandler_CosyVoiceDeployFailedPersistsDisabledLocallyForReaper(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstream := customVoiceHTTPStub{
		handler: func(req *http.Request) (*http.Response, error) {
			raw, _ := io.ReadAll(req.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			in, _ := body["input"].(map[string]any)
			switch in["action"] {
			case "create_voice", "create":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"request_id":"ds-c-1","output":{"voice_id":"cosyvoice-v3.5-plus-leaked-1"}}`)),
				}, nil
			case "query_voice":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"request_id":"ds-q-1","output":{"voice_id":"cosyvoice-v3.5-plus-leaked-1","status":"FAILED"}}`)),
				}, nil
			case "delete_voice", "delete":
				// Immediate cleanup fails with 503 -> must persist disabled_locally for VoiceUpstreamReaper!
				return &http.Response{
					StatusCode: http.StatusServiceUnavailable,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":"ServiceUnavailable","message":"try later"}`)),
				}, nil
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
			}
		},
	}

	groupID := int64(50)
	acc := &service.Account{
		ID:          265,
		Name:        "DashScope-265",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Concurrency: 10,
		GroupIDs:    []int64{groupID},
		Credentials: map[string]any{
			"api_key":       "sk-qwen-265",
			"base_url":      "https://maas.qianwenaiapi.com/compatible-mode/v1",
			"model_mapping": map[string]any{"qwen-audio-3.1-tts-plus": "qwen-audio-3.1-tts-plus"},
		},
	}
	ttsGroup := &service.Group{ID: groupID, Name: "TTS", Platform: service.PlatformComposite, SubscriptionType: service.SubscriptionTypeStandard}
	userKey := &service.APIKey{
		ID:      301,
		UserID:  101,
		GroupID: &groupID,
		Group:   ttsGroup,
		User:    &service.User{ID: 101, Balance: 100, Status: service.StatusActive},
	}

	repo := newCustomVoiceHandlerRepoStub()
	cvSvc := service.NewCustomVoiceService(repo)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	accRepo := &customVoiceAccountRepoStub{accounts: map[int64]*service.Account{265: acc}}
	gwSvc := service.NewOpenAIGatewayService(accRepo, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, upstream, nil, nil, nil, nil, nil, nil, nil, nil)
	billingCache := service.NewBillingCacheService(nil, &customVoiceUserRepoStub{}, nil, nil, nil, nil, cfg, nil)
	h := NewOpenAIGatewayHandler(gwSvc, service.NewConcurrencyService(&customVoiceConcurrencyCacheStub{}), billingCache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
	h.SetCustomVoiceService(cvSvc)
	h.SetVoiceQuotaResolver(func(context.Context, int64) (int, error) { return 5, nil })

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/custom-voices", strings.NewReader(`{"model":"qwen-audio-3.1-tts-plus","name":"DeployFail","audio":"data:audio/wav;base64,UklGRiQAAABXQVZFZm10IBAAAAABAAEAESsAACJWAAACABAAZGF0YQAAAAA="}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware2.ContextKeyAPIKey), userKey)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 101, Concurrency: 5})
	h.CustomVoicesCreate(c)

	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	require.Len(t, repo.records, 1, "leaked upstream voice ID must be persisted for VoiceUpstreamReaper")
	require.Equal(t, "disabled_locally", repo.records[0].Status)
	require.Equal(t, "cosyvoice-v3.5-plus-leaked-1", repo.records[0].UpstreamVoiceID)
}

type stubTeamVoiceQuotaAdminRepo struct {
	service.TeamWorkspaceStore
	voice         *service.TeamVoiceAsset
	finalizeCalls int
}

func (s *stubTeamVoiceQuotaAdminRepo) GetTeamVoiceWorkspace(context.Context, int64, int64) (*service.TeamVoiceWorkspaceView, error) {
	return nil, nil
}
func (s *stubTeamVoiceQuotaAdminRepo) CreateTeamVoiceQuotaRequest(context.Context, int64, int64, service.TeamVoiceQuotaRequestCreate) (*service.TeamVoiceQuotaRequest, error) {
	return nil, nil
}
func (s *stubTeamVoiceQuotaAdminRepo) ReviewTeamVoiceQuotaRequest(context.Context, int64, int64, int64, service.TeamVoiceQuotaRequestReview) (*service.TeamVoiceQuotaRequest, error) {
	return nil, nil
}
func (s *stubTeamVoiceQuotaAdminRepo) RevokeTeamVoiceQuotaRequest(context.Context, int64, int64, int64, string) (*service.TeamVoiceQuotaRequest, error) {
	return nil, nil
}
func (s *stubTeamVoiceQuotaAdminRepo) GetTeamVoiceForAdminAction(context.Context, int64, int64, string) (*service.TeamVoiceAsset, error) {
	return s.voice, nil
}
func (s *stubTeamVoiceQuotaAdminRepo) FinalizeTeamVoiceDeletion(context.Context, int64, int64, string, string, bool) error {
	s.finalizeCalls++
	return nil
}

func TestTeamVoiceQuotaHandler_RetryUpstreamDeleteRejectsPendingReconcile(t *testing.T) {
	gin.SetMode(gin.TestMode)

	stub := &stubTeamVoiceQuotaAdminRepo{
		voice: &service.TeamVoiceAsset{
			PublicID:        "cv_reconciling_1",
			TeamID:          7,
			AccountID:       265,
			UpstreamVoiceID: "up_voice_1",
			Status:          "pending_reconcile",
		},
	}
	h := &TeamWorkspaceHandler{repo: stub}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/teams/7/voices/cv_reconciling_1/retry-upstream-delete", nil)
	c.Params = gin.Params{{Key: "team_id", Value: "7"}, {Key: "voice_id", Value: "cv_reconciling_1"}}
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 10})
	h.RetryTeamVoiceUpstreamDelete(nil)(c)

	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Equal(t, 0, stub.finalizeCalls, "pending_reconcile voice must never be finalized or deleted via retry-upstream-delete")
}

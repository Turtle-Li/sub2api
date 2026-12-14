package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type memoryCustomVoiceRepo struct {
	mu      sync.Mutex
	nextID  int64
	records []*UserCustomVoice
	deleted map[string]bool
}

func newMemoryCustomVoiceRepo() *memoryCustomVoiceRepo {
	return &memoryCustomVoiceRepo{nextID: 1, deleted: map[string]bool{}}
}

func (r *memoryCustomVoiceRepo) Create(_ context.Context, voice *UserCustomVoice) error {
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

func (r *memoryCustomVoiceRepo) GetForUser(_ context.Context, userID int64, voiceID string) (*UserCustomVoice, error) {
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
	return nil, ErrCustomVoiceNotFound
}

func (r *memoryCustomVoiceRepo) FindActiveOwnerByVoiceID(_ context.Context, voiceID string) (int64, bool, error) {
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

func (r *memoryCustomVoiceRepo) ListForUser(_ context.Context, userID int64, filter CustomVoiceListFilter) ([]*UserCustomVoice, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*UserCustomVoice, 0)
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

func (r *memoryCustomVoiceRepo) UpdateMetadataForUser(_ context.Context, userID int64, voiceID, preferredName, description string) (*UserCustomVoice, error) {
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
	return nil, ErrCustomVoiceNotFound
}

func (r *memoryCustomVoiceRepo) SoftDeleteForUser(_ context.Context, userID int64, voiceID string) error {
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
	return ErrCustomVoiceNotFound
}

func TestCustomVoiceMultiUserIsolationResolution(t *testing.T) {
	repo := newMemoryCustomVoiceRepo()
	svc := NewCustomVoiceService(repo)
	ctx := context.Background()

	vA := &UserCustomVoice{
		UserID:          101,
		AccountID:       265,
		Provider:        CustomVoiceProviderDashScope,
		Platform:        PlatformOpenAI,
		TargetModel:     "qwen-audio-3.1-tts-plus",
		PreferredName:   "Alice Voice",
		UpstreamVoiceID: "qwen-audio-3.1-tts-plus-u101_alice-abc123",
	}
	require.NoError(t, svc.CreateRecord(ctx, vA))
	require.True(t, strings.HasPrefix(vA.PublicID, CustomVoicePublicIDPrefix))

	// Owner resolves by public_id or upstream_voice_id and gets pinned account 265.
	resByPublic, err := svc.ResolveVoiceForUserTTS(ctx, 101, vA.PublicID)
	require.NoError(t, err)
	require.True(t, resByPublic.Matched)
	require.False(t, resByPublic.ForeignOwned)
	require.Equal(t, int64(265), resByPublic.Voice.AccountID)
	require.Equal(t, vA.UpstreamVoiceID, resByPublic.Voice.UpstreamVoiceID)

	resByUpstream, err := svc.ResolveVoiceForUserTTS(ctx, 101, vA.UpstreamVoiceID)
	require.NoError(t, err)
	require.True(t, resByUpstream.Matched)
	require.False(t, resByUpstream.ForeignOwned)

	// Another user (202) attempting to use User 101's public_id OR raw upstream_voice_id MUST be blocked.
	stolenByPublic, err := svc.ResolveVoiceForUserTTS(ctx, 202, vA.PublicID)
	require.NoError(t, err)
	require.False(t, stolenByPublic.Matched)
	require.True(t, stolenByPublic.ForeignOwned)

	stolenByUpstream, err := svc.ResolveVoiceForUserTTS(ctx, 202, vA.UpstreamVoiceID)
	require.NoError(t, err)
	require.False(t, stolenByUpstream.Matched)
	require.True(t, stolenByUpstream.ForeignOwned)

	// Unknown cv_ ID must never pass through to upstream.
	unknownCV, err := svc.ResolveVoiceForUserTTS(ctx, 202, "cv_000000000000000000000000")
	require.NoError(t, err)
	require.False(t, unknownCV.Matched)
	require.True(t, unknownCV.ForeignOwned)

	// Built-in system voice passes through untouched for all users.
	systemVoice, err := svc.ResolveVoiceForUserTTS(ctx, 202, "Cherry")
	require.NoError(t, err)
	require.False(t, systemVoice.Matched)
	require.False(t, systemVoice.ForeignOwned)

	// List isolation: User 202 sees empty list, User 101 sees their voice.
	list202, err := svc.ListForUser(ctx, 202, CustomVoiceListFilter{})
	require.NoError(t, err)
	require.Empty(t, list202)

	list101, err := svc.ListForUser(ctx, 101, CustomVoiceListFilter{})
	require.NoError(t, err)
	require.Len(t, list101, 1)
	require.Equal(t, vA.PublicID, list101[0].PublicID)
}

func TestDashScopeVoiceEnrollmentAndDelete(t *testing.T) {
	origInterval := dashScopeCosyVoicePollInterval
	dashScopeCosyVoicePollInterval = time.Millisecond
	t.Cleanup(func() { dashScopeCosyVoicePollInterval = origInterval })

	t.Run("qwen-audio-3.1 uses voice-enrollment create_voice/query_voice/delete_voice", func(t *testing.T) {
		var seenActions []string
		var capturedCreate map[string]any
		var capturedDelete map[string]any
		queryCount := 0

		svc := &OpenAIGatewayService{
			cfg: &config.Config{},
			httpUpstream: staticAudioUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					require.Equal(t, "https://maas.qianwenaiapi.com/api/v1/services/audio/tts/customization", req.URL.String())
					raw, _ := io.ReadAll(req.Body)
					var body map[string]any
					require.NoError(t, json.Unmarshal(raw, &body))
					input, ok := body["input"].(map[string]any)
					require.True(t, ok)
					action, ok := input["action"].(string)
					require.True(t, ok)
					seenActions = append(seenActions, action)
					switch action {
					case "create_voice":
						capturedCreate = body
						respBytes, _ := json.Marshal(map[string]any{
							"request_id": "req-enroll-31",
							"output":     map[string]any{"voice_id": "qwen-audio-3.1-tts-plus-u101demo-xyz"},
						})
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(string(respBytes))),
						}, nil
					case "query_voice":
						queryCount++
						status := "DEPLOYING"
						if queryCount >= 2 {
							status = "OK"
						}
						respBytes, _ := json.Marshal(map[string]any{
							"request_id": "req-query-31",
							"output":     map[string]any{"voice_id": input["voice_id"], "status": status},
						})
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(string(respBytes))),
						}, nil
					default:
						capturedDelete = body
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(`{"output":{},"request_id":"req-del-31"}`)),
						}, nil
					}
				},
			},
		}

		acc := &Account{
			ID:       265,
			Platform: PlatformOpenAI,
			Type:     AccountTypeAPIKey,
			Credentials: map[string]any{
				"base_url":      "https://maas.qianwenaiapi.com/compatible-mode/v1",
				"api_key":       "sk-qwen-test",
				"model_mapping": map[string]any{"qwen-audio-3.1-tts-plus": "qwen-audio-3.1-tts-plus"},
			},
		}

		wavURI, err := EncodeCustomVoiceAudioBytes([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), "audio/wav")
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(wavURI, "data:audio/wav;base64,"))

		pref := BuildDashScopePreferredName(101, "中文 音色 My-Voice!")
		require.True(t, strings.HasPrefix(pref, "u101_"))
		require.LessOrEqual(t, len(pref), 32)
		cosyPrefix := BuildDashScopeCosyVoicePrefix(pref)
		require.LessOrEqual(t, len(cosyPrefix), 10)
		require.NotContains(t, cosyPrefix, "_")

		res, status, _, err := svc.EnrollDashScopeVoice(context.Background(), acc, DashScopeVoiceEnrollRequest{
			TargetModel:   "qwen-audio-3.1-tts-plus",
			PreferredName: pref,
			AudioDataURI:  wavURI,
			Language:      "zh",
		})
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, status)
		require.Equal(t, "qwen-audio-3.1-tts-plus-u101demo-xyz", res.UpstreamVoiceID)
		require.Equal(t, "voice-enrollment", capturedCreate["model"])
		in, ok := capturedCreate["input"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, "qwen-audio-3.1-tts-plus", in["target_model"])
		require.Equal(t, wavURI, in["url"])
		require.Equal(t, cosyPrefix, in["prefix"])

		require.NoError(t, svc.DeleteDashScopeVoice(context.Background(), acc, res.UpstreamVoiceID))
		require.Equal(t, []string{"create_voice", "query_voice", "query_voice", "delete_voice"}, seenActions)
		require.Equal(t, "voice-enrollment", capturedDelete["model"])
		delIn, ok := capturedDelete["input"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, res.UpstreamVoiceID, delIn["voice_id"])
	})

	t.Run("legacy qwen3-tts-vc keeps qwen-voice-enrollment create/delete", func(t *testing.T) {
		var seenActions []string
		var capturedCreate map[string]any
		var capturedDelete map[string]any

		svc := &OpenAIGatewayService{
			cfg: &config.Config{},
			httpUpstream: staticAudioUpstream{
				handler: func(req *http.Request) (*http.Response, error) {
					raw, _ := io.ReadAll(req.Body)
					var body map[string]any
					require.NoError(t, json.Unmarshal(raw, &body))
					input, ok := body["input"].(map[string]any)
					require.True(t, ok)
					action, ok := input["action"].(string)
					require.True(t, ok)
					seenActions = append(seenActions, action)
					if action == "create" {
						capturedCreate = body
						respBytes, _ := json.Marshal(map[string]any{
							"request_id": "req-enroll-legacy",
							"output":     map[string]any{"voice": "qwen3-tts-vc-u101_demo-xyz"},
						})
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(string(respBytes))),
						}, nil
					}
					capturedDelete = body
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"output":{}}`)),
					}, nil
				},
			},
		}

		acc := &Account{
			ID:       265,
			Platform: PlatformOpenAI,
			Type:     AccountTypeAPIKey,
			Credentials: map[string]any{
				"base_url":      "https://maas.qianwenaiapi.com/compatible-mode/v1",
				"api_key":       "sk-qwen-test",
				"model_mapping": map[string]any{"qwen3-tts-vc": "qwen3-tts-vc"},
			},
		}

		wavURI, err := EncodeCustomVoiceAudioBytes([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), "audio/wav")
		require.NoError(t, err)
		res, status, _, err := svc.EnrollDashScopeVoice(context.Background(), acc, DashScopeVoiceEnrollRequest{
			TargetModel:   "qwen3-tts-vc",
			PreferredName: "u101_demo_abc",
			AudioDataURI:  wavURI,
		})
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, status)
		require.Equal(t, "qwen-voice-enrollment", capturedCreate["model"])
		require.NoError(t, svc.DeleteDashScopeVoice(context.Background(), acc, res.UpstreamVoiceID))
		require.Equal(t, []string{"create", "delete"}, seenActions)
		require.Equal(t, "qwen-voice-enrollment", capturedDelete["model"])
		delIn, ok := capturedDelete["input"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, res.UpstreamVoiceID, delIn["voice"])
	})
}

func TestCustomVoiceHelpersAndJSONRedaction(t *testing.T) {
	rawB64 := base64.StdEncoding.EncodeToString([]byte("ID3fake-mp3"))
	uri, err := NormalizeCustomVoiceAudioDataURI(rawB64, "")
	require.NoError(t, err)
	require.Equal(t, "data:audio/mpeg;base64,"+rawB64, uri)

	_, err = NormalizeCustomVoiceAudioDataURI("data:text/plain;base64,aGVsbG8=", "")
	require.Error(t, err)

	body := []byte(`{"model":"qwen-audio-3.1-tts-plus","voice":"cv_abc","input":"你好"}`)
	replaced := ReplaceVoiceInTTSBody(body, "qwen-audio-3.1-tts-plus-u1-xyz")
	require.Contains(t, string(replaced), `"voice":"qwen-audio-3.1-tts-plus-u1-xyz"`)
	require.Contains(t, string(replaced), `"input":"你好"`)

	// Ensure AccountID and UpstreamVoiceID are never serialized to end-user JSON.
	rec := &UserCustomVoice{
		PublicID:        "cv_123456",
		VoiceID:         "cv_123456",
		UserID:          101,
		AccountID:       265,
		Provider:        CustomVoiceProviderDashScope,
		Platform:        PlatformOpenAI,
		TargetModel:     "qwen-audio-3.1-tts-plus",
		PreferredName:   "My Voice",
		UpstreamVoiceID: "secret-upstream-voice-id",
		Status:          "ready",
	}
	b, err := json.Marshal(rec)
	require.NoError(t, err)
	require.Contains(t, string(b), `"id":"cv_123456"`)
	require.NotContains(t, string(b), "secret-upstream-voice-id")
	require.NotContains(t, string(b), "account_id")
}

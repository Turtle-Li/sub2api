package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type bgmMockAccounts []Account

func (a bgmMockAccounts) ListSchedulable(context.Context) ([]Account, error) { return a, nil }
func (a bgmMockAccounts) GetByID(_ context.Context, id int64) (*Account, error) {
	for _, item := range a {
		if item.ID == id {
			return &item, nil
		}
	}
	return nil, ErrAccountNotFound
}

type bgmRoundTrip func(*http.Request) (*http.Response, error)

func (f bgmRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func bgmMockResponse(r *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: r}
}
func mockKieBGMAccount(id int64, priority int) Account {
	return Account{ID: id, Priority: priority, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"api_key": fmt.Sprint("fixture-", id), "model_mapping": map[string]any{"suno-v6": "V6"}}, Extra: map[string]any{"bgm_provider": kieBGMProviderID}}
}

func TestBGMVocalSong(t *testing.T) {
	legacy := BGMGenerationRequest{Model: "suno-v6", Prompt: "demo", Instrumental: true}
	require.Equal(t, "23f8ce212bb6efa3bbba319a939359ddea6c4e6650af3dc0244ed33e0a437bcb", bgmRequestDigest(legacy, nil))
	lyrics := "[Verse 1]\r\n\n [Chorus] \n" + strings.Repeat("风", 25)
	r, err := normalizeBGMRequest(BGMGenerationRequest{Lyrics: lyrics, VocalGender: " F ", Mode: BGMModePresetPool})
	require.NoError(t, err)
	require.Equal(t, "pop vocal song", r.Prompt)
	require.Equal(t, strings.Repeat("风", 24), r.Title)
	require.Equal(t, BGMModeCustomDual, r.Mode)
	require.Equal(t, "f", r.VocalGender)
	svc := NewAudioStudioService(newMemAudioAssetStore(), newMemAudioBlobStore(), NewBGMProviderRegistry(&stubBGMProvider{id: "suno", taskID: "vocal"}))
	asset, err := svc.SubmitBGM(t.Context(), 1, nil, "", BGMGenerationRequest{Model: "suno-v5", Lyrics: lyrics, VocalGender: " F "})
	require.NoError(t, err)
	require.Equal(t, r.Title, asset.Title)
	encoded, err := MarshalCanvasAudioMetadata(asset.Metadata)
	require.NoError(t, err)
	meta := UnmarshalCanvasAudioMetadata(encoded)
	require.Equal(t, lyrics, meta.Lyrics)
	require.Equal(t, "f", meta.VocalGender)
	for _, change := range []func(*BGMGenerationRequest){func(x *BGMGenerationRequest) { x.VocalGender = "m" }, func(x *BGMGenerationRequest) { x.Lyrics += "!" }, func(x *BGMGenerationRequest) { x.Instrumental = true }} {
		other := r
		change(&other)
		require.NotEqual(t, bgmRequestDigest(r, nil), bgmRequestDigest(other, nil))
	}
	_, err = normalizeBGMRequest(BGMGenerationRequest{Prompt: "pop", VocalGender: "other"})
	require.ErrorIs(t, err, ErrAudioAssetInvalid)
	p := &KieSunoBGMProvider{accounts: bgmMockAccounts{mockKieBGMAccount(1, 1)}}
	p.api = &http.Client{Transport: bgmRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return bgmMockResponse(req, 200, `{"code":200,"data":80}`), nil
		}
		require.Equal(t, "/api/v1/generate", req.URL.Path)
		var body map[string]any
		require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
		if body["instrumental"] == true {
			require.NotContains(t, body, "vocalGender")
		} else {
			require.Equal(t, "f", body["vocalGender"])
			require.Equal(t, lyrics, body["prompt"])
			require.Equal(t, r.Prompt, body["style"])
		}
		return bgmMockResponse(req, 200, `{"code":200,"data":{"taskId":"vocal"}}`), nil
	})}
	_, err = p.Submit(t.Context(), r)
	require.NoError(t, err)
	r.Instrumental = true
	_, err = p.Submit(t.Context(), r)
	require.NoError(t, err)
}

func TestKieSunoBGMSchedulingAffinityAndTakes(t *testing.T) {
	as := bgmMockAccounts{mockKieBGMAccount(22, 2), mockKieBGMAccount(11, 1), mockKieBGMAccount(33, 0)}
	as[2].Status = "disabled"
	seen := []string{}
	p := &KieSunoBGMProvider{accounts: as}
	p.api = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
		auth := r.Header.Get("Authorization")
		seen = append(seen, r.Method+" "+r.URL.Path+" "+auth)
		switch r.URL.Path {
		case "/api/v1/chat/credit":
			if strings.HasSuffix(auth, "11") {
				return bgmMockResponse(r, 200, `{"code":200,"data":7}`), nil
			}
			return bgmMockResponse(r, 200, `{"code":200,"data":80}`), nil
		case "/api/v1/generate":
			var v map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&v))
			require.Equal(t, true, v["customMode"])
			require.Equal(t, true, v["instrumental"])
			require.Equal(t, "V6", v["model"])
			require.Contains(t, v["style"], "guzheng")
			require.Equal(t, "vocals, singing, Japanese koto, shamisen, shakuhachi", v["negativeTags"])
			return bgmMockResponse(r, 200, `{"code":200,"data":{"taskId":"test-a"}}`), nil
		case "/api/v1/generate/record-info":
			require.Equal(t, "test-a", r.URL.Query().Get("taskId"))
			return bgmMockResponse(r, 200, `{"code":200,"data":{"status":"SUCCESS","response":{"sunoData":[{"audioUrl":"https://media.example.com/a","title":"A","duration":1.01,"modelName":"V6"},{"audioUrl":"https://media.example.com/b","title":"B","duration":1.2},{"audioUrl":"https://media.example.com/c"}]}}}`), nil
		default:
			t.Fatalf("unexpected URL %s", r.URL)
			return nil, errors.New("unexpected route")
		}
	})}
	media := make([]byte, 417*2)
	copy(media, []byte{255, 251, 144, 0})
	copy(media[417:], []byte{255, 251, 144, 0})
	p.audio = &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
		require.Empty(t, r.Header.Get("Authorization"))
		require.NotEqual(t, "/c", r.URL.Path)
		return bgmMockResponse(r, 200, string(media)), nil
	})}
	r, e := normalizeBGMRequest(BGMGenerationRequest{PresetTag: "guofeng-cultural", Instrumental: true})
	require.NoError(t, e)
	ref, e := p.Submit(t.Context(), r)
	require.NoError(t, e)
	require.Equal(t, "22:test-a", ref)
	status, e := p.Poll(t.Context(), ref)
	require.NoError(t, e)
	require.Equal(t, CanvasAudioStatusCompleted, status.Status)
	require.Len(t, status.Takes, 2)
	require.Equal(t, 1010, status.Takes[0].DurationMS)
	require.Equal(t, []string{"GET /api/v1/chat/credit Bearer fixture-11", "GET /api/v1/chat/credit Bearer fixture-22", "POST /api/v1/generate Bearer fixture-22", "GET /api/v1/generate/record-info Bearer fixture-22"}, seen)
	p.audio.Transport = bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "/a", r.URL.Path, "private single only downloads take A")
		return bgmMockResponse(r, 200, string(media)), nil
	})
	single, e := p.pollTakes(t.Context(), ref, 1)
	require.NoError(t, e)
	require.Len(t, single.Takes, 1)
	p.audio.Transport = bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "/a", r.URL.Path, "unavailable A does not promote B")
		return bgmMockResponse(r, http.StatusNotFound, ""), nil
	})
	_, e = p.pollTakes(t.Context(), ref, 1)
	require.ErrorIs(t, e, errKieTakeUnavailable)
}

func TestKieSunoBGMAmbiguousSubmissionDoesNotFallThrough(t *testing.T) {
	posts := 0
	p := &KieSunoBGMProvider{accounts: bgmMockAccounts{mockKieBGMAccount(1, 1), mockKieBGMAccount(2, 2)}, api: &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			return bgmMockResponse(r, 200, `{"code":200,"data":80}`), nil
		}
		posts++
		return nil, errors.New("connection closed after write")
	})}}
	_, e := p.Submit(t.Context(), BGMGenerationRequest{Model: "suno-v6", Prompt: "fixture"})
	require.ErrorIs(t, e, errKieBGMUnknown)
	require.Equal(t, 1, posts)
}

func TestKieSunoBGMOnlyRotatesOnConfirmedRefusal(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		rotate bool
	}{
		{"http_with_id", 400, `{"code":400,"data":{"taskId":"paid"}}`, false},
		{"truncated", 429, `{"code":429`, false},
		{"business_with_id", 200, `{"code":422,"data":{"taskId":"paid"}}`, false},
		{"top_id", 429, `{"code":429,"taskId":"paid"}`, false},
		{"duplicate_data", 429, `{"code":429,"data":{"taskId":"paid"},"data":null}`, false},
		{"trailing", 429, `{"code":429} {"taskId":"paid"}`, false},
		{"oversize", 429, `{"code":429}` + strings.Repeat(" ", 1<<20), false},
		{"contradictory", 429, `{"code":200,"msg":"ok"}`, false},
		{"empty", 429, `{}`, false},
		{"server_error", 503, `{"code":429}`, false},
		{"queued_flag", 429, `{"code":429,"queued":true}`, false},
		{"processing_flag", 429, `{"code":429,"processing":true}`, false},
		{"accepted_upper_str", 200, `{"code":422,"accepted":"TRUE"}`, false},
		{"accepted_unknown_str", 429, `{"code":429,"accepted":"maybe"}`, false},
		{"explicit_false_flags_still_refuse", 429, `{"code":429,"queued":false,"processing":false,"accepted":"false","msg":"Too many requests"}`, true},
		{"refusal", 429, `{"code":429,"msg":"Too many requests","data":null}`, true},
		{"business_refusal", 200, `{"code":422,"msg":"invalid prompt"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			posts := 0
			p := &KieSunoBGMProvider{accounts: bgmMockAccounts{mockKieBGMAccount(1, 1), mockKieBGMAccount(2, 2)}, api: &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
				if r.Method == "GET" {
					return bgmMockResponse(r, 200, `{"code":200,"data":80}`), nil
				}
				posts++
				if posts == 1 {
					return bgmMockResponse(r, tc.status, tc.body), nil
				}
				return bgmMockResponse(r, 200, `{"code":200,"data":{"taskId":"second"}}`), nil
			})}}
			ref, err := p.Submit(t.Context(), BGMGenerationRequest{Model: "suno-v6", Prompt: "fixture"})
			if tc.rotate {
				require.NoError(t, err)
				require.Equal(t, "2:second", ref)
				require.Equal(t, 2, posts)
			} else {
				require.ErrorIs(t, err, errKieBGMUnknown)
				require.Empty(t, ref)
				require.Equal(t, 1, posts)
			}
		})
	}
}

func TestKieSunoBGMAudioRejectsBlockedURLsAndNonMP3(t *testing.T) {
	hits := 0
	c := &http.Client{Transport: bgmRoundTrip(func(r *http.Request) (*http.Response, error) {
		hits++
		return bgmMockResponse(r, 200, "ID3 is not enough"), nil
	})}
	for _, u := range []string{"file:///tmp/local", "http://127.0.0.1/b", "http://[::1]/a", "http://169.254.169.254/a", "http://user:pass@public.example/a"} {
		_, e := downloadKieTake(t.Context(), c, u)
		require.Error(t, e)
	}
	require.Zero(t, hits)
	_, e := downloadKieTake(t.Context(), c, "https://public.example/a")
	require.ErrorIs(t, e, ErrAudioAssetUnsupportedMedia)
	require.Equal(t, 1, hits)
}

func TestBGMScenePresetsAndModeIsolation(t *testing.T) {
	var s *AudioStudioService
	tags := s.BGMPresetTags(t.Context())
	require.Len(t, tags, 14)
	for _, p := range tags {
		got, e := normalizeBGMRequest(BGMGenerationRequest{PresetTag: p.ID, Prompt: p.DefaultPrompt, Instrumental: true})
		require.NoError(t, e)
		require.Equal(t, BGMModePresetPool, got.Mode)
		for _, alias := range []string{strings.ToUpper(p.ID), p.Label, p.DefaultPrompt} {
			matched, err := normalizeBGMRequest(BGMGenerationRequest{Prompt: " " + alias + " ", Mood: p.Mood, Instrumental: true})
			require.NoError(t, err)
			require.Equal(t, got, matched, alias)
		}
		got, e = normalizeBGMRequest(BGMGenerationRequest{PresetTag: p.ID, Prompt: "a different requested composition", Instrumental: true})
		require.NoError(t, e)
		require.Equal(t, BGMModeCustomDual, got.Mode)
		require.Contains(t, got.Prompt, "a different requested composition")
		style, negative := bgmPromptStyle(got)
		if p.AntiJapaneseGuard {
			require.Contains(t, style, "Chinese pentatonic scale")
			require.Contains(t, negative, "Japanese koto")
		} else {
			require.Equal(t, "vocals, singing", negative)
		}
	}
	for _, tc := range []struct {
		name, mode, tag, prompt, lyrics string
		instrumental                    bool
		wantMode, wantTag               string
	}{
		{"keyword", "auto", "", "为苏州文旅拍摄的国风短片", "", true, BGMModeCustomDual, ""},
		{"forced keyword", BGMModePresetPool, "", "80年代复古迪斯科，适合电商大促带心跳声和钟声", "", true, BGMModeCustomDual, ""},
		{"forced custom", BGMModePresetPool, "tech-launch", "custom", "", true, BGMModeCustomDual, "tech-launch"},
		{"unmatched default mode", "", "", "rubber ducks with odd meters", "", true, BGMModeCustomDual, ""},
		{"vocals", "", "", "warm acoustic guitar", "chorus", false, BGMModeCustomDual, ""},
		{"vocals without lyrics", "auto", "", "电商宣传", "", false, BGMModeCustomDual, ""},
		{"lyrics on explicit preset", "", "ecommerce-promo", "custom", "chorus", true, BGMModeCustomDual, "ecommerce-promo"},
		{"explicit dual", BGMModeCustomDual, "", "warm acoustic guitar", "", true, BGMModeCustomDual, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeBGMRequest(BGMGenerationRequest{Mode: tc.mode, PresetTag: tc.tag, Prompt: tc.prompt, Instrumental: tc.instrumental, Lyrics: tc.lyrics})
			require.NoError(t, err)
			require.Equal(t, tc.wantMode, got.Mode)
			require.Equal(t, tc.wantTag, got.PresetTag)
			require.Equal(t, tc.prompt, got.Prompt)
		})
	}
	for _, tag := range []string{"", tags[0].ID} {
		got, err := normalizeBGMRequest(BGMGenerationRequest{Instrumental: true, Mode: BGMModePresetPool, PresetTag: tag, Prompt: tags[0].DefaultPrompt, Mood: "custom"})
		require.NoError(t, err)
		require.Equal(t, BGMModeCustomDual, got.Mode)
		require.Equal(t, tag, got.PresetTag)
		require.Equal(t, "custom", got.Mood)
	}
	_, err := normalizeBGMRequest(BGMGenerationRequest{Mode: BGMModeCustomSingle, Prompt: "private"})
	require.ErrorIs(t, err, ErrAudioAssetInvalid)
}

func TestClassifyBGMPresetTagCoversCatalog(t *testing.T) {
	for _, tc := range []struct{ tag, zh, en string }{
		{"guofeng-cultural", "江南山水和古筝", "Chinese traditional orchestral"},
		{"guofeng-epic", "宏大的国潮鼓阵", "Chinese epic with live drums"},
		{"ambient-zen", "古琴与清疏的留白", "Meditation with temple bells"},
		{"gov-grand", "企业愿景片的庄严铜管", "Corporate video with large strings"},
		{"gov-documentary", "这段是关于工匠的纪录片", "Human-interest documentary"},
		{"ecommerce-promo", "轻松的商品展示", "E-commerce product promo"},
		{"ecommerce-luxury", "轻奢皮包的细节片", "High-end branding"},
		{"tech-launch", "机械臂的科技发布会", "Futuristic product launch"},
		{"tech-cyber", "霓虹雨夜", "Dark synthwave with kick"},
		{"warm-healing", "轻柔的木吉他", "Warm acoustic guitar"},
		{"vlog-sunny", "阳光小旅行", "Sunny vlog with warm strings"},
		{"suspense-twist", "剧情末段反转", "Noir plot twist"},
		{"epic-trailer", "院线大片预告", "Hybrid film trailer"},
		{"youth-energy", "热血运动混剪", "Energetic sports montage"},
	} {
		for _, prompt := range []string{tc.zh, tc.en} {
			got, ok := ClassifyBGMPresetTag(prompt, "warm-healing")
			require.True(t, ok, prompt)
			require.Equal(t, tc.tag, got, prompt)
		}
	}
	tag, ok := ClassifyBGMPresetTag("ten dozen rubber ducks", "")
	require.False(t, ok)
	require.Empty(t, tag)
	tag, ok = ClassifyBGMPresetTag("miscellaneous", "suspense-twist")
	require.True(t, ok)
	require.Equal(t, "suspense-twist", tag)
}

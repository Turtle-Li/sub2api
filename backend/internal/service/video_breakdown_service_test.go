package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

const breakdownMovie = "0000ftypisomfixture"

func breakdownFixture() (breakdownMedia, VideoBreakdown) {
	meta := VideoBreakdownSourceMeta{DurationMS: 2000, Width: 1280, Height: 720, HasAudio: true}
	m := breakdownMedia{SourceMeta: meta, Shots: []breakdownCut{{ShotID: 1, StartMS: 0, EndMS: 2000, DurationMS: 2000, Transition: "none", Keyframes: map[string]string{"start": "YQ==", "mid": "Yg==", "end": "Yw=="}}}, ContactSheet: "anBn", Analysis: base64.StdEncoding.EncodeToString([]byte(breakdownMovie))}
	result := VideoBreakdown{SchemaVersion: VideoBreakdownSchema, GlobalProfile: map[string]any{"summary": "试用"}, SourceMeta: meta, Shots: []VideoBreakdownShot{{ShotID: 1, EndMS: 2000, DurationMS: 2000, CameraMovement: "push", Narration: "打开[商品]", CloneBlueprint: VideoBreakdownBlueprint{VideoRefRecommended: true, FirstFramePrompt: "包装", VideoPrompt: "推进"}}}}
	return m, result
}
func breakdownTestConfig(base string) *config.Config {
	c := mediaConfig(base)
	c.Gateway.CreativeCanvasEnabled = true
	c.VideoBreakdown = config.VideoBreakdownConfig{Enabled: true, PreprocessURL: base, PreprocessAPIKey: "private-worker", ProvidersJSON: fmt.Sprintf(`[{"id":"cloud","driver":"gemini_native","adapter_tier":"native_av","base_url":%q,"api_key":"private-cloud","model":"test-gemini","priority":2,"enabled":true,"estimated_credits_per_min":2},{"id":"edge","model":"tiny","driver":"local_mlx","adapter_tier":"native_av","priority":1,"enabled":true,"max_duration_seconds":60,"fallback_to":["cloud"]}]`, base), UseMediaToolsASR: true, MaxVideoBytes: 128, MaxDurationSeconds: 180, MaxConcurrent: 1, MaxQueue: 1, DailyLimit: 1, PerMinuteLimit: 2, JobTTLMinutes: 10}
	return c
}
func waitBreakdown(t *testing.T, s *VideoBreakdownService, id string) *VideoBreakdownJob {
	t.Helper()
	var job *VideoBreakdownJob
	require.Eventually(t, func() bool {
		j, e := s.GetJob(t.Context(), 7, id)
		if e != nil {
			return false
		}
		job = j
		return j.Status == "failed" || j.Status == "completed"
	}, 4*time.Second, 10*time.Millisecond)
	return job
}
func TestVideoBreakdownProviders(t *testing.T) {
	for _, mode := range []string{"local_mlx", "gemini_native", "native_video_frames", "contact_sheet"} {
		t.Run(mode, func(t *testing.T) {
			m, result := breakdownFixture()
			m.Transcript = "spoken"
			text, _ := json.Marshal(result)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				body := string(raw)
				if !json.Valid(raw) || r.Method != "POST" || !strings.Contains(body, "spoken") || !strings.Contains(body, "2000") {
					t.Error("missing transcript/cuts")
				}
				if mode != "gemini_native" && r.Header.Get("Authorization") != "Bearer private-test" {
					t.Error("missing bearer")
				}
				switch mode {
				case "local_mlx":
					if r.URL.Path != "/v1/analyze/mlx" || !strings.Contains(body, `"analysis_480p_b64":"`+m.Analysis+`"`) || strings.Contains(body, "keyframes_b64") || !strings.Contains(body, `"model":"test"`) {
						t.Error("mlx request")
					}
					fmt.Fprintf(w, `{"breakdown":%s,"metrics":{"private":"ignore"}}`, text)
				case "gemini_native":
					if r.URL.Path != "/v1beta/models/test:generateContent" || r.Header.Get("x-goog-api-key") != "private-test" || r.Header.Get("Authorization") != "" || !strings.Contains(body, `"inline_data"`) || !strings.Contains(body, `"mime_type":"video/mp4"`) || !strings.Contains(body, `"responseMimeType":"application/json"`) || !strings.Contains(body, m.Analysis) {
						t.Error("gemini request")
					}
					fmt.Fprintf(w, `{"candidates":[{"content":{"parts":[{"text":%q}]}}]}`, string(text))
				default:
					if r.URL.Path != "/chat/completions" || !strings.Contains(body, `"response_format":{"type":"json_object"}`) || strings.Contains(body, m.Analysis) {
						t.Error("chat request")
					}
					n := strings.Count(body, "data:image/jpeg;base64,")
					if mode == "contact_sheet" && (n != 1 || !strings.Contains(body, m.ContactSheet)) || mode == "native_video_frames" && (n != 3 || !strings.Contains(body, "Yg==")) {
						t.Error("image sampling")
					}
					fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, "<think>secret</think>\n```json\n"+string(text)+"\n```")
				}
			}))
			defer srv.Close()
			p := config.VideoBreakdownProviderConfig{BaseURL: srv.URL, TimeoutSeconds: 2, APIKey: "private-test", Driver: mode, Model: "test", AdapterTier: mode}
			if mode == "gemini_native" {
				p.AuthMode = "x-goog-api-key"
			} else if mode != "local_mlx" {
				p.Driver = "openai_compat"
			}
			got, fail := (&VideoBreakdownService{}).analyze(t.Context(), p, &m)
			require.Nil(t, fail)
			require.Equal(t, result, *got)
		})
	}
}

func TestVideoBreakdownFailoverAndQuota(t *testing.T) {
	for _, remote := range []bool{false, true} {
		t.Run(fmt.Sprintf("redis=%v", remote), func(t *testing.T) {
			m, result := breakdownFixture()
			raw, _ := json.Marshal(result)
			var uploads, gemini atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/preprocess":
					uploads.Add(1)
					if r.Header.Get("Authorization") != "Bearer private-worker" || r.FormValue("detector") != "histogram" {
						t.Error("worker auth/detector")
					}
					f, h, e := r.FormFile("file")
					if e != nil || h.Filename != "video.mp4" {
						t.Error("upload")
						return
					}
					defer f.Close()
					json.NewEncoder(w).Encode(m)
				case "/v1/analyze/mlx":
					if r.Header.Get("Authorization") != "Bearer private-worker" {
						t.Error("MLX auth")
					}
					http.Error(w, `{"error":{"code":"worker_busy_comfy","message":"http://10.0.0.1 private-worker"}}`, 429)
				case "/v1beta/models/test-gemini:generateContent":
					data, _ := io.ReadAll(r.Body)
					if r.Header.Get("Authorization") != "Bearer private-cloud" || !strings.Contains(string(data), "spoken") {
						t.Error("missing ASR/auth")
					}
					if gemini.Add(1) == 1 {
						http.Error(w, "private-cloud", 500)
						return
					}
					fmt.Fprintf(w, `{"candidates":[{"content":{"parts":[{"text":%q}]}}]}`, string(raw))
				default:
					if !strings.HasSuffix(r.URL.Path, "transcribe") || r.FormValue("engine") != "sensevoice" {
						t.Errorf("unexpected %s", r.URL.Path)
					}
					fmt.Fprint(w, `{"model":"sensevoice","text":"spoken"}`)
				}
			}))
			defer srv.Close()
			var client *redis.Client
			var mr *miniredis.Miniredis
			if remote {
				mr = miniredis.RunT(t)
				client = redis.NewClient(&redis.Options{Addr: mr.Addr()})
				defer client.Close()
			}
			cfg := breakdownTestConfig(srv.URL)
			s := NewVideoBreakdownService(cfg, client, NewMediaToolsService(cfg, nil), nil, nil, nil, nil)
			ctx := t.Context()
			quote := func(sec float64) map[string]any {
				q, e := s.Quote(ctx, 7, VideoBreakdownQuoteRequest{DurationSeconds: sec})
				require.NoError(t, e)
				return q
			}
			require.Equal(t, "cloud", quote(65)["resolved_provider_id"])
			require.Equal(t, "edge", quote(30)["resolved_provider_id"])
			require.Equal(t, 1.0, quote(30)["estimated_credits_max"])
			require.Equal(t, int32(0), uploads.Load())
			in := VideoBreakdownInput{File: []byte(breakdownMovie), IdempotencyKey: "first"}
			j, e := s.SubmitJob(ctx, 7, in)
			require.NoError(t, e)
			same, e := s.SubmitJob(ctx, 7, in)
			require.NoError(t, e)
			require.Equal(t, j.JobID, same.JobID)
			in.Model = "cloud"
			_, e = s.SubmitJob(ctx, 7, in)
			require.ErrorIs(t, e, errBreakdownConflict)
			in.Model = "auto"
			failed := waitBreakdown(t, s, j.JobID)
			require.Equal(t, "failed", failed.Status)
			require.Equal(t, 1, quote(30)["daily_remaining"])
			in.IdempotencyKey = "second"
			j, e = s.SubmitJob(ctx, 7, in)
			require.NoError(t, e)
			done := waitBreakdown(t, s, j.JobID)
			require.Equal(t, "completed", done.Status)
			require.Equal(t, "cloud", done.ResolvedProviderID)
			require.Equal(t, []VideoBreakdownTrace{{"edge", "busy"}}, done.FailoverTrace)
			require.NotEmpty(t, done.ShotMarkdowns["shot_01.md"])
			require.Equal(t, 0, quote(30)["daily_remaining"])
			require.Equal(t, int32(2), uploads.Load())
			_, e = s.GetJob(ctx, 8, j.JobID)
			require.ErrorIs(t, e, ErrBreakdownNotFound)
			items, e := s.ListJobs(ctx, 7)
			require.NoError(t, e)
			require.Len(t, items, 2)
			require.Empty(t, items[0].ContactSheetB64)
			require.Nil(t, items[0].Breakdown)
			public, _ := json.Marshal([]any{failed, done, s.Capabilities(ctx)})
			for _, bad := range []string{"private-", "10.0.0.1", srv.URL, "worker_busy_comfy"} {
				require.NotContains(t, string(public), bad)
			}
			if remote {
				mr.FastForward(11 * time.Minute)
				_, e = s.GetJob(ctx, 7, j.JobID)
				require.ErrorIs(t, e, ErrBreakdownNotFound)
			}
		})
	}
}

func TestVideoBreakdownRejectsInvalidResults(t *testing.T) {
	for _, tc := range []string{"schema", "timing", "credentials", "address", "empty", "forbidden", "timeout"} {
		t.Run(tc, func(t *testing.T) {
			m, result := breakdownFixture()
			switch tc {
			case "schema":
				result.SchemaVersion = "other"
			case "timing":
				result.Shots[0].EndMS++
			case "credentials":
				result.GlobalProfile["summary"] = "private-cloud"
			case "address":
				result.Shots[0].Narration = "192.168.1.123"
			case "empty":
				result.Shots[0].CloneBlueprint.VideoPrompt = ""
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc == "forbidden" {
					http.Error(w, "private-cloud", 403)
					return
				}
				if tc == "timeout" {
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"breakdown": result})
			}))
			defer srv.Close()
			s := NewVideoBreakdownService(breakdownTestConfig(srv.URL), nil, nil, nil, nil, nil, nil)
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			got, fail := s.analyze(ctx, s.providers[0], &m)
			require.Nil(t, got)
			require.NotNil(t, fail)
			require.Equal(t, tc == "timeout", fail.RetryableFailover)
		})
	}
}

func TestVideoBreakdownQueueAndDuplicate(t *testing.T) {
	release := make(chan struct{})
	var uploads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { uploads.Add(1); <-release; http.Error(w, "busy", 503) }))
	defer srv.Close()
	cfg := breakdownTestConfig(srv.URL)
	cfg.VideoBreakdown.MaxQueue = 0
	s := NewVideoBreakdownService(cfg, nil, nil, nil, nil, nil, nil)
	ctx := t.Context()
	in := VideoBreakdownInput{File: []byte(breakdownMovie), IdempotencyKey: "repeat"}
	job, e := s.SubmitJob(ctx, 7, in)
	if e != nil {
		close(release)
		t.Fatal(e)
	}
	same, replayErr := s.SubmitJob(ctx, 7, in)
	_, queueErr := s.SubmitJob(ctx, 8, in)
	close(release)
	require.NoError(t, replayErr)
	require.Equal(t, job.JobID, same.JobID)
	require.ErrorIs(t, queueErr, errBreakdownBusy)
	require.Equal(t, "failed", waitBreakdown(t, s, job.JobID).Status)
	require.Equal(t, int32(1), uploads.Load())
	used, e := s.store.used(ctx, 8)
	require.NoError(t, e)
	require.Zero(t, used)
}

func TestVideoBreakdownRedirectAndMinuteLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/preprocess" {
			t.Error("followed redirect")
		}
		http.Redirect(w, r, "/private", 307)
	}))
	defer srv.Close()
	c := breakdownTestConfig(srv.URL)
	c.VideoBreakdown.PerMinuteLimit = 1
	s := NewVideoBreakdownService(c, nil, nil, nil, nil, nil, nil)
	ctx := t.Context()
	for _, bad := range [][]byte{[]byte("random"), []byte("0000ftypavif"), make([]byte, 129)} {
		_, e := s.SubmitJob(ctx, 7, VideoBreakdownInput{File: bad})
		require.Error(t, e)
	}
	in := VideoBreakdownInput{File: []byte(breakdownMovie)}
	j, e := s.SubmitJob(ctx, 7, in)
	require.NoError(t, e)
	require.Equal(t, "failed", waitBreakdown(t, s, j.JobID).Status)
	used, e := s.store.used(ctx, 7)
	require.NoError(t, e)
	require.Zero(t, used)
	_, e = s.SubmitJob(ctx, 7, in)
	require.ErrorIs(t, e, errBreakdownQuota)
}

type breakdownCanvasStore struct {
	CreativeCanvasStore
	board  CreativeCanvas
	writes int
}

func (b *breakdownCanvasStore) Create(_ context.Context, u int64, q CanvasCreate) (CreativeCanvas, error) {
	if _, e := q.ValidatedLineage(); e != nil {
		return CreativeCanvas{}, e
	}
	if u != 7 || q.GraphVersion != 4 {
		return CreativeCanvas{}, ErrCanvasInvalid
	}
	b.writes++
	b.board = CreativeCanvas{CanvasSummary: CanvasSummary{ID: uuid.NewString(), Revision: 1, Title: q.Title}, Document: *q.Document}
	return b.board, nil
}
func (b *breakdownCanvasStore) Get(_ context.Context, u int64, id string) (CreativeCanvas, error) {
	if id != b.board.ID || u != 7 {
		return CreativeCanvas{}, ErrCanvasNotFound
	}
	return b.board, nil
}
func (b *breakdownCanvasStore) Save(_ context.Context, u int64, id string, q CanvasUpdate) error {
	if u != 7 || q.Revision != b.board.Revision || q.GraphVersion != 4 || id != b.board.ID {
		return ErrCanvasConflict
	}
	b.writes++
	b.board.Document = q.Document
	b.board.Revision++
	return nil
}
func TestVideoBreakdownPlannerAndCanvas(t *testing.T) {
	m, result := breakdownFixture()
	for i := 2; i <= 9; i++ {
		shot := result.Shots[0]
		shot.ShotID = i
		shot.CloneBlueprint.VideoRefRecommended = false
		result.Shots = append(result.Shots, shot)
	}
	result.Shots[2].SourceType = "talking_head"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]VideoStudioModel{{ID: "still", SupportsFrames: true}, {ID: "mix", ReferenceKinds: []string{"image", "video"}}})
	}))
	defer srv.Close()
	b := &breakdownCanvasStore{}
	s := NewVideoBreakdownService(breakdownTestConfig(srv.URL), nil, nil, b, nil, nil, nil)
	s.directory = func(ctx context.Context, u int64, _ *User) ([]VideoStudioModel, error) {
		require.Equal(t, int64(7), u)
		resp, e := srv.Client().Get(srv.URL)
		if e != nil {
			return nil, e
		}
		defer resp.Body.Close()
		var models []VideoStudioModel
		e = json.NewDecoder(resp.Body).Decode(&models)
		return models, e
	}
	id := uuid.NewString()
	s.store.jobs[id] = VideoBreakdownJob{JobID: id, UserID: 7, Status: "completed", Breakdown: &result, SourceMeta: m.SourceMeta}
	ctx := t.Context()
	plan, e := s.BuildClonePlan(ctx, 7, id, VideoBreakdownCloneRequest{Style: "organic", TargetProduct: "茶", PreferredVideoModel: "still"})
	require.NoError(t, e)
	require.Equal(t, "mix", plan.Shots[0].RecommendedModel)
	require.Equal(t, "still", plan.Shots[1].RecommendedModel)
	require.Equal(t, "digital_human", plan.Shots[2].RecommendedLane)
	require.Contains(t, plan.Shots[0].RewrittenNarration, "茶")
	require.Len(t, plan.StoryboardBlueprint.Shots, 9)
	created, e := s.ToCanvas(ctx, 7, id, VideoBreakdownCanvasRequest{ClonePlan: plan})
	require.NoError(t, e)
	require.True(t, created.Created)
	require.Equal(t, 9, created.ShotCount)
	require.Len(t, b.board.Document.Nodes, 11)
	node := b.board.Document.Nodes[1]
	require.Equal(t, "video-draft", node.Kind)
	require.Contains(t, node.Prompt, "16:9")
	require.Contains(t, node.Prompt, "2000 ms")
	require.Contains(t, node.Prompt, "茶")
	require.Equal(t, 1, b.writes)
	appended, e := s.ToCanvas(ctx, 7, id, VideoBreakdownCanvasRequest{BoardID: created.BoardID, Shots: result.Shots[:1]})
	require.NoError(t, e)
	require.False(t, appended.Created)
	require.Len(t, b.board.Document.Nodes, 13)
	plan.Shots[8].RewrittenNarration = strings.Repeat("x", 601)
	_, e = s.ToCanvas(ctx, 7, id, VideoBreakdownCanvasRequest{ClonePlan: plan})
	require.ErrorIs(t, e, ErrCanvasInvalid)
	require.Equal(t, 2, b.writes)
}

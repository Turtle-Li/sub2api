package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

const economyModel = "gpt-image-2.5-flare"

func economyRequest() BatchImageSubmitRequest {
	r := BatchImageSubmitRequest{Items: []BatchImageSubmitItem{{CustomID: "one", Prompt: "lamp"}}}
	r.Model, r.Provider, r.Lane = economyModel, "", " Economy "
	return r
}

func TestBatchImageEconomyLane(t *testing.T) {
	s := &BatchImagePublicService{}
	q := economyRequest()
	n, err := s.validateSubmitRequest(q)
	require.NoError(t, err)
	require.Equal(t, "openai_batch", n.Provider)
	require.Equal(t, "economy", n.Lane)
	q.Lane = "realtime"
	rt, err := s.validateSubmitRequest(q)
	require.NoError(t, err)
	require.NotEqual(t, hashBatchImageIdempotencyRequest(n, false), hashBatchImageIdempotencyRequest(rt, false))
	require.NotContains(t, batchImageProviderSelectionOrder("", q.Model), n.Provider)
	q.Provider = n.Provider
	_, err = s.validateSubmitRequest(q)
	require.ErrorIs(t, err, ErrBatchImageUnsupportedProvider)
	q.Lane = ""
	_, err = s.validateSubmitRequest(q)
	require.NoError(t, err)
	q.Lane = "slow"
	_, err = s.validateSubmitRequest(q)
	require.ErrorIs(t, err, ErrBatchImageInvalidItems)
	q = economyRequest()
	q.Provider = BatchImageProviderOpenAI
	_, err = s.validateSubmitRequest(q)
	require.ErrorIs(t, err, ErrBatchImageUnsupportedProvider)
	q = economyRequest()
	q.Model = "gemini-2.5-flash-image"
	_, err = s.validateSubmitRequest(q)
	require.ErrorIs(t, err, ErrBatchImageUnsupportedProvider)
	q = economyRequest()
	q.Items[0].ReferenceImages = []BatchImageReferenceInput{{ID: "image"}}
	_, err = s.validateSubmitRequest(q)
	require.ErrorIs(t, err, ErrBatchImageProviderInvalidInput)
	q = economyRequest()
	q.Items = make([]BatchImageSubmitItem, 500)
	for i := range q.Items {
		q.Items[i].Prompt = "lamp"
	}
	_, err = s.validateSubmitRequest(q)
	require.NoError(t, err)
	q.Items[0].OutputCount = 2
	_, err = s.validateSubmitRequest(q)
	require.ErrorIs(t, err, ErrBatchImageTooManyOutputImages)
	q.Items = append(q.Items, BatchImageSubmitItem{Prompt: "extra"})
	_, err = s.validateSubmitRequest(q)
	require.ErrorIs(t, err, ErrBatchImageInvalidItems)
	q.Items[0].OutputCount = 1
	s.Config = &config.Config{BatchImage: config.BatchImageConfig{OpenAIBatchMaxItemsPerJob1K: 501}}
	_, err = s.validateSubmitRequest(q)
	require.NoError(t, err)
	q.ImageSize = "2K"
	_, err = s.validateSubmitRequest(q)
	require.ErrorIs(t, err, ErrBatchImageInvalidItems)
}

func economyAccount(id int64) *Account {
	return &Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"api_key": "unit-key-9876"}, Extra: map[string]any{"openai_batch_api_enabled": true}}
}

func economyProvider(t *testing.T, handler http.HandlerFunc) *OpenAIBatchImageProvider {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	cfg := &config.Config{BatchImage: config.BatchImageConfig{OpenAIBatchEnabled: true}}
	return NewOpenAIBatchImageProvider(cfg, NewOpenAIBatchHTTPClient(server.URL, server.Client()))
}

func TestBatchImageEconomyAccount(t *testing.T) {
	for _, mutate := range []func(*Account){
		func(a *Account) { a.Platform = PlatformGemini }, func(a *Account) { a.Type = AccountTypeOAuth }, func(a *Account) { a.Type = AccountTypeSetupToken },
		func(a *Account) { a.Extra[PaidFallbackExtraKey] = true }, func(a *Account) { a.Extra = nil }, func(a *Account) { a.Credentials["api_key"] = " " },
		func(a *Account) { a.Extra["base_url"] = "https://chatgpt.com" }, func(a *Account) {
			a.Credentials["api_base_urls"] = map[string]any{"responses": "https://api.rainflow.ai"}
		},
	} {
		a := economyAccount(1)
		mutate(a)
		require.False(t, isOpenAIBatchAPIAccount(a))
	}
	for _, base := range []string{"http://api.openai.com", "https://rainflow.io", "https://a.openai.azure.com", "https://chatgpt.com", "https://api.openai.com.evil", "https://api.openai.com:80", "https://api.openai.com/v1/chat", "https://me@api.openai.com", "https://api.openai.com?", "https://api.openai.com#", "https://api.openai.com/%76%31"} {
		a := economyAccount(1)
		a.Credentials["base_url"] = base
		require.False(t, isOpenAIBatchAPIAccount(a), base)
	}
	for _, base := range []string{"", "https://api.openai.com/", "https://API.OPENAI.COM:443/v1", "https://api.openai.com/v1/"} {
		a := economyAccount(1)
		a.Credentials["base_url"] = base
		a.Extra["openai_batch_api_enabled"] = "true"
		require.True(t, isOpenAIBatchAPIAccount(a), base)
	}
	a := economyAccount(1)
	next := "gpt-image-2.6-flare"
	_, ok := openAIBatchAccountSupportsModel(a, next, nil)
	require.False(t, ok)
	_, ok = openAIBatchAccountSupportsModel(a, next, &config.Config{BatchImage: config.BatchImageConfig{OpenAIBatchModels: []string{next}}})
	require.True(t, ok)
	a.Credentials["model_mapping"] = map[string]any{economyModel: "gpt-image-2.5-sunburst"}
	a.Extra["openai_batch_models"] = []any{economyModel}
	_, ok = openAIBatchAccountSupportsModel(a, economyModel, nil)
	require.False(t, ok)
	a.Extra["openai_batch_models"] = []string{"gpt-image-2.5-sunburst"}
	mapped, ok := openAIBatchAccountSupportsModel(a, economyModel, nil)
	require.True(t, ok)
	require.Equal(t, "gpt-image-2.5-sunburst", mapped)
	for _, registry := range []*BatchImageProviderRegistry{NewBatchImageProviderRegistryFromConfig(nil), NewBatchImageProviderRegistryWithRuntime(nil, nil, nil)} {
		p, ok := registry.Get(BatchImageProviderOpenAIBatch)
		require.True(t, ok)
		require.False(t, batchImageProviderSubmissionAvailable(p))
	}
}

func TestBatchImageEconomyJSONL(t *testing.T) {
	q := BatchImageInput{Model: economyModel, Quality: "high", Background: "transparent", ResponseMimeType: "image/webp", Items: []BatchImageInputItem{{CustomID: "k", Prompt: "lamp"}}}
	for ratio, size := range map[string]string{"1:1": "1024x1024", "2:3": "672x1008", "3:2": "1008x672", "3:4": "768x1024", "4:3": "1024x768", "4:5": "768x960", "5:4": "960x768", "16:9": "1280x720", "9:16": "720x1280", "21:9": "1344x576"} {
		q.AspectRatio = ratio
		data, err := openAIBatchJSONL(q, economyModel)
		require.NoError(t, err)
		require.JSONEq(t, fmt.Sprintf(`{"custom_id":"k","method":"POST","url":"/v1/images/generations","body":{"model":"gpt-image-2.5-flare","prompt":"lamp","size":%q,"n":1,"quality":"high","background":"transparent","output_format":"webp"}}`, size), data.String())
	}
	for _, mutate := range []func(*BatchImageInput){
		func(q *BatchImageInput) { q.Complexity = "low" }, func(q *BatchImageInput) { q.FrameCount = new(int) }, func(q *BatchImageInput) { q.FrameDurationMS = new(int) }, func(q *BatchImageInput) { q.ResponseMimeType = "image/gif" }, func(q *BatchImageInput) { q.ResponseMimeType = "image/svg+xml" }, func(q *BatchImageInput) { q.Items = make([]BatchImageInputItem, 50001) }, func(q *BatchImageInput) { q.Items[0].ReferenceImages = []BatchImageReference{{ID: "bad"}} },
	} {
		bad := q
		mutate(&bad)
		_, err := openAIBatchJSONL(bad, economyModel)
		require.ErrorIs(t, err, ErrBatchImageProviderInvalidInput)
	}
}

func TestBatchImageEconomyStatusAndCache(t *testing.T) {
	a := economyAccount(7253)
	job := &BatchImageJob{Model: economyModel, ProviderJobName: batchImageStringPtr("batch_abc")}
	key := openAIBatchCapability{a.ID, job.Model}
	defer openAIBatchUnsupported.Delete(key)
	for _, tc := range []struct {
		status     string
		age, delay time.Duration
		state      BatchProviderInternalState
	}{
		{"validating", time.Minute, 30 * time.Second, BatchProviderStateRunning}, {"in_progress", 15 * time.Minute, 2 * time.Minute, BatchProviderStateRunning}, {"finalizing", 2 * time.Hour, 5 * time.Minute, BatchProviderStateRunning}, {"cancelling", time.Minute, 30 * time.Second, BatchProviderStateRunning}, {"completed", 0, 0, BatchProviderStateFailed}, {"expired", 0, 0, BatchProviderStateExpired}, {"cancelled", 0, 0, BatchProviderStateCancelled}, {"failed", 0, 0, BatchProviderStateFailed},
	} {
		p := economyProvider(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"status":%q,"errors":{"data":[{"code":"unsupported_model","message":"model does not support batch private"}]}}`, tc.status)
		})
		off := false
		p.cfg.BatchImage.OpenAIBatchSubmitEnabled = &off
		require.False(t, p.SubmissionAvailable())
		job.CreatedAt = time.Now().Add(-tc.age)
		s, err := p.Get(t.Context(), job, a)
		require.NoError(t, err)
		require.Equal(t, tc.state, s.InternalState)
		require.Equal(t, tc.delay, s.SuggestedRequeueAfter)
		require.NotContains(t, s.ErrorMessage, "private")
	}
	_, ok := openAIBatchAccountSupportsModel(a, economyModel, nil)
	require.False(t, ok)
	openAIBatchUnsupported.Store(key, time.Now().Add(-time.Minute))
	_, ok = openAIBatchAccountSupportsModel(a, economyModel, nil)
	require.True(t, ok)
}

func TestBatchImageEconomyCleanup(t *testing.T) {
	for _, ref := range []string{"file-out", "error:file-error", "file-out|file-error"} {
		a, b, ok := parseOpenAIBatchOutputRef(ref)
		require.True(t, ok)
		require.Equal(t, ref, encodeOpenAIBatchOutputRef(a, b))
	}
	for _, ref := range []string{"", "|bad", "error:", "file-x|", "file-x|file-y|file-z", "file/../foo", "bad?x", "file-x\n"} {
		_, _, ok := parseOpenAIBatchOutputRef(ref)
		require.False(t, ok, ref)
	}
	deleted := make(chan string, 8)
	p := economyProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			if r.URL.Query().Get("purpose") != "batch" {
				t.Error("purpose")
			}
			fmt.Fprint(w, `{"data":[{"id":"old","filename":"sub2api-prod-imgbatch_1-input.jsonl","created_at":1},{"id":"live","filename":"sub2api-prod-imgbatch_2-input.jsonl","created_at":1},{"id":"other","filename":"sub2api-prod-blue-imgbatch_1-input.jsonl","created_at":1},{"id":"other","filename":"sub2api-test-imgbatch_1-input.jsonl","created_at":1},{"id":"fresh","filename":"sub2api-prod-imgbatch_4-input.jsonl","created_at":9999999999}]}`)
		case "DELETE":
			deleted <- r.URL.Path
			w.WriteHeader(404)
		case "POST":
			if r.URL.Path != "/v1/batches/batch_1/cancel" {
				t.Error(r.URL.Path)
			}
			fmt.Fprint(w, `{"status":"cancelling"}`)
		}
	})
	a := economyAccount(5)
	j := &BatchImageJob{ProviderJobName: batchImageStringPtr("batch_1"), ProviderInputRef: batchImageStringPtr("file-in"), ProviderOutputRef: batchImageStringPtr("file-out|file-err"), Status: BatchImageJobStatusSettling}
	require.NoError(t, p.Cancel(t.Context(), j, a))
	require.ErrorIs(t, p.Cleanup(t.Context(), j, a, CleanupTargetOutput), ErrBatchImageOutputDeleteNotReady)
	j.Status = BatchImageJobStatusCompleted
	require.NoError(t, p.Cleanup(t.Context(), j, a, CleanupTargetAll))
	n, err := p.CleanupOrphanFiles(t.Context(), a, map[string]struct{}{"live": {}}, time.Now())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Len(t, deleted, 4)
	for _, id := range []string{"file-in", "file-out", "file-err", "old"} {
		require.Equal(t, "/v1/files/"+id, <-deleted)
	}
}

func TestBatchImageEconomyStream(t *testing.T) {
	p := economyProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "file-out") {
			fmt.Fprint(w, `{"custom_id":"one","response":{"status_code":200,"body":{"output_format":"webp","data":[{"b64_json":"aW1n"}]}}}`)
			return
		}
		fmt.Fprintln(w, `{"custom_id":"one","error":{"code":"batch_expired"}}`)
		fmt.Fprintln(w, `{"custom_id":"two","response":{"status_code":400,"body":{"error":{"code":"moderation_blocked","message":"sensitive"}}}}`)
		fmt.Fprintln(w, `{"custom_id":"three","error":{"code":"batch_expired"}}`)
	})
	r, _, err := p.OpenResult(t.Context(), &BatchImageJob{ProviderOutputRef: batchImageStringPtr("file-out|file-err")}, economyAccount(8))
	require.NoError(t, err)
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(r)
	require.NoError(t, err)
	require.NotContains(t, string(data), "sensitive")
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	require.Len(t, lines, 3)
	for i, want := range []string{"image/webp", "SAFETY_BLOCKED", "BATCH_EXPIRED"} {
		require.True(t, json.Valid([]byte(lines[i])))
		require.Contains(t, lines[i], want)
	}
}

func TestBatchImageEconomyReviewRegression(t *testing.T) {
	// 1. Sniff JPEG/WebP MIME when output_format is omitted by upstream.
	for _, tc := range []struct {
		b64  string
		want string
	}{
		{"/9j/4AAQSkZJRg==", "image/jpeg"},
		{"UklGRh4AAABXRUJQ", "image/webp"},
		{"iVBORw0KGgo=", "image/png"},
	} {
		var l openAIBatchResultLine
		l.CustomID = "c1"
		l.Response.StatusCode = 200
		l.Response.Body.Data = []struct {
			B64 string `json:"b64_json"`
		}{{B64: tc.b64}}
		out, err := l.standardLine()
		require.NoError(t, err)
		require.Contains(t, string(out), tc.want)
	}

	// 2. Case-insensitive and comma-separated account openai_batch_models whitelist.
	cfg := &config.Config{BatchImage: config.BatchImageConfig{OpenAIBatchEnabled: true, OpenAIBatchModels: []string{" GPT-Image-2.5-Flare "}}}
	a := economyAccount(42)
	a.Extra["openai_batch_models"] = "gpt-image-2.5-sunburst, GPT-IMAGE-2.5-FLARE"
	model, ok := openAIBatchAccountSupportsModel(a, "gpt-image-2.5-flare", cfg)
	require.True(t, ok)
	require.Equal(t, "gpt-image-2.5-flare", model)

	// 3. Same-priority official keys balance by lowest inflight count.
	a1 := economyAccount(101)
	a2 := economyAccount(102)
	a1.Priority, a2.Priority = 10, 10
	repo := &inflightCountRepo{counts: map[int64]int{101: 3, 102: 1}}
	svc := &BatchImagePublicService{Repo: repo, Config: cfg}
	picked, found, err := svc.pickOpenAIBatchAccount(t.Context(), []Account{*a1, *a2})
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, int64(102), picked.ID)
}

type inflightCountRepo struct {
	BatchImageRepository
	counts map[int64]int
}

func (r *inflightCountRepo) CountInflightBatchImageJobsByAccountAndProvider(_ context.Context, accountID int64, _ string) (int, error) {
	return r.counts[accountID], nil
}

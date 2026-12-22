//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestBatchImageProviderRegistry_ReturnsGeminiAPI(t *testing.T) {
	registry := NewDefaultBatchImageProviderRegistry()
	provider, ok := registry.Get(BatchImageProviderGeminiAPI)
	require.True(t, ok)
	require.Equal(t, BatchImageProviderGeminiAPI, provider.Name())

	must, err := registry.MustGet(BatchImageProviderGeminiAPI)
	require.NoError(t, err)
	require.Same(t, provider, must)

	_, err = registry.MustGet("unknown_provider")
	require.ErrorIs(t, err, ErrBatchImageInvalidProvider)
}

func TestGeminiProvider_SupportsOnlyGeminiAPIKeyWithSecret(t *testing.T) {
	provider := NewGeminiAPIBatchImageProvider(&fakeGeminiBatchClient{})

	require.True(t, provider.SupportsAccount(geminiAPIKeyAccount("sk-gemini")))
	require.False(t, provider.SupportsAccount(&Account{Platform: PlatformGemini, Type: AccountTypeAPIKey, Credentials: map[string]any{}}))
	require.False(t, provider.SupportsAccount(&Account{Platform: PlatformGemini, Type: AccountTypeOAuth, Credentials: map[string]any{"api_key": "sk"}}))
	require.False(t, provider.SupportsAccount(&Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "sk"}}))
	require.False(t, provider.SupportsAccount(nil))
}

func TestGeminiProvider_MissingAPIKeyRejected(t *testing.T) {
	provider := NewGeminiAPIBatchImageProvider(&fakeGeminiBatchClient{})
	_, err := provider.Submit(context.Background(), nil, &Account{Platform: PlatformGemini, Type: AccountTypeAPIKey}, validGeminiBatchInput())
	require.ErrorIs(t, err, ErrBatchImageProviderMissingAPIKey)
}

func TestBuildGeminiBatchJSONL_WritesValidLinesAndPreservesCustomID(t *testing.T) {
	input := validGeminiBatchInput()
	input.Items = append(input.Items, BatchImageInputItem{CustomID: "cover_002", Prompt: "Second prompt"})

	jsonl, err := BuildGeminiBatchJSONL(input)
	require.NoError(t, err)

	lines := strings.Split(strings.TrimSpace(string(jsonl)), "\n")
	require.Len(t, lines, 2)
	requireJSONLLine(t, lines[0], "cover_001", "A clean product hero image")
	requireJSONLLine(t, lines[1], "cover_002", "Second prompt")
}

func TestBuildGeminiBatchJSONL_WritesExplicitOneKConfigOnlyForUpscaleSource(t *testing.T) {
	input := validGeminiBatchInput()
	input.Model = "gemini-2.5-flash-image"
	input.ImageSize = "1K"
	input.AspectRatio = "16:9"
	input.ExplicitImageConfig = true

	jsonl, err := BuildGeminiBatchJSONL(input)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(jsonl), &got))
	config := got["request"].(map[string]any)["generationConfig"].(map[string]any)
	require.Equal(t, map[string]any{"aspectRatio": "16:9", "imageSize": "1K"}, config["imageConfig"])

	input.ExplicitImageConfig = false
	jsonl, err = BuildGeminiBatchJSONL(input)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(bytes.TrimSpace(jsonl), "request.generationConfig.imageConfig").Exists())
}

func TestBuildGeminiBatchJSONL_PreservesNativeHighResolutionForFutureModels(t *testing.T) {
	input := validGeminiBatchInput()
	input.Model = "image-3"
	input.ImageSize = "2K"
	input.AspectRatio = "16:9"
	input.ExplicitImageConfig = true

	jsonl, err := BuildGeminiBatchJSONL(input)
	require.NoError(t, err)
	require.Equal(t, "2K", gjson.GetBytes(bytes.TrimSpace(jsonl), "request.generationConfig.imageConfig.imageSize").String())
}

func TestBuildGeminiBatchJSONL_RejectsDuplicateCustomIDs(t *testing.T) {
	input := validGeminiBatchInput()
	input.Items = append(input.Items, BatchImageInputItem{CustomID: "cover_001", Prompt: "Duplicate"})

	_, err := BuildGeminiBatchJSONL(input)
	require.ErrorIs(t, err, ErrBatchImageProviderInvalidInput)
}

func TestBuildGeminiBatchJSONL_RejectsEmptyPrompt(t *testing.T) {
	input := validGeminiBatchInput()
	input.Items[0].Prompt = " "

	_, err := BuildGeminiBatchJSONL(input)
	require.ErrorIs(t, err, ErrBatchImageProviderInvalidInput)
}

func TestBuildGeminiBatchJSONL_WritesReferenceImages(t *testing.T) {
	input := validGeminiBatchInput()
	input.Items[0].ReferenceImages = []BatchImageReference{
		{MimeType: "image/webp", Data: []byte("webp-bytes")},
		{MimeType: "image/jpeg", FileURI: "gs://bucket/refs/style.jpg"},
	}

	jsonl, err := BuildGeminiBatchJSONL(input)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(jsonl)), "\n")
	require.Len(t, lines, 1)

	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &got))
	request := got["request"].(map[string]any)
	contents := request["contents"].([]any)
	parts := contents[0].(map[string]any)["parts"].([]any)
	require.Len(t, parts, 3)
	require.Equal(t, "A clean product hero image", parts[0].(map[string]any)["text"])
	inlineData := parts[1].(map[string]any)["inlineData"].(map[string]any)
	require.Equal(t, "image/webp", inlineData["mimeType"])
	require.Equal(t, "d2VicC1ieXRlcw==", inlineData["data"])
	fileData := parts[2].(map[string]any)["fileData"].(map[string]any)
	require.Equal(t, "image/jpeg", fileData["mimeType"])
	require.Equal(t, "gs://bucket/refs/style.jpg", fileData["fileUri"])
}

func TestBuildGeminiBatchJSONL_IsolatesEachItemsPromptAndReferences(t *testing.T) {
	input := validGeminiBatchInput()
	input.Items = []BatchImageInputItem{
		{
			CustomID: "product_a",
			Prompt:   "Place product A on a white pedestal",
			ReferenceImages: []BatchImageReference{
				{MimeType: "image/png", Data: []byte("product-a-reference")},
			},
		},
		{
			CustomID: "product_b",
			Prompt:   "Place product B beside a window",
			ReferenceImages: []BatchImageReference{
				{MimeType: "image/jpeg", Data: []byte("product-b-reference")},
			},
		},
	}

	jsonl, err := BuildGeminiBatchJSONL(input)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(jsonl)), "\n")
	require.Len(t, lines, 2)

	require.Equal(t, "product_a", gjson.Get(lines[0], "key").String())
	require.Equal(t, "Place product A on a white pedestal", gjson.Get(lines[0], "request.contents.0.parts.0.text").String())
	require.Equal(t, base64.StdEncoding.EncodeToString([]byte("product-a-reference")), gjson.Get(lines[0], "request.contents.0.parts.1.inlineData.data").String())
	require.NotContains(t, lines[0], "Place product B beside a window")
	require.NotContains(t, lines[0], base64.StdEncoding.EncodeToString([]byte("product-b-reference")))

	require.Equal(t, "product_b", gjson.Get(lines[1], "key").String())
	require.Equal(t, "Place product B beside a window", gjson.Get(lines[1], "request.contents.0.parts.0.text").String())
	require.Equal(t, base64.StdEncoding.EncodeToString([]byte("product-b-reference")), gjson.Get(lines[1], "request.contents.0.parts.1.inlineData.data").String())
	require.NotContains(t, lines[1], "Place product A on a white pedestal")
	require.NotContains(t, lines[1], base64.StdEncoding.EncodeToString([]byte("product-a-reference")))
}

func TestBuildGeminiBatchJSONL_LabelsTypedReferenceImagesInPlace(t *testing.T) {
	input := validGeminiBatchInput()
	input.Items[0].ReferenceImages = []BatchImageReference{
		{ID: "product", Type: "PRODUCT_TRUTH", MimeType: "image/png", Data: []byte("product")},
		{ID: "model", Type: "MODEL_REFERENCE", MimeType: "image/png", Data: []byte("model")},
		{ID: "scene", Type: "SCENE_REFERENCE", MimeType: "image/png", Data: []byte("scene")},
	}

	jsonl, err := BuildGeminiBatchJSONL(input)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(jsonl), &got))
	request := got["request"].(map[string]any)
	parts := request["contents"].([]any)[0].(map[string]any)["parts"].([]any)
	require.Len(t, parts, 7)
	require.Contains(t, parts[1].(map[string]any)["text"], "REFERENCE_IMAGE_ROLE=PRODUCT_TRUTH")
	require.Equal(t, "cHJvZHVjdA==", parts[2].(map[string]any)["inlineData"].(map[string]any)["data"])
	require.Contains(t, parts[3].(map[string]any)["text"], "REFERENCE_IMAGE_ROLE=MODEL_REFERENCE")
	require.Contains(t, parts[3].(map[string]any)["text"], "fully replace")
	require.Equal(t, "bW9kZWw=", parts[4].(map[string]any)["inlineData"].(map[string]any)["data"])
	require.Contains(t, parts[5].(map[string]any)["text"], "REFERENCE_IMAGE_ROLE=SCENE_REFERENCE")
	require.Contains(t, parts[5].(map[string]any)["text"], "Ignore people")
	require.Equal(t, "c2NlbmU=", parts[6].(map[string]any)["inlineData"].(map[string]any)["data"])
}

func TestGeminiProvider_SubmitUploadsJSONLThenCreatesBatch(t *testing.T) {
	client := &fakeGeminiBatchClient{
		uploaded: &GeminiUploadedFile{Name: "files/input-jsonl"},
		created:  &GeminiBatchJob{Name: "batches/job-123", State: "JOB_STATE_PENDING"},
	}
	provider := NewGeminiAPIBatchImageProvider(client)

	got, err := provider.Submit(context.Background(), &BatchImageJob{BatchID: "imgbatch_123", Model: "gemini-3.1-flash-image"}, geminiAPIKeyAccount("sk-secret"), validGeminiBatchInput())
	require.NoError(t, err)
	require.Equal(t, []string{"upload", "create"}, client.calls)
	require.Equal(t, "files/input-jsonl", got.ProviderInputRef)
	require.Equal(t, "batches/job-123", got.ProviderJobName)
	require.Empty(t, got.ProviderOutputRef)
	require.NotContains(t, got.ProviderInputRef, "A clean product hero image")
	require.NotContains(t, string(client.uploadedJSONL), "sk-secret")
}

func TestGeminiProvider_GetMapsStates(t *testing.T) {
	tests := []struct {
		name      string
		job       *GeminiBatchJob
		wantState BatchProviderInternalState
		wantDone  bool
		wantRef   string
		wantCode  string
	}{
		{name: "running", job: &GeminiBatchJob{Name: "batches/1", State: "JOB_STATE_RUNNING"}, wantState: BatchProviderStateRunning},
		{name: "succeeded_dest_fileName", job: &GeminiBatchJob{Name: "batches/1", State: "JOB_STATE_SUCCEEDED", Dest: &GeminiBatchDest{FileName: "files/out"}}, wantState: BatchProviderStateSucceeded, wantDone: true, wantRef: "files/out"},
		{name: "failed", job: &GeminiBatchJob{Name: "batches/1", State: "JOB_STATE_FAILED", Error: &GeminiBatchError{Code: "BAD_PROMPT", Message: "bad prompt"}}, wantState: BatchProviderStateFailed, wantDone: true, wantCode: "BAD_PROMPT"},
		{name: "cancelled", job: &GeminiBatchJob{Name: "batches/1", State: "JOB_STATE_CANCELLED"}, wantState: BatchProviderStateCancelled, wantDone: true, wantCode: "GEMINI_BATCH_CANCELLED"},
		{name: "expired", job: &GeminiBatchJob{Name: "batches/1", State: "JOB_STATE_EXPIRED"}, wantState: BatchProviderStateExpired, wantDone: true, wantCode: "GEMINI_BATCH_EXPIRED"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider := NewGeminiAPIBatchImageProvider(&fakeGeminiBatchClient{got: tt.job})
			got, err := provider.Get(context.Background(), jobWithProviderName("batches/1"), geminiAPIKeyAccount("sk-secret"))
			require.NoError(t, err)
			require.Equal(t, tt.wantState, got.InternalState)
			require.Equal(t, tt.wantDone, got.Done)
			require.Equal(t, tt.wantRef, got.ProviderOutputRef)
			require.Equal(t, tt.wantCode, got.ErrorCode)
			require.NotContains(t, got.ErrorMessage, "sk-secret")
		})
	}
}

func TestGeminiProvider_SubmitAlreadyDone(t *testing.T) {
	var op GeminiBatchJob
	require.NoError(t, json.Unmarshal([]byte(`{"name":"batches/job","done":true,"response":{"responsesFile":"files/ready"}}`), &op))
	provider := NewGeminiAPIBatchImageProvider(&fakeGeminiBatchClient{created: &op})
	got, err := provider.Submit(t.Context(), nil, geminiAPIKeyAccount("fixture"), validGeminiBatchInput())
	require.NoError(t, err)
	require.Equal(t, "files/ready", got.ProviderOutputRef)
	require.Equal(t, "DONE", got.RawState)
}

func TestGeminiProvider_OfficialAccountsOnly(t *testing.T) {
	client := &fakeGeminiBatchClient{}
	p := NewGeminiAPIBatchImageProvider(client)
	for _, base := range []string{"", "https://generativelanguage.googleapis.com", "https://generativelanguage.googleapis.com/"} {
		a := geminiAPIKeyAccount("fixture")
		a.Credentials["base_url"] = base
		require.True(t, p.SupportsAccount(a))
	}
	for _, base := range []string{"https://relay.example", "https://generativelanguage.googleapis.com.example", "https://generativelanguage.googleapis.com@relay.example", "http://generativelanguage.googleapis.com", "not a URL"} {
		a := geminiAPIKeyAccount("fixture")
		a.Credentials["base_url"] = base
		require.False(t, p.SupportsAccount(a))
	}
	a := geminiAPIKeyAccount("fixture")
	a.Extra = map[string]any{"base_url": "https://relay.example"}
	require.False(t, p.SupportsAccount(a))
	job := jobWithProviderName("batches/job")
	_, err := p.Submit(t.Context(), job, a, validGeminiBatchInput())
	require.ErrorIs(t, err, ErrBatchImageProviderUnsupportedAccount)
	_, err = p.Get(t.Context(), job, a)
	require.ErrorIs(t, err, ErrBatchImageProviderUnsupportedAccount)
	require.ErrorIs(t, p.Cancel(t.Context(), job, a), ErrBatchImageProviderUnsupportedAccount)
	_, _, err = p.OpenResult(t.Context(), job, a)
	require.ErrorIs(t, err, ErrBatchImageProviderUnsupportedAccount)
	require.ErrorIs(t, p.Cleanup(t.Context(), job, a, CleanupTargetAll), ErrBatchImageProviderUnsupportedAccount)
	require.Empty(t, client.calls)
}

func TestGeminiProvider_GetExtractsResponsesFileReference(t *testing.T) {
	provider := NewGeminiAPIBatchImageProvider(&fakeGeminiBatchClient{
		got: &GeminiBatchJob{
			Name:     "batches/1",
			State:    "JOB_STATE_SUCCEEDED",
			Response: &GeminiBatchResponse{ResponsesFile: "files/responses-jsonl"},
		},
	})

	got, err := provider.Get(context.Background(), jobWithProviderName("batches/1"), geminiAPIKeyAccount("sk-secret"))
	require.NoError(t, err)
	require.Equal(t, BatchProviderStateSucceeded, got.InternalState)
	require.Equal(t, "files/responses-jsonl", got.ProviderOutputRef)
}

func TestGeminiProvider_DeveloperOperations(t *testing.T) {
	for _, tc := range []struct {
		name, body, raw string
		state           BatchProviderInternalState
		ref, code       string
	}{
		{"pending", `{"metadata":{"state":"BATCH_STATE_PENDING"}}`, "BATCH_STATE_PENDING", BatchProviderStateQueued, "", ""},
		{"queued", `{"state":"BATCH_STATE_QUEUED"}`, "BATCH_STATE_QUEUED", BatchProviderStateQueued, "", ""},
		{"running", `{"done":false,"metadata":{"state":"BATCH_STATE_RUNNING"}}`, "BATCH_STATE_RUNNING", BatchProviderStateRunning, "", ""},
		{"succeeded", `{"done":true,"metadata":{"state":"BATCH_STATE_SUCCEEDED","output":{"responsesFile":"files/out"}}}`, "BATCH_STATE_SUCCEEDED", BatchProviderStateSucceeded, "files/out", ""},
		{"response", `{"metadata":{"state":"JOB_STATE_SUCCEEDED"},"response":{"responsesFile":"files/out"}}`, "JOB_STATE_SUCCEEDED", BatchProviderStateSucceeded, "files/out", ""},
		{"failed", `{"done":true,"metadata":{"state":"BATCH_STATE_FAILED"},"error":{"code":13,"message":"internal"}}`, "BATCH_STATE_FAILED", BatchProviderStateFailed, "", "13"},
		{"metadata error", `{"metadata":{"state":"BATCH_STATE_FAILED","error":{"code":"BAD_REQUEST"}}}`, "BATCH_STATE_FAILED", BatchProviderStateFailed, "", "BAD_REQUEST"},
		{"cancelled", `{"done":true,"metadata":{"state":"BATCH_STATE_CANCELLED"}}`, "BATCH_STATE_CANCELLED", BatchProviderStateCancelled, "", "GEMINI_BATCH_CANCELLED"},
		{"expired", `{"metadata":{"state":"BATCH_STATE_EXPIRED"}}`, "BATCH_STATE_EXPIRED", BatchProviderStateExpired, "", "GEMINI_BATCH_EXPIRED"},
		{"done error wins", `{"done":true,"metadata":{"error":{"code":3}},"response":{"responsesFile":"files/out"}}`, "DONE", BatchProviderStateFailed, "", "3"},
		{"done response", `{"done":true,"response":{"responses_file":"files/out"}}`, "DONE", BatchProviderStateSucceeded, "files/out", ""},
		{"done metadata", `{"done":true,"metadata":{"output":{"responses_file":"files/out"}}}`, "DONE", BatchProviderStateSucceeded, "files/out", ""},
		{"done empty", `{"done":true}`, "DONE", BatchProviderStateFailed, "", "GEMINI_RESULT_FILE_MISSING"},
		{"empty error", `{"done":true,"error":{},"response":{"responsesFile":"files/out"}}`, "DONE", BatchProviderStateSucceeded, "files/out", ""},
		{"ok error", `{"done":true,"error":{"code":0,"status":"OK"},"metadata":{"error":{"code":" 0 ","status":" ok "},"output":{"responsesFile":"files/out"}}}`, "DONE", BatchProviderStateSucceeded, "files/out", ""},
		{"empty top real metadata error", `{"done":true,"error":{},"metadata":{"error":{"status":"INVALID_ARGUMENT"}}}`, "DONE", BatchProviderStateFailed, "", "INVALID_ARGUMENT"},
		{"message alone", `{"done":true,"error":{"message":"invalid"}}`, "DONE", BatchProviderStateFailed, "", "GEMINI_BATCH_FAILED"},
		{"done stale state", `{"done":true,"metadata":{"state":"BATCH_STATE_RUNNING"},"response":{"responsesFile":"files/out"}}`, "BATCH_STATE_RUNNING", BatchProviderStateSucceeded, "files/out", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var job GeminiBatchJob
			require.NoError(t, json.Unmarshal([]byte(tc.body), &job))
			provider := NewGeminiAPIBatchImageProvider(&fakeGeminiBatchClient{got: &job})
			got, err := provider.Get(t.Context(), jobWithProviderName("batches/job"), geminiAPIKeyAccount("fixture"))
			require.NoError(t, err)
			require.Equal(t, tc.raw, got.RawState)
			require.Equal(t, tc.state, got.InternalState)
			require.Equal(t, tc.state != BatchProviderStateRunning && tc.state != BatchProviderStateQueued, got.Done)
			require.Equal(t, tc.ref, got.ProviderOutputRef)
			require.Equal(t, tc.code, got.ErrorCode)
		})
	}
}

func TestGeminiProvider_InlineOperationTerminates(t *testing.T) {
	for _, body := range []string{
		`{"done":true,"response":{"inlinedResponses":{"inlinedResponses":[{"response":{}}]}}}`,
		`{"done":true,"metadata":{"output":{"inlined_responses":[{"response":{}}]}}}`,
		`{"metadata":{"state":"BATCH_STATE_SUCCEEDED","output":{"inlinedResponses":{"inlinedResponses":[]}}}}`,
	} {
		var op GeminiBatchJob
		require.NoError(t, json.Unmarshal([]byte(body), &op))
		provider := NewGeminiAPIBatchImageProvider(&fakeGeminiBatchClient{got: &op})
		account := geminiAPIKeyAccount("fixture")
		job := jobWithProviderName("batches/job")
		_, err := provider.Get(t.Context(), job, account)
		require.ErrorIs(t, err, ErrBatchImageProviderInlineResultUnsupported)
		repo := newFakeBatchImageRepository()
		id := int64(1)
		job.BatchID, job.Status, job.Provider, job.AccountID = "imgbatch_inline", BatchImageJobStatusRunning, provider.Name(), &id
		repo.jobs[job.BatchID] = job
		processor := newTestBatchImageProcessor(repo, provider)
		processor.AccountResolver = &fakeBatchImageAccountResolver{account: account}
		result, err := processor.Process(t.Context(), job.BatchID)
		require.NoError(t, err)
		require.True(t, result.Terminal)
		require.Equal(t, BatchImageJobStatusFailed, job.Status)
		require.Equal(t, ErrBatchImageProviderInlineResultUnsupported.Reason, batchImageDerefString(job.LastErrorCode))
	}
}

func TestGeminiProvider_OperationDownloadAndIndex(t *testing.T) {
	var polls, deletes atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "fixture" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /upload/v1beta/files?uploadType=multipart":
			_, _ = io.WriteString(w, `{"file":{"name":"files/in"}}`)
		case "POST /v1beta/models/gemini-3.1-flash-image:batchGenerateContent":
			_, _ = io.WriteString(w, `{"name":"batches/job","metadata":{"state":"BATCH_STATE_PENDING"}}`)
		case "GET /v1beta/batches/job":
			if polls.Add(1) == 1 {
				_, _ = io.WriteString(w, `{"name":"batches/job","metadata":{"state":"BATCH_STATE_RUNNING"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"name":"batches/job","done":true,"metadata":{"state":"BATCH_STATE_SUCCEEDED"},"response":{"@type":"type.googleapis.com/google.ai.generativelanguage.v1beta.GenerateContentBatchOutput","responsesFile":"files/out"}}`)
		case "GET /v1beta/files/out":
			_, _ = io.WriteString(w, `{"name":"files/out"}`)
		case "GET /download/v1beta/files/out:download?alt=media":
			_, _ = io.WriteString(w, `{"key":"img_001","response":{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"`+batchImageTestData+`"}}]}}]}}
{"key":"img_002","error":{"code":3,"message":"invalid argument"}}
{"key":"img_003","status":{"code":13,"message":"internal"}}`)
		case "DELETE /v1beta/files/in", "DELETE /v1beta/files/out":
			deletes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected Gemini path: %s", r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := NewGeminiBatchHTTPClient(server.URL, server.Client())
	provider := NewGeminiAPIBatchImageProvider(client)
	account := geminiAPIKeyAccount("fixture")
	require.True(t, provider.SupportsAccount(account))
	input := validGeminiBatchInput()
	input.Items = []BatchImageInputItem{{CustomID: "img_001", Prompt: "one"}, {CustomID: "img_002", Prompt: "two"}, {CustomID: "img_003", Prompt: "three"}}
	submitted, err := provider.Submit(t.Context(), nil, account, input)
	require.NoError(t, err)
	require.Equal(t, "BATCH_STATE_PENDING", submitted.RawState)

	job := testSettlingBatchImageJob(input.BatchID)
	job.Status, job.Model, job.SuccessCount, job.FailCount = BatchImageJobStatusSubmitted, input.Model, 0, 0
	job.ProviderJobName, job.ProviderInputRef, job.ProviderOutputRef = &submitted.ProviderJobName, &submitted.ProviderInputRef, nil
	account.ID = *job.AccountID
	repo := newFakeBatchImageRepository()
	repo.jobs[job.BatchID] = job
	processor := newTestBatchImageProcessor(repo, provider)
	processor.AccountResolver = &fakeBatchImageAccountResolver{account: account}
	result, err := processor.Process(t.Context(), job.BatchID)
	require.NoError(t, err)
	require.Equal(t, defaultGeminiBatchRequeueAfter, result.RequeueAfter)
	require.Equal(t, BatchImageJobStatusRunning, job.Status)
	require.Equal(t, "provider_status_checked", repo.lastTransition.EventType)
	require.Equal(t, map[string]any{"provider_state": "BATCH_STATE_RUNNING"}, repo.lastTransition.EventPayload)
	_, err = processor.Process(t.Context(), job.BatchID)
	require.NoError(t, err)
	require.Equal(t, BatchImageJobStatusSettling, job.Status)
	require.Equal(t, "files/out", batchImageDerefString(job.ProviderOutputRef))
	require.Equal(t, BatchImageCounts{SuccessCount: 1, FailCount: 2}, repo.counts[job.BatchID])
	items := repo.items[job.BatchID]
	require.Len(t, items, 3)
	require.Equal(t, BatchImageItemStatusSuccess, items[0].Status)
	require.Equal(t, "INVALID_ARGUMENT", batchImageDerefString(items[1].ErrorCode))
	require.Equal(t, "PROVIDER_ITEM_FAILED", batchImageDerefString(items[2].ErrorCode))
	require.Equal(t, "internal", batchImageDerefString(items[2].ErrorMessage))

	billing := &fakeBatchImageBillingRepo{}
	settlement := BatchImageSettlementService{Repo: repo, BillingRepo: billing, Pricing: &fakeBatchImagePricingResolver{unitPrice: 0.25}}
	settled, err := settlement.Settle(t.Context(), job.BatchID)
	require.NoError(t, err)
	require.Equal(t, 0.25, settled.ActualCost)
	require.Equal(t, BatchImageJobStatusCompleted, job.Status)
	require.Len(t, billing.captures, 1)
	require.Equal(t, 1, billing.captures[0].AccountRequestCount)
	require.NoError(t, provider.Cleanup(t.Context(), job, account, CleanupTargetAll))
	require.EqualValues(t, 2, deletes.Load())
}

func TestGeminiDownloadLongBatchFileAndCleanup(t *testing.T) {
	const name = "files/batch-123456789012345678901234567890123456"
	require.Len(t, strings.TrimPrefix(name, "files/"), 42)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "fixture" {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /download/v1beta/" + name + ":download?alt=media":
			_, _ = io.WriteString(w, "result")
		case "DELETE /v1beta/" + name:
			w.WriteHeader(400)
		case "DELETE /v1beta/files/in":
			w.WriteHeader(404)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	p := NewGeminiAPIBatchImageProvider(NewGeminiBatchHTTPClient(server.URL, server.Client()))
	a := geminiAPIKeyAccount("fixture")
	j := &BatchImageJob{ProviderInputRef: batchImageStringPtr("files/in"), ProviderOutputRef: batchImageStringPtr("/" + name)}
	body, _, err := p.OpenResult(t.Context(), j, a)
	require.NoError(t, err)
	defer body.Close()
	data, err := io.ReadAll(body)
	require.NoError(t, err)
	require.Equal(t, "result", string(data))
	require.NoError(t, p.Cleanup(t.Context(), j, a, CleanupTargetAll))
	for _, code := range []int{400, 404, 401, 403, 429, 500} {
		p := NewGeminiAPIBatchImageProvider(&fakeGeminiBatchClient{deleteErr: &GeminiAPIError{StatusCode: code}})
		require.Equal(t, code == 404, p.Cleanup(t.Context(), j, a, CleanupTargetInput) == nil, "input %d", code)
		require.Equal(t, code == 404 || code == 400, p.Cleanup(t.Context(), j, a, CleanupTargetOutput) == nil, "output %d", code)
	}
}

func TestGeminiDownloadMetadataHostValidation(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1beta/files/safe":
			_ = json.NewEncoder(w).Encode(map[string]string{"download_url": "https://" + r.Host + "/result"})
		case "/result":
			_, _ = io.WriteString(w, "result")
		case "/v1beta/files/unsafe":
			_, _ = io.WriteString(w, `{"downloadUri":"https://googleapis.com.example.invalid/file"}`)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := NewGeminiBatchHTTPClient(server.URL, server.Client())
	body, _, err := client.DownloadFile(t.Context(), "fixture", "files/safe")
	require.NoError(t, err)
	defer body.Close()
	data, err := io.ReadAll(body)
	require.NoError(t, err)
	require.Equal(t, "result", string(data))
	_, _, err = client.DownloadFile(t.Context(), "fixture", "files/unsafe")
	require.ErrorContains(t, err, "host is not allowed")
}

func TestGeminiProvider_GetRejectsInlineResultShape(t *testing.T) {
	provider := NewGeminiAPIBatchImageProvider(&fakeGeminiBatchClient{
		got: &GeminiBatchJob{
			Name:     "batches/1",
			State:    "JOB_STATE_SUCCEEDED",
			Response: &GeminiBatchResponse{InlinedResponses: []any{map[string]any{"response": "large"}}},
		},
	})

	_, err := provider.Get(context.Background(), jobWithProviderName("batches/1"), geminiAPIKeyAccount("sk-secret"))
	require.ErrorIs(t, err, ErrBatchImageProviderInlineResultUnsupported)
}

func TestGeminiProvider_OpenResultStreamsResultFile(t *testing.T) {
	client := &fakeGeminiBatchClient{downloadBody: "line1\n", downloadContentType: "application/jsonl"}
	provider := NewGeminiAPIBatchImageProvider(client)

	outputRef := "files/output-jsonl"
	r, contentType, err := provider.OpenResult(context.Background(), &BatchImageJob{ProviderOutputRef: &outputRef}, geminiAPIKeyAccount("sk-secret"))
	require.NoError(t, err)
	defer r.Close()

	body, err := io.ReadAll(r)
	require.NoError(t, err)
	require.Equal(t, "line1\n", string(body))
	require.Equal(t, "application/jsonl", contentType)
	require.Equal(t, "files/output-jsonl", client.downloadedFile)
}

type stalledGeminiClient struct {
	GeminiBatchClient
	stream   io.ReadCloser
	download context.Context
}

func (c *stalledGeminiClient) DownloadFile(ctx context.Context, _, _ string) (io.ReadCloser, string, error) {
	c.download = ctx
	return c.stream, "application/jsonl", nil
}

func TestGeminiProvider_ResultProgressResetsStallTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, w := io.Pipe()
		defer w.Close()
		client := &stalledGeminiClient{stream: r}
		provider := NewGeminiAPIBatchImageProvider(client)
		provider.resultStallTimeout = time.Second
		body, _, err := provider.OpenResult(t.Context(), &BatchImageJob{ProviderOutputRef: batchImageStringPtr("files/result")}, geminiAPIKeyAccount("fixture"))
		require.NoError(t, err)
		defer body.Close()
		go func() {
			for range 4 {
				time.Sleep(750 * time.Millisecond)
				if _, err := w.Write([]byte("x")); err != nil {
					return
				}
			}
		}()
		data := make([]byte, 4)
		_, err = io.ReadFull(body, data)
		require.NoError(t, err)
		require.Equal(t, "xxxx", string(data))
		time.Sleep(2 * time.Second) // local processing is not a stalled read
		require.NoError(t, client.download.Err())
		start := time.Now()
		_, err = body.Read(data)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, time.Second, time.Since(start))
		require.ErrorIs(t, client.download.Err(), context.Canceled)
		require.NoError(t, t.Context().Err())
	})
}

func TestGeminiProvider_CancelCallsClient(t *testing.T) {
	client := &fakeGeminiBatchClient{}
	provider := NewGeminiAPIBatchImageProvider(client)

	require.NoError(t, provider.Cancel(context.Background(), jobWithProviderName("batches/1"), geminiAPIKeyAccount("sk-secret")))
	require.Equal(t, "batches/1", client.cancelledBatch)
}

func TestGeminiProvider_CleanupDeletesRefsOnlyWhenPresent(t *testing.T) {
	inputRef := "files/input"
	outputRef := "files/output"
	client := &fakeGeminiBatchClient{}
	provider := NewGeminiAPIBatchImageProvider(client)

	err := provider.Cleanup(context.Background(), &BatchImageJob{ProviderInputRef: &inputRef, ProviderOutputRef: &outputRef}, geminiAPIKeyAccount("sk-secret"), CleanupTargetAll)
	require.NoError(t, err)
	require.Equal(t, []string{"files/input", "files/output"}, client.deletedFiles)

	err = provider.Cleanup(context.Background(), &BatchImageJob{}, geminiAPIKeyAccount("sk-secret"), CleanupTargetAll)
	require.NoError(t, err)
	require.Equal(t, []string{"files/input", "files/output"}, client.deletedFiles)
}

func TestGeminiProvider_ErrorsDoNotExposeAPIKey(t *testing.T) {
	apiKey := "sk-top-secret"
	client := &fakeGeminiBatchClient{uploadErr: &GeminiAPIError{StatusCode: 401, Message: "upstream body should be hidden " + apiKey}}
	provider := NewGeminiAPIBatchImageProvider(client)

	_, err := provider.Submit(context.Background(), nil, geminiAPIKeyAccount(apiKey), validGeminiBatchInput())
	require.Error(t, err)
	require.Equal(t, "GEMINI_AUTH_FAILED", infraerrors.Reason(err))
	require.NotContains(t, err.Error(), apiKey)
}

func TestGeminiProvider_MetadataDoesNotStoreImageBytesOrBase64(t *testing.T) {
	client := &fakeGeminiBatchClient{
		uploaded: &GeminiUploadedFile{Name: "files/input-jsonl"},
		created:  &GeminiBatchJob{Name: "batches/job-123", State: "JOB_STATE_PENDING"},
	}
	provider := NewGeminiAPIBatchImageProvider(client)

	got, err := provider.Submit(context.Background(), nil, geminiAPIKeyAccount("sk-secret"), validGeminiBatchInput())
	require.NoError(t, err)
	require.NotContains(t, got.ProviderJobName, "base64")
	require.NotContains(t, got.ProviderInputRef, "base64")
	require.NotContains(t, got.ProviderOutputRef, "base64")
	require.NotContains(t, got.ProviderJobName+got.ProviderInputRef+got.ProviderOutputRef, "iVBOR")
	require.NotContains(t, got.ProviderJobName+got.ProviderInputRef+got.ProviderOutputRef, "A clean product hero image")
}

func requireJSONLLine(t *testing.T, line, wantKey, wantPrompt string) {
	t.Helper()
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(line), &got))
	require.Equal(t, wantKey, got["key"])
	request := got["request"].(map[string]any)
	config := request["generationConfig"].(map[string]any)
	require.Equal(t, []any{"TEXT", "IMAGE"}, config["responseModalities"])
	contents := request["contents"].([]any)
	parts := contents[0].(map[string]any)["parts"].([]any)
	require.Equal(t, wantPrompt, parts[0].(map[string]any)["text"])
}

func validGeminiBatchInput() BatchImageInput {
	return BatchImageInput{
		BatchID:     "imgbatch_123",
		Model:       "gemini-3.1-flash-image",
		DisplayName: "test batch",
		Items: []BatchImageInputItem{{
			CustomID: "cover_001",
			Prompt:   "A clean product hero image",
		}},
	}
}

func geminiAPIKeyAccount(apiKey string) *Account {
	return &Account{
		Platform:    PlatformGemini,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": apiKey},
	}
}

func jobWithProviderName(name string) *BatchImageJob {
	return &BatchImageJob{ProviderJobName: &name}
}

type fakeGeminiBatchClient struct {
	calls               []string
	uploaded            *GeminiUploadedFile
	created             *GeminiBatchJob
	got                 *GeminiBatchJob
	uploadErr           error
	createErr           error
	getErr              error
	cancelErr           error
	downloadErr         error
	deleteErr           error
	uploadedJSONL       []byte
	createdFile         string
	cancelledBatch      string
	downloadedFile      string
	downloadBody        string
	downloadContentType string
	deletedFiles        []string
}

func (f *fakeGeminiBatchClient) UploadJSONL(_ context.Context, apiKey string, _ string, r io.Reader) (*GeminiUploadedFile, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, errors.New("missing api key")
	}
	f.calls = append(f.calls, "upload")
	f.uploadedJSONL, _ = io.ReadAll(r)
	if f.uploadErr != nil {
		return nil, f.uploadErr
	}
	if f.uploaded != nil {
		return f.uploaded, nil
	}
	return &GeminiUploadedFile{Name: "files/input-jsonl"}, nil
}

func (f *fakeGeminiBatchClient) CreateBatch(_ context.Context, _ string, _ string, fileName string, _ string) (*GeminiBatchJob, error) {
	f.calls = append(f.calls, "create")
	f.createdFile = fileName
	if f.createErr != nil {
		return nil, f.createErr
	}
	if f.created != nil {
		return f.created, nil
	}
	return &GeminiBatchJob{Name: "batches/job-123", State: "JOB_STATE_PENDING"}, nil
}

func (f *fakeGeminiBatchClient) GetBatch(_ context.Context, _ string, _ string) (*GeminiBatchJob, error) {
	f.calls = append(f.calls, "get")
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.got, nil
}

func (f *fakeGeminiBatchClient) CancelBatch(_ context.Context, _ string, batchName string) error {
	f.calls = append(f.calls, "cancel")
	f.cancelledBatch = batchName
	return f.cancelErr
}

func (f *fakeGeminiBatchClient) DownloadFile(_ context.Context, _ string, fileName string) (io.ReadCloser, string, error) {
	f.calls = append(f.calls, "download")
	f.downloadedFile = fileName
	if f.downloadErr != nil {
		return nil, "", f.downloadErr
	}
	contentType := f.downloadContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return io.NopCloser(bytes.NewBufferString(f.downloadBody)), contentType, nil
}

func (f *fakeGeminiBatchClient) DeleteFile(_ context.Context, _ string, fileName string) error {
	f.calls = append(f.calls, "delete")
	f.deletedFiles = append(f.deletedFiles, fileName)
	return f.deleteErr
}

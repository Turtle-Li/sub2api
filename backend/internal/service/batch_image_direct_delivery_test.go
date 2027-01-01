//go:build unit

package service

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/stretchr/testify/require"
)

func newDirectTestConfig(shanghaiURL string) *config.Config {
	cfg := &config.Config{}
	cfg.BatchImage.DeliveryEnabled = true
	cfg.BatchImage.DirectCheckpointDelivery = true
	cfg.BatchImage.DeliveryCOSPrefix = "sub2-batch-image/test"
	cfg.BatchImage.ShanghaiDeliveryURL = shanghaiURL
	cfg.BatchImage.ShanghaiDeliveryAllUsers = shanghaiURL != ""
	cfg.BatchImage.OutputRetentionAfterTerminalHours = 24
	return cfg
}

type directTestCOSStore struct {
	mu         sync.Mutex
	objects    map[string]batchImageUpscaleTestStoreObject
	puts       []string
	signedHost string
}

func newDirectTestCOSStore(signedHost string) *directTestCOSStore {
	return &directTestCOSStore{
		objects:    make(map[string]batchImageUpscaleTestStoreObject),
		signedHost: signedHost,
	}
}

func (s *directTestCOSStore) Put(_ context.Context, key, contentType string, body io.Reader, size int64) error {
	payload, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if int64(len(payload)) != size {
		return errors.New("unexpected object size")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = batchImageUpscaleTestStoreObject{data: append([]byte(nil), payload...), contentType: contentType}
	s.puts = append(s.puts, key)
	return nil
}

func (s *directTestCOSStore) Open(_ context.Context, key string) (io.ReadCloser, int64, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, ok := s.objects[key]
	if !ok {
		return nil, 0, "", errors.New("object not found")
	}
	data := append([]byte(nil), obj.data...)
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), obj.contentType, nil
}

func (s *directTestCOSStore) Delete(_ context.Context, keys []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		delete(s.objects, k)
	}
	return nil
}

func (s *directTestCOSStore) Exists(_ context.Context, key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.objects[key]
	return ok, nil
}

func (s *directTestCOSStore) PresignPut(_ context.Context, key string, _ time.Duration) (string, error) {
	return "https://" + s.signedHost + "/" + key + "?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=fake", nil
}

func (s *directTestCOSStore) PresignHead(_ context.Context, key string, _ time.Duration) (string, error) {
	return "https://" + s.signedHost + "/" + key + "?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=fake", nil
}

func (s *directTestCOSStore) PresignGet(_ context.Context, key, _ string, _ time.Duration) (string, error) {
	return "https://" + s.signedHost + "/" + key + "?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=60&X-Amz-Signature=fake", nil
}

func (s *directTestCOSStore) Head(_ context.Context, key string) (int64, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, ok := s.objects[key]
	if !ok {
		return 0, "", errors.New("object not found")
	}
	return int64(len(obj.data)), obj.contentType, nil
}

type concurrentTestOpenAIExecutor struct {
	delay       time.Duration
	mu          sync.Mutex
	inFlight    int
	maxInFlight int
	calls       map[string]int
	pngBase64   string
}

func (e *concurrentTestOpenAIExecutor) Execute(
	ctx context.Context,
	_ *Account,
	request OpenAIImageBatchItemRequest,
	beforeUpstream func() error,
) (*OpenAIImageBatchItemResult, error) {
	if err := beforeUpstream(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	e.inFlight++
	if e.inFlight > e.maxInFlight {
		e.maxInFlight = e.inFlight
	}
	if e.calls == nil {
		e.calls = make(map[string]int)
	}
	e.calls[request.CustomID]++
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		e.inFlight--
		e.mu.Unlock()
	}()

	if e.delay > 0 {
		select {
		case <-time.After(e.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &OpenAIImageBatchItemResult{Base64Data: e.pngBase64, MimeType: "image/png"}, nil
}

func TestOpenAIImagesBatchProvider_DirectCheckpoints_ConcurrentAdvance(t *testing.T) {
	ctx := context.Background()
	store := newFakeOpenAIImageBatchStore()
	checkpoints := newBatchImageCheckpointMemory()
	pngBytes := batchImageUpscaleTestPNG(16, 16)
	exec := &concurrentTestOpenAIExecutor{
		delay:     40 * time.Millisecond,
		pngBase64: base64.StdEncoding.EncodeToString(pngBytes),
	}
	provider := NewOpenAIImagesBatchProvider(store, exec, testOpenAIImageBatchObjectPrefix)
	provider.checkpoints = checkpoints
	provider.config = newDirectTestConfig("")

	account := &Account{ID: 249, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 3}
	items := make([]BatchImageInputItem, 6)
	for i := range items {
		items[i] = BatchImageInputItem{
			CustomID: "item-" + strconv.Itoa(i+1),
			Prompt:   "prompt " + strconv.Itoa(i+1),
		}
	}
	job := &BatchImageJob{
		BatchID:   "imgbatch_direct_conc",
		Provider:  BatchImageProviderOpenAI,
		Model:     "gpt-image-2.6-sunburst",
		ImageSize: ImageBillingSize1K,
		ItemCount: len(items),
	}
	submitRes, err := provider.Submit(ctx, job, account, BatchImageInput{
		BatchID:   job.BatchID,
		Model:     job.Model,
		ImageSize: job.ImageSize,
		Items:     items,
	})
	require.NoError(t, err)
	job.ProviderJobName = &submitRes.ProviderJobName
	job.ProviderInputRef = &submitRes.ProviderInputRef

	status, err := provider.Advance(ctx, job, account)
	require.NoError(t, err)
	require.Equal(t, BatchProviderStateSucceeded, status.InternalState)
	require.Equal(t, BatchImageDirectCheckpointRef, status.ProviderOutputRef)

	// Concurrency must respect account.Concurrency=3 while running items in parallel.
	require.GreaterOrEqual(t, exec.maxInFlight, 2)
	require.LessOrEqual(t, exec.maxInFlight, 3)
	require.Len(t, exec.calls, 6)
	for _, it := range items {
		require.Equal(t, 1, exec.calls[it.CustomID])
		cp, getErr := checkpoints.GetBatchImageCheckpoint(ctx, job.BatchID, it.CustomID, BatchImageCheckpointSource)
		require.NoError(t, getErr)
		require.NotNil(t, cp)
	}

	// No combined results.jsonl or per-item JSONL/attempt markers left in COS.
	store.mu.Lock()
	for key := range store.objects {
		require.False(t, strings.Contains(key, "/output/results.jsonl"), "unexpected combined output object: %s", key)
		require.False(t, strings.Contains(key, "/items/"), "unexpected leftover item object: %s", key)
	}
	store.mu.Unlock()

	// OpenResult refuses direct-checkpoint sentinel ref.
	job.ProviderOutputRef = batchImageStringPtr(BatchImageDirectCheckpointRef)
	_, _, openErr := provider.OpenResult(ctx, job, account)
	require.ErrorIs(t, openErr, ErrBatchImageProviderMissingResultRef)
}

func TestOpenAIImagesBatchProvider_DirectCheckpoints_CrashRecoveryAndLegacyHandoff(t *testing.T) {
	ctx := context.Background()
	store := newFakeOpenAIImageBatchStore()
	checkpoints := newBatchImageCheckpointMemory()
	pngBytes := batchImageUpscaleTestPNG(16, 16)
	exec := &concurrentTestOpenAIExecutor{
		pngBase64: base64.StdEncoding.EncodeToString(pngBytes),
	}
	provider := NewOpenAIImagesBatchProvider(store, exec, testOpenAIImageBatchObjectPrefix)
	provider.checkpoints = checkpoints
	provider.config = newDirectTestConfig("")

	account := &Account{ID: 249, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 4}
	items := []BatchImageInputItem{
		{CustomID: "legacy-done", Prompt: "p0"},
		{CustomID: "crashed-unknown", Prompt: "p1"},
		{CustomID: "fresh-item", Prompt: "p2"},
	}
	job := &BatchImageJob{
		BatchID:   "imgbatch_direct_recovery",
		Provider:  BatchImageProviderOpenAI,
		Model:     "gpt-image-2.6-sunburst",
		ImageSize: ImageBillingSize1K,
		ItemCount: len(items),
	}
	submitRes, err := provider.Submit(ctx, job, account, BatchImageInput{
		BatchID:   job.BatchID,
		Model:     job.Model,
		ImageSize: job.ImageSize,
		Items:     items,
	})
	require.NoError(t, err)
	job.ProviderJobName = &submitRes.ProviderJobName
	job.ProviderInputRef = &submitRes.ProviderInputRef

	// Item 0: both attemptKey and legacy itemResultKey exist (blue-green handoff).
	marker := []byte("2026-12-03T16:00:00Z")
	require.NoError(t, store.Put(ctx, provider.itemAttemptKey(job.BatchID, 0), "text/plain", bytes.NewReader(marker), int64(len(marker))))
	legacyLine := batchImageUpscaleTestResultLine("legacy-done", pngBytes)
	require.NoError(t, store.Put(ctx, provider.itemResultKey(job.BatchID, 0), "application/x-ndjson", bytes.NewReader(legacyLine), int64(len(legacyLine))))

	// Item 1: only attemptKey exists (crash before result persisted; non-resumable executor).
	require.NoError(t, store.Put(ctx, provider.itemAttemptKey(job.BatchID, 1), "text/plain", bytes.NewReader(marker), int64(len(marker))))

	status, err := provider.Advance(ctx, job, account)
	require.NoError(t, err)
	require.Equal(t, BatchProviderStateSucceeded, status.InternalState)
	require.Equal(t, BatchImageDirectCheckpointRef, status.ProviderOutputRef)

	// Upstream must only have been invoked for item-2 (never replayed for item-0 or item-1).
	require.Equal(t, map[string]int{"fresh-item": 1}, exec.calls)

	cp0, err := checkpoints.GetBatchImageCheckpoint(ctx, job.BatchID, "legacy-done", BatchImageCheckpointSource)
	require.NoError(t, err)
	parsed0, err := ParseBatchImageResultLine(cp0.Data, 1)
	require.NoError(t, err)
	require.Equal(t, BatchImageParsedStatusSucceeded, parsed0.Status)

	cp1, err := checkpoints.GetBatchImageCheckpoint(ctx, job.BatchID, "crashed-unknown", BatchImageCheckpointSource)
	require.NoError(t, err)
	parsed1, err := ParseBatchImageResultLine(cp1.Data, 1)
	require.NoError(t, err)
	require.Equal(t, BatchImageParsedStatusFailed, parsed1.Status)
	require.Contains(t, parsed1.ErrorMessage, "previous upstream attempt")
}

type resumableDirectTestExecutor struct {
	mu           sync.Mutex
	executeCalls int
	resumeCalls  int
	pngBase64    string
}

func (e *resumableDirectTestExecutor) Execute(
	_ context.Context,
	_ *Account,
	_ OpenAIImageBatchItemRequest,
	beforeUpstream func() error,
) (*OpenAIImageBatchItemResult, error) {
	if err := beforeUpstream(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	e.executeCalls++
	e.mu.Unlock()
	return nil, errImageBatchItemPending
}

func (e *resumableDirectTestExecutor) Resume(
	_ context.Context,
	_ *Account,
	_ OpenAIImageBatchItemRequest,
) (*OpenAIImageBatchItemResult, error) {
	e.mu.Lock()
	e.resumeCalls++
	e.mu.Unlock()
	return &OpenAIImageBatchItemResult{Base64Data: e.pngBase64, MimeType: "image/png"}, nil
}

func TestOpenAIImagesBatchProvider_DirectCheckpoints_ResumableAndCancel(t *testing.T) {
	ctx := context.Background()
	pngB64 := base64.StdEncoding.EncodeToString(batchImageUpscaleTestPNG(16, 16))

	t.Run("submits all async pending items in one Advance then resumes to SUCCEEDED", func(t *testing.T) {
		store := newFakeOpenAIImageBatchStore()
		checkpoints := newBatchImageCheckpointMemory()
		exec := &resumableDirectTestExecutor{pngBase64: pngB64}
		provider := NewOpenAIImagesBatchProvider(store, exec, testOpenAIImageBatchObjectPrefix)
		provider.checkpoints = checkpoints
		provider.config = newDirectTestConfig("")
		account := &Account{ID: 249, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 4}
		items := []BatchImageInputItem{
			{CustomID: "async-1", Prompt: "a1"},
			{CustomID: "async-2", Prompt: "a2"},
			{CustomID: "async-3", Prompt: "a3"},
		}
		job := &BatchImageJob{
			BatchID: "imgbatch_direct_async", Provider: BatchImageProviderOpenAI, Model: "gpt-image-2.6-sunburst",
			ImageSize: ImageBillingSize1K, ItemCount: len(items),
		}
		submitRes, err := provider.Submit(ctx, job, account, BatchImageInput{
			BatchID: job.BatchID, Model: job.Model, ImageSize: job.ImageSize, Items: items,
		})
		require.NoError(t, err)
		job.ProviderJobName = &submitRes.ProviderJobName
		job.ProviderInputRef = &submitRes.ProviderInputRef

		st1, err := provider.Advance(ctx, job, account)
		require.NoError(t, err)
		require.Equal(t, BatchProviderStateRunning, st1.InternalState)
		require.Equal(t, 2*time.Second, st1.SuggestedRequeueAfter)
		require.Equal(t, 3, exec.executeCalls)
		require.Equal(t, 0, exec.resumeCalls)

		st2, err := provider.Advance(ctx, job, account)
		require.NoError(t, err)
		require.Equal(t, BatchProviderStateSucceeded, st2.InternalState)
		require.Equal(t, BatchImageDirectCheckpointRef, st2.ProviderOutputRef)
		require.Equal(t, 3, exec.executeCalls)
		require.Equal(t, 3, exec.resumeCalls)
	})

	t.Run("mid-batch cancel delivers staged items and cancels unstarted without calling upstream", func(t *testing.T) {
		store := newFakeOpenAIImageBatchStore()
		checkpoints := newBatchImageCheckpointMemory()
		exec := &concurrentTestOpenAIExecutor{pngBase64: pngB64}
		provider := NewOpenAIImagesBatchProvider(store, exec, testOpenAIImageBatchObjectPrefix)
		provider.checkpoints = checkpoints
		provider.config = newDirectTestConfig("")
		account := &Account{ID: 249, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 4}
		items := []BatchImageInputItem{
			{CustomID: "done-before-cancel", Prompt: "d1"},
			{CustomID: "unstarted-after-cancel", Prompt: "d2"},
		}
		job := &BatchImageJob{
			BatchID: "imgbatch_direct_cancel", Provider: BatchImageProviderOpenAI, Model: "gpt-image-2.6-sunburst",
			ImageSize: ImageBillingSize1K, ItemCount: len(items),
		}
		submitRes, err := provider.Submit(ctx, job, account, BatchImageInput{
			BatchID: job.BatchID, Model: job.Model, ImageSize: job.ImageSize, Items: items,
		})
		require.NoError(t, err)
		job.ProviderJobName = &submitRes.ProviderJobName
		job.ProviderInputRef = &submitRes.ProviderInputRef

		// Pre-stage first item, then cancel the batch.
		_, err = checkpoints.SaveBatchImageCheckpoint(ctx, job.BatchID, "done-before-cancel", BatchImageCheckpointSource, BatchImageResultCheckpoint{
			Data:     batchImageUpscaleTestResultLine("done-before-cancel", batchImageUpscaleTestPNG(16, 16)),
			MimeType: "application/x-ndjson",
		})
		require.NoError(t, err)
		require.NoError(t, provider.Cancel(ctx, job, account))

		st, err := provider.Advance(ctx, job, account)
		require.NoError(t, err)
		require.Equal(t, BatchProviderStateSucceeded, st.InternalState)
		require.Equal(t, BatchImageDirectCheckpointRef, st.ProviderOutputRef)
		require.Empty(t, exec.calls)

		cp2, err := checkpoints.GetBatchImageCheckpoint(ctx, job.BatchID, "unstarted-after-cancel", BatchImageCheckpointSource)
		require.NoError(t, err)
		parsed2, err := ParseBatchImageResultLine(cp2.Data, 1)
		require.NoError(t, err)
		require.Equal(t, BatchImageParsedStatusFailed, parsed2.Status)
		require.Contains(t, parsed2.ErrorMessage, "cancelled")
	})
}

type multiKeyShanghaiCOS struct {
	mu      sync.Mutex
	objects map[string][]byte
	digests map[string]string
	puts    int
}

func newMultiKeyShanghaiCOS() *multiKeyShanghaiCOS {
	return &multiKeyShanghaiCOS{
		objects: make(map[string][]byte),
		digests: make(map[string]string),
	}
}

func (c *multiKeyShanghaiCOS) handle(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	key := strings.TrimPrefix(r.URL.Path, "/")
	c.mu.Lock()
	defer c.mu.Unlock()
	switch r.Method {
	case http.MethodHead:
		body, ok := c.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			break
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("X-Cos-Meta-Sub2-Sha256", c.digests[key])
	case http.MethodPut:
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			break
		}
		c.puts++
		c.objects[key] = payload
		c.digests[key] = r.Header.Get("X-Cos-Meta-Sub2-Sha256")
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
	return w.Result(), nil
}

func TestBatchImageResultIndexer_DirectCheckpoints_ShanghaiJumpboxAndZeroSlotLeak(t *testing.T) {
	ctx := context.Background()
	cfg := newDirectTestConfig("http://100.64.0.3:18486")
	store := newDirectTestCOSStore("cos.example")
	cosMock := newMultiKeyShanghaiCOS()
	spoolRoot := t.TempDir()
	spool := &shanghaidelivery.Server{
		Root:         spoolRoot,
		Controller:   netip.MustParseAddr("100.64.0.2"),
		COSHost:      store.signedHost,
		ObjectPrefix: cfg.BatchImage.DeliveryCOSPrefix,
		IngressURL:   "https://studio.test.ts.net:18488",
		HTTP:         &http.Client{Transport: shanghaiTestTransport(cosMock.handle)},
	}

	var stagePuts, publishPosts, slotDeletes atomic.Int32
	previousHTTP := batchImageShanghaiHTTP
	batchImageShanghaiHTTP = &http.Client{Transport: shanghaiTestTransport(func(r *http.Request) (*http.Response, error) {
		r.RemoteAddr = "100.64.0.2:5000"
		switch {
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/data"):
			stagePuts.Add(1)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/publish"):
			publishPosts.Add(1)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/slots/"):
			slotDeletes.Add(1)
		}
		w := httptest.NewRecorder()
		spool.Control().ServeHTTP(w, r)
		return w.Result(), nil
	})}
	t.Cleanup(func() { batchImageShanghaiHTTP = previousHTTP })

	pngA := batchImageUpscaleTestPNG(32, 48)
	pngB := batchImageUpscaleTestPNG(40, 24)
	pngC := batchImageUpscaleTestPNG(20, 20)

	repo := &checkpointIndexerRepo{newFakeBatchImageRepository(), newBatchImageCheckpointMemory()}
	job := &BatchImageJob{
		BatchID:           "imgbatch_direct_shanghai",
		UserID:            1,
		Provider:          BatchImageProviderOpenAI,
		Model:             "gpt-image-2.6-sunburst",
		ImageSize:         ImageBillingSize1K,
		ItemCount:         4,
		Status:            BatchImageJobStatusIndexing,
		ProviderOutputRef: batchImageStringPtr(BatchImageDirectCheckpointRef),
	}
	repo.jobs[job.BatchID] = job
	repo.items[job.BatchID] = []CreateBatchImageItemParams{
		{JobID: job.BatchID, CustomID: "img-1", Status: BatchImageItemStatusPending},
		{JobID: job.BatchID, CustomID: "img-2", Status: BatchImageItemStatusPending},
		{JobID: job.BatchID, CustomID: "img-3", Status: BatchImageItemStatusPending},
		{JobID: job.BatchID, CustomID: "img-4-blocked", Status: BatchImageItemStatusPending},
	}

	_, err := repo.SaveBatchImageCheckpoint(ctx, job.BatchID, "img-1", BatchImageCheckpointSource, BatchImageResultCheckpoint{
		Data: batchImageUpscaleTestResultLine("img-1", pngA), MimeType: "application/x-ndjson",
	})
	require.NoError(t, err)
	_, err = repo.SaveBatchImageCheckpoint(ctx, job.BatchID, "img-2", BatchImageCheckpointSource, BatchImageResultCheckpoint{
		Data: batchImageUpscaleTestResultLine("img-2", pngB), MimeType: "application/x-ndjson",
	})
	require.NoError(t, err)
	_, err = repo.SaveBatchImageCheckpoint(ctx, job.BatchID, "img-3", BatchImageCheckpointSource, BatchImageResultCheckpoint{
		Data: batchImageUpscaleTestResultLine("img-3", pngC), MimeType: "application/x-ndjson",
	})
	require.NoError(t, err)
	_, err = repo.SaveBatchImageCheckpoint(ctx, job.BatchID, "img-4-blocked", BatchImageCheckpointSource, BatchImageResultCheckpoint{
		Data: batchImageOpenAIFailureLine("img-4-blocked", "SAFETY_BLOCKED", "request blocked by safety policy"), MimeType: "application/x-ndjson",
	})
	require.NoError(t, err)

	indexer := &BatchImageResultIndexer{Repo: repo, Config: cfg, UpscaleStore: store}
	// provider == nil must work for direct-checkpoint jobs.
	res, err := indexer.Index(ctx, job, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 3, res.SuccessCount)
	require.Equal(t, 1, res.FailCount)
	require.Equal(t, 4, res.TotalCount)

	// Every successful image went through Shanghai stage -> publish -> immediate delete.
	require.EqualValues(t, 3, stagePuts.Load())
	require.EqualValues(t, 3, publishPosts.Load())
	require.EqualValues(t, 3, slotDeletes.Load())
	require.Equal(t, 3, cosMock.puts)
	require.Empty(t, store.puts, "direct COS Put should not be used when Shanghai succeeds")

	// Zero leftover slot files on Shanghai spool disk!
	remainingFiles := 0
	require.NoError(t, filepath.WalkDir(spoolRoot, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			remainingFiles++
		}
		return nil
	}))
	require.Zero(t, remainingFiles, "all Shanghai jumpbox slots must be deleted immediately after publish")

	// Verify committed DB items metadata and raw binary SourceByteLength.
	byID := make(map[string]CreateBatchImageItemParams, len(repo.items[job.BatchID]))
	for _, it := range repo.items[job.BatchID] {
		byID[it.CustomID] = it
	}
	expectedBytes := map[string][]byte{"img-1": pngA, "img-2": pngB, "img-3": pngC}
	for cid, raw := range expectedBytes {
		it := byID[cid]
		require.Equal(t, BatchImageItemStatusSuccess, it.Status)
		require.Equal(t, batchImageUpscaleMarker, batchImageDerefString(it.ProviderSourceObject))
		require.NotNil(t, it.SourceByteLength)
		require.EqualValues(t, len(raw), *it.SourceByteLength)
		require.Equal(t, "image/png", batchImageDerefString(it.MimeType))
		require.Equal(t, "png", batchImageDerefString(it.FileExtension))
		key, keyErr := batchImageUpscaleObjectKey(cfg, job.BatchID, cid, 0, "png")
		require.NoError(t, keyErr)
		require.Equal(t, raw, cosMock.objects[key])
	}
	failedItem := byID["img-4-blocked"]
	require.Equal(t, BatchImageItemStatusFailed, failedItem.Status)
	require.Equal(t, "SAFETY_BLOCKED", batchImageDerefString(failedItem.ErrorCode))
}

func TestBatchImageResultIndexer_DirectCheckpoints_ShanghaiFallbackAndCOSDedup(t *testing.T) {
	ctx := context.Background()
	png := batchImageUpscaleTestPNG(24, 24)

	t.Run("falls back seamlessly to direct COS Put when Shanghai returns 503", func(t *testing.T) {
		cfg := newDirectTestConfig("http://100.64.0.3:18486")
		store := newDirectTestCOSStore("cos.example")

		previousHTTP := batchImageShanghaiHTTP
		batchImageShanghaiHTTP = &http.Client{Transport: shanghaiTestTransport(func(_ *http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			w.WriteHeader(http.StatusServiceUnavailable)
			return w.Result(), nil
		})}
		t.Cleanup(func() { batchImageShanghaiHTTP = previousHTTP })

		repo := &checkpointIndexerRepo{newFakeBatchImageRepository(), newBatchImageCheckpointMemory()}
		job := &BatchImageJob{
			BatchID: "imgbatch_direct_fallback", UserID: 1, Provider: BatchImageProviderOpenAI,
			Model: "gpt-image-2.6-sunburst", ImageSize: ImageBillingSize1K, ItemCount: 1,
			Status: BatchImageJobStatusIndexing, ProviderOutputRef: batchImageStringPtr(BatchImageDirectCheckpointRef),
		}
		repo.jobs[job.BatchID] = job
		repo.items[job.BatchID] = []CreateBatchImageItemParams{{JobID: job.BatchID, CustomID: "only-1", Status: BatchImageItemStatusPending}}
		_, err := repo.SaveBatchImageCheckpoint(ctx, job.BatchID, "only-1", BatchImageCheckpointSource, BatchImageResultCheckpoint{
			Data: batchImageUpscaleTestResultLine("only-1", png), MimeType: "application/x-ndjson",
		})
		require.NoError(t, err)

		indexer := &BatchImageResultIndexer{Repo: repo, Config: cfg, UpscaleStore: store}
		res, err := indexer.Index(ctx, job, nil, nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.SuccessCount)
		require.Len(t, store.puts, 1)

		key, err := batchImageUpscaleObjectKey(cfg, job.BatchID, "only-1", 0, "png")
		require.NoError(t, err)
		require.Equal(t, png, store.objects[key].data)
	})

	t.Run("skips upload on crash-resume when COS object already exists", func(t *testing.T) {
		cfg := newDirectTestConfig("http://100.64.0.3:18486")
		store := newDirectTestCOSStore("cos.example")
		var shanghaiCalls atomic.Int32
		previousHTTP := batchImageShanghaiHTTP
		batchImageShanghaiHTTP = &http.Client{Transport: shanghaiTestTransport(func(_ *http.Request) (*http.Response, error) {
			shanghaiCalls.Add(1)
			return nil, errors.New("shanghai should not be called when COS object already exists")
		})}
		t.Cleanup(func() { batchImageShanghaiHTTP = previousHTTP })

		repo := &checkpointIndexerRepo{newFakeBatchImageRepository(), newBatchImageCheckpointMemory()}
		job := &BatchImageJob{
			BatchID: "imgbatch_direct_dedup", UserID: 1, Provider: BatchImageProviderOpenAI,
			Model: "gpt-image-2.6-sunburst", ImageSize: ImageBillingSize1K, ItemCount: 1,
			Status: BatchImageJobStatusIndexing, ProviderOutputRef: batchImageStringPtr(BatchImageDirectCheckpointRef),
		}
		repo.jobs[job.BatchID] = job
		repo.items[job.BatchID] = []CreateBatchImageItemParams{{JobID: job.BatchID, CustomID: "dedup-1", Status: BatchImageItemStatusPending}}
		_, err := repo.SaveBatchImageCheckpoint(ctx, job.BatchID, "dedup-1", BatchImageCheckpointSource, BatchImageResultCheckpoint{
			Data: batchImageUpscaleTestResultLine("dedup-1", png), MimeType: "application/x-ndjson",
		})
		require.NoError(t, err)

		key, err := batchImageUpscaleObjectKey(cfg, job.BatchID, "dedup-1", 0, "png")
		require.NoError(t, err)
		store.objects[key] = batchImageUpscaleTestStoreObject{data: png, contentType: "image/png"}

		indexer := &BatchImageResultIndexer{Repo: repo, Config: cfg, UpscaleStore: store}
		res, err := indexer.Index(ctx, job, nil, nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.SuccessCount)
		require.Zero(t, shanghaiCalls.Load())
		require.Len(t, repo.cleanupLedger.tasks, 1)
		pending := repo.cleanupLedger.tasks[shanghaidelivery.SlotID(key)]
		require.Equal(t, shanghaiCancelPending, pending.State)
		require.Equal(t, shanghaidelivery.CancelFallbackVerified, pending.Reason)
		require.Empty(t, store.puts)
	})
}

func TestBatchImageShanghaiCOSResumeCleanupAdmission(t *testing.T) {
	for _, tc := range []struct {
		name       string
		user       int64
		failIntent bool
	}{
		{"outside canary", 2, false},
		{"ledger unavailable", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			cfg := newDirectTestConfig("http://100.64.0.3:18486")
			cfg.BatchImage.ShanghaiDeliveryAllUsers = false
			cfg.BatchImage.ShanghaiDeliveryCanaryUserID = 1
			store := newDirectTestCOSStore("cos.example")
			checkpoints := newBatchImageCheckpointMemory()
			checkpoints.failIntent = tc.failIntent
			job := &BatchImageJob{BatchID: "imgbatch_direct_resume", UserID: tc.user}
			png := batchImageUpscaleTestPNG(24, 24)
			_, err := checkpoints.SaveBatchImageCheckpoint(ctx, job.BatchID, "item", BatchImageCheckpointSource,
				BatchImageResultCheckpoint{Data: batchImageUpscaleTestResultLine("item", png), MimeType: "application/x-ndjson"})
			require.NoError(t, err)
			key, err := batchImageUpscaleObjectKey(cfg, job.BatchID, "item", 0, "png")
			require.NoError(t, err)
			store.objects[key] = batchImageUpscaleTestStoreObject{data: png, contentType: "image/png"}
			d := batchImageUpscaleDelivery{config: cfg, store: store, checkpoints: checkpoints}
			item := (&BatchImageResultIndexer{}).prepareDirectCheckpointItem(ctx, ctx, job, "item", false, d, store)
			require.NoError(t, item.fatalErr)
			require.True(t, item.alreadyInCOS)
			require.Empty(t, checkpoints.tasks)
			_, err = d.publishDirectPreparedItem(ctx, job, &item)
			require.NoError(t, err)
			require.Empty(t, store.puts)
		})
	}
}

func TestBatchImageDirectOriginalDelivery(t *testing.T) {
	gifBytes, err := base64.StdEncoding.DecodeString("R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw==")
	require.NoError(t, err)
	for mime, raw := range map[string][]byte{
		"image/gif":     gifBytes,
		"image/svg+xml": []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><path d="M1 1"/></svg>`),
	} {
		t.Run(mime, func(t *testing.T) {
			ctx := t.Context()
			cfg := newDirectTestConfig("http://100.64.0.3:18486")
			store := newDirectTestCOSStore("cos.example")
			repo := &checkpointIndexerRepo{newFakeBatchImageRepository(), newBatchImageCheckpointMemory()}
			job := &BatchImageJob{BatchID: "imgbatch_original", UserID: 1, Provider: BatchImageProviderOpenAI, Model: "gpt-image-2.6-flare", ImageSize: "1K", ItemCount: 1, Status: BatchImageJobStatusIndexing, ProviderOutputRef: batchImageStringPtr(BatchImageDirectCheckpointRef)}
			repo.jobs[job.BatchID] = job
			repo.items[job.BatchID] = []CreateBatchImageItemParams{{JobID: job.BatchID, CustomID: "art", Status: BatchImageItemStatusPending}}
			line, err := batchImageOpenAISuccessLine("art", &OpenAIImageBatchItemResult{Base64Data: base64.StdEncoding.EncodeToString(raw), MimeType: mime})
			require.NoError(t, err)
			_, err = repo.SaveBatchImageCheckpoint(ctx, job.BatchID, "art", BatchImageCheckpointSource, BatchImageResultCheckpoint{Data: line, MimeType: "application/x-ndjson"})
			require.NoError(t, err)
			indexer := &BatchImageResultIndexer{Repo: repo, Config: cfg, UpscaleStore: store}
			result, err := indexer.Index(ctx, job, nil, nil)
			require.NoError(t, err)
			require.Equal(t, 1, result.SuccessCount)
			ext := batchImageFileExtension(mime)
			key, err := batchImageUpscaleObjectKey(cfg, job.BatchID, "art", 0, ext)
			require.NoError(t, err)
			require.Equal(t, []string{key}, store.puts)
			require.Equal(t, raw, store.objects[key].data)
			require.Equal(t, mime, store.objects[key].contentType)
			keys, err := batchImageUpscaleRecoveryKeys(cfg, job.BatchID, []string{"art"})
			require.NoError(t, err)
			require.Contains(t, keys, key)

			svc, downloads, _, objects := newTestBatchImageUpscaledDownloadService()
			completed := downloads.jobs["imgbatch_download"]
			completed.Provider, completed.ImageSize = BatchImageProviderOpenAI, "1K"
			completed.ProviderOutputRef = batchImageStringPtr(BatchImageDirectCheckpointRef)
			item := repo.items[job.BatchID][0]
			item.JobID = completed.BatchID
			downloads.items[completed.BatchID] = []CreateBatchImageItemParams{item}
			downloadKey, err := batchImageUpscaleObjectKey(svc.Config, completed.BatchID, "art", 0, ext)
			require.NoError(t, err)
			objects.setObject(downloadKey, mime, raw)
			stream, err := svc.OpenItemContent(ctx, testBatchImageOwner(), completed.BatchID, "art", 0)
			require.NoError(t, err)
			got, err := io.ReadAll(stream.Reader)
			require.NoError(t, err)
			require.NoError(t, stream.Reader.Close())
			require.Equal(t, raw, got)
			require.Equal(t, mime, stream.ContentType)
			require.Equal(t, "art."+ext, stream.Filename)
			if ext == "svg" {
				link, err := svc.PresignItemContent(ctx, testBatchImageOwner(), completed.BatchID, "art", 0, nil)
				require.NoError(t, err)
				require.False(t, link.Direct)
			}
			var buf bytes.Buffer
			_, err = svc.StreamZip(ctx, testBatchImageOwner(), completed.BatchID, BatchImageZipOptions{}, &buf)
			require.NoError(t, err)
			zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
			require.NoError(t, err)
			file, err := zr.Open("images/art." + ext)
			require.NoError(t, err)
			got, err = io.ReadAll(file)
			require.NoError(t, err)
			require.NoError(t, file.Close())
			require.Equal(t, raw, got)
		})
	}
}

func TestBatchImageWideSourcesUpscale(t *testing.T) {
	for _, dims := range [][2]int{{1280, 720}, {720, 1280}, {1344, 576}} {
		w, h, _, err := validateUpscaleSource(batchImageUpscaleTestPNG(dims[0], dims[1]))
		require.NoError(t, err)
		for size, want := range map[string]int{"2K": 2, "4K": 4} {
			scale, required := imageUpscaleScaleForDimensions(size, w, h)
			require.True(t, required)
			require.Equal(t, want, scale)
		}
	}
}

func TestBatchImageDownloadAndCleanup_DirectCheckpoints_1KContract(t *testing.T) {
	ctx := context.Background()
	png1 := batchImageUpscaleTestPNG(16, 16)
	png2 := batchImageUpscaleTestPNG(24, 24)

	svc, repo, _, store := newTestBatchImageUpscaledDownloadService()
	job := repo.jobs["imgbatch_download"]
	job.Provider = BatchImageProviderOpenAI
	job.ImageSize = ImageBillingSize1K
	job.ProviderOutputRef = batchImageStringPtr(BatchImageDirectCheckpointRef)
	now := time.Now()
	job.FinishedAt = &now

	marker := batchImageUpscaleMarker
	mime := "image/png"
	ext := "png"
	size1 := int64(len(png1))
	size2 := int64(len(png2))
	repo.items[job.BatchID] = []CreateBatchImageItemParams{
		{
			JobID: job.BatchID, CustomID: "first", Status: BatchImageItemStatusSuccess,
			ProviderSourceObject: &marker, SourceByteLength: &size1, MimeType: &mime, FileExtension: &ext, ImageCount: 1,
		},
		{
			JobID: job.BatchID, CustomID: "second", Status: BatchImageItemStatusSuccess,
			ProviderSourceObject: &marker, SourceByteLength: &size2, MimeType: &mime, FileExtension: &ext, ImageCount: 1,
		},
	}

	key1, err := batchImageUpscaleObjectKey(svc.Config, job.BatchID, "first", 0, ext)
	require.NoError(t, err)
	key2, err := batchImageUpscaleObjectKey(svc.Config, job.BatchID, "second", 0, ext)
	require.NoError(t, err)
	store.setObject(key1, mime, png1)
	store.setObject(key2, mime, png2)

	// 1) OpenItemContent streams raw PNG with exact ContentLength.
	stream, err := svc.OpenItemContent(ctx, testBatchImageOwner(), job.BatchID, "first", 0)
	require.NoError(t, err)
	got1, err := io.ReadAll(stream.Reader)
	require.NoError(t, err)
	require.NoError(t, stream.Reader.Close())
	require.Equal(t, png1, got1)
	require.NotNil(t, stream.ContentLength)
	require.EqualValues(t, len(png1), *stream.ContentLength)

	// 2) StreamZip packs 1K direct-checkpoint items from per-item COS objects without calling OpenResult.
	var zipBuf bytes.Buffer
	_, err = svc.StreamZip(ctx, testBatchImageOwner(), job.BatchID, BatchImageZipOptions{}, &zipBuf)
	require.NoError(t, err)

	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	require.NoError(t, err)
	zipFiles := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		rc, openErr := f.Open()
		require.NoError(t, openErr)
		data, readErr := io.ReadAll(rc)
		require.NoError(t, readErr)
		require.NoError(t, rc.Close())
		zipFiles[f.Name] = data
	}
	require.Equal(t, png1, zipFiles["images/first.png"])
	require.Equal(t, png2, zipFiles["images/second.png"])
	require.Contains(t, zipFiles, "manifest.json")
	var manifest map[string]any
	require.NoError(t, json.Unmarshal(zipFiles["manifest.json"], &manifest))
	require.Equal(t, job.BatchID, manifest["batch_id"])

	// 3) DeleteOutputsForOwner on 1K direct-checkpoint job succeeds immediately (NOT blocked by 5-min upscale grace)
	//    and deletes every per-item COS object via DeliveryStore.
	provider := &publicBatchImageProvider{name: BatchImageProviderOpenAI}
	registry := NewBatchImageProviderRegistry(provider)
	cleanupStore := newDirectTestCOSStore("cos.example")
	require.NoError(t, cleanupStore.Put(ctx, key1, mime, bytes.NewReader(png1), int64(len(png1))))
	require.NoError(t, cleanupStore.Put(ctx, key2, mime, bytes.NewReader(png2), int64(len(png2))))
	accountID := int64(1)
	job.AccountID = &accountID
	cleanupSvc := &BatchImageCleanupService{
		Repo:             repo,
		ProviderRegistry: registry,
		AccountResolver: &fakeBatchImageAccountResolver{
			account: &Account{ID: accountID, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true},
		},
		DeliveryStore: cleanupStore,
		Config:        svc.Config,
	}

	dto, err := cleanupSvc.DeleteOutputsForOwner(ctx, testBatchImageOwner(), job.BatchID)
	require.NoError(t, err)
	require.Equal(t, "output_deleted", dto.Status)
	require.NotNil(t, dto.OutputDeletedAt)

	exists1, err := cleanupStore.Exists(ctx, key1)
	require.NoError(t, err)
	exists2, err := cleanupStore.Exists(ctx, key2)
	require.NoError(t, err)
	require.False(t, exists1, "per-item 1K COS object 1 must be deleted")
	require.False(t, exists2, "per-item 1K COS object 2 must be deleted")
}

func TestOpenAIImagesBatchProvider_DirectCheckpoints_BlueGreenOutputAndSwitchAndCancelState(t *testing.T) {
	ctx := context.Background()
	pngB64 := base64.StdEncoding.EncodeToString(batchImageUpscaleTestPNG(16, 16))

	t.Run("reuses already-combined results.jsonl during blue-green handoff without calling upstream", func(t *testing.T) {
		store := newFakeOpenAIImageBatchStore()
		checkpoints := newBatchImageCheckpointMemory()
		exec := &concurrentTestOpenAIExecutor{pngBase64: pngB64}
		provider := NewOpenAIImagesBatchProvider(store, exec, testOpenAIImageBatchObjectPrefix)
		provider.checkpoints = checkpoints
		provider.config = newDirectTestConfig("")
		account := &Account{ID: 249, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 4}
		job := &BatchImageJob{
			BatchID: "imgbatch_bg_existing_output", Provider: BatchImageProviderOpenAI,
			Model: "gpt-image-2.6-sunburst", ImageSize: ImageBillingSize1K, ItemCount: 2,
		}
		submitRes, err := provider.Submit(ctx, job, account, BatchImageInput{
			BatchID: job.BatchID, Model: job.Model, ImageSize: job.ImageSize,
			Items: []BatchImageInputItem{
				{CustomID: "i1", Prompt: "p1"},
				{CustomID: "i2", Prompt: "p2"},
			},
		})
		require.NoError(t, err)
		job.ProviderJobName = &submitRes.ProviderJobName
		job.ProviderInputRef = &submitRes.ProviderInputRef

		// Simulate previous release having already combined results.jsonl and deleted attempt markers.
		outputKey := provider.outputKey(job.BatchID)
		combined := append(batchImageUpscaleTestResultLine("i1", batchImageUpscaleTestPNG(16, 16)), '\n')
		combined = append(combined, batchImageOpenAIFailureLine("i2", "PROVIDER_ITEM_FAILED", "failed previously")...)
		combined = append(combined, '\n')
		require.NoError(t, store.Put(ctx, outputKey, "application/x-ndjson", bytes.NewReader(combined), int64(len(combined))))

		st, err := provider.Advance(ctx, job, account)
		require.NoError(t, err)
		require.Equal(t, BatchProviderStateSucceeded, st.InternalState)
		require.Equal(t, outputKey, st.ProviderOutputRef)
		require.Empty(t, exec.calls, "must not re-invoke upstream when legacy results.jsonl already exists")
	})

	t.Run("disabling DirectCheckpointDelivery falls back to legacy per-item advance", func(t *testing.T) {
		store := newFakeOpenAIImageBatchStore()
		checkpoints := newBatchImageCheckpointMemory()
		exec := &concurrentTestOpenAIExecutor{pngBase64: pngB64}
		provider := NewOpenAIImagesBatchProvider(store, exec, testOpenAIImageBatchObjectPrefix)
		provider.checkpoints = checkpoints
		cfg := newDirectTestConfig("")
		cfg.BatchImage.DirectCheckpointDelivery = false
		provider.config = cfg
		account := &Account{ID: 249, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 4}
		job := &BatchImageJob{
			BatchID: "imgbatch_switch_off", Provider: BatchImageProviderOpenAI,
			Model: "gpt-image-2.6-sunburst", ImageSize: ImageBillingSize1K, ItemCount: 2,
		}
		submitRes, err := provider.Submit(ctx, job, account, BatchImageInput{
			BatchID: job.BatchID, Model: job.Model, ImageSize: job.ImageSize,
			Items: []BatchImageInputItem{
				{CustomID: "s1", Prompt: "p1"},
				{CustomID: "s2", Prompt: "p2"},
			},
		})
		require.NoError(t, err)
		job.ProviderJobName = &submitRes.ProviderJobName
		job.ProviderInputRef = &submitRes.ProviderInputRef

		st, err := provider.Advance(ctx, job, account)
		require.NoError(t, err)
		require.Equal(t, BatchProviderStateRunning, st.InternalState, "legacy path advances one item per call")
		require.Len(t, exec.calls, 1)
	})

	t.Run("mid-advance cancellation with zero staged results returns CANCELLED instead of COMPLETED", func(t *testing.T) {
		store := newFakeOpenAIImageBatchStore()
		checkpoints := newBatchImageCheckpointMemory()
		var provider *OpenAIImagesBatchProvider
		var job *BatchImageJob
		account := &Account{ID: 249, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1}
		exec := &fakeOpenAIImageBatchExecutor{
			beforeHook: func() {
				// Cancel right as the first item prepares to call upstream, before any result is staged.
				_ = provider.Cancel(ctx, job, account)
			},
		}
		provider = NewOpenAIImagesBatchProvider(store, exec, testOpenAIImageBatchObjectPrefix)
		provider.checkpoints = checkpoints
		provider.config = newDirectTestConfig("")
		job = &BatchImageJob{
			BatchID: "imgbatch_mid_cancel_zero_staged", Provider: BatchImageProviderOpenAI,
			Model: "gpt-image-2.6-sunburst", ImageSize: ImageBillingSize1K, ItemCount: 2,
		}
		submitRes, err := provider.Submit(ctx, job, account, BatchImageInput{
			BatchID: job.BatchID, Model: job.Model, ImageSize: job.ImageSize,
			Items: []BatchImageInputItem{
				{CustomID: "c1", Prompt: "p1"},
				{CustomID: "c2", Prompt: "p2"},
			},
		})
		require.NoError(t, err)
		job.ProviderJobName = &submitRes.ProviderJobName
		job.ProviderInputRef = &submitRes.ProviderInputRef

		// Force cancel cache to refresh inside beforeUpstream by placing cancel marker right before Execute runs.
		require.NoError(t, provider.Cancel(ctx, job, account))
		st, err := provider.Advance(ctx, job, account)
		require.NoError(t, err)
		require.Equal(t, BatchProviderStateCancelled, st.InternalState)
		require.Zero(t, exec.upstreamStarts)
	})
}

type slowWaveRepo struct {
	*checkpointIndexerRepo
	release chan struct{}
	saved   chan struct{}
}

func (r *slowWaveRepo) GetBatchImageCheckpoint(ctx context.Context, batchID, id, stage string) (*BatchImageResultCheckpoint, error) {
	if id == "a" && stage == BatchImageCheckpointFinal {
		select {
		case <-r.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return r.checkpointIndexerRepo.GetBatchImageCheckpoint(ctx, batchID, id, stage)
}

func (r *slowWaveRepo) SaveBatchImageCheckpoint(ctx context.Context, batchID, id, stage string, cp BatchImageResultCheckpoint) (bool, error) {
	created, err := r.checkpointIndexerRepo.SaveBatchImageCheckpoint(ctx, batchID, id, stage, cp)
	if created && id == "b" && stage == BatchImageCheckpointFinal {
		close(r.saved)
	}
	return created, err
}

func TestBatchImageDirectWavePersistsBeforeSlowSibling(t *testing.T) {
	mini := newBatchImageUpscaleTestAPI()
	t.Cleanup(mini.Close)
	cfg, upscaler := newBatchImageUpscaleTestService(mini.URL(), "batch-image/test")
	upscaler.slots = make(chan struct{}, 2)
	repo := &slowWaveRepo{&checkpointIndexerRepo{newFakeBatchImageRepository(), newBatchImageCheckpointMemory()}, make(chan struct{}), make(chan struct{})}
	job := &BatchImageJob{BatchID: "imgbatch_early", Status: BatchImageJobStatusIndexing, ImageSize: "2K", ItemCount: 2, Provider: BatchImageProviderOpenAI, ProviderOutputRef: batchImageStringPtr(BatchImageDirectCheckpointRef)}
	repo.jobs[job.BatchID] = job
	for _, id := range []string{"a", "b"} {
		repo.items[job.BatchID] = append(repo.items[job.BatchID], CreateBatchImageItemParams{CustomID: id, Status: BatchImageItemStatusPending})
		_, err := repo.SaveBatchImageCheckpoint(t.Context(), job.BatchID, id, BatchImageCheckpointSource, BatchImageResultCheckpoint{Data: batchImageUpscaleTestResultLine(id, batchImageUpscaleTestPNG(16, 16))})
		require.NoError(t, err)
	}
	i := &BatchImageResultIndexer{Repo: repo, Config: cfg, Upscaler: upscaler, UpscaleStore: newBatchImageUpscaleTestStore()}
	done := make(chan error, 1)
	go func() {
		_, err := i.Index(t.Context(), job, nil, nil)
		done <- err
	}()
	select {
	case <-repo.saved:
		cp, err := repo.GetBatchImageCheckpoint(t.Context(), job.BatchID, "b", BatchImageCheckpointFinal)
		require.NoError(t, err)
		require.NotNil(t, cp)
		require.Len(t, mini.SubmittedScales(), 1)
	case <-time.After(5 * time.Second):
		t.Error("paid item waited for the slow sibling")
	}
	close(repo.release)
	require.NoError(t, <-done)
	require.Len(t, mini.SubmittedScales(), 2)
}

type waveReadFailureRepo struct {
	*checkpointIndexerRepo
	fail bool
}

func (r *waveReadFailureRepo) GetBatchImageCheckpoint(ctx context.Context, batchID, id, stage string) (*BatchImageResultCheckpoint, error) {
	if r.fail && id == "a" && stage == BatchImageCheckpointSource {
		return nil, errors.New("source unavailable")
	}
	return r.checkpointIndexerRepo.GetBatchImageCheckpoint(ctx, batchID, id, stage)
}

func TestBatchImageDirectWaveRetainsLaterPaidResult(t *testing.T) {
	mini := newBatchImageUpscaleTestAPI()
	t.Cleanup(mini.Close)
	cfg, upscaler := newBatchImageUpscaleTestService(mini.URL(), "batch-image/test")
	upscaler.slots = make(chan struct{}, 2)
	require.Equal(t, 2, upscaler.batchUpscaleConcurrency())
	repo := &waveReadFailureRepo{&checkpointIndexerRepo{newFakeBatchImageRepository(), newBatchImageCheckpointMemory()}, true}
	job := &BatchImageJob{BatchID: "imgbatch_wave", Status: BatchImageJobStatusIndexing, ImageSize: "2K", ItemCount: 2, Provider: BatchImageProviderOpenAI, ProviderOutputRef: batchImageStringPtr(BatchImageDirectCheckpointRef)}
	repo.jobs[job.BatchID] = job
	for _, id := range []string{"a", "b"} {
		repo.items[job.BatchID] = append(repo.items[job.BatchID], CreateBatchImageItemParams{CustomID: id, Status: BatchImageItemStatusPending})
		_, err := repo.SaveBatchImageCheckpoint(t.Context(), job.BatchID, id, BatchImageCheckpointSource, BatchImageResultCheckpoint{Data: batchImageUpscaleTestResultLine(id, batchImageUpscaleTestPNG(16, 16))})
		require.NoError(t, err)
	}
	i := &BatchImageResultIndexer{Repo: repo, Config: cfg, Upscaler: upscaler, UpscaleStore: newBatchImageUpscaleTestStore()}
	_, err := i.Index(t.Context(), job, nil, nil)
	require.ErrorContains(t, err, "PROVIDER_RESULT_CHECKPOINT_READ_FAILED")
	cp, err := repo.GetBatchImageCheckpoint(t.Context(), job.BatchID, "b", BatchImageCheckpointFinal)
	require.NoError(t, err)
	require.NotNil(t, cp)
	require.NotEmpty(t, cp.Data)
	require.Len(t, mini.SubmittedScales(), 1)
	repo.fail = false
	result, err := i.Index(t.Context(), job, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 2, result.SuccessCount)
	require.Len(t, mini.SubmittedScales(), 2, "the later paid item must not be generated twice")
}

func TestBatchImageDirectCheckpointRejectsWrongCustomID(t *testing.T) {
	store := newBatchImageCheckpointMemory()
	job := &BatchImageJob{BatchID: "imgbatch_mismatch"}
	_, err := store.SaveBatchImageCheckpoint(t.Context(), job.BatchID, "expected", BatchImageCheckpointSource, BatchImageResultCheckpoint{Data: batchImageUpscaleTestResultLine("another", batchImageUpscaleTestPNG(16, 16))})
	require.NoError(t, err)
	i := &BatchImageResultIndexer{}
	item := i.prepareDirectCheckpointItem(t.Context(), t.Context(), job, "expected", true, batchImageUpscaleDelivery{checkpoints: store}, nil)
	require.True(t, item.failed)
	require.Equal(t, "INVALID_RESULT_LINE", item.errorCode)
	require.Nil(t, item.checkpoint)
}

func TestBatchImageResultIndexer_DirectCheckpoints_2KUpscaleRespectsConcurrencyAndCheckpointRace(t *testing.T) {
	ctx := context.Background()
	src1 := batchImageUpscaleTestPNG(16, 16)
	src2 := batchImageUpscaleTestPNG(16, 16)
	upscaledCandidate := batchImageUpscaleTestPNG(32, 32)
	upscaledWinner := batchImageUpscaleTestPNG(32, 32)
	// Make winner bytes distinct from candidate bytes while still a valid 32x32 PNG.
	upscaledWinner = append(bytes.Clone(upscaledWinner), 0x00) // trailing byte after IEND does not alter PNG header

	cfg, upscaler := newBatchImageUpscaleTestService("https://mini.example", "sub2-batch-image/test")
	cfg.BatchImage.DeliveryEnabled = true
	cfg.BatchImage.DirectCheckpointDelivery = true
	cfg.BatchImage.ShanghaiDeliveryURL = "http://100.64.0.3:18486"
	cfg.BatchImage.ShanghaiDeliveryAllUsers = true
	// Single-slot Mini (CentralDispatchEnabled=false, MaxConcurrent=1) must run serialized (max concurrency 1).
	upscaler.cfg.CentralDispatchEnabled = false
	upscaler.cfg.MaxConcurrent = 1

	var inFlight, maxInFlight atomic.Int32
	upscaler.httpClient = &http.Client{Transport: shanghaiTestTransport(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch {
		case r.URL.Path == "/health":
			_, _ = io.WriteString(w, `{"comfy_up":true}`)
		case r.URL.Path == "/v1/upscale":
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(25 * time.Millisecond)
			inFlight.Add(-1)
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"job":{"id":"job-1"}}`)
		case r.URL.Path == "/v1/jobs/job-1":
			_, _ = io.WriteString(w, `{"job":{"state":"completed","result_ready":true}}`)
		case r.URL.Path == "/v1/jobs/job-1/result":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(upscaledCandidate)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
		return w.Result(), nil
	})}

	store := newDirectTestCOSStore("cos.example")
	cosMock := newMultiKeyShanghaiCOS()
	spoolRoot := t.TempDir()
	spool := &shanghaidelivery.Server{
		Root:         spoolRoot,
		Controller:   netip.MustParseAddr("100.64.0.2"),
		COSHost:      store.signedHost,
		ObjectPrefix: cfg.BatchImage.DeliveryCOSPrefix,
		IngressURL:   "https://studio.test.ts.net:18488",
		HTTP:         &http.Client{Transport: shanghaiTestTransport(cosMock.handle)},
	}
	previousHTTP := batchImageShanghaiHTTP
	batchImageShanghaiHTTP = &http.Client{Transport: shanghaiTestTransport(func(r *http.Request) (*http.Response, error) {
		r.RemoteAddr = "100.64.0.2:5000"
		w := httptest.NewRecorder()
		spool.Control().ServeHTTP(w, r)
		return w.Result(), nil
	})}
	t.Cleanup(func() { batchImageShanghaiHTTP = previousHTTP })

	baseRepo := &checkpointIndexerRepo{newFakeBatchImageRepository(), newBatchImageCheckpointMemory()}
	// Simulate concurrent writer winning the final checkpoint save for item "up-2" right before persistCheckpoint.
	raceRepo := &racyFinalCheckpointRepo{
		checkpointIndexerRepo: baseRepo,
		raceCustomID:          "up-2",
		winner: &BatchImageResultCheckpoint{
			Data:     upscaledWinner,
			MimeType: "image/png",
			Width:    32,
			Height:   32,
		},
	}

	job := &BatchImageJob{
		BatchID: "imgbatch_direct_2k", UserID: 1, Provider: BatchImageProviderOpenAI,
		Model: "gpt-image-2.6-sunburst", ImageSize: ImageBillingSize2K, ItemCount: 2,
		Status: BatchImageJobStatusIndexing, ProviderOutputRef: batchImageStringPtr(BatchImageDirectCheckpointRef),
	}
	baseRepo.jobs[job.BatchID] = job
	baseRepo.items[job.BatchID] = []CreateBatchImageItemParams{
		{JobID: job.BatchID, CustomID: "up-1", Status: BatchImageItemStatusPending},
		{JobID: job.BatchID, CustomID: "up-2", Status: BatchImageItemStatusPending},
	}
	_, err := baseRepo.SaveBatchImageCheckpoint(ctx, job.BatchID, "up-1", BatchImageCheckpointSource, BatchImageResultCheckpoint{
		Data: batchImageUpscaleTestResultLine("up-1", src1), MimeType: "application/x-ndjson",
	})
	require.NoError(t, err)
	_, err = baseRepo.SaveBatchImageCheckpoint(ctx, job.BatchID, "up-2", BatchImageCheckpointSource, BatchImageResultCheckpoint{
		Data: batchImageUpscaleTestResultLine("up-2", src2), MimeType: "application/x-ndjson",
	})
	require.NoError(t, err)

	indexer := &BatchImageResultIndexer{Repo: raceRepo, Config: cfg, Upscaler: upscaler, UpscaleStore: store}
	res, err := indexer.Index(ctx, job, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 2, res.SuccessCount)
	require.EqualValues(t, 1, maxInFlight.Load(), "single-slot Mini must stay strictly serialized")

	// Both items published via Shanghai using their authoritative DB checkpoint bytes
	// (up-1 uses candidate bytes; up-2 uses the concurrent winner bytes after race).
	key1, err := batchImageUpscaleObjectKey(cfg, job.BatchID, "up-1", 0, "png")
	require.NoError(t, err)
	key2, err := batchImageUpscaleObjectKey(cfg, job.BatchID, "up-2", 0, "png")
	require.NoError(t, err)
	require.Equal(t, upscaledCandidate, cosMock.objects[key1])
	require.Equal(t, upscaledWinner, cosMock.objects[key2], "COS bytes must match authoritative DB checkpoint after write race")
	require.Empty(t, store.puts, "both 2K items should publish through Shanghai jumpbox")

	// Zero leftover slots on Shanghai disk even after race discard.
	remainingFiles := 0
	require.NoError(t, filepath.WalkDir(spoolRoot, func(_ string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			remainingFiles++
		}
		return nil
	}))
	require.Zero(t, remainingFiles)
}

type racyFinalCheckpointRepo struct {
	*checkpointIndexerRepo
	raceCustomID string
	winner       *BatchImageResultCheckpoint
}

func (r *racyFinalCheckpointRepo) SaveBatchImageCheckpoint(
	ctx context.Context,
	batchID, customID, kind string,
	cp BatchImageResultCheckpoint,
) (bool, error) {
	if kind == BatchImageCheckpointFinal && customID == r.raceCustomID {
		_, err := r.checkpointIndexerRepo.SaveBatchImageCheckpoint(ctx, batchID, customID, kind, *r.winner)
		return false, err
	}
	return r.checkpointIndexerRepo.SaveBatchImageCheckpoint(ctx, batchID, customID, kind, cp)
}

func TestBatchImageProviderProcessor_DirectCheckpoints_CompletesAfterAccountDeleted(t *testing.T) {
	ctx := context.Background()
	cfg := newDirectTestConfig("")
	store := newDirectTestCOSStore("cos.example")
	repo := &checkpointIndexerRepo{newFakeBatchImageRepository(), newBatchImageCheckpointMemory()}
	deletedAccountID := int64(251)
	job := &BatchImageJob{
		BatchID: "imgbatch_account_deleted_direct", UserID: 1, AccountID: &deletedAccountID,
		Provider: BatchImageProviderOpenAI, Model: "gpt-image-2", ImageSize: ImageBillingSize1K,
		ItemCount: 1, Status: BatchImageJobStatusIndexing,
		ProviderOutputRef: batchImageStringPtr(BatchImageDirectCheckpointRef),
	}
	repo.jobs[job.BatchID] = job
	repo.items[job.BatchID] = []CreateBatchImageItemParams{
		{JobID: job.BatchID, CustomID: "only", Status: BatchImageItemStatusPending},
	}
	_, err := repo.SaveBatchImageCheckpoint(ctx, job.BatchID, "only", BatchImageCheckpointSource, BatchImageResultCheckpoint{
		Data: batchImageUpscaleTestResultLine("only", batchImageUpscaleTestPNG(16, 16)), MimeType: "application/x-ndjson",
	})
	require.NoError(t, err)

	proc := &BatchImageProviderProcessor{
		Repo:             repo,
		ProviderRegistry: NewBatchImageProviderRegistry(&publicBatchImageProvider{name: BatchImageProviderOpenAI}),
		AccountResolver:  &fakeBatchImageAccountResolver{err: ErrAccountNotFound},
		Indexer:          &BatchImageResultIndexer{Repo: repo, Config: cfg, UpscaleStore: store},
	}

	res, err := proc.Process(ctx, job.BatchID)
	require.NoError(t, err)
	require.False(t, res.Terminal)
	require.Equal(t, BatchImageJobStatusSettling, repo.jobs[job.BatchID].Status)
	require.Len(t, store.puts, 1)
}

func TestOpenAIImagesBatchProvider_DirectCheckpoints_PropagatesFallbackGroupID(t *testing.T) {
	ctx := context.Background()
	store := newFakeOpenAIImageBatchStore()
	cpStore := newBatchImageCheckpointMemory()
	png := batchImageUpscaleTestPNG(16, 16)

	var (
		mu       sync.Mutex
		groupIDs []int64
	)
	exec := batchImageTestExecute(func(_ context.Context, _ *Account, req OpenAIImageBatchItemRequest, before func() error) (*OpenAIImageBatchItemResult, error) {
		if before != nil {
			if err := before(); err != nil {
				return nil, err
			}
		}
		mu.Lock()
		if req.GroupID != nil {
			groupIDs = append(groupIDs, *req.GroupID)
		} else {
			groupIDs = append(groupIDs, 0)
		}
		mu.Unlock()
		return &OpenAIImageBatchItemResult{Base64Data: base64.StdEncoding.EncodeToString(png), MimeType: "image/png"}, nil
	})

	provider := NewOpenAIImagesBatchProvider(store, exec, testOpenAIImageBatchObjectPrefix)
	provider.checkpoints = cpStore
	provider.config = newDirectTestConfig("")

	studioGroupID := int64(45)
	account := &Account{ID: 251, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 4}
	job := &BatchImageJob{
		BatchID:       "imgbatch_direct_group_id",
		Provider:      BatchImageProviderOpenAI,
		Model:         "gpt-image-2.6-flare",
		ImageSize:     ImageBillingSize1K,
		ItemCount:     2,
		StudioGroupID: &studioGroupID,
	}
	input := BatchImageInput{
		BatchID:          job.BatchID,
		Model:            job.Model,
		ResponseMimeType: "image/png",
		AspectRatio:      "1:1",
		ImageSize:        ImageBillingSize1K,
		Items: []BatchImageInputItem{
			{CustomID: "item-1", Prompt: "cat"},
			{CustomID: "item-2", Prompt: "dog"},
		},
	}
	accepted, err := provider.Submit(ctx, job, account, input)
	require.NoError(t, err)
	job.ProviderJobName = &accepted.ProviderJobName
	job.ProviderInputRef = &accepted.ProviderInputRef

	status, err := provider.Advance(ctx, job, account)
	require.NoError(t, err)
	require.Equal(t, BatchProviderStateSucceeded, status.InternalState)
	require.Equal(t, []int64{45, 45}, groupIDs)
}

func TestBatchImageShanghaiDirectCleanupOrder(t *testing.T) {
	for _, mode := range []string{"fallback", "intent failure", "stage failure", "abort", "ack failure"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			cfg := newDirectTestConfig("http://100.64.0.3:18486")
			store := newDirectTestCOSStore("cos.example")
			checkpoints := newBatchImageCheckpointMemory()
			checkpoints.failIntent = mode == "intent failure"
			d := batchImageUpscaleDelivery{checkpoints: checkpoints, store: store, config: cfg, writeFencer: noopBatchImageUpscaleWriteFencer{}}
			job := &BatchImageJob{BatchID: "imgbatch_direct_order", UserID: 1}
			key, err := batchImageUpscaleObjectKey(cfg, job.BatchID, "item", 0, "png")
			require.NoError(t, err)
			id := shanghaidelivery.SlotID(key)
			cp := &BatchImageResultCheckpoint{Data: batchImageUpscaleTestPNG(24, 32), MimeType: "image/png", Width: 24, Height: 32}
			spool := &shanghaidelivery.Server{Root: t.TempDir(), Controller: netip.MustParseAddr("100.64.0.2"), COSHost: store.signedHost, ObjectPrefix: cfg.BatchImage.DeliveryCOSPrefix, HTTP: &http.Client{Transport: shanghaiTestTransport(newMultiKeyShanghaiCOS().handle)}}
			old := batchImageShanghaiHTTP
			defer func() { batchImageShanghaiHTTP = old }()
			calls, cancels := 0, 0
			batchImageShanghaiHTTP = &http.Client{Transport: cleanupRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				task, tracked := checkpoints.tasks[id]
				require.True(t, tracked, "intent must exist before any Shanghai I/O")
				require.Equal(t, shanghaiStaged, task.State)
				require.Equal(t, key, task.ObjectKey)
				require.Equal(t, "item", task.CustomID)
				if strings.HasSuffix(r.URL.Path, "/data") && mode == "stage failure" {
					return cleanupReply(503, "")
				}
				if strings.HasSuffix(r.URL.Path, "/publish") && mode == "fallback" {
					return cleanupReply(502, "")
				}
				if r.Method == "DELETE" {
					require.Equal(t, "ack failure", mode)
					return cleanupReply(503, "")
				}
				if strings.HasSuffix(r.URL.Path, "/cancel") {
					cancels++
					raw, err := io.ReadAll(r.Body)
					require.NoError(t, err)
					r.Body = io.NopCloser(bytes.NewReader(raw))
					var req shanghaidelivery.CancelSlot
					require.NoError(t, json.Unmarshal(raw, &req))
					require.NotEmpty(t, req.ExpectedSHA256)
					require.EqualValues(t, len(cp.Data), req.ExpectedBytes)
					switch mode {
					case "fallback":
						require.Equal(t, shanghaidelivery.CancelFallbackVerified, req.Reason)
						require.NotEmpty(t, req.HeadURL)
						require.Equal(t, cp.Data, store.objects[key].data, "fallback must commit before cancel")
					case "stage failure":
						require.Equal(t, shanghaidelivery.CancelStageFailed, req.Reason)
					case "abort":
						require.Equal(t, shanghaidelivery.CancelBatchAborted, req.Reason)
					default:
						t.Fatalf("unexpected cancel for %s", mode)
					}
				}
				r.RemoteAddr = "100.64.0.2:5000"
				w := httptest.NewRecorder()
				spool.Control().ServeHTTP(w, r)
				return w.Result(), nil
			})}
			slot, img, err := d.stageDirectToShanghai(ctx, job.BatchID, "item", key, cp)
			switch mode {
			case "intent failure":
				require.Error(t, err)
				require.Zero(t, calls)
				return
			case "stage failure":
				require.Error(t, err)
			case "abort":
				require.NoError(t, err)
				d.cleanDirectSlot(ctx, slot, shanghaidelivery.CancelBatchAborted)
			default:
				require.NoError(t, err)
				_, err = d.publishDirectPreparedItem(ctx, job, &directCheckpointPreparedItem{customID: "item", checkpoint: cp, objectKey: key, shanghaiSlot: slot, shanghaiImage: img})
				require.NoError(t, err)
			}
			if mode == "ack failure" {
				require.Equal(t, shanghaiAckPending, checkpoints.tasks[id].State)
				require.Positive(t, checkpoints.delay)
			} else {
				require.Equal(t, 1, cancels)
				require.Empty(t, checkpoints.tasks)
				require.NoDirExists(t, filepath.Join(spool.Root, id))
			}
		})
	}
}

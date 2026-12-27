package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type archivePollFixture struct {
	UsageBillingRepository
	GoodPutVideoJobRepository
	ConcurrencyCache
	AccountRepository
	HTTPUpstream
	MediaCloudStore
	account           Account
	job               DurableVideoJob
	released, settled atomic.Int32
	opened            chan context.Context
	finish            chan struct{}
	finished          chan error
	saved             chan VideoStudioArchiveMetadata
}

func (f *archivePollFixture) GetByID(context.Context, int64) (*Account, error) {
	return &f.account, nil
}
func (f *archivePollFixture) AcquireAccountSlot(context.Context, int64, int, string) (bool, error) {
	return true, nil
}
func (f *archivePollFixture) ReleaseAccountSlot(context.Context, int64, string) error {
	f.released.Add(1)
	return nil
}
func (f *archivePollFixture) ClaimVideoJob(context.Context) (*DurableVideoJob, error) {
	return &f.job, nil
}
func (f *archivePollFixture) CompleteGoodPutVideoJob(context.Context, string, int) (bool, error) {
	f.settled.Add(1)
	return true, nil
}
func (f *archivePollFixture) ReviewGoodPutVideoJob(context.Context, string, string) (bool, error) {
	return false, nil
}
func (f *archivePollFixture) FinishVideoJob(context.Context, string, string) (bool, error) {
	f.settled.Add(1)
	return true, nil
}
func (f *archivePollFixture) MuseStudioVideoJobs() DurableVideoJobRepository {
	if f.job.Model == MuseVideoModel {
		return f
	}
	return nil
}

type archiveWorkBuddyRepo struct {
	WorkBuddyVideoJobRepository
	f *archivePollFixture
}

func (r archiveWorkBuddyRepo) ClaimVideoJob(ctx context.Context) (*DurableVideoJob, error) {
	return r.f.ClaimVideoJob(ctx)
}
func (r archiveWorkBuddyRepo) CompleteWorkBuddyVideoJob(ctx context.Context, id string, n int) (bool, error) {
	return r.f.CompleteGoodPutVideoJob(ctx, id, n)
}
func (f *archivePollFixture) WorkBuddyVideoJobs() WorkBuddyVideoJobRepository {
	if f.job.RelayOrigin != "" {
		return archiveWorkBuddyRepo{f: f}
	}
	return nil
}

func (f *archivePollFixture) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	if strings.HasSuffix(req.URL.Path, "/content") || strings.Contains(req.URL.Path, "/media/") {
		if f.released.Load() != 1 || f.settled.Load() != 1 {
			return nil, errors.New("download started before settlement and release")
		}
		f.opened <- req.Context()
		select {
		case <-req.Context().Done():
		case <-f.finish:
		}
		f.finished <- req.Context().Err()
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, ContentLength: 12, Body: io.NopCloser(strings.NewReader("0000ftypisom"))}, nil
	}
	body := fmt.Sprintf(`{"id":%q,"status":"completed","usage":{"duration_seconds":5,"output_video_duration":5},"data":[{"url":"https://example.org/signed"}],"result":{"filename":"0123456789abcdef0123456789abcdef.mp4"}}`, f.job.NativeID)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (f *archivePollFixture) UserMediaCloudPolicy(context.Context, int64) (MediaCloudPolicy, error) {
	return defaultMediaCloudPolicy(0), nil
}

func (f *archivePollFixture) SaveVideoStudioArchive(ctx context.Context, meta VideoStudioArchiveMetadata) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	f.saved <- meta
	return true, nil
}

type archiveTestCOS struct{ BatchImageUpscaleObjectStore }

func (archiveTestCOS) Put(ctx context.Context, _ string, _ string, body io.Reader, size int64) error {
	if _, err := io.CopyN(io.Discard, body, size); err != nil {
		return err
	}
	return ctx.Err()
}

func newArchivePollFixture(provider string) (*OpenAIGatewayService, *archivePollFixture) {
	const relay = "https://video-relay.example"
	f := &archivePollFixture{
		job:    DurableVideoJob{ID: "reserve", StudioRequestID: "studio", AccountID: 42, GroupID: 9, UserID: 2, Model: GoodPutH3Model, NativeID: "video_test", Seconds: 5, State: "pending", CreatedAt: time.Now()},
		opened: make(chan context.Context, 1), finish: make(chan struct{}), finished: make(chan error, 1),
		saved: make(chan VideoStudioArchiveMetadata, 1),
	}
	origin, nativeModel := goodPutVideoOrigin, GoodPutH3Model
	f.job.PublicID = GoodPutVideoTask{nativeID: f.job.NativeID}.ID()
	switch provider {
	case "WorkBuddy":
		origin, nativeModel = relay, workBuddyH3NativeModel
		f.job.RelayOrigin, f.job.NativeID, f.job.PublicID = relay, "42-WandVideo-abc", "wb-test"
	case "Muse":
		origin, nativeModel = "https://muse.example", MuseVideoModel
		f.job.Model, f.job.NativeID = MuseVideoModel, "task_0123456789abcdef0123"
		f.job.PublicID = "muse_" + f.job.NativeID
	}
	f.account = Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{
		"api_key": "test", "base_url": origin + "/v1", "model_mapping": map[string]any{f.job.Model: nativeModel},
	}}
	s := &OpenAIGatewayService{usageBillingRepo: f, accountRepo: f, concurrencyService: NewConcurrencyService(f), httpUpstream: f,
		cfg:        &config.Config{Gateway: config.GatewayConfig{WorkBuddyVideoBaseURL: relay}},
		mediaCloud: &MediaCloudService{store: f, objectStore: archiveTestCOS{}, sweepRunning: map[int64]bool{f.job.UserID: true}}}
	return s, f
}

func TestVideoStudioPosterReconciliationReleasesBeforeDownload(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, provider := range []string{"GoodPut", "WorkBuddy", "Muse"} {
		t.Run(provider, func(t *testing.T) {
			s, f := newArchivePollFixture(provider)
			q := s.newStudioArchiveQueue(1, 1)
			defer q.stop()
			poll := map[string]func(context.Context) *studioArchiveTask{"GoodPut": s.reconcileGoodPutVideo, "WorkBuddy": s.reconcileWorkBuddyVideo, "Muse": s.reconcileMuseStudioWallet}[provider]
			pass, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			returned := make(chan struct{})
			go func() { q.afterPoll(poll)(pass); close(returned) }()
			select {
			case <-returned:
			case <-time.After(2 * time.Second):
				t.Fatal("poll blocked on download")
			}
			cancel()
			require.EqualValues(t, 1, f.released.Load())
			require.EqualValues(t, 1, f.settled.Load())
			select {
			case download := <-f.opened:
				require.NoError(t, download.Err())
				deadline, ok := download.Deadline()
				require.True(t, ok)
				require.Greater(t, time.Until(deadline), time.Minute)
			case <-time.After(2 * time.Second):
				t.Fatal("download not started after slot release")
			}
			close(f.finish)
			require.NoError(t, <-f.finished)
			select {
			case meta := <-f.saved:
				require.Equal(t, f.job.StudioRequestID, meta.JobID)
				require.EqualValues(t, 12, meta.MediaSizeBytes)
				require.NotEmpty(t, meta.MediaObjectKey)
			case <-time.After(2 * time.Second):
				t.Fatal("archive not persisted after poll cancellation")
			}
		})
	}
}

func TestGoodPutArchiveCanRetryCommittedMeterReview(t *testing.T) {
	s, f := newArchivePollFixture("GoodPut")
	f.job.Seconds = 4 // Receipt reports five seconds and must stay under review.
	require.Nil(t, s.reconcileGoodPutVideo(t.Context()))
	f.job.State, f.job.ReviewReason = "review", GoodPutReviewUsageUnverified
	require.NotNil(t, s.reconcileGoodPutVideo(t.Context()))
	require.Zero(t, f.settled.Load())
	require.EqualValues(t, 2, f.released.Load())
}

func TestVideoStudioPosterBoundedQueueAndShutdown(t *testing.T) {
	s, f := newArchivePollFixture("GoodPut")
	q := s.newStudioArchiveQueue(1, 1)
	defer q.stop()
	task := s.reconcileGoodPutVideo(t.Context())
	require.NotNil(t, task)
	require.True(t, q.submit(task))
	select {
	case <-f.opened:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not start")
	}
	require.False(t, q.submit(task))
	other := s.newStudioArchiveQueue(1, 1)
	defer other.stop()
	require.False(t, other.submit(task))
	waiting := *task
	waiting.job.ID = "waiting"
	require.True(t, q.submit(&waiting))
	require.False(t, q.submit(&waiting))
	extra := waiting
	extra.job.ID = "full"
	result := make(chan bool, 1)
	go func() { result <- q.submit(&extra) }()
	select {
	case ok := <-result:
		require.False(t, ok)
	case <-time.After(time.Second):
		t.Fatal("full queue blocked submission")
	}
	q.stop()
	require.ErrorIs(t, <-f.finished, context.Canceled)
	require.False(t, q.submit(&extra))
	require.Empty(t, f.opened)
	for _, id := range []string{task.job.ID, waiting.job.ID, extra.job.ID} {
		_, pending := studioArchiveInFlight.Load(id)
		require.False(t, pending)
	}
	select {
	case <-q.done:
	default:
		t.Fatal("workers still running")
	}
}

func TestGoodPutStopDurableVideoJoinsArchive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f := newArchivePollFixture("GoodPut")
		s.startDurableVideoReconciliation()
		time.Sleep(3 * time.Second)
		synctest.Wait()
		s.stopDurableVideo()
		require.Len(t, f.opened, 1)
		require.Len(t, f.finished, 1)
		require.ErrorIs(t, <-f.finished, context.Canceled)
	})
}

type archiveBlockingCOS struct {
	BatchImageUpscaleObjectStore
	started chan struct{}
	stopped chan struct{}
}

func (c *archiveBlockingCOS) Put(ctx context.Context, _ string, _ string, _ io.Reader, _ int64) error {
	close(c.started)
	<-ctx.Done()
	close(c.stopped)
	return ctx.Err()
}

func TestVideoStudioPosterShutdownCancelsCOSStage(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // No external decoder is needed for a complete download.
	s, _ := newArchivePollFixture("GoodPut")
	cos := &archiveBlockingCOS{started: make(chan struct{}), stopped: make(chan struct{})}
	s.mediaCloud.objectStore = cos
	q := s.newStudioArchiveQueue(1, 1)
	defer q.stop()
	task := s.reconcileGoodPutVideo(t.Context())
	require.NotNil(t, task)
	task.source.open = func(context.Context) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: 12, Body: io.NopCloser(strings.NewReader("0000ftypisom"))}, nil
	}
	require.True(t, q.submit(task))
	select {
	case <-cos.started:
	case <-time.After(2 * time.Second):
		t.Fatal("upload not started")
	}
	q.stop()
	select {
	case <-cos.stopped:
	default:
		t.Fatal("upload outlived queue")
	}
}

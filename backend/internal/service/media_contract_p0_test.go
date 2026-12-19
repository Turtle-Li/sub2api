package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type stubMemAudioBlobStore struct {
	data map[string][]byte
}

func (s *stubMemAudioBlobStore) Put(_ context.Context, key, _ string, data []byte) error {
	if s.data == nil {
		s.data = make(map[string][]byte)
	}
	s.data[key] = append([]byte(nil), data...)
	return nil
}

func (s *stubMemAudioBlobStore) Open(_ context.Context, key string) (io.ReadCloser, int64, string, error) {
	b, ok := s.data[key]
	if !ok {
		return nil, 0, "", os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), "audio/wav", nil
}

func (s *stubMemAudioBlobStore) Delete(_ context.Context, key string) error {
	delete(s.data, key)
	return nil
}

func TestBGMStagingTakeABIndependentProbeAndDigest(t *testing.T) {
	blobs := &stubMemAudioBlobStore{}
	svc := NewAudioStudioService(newMemAudioAssetStore(), blobs, nil)

	wavA := buildTestPCM16WAV(48000, 2, 48000) // 1000ms measured WAV
	a := &CanvasAudioAsset{
		ID:       uuid.NewString(),
		UserID:   7,
		Kind:     CanvasAudioKindBGM,
		Source:   CanvasAudioSourceAIBGMGenerated,
		Title:    "Theme",
		Model:    "suno-v6",
		Metadata: &CanvasAudioMetadata{BGMMode: BGMModeCustomDual, TakeLabel: "A"},
	}
	require.NoError(t, svc.stageBGMTake(context.Background(), a, BGMTake{AudioBytes: wavA}))
	require.Equal(t, ComputeBytesSHA256(wavA), a.Metadata.ContentSHA256)
	require.NotNil(t, a.Metadata.MediaProbe)
	require.True(t, a.Metadata.MediaProbe.Measured)
	require.Equal(t, int64(1000), a.Metadata.MediaProbe.ActualAudioDurationMS)

	// Shallow copy simulating Take B creation from Take A, then force missing ffprobe
	// and feed non-WAV bytes so Take B cannot be probed -> MUST NOT inherit Take A's probe/digest!
	t.Setenv("PATH", "")
	other := *a
	other.ID = uuid.NewString()
	mCopy := *a.Metadata
	other.Metadata = &mCopy
	other.Metadata.TakeLabel = "B"

	mp3B := append([]byte("ID3"), bytes.Repeat([]byte{0x42}, 40000)...)
	require.NoError(t, svc.stageBGMTake(context.Background(), &other, BGMTake{AudioBytes: mp3B}))

	require.Equal(t, ComputeBytesSHA256(mp3B), other.Metadata.ContentSHA256)
	require.NotEqual(t, a.Metadata.ContentSHA256, other.Metadata.ContentSHA256)
	require.NotNil(t, other.Metadata.MediaProbe)
	require.False(t, other.Metadata.MediaProbe.Measured, "Take B must not inherit Take A measured=true")
	require.Equal(t, MediaDurationSourceEstimated, other.Metadata.MediaProbe.DurationSource)
	require.Equal(t, int64(0), other.Metadata.MediaProbe.ActualAudioDurationMS)
	// Take A must remain untouched.
	require.True(t, a.Metadata.MediaProbe.Measured)
	require.Equal(t, int64(1000), a.Metadata.MediaProbe.ActualAudioDurationMS)
}

type stubNonKieBGMProvider struct {
	id         string
	audioBytes []byte
}

func (p *stubNonKieBGMProvider) ID() string                                       { return p.id }
func (p *stubNonKieBGMProvider) CatalogModels(context.Context) []AudioStudioModel { return nil }
func (p *stubNonKieBGMProvider) Submit(context.Context, BGMGenerationRequest) (string, error) {
	return "up-1", nil
}
func (p *stubNonKieBGMProvider) Poll(context.Context, string) (BGMTaskStatus, error) {
	return BGMTaskStatus{
		Status:     CanvasAudioStatusCompleted,
		AudioBytes: p.audioBytes,
		MimeType:   "audio/wav",
	}, nil
}

func TestAudioStudioGetAsset_NonKieBGMProviderPopulatesDigestAndProbe(t *testing.T) {
	store := newMemAudioAssetStore()
	blobs := &stubMemAudioBlobStore{}
	reg := NewBGMProviderRegistry()
	wav := buildTestPCM16WAV(44100, 1, 44100) // 1000ms
	reg.Register(&stubNonKieBGMProvider{id: "custom_bgm", audioBytes: wav})
	svc := NewAudioStudioService(store, blobs, reg)

	assetID := uuid.NewString()
	require.NoError(t, store.Create(context.Background(), &CanvasAudioAsset{
		ID:     assetID,
		UserID: 9,
		Kind:   CanvasAudioKindBGM,
		Source: CanvasAudioSourceAIBGMGenerated,
		Title:  "Custom",
		Status: CanvasAudioStatusProcessing,
		Metadata: &CanvasAudioMetadata{
			ProviderID:   "custom_bgm",
			UpstreamTask: "task-99",
		},
	}))

	got, err := svc.GetAssetForUser(context.Background(), 9, assetID)
	require.NoError(t, err)
	require.Equal(t, CanvasAudioStatusCompleted, got.Status)
	require.Equal(t, ComputeBytesSHA256(wav), got.ContentSHA256)
	require.NotNil(t, got.MediaProbe)
	require.True(t, got.MediaProbe.Measured)
	require.Equal(t, 44100, got.MediaProbe.AudioSampleRate)
	require.NotNil(t, got.MediaRef)
	require.True(t, got.MediaRef.Fetchable)
	require.Equal(t, "/canvases/audio/assets/"+assetID+"/content", got.MediaRef.FetchPath)
	require.NotEqual(t, "canvas-audio/9/"+assetID+".wav", got.StorageKey, "must use unique per-attempt candidate storage key")

	// L1: FindByBillingRequestID must hydrate top-level media_ref/content_sha256.
	reqID := "bill-req-1"
	got.BillingRequestID = &reqID
	store.mu.Lock()
	store.assets[assetID].BillingRequestID = &reqID
	store.mu.Unlock()
	foundByReq, err := svc.FindByBillingRequestID(context.Background(), 9, reqID)
	require.NoError(t, err)
	require.NotNil(t, foundByReq)
	require.Equal(t, ComputeBytesSHA256(wav), foundByReq.ContentSHA256)
	require.NotNil(t, foundByReq.MediaRef)
	require.True(t, foundByReq.MediaRef.Fetchable)
}

type faultAudioStore struct {
	*memAudioAssetStore
	updateErr      error
	onBeforeUpdate func()
	reloadErr      error
	getCallCount   int
}

func (s *faultAudioStore) GetByIDForUser(ctx context.Context, userID int64, assetID string) (*CanvasAudioAsset, error) {
	s.getCallCount++
	if s.getCallCount > 1 && s.reloadErr != nil {
		return nil, s.reloadErr
	}
	return s.memAudioAssetStore.GetByIDForUser(ctx, userID, assetID)
}

func (s *faultAudioStore) UpdateStatusAndContent(ctx context.Context, asset *CanvasAudioAsset) error {
	if s.onBeforeUpdate != nil {
		s.onBeforeUpdate()
	}
	if s.updateErr != nil {
		return s.updateErr
	}
	return s.memAudioAssetStore.UpdateStatusAndContent(ctx, asset)
}

func TestAudioStudioGetAsset_NonKieBGMDBErrorAndCASConflict(t *testing.T) {
	wavLoser := buildTestPCM16WAV(44100, 1, 44100)
	wavWinner := buildTestPCM16WAV(48000, 2, 48000)

	// 1. Concurrent CAS conflict: another worker already completed the asset with wavWinner.
	// Loser MUST delete its candidate blob and return the authoritative winner row.
	t.Run("cas conflict cleans loser blob and reloads winner", func(t *testing.T) {
		base := newMemAudioAssetStore()
		blobs := &stubMemAudioBlobStore{}
		reg := NewBGMProviderRegistry()
		reg.Register(&stubNonKieBGMProvider{id: "custom_bgm", audioBytes: wavLoser})
		assetID := uuid.NewString()
		require.NoError(t, base.Create(context.Background(), &CanvasAudioAsset{
			ID:     assetID,
			UserID: 9,
			Kind:   CanvasAudioKindBGM,
			Source: CanvasAudioSourceAIBGMGenerated,
			Title:  "Race",
			Status: CanvasAudioStatusProcessing,
			Metadata: &CanvasAudioMetadata{
				ProviderID:   "custom_bgm",
				UpstreamTask: "task-race",
			},
		}))
		store := &faultAudioStore{
			memAudioAssetStore: base,
			onBeforeUpdate: func() {
				// Simulate concurrent winner committing before our UPDATE runs.
				_ = blobs.Put(context.Background(), "canvas-audio/9/winner.wav", "audio/wav", wavWinner)
				base.mu.Lock()
				cur := base.assets[assetID]
				cur.Status = CanvasAudioStatusCompleted
				cur.StorageKey = "canvas-audio/9/winner.wav"
				cur.Metadata.ContentSHA256 = ComputeBytesSHA256(wavWinner)
				base.mu.Unlock()
			},
		}
		svc := NewAudioStudioService(store, blobs, reg)
		got, err := svc.GetAssetForUser(context.Background(), 9, assetID)
		require.NoError(t, err)
		require.Equal(t, CanvasAudioStatusCompleted, got.Status)
		require.Equal(t, ComputeBytesSHA256(wavWinner), got.ContentSHA256)
		require.Equal(t, "canvas-audio/9/winner.wav", got.StorageKey)
		require.Len(t, blobs.data, 1, "loser candidate blob must be deleted after definite CAS conflict")
		_, winnerStillThere := blobs.data["canvas-audio/9/winner.wav"]
		require.True(t, winnerStillThere)
	})

	// 2. Uncertain DB error: MUST NOT delete candidate blob and MUST NOT return uncommitted completed/fetchable=true.
	t.Run("uncertain db error never publishes uncommitted completed asset", func(t *testing.T) {
		base := newMemAudioAssetStore()
		blobs := &stubMemAudioBlobStore{}
		reg := NewBGMProviderRegistry()
		reg.Register(&stubNonKieBGMProvider{id: "custom_bgm", audioBytes: wavLoser})
		assetID := uuid.NewString()
		require.NoError(t, base.Create(context.Background(), &CanvasAudioAsset{
			ID:     assetID,
			UserID: 9,
			Kind:   CanvasAudioKindBGM,
			Source: CanvasAudioSourceAIBGMGenerated,
			Title:  "Uncertain",
			Status: CanvasAudioStatusProcessing,
			Metadata: &CanvasAudioMetadata{
				ProviderID:   "custom_bgm",
				UpstreamTask: "task-uncertain",
			},
		}))
		store := &faultAudioStore{
			memAudioAssetStore: base,
			updateErr:          errors.New("db timeout (possible lost ACK)"),
		}
		svc := NewAudioStudioService(store, blobs, reg)
		got, err := svc.GetAssetForUser(context.Background(), 9, assetID)
		require.NoError(t, err)
		require.Equal(t, CanvasAudioStatusProcessing, got.Status, "reloaded authoritative row is still processing")
		require.NotNil(t, got.MediaRef)
		require.False(t, got.MediaRef.Fetchable, "uncommitted asset must not be advertised as fetchable")
		require.Empty(t, got.MediaRef.FetchPath)
		require.Len(t, blobs.data, 1, "uncertain DB error must preserve candidate blob to avoid deleting lost-ACK object")

		// If reload also fails, return error rather than fabricating completed state.
		store.getCallCount = 0
		store.reloadErr = errors.New("db still unreachable")
		got2, err := svc.GetAssetForUser(context.Background(), 9, assetID)
		require.Error(t, err)
		require.Nil(t, got2)
	})
}

func TestSaveCompletedAudio_TTSPopulatesHonestUnavailableTimingAndMediaRef(t *testing.T) {
	store := newMemAudioAssetStore()
	blobs := &stubMemAudioBlobStore{}
	svc := NewAudioStudioService(store, blobs, nil)

	wav := buildTestPCM16WAV(24000, 1, 48000) // 2000ms
	asset, err := svc.SaveCompletedAudio(
		context.Background(),
		5,
		nil,
		CanvasAudioKindTTS,
		CanvasAudioSourceTTSGenerated,
		"旁白1",
		wav,
		"audio/wav",
		"qwen-tts",
		"Cherry",
		nil,
		&CanvasAudioMetadata{Text: "你好世界", Model: "qwen-tts", VoiceID: "Cherry"},
	)
	require.NoError(t, err)
	require.Equal(t, ComputeBytesSHA256(wav), asset.ContentSHA256)
	require.NotNil(t, asset.MediaProbe)
	require.True(t, asset.MediaProbe.Measured)
	require.Equal(t, int64(2000), asset.MediaProbe.ActualAudioDurationMS)
	require.NotNil(t, asset.TTSTiming)
	require.Equal(t, TTSTimingSourceUnavailable, asset.TTSTiming.TimingSource)
	require.Equal(t, 2000, asset.TTSTiming.ActualDurationMS)
	require.Equal(t, "你好世界", asset.TTSTiming.Text)
	require.Empty(t, asset.TTSTiming.Sentences)
	require.NotNil(t, asset.MediaRef)
	require.True(t, asset.MediaRef.Fetchable)
	require.Equal(t, "/canvases/audio/assets/"+asset.ID+"/content", asset.MediaRef.FetchPath)
}

type stubRaceLosingMediaCloudStore struct {
	saveWon bool
	saveErr error
	saved   []VideoStudioArchiveMetadata
}

func (s *stubRaceLosingMediaCloudStore) UserMediaCloudPolicy(context.Context, int64) (MediaCloudPolicy, error) {
	return defaultMediaCloudPolicy(0), nil
}
func (s *stubRaceLosingMediaCloudStore) UserMediaCloudUsage(context.Context, int64, time.Time) (*UserMediaCloudUsage, error) {
	return &UserMediaCloudUsage{}, nil
}
func (s *stubRaceLosingMediaCloudStore) SaveVideoStudioArchive(_ context.Context, meta VideoStudioArchiveMetadata) (bool, error) {
	s.saved = append(s.saved, meta)
	if s.saveErr != nil {
		return false, s.saveErr
	}
	return s.saveWon, nil
}
func (s *stubRaceLosingMediaCloudStore) ListExpiredVideoArchives(context.Context, time.Time, int) ([]MediaCloudAsset, error) {
	return nil, nil
}
func (s *stubRaceLosingMediaCloudStore) MarkVideoArchiveDeleted(context.Context, int64, string, string, time.Time) error {
	return nil
}
func (s *stubRaceLosingMediaCloudStore) ListOverQuotaUserIDs(context.Context, time.Time, int) ([]int64, error) {
	return nil, nil
}
func (s *stubRaceLosingMediaCloudStore) ListUserEvictableMediaAssets(context.Context, int64, time.Time, time.Duration, int) ([]MediaCloudAsset, error) {
	return nil, nil
}

type stubVideoObjStore struct {
	putErr  error
	deleted []string
}

func (s *stubVideoObjStore) Put(_ context.Context, _, _ string, r io.Reader, _ int64) error {
	if s.putErr != nil {
		return s.putErr
	}
	_, err := io.Copy(io.Discard, r)
	return err
}
func (s *stubVideoObjStore) Open(context.Context, string) (io.ReadCloser, int64, string, error) {
	return nil, 0, "", os.ErrNotExist
}
func (s *stubVideoObjStore) Delete(_ context.Context, keys []string) error {
	s.deleted = append(s.deleted, keys...)
	return nil
}

type spyVideoMetaWriter struct {
	durationCalls int
	metaCalls     int
	lastProbe     *MediaStreamProbe
}

func (w *spyVideoMetaWriter) RecordVideoStudioDuration(context.Context, VideoStudioJob, int64) error {
	w.durationCalls++
	return nil
}
func (w *spyVideoMetaWriter) RecordVideoStudioMediaMetadata(_ context.Context, _ VideoStudioJob, _ int64, probe *MediaStreamProbe) error {
	w.metaCalls++
	w.lastProbe = probe
	return nil
}

func silentMediaContractVideo(t *testing.T) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	clipPath := filepath.Join(t.TempDir(), "clip.mp4")
	out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "color=c=navy:s=160x90:d=1:r=24", "-c:v", "mpeg4", "-movflags", "faststart", clipPath).CombinedOutput()
	require.NoError(t, err, string(out))
	clip, err := os.ReadFile(clipPath)
	require.NoError(t, err)
	return clip
}

func TestProbeAudioMediaRejectsVideoOnlyDuration(t *testing.T) {
	clip := silentMediaContractVideo(t)
	sha, probe, _ := ProbeAudioMedia(context.Background(), clip, "audio/mp4")
	require.Equal(t, ComputeBytesSHA256(clip), sha)
	require.False(t, probe.Measured)
	require.Zero(t, probe.EffectiveDurationMS())
	require.Zero(t, BuildTTSTimingUnavailable("test", probe).ActualDurationMS)
}

func TestVideoArchiveRaceLoserDoesNotOverwriteWinnerProbe(t *testing.T) {
	clip := silentMediaContractVideo(t)

	// Losing worker (saveWon = false): must NOT call RecordVideoStudioMediaMetadata!
	loseStore := &stubRaceLosingMediaCloudStore{saveWon: false}
	loseObj := &stubVideoObjStore{}
	gw := &OpenAIGatewayService{mediaCloud: NewMediaCloudService(loseStore, loseObj, nil, nil)}
	writer := &spyVideoMetaWriter{}
	job := VideoStudioJob{
		ID:        uuid.NewString(),
		UserID:    11,
		KeyID:     VideoStudioWalletSlot,
		GroupID:   2,
		Model:     MuseVideoModel,
		Status:    "completed",
		Receipt:   "muse-task-1",
		CreatedAt: time.Now().UTC(),
	}
	src := &StudioPosterSource{
		receipt: job.Receipt,
		open: func(context.Context) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(clip)),
				Body:          io.NopCloser(bytes.NewReader(clip)),
			}, nil
		},
	}
	durLose := gw.CaptureVideoStudioMedia(context.Background(), &job, src, writer)
	require.Equal(t, int64(0), durLose, "archive CAS loser must not return candidate duration")
	require.Len(t, loseStore.saved, 1)
	require.Equal(t, ComputeBytesSHA256(clip), loseStore.saved[0].MediaSHA256)
	require.Equal(t, 0, writer.metaCalls, "archive CAS loser must not overwrite winner's probe metadata")
	require.Equal(t, 0, writer.durationCalls)
	require.Nil(t, job.MediaProbe)

	// Upload failure when archive was requested: must NOT fall back to empty-key metadata write!
	uploadErrStore := &stubRaceLosingMediaCloudStore{saveWon: true}
	uploadErrObj := &stubVideoObjStore{putErr: errors.New("cos upload failed")}
	gwUploadErr := &OpenAIGatewayService{mediaCloud: NewMediaCloudService(uploadErrStore, uploadErrObj, nil, nil)}
	uploadErrWriter := &spyVideoMetaWriter{}
	jobUploadErr := job
	durUploadErr := gwUploadErr.CaptureVideoStudioMedia(context.Background(), &jobUploadErr, src, uploadErrWriter)
	require.Equal(t, int64(0), durUploadErr)
	require.Equal(t, 0, uploadErrWriter.metaCalls, "upload failure must not write candidate probe with empty key")
	require.Nil(t, jobUploadErr.MediaProbe)

	// Uncertain DB error during archive CAS: must NOT write candidate probe or return candidate duration.
	dbErrStore := &stubRaceLosingMediaCloudStore{saveErr: errors.New("db commit timeout")}
	dbErrObj := &stubVideoObjStore{}
	gwDBErr := &OpenAIGatewayService{mediaCloud: NewMediaCloudService(dbErrStore, dbErrObj, nil, nil)}
	dbErrWriter := &spyVideoMetaWriter{}
	jobDBErr := job
	durDBErr := gwDBErr.CaptureVideoStudioMedia(context.Background(), &jobDBErr, src, dbErrWriter)
	require.Equal(t, int64(0), durDBErr)
	require.Equal(t, 0, dbErrWriter.metaCalls, "uncertain archive DB error must not backfill candidate probe")
	require.Nil(t, jobDBErr.MediaProbe)

	// Winning worker (saveWon = true) with stale historical ActualDurationMS=9999 & MediaProbe A:
	// persists sha256 + new measured probe B atomically in CAS AND overwrites stale in-memory duration!
	winStore := &stubRaceLosingMediaCloudStore{saveWon: true}
	winObj := &stubVideoObjStore{}
	gwWin := &OpenAIGatewayService{mediaCloud: NewMediaCloudService(winStore, winObj, nil, nil)}
	winWriter := &spyVideoMetaWriter{}
	jobWin := job
	jobWin.ActualDurationMS = 9999
	jobWin.MediaProbe = &MediaStreamProbe{Measured: true, ActualDurationMS: 9999, Width: 3840, Height: 2160}
	durWin := gwWin.CaptureVideoStudioMedia(context.Background(), &jobWin, src, winWriter)
	require.InDelta(t, 1000, durWin, 100)
	require.Len(t, winStore.saved, 1)
	require.Equal(t, ComputeBytesSHA256(clip), winStore.saved[0].MediaSHA256)
	require.NotNil(t, winStore.saved[0].MediaProbe)
	require.True(t, winStore.saved[0].MediaProbe.Measured)
	require.Equal(t, 160, winStore.saved[0].MediaProbe.Width)
	require.Equal(t, 90, winStore.saved[0].MediaProbe.Height)
	require.Equal(t, 24, winStore.saved[0].MediaProbe.FPSNum)
	require.Equal(t, 1, winStore.saved[0].MediaProbe.FPSDen)
	require.NotNil(t, winStore.saved[0].MediaProbe.HasAudio)
	require.False(t, *winStore.saved[0].MediaProbe.HasAudio)
	require.Equal(t, ComputeBytesSHA256(clip), jobWin.MediaSHA256)
	require.InDelta(t, 1000, jobWin.ActualDurationMS, 100, "winning archive must replace stale 9999ms duration")
	require.Equal(t, 1, winWriter.metaCalls)

	// P1-1: Historical probe A + historical ActualDurationMS=9999 + new archive bytes B +
	// probe failure (no ffprobe in PATH) + CAS win:
	// MUST NOT write historical probe A into CAS or retain stale 9999ms on jobStale.
	ffmpegPath, err := exec.LookPath("ffmpeg")
	require.NoError(t, err)
	ffmpegOnlyDir := t.TempDir()
	require.NoError(t, os.Symlink(ffmpegPath, filepath.Join(ffmpegOnlyDir, "ffmpeg")))
	t.Run("historical probe and duration cleared when archive wins without new probe", func(t *testing.T) {
		t.Setenv("PATH", ffmpegOnlyDir)
		staleStore := &stubRaceLosingMediaCloudStore{saveWon: true}
		staleObj := &stubVideoObjStore{}
		gwStale := &OpenAIGatewayService{mediaCloud: NewMediaCloudService(staleStore, staleObj, nil, nil)}
		staleWriter := &spyVideoMetaWriter{}
		jobStale := job
		jobStale.ActualDurationMS = 9999
		jobStale.MediaProbe = &MediaStreamProbe{
			Measured:              true,
			DurationSource:        MediaDurationSourceProbed,
			ActualDurationMS:      9999,
			ActualVideoDurationMS: 9999,
			Width:                 3840,
			Height:                2160,
		}
		gwStale.CaptureVideoStudioMedia(context.Background(), &jobStale, src, staleWriter)
		require.Len(t, staleStore.saved, 1)
		require.Equal(t, ComputeBytesSHA256(clip), staleStore.saved[0].MediaSHA256)
		require.Nil(t, staleStore.saved[0].MediaProbe, "winning archive CAS must not inherit stale pre-archive probe")
		require.Nil(t, jobStale.MediaProbe, "in-memory job must clear stale pre-archive probe after winning archive")
		require.NotEqual(t, int64(9999), jobStale.ActualDurationMS, "in-memory job must not retain stale 9999ms pre-archive duration")
	})

	// P1-2 / L-R3-1: Already-archived job (!wantArchive && MediaObjectKey != "") WITH active
	// poster cache actually executes src.open + decode + poster save, and MUST NOT backfill
	// probe or overwrite existing archived duration/probe onto the already-archived row.
	posterCache := &stubPosterGatewayCache{}
	archivedStore := &stubRaceLosingMediaCloudStore{saveWon: true}
	archivedObj := &stubVideoObjStore{}
	gwArchived := &OpenAIGatewayService{
		cache:      posterCache,
		mediaCloud: NewMediaCloudService(archivedStore, archivedObj, nil, nil),
	}
	archivedWriter := &spyVideoMetaWriter{}
	existingProbe := &MediaStreamProbe{Measured: true, ActualDurationMS: 5555, Width: 1920, Height: 1080}
	alreadyArchivedJob := job
	alreadyArchivedJob.MediaObjectKey = "video-studio/u11/winner.mp4"
	alreadyArchivedJob.MediaSHA256 = strings.Repeat("f", 64)
	alreadyArchivedJob.ActualDurationMS = 5555
	alreadyArchivedJob.MediaProbe = existingProbe.Clone()
	openCalls := 0
	countedSrc := &StudioPosterSource{
		receipt: job.Receipt,
		open: func(ctx context.Context) (*http.Response, error) {
			openCalls++
			return src.open(ctx)
		},
	}
	durAlready := gwArchived.CaptureVideoStudioMedia(context.Background(), &alreadyArchivedJob, countedSrc, archivedWriter)
	require.Equal(t, 1, openCalls, "test must genuinely execute src.open and reach the archived-job guard")
	require.Equal(t, 1, posterCache.saved, "poster preview still runs before the archived metadata guard")
	require.Equal(t, int64(0), durAlready)
	require.Equal(t, 0, archivedWriter.metaCalls, "unverified upstream stream must not backfill metadata onto an already-archived object")
	require.Equal(t, 0, archivedWriter.durationCalls)
	require.Equal(t, int64(5555), alreadyArchivedJob.ActualDurationMS, "existing archived duration must remain intact")
	require.NotNil(t, alreadyArchivedJob.MediaProbe)
	require.Equal(t, 1920, alreadyArchivedJob.MediaProbe.Width, "existing archived probe must remain intact")
}

type stubPosterGatewayCache struct {
	GatewayCache
	saved int
}

func (c *stubPosterGatewayCache) ClaimStudioPoster(context.Context, string, string, time.Duration) (bool, error) {
	return true, nil
}
func (c *stubPosterGatewayCache) SaveStudioPoster(context.Context, string, string, []byte, time.Duration) error {
	c.saved++
	return nil
}
func (c *stubPosterGatewayCache) StudioPosterSizes(context.Context, []string) ([]int64, error) {
	return nil, nil
}
func (c *stubPosterGatewayCache) StudioPosterBytes(context.Context, string) ([]byte, error) {
	return nil, nil
}

type bgmEarlyExitStore struct {
	CanvasBGMStore
	reserved  bool
	submitted bool
	finished  bool
}

func (s *bgmEarlyExitStore) FindBGMRequest(context.Context, int64, string, string) (*CanvasAudioAsset, error) {
	return nil, nil
}
func (s *bgmEarlyExitStore) ReserveBGM(_ context.Context, a *CanvasAudioAsset, _ BGMReservation) (*CanvasAudioAsset, bool, error) {
	s.reserved = true
	return a, true, nil
}
func (s *bgmEarlyExitStore) TryBGMAccount(context.Context, string, int64, int) (bool, error) {
	return true, nil
}
func (s *bgmEarlyExitStore) SetBGMSubmitted(_ context.Context, _ *CanvasAudioAsset, _ string, _ bool) error {
	s.submitted = true
	return nil
}
func (s *bgmEarlyExitStore) FinishBGM(_ context.Context, _ *CanvasAudioAsset, _ *CanvasAudioAsset, _ *BGMSpare, _ string) (bool, error) {
	s.finished = true
	return true, nil
}

func TestSubmitManagedBGM_UncertainAndFailedEarlyReturnsHydrateMediaRef(t *testing.T) {
	const groupID int64 = 77
	acc := Account{
		ID:          301,
		Platform:    PlatformOpenAI,
		Status:      StatusActive,
		Schedulable: true,
		Concurrency: 5,
		GroupIDs:    []int64{groupID},
		Credentials: map[string]any{"api_key": "sk-kie", "base_url": "https://api.kie.ai"},
		Extra:       map[string]any{"bgm_provider": kieBGMProviderID},
	}
	user := &User{ID: 777, Status: StatusActive, Balance: 50}
	group := &Group{ID: groupID, Status: StatusActive, IsExclusive: false, RateMultiplier: 1}

	newSvc := func(rt func(*http.Request) (*http.Response, error)) (*AudioStudioService, *bgmEarlyExitStore) {
		store := &bgmEarlyExitStore{}
		kie := &KieSunoBGMProvider{
			accounts: bgmPublicAccountSource{accounts: []Account{acc}},
			api:      &http.Client{Transport: bgmRoundTrip(rt)},
		}
		pricing := &bgmPricingService{
			kie:     kie,
			users:   bgmPublicUserRepo{users: map[int64]*User{user.ID: user}},
			groups:  bgmPublicGroupRepo{groups: map[int64]*Group{group.ID: group}},
			billing: &BillingService{},
		}
		return &AudioStudioService{
			store:      newMemAudioAssetStore(),
			blobs:      newMemAudioBlobStore(),
			bgmStore:   store,
			bgmPricing: pricing,
		}, store
	}

	// 1. Uncertain submit (POST transport error after write -> errKieBGMUnknown) returns
	// processing asset with stable media_ref & fetchable=false.
	svcUnknown, stUnknown := newSvc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return bgmMockResponse(r, http.StatusOK, `{"code":200,"data":100}`), nil
		}
		return nil, errors.New("connection closed after write")
	})
	gotUnknown, err := svcUnknown.submitManagedBGM(context.Background(), user.ID, nil, "Theme", BGMGenerationRequest{
		Model:        "suno-v6",
		Prompt:       "warm ambient strings",
		Instrumental: true,
		Mode:         BGMModeCustomDual,
	})
	require.NoError(t, err)
	require.True(t, stUnknown.submitted)
	require.False(t, stUnknown.finished)
	require.NotNil(t, gotUnknown.MediaRef)
	require.Equal(t, gotUnknown.ID, gotUnknown.MediaRef.ResourceID)
	require.False(t, gotUnknown.MediaRef.Fetchable)
	require.Empty(t, gotUnknown.MediaRef.FetchPath)

	// 2. Definite submit failure (HTTP 400 -> FinishBGM) returns failed asset with stable media_ref & fetchable=false.
	svcFail, stFail := newSvc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return bgmMockResponse(r, http.StatusOK, `{"code":200,"data":100}`), nil
		}
		return bgmMockResponse(r, http.StatusBadRequest, `{"code":400,"msg":"bad prompt"}`), nil
	})
	gotFail, err := svcFail.submitManagedBGM(context.Background(), user.ID, nil, "Theme", BGMGenerationRequest{
		Model:        "suno-v6",
		Prompt:       "bad prompt",
		Instrumental: true,
		Mode:         BGMModeCustomDual,
	})
	require.NoError(t, err)
	require.True(t, stFail.finished)
	require.Equal(t, CanvasAudioStatusFailed, gotFail.Status)
	require.NotNil(t, gotFail.MediaRef)
	require.Equal(t, gotFail.ID, gotFail.MediaRef.ResourceID)
	require.False(t, gotFail.MediaRef.Fetchable)
	require.Empty(t, gotFail.MediaRef.FetchPath)
}

func TestVideoStudioVisibleMediaRefLifecycle(t *testing.T) {
	now := time.Now().UTC()
	future := now.Add(24 * time.Hour)
	past := now.Add(-1 * time.Hour)
	sha := strings.Repeat("a", 64)

	archived := (VideoStudioJob{
		ID:               "vid-1",
		Status:           "completed",
		MediaObjectKey:   "k/vid-1.mp4",
		MediaContentType: "video/mp4",
		MediaSizeBytes:   12345,
		MediaSHA256:      strings.ToUpper(sha),
		MediaExpiresAt:   &future,
		CreatedAt:        now,
	}).Visible(now)
	require.Equal(t, sha, archived.MediaSHA256)
	require.NotNil(t, archived.MediaRef)
	require.True(t, archived.MediaRef.Fetchable)
	require.Equal(t, "/video/jobs/vid-1/content", archived.MediaRef.FetchPath)

	expired := (VideoStudioJob{
		ID:             "vid-2",
		Status:         "completed",
		MediaObjectKey: "k/vid-2.mp4",
		MediaSHA256:    sha,
		MediaExpiresAt: &past,
		CreatedAt:      past.Add(-time.Hour),
	}).Visible(now)
	require.Equal(t, "expired", expired.Status)
	require.NotNil(t, expired.MediaRef)
	require.False(t, expired.MediaRef.Fetchable)
	require.Empty(t, expired.MediaRef.FetchPath)

	running := (VideoStudioJob{
		ID:        "vid-3",
		Status:    "running",
		CreatedAt: now,
	}).Visible(now)
	require.NotNil(t, running.MediaRef)
	require.False(t, running.MediaRef.Fetchable)
	require.Empty(t, running.MediaRef.FetchPath)

	// Verify JSON uses canonical key names.
	raw, err := json.Marshal(archived)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"content_sha256":"`+sha+`"`)
	require.Contains(t, string(raw), `"media_ref":`)
}

func TestBatchImageItemToPublicForJob_CompositeIdentityAndLifecycle(t *testing.T) {
	now := time.Now().UTC()
	future := now.Add(time.Hour)
	past := now.Add(-time.Hour)
	mime := "image/png"
	parent := "imgbatch_parent"

	activeJob := &BatchImageJob{
		BatchID:         "imgbatch_1",
		ParentBatchID:   &parent,
		Status:          BatchImageJobStatusCompleted,
		OutputExpiresAt: &future,
	}
	item := &BatchImageItem{
		JobID:       "imgbatch_1",
		CustomID:    "shot_01",
		Status:      BatchImageItemStatusSuccess,
		ImageCount:  1,
		MimeType:    &mime,
		PreviewSize: &BatchImagePreviewSize{Width: 320, Height: 180},
	}
	pub := BatchImageItemToPublicForJob(activeJob, item, now)
	require.NotNil(t, pub.MediaRef)
	require.Equal(t, MediaResourceTypeImage, pub.MediaRef.ResourceType)
	require.Equal(t, "imgbatch_1:shot_01:0", pub.MediaRef.ResourceID)
	require.Equal(t, "shot_01:0", pub.MediaRef.TakeID)
	require.Equal(t, "imgbatch_1", pub.MediaRef.BatchID)
	require.Equal(t, "shot_01", pub.MediaRef.CustomID)
	require.Equal(t, parent, pub.MediaRef.ParentResourceID)
	require.Equal(t, "original", pub.MediaRef.Variant)
	require.Equal(t, "direct", pub.MediaRef.DeliveryMode)
	require.True(t, pub.MediaRef.Fetchable)
	require.Equal(t, "/image/jobs/imgbatch_1/items/shot_01/content", pub.MediaRef.FetchPath)
	require.Empty(t, pub.MediaRefs)

	// ImageCount == 0 must NOT advertise fetchable=true (matches resolveDownloadableItem).
	zeroItem := *item
	zeroItem.ImageCount = 0
	pubZero := BatchImageItemToPublicForJob(activeJob, &zeroItem, now)
	require.NotNil(t, pubZero.MediaRef)
	require.False(t, pubZero.MediaRef.Fetchable)
	require.Empty(t, pubZero.MediaRef.FetchPath)

	// Multi-output item (ImageCount == 2) emits MediaRefs for both indices with exact fetch_path.
	multiItem := *item
	multiItem.ImageCount = 2
	pubMulti := BatchImageItemToPublicForJob(activeJob, &multiItem, now)
	require.Len(t, pubMulti.MediaRefs, 2)
	require.Equal(t, "imgbatch_1:shot_01:0", pubMulti.MediaRefs[0].ResourceID)
	require.Equal(t, "/image/jobs/imgbatch_1/items/shot_01/content", pubMulti.MediaRefs[0].FetchPath)
	require.Equal(t, "imgbatch_1:shot_01:1", pubMulti.MediaRefs[1].ResourceID)
	require.Equal(t, "shot_01:1", pubMulti.MediaRefs[1].TakeID)
	require.NotNil(t, pubMulti.MediaRefs[1].OutputIndex)
	require.Equal(t, 1, *pubMulti.MediaRefs[1].OutputIndex)
	require.Equal(t, "/image/jobs/imgbatch_1/items/shot_01/content?image_index=1", pubMulti.MediaRefs[1].FetchPath)

	// Non-completed job status (e.g. indexing) must NOT advertise fetchable=true.
	indexingJob := *activeJob
	indexingJob.Status = BatchImageJobStatusIndexing
	pubIdx := BatchImageItemToPublicForJob(&indexingJob, item, now)
	require.NotNil(t, pubIdx.MediaRef)
	require.False(t, pubIdx.MediaRef.Fetchable)
	require.Empty(t, pubIdx.MediaRef.FetchPath)

	// Archived result_available item with valid COS archive marker explicitly declares
	// delivery_mode=result_archive & /result-files; missing marker stays fetchable=false.
	archMarker := batchImageCOSArchiveMarker(1)
	archItem := &BatchImageItem{
		JobID:                "imgbatch_1",
		CustomID:             "shot_arch",
		Status:               BatchImageItemStatusResultAvailable,
		ProviderSourceObject: &archMarker,
	}
	pubArch := BatchImageItemToPublicForJob(activeJob, archItem, now)
	require.NotNil(t, pubArch.MediaRef)
	require.True(t, pubArch.MediaRef.Fetchable)
	require.Equal(t, "result_archive", pubArch.MediaRef.DeliveryMode)
	require.Equal(t, "/image/jobs/imgbatch_1/result-files", pubArch.MediaRef.FetchPath)

	archNoMarker := &BatchImageItem{
		JobID:    "imgbatch_1",
		CustomID: "shot_arch_unbacked",
		Status:   BatchImageItemStatusResultAvailable,
	}
	pubNoMarker := BatchImageItemToPublicForJob(activeJob, archNoMarker, now)
	require.NotNil(t, pubNoMarker.MediaRef)
	require.False(t, pubNoMarker.MediaRef.Fetchable)
	require.Empty(t, pubNoMarker.MediaRef.FetchPath)

	expiredJob := &BatchImageJob{
		BatchID:         "imgbatch_1",
		Status:          BatchImageJobStatusCompleted,
		OutputExpiresAt: &past,
	}
	pubExp := BatchImageItemToPublicForJob(expiredJob, item, now)
	require.NotNil(t, pubExp.MediaRef)
	require.False(t, pubExp.MediaRef.Fetchable)
	require.Empty(t, pubExp.MediaRef.FetchPath)
}

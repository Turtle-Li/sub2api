package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type breakdownPanicReader struct{}

func (breakdownPanicReader) Read([]byte) (int, error) { panic("multipart read") }

type breakdownAdmissionPanic struct{ VideoBreakdownRedis }

func (breakdownAdmissionPanic) EvalText(context.Context, string, []string, ...any) (string, error) {
	panic("admission")
}

func TestVideoBreakdownOwnedFileReleasedOnAdmissionPanic(t *testing.T) {
	svc := NewVideoBreakdownService(breakdownTestConfig("http://127.0.0.1"), breakdownAdmissionPanic{}, nil, nil, nil, nil, nil)
	attachTestBreakdownBilling(svc, 100)
	f, err := os.CreateTemp(t.TempDir(), "upload")
	require.NoError(t, err)
	_, err = f.WriteString(breakdownMovie)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	used := breakdownUploads.used.Load()
	in := VideoBreakdownInput{FilePath: f.Name(), FileSize: int64(len(breakdownMovie)), FileSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(breakdownMovie)))}
	require.PanicsWithValue(t, "admission", func() { _, _ = svc.SubmitJob(t.Context(), 7, in) })
	require.NoFileExists(t, f.Name())
	require.Empty(t, svc.admitted)
	require.Equal(t, used, breakdownUploads.used.Load())
}

func TestVideoBreakdownSpoolBudgetAndCleanup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	s := &breakdownSpool{limit: int64(len(breakdownMovie))}
	stage := func(in *VideoBreakdownInput) error { return s.stage(in, strings.NewReader(breakdownMovie), 128) }
	var first, second VideoBreakdownInput
	require.NoError(t, stage(&first))
	require.Empty(t, first.File)
	require.Equal(t, s.limit, first.FileSize)
	require.Equal(t, fmt.Sprintf("%x", sha256.Sum256([]byte(breakdownMovie))), first.FileSHA256)
	info, err := os.Stat(first.FilePath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	require.ErrorIs(t, stage(&second), ErrBreakdownUnavailable)
	require.Equal(t, s.limit, s.used.Load())
	first.ReleaseFile()
	require.NoError(t, stage(&second))
	first.ReleaseFile()
	require.Equal(t, s.limit, s.used.Load())
	second.ReleaseFile()
	var invalid VideoBreakdownInput
	require.ErrorIs(t, s.stage(&invalid, strings.NewReader(breakdownMovie), 4), ErrBreakdownTooLarge)
	require.Panics(t, func() { _ = s.stage(&invalid, io.MultiReader(strings.NewReader("data"), breakdownPanicReader{}), 128) })
	require.Zero(t, s.used.Load())
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestVideoBreakdownStreamRetryAndReuse(t *testing.T) {
	var posts atomic.Int32
	var source string
	media, _ := breakdownFixture()
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/preprocess" {
			if _, err := os.Stat(source); !os.IsNotExist(err) {
				t.Error("upload still on disk during analysis")
			}
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f, header, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		defer func() { _ = f.Close() }()
		data, err := io.ReadAll(f)
		if err != nil || string(data) != breakdownMovie || header.Filename != "video.mp4" || r.FormValue("detector") != "histogram" {
			t.Error("invalid streamed request")
		}
		if posts.Add(1) == 1 {
			w.WriteHeader(429)
			return
		}
		_ = json.NewEncoder(w).Encode(media)
	}))
	defer worker.Close()
	svc := NewVideoBreakdownService(breakdownTestConfig(worker.URL), nil, nil, nil, nil, nil, nil)
	attachTestBreakdownBilling(svc, 100)
	spool := &breakdownSpool{limit: 128}
	stage := func(key string) VideoBreakdownInput {
		in := VideoBreakdownInput{IdempotencyKey: key}
		require.NoError(t, spool.stage(&in, strings.NewReader(breakdownMovie), 128))
		return in
	}
	in := stage("same")
	source = in.FilePath
	job, err := svc.SubmitJob(t.Context(), 7, in)
	require.NoError(t, err)
	duplicate := stage("same")
	old, err := svc.SubmitJob(t.Context(), 7, duplicate)
	require.NoError(t, err)
	require.Equal(t, job.JobID, old.JobID)
	require.NoFileExists(t, duplicate.FilePath)
	old, err = svc.SubmitJob(t.Context(), 7, VideoBreakdownInput{File: []byte(breakdownMovie), IdempotencyKey: "same"})
	require.NoError(t, err)
	require.Equal(t, job.JobID, old.JobID)
	require.Equal(t, "failed", waitBreakdown(t, svc, job.JobID).Status)
	require.EqualValues(t, 2, posts.Load())
	require.NoFileExists(t, source)
	require.Zero(t, spool.used.Load())
	for len(svc.admitted) < cap(svc.admitted) {
		svc.admitted <- struct{}{}
	}
	rejected := stage("overflow")
	_, err = svc.SubmitJob(t.Context(), 7, rejected)
	require.ErrorIs(t, err, errBreakdownBusy)
	require.NoFileExists(t, rejected.FilePath)
	require.Zero(t, spool.used.Load())
}

func TestVideoBreakdownBusyCancellation(t *testing.T) {
	var posts atomic.Int32
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(429)
	}))
	defer worker.Close()
	svc := NewVideoBreakdownService(breakdownTestConfig(worker.URL), nil, nil, nil, nil, nil, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	_, failure := svc.preprocess(ctx, VideoBreakdownInput{File: []byte(breakdownMovie)})
	require.NotNil(t, failure)
	require.Equal(t, "timeout", failure.Reason)
	require.EqualValues(t, 1, posts.Load())
}

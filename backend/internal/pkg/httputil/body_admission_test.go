package httputil

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

type admissionReadCounter struct {
	io.ReadCloser
	read int
}

func (r *admissionReadCounter) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.read += n
	return n, err
}

func newAdmissionRequest(t *testing.T, ctx context.Context, gate *LargeRequestBodyGate, body string) (*http.Request, *admissionReadCounter, func()) {
	t.Helper()
	ctx, release := WithLargeRequestBodyAdmission(ctx, gate, 1<<20)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", strings.NewReader(body))
	require.NoError(t, err)
	count := &admissionReadCounter{ReadCloser: req.Body}
	req.Body = count
	return req, count, release
}

func TestLargeRequestBodyAdmissionWaitsWithoutReadingAndDoesNotShareLaneWithSmallRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const threshold = 1024
		gate := NewLargeRequestBodyGate(threshold, 1, 1, time.Second)
		large := strings.Repeat("x", threshold+1)
		first, _, releaseFirst := newAdmissionRequest(t, context.Background(), gate, large)
		defer releaseFirst()
		_, err := ReadRequestBodyWithPrealloc(first)
		require.NoError(t, err)

		second, readSecond, releaseSecond := newAdmissionRequest(t, context.Background(), gate, large)
		defer releaseSecond()
		readDone := make(chan error, 1)
		go func() { _, err := ReadRequestBodyWithPrealloc(second); readDone <- err }()
		synctest.Wait()
		require.Len(t, gate.waiters, 1)
		require.Zero(t, readSecond.read)

		small, _, releaseSmall := newAdmissionRequest(t, context.Background(), gate, large[:threshold])
		defer releaseSmall()
		body, err := ReadRequestBodyWithPrealloc(small)
		require.NoError(t, err)
		require.Len(t, body, threshold)

		third, readThird, releaseThird := newAdmissionRequest(t, context.Background(), gate, large)
		defer releaseThird()
		_, err = ReadRequestBodyWithPrealloc(third)
		require.ErrorIs(t, err, ErrLargeRequestBodyBusy)
		require.Zero(t, readThird.read)

		releaseFirst()
		require.NoError(t, <-readDone)
		require.Equal(t, len(large), readSecond.read)
		time.Sleep(2 * time.Second)
		require.NoError(t, second.Context().Err(), "the admission timeout must not cancel ongoing work")
		require.Len(t, gate.active, 1)
		releaseSecond()
		require.Empty(t, gate.active)
	})
}

func TestLargeRequestBodyAdmissionTimeoutAndCancellationReleaseQueue(t *testing.T) {
	for _, cancelQueued := range []bool{false, true} {
		name := "timeout"
		if cancelQueued {
			name = "canceled"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				gate := NewLargeRequestBodyGate(2, 1, 1, time.Second)
				first, _, releaseFirst := newAdmissionRequest(t, context.Background(), gate, "first")
				defer releaseFirst()
				_, err := ReadRequestBodyWithPrealloc(first)
				require.NoError(t, err)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				queued, count, releaseQueued := newAdmissionRequest(t, ctx, gate, "queued")
				defer releaseQueued()
				done := make(chan error, 1)
				go func() { _, err := ReadRequestBodyWithPrealloc(queued); done <- err }()
				synctest.Wait()
				require.Len(t, gate.waiters, 1)
				want := ErrLargeRequestBodyBusy
				if cancelQueued {
					cancel()
					want = context.Canceled
				}
				require.ErrorIs(t, <-done, want)
				require.Zero(t, count.read)
				require.Empty(t, gate.waiters)
				require.Len(t, gate.active, 1)
			})
		})
	}
}

func TestLargeRequestBodyAdmissionUnknownLengthStopsAtBoundary(t *testing.T) {
	const threshold = 1024
	gate := NewLargeRequestBodyGate(threshold, 1, 1, time.Minute)
	large := strings.Repeat("x", 2*threshold)
	first, _, releaseFirst := newAdmissionRequest(t, context.Background(), gate, large)
	defer releaseFirst()
	_, err := ReadRequestBodyWithPrealloc(first)
	require.NoError(t, err)
	// A small Content-Length (if a wrapper gets this wrong) must not be
	// trusted over actual bytes; a normal lengthless upload uses -1.
	for _, advertised := range []int64{-1, threshold - 1} {
		unknown, count, releaseUnknown := newAdmissionRequest(t, context.Background(), gate, large)
		defer releaseUnknown()
		unknown.ContentLength = advertised
		budget := NewBodyMemoryBudget(1 << 20)
		ctx, releaseBudget := WithRequestBodyMemoryBudget(unknown.Context(), budget)
		defer releaseBudget()
		_, err = ReadRequestBodyWithPrealloc(unknown.WithContext(ctx))
		require.ErrorIs(t, err, ErrLargeRequestBodyBusy)
		require.Equal(t, threshold+1, count.read)
		require.Zero(t, budget.used, "partial buffers must be refunded")
		require.Empty(t, gate.waiters)
	}
	releaseFirst()
	unknown, _, releaseUnknown := newAdmissionRequest(t, context.Background(), gate, large)
	defer releaseUnknown()
	unknown.ContentLength = -1
	body, err := ReadRequestBodyWithPrealloc(unknown)
	require.NoError(t, err)
	require.Equal(t, large, string(body))
	require.Len(t, gate.active, 1)
}

func TestLargeRequestBodyAdmissionDecodedAndNormalizedSizes(t *testing.T) {
	const threshold = 2048
	large := strings.Repeat("x", 2*threshold)
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	_, err := gz.Write([]byte(large))
	require.NoError(t, err)
	require.NoError(t, gz.Close())
	require.Less(t, compressed.Len(), threshold)
	gate := NewLargeRequestBodyGate(threshold, 1, 1, time.Minute)
	first, _, releaseFirst := newAdmissionRequest(t, context.Background(), gate, large)
	defer releaseFirst()
	_, err = ReadRequestBodyWithPrealloc(first)
	require.NoError(t, err)

	for _, limit := range []int64{threshold, 1 << 20} {
		req, _, release := newAdmissionRequest(t, context.Background(), gate, compressed.String())
		defer release()
		req.Header.Set("Content-Encoding", "gzip")
		budget := NewBodyMemoryBudget(1 << 20)
		ctx, releaseBudget := WithRequestBodyMemoryBudget(req.Context(), budget)
		defer releaseBudget()
		req = WithDecompressedRequestLimit(req.WithContext(ctx), limit)
		_, err = ReadRequestBodyWithPrealloc(req)
		if limit == threshold {
			var sizeErr *http.MaxBytesError
			require.ErrorAs(t, err, &sizeErr)
			require.Equal(t, limit, sizeErr.Limit)
		} else {
			require.ErrorIs(t, err, ErrLargeRequestBodyBusy)
		}
		require.Zero(t, budget.used)
		require.Empty(t, gate.waiters)
	}

	controlBody := `{"input":"` + strings.Repeat("\x01", threshold/2) + `"}`
	control, _, releaseControl := newAdmissionRequest(t, context.Background(), gate, controlBody)
	defer releaseControl()
	_, err = ReadLenientJSONRequestBodyWithPrealloc(control, 1<<20)
	require.ErrorIs(t, err, ErrLargeRequestBodyBusy)

	releaseFirst()
	t.Run("raw and decoded representations use one slot", func(t *testing.T) {
		// A stored gzip payload is bigger than the gate threshold on the wire
		// and when decoded, but does not acquire twice.
		compressed.Reset()
		gz, err := gzip.NewWriterLevel(&compressed, gzip.NoCompression)
		require.NoError(t, err)
		_, err = gz.Write([]byte(large))
		require.NoError(t, err)
		require.NoError(t, gz.Close())
		require.Greater(t, compressed.Len(), threshold)
		req, _, release := newAdmissionRequest(t, context.Background(), gate, compressed.String())
		defer release()
		req.Header.Set("Content-Encoding", "gzip")
		body, err := ReadRequestBodyWithPrealloc(req)
		require.NoError(t, err)
		require.Equal(t, large, string(body))
		require.Len(t, gate.active, 1)
	})
}

func TestLargeRequestBodyAdmissionDetachesUntilBothOwnersFinish(t *testing.T) {
	for _, budgetLimit := range []int64{0, 4096} {
		for _, handlerFinishesFirst := range []bool{false, true} {
			gate := NewLargeRequestBodyGate(2, 1, 0, 0)
			req, _, releaseHandler := newAdmissionRequest(t, context.Background(), gate, "large")
			defer releaseHandler()
			ctx, releaseBudget := WithRequestBodyMemoryBudget(req.Context(), NewBodyMemoryBudget(budgetLimit))
			defer releaseBudget()
			body, err := ReadRequestBodyWithPrealloc(req.WithContext(ctx))
			require.NoError(t, err)
			_, detachedRelease, err := DetachRequestBodyMemory(ctx, int64(len(body)))
			require.NoError(t, err)
			defer detachedRelease()
			if handlerFinishesFirst {
				releaseBudget()
				releaseHandler()
			} else {
				detachedRelease()
			}
			require.Len(t, gate.active, 1)
			attempt, count, releaseAttempt := newAdmissionRequest(t, context.Background(), gate, "other")
			defer releaseAttempt()
			_, err = ReadRequestBodyWithPrealloc(attempt)
			require.ErrorIs(t, err, ErrLargeRequestBodyBusy)
			require.Zero(t, count.read)
			releaseBudget()
			releaseHandler()
			detachedRelease()
			require.Empty(t, gate.active)
			_, err = ReadRequestBodyWithPrealloc(attempt)
			require.NoError(t, err)
		}
	}
}

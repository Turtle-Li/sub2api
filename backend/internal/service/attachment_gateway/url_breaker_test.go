package attachment_gateway

import (
	"bytes"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestURLBreakerWindowProbeAndRecovery(t *testing.T) {
	now := time.Unix(100, 0)
	b := &URLBreaker{now: func() time.Time { return now }}
	late, _ := b.Acquire()
	fail := func() time.Duration {
		p, _ := b.Acquire()
		require.NotNil(t, p)
		_, cooldown := p.Finish(URLDownloadFailed)
		p.Finish(URLDownloadFailed)
		return cooldown
	}
	require.Zero(t, fail())
	now = now.Add(2*time.Minute + time.Second)
	require.Zero(t, fail())
	now = now.Add(time.Minute)
	require.Equal(t, 10*time.Minute, fail())
	late.Finish(URLDownloaded)
	for i, wait := range []time.Duration{10 * time.Minute, 30 * time.Minute, time.Hour, time.Hour} {
		now = now.Add(wait - time.Nanosecond)
		p, state := b.Acquire()
		require.Nil(t, p)
		require.Equal(t, "open", state)
		now = now.Add(time.Nanosecond)
		var wg sync.WaitGroup
		permits := make(chan *URLPermit, 128)
		for range cap(permits) {
			wg.Go(func() {
				if p, _ := b.Acquire(); p != nil {
					permits <- p
				}
			})
		}
		wg.Wait()
		require.Len(t, permits, 1)
		(<-permits).Finish(URLInconclusive)
		p, state = b.Acquire()
		require.Equal(t, "half_open", state)
		if i == 3 {
			p.Finish(URLDownloaded)
		} else {
			p.Finish(URLDownloadFailed)
		}
	}
	require.Zero(t, fail())
	require.Equal(t, 10*time.Minute, fail())
}

func TestURLFallbackRestoresOnlyPublishedImages(t *testing.T) {
	g := planFixtureGateway(t)
	e, err := NewURLExternalizer(URLConfig{Enabled: true, MinBodyBytes: 1}, &recordingObjectStorage{})
	require.NoError(t, err)
	image := planFixturePNG(t, 7, 160<<10)
	p := g.PlanRewrite(planFixtureBody(image, image), e, false)
	require.Equal(t, 2, p.Optimize(t.Context()).OptimizedImageCount)
	expected := p.InlineBody()
	r := p.Externalize(t.Context(), nil)
	require.NotNil(t, r.Fallback)
	inline, ok := r.Fallback.Restore(r.Body, int64(len(expected)), true)
	require.True(t, ok)
	require.Equal(t, expected, inline)
	inline, ok = r.Fallback.Restore(r.Body, int64(len(expected)-1), true)
	require.True(t, ok)
	require.Nil(t, inline)
	mixed := bytes.Replace(r.Body, []byte(`{`), []byte(`{"file_url":"https://client.invalid/file",`), 1)
	_, ok = r.Fallback.Restore(mixed, 0, true)
	require.False(t, ok)
	// A mapped payload with the same total but a missing URL and an extra
	// occurrence of a different one is not the published set.
	distinct := &URLFallback{count: 2, images: map[string]publishedImage{"a": {occurrences: 1}, "b": {occurrences: 1}}}
	_, ok = distinct.Restore([]byte(`[{"image_url":"a"},{"image_url":"a"}]`), 0, true)
	require.False(t, ok)
	r.Fallback.DropImages()
	for _, im := range r.Fallback.images {
		require.Nil(t, im.webp)
		require.Empty(t, im.value)
	}
	inline, ok = r.Fallback.Restore(r.Body, 0, true)
	require.True(t, ok)
	require.Nil(t, inline)
}

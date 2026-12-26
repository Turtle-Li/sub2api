package service

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func (s *MediaToolsService) SetUpscalerForTest(u mediaToolsUpscaler) {
	s.upscaler = u
	s.upscaleEnabled = u != nil
}

type stubToolsUpscaler struct {
	calls int
	fail  bool
	scale int
}

func (*stubToolsUpscaler) Active() bool { return true }
func (u *stubToolsUpscaler) Upscale(_ context.Context, _ []byte, scale int) (*ImageUpscaleResult, error) {
	u.calls++
	u.scale = scale
	if u.fail {
		return nil, errors.New("https://private.example/token")
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2*scale, scale)), nil); err != nil {
		return nil, err
	}
	return &ImageUpscaleResult{Data: b.Bytes(), URL: "https://private.example/token"}, nil
}

func TestMediaToolsUpscaleQuota(t *testing.T) {
	cfg := mediaConfig("")
	cfg.MediaTools.Enabled = false
	cfg.MediaTools.MaxImageBytes = 16 << 20
	cfg.MediaTools.UpscaleDailyLimit = 1
	cfg.MediaTools.PerMinuteLimit = 2
	cache := newStubMediaToolsQuotaCache()
	s := NewMediaToolsService(cfg, cache)
	u := &stubToolsUpscaler{}
	s.SetUpscalerForTest(u)
	now := time.Date(2026, 12, 26, 15, 59, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	ctx := t.Context()
	q, err := s.QuotaSnapshot(ctx, 7)
	require.NoError(t, err)
	require.False(t, q.Enabled)
	require.False(t, q.Available)
	require.True(t, q.Upscale.Available)
	require.Equal(t, []int{2, 4}, q.Upscale.Scales)
	_, err = s.Run(ctx, 7, mediaInput())
	require.ErrorIs(t, err, ErrMediaToolsDisabled)
	makePNG := func(w, h int) []byte {
		var b bytes.Buffer
		require.NoError(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))))
		return b.Bytes()
	}
	in := MediaToolsInput{Tool: "upscale", Scale: 4}
	for _, im := range [][]byte{makePNG(2049, 1), makePNG(2048, 1025)} {
		in.Image = im
		_, err = s.Run(ctx, 7, in)
		require.ErrorIs(t, err, ErrMediaToolsUpscaleSize)
	}
	in.Image = makePNG(2, 1)
	in.Scale = 3
	_, err = s.Run(ctx, 7, in)
	require.ErrorIs(t, err, ErrMediaToolsInvalidInput)
	require.Empty(t, cache.counts)
	in.Scale = 4
	u.fail = true
	_, err = s.Run(ctx, 7, in)
	require.ErrorIs(t, err, ErrMediaToolsUnavailable)
	require.NotContains(t, err.Error(), "private")
	require.Zero(t, cache.counts["media_tools:quota:upscale:7:20261226"])
	require.Equal(t, 1, cache.counts[s.window(7).minute])
	u.fail = false
	got, err := s.Run(ctx, 7, in)
	require.NoError(t, err)
	require.Equal(t, 4, u.scale)
	require.Equal(t, "8x4", got.OutputSize)
	require.Equal(t, "Real-ESRGAN", got.Model)
	_, err = png.Decode(bytes.NewReader(got.PNG))
	require.NoError(t, err)
	q, err = s.QuotaSnapshot(ctx, 7)
	require.NoError(t, err)
	require.Zero(t, q.Upscale.Remaining)
	require.Equal(t, 1, q.Upscale.Used)
	require.Zero(t, q.Image.Used)
	_, _, err = s.reserve(ctx, 7, false)
	require.ErrorIs(t, err, ErrMediaToolsRateLimited)
	now = now.Add(time.Minute)
	in.Scale = 2
	_, err = s.Run(ctx, 7, in)
	require.NoError(t, err)
	_, err = s.Run(ctx, 7, in)
	require.ErrorIs(t, err, ErrMediaToolsQuotaExceeded)
	require.Equal(t, 3, u.calls)
}

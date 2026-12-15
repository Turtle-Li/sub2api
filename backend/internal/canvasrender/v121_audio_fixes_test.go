package canvasrender

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestComputeBGMClimaxStartOffsetLoopMS(t *testing.T) {
	t.Parallel()

	// 10s BGM with climax at 8s aligned to a 20s video whose climax shot starts at 3s:
	// non-loop clips to 0, whereas loop uses cyclic modulo -> 5000ms.
	require.Equal(t, 0, ComputeBGMClimaxStartOffsetMS(10_000, 8_000, 20_000, 3_000))
	require.Equal(t, 5_000, ComputeBGMClimaxStartOffsetLoopMS(10_000, 8_000, 3_000))
	// Wrap-around case: climax at 2s aligned to shot at 5s on 10s BGM -> (2-5) mod 10 = 7s.
	require.Equal(t, 7_000, ComputeBGMClimaxStartOffsetLoopMS(10_000, 2_000, 5_000))
}

func TestExecuteShortBGMNoLoopAndTinyTransitionAndVoiceoverTrim(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed in test environment")
	}
	ffprobePath, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed in test environment")
	}

	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Generate two 1.5s video clips (no audio), a 3s voiceover (longer than clip 1), and a 1s BGM.
	makeVideo := func(name string) {
		cmd := exec.CommandContext(ctx, ffmpegPath, "-y", "-f", "lavfi", "-i", "color=c=black:s=320x180:r=30:d=1.5", "-c:v", "libx264", "-pix_fmt", "yuv420p", filepath.Join(dir, name))
		out, runErr := cmd.CombinedOutput()
		require.NoError(t, runErr, string(out))
	}
	makeTone := func(name string, dur string, freq string) {
		cmd := exec.CommandContext(ctx, ffmpegPath, "-y", "-f", "lavfi", "-i", "sine=frequency="+freq+":duration="+dur, "-ar", "48000", "-ac", "2", filepath.Join(dir, name))
		out, runErr := cmd.CombinedOutput()
		require.NoError(t, runErr, string(out))
	}
	makeVideo("clip0.mp4")
	makeVideo("clip1.mp4")
	makeTone("vo0.wav", "3.0", "440")
	makeTone("bgm_short.wav", "1.0", "220")

	// 1. Short non-loop BGM with fade_out_ms + tiny 50ms transition (falls back to concat with 0 drift) + long voiceover.
	res, err := Execute(ctx, dir, RenderPlan{
		JobID:       "test-short-bgm",
		AspectRatio: "16:9",
		Resolution:  "720p",
		FitMode:     "cover",
		Clips: []RenderClip{
			{VideoFile: "clip0.mp4", VideoVolume: 0, VoiceoverFile: "vo0.wav", VoiceoverVolume: 1.0},
			{VideoFile: "clip1.mp4", VideoVolume: 0, Transition: "fade", TransitionMS: 50},
		},
		BGM: &RenderBGM{
			AudioFile: "bgm_short.wav",
			Volume:    0.3,
			FadeInMS:  200,
			FadeOutMS: 400,
			Loop:      false,
			Ducking:   true,
		},
	}, ExecuteOptions{FFmpegBin: ffmpegPath, FFprobeBin: ffprobePath, Threads: 1, Timeout: 25 * time.Second})
	require.NoError(t, err)
	require.Greater(t, res.ByteSize, int64(0))
	// With tiny 50ms transition normalized to 0, full duration stays ~3.0s (not drifted to 2.95s).
	require.GreaterOrEqual(t, res.DurationMS, 2900)
	require.LessOrEqual(t, res.DurationMS, 3150)

	// 2. Non-loop BGM with start_offset_ms >= duration must fail with ErrInvalidPlan instead of producing 0 samples.
	_, err = Execute(ctx, dir, RenderPlan{
		JobID:       "test-offset-oob",
		AspectRatio: "16:9",
		Resolution:  "720p",
		Clips: []RenderClip{
			{VideoFile: "clip0.mp4", VideoVolume: 0},
		},
		BGM: &RenderBGM{
			AudioFile:     "bgm_short.wav",
			StartOffsetMS: 2000,
			Volume:        0.3,
			Loop:          false,
		},
	}, ExecuteOptions{FFmpegBin: ffmpegPath, FFprobeBin: ffprobePath, Threads: 1, Timeout: 20 * time.Second})
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrInvalidPlan))
}

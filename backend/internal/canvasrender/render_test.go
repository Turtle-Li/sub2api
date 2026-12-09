package canvasrender

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSignatureAndOverlayInspection(t *testing.T) {
	now := time.Now().UTC()
	spec := []byte(`{"job_id":"test-1"}`)
	ts, sig := SignPayload("top-secret-key", now, spec)
	require.True(t, VerifyPayload("top-secret-key", ts, sig, spec, now.Add(30*time.Second)))
	require.False(t, VerifyPayload("wrong-key", ts, sig, spec, now))
	require.False(t, VerifyPayload("top-secret-key", ts, sig, []byte(`{"job_id":"tampered"}`), now))
	require.False(t, VerifyPayload("top-secret-key", ts, sig, spec, now.Add(10*time.Minute)))

	// Valid transparent PNG
	img := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	img.Set(10, 10, color.NRGBA{R: 255, G: 128, B: 0, A: 200})
	var pngBuf bytes.Buffer
	require.NoError(t, png.Encode(&pngBuf, img))
	info, err := InspectOverlayImage(pngBuf.Bytes())
	require.NoError(t, err)
	require.Equal(t, "image/png", info.MimeType)
	require.Equal(t, 64, info.Width)
	require.Equal(t, 32, info.Height)

	// Safe SVG passes; scripted / external-link SVG is rejected.
	safeSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 40"><rect width="120" height="40" fill="#14b8a6"/></svg>`)
	svgInfo, err := InspectOverlayImage(safeSVG)
	require.NoError(t, err)
	require.Equal(t, "image/svg+xml", svgInfo.MimeType)
	require.Equal(t, 120, svgInfo.Width)

	evilSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	_, err = InspectOverlayImage(evilSVG)
	require.ErrorIs(t, err, ErrUnsafeSVG)

	extSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><image href="https://evil.example/x.png"/></svg>`)
	_, err = InspectOverlayImage(extSVG)
	require.ErrorIs(t, err, ErrUnsafeSVG)
}

func TestBuildASSAllPresetsAndEscaping(t *testing.T) {
	for _, style := range []string{"cinematic", "outline", "pill", "bold_short"} {
		ass := BuildASS(RenderSubtitles{
			Enabled: true,
			Style:   style,
			Cues: []RenderSubtitleCue{
				{StartMS: 0, EndMS: 2500, Text: "暴雨霓虹夜巷，侦探发现一枚发光怀表。{ignore}"},
			},
		}, 1280, 720, "Noto Sans CJK SC")
		require.Contains(t, ass, "[V4+ Styles]")
		require.Contains(t, ass, "Dialogue: 0,0:00:00.00,0:00:02.50")
		require.Contains(t, ass, `\{ignore\}`)
	}
}

func TestFFmpegEndToEndRenderWithCrossfadeVoiceoverBGMDuckingSubtitlesAndLogo(t *testing.T) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed in test environment")
	}
	ffprobeBin, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed in test environment")
	}

	dir := t.TempDir()
	// Generate two 2s synthetic MP4 clips (clip1 with audio, clip2 silent to exercise silent-clip fallback).
	cmd1 := exec.Command(ffmpegBin, "-y", "-f", "lavfi", "-i", "color=c=0x1e293b:s=640x360:r=24:d=2",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", filepath.Join(dir, "clip1.mp4"))
	out1, err := cmd1.CombinedOutput()
	require.NoError(t, err, string(out1))

	cmd2 := exec.Command(ffmpegBin, "-y", "-f", "lavfi", "-i", "color=c=0x0f766e:s=640x360:r=30:d=2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", filepath.Join(dir, "clip2.mp4"))
	out2, err := cmd2.CombinedOutput()
	require.NoError(t, err, string(out2))

	// Synthesize a 1.5s voiceover WAV and a built-in preset BGM WAV.
	voBytes, _, _, ok := LoadPresetBGMBytes("", "bright-brand")
	require.True(t, ok)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "vo1.wav"), voBytes[:min(len(voBytes), 44+24000*4)], 0o600))
	bgmBytes, _, _, ok := LoadPresetBGMBytes("", "cinematic-horizon")
	require.True(t, ok)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bgm.wav"), bgmBytes, 0o600))

	// Create a transparent PNG logo.
	logo := image.NewNRGBA(image.Rect(0, 0, 96, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 96; x++ {
			logo.Set(x, y, color.NRGBA{R: 20, G: 184, B: 166, A: 220})
		}
	}
	var logoBuf bytes.Buffer
	require.NoError(t, png.Encode(&logoBuf, logo))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "logo.png"), logoBuf.Bytes(), 0o600))

	plan := RenderPlan{
		JobID:       "e2e-test",
		AspectRatio: "16:9",
		Resolution:  "720p",
		FitMode:     "cover",
		Clips: []RenderClip{
			{VideoFile: "clip1.mp4", VideoVolume: 0.4, VoiceoverFile: "vo1.wav", VoiceoverVolume: 1.0},
			{VideoFile: "clip2.mp4", VideoVolume: 1.0, Transition: "fade", TransitionMS: 400},
		},
		BGM: &RenderBGM{
			AudioFile: "bgm.wav",
			Volume:    0.25,
			FadeInMS:  500,
			FadeOutMS: 600,
			Loop:      true,
			Ducking:   true,
		},
		Subtitles: &RenderSubtitles{
			Enabled: true,
			Style:   "outline",
			Cues: []RenderSubtitleCue{
				{StartMS: 0, EndMS: 1800, Text: "第一镜测试旁白字幕"},
				{StartMS: 1800, EndMS: 3500, Text: "第二镜叠化衔接字幕"},
			},
		},
		Overlays: []RenderOverlay{
			{ImageFile: "logo.png", Position: "top-right", MarginPct: 4, ScalePct: 12, Opacity: 0.9, Timing: "all"},
		},
		OutroCard: &RenderOutroCard{
			Enabled:    true,
			Title:      "Sub2API Studio",
			Subtitle:   "AI 无限画布成片测试",
			ImageFile:  "logo.png",
			DurationMS: 1500,
			BgColor:    "#0F172A",
		},
	}

	res, err := Execute(context.Background(), dir, plan, ExecuteOptions{
		FFmpegBin:  ffmpegBin,
		FFprobeBin: ffprobeBin,
		Threads:    2,
		Timeout:    60 * time.Second,
	})
	require.NoError(t, err)
	require.Greater(t, res.ByteSize, int64(10_000))
	require.GreaterOrEqual(t, res.DurationMS, 4500)

	probed, err := ProbeMediaFile(context.Background(), ffprobeBin, res.OutputPath)
	require.NoError(t, err)
	require.True(t, probed.HasVideo)
	require.True(t, probed.HasAudio)
}

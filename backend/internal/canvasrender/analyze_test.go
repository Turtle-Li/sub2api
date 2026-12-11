package canvasrender

import (
	"bytes"
	"encoding/binary"
	"math"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func energyFixtureWAV() []byte {
	const n = analysisHz * 4
	var b bytes.Buffer
	_, _ = b.WriteString("RIFF")
	write := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	write(uint32(36 + n*2))
	_, _ = b.WriteString("WAVEfmt ")
	write(uint32(16))
	write(uint16(1))
	write(uint16(1))
	write(uint32(analysisHz))
	write(uint32(analysisHz * 2))
	write(uint16(2))
	write(uint16(16))
	_, _ = b.WriteString("data")
	write(uint32(n * 2))
	for i := range n {
		gain := 1000.0
		if i >= analysisHz {
			gain = 7000
		}
		if i >= analysisHz*2 {
			gain = 22000
		}
		if i >= analysisHz*3 {
			gain = 1000
		}
		write(int16(gain * math.Sin(float64(i)*2*math.Pi*440/analysisHz)))
	}
	return b.Bytes()
}

func TestAnalyzeAudioEnergyPCMAndFallback(t *testing.T) {
	data := energyFixtureWAV()
	actual, err := AnalyzeAudioBytes(t.Context(), data, "wav")
	require.NoError(t, err)
	t.Setenv("PATH", t.TempDir())
	fallback, err := AnalyzeAudioBytes(t.Context(), data, "wav")
	require.NoError(t, err)
	for _, a := range []AudioEnergyAnalysis{actual, fallback} {
		require.Len(t, a.EnergyCurve, 96)
		require.Equal(t, 4000, a.DurationMS)
		require.Less(t, a.EnergyCurve[5], a.EnergyCurve[30])
		require.Less(t, a.EnergyCurve[30], a.EnergyCurve[60])
		require.InDelta(t, 2000, a.ClimaxMS, 350.0)
		require.LessOrEqual(t, a.IntroMS, a.BuildMS)
		require.LessOrEqual(t, a.BuildMS, a.ClimaxMS)
	}
}

func TestAnalyzeMP3FallbackAndAudioMagic(t *testing.T) {
	b := make([]byte, 417*10)
	for i := 0; i < 10; i++ {
		copy(b[i*417:], []byte{255, 251, 144, 0})
	}
	require.True(t, LooksLikeMP3(b))
	require.False(t, LooksLikeMP3([]byte("ID3xnot a music file")))
	t.Setenv("PATH", t.TempDir())
	a, err := AnalyzeAudioBytes(t.Context(), b, "mp3")
	require.NoError(t, err)
	require.Len(t, a.EnergyCurve, 96)
	require.InDelta(t, 261, a.DurationMS, 2)
}

func TestClimaxOffsetClamp(t *testing.T) {
	require.Equal(t, 1234, ComputeBGMClimaxStartOffsetMS(7000, 2234, 3000, 1000))
	require.Zero(t, ComputeBGMClimaxStartOffsetMS(6000, 500, 3000, 1000))
	require.Equal(t, 3000, ComputeBGMClimaxStartOffsetMS(6000, 5000, 3000, 1000))
	require.Zero(t, ComputeBGMClimaxStartOffsetMS(2000, 1990, 3000, 1000))
}

func TestSnapBGMStartToBreathDipMS(t *testing.T) {
	curve := []float64{.8, .65, .17, .65, .84, .08, .76, .89}
	require.Equal(t, 2500, SnapBGMStartToBreathDipMS(curve, 8000, 2800, 650, 650))
	require.Equal(t, 5500, SnapBGMStartToBreathDipMS(curve, 8000, 5200, 0, 650))
	require.Equal(t, 2800, SnapBGMStartToBreathDipMS(curve, 8000, 2800, 200, 650), "outside of the search range")
	require.Equal(t, 5200, SnapBGMStartToBreathDipMS(curve, 8000, 5200, 650, 0), "cannot move past the latest allowed start")
	require.Equal(t, 2500, SnapBGMStartToBreathDipMS([]float64{.8, .17, .17, .8}, 4000, 2200, 800, 800), "choose closest edge of a flat valley")
	require.Equal(t, 2800, SnapBGMStartToBreathDipMS([]float64{.5, .5, .5, .5}, 8000, 2800, 650, 650))
	require.Equal(t, 2800, SnapBGMStartToBreathDipMS(nil, 8000, 2800, 650, 650))
	require.Zero(t, SnapBGMStartToBreathDipMS(curve, 8000, 0, 650, 3500))
}

func TestBGMRenderOffsetAndLoopWrapAround(t *testing.T) {
	ff, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip("ffmpeg unavailable")
	}
	fp, e := exec.LookPath("ffprobe")
	if e != nil {
		t.Skip("ffprobe unavailable")
	}
	d := t.TempDir()
	video := filepath.Join(d, "video.mp4")
	bgm := filepath.Join(d, "bgm.wav")
	run := func(args ...string) []byte {
		o, e := exec.CommandContext(t.Context(), ff, args...).Output()
		require.NoError(t, e)
		return o
	}
	run("-y", "-f", "lavfi", "-i", "color=s=160x90:r=24:d=1", "-pix_fmt", "yuv420p", video)
	run("-y", "-f", "lavfi", "-i", `aevalsrc=if(lt(t\,0.5)\,0.8\,0.12)*sin(2*PI*220*t):s=48000:d=1`, bgm)
	require.Contains(t, buildBGMInputFilter(2, 750, 1, 1), "atrim=start_sample=36000:end_sample=84000,asetpts=N/SR/TB")
	p := RenderPlan{AspectRatio: "16:9", Resolution: "720p", Clips: []RenderClip{{VideoFile: "video.mp4"}}, BGM: &RenderBGM{AudioFile: "bgm.wav", StartOffsetMS: 750, Volume: 1, Loop: true, FadeInMS: 80, FadeOutMS: 90}}
	out, e := Execute(t.Context(), d, p, ExecuteOptions{FFmpegBin: ff, FFprobeBin: fp, Threads: 2})
	require.NoError(t, e)
	pcm := run("-v", "error", "-i", out.OutputPath, "-map", "0:a:0", "-ar", "8000", "-ac", "1", "-f", "s16le", "-")
	envelope := analyzePCM(pcm, 8000, 1)
	// Source starts in the quiet tail, then loops into the loud head at 250 ms.
	// The final 90 ms fade must still be below the middle of the head.
	require.Less(t, envelope.EnergyCurve[12], envelope.EnergyCurve[42]*.4)
	require.Greater(t, envelope.EnergyCurve[42], 0.75)
	require.Less(t, envelope.EnergyCurve[92], envelope.EnergyCurve[42]*.4)

	// An automatic cut must use the probed length and the 400 ms overlap,
	// so the next shot begins at .6s instead of the nominal 1s.
	t.Run("automatic alignment uses transition overlap", func(t *testing.T) {
		aligned := filepath.Join(d, "aligned.wav")
		run("-y", "-f", "lavfi", "-i", `aevalsrc=if(lt(t\,1.5)\,0.12\,0.8)*sin(2*PI*220*t):s=48000:d=3`, aligned)
		p.Clips = append(p.Clips, RenderClip{VideoFile: "video.mp4", Transition: "fade", TransitionMS: 400})
		p.BGM = &RenderBGM{AudioFile: "aligned.wav", Alignment: &RenderBGMAlignment{ClimaxShotIndex: 1, AudioClimaxMS: 1500}, Volume: 1}
		out, err := Execute(t.Context(), d, p, ExecuteOptions{FFmpegBin: ff, FFprobeBin: fp, Threads: 2})
		require.NoError(t, err)
		pcm := run("-v", "error", "-i", out.OutputPath, "-map", "0:a:0", "-ar", "8000", "-ac", "1", "-f", "s16le", "-")
		envelope := analyzePCM(pcm, 8000, 1)
		require.InDelta(t, 1600, envelope.DurationMS, 50)
		require.Less(t, envelope.EnergyCurve[25], .4, "the BGM should still be quiet at about .42s")
		require.Greater(t, envelope.EnergyCurve[46], .75, "the BGM should be loud shortly after .6s")

		// Plan-provided envelope marks a dip 0.35s after the arithmetic cut.
		// The high-energy source section therefore arrives 0.35s earlier.
		p.BGM.Alignment.EnergyCurve = []float64{.4, .7, .1, .7, .9, .9}
		out, err = Execute(t.Context(), d, p, ExecuteOptions{FFmpegBin: ff, FFprobeBin: fp, Threads: 2})
		require.NoError(t, err)
		pcm = run("-v", "error", "-i", out.OutputPath, "-map", "0:a:0", "-ar", "8000", "-ac", "1", "-f", "s16le", "-")
		envelope = analyzePCM(pcm, 8000, 1)
		require.Greater(t, envelope.EnergyCurve[25], .75, "the mix uses the nearby entrance dip, not the exact offset")
	})
	t.Run("zero fade retains natural opening at zero or explicit offset", func(t *testing.T) {
		tone := filepath.Join(d, "opening.wav")
		run("-y", "-f", "lavfi", "-i", "sine=frequency=220:sample_rate=48000:duration=2", tone)
		p.Clips = p.Clips[:1]
		for _, offset := range []int{0, 250} {
			p.BGM = &RenderBGM{AudioFile: "opening.wav", StartOffsetMS: offset, FadeOutMS: 250, Volume: 1}
			out, err := Execute(t.Context(), d, p, ExecuteOptions{FFmpegBin: ff, FFprobeBin: fp, Threads: 2})
			require.NoError(t, err)
			pcm = run("-v", "error", "-i", out.OutputPath, "-map", "0:a:0", "-ar", "8000", "-ac", "1", "-f", "s16le", "-")
			envelope := analyzePCM(pcm, 8000, 1)
			require.Greater(t, envelope.EnergyCurve[4], .85, "first audio is not faded at offset %d", offset)
			require.Less(t, envelope.EnergyCurve[95], .55, "tail falls away")
		}
	})
}

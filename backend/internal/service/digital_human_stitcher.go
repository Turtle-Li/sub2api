package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	dhStitchMaxVideoBytes      = 200 << 20 // 200 MiB
	dhStitchMaxAudioBytes      = 40 << 20  // 40 MiB
	dhStitchMaxImageBytes      = 25 << 20  // 25 MiB
	dhStitchFFmpegThreads      = "2"
	dhStitchDefaultFPS         = 25
	dhStitchMinSegmentSec      = 12.0
	dhStitchI2VOverlapSec      = 0.20 // 5 frames @ 25fps for tail-frame handoff
	dhStitchMaxBrightnessShift = 0.06
)

type dhSilenceInterval struct {
	Start float64
	End   float64
}

type dhSegmentWindow struct {
	Index      int
	CoreStart  float64 // logical start in master timeline
	CoreEnd    float64 // logical end in master timeline
	Start      float64 // actual slice start (includes pre-overlap)
	End        float64 // actual slice end (includes post-overlap)
	FadeInSec  float64 // exact overlap with previous segment (0 for seg 0)
	HandoffSec float64 // for I2V chained handoff: local timestamp in this segment to extract next segment's seed frame
}

type dhMediaProbe struct {
	Width    int
	Height   int
	Duration float64
	FPS      float64
}

type dhSeamLumaStats struct {
	YAvg float64
	OK   bool
}

var (
	reSilenceStart = regexp.MustCompile(`silence_start:\s*([0-9]+(?:\.[0-9]+)?)`)
	reSilenceEnd   = regexp.MustCompile(`silence_end:\s*([0-9]+(?:\.[0-9]+)?)`)
	reYAvg         = regexp.MustCompile(`lavfi\.signalstats\.YAVG=([0-9]+(?:\.[0-9]+)?)`)
)

func quantizeFrame(sec float64, fps int, align16Frames bool) float64 {
	if fps <= 0 {
		fps = dhStitchDefaultFPS
	}
	step := 1.0 / float64(fps)
	if align16Frames {
		step = 16.0 / float64(fps)
	}
	return math.Round(sec/step) * step
}

// parseSilenceIntervals extracts [start, end] silence windows from FFmpeg
// silencedetect stderr output.
func parseSilenceIntervals(stderr string, totalDur float64) []dhSilenceInterval {
	lines := strings.Split(stderr, "\n")
	var out []dhSilenceInterval
	var curStart float64
	hasStart := false
	for _, line := range lines {
		if m := reSilenceStart.FindStringSubmatch(line); len(m) == 2 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				curStart = v
				hasStart = true
			}
			continue
		}
		if m := reSilenceEnd.FindStringSubmatch(line); len(m) == 2 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && hasStart {
				if v > curStart {
					out = append(out, dhSilenceInterval{Start: curStart, End: v})
				}
				hasStart = false
			}
		}
	}
	if hasStart && totalDur > curStart {
		out = append(out, dhSilenceInterval{Start: curStart, End: totalDur})
	}
	return out
}

// planDigitalHumanSegments divides a long audio track (> threshold) into balanced
// segments snapped to natural silence/breath midpoints so mouth state is closed/neutral
// at every seam, preventing mouth jitter and expression teleport.
func planDigitalHumanSegments(
	totalDur float64,
	silences []dhSilenceInterval,
	targetSec float64,
	overlapSec float64,
	fps int,
	isPortraitI2V bool,
	align16Frames bool,
) []dhSegmentWindow {
	if fps <= 0 {
		fps = dhStitchDefaultFPS
	}
	if targetSec < 15 {
		targetSec = 40
	}
	if totalDur <= targetSec+2.0 {
		return []dhSegmentWindow{{
			Index:     0,
			CoreStart: 0,
			CoreEnd:   totalDur,
			Start:     0,
			End:       totalDur,
		}}
	}

	n := max(2, int(math.Ceil(totalDur/targetSec)))
	// Guarantee balanced chunks with every chunk >= dhStitchMinSegmentSec.
	for n > 2 && totalDur/float64(n) < dhStitchMinSegmentSec {
		n--
	}

	idealLen := totalDur / float64(n)
	searchRadius := math.Min(7.0, idealLen*0.25)

	cuts := make([]float64, 0, n-1)
	prevCut := 0.0
	for i := 1; i < n; i++ {
		nominal := idealLen * float64(i)
		minCut := math.Max(prevCut+dhStitchMinSegmentSec, nominal-searchRadius)
		maxCut := math.Min(totalDur-dhStitchMinSegmentSec*float64(n-i), nominal+searchRadius)
		if maxCut <= minCut {
			cut := quantizeFrame(nominal, fps, align16Frames)
			if cut <= prevCut+4.0 {
				cut = nominal
			}
			cuts = append(cuts, cut)
			prevCut = cut
			continue
		}

		bestCut := nominal
		bestScore := -1e9
		for _, iv := range silences {
			lo := math.Max(iv.Start, minCut)
			hi := math.Min(iv.End, maxCut)
			if hi < lo {
				continue
			}
			mid := (lo + hi) * 0.5
			dur := iv.End - iv.Start
			// Prefer wider pauses closer to nominal cut point.
			score := dur*2.0 - math.Abs(mid-nominal)*0.12
			if score > bestScore {
				bestScore = score
				bestCut = mid
			}
		}

		cut := quantizeFrame(bestCut, fps, align16Frames)
		if cut < minCut {
			cut = quantizeFrame(minCut, fps, align16Frames)
		}
		if cut > maxCut {
			cut = quantizeFrame(maxCut, fps, align16Frames)
		}
		if cut <= prevCut+4.0 || cut >= totalDur-4.0 {
			cut = nominal
		}
		cuts = append(cuts, cut)
		prevCut = cut
	}

	// Quantize overlap to an even number of frames for V2V symmetric half-overlaps,
	// or exact frame count for I2V chained tail-frame overlaps.
	if isPortraitI2V {
		if overlapSec <= 0 {
			overlapSec = dhStitchI2VOverlapSec
		}
		overlapSec = math.Min(overlapSec, 0.32)
		overlapSec = quantizeFrame(overlapSec, fps, false)
	} else {
		if overlapSec < 0 {
			overlapSec = 0
		}
		if overlapSec > 0.80 {
			overlapSec = 0.80
		}
		// Ensure half-overlap is also an exact multiple of 1/fps.
		halfFrames := math.Round((overlapSec * 0.5) * float64(fps))
		overlapSec = (2.0 * halfFrames) / float64(fps)
	}

	windows := make([]dhSegmentWindow, 0, len(cuts)+1)
	boundaries := make([]float64, 0, len(cuts)+2)
	boundaries = append(boundaries, 0)
	boundaries = append(boundaries, cuts...)
	boundaries = append(boundaries, totalDur)

	for i := 0; i < len(boundaries)-1; i++ {
		coreStart := boundaries[i]
		coreEnd := boundaries[i+1]
		win := dhSegmentWindow{
			Index:     i,
			CoreStart: coreStart,
			CoreEnd:   coreEnd,
		}
		if isPortraitI2V {
			// Chained tail-frame handoff:
			// Seg i starts at exact coreStart (seeded from Seg i-1's frame at coreStart),
			// and extends by overlapSec past coreEnd (except last segment) so Seg i and Seg i+1
			// share identical frame pose + audio over [coreEnd, coreEnd+overlapSec].
			win.Start = coreStart
			if i < len(boundaries)-2 {
				win.End = math.Min(totalDur, coreEnd+overlapSec)
				win.HandoffSec = coreEnd - win.Start
			} else {
				win.End = totalDur
			}
			if i > 0 {
				win.FadeInSec = math.Min(overlapSec, math.Max(0, windows[i-1].End-win.Start))
			}
		} else {
			// Plate-video parallel V2V:
			// Symmetric overlap around each silence cut on the shared ping-pong plate timeline.
			half := overlapSec * 0.5
			if i > 0 {
				win.Start = math.Max(0, coreStart-half)
			} else {
				win.Start = 0
			}
			if i < len(boundaries)-2 {
				win.End = math.Min(totalDur, coreEnd+half)
			} else {
				win.End = totalDur
			}
			if i > 0 {
				win.FadeInSec = math.Max(0, windows[i-1].End-win.Start)
			}
		}
		windows = append(windows, win)
	}
	return windows
}

func runFFmpegCmd(ctx context.Context, bin string, timeout time.Duration, args ...string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 500 {
			msg = msg[len(msg)-500:]
		}
		return stderr.String(), fmt.Errorf("%s failed: %w (%s)", filepath.Base(bin), err, msg)
	}
	return stderr.String(), nil
}

func probeMediaFile(ctx context.Context, ffprobeBin, mediaPath string) (dhMediaProbe, error) {
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, ffprobeBin,
		"-v", "error",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		mediaPath,
	)
	out, err := cmd.Output()
	if err != nil {
		return dhMediaProbe{}, fmt.Errorf("ffprobe failed: %w", err)
	}
	var parsed struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecType    string `json:"codec_type"`
			Width        int    `json:"width"`
			Height       int    `json:"height"`
			Duration     string `json:"duration"`
			AvgFrameRate string `json:"avg_frame_rate"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return dhMediaProbe{}, err
	}
	var p dhMediaProbe
	if d, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && d > 0 {
		p.Duration = d
	}
	for _, st := range parsed.Streams {
		if st.CodecType == "video" {
			p.Width = st.Width
			p.Height = st.Height
			if p.Duration == 0 {
				if d, err := strconv.ParseFloat(strings.TrimSpace(st.Duration), 64); err == nil && d > 0 {
					p.Duration = d
				}
			}
			if numStr, denStr, ok := strings.Cut(st.AvgFrameRate, "/"); ok {
				num, err1 := strconv.ParseFloat(numStr, 64)
				den, err2 := strconv.ParseFloat(denStr, 64)
				if err1 == nil && err2 == nil && den > 0 && num > 0 {
					p.FPS = num / den
				}
			}
		}
	}
	if p.Duration <= 0 {
		for _, st := range parsed.Streams {
			if d, err := strconv.ParseFloat(strings.TrimSpace(st.Duration), 64); err == nil && d > 0 {
				p.Duration = d
				break
			}
		}
	}
	return p, nil
}

func detectAudioSilences(ctx context.Context, ffmpegBin, audioPath string, totalDur float64) []dhSilenceInterval {
	// Progressive thresholds: start strict for clean breath pauses, relax only if none found.
	thresholds := []struct {
		noise string
		dur   string
	}{
		{"-32dB", "0.18"},
		{"-26dB", "0.12"},
		{"-22dB", "0.08"},
	}
	for _, th := range thresholds {
		stderr, err := runFFmpegCmd(ctx, ffmpegBin, 30*time.Second,
			"-hide_banner", "-nostats",
			"-i", audioPath,
			"-af", fmt.Sprintf("silencedetect=noise=%s:d=%s", th.noise, th.dur),
			"-f", "null", "-",
		)
		if err != nil {
			continue
		}
		if ivs := parseSilenceIntervals(stderr, totalDur); len(ivs) > 0 {
			return ivs
		}
	}
	return nil
}

// prepareContinuousPlateVideo normalizes the base plate video to constant FPS
// and builds a seamless ping-pong (forward + trimmed reverse) loop whenever the
// source plate is shorter than the target audio duration, eliminating wrap-around
// head-pose teleports.
func prepareContinuousPlateVideo(ctx context.Context, ffmpegBin, ffprobeBin, srcVideo, workDir string, targetDur float64, fps int) (string, error) {
	if fps <= 0 {
		fps = dhStitchDefaultFPS
	}
	normPath := filepath.Join(workDir, "plate_norm.mp4")
	scaleFilter := fmt.Sprintf(
		"fps=%d,scale='if(gt(iw,ih),min(1920,iw),-2)':'if(gt(iw,ih),-2,min(1920,ih))',scale=trunc(iw/2)*2:trunc(ih/2)*2,setsar=1",
		fps,
	)
	if _, err := runFFmpegCmd(ctx, ffmpegBin, 3*time.Minute,
		"-y", "-threads", dhStitchFFmpegThreads,
		"-i", srcVideo, "-an",
		"-vf", scaleFilter,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "16", "-pix_fmt", "yuv420p",
		normPath,
	); err != nil {
		return "", fmt.Errorf("normalize plate video: %w", err)
	}

	probe, err := probeMediaFile(ctx, ffprobeBin, normPath)
	if err != nil || probe.Duration <= 0 {
		return "", fmt.Errorf("probe normalized plate video: %w", err)
	}
	if probe.Duration >= targetDur+0.2 {
		return normPath, nil
	}

	// Build seamless ping-pong loop: forward + reverse (trimming 1 frame on each turnaround
	// so there is no double-frame pause at direction reversal).
	frameSec := 1.0 / float64(fps)
	revStart := frameSec
	revEnd := probe.Duration - frameSec
	pingPongSrc := normPath
	if revEnd > revStart+frameSec*2 {
		revPath := filepath.Join(workDir, "plate_rev.mp4")
		if _, err := runFFmpegCmd(ctx, ffmpegBin, 3*time.Minute,
			"-y", "-threads", dhStitchFFmpegThreads,
			"-i", normPath,
			"-vf", fmt.Sprintf("trim=start=%.4f:end=%.4f,setpts=PTS-STARTPTS,reverse", revStart, revEnd),
			"-c:v", "libx264", "-preset", "veryfast", "-crf", "16", "-pix_fmt", "yuv420p",
			revPath,
		); err == nil {
			ppList := filepath.Join(workDir, "pingpong.txt")
			listBody := fmt.Sprintf("file '%s'\nfile '%s'\n", normPath, revPath)
			if writeErr := os.WriteFile(ppList, []byte(listBody), 0o600); writeErr == nil {
				ppPath := filepath.Join(workDir, "plate_pingpong.mp4")
				if _, err := runFFmpegCmd(ctx, ffmpegBin, 2*time.Minute,
					"-y", "-threads", dhStitchFFmpegThreads,
					"-f", "concat", "-safe", "0", "-i", ppList,
					"-c", "copy", ppPath,
				); err == nil {
					pingPongSrc = ppPath
				}
			}
		}
	}

	loopedPath := filepath.Join(workDir, "plate_continuous.mp4")
	if _, err := runFFmpegCmd(ctx, ffmpegBin, 3*time.Minute,
		"-y", "-threads", dhStitchFFmpegThreads,
		"-stream_loop", "-1", "-i", pingPongSrc,
		"-t", fmt.Sprintf("%.3f", targetDur+0.5),
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "16", "-pix_fmt", "yuv420p",
		loopedPath,
	); err != nil {
		return "", fmt.Errorf("loop continuous plate video: %w", err)
	}
	return loopedPath, nil
}

func extractHandoffFramePNG(ctx context.Context, ffmpegBin, videoPath string, atSec float64, outPNG string) error {
	if atSec < 0 {
		atSec = 0
	}
	_, err := runFFmpegCmd(ctx, ffmpegBin, 30*time.Second,
		"-y", "-threads", dhStitchFFmpegThreads,
		"-ss", fmt.Sprintf("%.3f", atSec),
		"-i", videoPath,
		"-frames:v", "1",
		"-vf", "format=rgb24",
		outPNG,
	)
	if err != nil {
		// Fallback to very last frame if exact seek overshot by 1 frame.
		_, err = runFFmpegCmd(ctx, ffmpegBin, 30*time.Second,
			"-y", "-threads", dhStitchFFmpegThreads,
			"-sseof", "-0.08",
			"-i", videoPath,
			"-frames:v", "1",
			"-vf", "format=rgb24",
			outPNG,
		)
	}
	return err
}

func measureClipBoundaryLuma(ctx context.Context, ffmpegBin, videoPath string, fromStart bool, clipDur float64) dhSeamLumaStats {
	startSec := 0.0
	if !fromStart {
		startSec = math.Max(0, clipDur-0.28)
	}
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, ffmpegBin,
		"-hide_banner", "-nostats",
		"-ss", fmt.Sprintf("%.3f", startSec),
		"-i", videoPath,
		"-t", "0.24",
		"-vf", "signalstats,metadata=mode=print:file=-",
		"-f", "null", "-",
	)
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return dhSeamLumaStats{}
	}
	matches := reYAvg.FindAllStringSubmatch(string(out), -1)
	if len(matches) == 0 {
		return dhSeamLumaStats{}
	}
	var sum float64
	var cnt int
	for _, m := range matches {
		if v, parseErr := strconv.ParseFloat(m[1], 64); parseErr == nil && v >= 0 && v <= 255 {
			sum += v
			cnt++
		}
	}
	if cnt == 0 {
		return dhSeamLumaStats{}
	}
	return dhSeamLumaStats{YAvg: sum / float64(cnt), OK: true}
}

// stitchDigitalHumanSegments combines rendered segment videos using overlapped
// xfade transitions + gentle cross-seam luma alignment and remuxes the untouched
// master audio track in a single clean encode pass.
func stitchDigitalHumanSegments(
	ctx context.Context,
	ffmpegBin, ffprobeBin string,
	segmentPaths []string,
	windows []dhSegmentWindow,
	masterAudioPath string,
	outPath string,
	fps int,
) error {
	if len(segmentPaths) == 0 || len(segmentPaths) != len(windows) {
		return errors.New("invalid digital human stitch inputs")
	}
	if fps <= 0 {
		fps = dhStitchDefaultFPS
	}
	if len(segmentPaths) == 1 {
		_, err := runFFmpegCmd(ctx, ffmpegBin, 3*time.Minute,
			"-y", "-threads", dhStitchFFmpegThreads,
			"-i", segmentPaths[0],
			"-i", masterAudioPath,
			"-map", "0:v:0", "-map", "1:a:0",
			"-c:v", "libx264", "-preset", "medium", "-crf", "17", "-pix_fmt", "yuv420p",
			"-c:a", "aac", "-b:a", "192k", "-shortest", "-movflags", "+faststart",
			outPath,
		)
		return err
	}

	probes := make([]dhMediaProbe, len(segmentPaths))
	for i, p := range segmentPaths {
		pr, err := probeMediaFile(ctx, ffprobeBin, p)
		if err != nil || pr.Width <= 0 || pr.Height <= 0 || pr.Duration <= 0 {
			return fmt.Errorf("probe rendered segment %d: %w", i, err)
		}
		probes[i] = pr
	}

	targetW := (probes[0].Width / 2) * 2
	targetH := (probes[0].Height / 2) * 2

	// Measure boundary luma between adjacent clips to smooth away subtle
	// per-segment diffusion brightness shifts without accumulating color drift.
	brightnessAdj := make([]float64, len(segmentPaths))
	for i := 1; i < len(segmentPaths); i++ {
		prevEnd := measureClipBoundaryLuma(ctx, ffmpegBin, segmentPaths[i-1], false, probes[i-1].Duration)
		curStart := measureClipBoundaryLuma(ctx, ffmpegBin, segmentPaths[i], true, probes[i].Duration)
		if prevEnd.OK && curStart.OK {
			effectivePrevY := prevEnd.YAvg + brightnessAdj[i-1]*219.0
			delta := (effectivePrevY - curStart.YAvg) / 219.0
			if math.Abs(delta) >= 0.008 {
				brightnessAdj[i] = clampFloat(delta, -dhStitchMaxBrightnessShift, dhStitchMaxBrightnessShift)
			}
		}
	}

	args := []string{"-y", "-threads", dhStitchFFmpegThreads}
	for _, p := range segmentPaths {
		args = append(args, "-i", p)
	}
	audioInputIdx := len(segmentPaths)
	args = append(args, "-i", masterAudioPath)

	var filters []string
	for i := range segmentPaths {
		// Normalize every segment to identical dimensions, constant FPS, SAR=1, yuv420p, PTS=0.
		chain := fmt.Sprintf("[%d:v]fps=%d,scale=%d:%d:flags=lanczos,setsar=1,format=yuv420p", i, fps, targetW, targetH)
		if math.Abs(brightnessAdj[i]) >= 0.008 {
			chain += fmt.Sprintf(",eq=brightness=%.4f", brightnessAdj[i])
		}
		chain += fmt.Sprintf(",setpts=PTS-STARTPTS[v%d]", i)
		filters = append(filters, chain)
	}

	// Chain overlapped xfade transitions; track exact cumulative timeline length so
	// every xfade offset aligns to the rendered clip boundaries with zero A/V drift.
	curLabel := "[v0]"
	curLen := probes[0].Duration
	for i := 1; i < len(segmentPaths); i++ {
		fade := windows[i].FadeInSec
		maxFade := math.Min(curLen, probes[i].Duration) * 0.45
		if fade > maxFade {
			fade = maxFade
		}
		if fade < 0.04 {
			fade = 0.04 // Minimum 1-frame smooth dissolve to prevent hard seam flash.
		}
		offset := math.Max(0, curLen-fade)
		nextLabel := fmt.Sprintf("[vx%d]", i)
		if i == len(segmentPaths)-1 {
			nextLabel = "[vout]"
		}
		filters = append(filters, fmt.Sprintf("%s[v%d]xfade=transition=fade:duration=%.4f:offset=%.4f%s",
			curLabel, i, fade, offset, nextLabel))
		curLabel = nextLabel
		curLen = offset + probes[i].Duration
	}

	args = append(args,
		"-filter_complex", strings.Join(filters, ";"),
		"-map", "[vout]",
		"-map", fmt.Sprintf("%d:a:0", audioInputIdx),
		"-c:v", "libx264", "-preset", "medium", "-crf", "17", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "192k",
		"-shortest", "-movflags", "+faststart",
		outPath,
	)

	if _, err := runFFmpegCmd(ctx, ffmpegBin, 8*time.Minute, args...); err != nil {
		return fmt.Errorf("stitch segments: %w", err)
	}
	return nil
}

func downloadURLToFile(ctx context.Context, rawURL, destPath string, maxBytes int64) error {
	reqCtx, cancel := context.WithTimeout(ctx, digitalHumanOutputFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := dhClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download media returned status %d", resp.StatusCode)
	}
	f, err := os.Create(destPath)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxBytes+1))
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n <= 0 || n > maxBytes {
		return fmt.Errorf("downloaded media out of size bounds (%d bytes)", n)
	}
	return nil
}

func (s *OpenAIGatewayService) stageLocalFileForDigitalHuman(ctx context.Context, userID int64, jobID, role, contentType, filePath string) (string, string, error) {
	if s.mediaCloud == nil {
		return "", "", ErrMediaCloudUnavailable
	}
	f, err := os.Open(filePath)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	return s.mediaCloud.StageDigitalHumanInputReader(ctx, userID, jobID, role, contentType, f, info.Size())
}

// executeSegmentedDigitalHumanJob handles long clips (> LongClipThresholdSeconds, up to 180s):
//   - Plate video (V2V): builds a continuous ping-pong master plate, splits at silence midpoints
//     with symmetric overlap, dispatches segments concurrently (bounded), then xfade-stitches.
//   - Portrait image (I2V): runs segments sequentially using tail-frame handoff (extracting the
//     closed-mouth frame at each cut boundary to seed the next segment) with micro-overlap xfade,
//     preventing head-pose/expression teleport while keeping every upstream task comfortably short.
func (s *OpenAIGatewayService) executeSegmentedDigitalHumanJob(
	ctx context.Context,
	dispatcher *DigitalHumanDispatcher,
	job DigitalHumanVideoJob,
	dhReq DigitalHumanRequest,
) (*DigitalHumanResult, string, []string, error) {
	ffmpegBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, "", nil, errors.New("ffmpeg unavailable for long-clip digital human stitching")
	}
	ffprobeBin, err := exec.LookPath("ffprobe")
	if err != nil {
		return nil, "", nil, errors.New("ffprobe unavailable for long-clip digital human stitching")
	}
	if s.mediaCloud == nil || !s.mediaCloud.DigitalAssetObjectStoreEnabled() {
		return nil, "", nil, ErrDigitalHumanInputStage
	}

	workDir, err := os.MkdirTemp("", "sub2-dh-seg-*")
	if err != nil {
		return nil, "", nil, err
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	cfg := dispatcher.Config()
	fps := cfg.DefaultFPS
	if fps <= 0 {
		fps = dhStitchDefaultFPS
	}
	targetSec := float64(cfg.SegmentTargetSeconds)
	if targetSec < 15 {
		targetSec = 40
	}
	overlapSec := float64(cfg.SegmentOverlapMillis) / 1000.0
	if overlapSec <= 0 {
		overlapSec = 0.40
	}
	maxConc := cfg.SegmentMaxConcurrency
	if maxConc <= 0 {
		maxConc = 2
	}

	// 1. Download master audio & visual asset to local scratch dir (streaming, bounded RAM).
	masterAudioRaw := filepath.Join(workDir, "master_audio.bin")
	if err := downloadURLToFile(ctx, dhReq.AudioURL, masterAudioRaw, dhStitchMaxAudioBytes); err != nil {
		return nil, "", nil, fmt.Errorf("download master audio: %w", err)
	}
	masterAudioWAV := filepath.Join(workDir, "master_audio.wav")
	if _, err := runFFmpegCmd(ctx, ffmpegBin, 60*time.Second,
		"-y", "-threads", dhStitchFFmpegThreads,
		"-i", masterAudioRaw, "-vn", "-ar", "48000", "-ac", "1", "-c:a", "pcm_s16le",
		masterAudioWAV,
	); err != nil {
		return nil, "", nil, fmt.Errorf("normalize master audio: %w", err)
	}
	audioProbe, err := probeMediaFile(ctx, ffprobeBin, masterAudioWAV)
	if err != nil || audioProbe.Duration <= 0 {
		return nil, "", nil, fmt.Errorf("probe master audio: %w", err)
	}

	isPortrait := dhReq.InputKind == DigitalHumanInputPortraitImage
	align16 := dhReq.Engine == DigitalHumanLatentSync
	silences := detectAudioSilences(ctx, ffmpegBin, masterAudioWAV, audioProbe.Duration)
	windows := planDigitalHumanSegments(audioProbe.Duration, silences, targetSec, overlapSec, fps, isPortrait, align16)
	if len(windows) <= 1 {
		// Audio turned out shorter than split threshold; run single-shot directly.
		res, dErr := dispatcher.Dispatch(ctx, dhReq)
		return res, "", nil, dErr
	}

	slog.Info("digital human long-clip segmented dispatch planned",
		"public_id", job.PublicID,
		"model", job.Model,
		"input_kind", dhReq.InputKind,
		"audio_sec", fmt.Sprintf("%.2f", audioProbe.Duration),
		"segments", len(windows),
		"silences_found", len(silences),
	)

	var (
		extraStagingMu sync.Mutex
		extraStaging   []string
	)
	trackStage := func(k string) {
		if k == "" {
			return
		}
		extraStagingMu.Lock()
		extraStaging = append(extraStaging, k)
		extraStagingMu.Unlock()
	}

	// 2. Prepare visual source(s) & dispatch segments.
	segVideoPaths := make([]string, len(windows))
	segResults := make([]*DigitalHumanResult, len(windows))

	runSingleSegment := func(segIdx int, segWin dhSegmentWindow, visualURL string) (*DigitalHumanResult, string, error) {
		segAudioPath := filepath.Join(workDir, fmt.Sprintf("seg_%02d_audio.wav", segIdx))
		segDur := math.Max(0.5, segWin.End-segWin.Start)
		if _, err := runFFmpegCmd(ctx, ffmpegBin, 45*time.Second,
			"-y", "-threads", dhStitchFFmpegThreads,
			"-ss", fmt.Sprintf("%.4f", segWin.Start),
			"-i", masterAudioWAV,
			"-t", fmt.Sprintf("%.4f", segDur),
			"-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le",
			segAudioPath,
		); err != nil {
			return nil, "", fmt.Errorf("slice segment %d audio: %w", segIdx, err)
		}
		audKey, audURL, err := s.stageLocalFileForDigitalHuman(ctx, job.UserID, job.ID, fmt.Sprintf("seg%02daud", segIdx), "audio/wav", segAudioPath)
		if err != nil {
			return nil, "", err
		}
		trackStage(audKey)

		var outStageKey, outPutURL string
		if keyOut, putOut, putErr := s.mediaCloud.PresignDigitalHumanOutputPut(ctx, job.UserID, fmt.Sprintf("%s_s%02d", job.ID, segIdx)); putErr == nil && putOut != "" {
			outStageKey, outPutURL = keyOut, putOut
			trackStage(keyOut)
		}

		segReq := dhReq
		segReq.RequestID = fmt.Sprintf("%s_s%02d", job.ID, segIdx)
		segReq.VideoURL = visualURL
		segReq.AudioURL = audURL
		segReq.OutputPutURL = outPutURL

		res, dispErr := dispatcher.Dispatch(ctx, segReq)
		if dispErr != nil {
			return nil, "", dispErr
		}

		// Download rendered segment to local scratch for stitching.
		localSegOut := filepath.Join(workDir, fmt.Sprintf("seg_%02d_out.mp4", segIdx))
		if outStageKey != "" && res.Provider != "runninghub" && res.Provider != "ai302" {
			rc, _, _, openErr := s.mediaCloud.OpenDigitalHumanStagingObject(ctx, outStageKey)
			if openErr == nil {
				f, cErr := os.Create(localSegOut)
				if cErr == nil {
					_, cpErr := io.Copy(f, io.LimitReader(rc, dhStitchMaxVideoBytes))
					_ = f.Close()
					_ = rc.Close()
					if cpErr == nil {
						return res, localSegOut, nil
					}
				} else {
					_ = rc.Close()
				}
			}
		}
		if err := downloadURLToFile(ctx, res.OutputURL, localSegOut, dhStitchMaxVideoBytes); err != nil {
			return res, "", fmt.Errorf("download segment %d output: %w", segIdx, err)
		}
		return res, localSegOut, nil
	}

	if isPortrait {
		// I2V Tail-Frame Handoff (sequential to guarantee continuous head pose & expression).
		curVisualURL := dhReq.VideoURL
		for i, w := range windows {
			res, outFile, segErr := runSingleSegment(i, w, curVisualURL)
			if segErr != nil {
				return nil, "", extraStaging, segErr
			}
			segResults[i] = res
			segVideoPaths[i] = outFile
			if i < len(windows)-1 {
				handoffPNG := filepath.Join(workDir, fmt.Sprintf("seg_%02d_handoff.png", i))
				if err := extractHandoffFramePNG(ctx, ffmpegBin, outFile, w.HandoffSec, handoffPNG); err != nil {
					return nil, "", extraStaging, fmt.Errorf("extract handoff frame after segment %d: %w", i, err)
				}
				imgKey, imgURL, err := s.stageLocalFileForDigitalHuman(ctx, job.UserID, job.ID, fmt.Sprintf("seg%02dimg", i+1), "image/png", handoffPNG)
				if err != nil {
					return nil, "", extraStaging, err
				}
				trackStage(imgKey)
				curVisualURL = imgURL
			}
		}
	} else {
		// V2V Continuous Ping-Pong Plate + Bounded Concurrent Dispatch.
		masterPlateRaw := filepath.Join(workDir, "master_plate.mp4")
		if err := downloadURLToFile(ctx, dhReq.VideoURL, masterPlateRaw, dhStitchMaxVideoBytes); err != nil {
			return nil, "", extraStaging, fmt.Errorf("download master plate video: %w", err)
		}
		continuousPlate, err := prepareContinuousPlateVideo(ctx, ffmpegBin, ffprobeBin, masterPlateRaw, workDir, audioProbe.Duration, fps)
		if err != nil {
			return nil, "", extraStaging, err
		}

		// Pre-slice all video segments from the continuous ping-pong master and stage them.
		segVisualURLs := make([]string, len(windows))
		for i, w := range windows {
			segVidPath := filepath.Join(workDir, fmt.Sprintf("seg_%02d_plate.mp4", i))
			segDur := math.Max(0.5, w.End-w.Start)
			if _, err := runFFmpegCmd(ctx, ffmpegBin, 90*time.Second,
				"-y", "-threads", dhStitchFFmpegThreads,
				"-ss", fmt.Sprintf("%.4f", w.Start),
				"-i", continuousPlate,
				"-t", fmt.Sprintf("%.4f", segDur),
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "16", "-pix_fmt", "yuv420p",
				segVidPath,
			); err != nil {
				return nil, "", extraStaging, fmt.Errorf("slice segment %d plate video: %w", i, err)
			}
			vidKey, vidURL, err := s.stageLocalFileForDigitalHuman(ctx, job.UserID, job.ID, fmt.Sprintf("seg%02dvid", i), "video/mp4", segVidPath)
			if err != nil {
				return nil, "", extraStaging, err
			}
			trackStage(vidKey)
			segVisualURLs[i] = vidURL
		}

		sem := make(chan struct{}, maxConc)
		var (
			wg       sync.WaitGroup
			errMu    sync.Mutex
			firstErr error
			uncertainErr *DigitalHumanError
		)
		segCtx, cancelSegs := context.WithCancel(ctx)
		defer cancelSegs()

		for i, w := range windows {
			wg.Add(1)
			go func(idx int, win dhSegmentWindow, visURL string) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-segCtx.Done():
					return
				}
				res, outFile, segErr := runSingleSegment(idx, win, visURL)
				if segErr != nil {
					errMu.Lock()
					var de *DigitalHumanError
					if errors.As(segErr, &de) && de.UncertainPaidSubmission && uncertainErr == nil {
						uncertainErr = de
					}
					if firstErr == nil {
						firstErr = segErr
					}
					errMu.Unlock()
					cancelSegs()
					return
				}
				segResults[idx] = res
				segVideoPaths[idx] = outFile
			}(i, w, segVisualURLs[i])
		}
		wg.Wait()

		if uncertainErr != nil {
			return nil, "", extraStaging, uncertainErr
		}
		if firstErr != nil {
			return nil, "", extraStaging, firstErr
		}
	}

	// 3. Cinema-grade seamless xfade stitch + luma alignment + original master audio remux.
	stitchedPath := filepath.Join(workDir, "stitched_final.mp4")
	if err := stitchDigitalHumanSegments(ctx, ffmpegBin, ffprobeBin, segVideoPaths, windows, masterAudioRaw, stitchedPath, fps); err != nil {
		// Fallback to normalized WAV if raw container audio cannot be directly remuxed.
		if wavErr := stitchDigitalHumanSegments(ctx, ffmpegBin, ffprobeBin, segVideoPaths, windows, masterAudioWAV, stitchedPath, fps); wavErr != nil {
			return nil, "", extraStaging, wavErr
		}
	}

	// 4. Stage stitched MP4 into MediaCloud staging so archiveDigitalHumanResult picks it up directly.
	finalStageKey, finalURL, err := s.stageLocalFileForDigitalHuman(ctx, job.UserID, job.ID, "stitched", "video/mp4", stitchedPath)
	if err != nil {
		return nil, "", extraStaging, err
	}
	trackStage(finalStageKey)

	agg := &DigitalHumanResult{
		Provider:    segResults[0].Provider,
		Engine:      dhReq.Engine,
		OutputURL:   finalURL,
		DurationSec: audioProbe.Duration,
		Chunks:      len(windows),
	}
	var extIDs []string
	for _, r := range segResults {
		if r == nil {
			continue
		}
		agg.BilledSec += r.BilledSec
		agg.EstimatedCostUSD += r.EstimatedCostUSD
		agg.InferMs += r.InferMs
		if r.ExternalJobID != "" {
			extIDs = append(extIDs, r.ExternalJobID)
		}
	}
	if len(extIDs) > 0 {
		agg.ExternalJobID = strings.Join(extIDs, ",")
	}
	return agg, finalStageKey, extraStaging, nil
}

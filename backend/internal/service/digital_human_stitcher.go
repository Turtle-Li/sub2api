package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"sync/atomic"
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
	AudioDuration, VideoDuration float64
	Width                        int
	Height                       int
	Duration                     float64
	FPS                          float64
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
		end := totalDur
		if align16Frames {
			end = math.Ceil(totalDur*float64(fps)/16) * 16 / float64(fps)
		}
		return []dhSegmentWindow{{
			Index:     0,
			CoreStart: 0,
			CoreEnd:   totalDur,
			Start:     0,
			End:       end,
		}}
	}

	// The 250 ms container tolerance must not add an unbudgeted GPU batch.
	n := max(2, int(math.Ceil(math.Min(totalDur, DigitalHumanMaxSeconds)/targetSec)))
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
		overlapSec = dhStitchI2VOverlapSec
		overlapSec = quantizeFrame(overlapSec, fps, false)
	} else {
		if overlapSec < 0 {
			overlapSec = 0
		}
		if overlapSec > 0.80 {
			overlapSec = 0.80
		}
		// Ensure half-overlap is also an exact multiple of 1/fps.
		halfFrames := math.Max(1, math.Round((overlapSec*0.5)*float64(fps)))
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
		if align16Frames {
			// Round the actual inference span (including overlap) up, padding the
			// last tail only. The output graph trims the extra frames to the master.
			frames := int(math.Ceil((win.End-win.Start)*float64(fps) - 1e-7))
			win.End = win.Start + float64((frames+15)/16*16)/float64(fps)
			if i > 0 {
				win.FadeInSec = windows[i-1].End - win.Start
			}
		}
		windows = append(windows, win)
	}
	return windows
}

// Keep pipe draining even when an adversarial file makes the decoder noisy.
type dhBoundedLog struct{ buf bytes.Buffer }

func (b *dhBoundedLog) String() string { return b.buf.String() }
func (b *dhBoundedLog) Write(p []byte) (int, error) {
	if left := (256 << 10) - b.buf.Len(); left > 0 {
		_, _ = b.buf.Write(p[:min(left, len(p))])
	}
	return len(p), nil
}
func runFFmpegCmd(ctx context.Context, bin string, timeout time.Duration, args ...string) (string, error) {
	select {
	case dhFFmpegSlot <- struct{}{}:
		defer func() { <-dhFFmpegSlot }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args, dir := dhFFmpegArgs(args)
	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.Dir = dir
	var stderr dhBoundedLog
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 500 {
			msg = msg[len(msg)-500:]
		}
		return stderr.String(), fmt.Errorf("%s failed: %w (%s)", filepath.Base(bin), err, msg)
	}
	if file := args[len(args)-1]; filepath.IsAbs(file) && strings.HasSuffix(file, ".mp4") {
		if info, err := os.Stat(file); err != nil || info.Size() > CCVideoArchiveMaxBytes {
			return "", errors.New("invalid or oversized digital human output")
		}
		if err := checkDHScratch(filepath.Dir(file)); err != nil {
			return "", err
		}
	}
	return stderr.String(), nil
}

func probeMediaFile(ctx context.Context, ffprobeBin, mediaPath string) (dhMediaProbe, error) {
	select {
	case dhFFmpegSlot <- struct{}{}:
		defer func() { <-dhFFmpegSlot }()
	case <-ctx.Done():
		return dhMediaProbe{}, ctx.Err()
	}
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, ffprobeBin, "-protocol_whitelist", "file,pipe", "-format_whitelist", dhInputFormats, "-max_pixels", "8294400",
		"-v", "error",
		"-print_format", "json",
		"-show_entries", "format=duration:stream=codec_type,width,height,duration,avg_frame_rate",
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
		d, _ := strconv.ParseFloat(st.Duration, 64)
		if st.CodecType == "audio" {
			p.AudioDuration = d
		}
		if st.CodecType == "video" {
			p.VideoDuration = d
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
func prepareContinuousPlateVideo(ctx context.Context, ffmpegBin, ffprobeBin, srcVideo, workDir string, targetDur float64, fps int, targetSize ...string) (string, error) {
	if fps <= 0 {
		fps = dhStitchDefaultFPS
	}
	src, err := probeMediaFile(ctx, ffprobeBin, srcVideo)
	if err != nil || src.Width <= 0 || src.Height <= 0 || int64(src.Width)*int64(src.Height) > 8294400 || !finitePositiveVideoCost(src.Duration) || src.Duration > 600 || src.FPS > 120 || fps > 60 || !finitePositiveVideoCost(targetDur) || targetDur > 182 {
		return "", errors.New("invalid plate dimensions, frame rate or duration")
	}
	normPath := filepath.Join(workDir, "plate_norm.mp4")
	scaleFilter := fmt.Sprintf(
		"fps=%d,scale='if(gt(iw,ih),min(1920,iw),-2)':'if(gt(iw,ih),-2,min(1920,ih))',scale=trunc(iw/2)*2:trunc(ih/2)*2,setsar=1",
		fps,
	)
	if len(targetSize) > 0 && targetSize[0] != "" && targetSize[0] != DigitalHumanSizeOriginal {
		if !dhValidTargetSize(targetSize[0]) {
			return "", errors.New("invalid target size")
		}
		size := strings.Replace(targetSize[0], "x", ":", 1)
		scaleFilter = fmt.Sprintf("fps=%d,scale=%s:force_original_aspect_ratio=increase,crop=%s,setsar=1", fps, size, size)
	}
	if _, err := runFFmpegCmd(ctx, ffmpegBin, 3*time.Minute,
		"-y", "-threads", dhStitchFFmpegThreads,
		"-i", srcVideo, "-t", fmt.Sprintf("%.4f", targetDur+1), "-an",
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
	pingPongSrc := normPath
	end := int(math.Round(probe.Duration*float64(fps))) - 1
	if end > 1 {
		var list strings.Builder
		_, _ = list.WriteString("file 'plate_norm.mp4'\n")
		// Seek on the CFR frame grid, excluding duplicate turnaround frames.
		chunkFrames := min(3*fps, max(1, (150<<20)/(probe.Width*probe.Height*2)))
		for end > 1 {
			start := max(1, end-chunkFrames)
			name := fmt.Sprintf("rev_%06d.mp4", start)
			if err := checkDHScratch(workDir); err != nil {
				return "", err
			}
			if _, err := runFFmpegCmd(ctx, ffmpegBin, time.Minute, "-y", "-ss", fmt.Sprintf("%.9f", float64(start)/float64(fps)), "-t", fmt.Sprintf("%.9f", float64(end-start)/float64(fps)), "-i", normPath, "-vf", fmt.Sprintf("trim=end_frame=%d,reverse,setpts=PTS-STARTPTS", end-start), "-c:v", "libx264", "-preset", "veryfast", "-crf", "16", "-pix_fmt", "yuv420p", filepath.Join(workDir, name)); err != nil {
				return "", err
			}
			fmt.Fprintf(&list, "file '%s'\n", name)
			end = start
		}
		ppList := filepath.Join(workDir, "pingpong.txt")
		if err := os.WriteFile(ppList, []byte(list.String()), 0600); err != nil {
			return "", err
		}
		pingPongSrc = filepath.Join(workDir, "plate_pingpong.mp4")
		if _, err := runFFmpegCmd(ctx, ffmpegBin, 2*time.Minute, "-y", "-f", "concat", "-i", ppList, "-c", "copy", pingPongSrc); err != nil {
			return "", err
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
	out, err := runFFmpegCmd(ctx, ffmpegBin, 20*time.Second, "-hide_banner", "-nostats", "-ss", fmt.Sprintf("%.3f", startSec), "-i", videoPath, "-t", "0.24", "-vf", "signalstats,metadata=mode=print", "-f", "null", "-")
	if err != nil && len(out) == 0 {
		return dhSeamLumaStats{}
	}
	matches := reYAvg.FindAllStringSubmatch(out, -1)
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
	targetSize ...string,
) error {
	if len(segmentPaths) == 0 || len(segmentPaths) != len(windows) {
		return errors.New("invalid digital human stitch inputs")
	}
	if fps <= 0 {
		fps = dhStitchDefaultFPS
	}
	probes := make([]dhMediaProbe, len(segmentPaths))
	for i, p := range segmentPaths {
		pr, err := probeMediaFile(ctx, ffprobeBin, p)
		if err != nil || pr.Width <= 0 || pr.Height <= 0 || int64(pr.Width)*int64(pr.Height) > 2073600 || pr.FPS > 120 || pr.Duration > 182 || pr.Duration <= 0 {
			return fmt.Errorf("probe rendered segment %d: %w", i, err)
		}
		probes[i] = pr
	}

	targetW := (probes[0].Width / 2) * 2
	targetH := (probes[0].Height / 2) * 2
	cropToTarget := false
	if len(targetSize) > 0 {
		if reqSize := strings.ToLower(strings.TrimSpace(targetSize[0])); reqSize != "" && reqSize != DigitalHumanSizeOriginal && dhValidTargetSize(reqSize) {
			if ws, hs, ok := strings.Cut(reqSize, "x"); ok {
				if w, errW := strconv.Atoi(ws); errW == nil && w > 0 {
					if h, errH := strconv.Atoi(hs); errH == nil && h > 0 {
						targetW, targetH = w, h
						cropToTarget = true
					}
				}
			}
		}
	}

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
		scaleExpr := fmt.Sprintf("scale=%d:%d:flags=lanczos", targetW, targetH)
		if cropToTarget {
			scaleExpr = fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=increase:flags=lanczos,crop=%d:%d", targetW, targetH, targetW, targetH)
		}
		chain := fmt.Sprintf("[%d:v]fps=%d,%s,setsar=1,format=yuv420p", i, fps, scaleExpr)
		if math.Abs(brightnessAdj[i]) >= 0.008 {
			// Apply the measured Y-code delta directly. eq brightness is not
			// expressed in signalstats units and can overshoot a subtle seam.
			chain += fmt.Sprintf(",lutyuv=y=val%+d", int(math.Round(brightnessAdj[i]*219)))
		}
		frames := int(math.Round(windows[i].End*float64(fps))) - int(math.Round(windows[i].Start*float64(fps)))
		gotFrames := probes[i].Duration * float64(fps)
		if frames <= 0 || frames > 182*fps || gotFrames < float64(frames)-float64(fps) || gotFrames > float64(frames)+float64(5*fps) {
			return fmt.Errorf("segment %d duration mismatch", i)
		}
		chain += fmt.Sprintf(",tpad=stop_mode=clone:stop=%d,trim=end_frame=%d,settb=1/%d,setpts=N[v%d]", frames, frames, fps, i)
		filters = append(filters, chain)
	}

	// Chain overlapped xfade transitions; track exact cumulative timeline length so
	// every xfade offset aligns to the rendered clip boundaries with zero A/V drift.
	curLabel := "[v0]"
	for i := 1; i < len(segmentPaths); i++ {
		offset := int(math.Round(windows[i].Start * float64(fps)))
		fade := int(math.Round(windows[i-1].End*float64(fps))) - offset
		if fade <= 0 || offset < 0 {
			return errors.New("invalid segment overlap")
		}
		next := fmt.Sprintf("[vx%d]", i)
		filters = append(filters, fmt.Sprintf("%s[v%d]xfade=transition=fade:duration=%.9f:offset=%.9f%s", curLabel, i, float64(fade)/float64(fps), float64(offset)/float64(fps), next))
		curLabel = next
	}
	duration := windows[len(windows)-1].CoreEnd
	filters = append(filters, fmt.Sprintf("%strim=end_frame=%d,setpts=PTS-STARTPTS[vout]", curLabel, int(math.Round(duration*float64(fps)))))
	args = append(args,
		"-filter_complex", strings.Join(filters, ";"),
		"-map", "[vout]",
		"-map", fmt.Sprintf("%d:a:0", audioInputIdx),
		"-c:v", "libx264", "-preset", "medium", "-crf", "17", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "192k",
		"-movflags", "+faststart",
		outPath,
	)

	if _, err := runFFmpegCmd(ctx, ffmpegBin, 8*time.Minute, args...); err != nil {
		return fmt.Errorf("stitch segments: %w", err)
	}
	return verifyDHFilm(ctx, outPath, "", duration)
}

func downloadURLToFile(ctx context.Context, rawURL, destPath string, maxBytes int64) error {
	reqCtx, cancel := context.WithTimeout(ctx, digitalHumanOutputFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := dhMediaFetch(req)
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
	if role == "stitched" || strings.HasSuffix(role, "out") {
		// Recovery material never needs a signed GET. A signing outage must
		// not delete a paid result that has already been staged.
		key, err := s.mediaCloud.stageDigitalHumanObject(ctx, userID, jobID, role, contentType, f, info.Size())
		return key, "", err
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
	job *DigitalHumanVideoJob,
	dhReq DigitalHumanRequest, repo DigitalHumanVideoJobRepository, accepted *atomic.Bool, workDir, masterAudioWAV string, masterDuration float64,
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

	cfg := dispatcher.Config()
	fps := cfg.DefaultFPS
	if fps <= 0 {
		fps = dhStitchDefaultFPS
	}
	if fps < 5 || fps > 60 {
		return nil, "", nil, ErrDigitalHumanInvalid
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

	isPortrait := dhReq.InputKind == DigitalHumanInputPortraitImage
	align16 := dhReq.Engine == DigitalHumanLatentSync
	silences := detectAudioSilences(ctx, ffmpegBin, masterAudioWAV, masterDuration)
	windows := planDigitalHumanSegments(masterDuration, silences, targetSec, overlapSec, fps, isPortrait, align16)
	if len(windows) == 0 {
		return nil, "", nil, ErrDigitalHumanInvalid
	}
	planned := make([]DigitalHumanSegment, len(windows))
	for i, w := range windows {
		planned[i] = DigitalHumanSegment{Index: i, StartMS: int(math.Round(w.Start * 1000)), EndMS: int(math.Round(w.End * 1000)), State: "planned"}
	}
	job.IsSegmented = true
	job.MasterDurationMS = int(math.Round(masterDuration * 1000))
	if err := repo.PlanDigitalHumanSegments(ctx, job.ID, job.MasterDurationMS, planned); err != nil {
		return nil, "", nil, err
	}
	if isPortrait {
		maxConc = 1
	}
	slog.Info("digital human long-clip segmented dispatch planned",
		"public_id", job.PublicID,
		"model", job.Model,
		"input_kind", dhReq.InputKind,
		"audio_sec", fmt.Sprintf("%.2f", masterDuration),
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
	var generated atomic.Bool
	var stopNewSegments atomic.Bool
	var confirmedFailure atomic.Pointer[DigitalHumanError]

	runSingleSegment := func(segIdx int, segWin dhSegmentWindow, visualURL, visualKey string) (*DigitalHumanResult, string, error) {
		if err := checkDHScratch(workDir); err != nil {
			return nil, "", err
		}
		if !isPortrait {
			key, signed, err := s.stageLocalFileForDigitalHuman(ctx, job.UserID, job.ID, fmt.Sprintf("seg%02dvid", segIdx), "video/mp4", visualURL)
			if err != nil {
				return nil, "", err
			}
			trackStage(key)
			visualURL = signed
			visualKey = key
		}
		segAudioPath := filepath.Join(workDir, fmt.Sprintf("seg_%02d_audio.wav", segIdx))
		segDur := math.Max(0.5, segWin.End-segWin.Start)
		if _, err := runFFmpegCmd(ctx, ffmpegBin, 45*time.Second,
			"-y", "-threads", dhStitchFFmpegThreads,
			"-ss", fmt.Sprintf("%.4f", segWin.Start),
			"-i", masterAudioWAV, "-af", "apad",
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

		segReq := dhReq
		if dhReq.onAttempt != nil {
			segReq.onAttempt = func(ev DigitalHumanAttemptEvent) { ev.SegmentIndex = &segIdx; dhReq.onAttempt(ev) }
		}
		segReq.visualStageKey, segReq.audioStageKey = visualKey, audKey
		segReq.RequestID = fmt.Sprintf("%s_s%02d", job.ID, segIdx)
		segReq.VideoURL = visualURL
		segReq.AudioURL = audURL
		segReq.OutputPutURL = ""
		if s.mediaCloud != nil {
			segReq.prepareOutputPut = func(pCtx context.Context, provider string, attempt int) (string, string, error) {
				keyOut, putOut, putErr := s.mediaCloud.PresignDigitalHumanAttemptOutputPut(pCtx, job.UserID, job.ID, fmt.Sprintf("s%02d_%s", segIdx, provider), attempt)
				if putErr != nil || putOut == "" {
					return "", "", putErr
				}
				trackStage(keyOut)
				return keyOut, putOut, nil
			}
		}

		seg := planned[segIdx]
		segReq.onSubmission = dhSubmissionRecorder(repo, job.ID, segIdx, accepted)
		if lease, ok := repo.(dhExecutionLease); ok {
			segReq.beforeAttempt = func(c context.Context, provider, key string) error {
				return lease.FenceDigitalHumanAttempt(c, job.ID, segIdx, provider, key)
			}
		}
		save := func() error {
			return dhPersist(func(writeCtx context.Context) error { return repo.SaveDigitalHumanSegment(writeCtx, job.ID, seg) })
		}
		if stopNewSegments.Load() {
			return nil, "", context.Canceled
		}
		res, dispErr := dispatcher.Dispatch(ctx, segReq)
		if dispErr != nil {
			stopNewSegments.Store(true)
			seg.State = "failed"
			seg.FailureCode = "dispatch_failed"
			var de *DigitalHumanError
			if errors.As(dispErr, &de) {
				seg.Provider = de.Provider
				seg.NativeID = de.ExternalJobID
				seg.FailureCode = de.Code
				if de.RefundEligible {
					confirmedFailure.CompareAndSwap(nil, de)
					seg.EstimatedCostUSD = de.CostUSD
				} else if de.UncertainPaidSubmission || de.ExternalJobID != "" {
					accepted.Store(true)
					seg.State = "review"
				}
			}
			if err := save(); err != nil {
				return nil, "", errors.Join(dispErr, err)
			}
			return nil, "", dispErr
		}
		accepted.Store(true)
		generated.Store(true)
		seg.Provider = res.Provider
		seg.NativeID = res.ExternalJobID
		seg.BilledSec = res.BilledSec
		seg.EstimatedCostUSD = res.EstimatedCostUSD
		seg.State = "generated"
		outStageKey := res.OutputStageKey
		if !dhProviderUsesOutputPut(res.Provider) {
			outStageKey = ""
		}
		seg.StagedOutputKey = outStageKey
		if err := save(); err != nil {
			return nil, "", err
		}
		putProvider := dhProviderUsesOutputPut(res.Provider)
		if putProvider {
			if res.OutputBytes <= 0 || !dhSHA256Pattern.MatchString(strings.TrimSpace(res.OutputSHA256)) {
				seg.State = "review"
				seg.FailureCode = "OUTPUT_INTEGRITY_MISSING"
				_ = save()
				return res, "", fmt.Errorf("segment %d output missing required bytes or sha256", segIdx)
			}
			if res.Provider == "modal" && strings.TrimSpace(outStageKey) == "" {
				seg.State = "review"
				seg.FailureCode = "STAGING_KEY_MISSING"
				_ = save()
				return res, "", fmt.Errorf("segment %d modal output missing private staging key", segIdx)
			}
		}
		localSegOut := filepath.Join(workDir, fmt.Sprintf("seg_%02d_out.mp4", segIdx))
		if strings.TrimSpace(outStageKey) != "" {
			// Never silently fall back to public HTTP GET when a private staging key is set.
			if fetchErr := s.fetchDHMedia(ctx, outStageKey, "", localSegOut, dhStitchMaxVideoBytes); fetchErr != nil {
				seg.State = "review"
				seg.FailureCode = "STAGING_FETCH_FAILED"
				_ = save()
				return res, "", fmt.Errorf("fetch segment %d staging output: %w", segIdx, fetchErr)
			}
		} else {
			if err := downloadURLToFile(ctx, res.OutputURL, localSegOut, dhStitchMaxVideoBytes); err != nil {
				return res, "", fmt.Errorf("download segment %d output: %w", segIdx, err)
			}
		}
		if putProvider || res.OutputBytes > 0 || strings.TrimSpace(res.OutputSHA256) != "" {
			if verifyErr := verifyDHSegmentFileIntegrity(localSegOut, res.OutputBytes, res.OutputSHA256, putProvider); verifyErr != nil {
				_ = os.Remove(localSegOut)
				seg.State = "review"
				seg.FailureCode = "OUTPUT_INTEGRITY_MISMATCH"
				_ = save()
				return res, "", fmt.Errorf("verify segment %d output integrity: %w", segIdx, verifyErr)
			}
		}
		if strings.TrimSpace(outStageKey) == "" {
			key, _, err := s.stageLocalFileForDigitalHuman(ctx, job.UserID, job.ID, fmt.Sprintf("seg%02dout", segIdx), "video/mp4", localSegOut)
			if err != nil {
				return res, "", err
			}
			trackStage(key)
			seg.StagedOutputKey = key
		}
		seg.State = "staged"
		if err := save(); err != nil {
			return res, "", err
		}
		if err := checkDHScratch(workDir); err != nil {
			return res, "", err
		}
		return res, localSegOut, nil
	}

	if isPortrait {
		// I2V Tail-Frame Handoff (sequential to guarantee continuous head pose & expression).
		curVisualURL, curVisualKey := dhReq.VideoURL, dhReq.visualStageKey
		for i, w := range windows {
			res, outFile, segErr := runSingleSegment(i, w, curVisualURL, curVisualKey)
			if segErr != nil {
				return nil, "", extraStaging, dhSegmentOutcome(segErr, generated.Load(), nil, confirmedFailure.Load())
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
				curVisualURL, curVisualKey = imgURL, imgKey
			}
		}
	} else {
		// V2V Continuous Ping-Pong Plate + Bounded Concurrent Dispatch.
		masterPlateRaw := filepath.Join(workDir, "master_plate.mp4")
		if err := s.fetchDHMedia(ctx, dhReq.visualStageKey, dhReq.VideoURL, masterPlateRaw, dhStitchMaxVideoBytes); err != nil {
			return nil, "", extraStaging, fmt.Errorf("download master plate video: %w", err)
		}
		continuousPlate, err := prepareContinuousPlateVideo(ctx, ffmpegBin, ffprobeBin, masterPlateRaw, workDir, windows[len(windows)-1].End, fps, dhReq.TargetSize)
		if err != nil {
			return nil, "", extraStaging, err
		}

		// Pre-slice all video segments from the continuous ping-pong master and sign only after acquiring a dispatch slot.
		segVisualPaths := make([]string, len(windows))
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
			segVisualPaths[i] = segVidPath
			if err := checkDHScratch(workDir); err != nil {
				return nil, "", extraStaging, err
			}
		}

		sem := make(chan struct{}, maxConc)
		var (
			wg           sync.WaitGroup
			errMu        sync.Mutex
			firstErr     error
			uncertainErr *DigitalHumanError
		)

		for i, w := range windows {
			wg.Add(1)
			go func(idx int, win dhSegmentWindow, visURL string) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				if stopNewSegments.Load() || ctx.Err() != nil {
					return
				}
				res, outFile, segErr := runSingleSegment(idx, win, visURL, "")
				if segErr != nil {
					stopNewSegments.Store(true)
					errMu.Lock()
					var de *DigitalHumanError
					if errors.As(segErr, &de) && !de.RefundEligible && (de.UncertainPaidSubmission || de.ExternalJobID != "") && uncertainErr == nil {
						uncertainErr = de
					}
					if firstErr == nil {
						firstErr = segErr
					}
					errMu.Unlock()

					return
				}
				segResults[idx] = res
				segVideoPaths[idx] = outFile
			}(i, w, segVisualPaths[i])
		}
		wg.Wait()

		if firstErr != nil {
			return nil, "", extraStaging, dhSegmentOutcome(firstErr, generated.Load(), uncertainErr, confirmedFailure.Load())
		}
		if ctx.Err() != nil {
			return nil, "", extraStaging, ctx.Err()
		}
	}

	// 3. Cinema-grade seamless xfade stitch + luma alignment + original master audio remux.
	stitchedPath := filepath.Join(workDir, "stitched_final.mp4")
	if err := checkDHScratch(workDir); err != nil {
		return nil, "", extraStaging, err
	}
	if err := stitchDigitalHumanSegments(ctx, ffmpegBin, ffprobeBin, segVideoPaths, windows, masterAudioWAV, stitchedPath, fps, job.Size); err != nil {
		return nil, "", extraStaging, err
	}
	if err := verifyDHFilm(ctx, stitchedPath, job.Size, masterDuration); err != nil {
		return nil, "", extraStaging, err
	}
	// Publish the verified local film once. A durable stitch marker is written only
	// after the archive CAS; legacy staged films remain readable by reconciliation.
	agg := &DigitalHumanResult{
		localFilm:   stitchedPath,
		Provider:    "segmented",
		Engine:      dhReq.Engine,
		DurationSec: masterDuration,
		Chunks:      len(windows),
	}

	for _, r := range segResults {
		if r == nil {
			continue
		}
		agg.BilledSec += r.BilledSec
		agg.EstimatedCostUSD += r.EstimatedCostUSD
		agg.InferMs += r.InferMs
	}
	return agg, "", extraStaging, nil
}

func dhSegmentOutcome(first error, generated bool, uncertain, confirmed *DigitalHumanError) error {
	if uncertain != nil {
		return uncertain
	}
	if generated {
		return &DigitalHumanError{Provider: "segmented", Code: "PARTIAL_SEGMENTS", Stage: "stitch", UncertainPaidSubmission: true}
	}
	if confirmed != nil {
		copy := *confirmed
		copy.ExternalJobID = ""
		copy.Provider = "segmented"
		return &copy
	}
	return first
}

func verifyDHSegmentFileIntegrity(localPath string, expectedBytes int64, expectedSHA string, required bool) error {
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if n <= 0 {
		return errors.New("segment output file is empty")
	}
	actualSHA := hex.EncodeToString(h.Sum(nil))
	trimmedSHA := strings.TrimSpace(expectedSHA)
	if required {
		if expectedBytes <= 0 || !dhSHA256Pattern.MatchString(trimmedSHA) {
			return errors.New("segment output missing required bytes or sha256")
		}
	}
	if expectedBytes > 0 && n != expectedBytes {
		return fmt.Errorf("segment output byte mismatch: expected %d, got %d", expectedBytes, n)
	}
	if trimmedSHA != "" && !strings.EqualFold(actualSHA, trimmedSHA) {
		return errors.New("segment output sha256 mismatch")
	}
	return nil
}

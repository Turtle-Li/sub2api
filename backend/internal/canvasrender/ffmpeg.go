package canvasrender

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type ExecuteOptions struct {
	FFmpegBin   string
	FFprobeBin  string
	Threads     int
	FontPath    string
	Timeout     time.Duration
	ProgressLog func(pct int)
}

type probedMedia struct {
	DurationMS int
	HasAudio   bool
	HasVideo   bool
}

type ffprobeOutput struct {
	Streams []struct {
		CodecType string `json:"codec_type"`
		Duration  string `json:"duration"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

func ResolveFontConfig(overridePath string) (fontDir string, fontName string) {
	candidates := []string{}
	if p := strings.TrimSpace(overridePath); p != "" {
		candidates = append(candidates, p)
	}
	candidates = append(candidates,
		"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/truetype/noto/NotoSansSC-Regular.ttf",
		"/usr/share/fonts/wqy-zenhei/wqy-zenhei.ttc",
		"/app/resources/fonts/NotoSansSC-Regular.ttf",
		"/System/Library/Fonts/PingFang.ttc",
		"/System/Library/Fonts/STHeiti Medium.ttc",
	)
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			dir := filepath.Dir(p)
			name := "Noto Sans CJK SC"
			lower := strings.ToLower(filepath.Base(p))
			switch {
			case strings.Contains(lower, "pingfang"):
				name = "PingFang SC"
			case strings.Contains(lower, "heiti"):
				name = "Heiti SC"
			case strings.Contains(lower, "wqy"):
				name = "WenQuanYi Zen Hei"
			case strings.Contains(lower, "notosanssc"):
				name = "Noto Sans SC"
			}
			return dir, name
		}
	}
	return "", "Sans"
}

func ProbeMediaFile(ctx context.Context, ffprobeBin, filePath string) (probedMedia, error) {
	if ffprobeBin == "" {
		var err error
		ffprobeBin, err = exec.LookPath("ffprobe")
		if err != nil {
			return probedMedia{}, fmt.Errorf("ffprobe not found: %w", err)
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, ffprobeBin,
		"-v", "error",
		"-protocol_whitelist", "file",
		"-show_entries", "format=duration:stream=codec_type,duration",
		"-of", "json",
		filePath,
	)
	cmd.Env = []string{"LC_ALL=C"}
	out, err := cmd.Output()
	if err != nil {
		return probedMedia{}, fmt.Errorf("ffprobe failed for %s: %w", filepath.Base(filePath), err)
	}
	var parsed ffprobeOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return probedMedia{}, fmt.Errorf("parse ffprobe output: %w", err)
	}
	var res probedMedia
	for _, s := range parsed.Streams {
		switch s.CodecType {
		case "video":
			res.HasVideo = true
		case "audio":
			res.HasAudio = true
		}
	}
	if sec, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && sec > 0 && !math.IsNaN(sec) {
		res.DurationMS = int(math.Round(sec * 1000))
	}
	return res, nil
}

// Execute renders a validated RenderPlan whose referenced media files already live inside workDir.
// It uses strict local-file sandboxing (-protocol_whitelist file) and low-memory x264 tuning.
func Execute(ctx context.Context, workDir string, plan RenderPlan, opts ExecuteOptions) (RenderResult, error) {
	if len(plan.Clips) == 0 || len(plan.Clips) > MaxClips {
		return RenderResult{}, fmt.Errorf("%w: clip count must be 1..%d", ErrInvalidPlan, MaxClips)
	}
	if len(plan.Overlays) > MaxOverlays {
		return RenderResult{}, fmt.Errorf("%w: overlay count exceeds %d", ErrInvalidPlan, MaxOverlays)
	}
	ffmpegBin := strings.TrimSpace(opts.FFmpegBin)
	if ffmpegBin == "" {
		var err error
		ffmpegBin, err = exec.LookPath("ffmpeg")
		if err != nil {
			return RenderResult{}, fmt.Errorf("ffmpeg not found: %w", err)
		}
	}
	ffprobeBin := strings.TrimSpace(opts.FFprobeBin)
	if ffprobeBin == "" {
		ffprobeBin, _ = exec.LookPath("ffprobe")
	}
	threads := opts.Threads
	if threads <= 0 || threads > 4 {
		threads = 2
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	report := func(pct int) {
		if opts.ProgressLog != nil {
			opts.ProgressLog(pct)
		}
	}
	report(10)

	width, height := TargetDimensions(plan.AspectRatio, plan.Resolution)
	fitCover := !strings.EqualFold(strings.TrimSpace(plan.FitMode), "contain")

	// Resolve & probe all video clips first so timeline offsets and audio presence are exact.
	type resolvedClip struct {
		clip          RenderClip
		videoPath     string
		videoInputIdx int
		voPath        string
		voInputIdx    int
		hasAudio      bool
		startSec      float64
		endSec        float64
		durSec        float64
		timelineStart float64
		transSec      float64
	}

	var args []string
	args = append(args,
		"-y",
		"-hide_banner",
		"-loglevel", "error",
		"-nostdin",
		"-protocol_whitelist", "file",
	)
	inputIdx := 0
	addInput := func(path string, extra ...string) int {
		args = append(args, extra...)
		args = append(args, "-i", path)
		idx := inputIdx
		inputIdx++
		return idx
	}

	resolvedClips := make([]resolvedClip, 0, len(plan.Clips))
	totalTimelineSec := 0.0
	for i, c := range plan.Clips {
		rel, err := SafeRelFile(c.VideoFile)
		if err != nil {
			return RenderResult{}, err
		}
		vPath := filepath.Join(workDir, rel)
		info, err := ProbeMediaFile(runCtx, ffprobeBin, vPath)
		if err != nil {
			return RenderResult{}, err
		}
		if !info.HasVideo || info.DurationMS <= 0 {
			return RenderResult{}, fmt.Errorf("%w: clip %d has no readable video stream", ErrInvalidPlan, i+1)
		}
		startMS := max(0, c.TrimStartMS)
		endMS := c.TrimEndMS
		if endMS <= 0 || endMS > info.DurationMS {
			endMS = info.DurationMS
		}
		if endMS-startMS < 200 {
			return RenderResult{}, fmt.Errorf("%w: clip %d effective duration < 0.2s", ErrInvalidPlan, i+1)
		}
		durSec := float64(endMS-startMS) / 1000.0
		transSec := 0.0
		if i > 0 && c.Transition == "fade" {
			tMS := c.TransitionMS
			if tMS <= 0 {
				tMS = 400
			}
			candidate := math.Min(float64(tMS)/1000.0, math.Min(durSec*0.4, resolvedClips[i-1].durSec*0.4))
			// Match the xfade threshold strictly so audio/subtitle/climax timelines never drift
			// when a tiny transition falls back to straight concat.
			if candidate > 0.05 {
				transSec = candidate
			}
		}
		timelineStart := totalTimelineSec
		if i > 0 {
			timelineStart = math.Max(0, totalTimelineSec-transSec)
		}
		totalTimelineSec = timelineStart + durSec

		rc := resolvedClip{
			clip:          c,
			videoPath:     vPath,
			videoInputIdx: addInput(vPath),
			voInputIdx:    -1,
			hasAudio:      info.HasAudio,
			startSec:      float64(startMS) / 1000.0,
			endSec:        float64(endMS) / 1000.0,
			durSec:        durSec,
			timelineStart: timelineStart,
			transSec:      transSec,
		}
		if strings.TrimSpace(c.VoiceoverFile) != "" {
			voRel, err := SafeRelFile(c.VoiceoverFile)
			if err != nil {
				return RenderResult{}, err
			}
			rc.voPath = filepath.Join(workDir, voRel)
			rc.voInputIdx = addInput(rc.voPath)
		}
		resolvedClips = append(resolvedClips, rc)
	}

	outroDurSec := 0.0
	outroOverlayIdx := -1
	if plan.OutroCard != nil && plan.OutroCard.Enabled {
		dMS := plan.OutroCard.DurationMS
		if dMS <= 0 {
			dMS = 2500
		}
		if dMS > 5000 {
			dMS = 5000
		}
		outroDurSec = float64(dMS) / 1000.0
		if strings.TrimSpace(plan.OutroCard.ImageFile) != "" {
			rel, err := SafeRelFile(plan.OutroCard.ImageFile)
			if err != nil {
				return RenderResult{}, err
			}
			outroOverlayIdx = addInput(filepath.Join(workDir, rel))
		}
	}
	fullDurationSec := totalTimelineSec + outroDurSec
	if int(math.Round(fullDurationSec*1000)) > MaxTotalDurationMS {
		return RenderResult{}, fmt.Errorf("%w: total duration %.1fs exceeds %ds limit", ErrInvalidPlan, fullDurationSec, MaxTotalDurationMS/1000)
	}

	// Register BGM input (if present).
	bgmInputIdx := -1
	bgmOffsetMS := 0
	bgmLoopPeriod := 0.0
	bgmEffectiveSec := fullDurationSec
	if plan.BGM != nil && strings.TrimSpace(plan.BGM.AudioFile) != "" {
		rel, err := SafeRelFile(plan.BGM.AudioFile)
		if err != nil {
			return RenderResult{}, err
		}
		bgmOffsetMS = plan.BGM.StartOffsetMS
		bgmPath := filepath.Join(workDir, rel)
		bgmInfo, bgmProbeErr := ProbeMediaFile(runCtx, ffprobeBin, bgmPath)
		if bgmProbeErr != nil || !bgmInfo.HasAudio || bgmInfo.DurationMS <= 0 {
			return RenderResult{}, fmt.Errorf("%w: BGM audio stream or duration is unavailable", ErrInvalidPlan)
		}
		if plan.BGM.Alignment != nil {
			a := plan.BGM.Alignment
			if a.ClimaxShotIndex < 0 || a.ClimaxShotIndex >= len(resolvedClips) || a.AudioClimaxMS < 0 {
				return RenderResult{}, fmt.Errorf("%w: BGM alignment is invalid", ErrInvalidPlan)
			}
			if a.AudioClimaxMS >= bgmInfo.DurationMS {
				return RenderResult{}, fmt.Errorf("%w: BGM duration or climax is unavailable", ErrInvalidPlan)
			}
			totalMS := int(math.Round(fullDurationSec * 1000))
			shotStartMS := int(math.Round(resolvedClips[a.ClimaxShotIndex].timelineStart * 1000))
			const breathSearchMS = 650
			if plan.BGM.Loop {
				bgmOffsetMS = ComputeBGMClimaxStartOffsetLoopMS(bgmInfo.DurationMS, a.AudioClimaxMS, shotStartMS)
				bgmOffsetMS = SnapBGMStartToBreathDipMS(a.EnergyCurve, bgmInfo.DurationMS, bgmOffsetMS, breathSearchMS, breathSearchMS)
			} else {
				bgmOffsetMS = ComputeBGMClimaxStartOffsetMS(bgmInfo.DurationMS, a.AudioClimaxMS, totalMS, shotStartMS)
				bgmOffsetMS = SnapBGMStartToBreathDipMS(a.EnergyCurve, bgmInfo.DurationMS, bgmOffsetMS, breathSearchMS,
					min(breathSearchMS, max(0, bgmInfo.DurationMS-totalMS-bgmOffsetMS)))
			}
		}
		if bgmOffsetMS < 0 || bgmOffsetMS > 600000 {
			return RenderResult{}, fmt.Errorf("invalid BGM start offset")
		}
		var extra []string
		if plan.BGM.Loop {
			extra = []string{"-stream_loop", "-1"}
			if bgmOffsetMS > 0 {
				bgmOffsetMS %= bgmInfo.DurationMS
				bgmLoopPeriod = float64(bgmInfo.DurationMS) / 1000
			}
		} else {
			if bgmOffsetMS >= bgmInfo.DurationMS {
				return RenderResult{}, fmt.Errorf("%w: BGM start_offset_ms (%d) exceeds audio duration (%d)", ErrInvalidPlan, bgmOffsetMS, bgmInfo.DurationMS)
			}
			availSec := float64(bgmInfo.DurationMS-bgmOffsetMS) / 1000.0
			if availSec < bgmEffectiveSec {
				bgmEffectiveSec = availSec
			}
		}
		bgmInputIdx = addInput(bgmPath, extra...)
	}

	// Register Logo / Icon overlay inputs.
	type resolvedOverlay struct {
		ov       RenderOverlay
		inputIdx int
	}
	resolvedOverlays := make([]resolvedOverlay, 0, len(plan.Overlays))
	for _, ov := range plan.Overlays {
		rel, err := SafeRelFile(ov.ImageFile)
		if err != nil {
			return RenderResult{}, err
		}
		resolvedOverlays = append(resolvedOverlays, resolvedOverlay{
			ov:       ov,
			inputIdx: addInput(filepath.Join(workDir, rel)),
		})
	}

	report(25)

	// Build filter_complex graph.
	var fg []string

	// 1) Normalize each video clip & prepare base audio stream.
	scaleExpr := fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black", width, height, width, height)
	if fitCover {
		scaleExpr = fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=increase,crop=%d:%d", width, height, width, height)
	}

	var baseAudioLabels []string
	fg = append(fg, fmt.Sprintf(
		"aevalsrc=0:channel_layout=stereo:sample_rate=48000:d=%.3f[a_floor]",
		fullDurationSec,
	))
	baseAudioLabels = append(baseAudioLabels, "[a_floor]")

	for i, rc := range resolvedClips {
		fg = append(fg, fmt.Sprintf(
			"[%d:v]trim=start=%.3f:end=%.3f,setpts=PTS-STARTPTS,%s,fps=30,setsar=1,format=yuv420p,settb=AVTB[v%d]",
			rc.videoInputIdx, rc.startSec, rc.endSec, scaleExpr, i,
		))
		vol := rc.clip.VideoVolume
		if vol < 0 {
			vol = 0
		}
		if rc.hasAudio && vol > 0.001 {
			delayMS := int(math.Round(rc.timelineStart * 1000))
			fg = append(fg, fmt.Sprintf(
				"[%d:a]atrim=start=%.3f:end=%.3f,asetpts=PTS-STARTPTS,aresample=48000,aformat=channel_layouts=stereo,volume=%.3f,adelay=%d|%d,apad=whole_dur=%.3f,atrim=0:%.3f,asetpts=PTS-STARTPTS[va%d]",
				rc.videoInputIdx, rc.startSec, rc.endSec, vol, delayMS, delayMS, fullDurationSec, fullDurationSec, i,
			))
			baseAudioLabels = append(baseAudioLabels, fmt.Sprintf("[va%d]", i))
		}
	}

	// 2) Concatenate or crossfade video clips.
	curV := "v0"
	for i := 1; i < len(resolvedClips); i++ {
		nextLabel := fmt.Sprintf("vx%d", i)
		rc := resolvedClips[i]
		if rc.transSec > 0.05 {
			fg = append(fg, fmt.Sprintf(
				"[%s][v%d]xfade=transition=fade:duration=%.3f:offset=%.3f,format=yuv420p[%s]",
				curV, i, rc.transSec, rc.timelineStart, nextLabel,
			))
		} else {
			fg = append(fg, fmt.Sprintf(
				"[%s][v%d]concat=n=2:v=1:a=0,format=yuv420p[%s]",
				curV, i, nextLabel,
			))
		}
		curV = nextLabel
	}

	// 3) Append optional Outro Card.
	if outroDurSec > 0 && plan.OutroCard != nil {
		bgColor := strings.TrimSpace(plan.OutroCard.BgColor)
		if bgColor == "" {
			bgColor = "#0F172A"
		}
		fg = append(fg, fmt.Sprintf(
			"color=c=%s:s=%dx%d:r=30:d=%.3f,format=yuv420p,settb=AVTB[outro_bg]",
			bgColor, width, height, outroDurSec,
		))
		outroLabel := "outro_bg"
		if outroOverlayIdx >= 0 {
			logoW := max(64, int(float64(min(width, height))*0.24))
			fg = append(fg, fmt.Sprintf(
				"[%d:v]format=rgba,scale=w=%d:h=-1[outro_logo]",
				outroOverlayIdx, logoW,
			))
			fg = append(fg, fmt.Sprintf(
				"[outro_bg][outro_logo]overlay=(W-w)/2:(H-h)/2-%d:format=auto,format=yuv420p[outro_v]",
				max(36, height/10),
			))
			outroLabel = "outro_v"
		}
		fg = append(fg, fmt.Sprintf(
			"[%s][%s]concat=n=2:v=1:a=0,format=yuv420p[v_with_outro]",
			curV, outroLabel,
		))
		curV = "v_with_outro"
	}

	// 4) Burn ASS subtitles (and optional outro card text as centered ASS dialogue for guaranteed CJK rendering).
	assCues := make([]RenderSubtitleCue, 0)
	subStyle := "outline"
	if plan.Subtitles != nil && plan.Subtitles.Enabled && len(plan.Subtitles.Cues) > 0 {
		subStyle = plan.Subtitles.Style
		assCues = append(assCues, plan.Subtitles.Cues...)
	}
	if outroDurSec > 0 && plan.OutroCard != nil && (strings.TrimSpace(plan.OutroCard.Title) != "" || strings.TrimSpace(plan.OutroCard.Subtitle) != "") {
		outroText := strings.TrimSpace(plan.OutroCard.Title)
		if sub := strings.TrimSpace(plan.OutroCard.Subtitle); sub != "" {
			if outroText != "" {
				outroText += "\n" + sub
			} else {
				outroText = sub
			}
		}
		assCues = append(assCues, RenderSubtitleCue{
			StartMS: int(math.Round(totalTimelineSec * 1000)),
			EndMS:   int(math.Round(fullDurationSec * 1000)),
			Text:    outroText,
		})
	}
	if len(assCues) > 0 {
		fontDir, fontName := ResolveFontConfig(opts.FontPath)
		assContent := BuildASS(RenderSubtitles{Enabled: true, Style: subStyle, Cues: assCues}, width, height, fontName)
		assPath := filepath.Join(workDir, "subtitles.ass")
		if err := os.WriteFile(assPath, []byte(assContent), 0o600); err != nil {
			return RenderResult{}, fmt.Errorf("write subtitles.ass: %w", err)
		}
		assFilter := fmt.Sprintf("ass=filename='%s'", escapeFFmpegFilterPath(assPath))
		if fontDir != "" {
			assFilter += fmt.Sprintf(":fontsdir='%s'", escapeFFmpegFilterPath(fontDir))
		}
		fg = append(fg, fmt.Sprintf("[%s]%s,format=yuv420p[v_sub]", curV, assFilter))
		curV = "v_sub"
	}

	// 5) Overlay up to 3 brand Logos / Icons.
	shortEdge := min(width, height)
	for idx, item := range resolvedOverlays {
		ov := item.ov
		scalePct := ov.ScalePct
		if scalePct < 4 || scalePct > 50 {
			scalePct = 12
		}
		targetW := max(24, int(math.Round(float64(shortEdge)*scalePct/100.0)))
		opacity := ov.Opacity
		if opacity <= 0 || opacity > 1 {
			opacity = 0.9
		}
		marginPct := ov.MarginPct
		if marginPct <= 0 {
			marginPct = 4
		}
		marginPx := max(8, int(math.Round(float64(shortEdge)*marginPct/100.0)))
		xExpr, yExpr := overlayPositionExpr(ov.Position, marginPx)
		enableClause := overlayEnableExpr(ov, fullDurationSec)

		ovScaled := fmt.Sprintf("ov%d", idx)
		fg = append(fg, fmt.Sprintf(
			"[%d:v]format=rgba,scale=w=%d:h=-1,colorchannelmixer=aa=%.3f[%s]",
			item.inputIdx, targetW, opacity, ovScaled,
		))
		nextV := fmt.Sprintf("v_ov%d", idx)
		fg = append(fg, fmt.Sprintf(
			"[%s][%s]overlay=x=%s:y=%s%s:format=auto,format=yuv420p[%s]",
			curV, ovScaled, xExpr, yExpr, enableClause, nextV,
		))
		curV = nextV
	}

	// 6) Audio mix: base video audio + delayed TTS voiceovers + BGM (loop / fade / optional ducking).
	if len(baseAudioLabels) == 1 {
		fg = append(fg, "[a_floor]anull[a_base]")
	} else {
		fg = append(fg, fmt.Sprintf(
			"%samix=inputs=%d:duration=longest:dropout_transition=0:normalize=0,atrim=0:%.3f,asetpts=PTS-STARTPTS[a_base]",
			strings.Join(baseAudioLabels, ""), len(baseAudioLabels), fullDurationSec,
		))
	}

	var voLabels []string
	for i, rc := range resolvedClips {
		if rc.voInputIdx < 0 {
			continue
		}
		voVol := rc.clip.VoiceoverVolume
		if voVol <= 0 {
			voVol = 1.0
		}
		delayMS := int(math.Round(rc.timelineStart * 1000))
		label := fmt.Sprintf("vo%d", i)
		// Trim per-shot voiceover to the shot's own duration (with a gentle 30ms tail fade)
		// so an overly long clip never bleeds into the next shot's narration.
		voTrim := rc.durSec
		voFade := math.Min(0.03, voTrim*0.1)
		fg = append(fg, fmt.Sprintf(
			"[%d:a]aresample=48000,aformat=channel_layouts=stereo,atrim=0:%.3f,asetpts=PTS-STARTPTS,afade=t=out:st=%.3f:d=%.3f,volume=%.3f,adelay=%d|%d,apad=whole_dur=%.3f,atrim=0:%.3f,asetpts=PTS-STARTPTS[%s]",
			rc.voInputIdx, voTrim, math.Max(0, voTrim-voFade), voFade, voVol, delayMS, delayMS, fullDurationSec, fullDurationSec, label,
		))
		voLabels = append(voLabels, "["+label+"]")
	}

	hasVO := len(voLabels) > 0
	if hasVO {
		if len(voLabels) == 1 {
			fg = append(fg, fmt.Sprintf("%sanull[a_vo_all]", voLabels[0]))
		} else {
			fg = append(fg, fmt.Sprintf(
				"%samix=inputs=%d:duration=longest:dropout_transition=0:normalize=0,apad=whole_dur=%.3f,atrim=0:%.3f,asetpts=PTS-STARTPTS[a_vo_all]",
				strings.Join(voLabels, ""), len(voLabels), fullDurationSec, fullDurationSec,
			))
		}
	}

	var finalMixInputs []string
	finalMixInputs = append(finalMixInputs, "[a_base]")

	if bgmInputIdx >= 0 && plan.BGM != nil {
		bgmVol := plan.BGM.Volume
		if bgmVol < 0 {
			bgmVol = 0.25
		}
		fadeInSec := float64(max(0, plan.BGM.FadeInMS)) / 1000.0
		fadeOutSec := float64(max(0, plan.BGM.FadeOutMS)) / 1000.0
		bgmChain := buildBGMInputFilter(bgmInputIdx, bgmOffsetMS, bgmEffectiveSec, bgmVol)
		if bgmLoopPeriod > 0 && float64(bgmOffsetMS)/1000+fullDurationSec > bgmLoopPeriod {
			bgmChain += bgmSeamEnvelope(bgmOffsetMS, bgmLoopPeriod)
		}
		if fadeInSec > 0 {
			bgmChain += fmt.Sprintf(",afade=t=in:st=0:d=%.3f:curve=qsin", math.Min(fadeInSec, bgmEffectiveSec*0.4))
		}
		if fadeOutSec > 0 {
			actualFadeOut := math.Min(fadeOutSec, bgmEffectiveSec*0.5)
			fadeStart := math.Max(0, bgmEffectiveSec-actualFadeOut)
			bgmChain += fmt.Sprintf(",afade=t=out:st=%.3f:d=%.3f:curve=qsin", fadeStart, actualFadeOut)
		}
		if bgmEffectiveSec < fullDurationSec {
			bgmChain += fmt.Sprintf(",apad=whole_dur=%.3f,atrim=0:%.3f,asetpts=PTS-STARTPTS", fullDurationSec, fullDurationSec)
		}
		if hasVO && plan.BGM.Ducking {
			fg = append(fg, bgmChain+"[a_bgm_pre]")
			fg = append(fg, "[a_vo_all]asplit=2[a_vo_mix][a_vo_sc]")
			fg = append(fg, "[a_bgm_pre][a_vo_sc]sidechaincompress=threshold=0.04:ratio=6:attack=30:release=350[a_bgm_final]")
			finalMixInputs = append(finalMixInputs, "[a_vo_mix]", "[a_bgm_final]")
		} else {
			fg = append(fg, bgmChain+"[a_bgm_final]")
			if hasVO {
				finalMixInputs = append(finalMixInputs, "[a_vo_all]")
			}
			finalMixInputs = append(finalMixInputs, "[a_bgm_final]")
		}
	} else if hasVO {
		finalMixInputs = append(finalMixInputs, "[a_vo_all]")
	}

	if len(finalMixInputs) == 1 {
		fg = append(fg, "[a_base]alimiter=limit=0.95[a_out]")
	} else {
		fg = append(fg, fmt.Sprintf(
			"%samix=inputs=%d:duration=longest:dropout_transition=0:normalize=0,alimiter=limit=0.95,atrim=0:%.3f,asetpts=PTS-STARTPTS[a_out]",
			strings.Join(finalMixInputs, ""), len(finalMixInputs), fullDurationSec,
		))
	}

	outputPath := filepath.Join(workDir, "output.mp4")
	args = append(args,
		"-filter_complex", strings.Join(fg, ";"),
		"-map", "["+curV+"]",
		"-map", "[a_out]",
		"-threads", strconv.Itoa(threads),
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "22",
		"-pix_fmt", "yuv420p",
		"-x264-params", "rc-lookahead=15:ref=2",
		"-c:a", "aac",
		"-b:a", "128k",
		"-ar", "48000",
		"-ac", "2",
		"-movflags", "+faststart",
		"-shortest",
		outputPath,
	)

	report(40)

	cmd := exec.CommandContext(runCtx, ffmpegBin, args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if len(errMsg) > 400 {
			errMsg = errMsg[len(errMsg)-400:]
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return RenderResult{}, fmt.Errorf("ffmpeg render timed out after %s", timeout)
		}
		return RenderResult{}, fmt.Errorf("ffmpeg render failed: %w (%s)", err, errMsg)
	}

	report(92)

	stat, err := os.Stat(outputPath)
	if err != nil || stat.Size() == 0 {
		return RenderResult{}, errors.New("ffmpeg produced empty output")
	}
	durationMS := int(math.Round(fullDurationSec * 1000))
	if probed, err := ProbeMediaFile(runCtx, ffprobeBin, outputPath); err == nil && probed.DurationMS > 0 {
		durationMS = probed.DurationMS
	}
	report(100)
	return RenderResult{
		OutputPath: outputPath,
		DurationMS: durationMS,
		ByteSize:   stat.Size(),
	}, nil
}

func overlayPositionExpr(pos string, margin int) (string, string) {
	switch strings.ToLower(strings.TrimSpace(pos)) {
	case "top-left":
		return strconv.Itoa(margin), strconv.Itoa(margin)
	case "bottom-left":
		return strconv.Itoa(margin), fmt.Sprintf("H-h-%d", margin)
	case "bottom-right":
		return fmt.Sprintf("W-w-%d", margin), fmt.Sprintf("H-h-%d", margin)
	case "center":
		return "(W-w)/2", "(H-h)/2"
	default: // "top-right"
		return fmt.Sprintf("W-w-%d", margin), strconv.Itoa(margin)
	}
}

func overlayEnableExpr(ov RenderOverlay, totalSec float64) string {
	switch strings.ToLower(strings.TrimSpace(ov.Timing)) {
	case "intro":
		dur := float64(max(500, ov.DurationMS)) / 1000.0
		if ov.DurationMS == 0 {
			dur = math.Min(3.0, totalSec)
		}
		return fmt.Sprintf(":enable='between(t,0,%.3f)'", math.Min(dur, totalSec))
	case "outro":
		dur := float64(max(500, ov.DurationMS)) / 1000.0
		if ov.DurationMS == 0 {
			dur = math.Min(3.0, totalSec)
		}
		start := math.Max(0, totalSec-dur)
		return fmt.Sprintf(":enable='between(t,%.3f,%.3f)'", start, totalSec)
	case "custom":
		start := float64(max(0, ov.StartMS)) / 1000.0
		end := float64(ov.EndMS) / 1000.0
		if end <= start {
			end = totalSec
		}
		return fmt.Sprintf(":enable='between(t,%.3f,%.3f)'", start, math.Min(end, totalSec))
	default:
		return ""
	}
}

func escapeFFmpegFilterPath(p string) string {
	p = strings.ReplaceAll(p, `\`, `\\`)
	p = strings.ReplaceAll(p, `:`, `\:`)
	p = strings.ReplaceAll(p, `'`, `\'`)
	return p
}

// Trim after demuxer looping so subsequent iterations start at file zero, not at the selected entry point.
func buildBGMInputFilter(idx, offsetMS int, duration, volume float64) string {
	return fmt.Sprintf("[%d:a]aresample=48000,aformat=channel_layouts=stereo,atrim=start_sample=%d:end_sample=%d,asetpts=N/SR/TB,volume=%.3f", idx, offsetMS*48, offsetMS*48+int(math.Round(duration*48000)), volume)
}

// A short sample-level dip on either side of each loop seam suppresses clicks
// without changing the timeline or the selected source in-point.
func bgmSeamEnvelope(offsetMS int, period float64) string {
	phase := fmt.Sprintf("mod(t+%.3f,%.3f)", float64(offsetMS)/1000, period)
	gain := fmt.Sprintf("min(1,min(%s,%.3f-%s)/%.3f)", phase, period, phase, math.Min(0.025, period/4))
	return fmt.Sprintf(",aeval=exprs='val(0)*%s|val(1)*%s':channel_layout=stereo", gain, gain)
}

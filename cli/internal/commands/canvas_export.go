package commands

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

func (a *App) cmdCanvasExport(ctx context.Context, api *apiHelper, cmd string, args []string) (any, error) {
	f := flag.NewFlagSet("canvas export", flag.ContinueOnError)
	file := f.String("file", "", "Export request or raw assembly JSON (default: read the canvas)")
	bgmID := f.String("bgm-asset-id", "", "Override the assembly BGM with an owned audio asset")
	offset := f.Int("bgm-start-offset-ms", -1, "BGM in-point in ms (0–600000)")
	shot := f.Int("climax-shot", -1, "Zero-based climax shot index in assembly.clips")
	align := f.Bool("align-climax", false, "Align to analyzed BGM using measured rendered timings")
	mute := f.Bool("mute-video", false, "Mute video source audio (default when adding BGM)")
	keep := f.Bool("keep-video-audio", false, "Keep video source audio at 1.0")
	videoVolume := f.Float64("video-volume", -1, "Video source volume, 0.0–2.0 (-1: automatic)")
	fadeIn := f.Int("fade-in-ms", -1, "BGM fade-in in ms (-1: automatic)")
	fadeOut := f.Int("fade-out-ms", -1, "BGM fade-out in ms (-1: automatic)")
	wait := f.Bool("wait", false, "Wait until the export finishes")
	interval := f.Duration("poll-interval", 3*time.Second, "Export status poll interval")
	out := f.String("out", "", "Download the MP4 to this path (implies --wait)")

	switch cmd {
	case "exports":
		if hasAnyHelpArg(args) {
			return helpOutput{text: "Usage:\n  ttapi canvas exports <canvas_id> [--json]\n\nList render exports for a canvas.\n"}, nil
		}
	case "export-get":
		if hasAnyHelpArg(args) {
			return helpOutput{text: "Usage:\n  ttapi canvas export-get <canvas_id> <export_id> [--json]\n\nGet status of a canvas export job.\n"}, nil
		}
	case "export-download":
		if hasLeadingHelpArg(args) {
			return helpOutput{text: "Usage:\n  ttapi canvas export-download <canvas_id> <export_id> --out <file.mp4> [--json]\n\nFlags:\n  -out string\n    \tLocal output file\n"}, nil
		}
	default:
		if hasLeadingHelpArg(args) {
			return formatFlagHelp(f, "ttapi canvas export <canvas_id> [--file <spec.json>] [--bgm-asset-id ID] [--wait] [--out <file.mp4>]"), nil
		}
	}

	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return nil, errors.New("provide a canvas id")
	}
	canvasPath := "/canvases/" + url.PathEscape(args[0])
	path := canvasPath + "/exports"
	switch cmd {
	case "exports":
		if len(args) != 1 {
			return nil, errors.New("usage: ttapi canvas exports <canvas_id>")
		}
		return api.doJSONGet(ctx, path, nil)
	case "export-get", "export-download":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("provide an export id")
		}
		path += "/" + url.PathEscape(args[1])
		if cmd == "export-get" {
			if len(args) != 2 {
				return nil, errors.New("usage: ttapi canvas export-get <canvas_id> <export_id>")
			}
			return api.doJSONGet(ctx, path, nil)
		}
		return a.canvasDownload(ctx, api, "canvas export-download", path+"/content", args[2:])
	}
	if h, shown, err := parseFlagSet(f, args[1:], "ttapi canvas export <canvas_id> [--file <spec.json>] [--bgm-asset-id ID] [--wait] [--out <file.mp4>]"); shown || err != nil {
		return h, err
	}
	if f.NArg() != 0 {
		return nil, errors.New("usage: ttapi canvas export <canvas_id> [--file <spec.json>] [--wait] [--out <file.mp4>]")
	}
	if *offset < -1 || *offset > 600000 || *shot < -1 || (*align && *offset >= 0) {
		return nil, errors.New("invalid offset or shot; choose explicit offset or --align-climax")
	}
	if math.IsNaN(*videoVolume) || (*videoVolume != -1 && (*videoVolume < 0 || *videoVolume > 2)) ||
		(*mute && *keep) || ((*mute || *keep) && *videoVolume != -1) {
		return nil, errors.New("choose one of --mute-video, --keep-video-audio, or --video-volume (0.0–2.0)")
	}
	if *fadeIn < -1 || *fadeIn > 10000 || *fadeOut < -1 || *fadeOut > 10000 || *interval <= 0 || (*out != "" && strings.TrimSpace(*out) == "") {
		return nil, errors.New("invalid fade duration, poll interval, or output path")
	}
	body := map[string]json.RawMessage{}
	var assembly map[string]json.RawMessage
	var err error
	if *file != "" {
		raw, err := readJSONFile(*file)
		if err != nil {
			return nil, err
		}
		assembly, err = jsonObject(raw)
		if err != nil {
			return nil, err
		}
		if payload, ok := assembly["assembly"]; ok {
			body = assembly
			assembly, err = jsonObject(payload)
			if err != nil {
				return nil, err
			}
		}
	} else {
		raw, err := api.doJSONGet(ctx, canvasPath, nil)
		if err != nil {
			return nil, err
		}
		assembly, err = canvasExportAssembly(raw)
		if err != nil {
			return nil, err
		}
	}
	bgm := map[string]json.RawMessage{}
	if v, ok := assembly["bgm"]; ok && string(v) != "null" {
		bgm, err = jsonObject(v)
		if err != nil {
			return nil, err
		}
	}
	if *bgmID != "" {
		if _, ok := bgm["volume"]; !ok {
			setJSON(bgm, "volume", .25)
		}
		if _, ok := bgm["loop"]; !ok {
			setJSON(bgm, "loop", true)
		}
		if _, ok := bgm["ducking"]; !ok {
			setJSON(bgm, "ducking", true)
		}
		setJSON(bgm, "audio_id", *bgmID)
		delete(bgm, "preset_id")
	}
	if *offset >= 0 {
		setJSON(bgm, "start_offset_ms", *offset)
		delete(assembly, "align_climax")
	}
	if *shot >= 0 {
		setJSON(assembly, "climax_shot_index", *shot)
	}
	if *align {
		var id string
		if json.Unmarshal(bgm["audio_id"], &id) != nil || id == "" {
			return nil, errors.New("--align-climax requires --bgm-asset-id or assembly.bgm.audio_id")
		}
		var index int
		if json.Unmarshal(assembly["climax_shot_index"], &index) != nil || index < 0 {
			return nil, errors.New("--align-climax requires --climax-shot or assembly.climax_shot_index")
		}
		asset, err := api.doJSONGet(ctx, bgmAssetsPath+url.PathEscape(id), nil)
		if err != nil {
			return nil, err
		}
		var music bgmAssetResult
		if json.Unmarshal(asset, &music) != nil || music.Status != "completed" || music.DurationMS <= 0 || len(music.Metadata.EnergyCurve) != 96 {
			return nil, errors.New("selected audio has no completed BGM energy analysis")
		}
		setJSON(assembly, "align_climax", true)
		delete(bgm, "start_offset_ms")
	}
	var audioID, presetID string
	_ = json.Unmarshal(bgm["audio_id"], &audioID)
	_ = json.Unmarshal(bgm["preset_id"], &presetID)
	hasBGM := audioID != "" || presetID != ""
	if !hasBGM && (*fadeIn >= 0 || *fadeOut >= 0) {
		return nil, errors.New("--fade-in-ms and --fade-out-ms require a BGM asset or preset")
	}
	// An explicit file remains authoritative unless CLI flags mount music or
	// override a setting. Discovery mode fills missing defaults in saved settings.
	autoMix := hasBGM && (*file == "" || *bgmID != "")
	if *fadeIn >= 0 {
		setJSON(bgm, "fade_in_ms", *fadeIn)
	} else if autoMix && (len(bgm["fade_in_ms"]) == 0 || *offset >= 0) {
		var start int
		_ = json.Unmarshal(bgm["start_offset_ms"], &start)
		value := 0
		if start > 0 || *align {
			value = 1200
		}
		setJSON(bgm, "fade_in_ms", value)
	}
	if *fadeOut >= 0 {
		setJSON(bgm, "fade_out_ms", *fadeOut)
	} else if autoMix && len(bgm["fade_out_ms"]) == 0 {
		setJSON(bgm, "fade_out_ms", 2000)
	}
	volume := *videoVolume
	switch {
	case *keep:
		volume = 1
	case *mute || (volume == -1 && autoMix):
		volume = 0
	}
	if volume != -1 {
		var clips []map[string]json.RawMessage
		if err := json.Unmarshal(assembly["clips"], &clips); err != nil || len(clips) == 0 {
			return nil, errors.New("video audio override requires assembly clips")
		}
		for _, clip := range clips {
			if clip == nil {
				return nil, errors.New("assembly clips must be JSON objects")
			}
			setJSON(clip, "video_volume", volume)
		}
		setJSON(assembly, "clips", clips)
	}
	if len(bgm) > 0 {
		setJSON(assembly, "bgm", bgm)
	}
	setJSON(body, "assembly", assembly)
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	res, _, err := api.doJSON(ctx, client.RequestOptions{Method: http.MethodPost, Path: path, Body: data})
	if err != nil || (!*wait && *out == "") {
		return res, err
	}
	return waitForCanvasExport(ctx, api, path, res, *interval, *out)
}

func waitForCanvasExport(ctx context.Context, api *apiHelper, path string, raw json.RawMessage, interval time.Duration, out string) (any, error) {
	type receipt struct {
		ID           string `json:"id"`
		Status       string `json:"status"`
		ErrorMessage string `json:"error_message"`
	}
	var job receipt
	if json.Unmarshal(raw, &job) != nil || job.ID == "" {
		return nil, errors.New("submission returned no export ID; check canvas exports before retrying")
	}
	id := job.ID
	path += "/" + url.PathEscape(id)
	for {
		switch job.Status {
		case "completed":
			if out == "" {
				return raw, nil
			}
			n, mime, err := api.c.DownloadAuthenticated(ctx, path+"/content", nil, out)
			if err != nil {
				return nil, fmt.Errorf("download export %s (retry with canvas export-download): %w", id, err)
			}
			return map[string]any{"export": raw, "export_id": id, "download": map[string]any{"path": out, "bytes": n, "content_type": mime}}, nil
		case "failed":
			return nil, fmt.Errorf("export %s failed: %s", id, job.ErrorMessage)
		case "queued", "running":
		default:
			return nil, fmt.Errorf("export %s returned unexpected status %q", id, job.Status)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("waiting for export %s (resume with canvas export-get): %w", id, ctx.Err())
		case <-timer.C:
		}
		var err error
		raw, err = api.doJSONGet(ctx, path, nil)
		if err != nil {
			return nil, fmt.Errorf("poll export %s (resume with canvas export-get): %w", id, err)
		}
		job = receipt{}
		if json.Unmarshal(raw, &job) != nil || job.ID != id {
			return nil, fmt.Errorf("invalid response for export %s", id)
		}
	}
}

func jsonObject(raw []byte) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return nil, errors.New("export spec and assembly fields must be JSON objects")
	}
	return obj, nil
}

func setJSON(m map[string]json.RawMessage, key string, value any) { m[key], _ = json.Marshal(value) }

func (a *App) canvasDownload(ctx context.Context, api *apiHelper, label, path string, args []string) (any, error) {
	f := flag.NewFlagSet(label, flag.ContinueOnError)
	out := f.String("out", "", "Local output file")
	if h, shown, err := parseFlagSet(f, args, "ttapi "+label+" <id> --out <file>"); shown || err != nil {
		return h, err
	}
	if f.NArg() != 0 || strings.TrimSpace(*out) == "" {
		return nil, errors.New("--out <file> is required")
	}
	dl, err := api.c.DownloadAuthenticatedVerified(ctx, path, nil, *out)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"path":           *out,
		"bytes":          dl.Bytes,
		"content_type":   dl.ContentType,
		"content_sha256": dl.ContentSHA256,
	}, nil
}

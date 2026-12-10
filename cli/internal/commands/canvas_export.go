package commands

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/url"
	"strings"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

func (a *App) cmdCanvasExport(ctx context.Context, api *apiHelper, cmd string, args []string) (any, error) {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return nil, errors.New("provide a canvas id")
	}
	path := "/canvases/" + url.PathEscape(args[0]) + "/exports"
	switch cmd {
	case "exports":
		if len(args) != 1 {
			return nil, errors.New("usage: sub2 canvas exports <canvas_id>")
		}
		return api.doJSONGet(ctx, path, nil)
	case "export-get", "export-download":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("provide an export id")
		}
		path += "/" + url.PathEscape(args[1])
		if cmd == "export-get" {
			if len(args) != 2 {
				return nil, errors.New("usage: sub2 canvas export-get <canvas_id> <export_id>")
			}
			return api.doJSONGet(ctx, path, nil)
		}
		return a.canvasDownload(ctx, api, "canvas export-download", path+"/content", args[2:])
	}
	f := flag.NewFlagSet("canvas export", flag.ContinueOnError)
	f.SetOutput(a.Stderr)
	file := f.String("file", "", "Export request JSON, or a raw assembly JSON")
	bgmID := f.String("bgm-asset-id", "", "Override the assembly BGM with an owned audio asset")
	offset := f.Int("bgm-start-offset-ms", -1, "BGM in-point in ms (0–600000)")
	shot := f.Int("climax-shot", -1, "Zero-based climax shot index in assembly.clips")
	align := f.Bool("align-climax", false, "Align to analyzed BGM using measured rendered timings")
	if err := f.Parse(args[1:]); err != nil {
		return nil, err
	}
	if f.NArg() != 0 || *file == "" {
		return nil, errors.New("usage: sub2 canvas export <canvas_id> --file <spec.json>")
	}
	if *offset < -1 || *offset > 600000 || *shot < -1 || (*align && *offset >= 0) {
		return nil, errors.New("invalid offset or shot; choose explicit offset or --align-climax")
	}
	raw, err := readJSONFile(*file)
	if err != nil {
		return nil, err
	}
	body, err := jsonObject(raw)
	if err != nil {
		return nil, err
	}
	assembly := body
	if payload, ok := body["assembly"]; ok {
		assembly, err = jsonObject(payload)
		if err != nil {
			return nil, err
		}
	} else {
		body = map[string]json.RawMessage{}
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
	if len(bgm) > 0 {
		setJSON(assembly, "bgm", bgm)
	}
	setJSON(body, "assembly", assembly)
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	res, _, err := api.doJSON(ctx, client.RequestOptions{Method: http.MethodPost, Path: path, Body: data})
	return res, err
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
	f.SetOutput(a.Stderr)
	out := f.String("out", "", "Local output file")
	if err := f.Parse(args); err != nil {
		return nil, err
	}
	if f.NArg() != 0 || strings.TrimSpace(*out) == "" {
		return nil, errors.New("--out <file> is required")
	}
	n, mime, err := api.c.DownloadAuthenticated(ctx, path, nil, *out)
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": *out, "bytes": n, "content_type": mime}, nil
}

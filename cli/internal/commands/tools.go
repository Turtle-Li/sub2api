package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

func (a *App) cmdTools(ctx context.Context, profile string, jsonOut bool, args []string) (any, error) {
	if len(args) == 0 || hasAnyHelpArg(args) {
		return helpOutput{text: toolsHelpText}, nil
	}
	if err := a.requireAuth(); err != nil {
		return nil, err
	}
	api := a.api(profile)
	tool := args[0]
	if tool == "quota" {
		if len(args) != 1 {
			return nil, errors.New("usage: ttapi tools quota [--json]")
		}
		return api.doJSONGet(ctx, "/media-tools/quota", nil)
	}
	fs := flag.NewFlagSet("tools "+tool, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var image, mask, file, engine, lang, srt, out, path string
	var weight float64
	var words bool
	fs.StringVar(&out, "out", "", "output file")
	switch tool {
	case "transcribe":
		path = "/media-tools/transcribe"
		fs.StringVar(&file, "file", "", "audio or video")
		fs.StringVar(&engine, "engine", "whisper", "transcription engine")
		fs.StringVar(&lang, "lang", "auto", "language")
		fs.BoolVar(&words, "words", false, "word timestamps")
		fs.StringVar(&srt, "srt", "", "subtitle file")
	case "remove-bg", "inpaint", "face-restore":
		fs.StringVar(&image, "image", "", "input image")
		switch tool {
		case "remove-bg":
			path = "/media-tools/remove-bg"
		case "inpaint":
			path = "/media-tools/inpaint"
			fs.StringVar(&mask, "mask", "", "mask image")
		case "face-restore":
			path = "/media-tools/face-restore"
			fs.Float64Var(&weight, "weight", 0.75, "restoration weight")
		}
	default:
		return nil, fmt.Errorf("unknown tool %q (run ttapi tools --help)", tool)
	}
	if err := fs.Parse(args[1:]); err != nil {
		return nil, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("unexpected tools argument %q", fs.Arg(0))
	}
	if tool == "transcribe" {
		if file == "" || (engine != "whisper" && engine != "sensevoice") {
			return nil, errors.New("transcribe requires --file and --engine whisper|sensevoice")
		}
		if out != "" && srt != "" && filepath.Clean(out) == filepath.Clean(srt) {
			return nil, errors.New("--out and --srt must be different files")
		}
	} else {
		if image == "" || out == "" {
			return nil, errors.New("--image and --out are required")
		}
		if tool == "inpaint" && mask == "" {
			return nil, errors.New("--mask is required")
		}
		if math.IsNaN(weight) || weight < 0 || weight > 1 {
			return nil, errors.New("--weight must be between 0 and 1")
		}
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for _, input := range []struct{ name, path string }{{"image", image}, {"mask", mask}, {"file", file}} {
		if input.path != "" {
			if err := writeToolFile(w, input.name, input.path); err != nil {
				return nil, err
			}
		}
	}
	fields := map[string]string{}
	if tool == "transcribe" {
		fields = map[string]string{"engine": engine, "language": lang, "word_timestamps": strconv.FormatBool(words)}
	} else if tool == "face-restore" {
		fields["weight"] = strconv.FormatFloat(weight, 'f', -1, 64)
	}
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	opts := client.RequestOptions{Method: http.MethodPost, Path: path, ContentType: w.FormDataContentType(), Body: body.Bytes()}
	if tool == "transcribe" {
		raw, _, err := api.c.DoJSON(ctx, opts)
		if err != nil {
			return nil, err
		}
		var transcript struct{ Text, SRT *string }
		if json.Unmarshal(raw, &transcript) != nil || transcript.Text == nil || transcript.SRT == nil {
			return nil, errors.New("invalid transcription response")
		}
		if out != "" {
			if err := writeBytesAtomic(out, []byte(*transcript.Text)); err != nil {
				return nil, err
			}
		}
		if srt != "" {
			if err := writeBytesAtomic(srt, []byte(*transcript.SRT)); err != nil {
				return nil, err
			}
		}
		if !jsonOut {
			return plainTextOutput{text: *transcript.Text + "\n"}, nil
		}
		return raw, nil
	}
	data, headers, err := api.c.DoRaw(ctx, opts)
	if err != nil {
		return nil, err
	}
	if http.DetectContentType(data) != "image/png" {
		return nil, errors.New("expected PNG response")
	}
	if err := writeBytesAtomic(out, data); err != nil {
		return nil, err
	}
	get := func(k string) string { return headers.Get("X-Media-Tools-" + k) }
	if !jsonOut {
		faces := ""
		if n := get("Faces"); n != "" {
			faces = ", faces " + n
		}
		return plainTextOutput{text: fmt.Sprintf("%s: %s (%s, %s ms, size %s%s) · quota %s/%s remaining\n", tool, out, get("Model"), get("Infer-Ms"), get("Output-Size"), faces, get("Quota-Remaining"), get("Quota-Limit"))}, nil
	}
	remaining, _ := strconv.Atoi(get("Quota-Remaining"))
	limit, _ := strconv.Atoi(get("Quota-Limit"))
	result := map[string]any{"tool": tool, "out": out, "model": get("Model"), "output_size": get("Output-Size"), "quota": map[string]int{"remaining": remaining, "limit": limit}}
	if n, err := strconv.ParseFloat(get("Infer-Ms"), 64); err == nil {
		result["infer_ms"] = n
	}
	if n, err := strconv.Atoi(get("Faces")); err == nil {
		result["faces"] = n
	}
	return result, nil
}

func writeToolFile(w *multipart.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	// Bound the CLI buffer by the public ingress ceiling. The server applies
	// the actual per-file limits published by tools quota.
	const ceiling = 128 << 20
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > ceiling {
		return fmt.Errorf("invalid --%s: expected a nonempty regular file up to 128 MiB", name)
	}
	dst, err := w.CreateFormFile(name, name+strings.ToLower(filepath.Ext(path)))
	if err != nil {
		return err
	}
	_, err = io.CopyN(dst, f, info.Size())
	return err
}

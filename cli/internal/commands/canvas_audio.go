package commands

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

const canvasAudioMaxUploadBytes = 20 << 20

func (a *App) cmdCanvasAudio(ctx context.Context, api *apiHelper, subcmd string, args []string) (any, error) {
	switch subcmd {
	case "audio-upload":
		fs := flag.NewFlagSet("canvas audio-upload", flag.ContinueOnError)
		filePath := fs.String("file", "", "Local audio file (WAV/MP3/M4A/OGG/FLAC, <=20 MiB)")
		boardID := fs.String("board-id", "", "Optional owned canvas ID to associate the asset with")
		kind := fs.String("kind", "tts", "Audio asset kind: tts, bgm, sfx, or upload")
		title := fs.String("title", "", "Optional display title (defaults to filename)")
		mood := fs.String("mood", "", "Optional mood hint")
		usageLine := "ttapi canvas audio-upload --file <audio.wav|mp3> [--board-id CANVAS_ID] [--kind tts|bgm|sfx|upload] [--title TEXT] [--mood TEXT] [--json]"
		if h, shown, err := parseFlagSet(fs, args, usageLine,
			"Uploads a local audio file into your private canvas audio library and returns its asset id for clip voiceover_audio_id or BGM binding."); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected canvas audio-upload argument %q", fs.Arg(0))
		}
		if strings.TrimSpace(*filePath) == "" {
			return nil, errors.New("--file <audio_path> is required")
		}
		resolvedKind := strings.ToLower(strings.TrimSpace(*kind))
		if resolvedKind == "voiceover" {
			resolvedKind = "tts"
		}
		switch resolvedKind {
		case "tts", "bgm", "sfx", "upload":
		default:
			return nil, fmt.Errorf("invalid --kind %q (supported: tts, bgm, sfx, upload)", *kind)
		}
		data, err := os.ReadFile(strings.TrimSpace(*filePath))
		if err != nil {
			return nil, fmt.Errorf("read audio file %q: %w", *filePath, err)
		}
		if len(data) == 0 {
			return nil, errors.New("audio file is empty")
		}
		if len(data) > canvasAudioMaxUploadBytes {
			return nil, errors.New("audio file exceeds 20 MiB limit")
		}

		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("kind", resolvedKind)
		if bid := strings.TrimSpace(*boardID); bid != "" {
			_ = mw.WriteField("board_id", bid)
		}
		if t := strings.TrimSpace(*title); t != "" {
			_ = mw.WriteField("title", t)
		}
		if m := strings.TrimSpace(*mood); m != "" {
			_ = mw.WriteField("mood", m)
		}
		filename := filepath.Base(strings.TrimSpace(*filePath))
		contentType := detectAudioUploadMIME(filename, data)
		partHeader := make(textproto.MIMEHeader)
		partHeader.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, filename))
		partHeader.Set("Content-Type", contentType)
		part, err := mw.CreatePart(partHeader)
		if err != nil {
			return nil, fmt.Errorf("create multipart file part: %w", err)
		}
		if _, err := part.Write(data); err != nil {
			return nil, fmt.Errorf("write multipart audio bytes: %w", err)
		}
		if err := mw.Close(); err != nil {
			return nil, fmt.Errorf("finalize multipart form: %w", err)
		}

		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method:      http.MethodPost,
			Path:        "/canvases/audio/assets",
			Body:        buf.Bytes(),
			ContentType: mw.FormDataContentType(),
		})
		return raw, err

	case "audio-list":
		fs := flag.NewFlagSet("canvas audio-list", flag.ContinueOnError)
		boardID := fs.String("board-id", "", "Optional canvas ID filter")
		kind := fs.String("kind", "", "Optional kind filter (tts, bgm, sfx, upload)")
		limit := fs.Int("limit", 0, "Optional page limit")
		offset := fs.Int("offset", 0, "Optional page offset")
		if h, shown, err := parseFlagSet(fs, args, "ttapi canvas audio-list [--board-id CANVAS_ID] [--kind tts|bgm|sfx|upload] [--limit N] [--offset N] [--json]"); shown || err != nil {
			return h, err
		}
		if fs.NArg() != 0 {
			return nil, fmt.Errorf("unexpected canvas audio-list argument %q", fs.Arg(0))
		}
		q := url.Values{}
		if bid := strings.TrimSpace(*boardID); bid != "" {
			q.Set("board_id", bid)
		}
		if k := strings.TrimSpace(*kind); k != "" {
			q.Set("kind", k)
		}
		if *limit > 0 {
			q.Set("limit", strconv.Itoa(*limit))
		}
		if *offset > 0 {
			q.Set("offset", strconv.Itoa(*offset))
		}
		return api.doJSONGet(ctx, "/canvases/audio/assets", q)

	case "audio-delete":
		if hasAnyHelpArg(args) {
			return helpOutput{text: "Usage:\n  ttapi canvas audio-delete <asset_id> [--json]\n\nDelete an owned canvas audio asset.\n"}, nil
		}
		if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
			return nil, errors.New("usage: ttapi canvas audio-delete <asset_id>")
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodDelete,
			Path:   "/canvases/audio/assets/" + url.PathEscape(strings.TrimSpace(args[0])),
		})
		return raw, err

	default:
		return nil, fmt.Errorf("unknown canvas audio subcommand %q (run `ttapi canvas --help`)", subcmd)
	}
}

func detectAudioUploadMIME(filename string, data []byte) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".wav":
		return "audio/wav"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".ogg":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	}
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(filename))); strings.HasPrefix(ct, "audio/") {
		return ct
	}
	if ct := http.DetectContentType(data); strings.HasPrefix(ct, "audio/") {
		return ct
	}
	return "application/octet-stream"
}

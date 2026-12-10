package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Wei-Shaw/sub2api/cli/internal/client"
)

func (a *App) cmdTTS(ctx context.Context, profile string, args []string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("usage: sub2 tts <quote|generate> [flags]")
	}
	api := a.api(profile)
	switch args[0] {
	case "quote":
		return a.cmdTTSSubmit(ctx, api, args[1:], true)
	case "generate":
		return a.cmdTTSSubmit(ctx, api, args[1:], false)
	default:
		return nil, fmt.Errorf("unknown tts subcommand %q", args[0])
	}
}

func (a *App) cmdTTSSubmit(ctx context.Context, api *apiHelper, args []string, forceDryRun bool) (any, error) {
	fs := flag.NewFlagSet("tts generate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	model := fs.String("model", "", "TTS model ID (e.g. qwen3-tts-flash)")
	text := fs.String("text", "", "Spoken text input")
	textFile := fs.String("text-file", "", "Optional UTF-8 file containing spoken text")
	voice := fs.String("voice", "", "Preset voice name or enrolled custom voice_id")
	format := fs.String("format", "", "Optional audio format (e.g. mp3, wav)")
	speed := fs.Float64("speed", 0, "Optional speech speed multiplier")
	instructions := fs.String("instructions", "", "Optional style/delivery instructions")
	outPath := fs.String("out", "", "Output audio file path (required for non-dry-run)")
	dryRun := fs.Bool("dry-run", false, "Quote only without synthesizing or debiting balance")
	idempKey := fs.String("idempotency-key", "", "Explicit Idempotency-Key (auto-generated if omitted)")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	spoken := strings.TrimSpace(*text)
	if spoken == "" && strings.TrimSpace(*textFile) != "" {
		rawText, err := os.ReadFile(strings.TrimSpace(*textFile))
		if err != nil {
			return nil, fmt.Errorf("read text file: %w", err)
		}
		spoken = strings.TrimSpace(string(rawText))
	}
	if strings.TrimSpace(*model) == "" || spoken == "" {
		return nil, errors.New("--model and (--text or --text-file) are required")
	}

	payload := map[string]any{
		"model": strings.TrimSpace(*model),
		"input": spoken,
	}
	if v := strings.TrimSpace(*voice); v != "" {
		payload["voice"] = v
	}
	if f := strings.TrimSpace(*format); f != "" {
		payload["response_format"] = f
	}
	if *speed > 0 {
		payload["speed"] = *speed
	}
	if inst := strings.TrimSpace(*instructions); inst != "" {
		payload["instructions"] = inst
	}
	body, _ := json.Marshal(payload)

	if forceDryRun || *dryRun {
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/audio/tts/quote",
			Body:   body,
		})
		return raw, err
	}

	if strings.TrimSpace(*outPath) == "" {
		return nil, errors.New("--out <file> is required when generating audio (or pass --dry-run)")
	}
	key, err := ensureIdempotencyKey(*idempKey)
	if err != nil {
		return nil, err
	}
	raw, headers, err := api.c.DoRaw(ctx, client.RequestOptions{
		Method:         http.MethodPost,
		Path:           "/audio/tts",
		Body:           body,
		IdempotencyKey: key,
	})
	if err != nil {
		return nil, err
	}

	// Idempotent replays of completed TTS return JSON metadata (audio_replayable:false)
	// rather than binary audio; never overwrite the output audio file with JSON metadata.
	contentType := strings.ToLower(strings.TrimSpace(headers.Get("Content-Type")))
	if strings.EqualFold(headers.Get("X-Idempotency-Replayed"), "true") || strings.HasPrefix(contentType, "application/json") {
		var meta any
		if json.Unmarshal(raw, &meta) == nil {
			return map[string]any{
				"replayed":        true,
				"idempotency_key": key,
				"receipt":         meta,
			}, nil
		}
	}

	if err := writeBytesAtomic(*outPath, raw); err != nil {
		return nil, err
	}
	return map[string]any{
		"path":            *outPath,
		"bytes":           len(raw),
		"content_type":    headers.Get("Content-Type"),
		"operation_id":    headers.Get("X-Sub2-Operation-Id"),
		"billed_chars":    headers.Get("X-Sub2-Billed-Chars"),
		"char_source":     headers.Get("X-Sub2-Char-Source"),
		"idempotency_key": key,
	}, nil
}

func (a *App) cmdVoiceWrite(ctx context.Context, api *apiHelper, subcmd string, args []string) (any, error) {
	switch subcmd {
	case "quote":
		return a.cmdVoiceEnroll(ctx, api, args, true)
	case "clone", "enroll":
		return a.cmdVoiceEnroll(ctx, api, args, false)
	case "update":
		if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
			return nil, errors.New("usage: sub2 voice update <voice_id> [--name NAME] [--description DESC]")
		}
		voiceID := args[0]
		fs := flag.NewFlagSet("voice update", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		name := fs.String("name", "", "New voice display name")
		desc := fs.String("description", "", "New voice description")
		if err := fs.Parse(args[1:]); err != nil {
			return nil, err
		}
		payload := map[string]any{}
		if v := strings.TrimSpace(*name); v != "" {
			payload["name"] = v
		}
		if v := strings.TrimSpace(*desc); v != "" {
			payload["description"] = v
		}
		if len(payload) == 0 {
			return nil, errors.New("provide at least --name or --description")
		}
		body, _ := json.Marshal(payload)
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPatch,
			Path:   "/voices/" + url.PathEscape(voiceID),
			Body:   body,
		})
		return raw, err
	case "delete":
		if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
			return nil, errors.New("usage: sub2 voice delete <voice_id>")
		}
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodDelete,
			Path:   "/voices/" + url.PathEscape(args[0]),
		})
		return raw, err
	default:
		return nil, fmt.Errorf("unknown voice subcommand %q", subcmd)
	}
}

func (a *App) cmdVoiceEnroll(ctx context.Context, api *apiHelper, args []string, forceDryRun bool) (any, error) {
	fs := flag.NewFlagSet("voice clone", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	targetModel := fs.String("model", "", "Target TTS model for the cloned voice (e.g. qwen-audio-3.1-tts-plus)")
	filePath := fs.String("file", "", "Local audio sample file (WAV/MP3/M4A/OGG/FLAC, <=10 MiB)")
	name := fs.String("name", "", "Display name for the custom voice")
	language := fs.String("language", "", "Optional sample language (e.g. zh, en)")
	sampleText := fs.String("text", "", "Optional transcript of the audio sample")
	dryRun := fs.Bool("dry-run", false, "Quote enrollment cost and quota without uploading or enrolling")
	idempKey := fs.String("idempotency-key", "", "Explicit Idempotency-Key (auto-generated if omitted)")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	if forceDryRun || *dryRun {
		payload := map[string]any{}
		if m := strings.TrimSpace(*targetModel); m != "" {
			payload["target_model"] = m
		}
		body, _ := json.Marshal(payload)
		raw, _, err := api.doJSON(ctx, client.RequestOptions{
			Method: http.MethodPost,
			Path:   "/voices/enroll/quote",
			Body:   body,
		})
		return raw, err
	}

	if strings.TrimSpace(*targetModel) == "" || strings.TrimSpace(*filePath) == "" {
		return nil, errors.New("--model and --file <audio_path> are required (or pass --dry-run)")
	}
	sampleBytes, err := os.ReadFile(strings.TrimSpace(*filePath))
	if err != nil {
		return nil, fmt.Errorf("read audio sample %q: %w", *filePath, err)
	}
	if len(sampleBytes) == 0 {
		return nil, errors.New("audio sample file is empty")
	}
	if len(sampleBytes) > 10<<20 {
		return nil, errors.New("audio sample file exceeds 10 MiB limit")
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("target_model", strings.TrimSpace(*targetModel))
	_ = mw.WriteField("provider", "dashscope")
	if v := strings.TrimSpace(*name); v != "" {
		_ = mw.WriteField("name", v)
	}
	if v := strings.TrimSpace(*language); v != "" {
		_ = mw.WriteField("language", v)
	}
	if v := strings.TrimSpace(*sampleText); v != "" {
		_ = mw.WriteField("text", v)
	}
	part, err := mw.CreateFormFile("file", filepath.Base(*filePath))
	if err != nil {
		return nil, fmt.Errorf("create multipart audio field: %w", err)
	}
	if _, err := part.Write(sampleBytes); err != nil {
		return nil, fmt.Errorf("write multipart audio bytes: %w", err)
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("finalize multipart form: %w", err)
	}

	key, err := ensureIdempotencyKey(*idempKey)
	if err != nil {
		return nil, err
	}
	raw, _, err := api.doJSON(ctx, client.RequestOptions{
		Method:         http.MethodPost,
		Path:           "/voices",
		Body:           buf.Bytes(),
		ContentType:    mw.FormDataContentType(),
		IdempotencyKey: key,
	})
	return raw, err
}

func writeBytesAtomic(outPath string, data []byte) error {
	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".sub2-audio-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp audio file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

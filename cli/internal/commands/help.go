package commands

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const libraryHelpText = `Inspiration and field-tested resources (account:read):
  ttapi library meta [--json]
  ttapi library recommend <idea> [--tab all|skills|ads|aso|playbooks|directions] [--stack vue,tailwind] [--exclude-flag paid-api] [--limit 6] [--use-ai] [--json]
  ttapi library excluded [query] [--json]

Recommendations are free by default. --use-ai allows paid reranking (canvas:director).

  ttapi library search [query] [--tab skills|ads|aso|playbooks|directions] [--cat CAT] [--tag TAG] [--tier T1|T2] [--worth] [--ab] [--kind KIND] [--badge BADGE] [--limit N] [--page N] [--json]
  ttapi library show <ref_id> [--json]
  ttapi library install <skill:slug> [--host claude|codex|cursor|auto] [--zero-prompt] [--out FILE] [--dry-run] [--json]
  ttapi library fetch <ref_id> --out DIR [--include-video] [--json]

Use install --dry-run to inspect the exact npx command first. --zero-prompt prints
the prompt or saves it to --out FILE without executing an installer. Fetch saves
metadata, Markdown and same-origin images; videos are opt-in. Existing files are not overwritten.
`

const toolsHelpText = `Free media tools (shared daily quota; no wallet charge):
  ttapi tools quota [--json]
  ttapi tools remove-bg --image FILE --out PNG [--json]
  ttapi tools inpaint --image FILE --mask FILE --out PNG [--json]
  ttapi tools face-restore --image FILE [--weight 0.75] --out PNG [--json]
  ttapi tools transcribe --file FILE [--engine whisper|sensevoice] [--lang auto|zh|en|ja] [--words=true] [--srt FILE] [--out FILE] [--json]

Use quota to check current file limits, remaining requests and reset time.
Transcription writes plain text to --out and subtitles to --srt.
`

// helpOutput signals App.Execute to print usage text to stdout and exit 0,
// even when --json is passed alongside -h / --help.
type helpOutput struct {
	text string
}

// compactJSONOutput signals App.writeSuccess to emit single-line JSON without indentation.
type compactJSONOutput struct {
	data any
}

func isHelpArg(arg string) bool {
	switch strings.TrimSpace(arg) {
	case "-h", "--help", "help":
		return true
	default:
		return false
	}
}

func hasLeadingHelpArg(args []string) bool {
	return len(args) > 0 && isHelpArg(args[0])
}

func hasAnyHelpArg(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}

func formatFlagHelp(fs *flag.FlagSet, usageLine string, notes ...string) helpOutput {
	var buf bytes.Buffer
	_, _ = fmt.Fprintf(&buf, "Usage:\n  %s\n", usageLine)
	hasFlags := false
	fs.VisitAll(func(*flag.Flag) { hasFlags = true })
	if hasFlags {
		buf.WriteString("\nFlags:\n")
		fs.SetOutput(&buf)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
	}
	for _, note := range notes {
		if trimmed := strings.TrimSpace(note); trimmed != "" {
			buf.WriteString("\n")
			buf.WriteString(trimmed)
			buf.WriteString("\n")
		}
	}
	return helpOutput{text: buf.String()}
}

func parseFlagSet(fs *flag.FlagSet, args []string, usageLine string, notes ...string) (helpOutput, bool, error) {
	fs.SetOutput(io.Discard)
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return formatFlagHelp(fs, usageLine, notes...), true, nil
	}
	return helpOutput{}, false, err
}

// optionalBoolFlag distinguishes omitted flags from explicit --flag=true / --flag=false.
type optionalBoolFlag struct {
	set   bool
	value bool
}

func (b *optionalBoolFlag) String() string {
	if !b.set {
		return ""
	}
	return strconv.FormatBool(b.value)
}

func (b *optionalBoolFlag) Set(s string) error {
	v, err := strconv.ParseBool(strings.TrimSpace(s))
	if err != nil {
		return err
	}
	b.value = v
	b.set = true
	return nil
}

func (b *optionalBoolFlag) IsBoolFlag() bool { return true }

const (
	authHelpText = `Usage:
  ttapi auth <subcommand> [flags]

Subcommands:
  status    Show login status, scopes, expiry, and whether the token can auto-refresh

Examples:
  ttapi auth status --json
`
	canvasHelpText = `Usage:
  ttapi canvas <subcommand> [args...]

Subcommands:
  list                                 List creative canvases
  get <canvas_id>                      Get canvas details and revision
  director [subcommand]                Get director capabilities or run 'ttapi director <breakdown|storyboard|optimize|assist>'
  create --title TEXT [--file JSON]    Create a canvas
  update <canvas_id> --file JSON       Replace canvas document
  duplicate <canvas_id> [--title TEXT] Duplicate a canvas
  storyboard <canvas_id> --file JSON   Apply storyboard layout (tip: use 'ttapi director storyboard --board-id <id> --apply' to generate automatically)
  patch <canvas_id> --file JSON        Apply director patch
  bind <canvas_id> [flags]             Bind a generated job attempt to a canvas node
  delete <canvas_id> --revision N      Delete a canvas
  audio-upload --file FILE [flags]     Upload a local WAV/MP3 audio asset for clip voiceover or BGM
  audio-list [--board-id ID]           List uploaded/generated canvas audio assets
  audio-delete <asset_id>              Delete a canvas audio asset
  export <canvas_id> [flags]           Create (and optionally wait/download) a rendered MP4 export
  export-ttcut <canvas_id> --out DIR   Write an editable TT Cut project (optional --download-media)
  exports <canvas_id>                  List exports for a canvas
  export-get <canvas_id> <export_id>   Get export job status
  export-download <canvas_id> <export_id> --out FILE

Examples:
  ttapi canvas list --json
  ttapi canvas create --title "Product Promo" --json
  ttapi canvas audio-upload --file ./voice_shot1.wav --board-id <canvas_id> --kind tts --json
  ttapi canvas export <canvas_id> --bgm-asset-id <asset_id> --wait --out ./final.mp4 --json
`
	imageHelpText = `Usage:
  ttapi image <subcommand> [args...]

Subcommands:
  quote [flags]                                 Get a zero-charge price quote before submitting
  generate [flags]                              Create an image generation job
  jobs [--limit N]                              List recent image jobs
  get <job_id>                                  Get image job status
  items <job_id>                                List generated image items in a job
  result-files <job_id>                         List downloadable result archives
  download <job_id> [--item ID] --out FILE      Download generated image or archive
  cancel <job_id>                               Cancel an in-flight image job

Image quote and generate options:
  --lane realtime|economy                       Default realtime. Economy uses OpenAI Batch (text only, 24h window)
  --aspect-ratio RATIO                          Includes 9:16, 16:9 and 21:9 for GPT Image
  --format png|jpeg|jpg|webp|gif|svg           GIF/SVG require GPT Image 2.6, 1K and no references
  --quality auto|low|medium|high|xhigh|max      xhigh and max require GPT Image 2.6
  --complexity low|medium|high                  GPT Image 2.5 and 2.6 only
  --background auto|opaque|transparent          Transparent requires PNG or WebP
  --frame-count N --frame-duration-ms MS        GIF only, 2-16 frames and 20-2000 ms per frame

Examples:
  ttapi image quote --model gpt-image-2.6-flare --prompt "minimalist studio lamp" --size 1K --json
  ttapi image generate --model gpt-image-2.6-flare --prompt "minimalist studio lamp" --size 1K --out ./lamp.png --json
`
	videoHelpText = `Usage:
  ttapi video <subcommand> [args...]

Subcommands:
  quote [flags]                         Get a zero-charge video price quote (returns pricing_revision)
  generate [flags]                      Create a video generation job (aliases: create)
  create [flags]                        Alias for generate
  jobs                                  List video jobs
  get <job_id>                          Get video job status
  poster <job_id> --out FILE            Download poster frame image
  download <job_id> --out FILE          Download completed video MP4

Flags highlight (run 'ttapi video quote --help' or 'ttapi video generate --help' for full list):
  --model ID --prompt TEXT --seconds N [--size WxH|RATIO] [--audio=false]
  Frames:      --first-frame IMAGE [--last-frame IMAGE]
  References:  [--ref-image IMAGE] [--ref-audio AUDIO] [--ref-video VIDEO]
  Frame/reference mixing, typed media, duration and prompt limits follow the server catalogue.
  Capabilities are cached for 5 minutes per server and profile. Legacy limits apply offline.
  4K note:     4K resolution currently has a higher failure rate; failed jobs are automatically refunded in full (zero charge).

Examples:
  ttapi video quote --model minimax/h3 --prompt "ocean waves at sunrise" --seconds 5 --json
  ttapi video generate --model wan/wan3.0-video --prompt "orbit camera" --seconds 5 --size 1280x720 --audio=false --wait --out ./clip.mp4 --json
  ttapi video generate --model seedance-2.5 --prompt "orbit camera" --seconds 5 --size 1280x720 --wait --out ./clip.mp4 --json
`
	bgmHelpText = `Usage:
  ttapi bgm <subcommand> [args...]

Subcommands:
  catalog                               List BGM models, preset tags, TTS models, and system voices
  quote [flags]                         Get a zero-charge BGM quote without creating a job
  generate [flags]                      Generate BGM or a vocal song (--out saves the first take)
  get <asset_id>                        Get BGM asset status and energy analysis
  download <asset_id> --out FILE        Download completed BGM audio file

Instrumental BGM matched to a curated scene style uses the spare pool (1 take).
Vocals, lyrics, unmatched custom BGM, or --mode custom_dual return A/B takes.
Use --wait to get sibling_asset_id for the second download.

Examples:
  ttapi bgm catalog --json
  ttapi bgm quote --preset-tag tech-launch --json
  ttapi bgm quote --instrumental=false --lyrics "Your lyrics" --vocal-gender f --json
  ttapi bgm generate --instrumental=false --lyrics "Your lyrics" --vocal-gender m --wait --json
  ttapi bgm download <sibling_asset_id> --out ./take-b.mp3
  ttapi bgm generate --preset-tag tech-launch --wait --out ./bgm.mp3 --json
`
	ttsHelpText = `Usage:
  ttapi tts <subcommand> [args...]

Subcommands:
  voices                                List built-in system voices and your custom cloned voices
  quote [flags]                         Get a zero-charge TTS quote (--model, --voice, --text required)
  generate [flags]                      Synthesize speech audio to --out FILE (optional --board-id saves canvas asset)

Examples:
  ttapi tts voices --json
  ttapi tts quote --model qwen-audio-3.1-tts-plus --voice Cherry --text "欢迎来到未来之城" --json
  ttapi tts generate --model qwen-audio-3.1-tts-plus --voice Cherry --text "欢迎来到未来之城" --out ./narration.wav --board-id <canvas_id> --json
`
	voiceHelpText = `Usage:
  ttapi voice <subcommand> [args...]

Subcommands:
  list                                  List your enrolled custom voices
  get <voice_id>                        Get details of a custom voice
  quote --model ID [--scope SCOPE]      Get a zero-charge per-voice enrollment price quote and dual-pool quota
  clone [flags]                         Enroll a new custom voice from a local audio sample (alias: enroll)
  update <voice_id> [flags]             Rename or update a custom voice description
  delete <voice_id>                     Delete / disable a custom voice

Examples:
  ttapi voice quote --model qwen-audio-3.1-tts-plus --scope auto --json
  ttapi voice clone --model qwen-audio-3.1-tts-plus --file ./sample.wav --name "Narrator" --language zh --scope team --json
  ttapi voice list --json
`
)

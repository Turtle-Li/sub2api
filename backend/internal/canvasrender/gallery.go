package canvasrender

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/gen2brain/webp"
)

//go:embed assets/ttapi_gallery_wm_main.png
var galleryMain []byte

//go:embed assets/ttapi_gallery_wm_ghost.png
var galleryGhost []byte

const GalleryMaxBytes = 256 << 20
const GalleryDigestHeader = "X-Gallery-SHA256"

func GalleryPayload(kind, digest string) []byte {
	return []byte("gallery/v1\n" + kind + "\n" + digest)
}

type GalleryResult struct {
	Media, Poster string
	Width, Height int
	DurationMS    int64
}

func galleryGraph(short int, video bool) string {
	margin := max(1, (short*38+500)/1000)
	graph := fmt.Sprintf("[0:v:0]scale=trunc(iw/2)*2:trunc(ih/2)*2,setsar=1,setpts=PTS-STARTPTS[base];[1:v]scale=%d:-1[brand];[base][brand]overlay=W-w-%d:H-h-%d", max(2, short*36/100), margin, margin)
	if !video {
		return graph + "[out]"
	}
	// All coordinates are relative to the usable space after subtracting the overlay.
	phase := "mod(floor(t/5),4)"
	x := fmt.Sprintf("if(lt(%s,2),0.065,0.935)*(W-w)", phase)
	y := fmt.Sprintf("if(eq(%s,1),0.63,if(eq(%s,3),0.34,0.085))*(H-h)", phase, phase)
	return graph + fmt.Sprintf("[marked];[2:v]scale=%d:-1[ghost];[marked][ghost]overlay=x='%s':y='%s':eval=frame,fps=30[out]", max(2, short*31/100), x, y)
}

// RenderGalleryMedia writes only derivatives to a private per-request directory.
func RenderGalleryMedia(ctx context.Context, dir, src, kind string, opts ExecuteOptions) (GalleryResult, error) {
	var result GalleryResult
	video := kind == "video"
	if !video && kind != "image" {
		return result, errors.New("unsupported gallery media")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 180 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	if opts.FFmpegBin == "" {
		opts.FFmpegBin = "ffmpeg"
	}
	if opts.FFprobeBin == "" {
		opts.FFprobeBin = "ffprobe"
	}
	threads := strconv.Itoa(max(1, opts.Threads))
	// Restrict demuxers as well as protocols so inputs cannot be playlists.
	formats := "mov,matroska,webm"
	if !video {
		formats = "png_pipe,jpeg_pipe,webp_pipe,avif,mov"
	}
	input := []string{"-protocol_whitelist", "file", "-format_whitelist", formats, "-i", src}
	probe, err := exec.CommandContext(ctx, opts.FFprobeBin, append([]string{"-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height:format=duration", "-of", "json"}, input...)...).Output()
	if err != nil {
		return result, fmt.Errorf("gallery probe: %w", err)
	}
	var info struct {
		Streams []struct{ Width, Height int }
		Format  struct{ Duration string }
	}
	if json.Unmarshal(probe, &info) != nil || len(info.Streams) == 0 {
		return result, errors.New("invalid gallery input")
	}
	result.Width, result.Height = info.Streams[0].Width, info.Streams[0].Height
	if min(result.Width, result.Height) < 2 || int64(result.Width)*int64(result.Height) > 64000000 {
		return result, errors.New("unsupported gallery dimensions")
	}
	args := append([]string{"-v", "error", "-nostdin", "-y", "-threads", threads, "-filter_complex_threads", threads}, input...)
	assets := [][]byte{galleryMain}
	if video {
		assets = append(assets, galleryGhost)
	}
	for i, b := range assets {
		p := filepath.Join(dir, fmt.Sprintf("watermark-%d.png", i))
		if err := os.WriteFile(p, b, 0600); err != nil {
			return result, err
		}
		args = append(args, "-i", p)
	}
	args = append(args, "-filter_complex", galleryGraph(min(result.Width, result.Height), video), "-map", "[out]", "-map_metadata", "-1", "-threads", threads)
	if video {
		sec, _ := strconv.ParseFloat(info.Format.Duration, 64)
		result.DurationMS = int64(sec*1000 + 0.5)
		result.Media = filepath.Join(dir, "public.mp4")
		result.Poster = filepath.Join(dir, "poster.webp")
		args = append(args, "-map", "0:a:0?", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "veryfast", "-crf", "27", "-c:a", "aac", "-b:a", "96k", "-movflags", "+faststart")
	} else {
		result.Media = filepath.Join(dir, "public.webp")
		err := galleryWebP(ctx, opts.FFmpegBin, args, result.Media, 84)
		return result, err
	}
	if err := exec.CommandContext(ctx, opts.FFmpegBin, append(args, result.Media)...).Run(); err != nil {
		return GalleryResult{}, fmt.Errorf("gallery render: %w", err)
	}
	// Bound posters to 720x960 (e.g. 720x404 landscape, 540x960 portrait) so vertical
	// videos stay crisp yet lightweight (~15–45 KB) for instant gallery first-paint.
	err = galleryWebP(ctx, opts.FFmpegBin, []string{"-nostdin", "-v", "error", "-y", "-i", result.Media, "-vf", "scale=w='min(720,iw)':h='min(960,ih)':force_original_aspect_ratio=decrease:force_divisible_by=2"}, result.Poster, 75)
	return result, err
}

// Some FFmpeg builds lack libwebp. Use the same encoder as Attachment Gateway.
func galleryWebP(ctx context.Context, bin string, args []string, dst string, quality int) error {
	frame := dst + ".png"
	if err := exec.CommandContext(ctx, bin, append(args, "-frames:v", "1", frame)...).Run(); err != nil {
		return fmt.Errorf("gallery frame: %w", err)
	}
	defer func() { _ = os.Remove(frame) }()
	in, err := os.Open(frame)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	img, err := png.Decode(in)
	if err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	err = webp.Encode(out, img, webp.Options{Quality: quality, Method: 4})
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

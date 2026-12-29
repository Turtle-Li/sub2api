package canvasrender

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGalleryGraph(t *testing.T) {
	g := galleryGraph(1000, true)
	for _, s := range []string{"scale=360:-1", "overlay=W-w-38:H-h-38", "mod(floor(t/5),4)", "0.63", "0.34", "eval=frame,fps=30"} {
		require.Contains(t, g, s)
	}
	require.NotContains(t, galleryGraph(1000, false), "ghost")
	for _, asset := range [][]byte{galleryMain, galleryGhost} {
		_, err := png.Decode(bytes.NewReader(asset))
		require.NoError(t, err)
	}
}

func TestGalleryRender(t *testing.T) {
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip(name)
		}
	}
	for _, kind := range []string{"image", "video"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "source")
			if kind == "video" {
				b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=black:s=320x240:d=21", "-f", "lavfi", "-i", "sine=duration=21", "-c:v", "libx264", "-f", "mp4", src).CombinedOutput()
				require.NoError(t, err, string(b))
			} else {
				f, err := os.Create(src)
				require.NoError(t, err)
				img := image.NewRGBA(image.Rect(0, 0, 320, 240))
				for y := 0; y < 240; y++ {
					for x := 0; x < 320; x++ {
						img.Set(x, y, color.Black)
					}
				}
				require.NoError(t, png.Encode(f, img))
				require.NoError(t, f.Close())
			}
			result, err := RenderGalleryMedia(t.Context(), dir, src, kind, ExecuteOptions{})
			require.NoError(t, err)
			out := result.Media
			if kind == "video" {
				require.Positive(t, result.DurationMS)
				out = result.Poster
				file, err := os.ReadFile(result.Media)
				require.NoError(t, err)
				moov, mdat := bytes.Index(file, []byte("moov")), bytes.Index(file, []byte("mdat"))
				require.True(t, moov > 0 && moov < mdat, "faststart metadata must precede video data")
				// On black frames all bright pixels above the fixed brand belong to the ghost.
				for _, zone := range []struct {
					at   string
					x, y int
				}{{"0.5", 16, 19}, {"5.5", 16, 142}, {"10.5", 230, 19}, {"15.5", 230, 77}, {"20.5", 16, 19}} {
					frame, err := exec.Command("ffmpeg", "-v", "error", "-ss", zone.at, "-i", result.Media, "-frames:v", "1", "-pix_fmt", "gray", "-f", "rawvideo", "-").Output()
					require.NoError(t, err)
					require.Len(t, frame, 320*240)
					bright := 0
					for y := 0; y < 180; y++ {
						for x := 0; x < 320; x++ {
							if frame[y*320+x] > 16 {
								bright++
								require.True(t, x >= zone.x-4 && x <= zone.x+78 && y >= zone.y-4 && y <= zone.y+19, "unexpected ghost at %s (%d,%d)", zone.at, x, y)
							}
						}
					}
					require.Positive(t, bright, "missing ghost at %s", zone.at)
				}
				b, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name,r_frame_rate", result.Media).Output()
				require.NoError(t, err)
				for _, v := range []string{"h264", "aac", "30/1"} {
					require.Contains(t, string(b), v)
				}
			}
			pixels, err := exec.Command("ffmpeg", "-v", "error", "-i", out, "-pix_fmt", "gray", "-f", "rawvideo", "-").Output()
			require.NoError(t, err)
			require.Len(t, pixels, 320*240)
			lit := func(start, end int) int {
				n := 0
				for _, v := range pixels[start*320 : end*320] {
					if v > 10 {
						n++
					}
				}
				return n
			}
			require.Positive(t, lit(190, 240))
			if kind == "video" {
				require.Positive(t, lit(0, 65))
			} else {
				require.Zero(t, lit(0, 65))
			}
		})
	}
}

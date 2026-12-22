package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The transport validates the resolved address on every connection. Never use
// environment proxies or follow a redirect to a different media origin.
var dhMediaClient = &http.Client{Transport: &http.Transport{DialContext: dialMusePublicReference, TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 15 * time.Second, MaxResponseHeaderBytes: 64 << 10}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var dhMediaFetch = func(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || validateMuseReferenceURL(req.URL) != nil {
		return nil, errors.New("digital human media must use public HTTPS")
	}
	return dhMediaClient.Do(req) //nolint:gosec // G704: req.URL passed HTTPS + validateMuseReferenceURL above; transport uses dialMusePublicReference and disables redirects.
}

func (s *OpenAIGatewayService) fetchDHMedia(ctx context.Context, key, rawURL, dest string, limit int64) error {
	if key == "" {
		return downloadURLToFile(ctx, rawURL, dest, limit)
	}
	if s.mediaCloud == nil {
		return ErrMediaCloudUnavailable
	}
	rc, size, _, err := s.mediaCloud.OpenDigitalHumanStagingObject(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	if size <= 0 || size > limit {
		return errors.New("invalid staged media size")
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(rc, size+1))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if n != size {
		return io.ErrUnexpectedEOF
	}
	return closeErr
}

func validateDHDuration(duration float64, declared int) error {
	if !finitePositiveVideoCost(duration) || duration > DigitalHumanMaxSeconds+0.25 || declared < DigitalHumanMinSeconds || declared > DigitalHumanMaxSeconds || min(DigitalHumanMaxSeconds, int(math.Ceil(duration))) > declared {
		return errors.New("驱动音频实测时长无效或超过提交时长")
	}
	return nil
}

var dhPrepareMaster = (*OpenAIGatewayService).prepareDHMaster

// Measure decoded samples, not an untrusted remote container duration. Cap
// decoding just beyond the tolerance so a very long input cannot fill disk.
func (s *OpenAIGatewayService) prepareDHMaster(ctx context.Context, req DigitalHumanRequest, dir string, seconds int) (string, float64, error) {
	raw, wav := filepath.Join(dir, "master_audio.bin"), filepath.Join(dir, "master_audio.wav")
	if err := s.fetchDHMedia(ctx, req.audioStageKey, req.AudioURL, raw, dhStitchMaxAudioBytes); err != nil {
		return "", 0, err
	}
	if _, err := runFFmpegCmd(ctx, "ffmpeg", time.Minute, "-y", "-i", raw, "-map", "0:a:0", "-t", "181", "-vn", "-ar", "48000", "-ac", "1", "-c:a", "pcm_s16le", wav); err != nil {
		return "", 0, err
	}
	p, err := probeMediaFile(ctx, "ffprobe", wav)
	if err != nil {
		return "", 0, err
	}
	if err = validateDHDuration(p.AudioDuration, seconds); err != nil {
		return "", 0, err
	}
	return wav, p.AudioDuration, nil
}

func verifyDHFilm(ctx context.Context, file, size string, duration float64) error {
	p, err := probeMediaFile(ctx, "ffprobe", file)
	if err != nil {
		return err
	}
	if duration <= 0 || p.Width <= 0 || p.Height <= 0 || p.VideoDuration <= 0 || p.AudioDuration <= 0 || math.Abs(p.AudioDuration-duration) > 0.35 || math.Abs(p.VideoDuration-duration) > 0.35 || math.Abs(p.Duration-duration) > 0.35 {
		return errors.New("invalid stitched video or audio duration")
	}
	if size != "" && size != DigitalHumanSizeOriginal && fmt.Sprintf("%dx%d", p.Width, p.Height) != size {
		return errors.New("unexpected stitched video size")
	}
	return nil
}

// Two workspaces bound disk usage even while a GPU job is in flight. Only one
// local decoder/encoder may run across all jobs in this process.
var dhScratchSlots = make(chan struct{}, 2)
var dhFFmpegSlot = make(chan struct{}, 1)

const dhScratchLimit int64 = 4 << 30

func checkDHScratch(dir string) error {
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var used int64
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		info, err := f.Info()
		if err != nil {
			return err
		}
		used += info.Size()
	}
	if used > dhScratchLimit {
		return errors.New("digital human scratch limit exceeded")
	}
	return nil
}

const dhInputFormats = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,wav,mp3,aac,ogg,flac,mpeg,mpegts,aiff,amr"

func dhFFmpegArgs(args []string) ([]string, string) {
	out := []string{"-nostdin", "-filter_threads", "1", "-filter_complex_threads", "1"}
	dir := ""
	for i, arg := range args {
		if arg == "-i" && i+1 < len(args) {
			out = append(out, "-protocol_whitelist", "file,pipe", "-threads", "1")
			if i >= 2 && args[i-2] == "-f" && args[i-1] == "concat" {
				dir = filepath.Dir(args[i+1])
			} else if filepath.IsAbs(args[i+1]) {
				out = append(out, "-format_whitelist", dhInputFormats, "-max_pixels", "8294400")
			}
		}
		if arg == "libx264" {
			out = append(out, arg, "-threads", "2")
			continue
		}
		if i == len(args)-1 && filepath.IsAbs(arg) && strings.HasSuffix(arg, ".mp4") {
			out = append(out, "-fs", "300000001")
		}
		out = append(out, arg)
	}
	return out, dir
}

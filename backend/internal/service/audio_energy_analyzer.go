package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/canvasrender"
	"github.com/Wei-Shaw/sub2api/internal/config"
)

type AudioEnergyAnalyzer struct{ remoteURL, secret string }

func newAudioEnergyAnalyzer(cfg *config.Config) AudioEnergyAnalyzer {
	if cfg == nil {
		return AudioEnergyAnalyzer{}
	}
	c := cfg.Gateway.CanvasExport
	if strings.EqualFold(strings.TrimSpace(c.Mode), "local") {
		return AudioEnergyAnalyzer{}
	}
	return AudioEnergyAnalyzer{strings.TrimRight(strings.TrimSpace(c.RemoteURL), "/"), strings.TrimSpace(c.RemoteSecret)}
}

func (a AudioEnergyAnalyzer) Analyze(ctx context.Context, data []byte, ext string) (canvasrender.AudioEnergyAnalysis, error) {
	if a.remoteURL != "" && a.secret != "" {
		if out, ok := a.analyzeRemote(ctx, data); ok {
			return out, nil
		}
	}
	return canvasrender.AnalyzeAudioBytes(ctx, data, ext)
}

var audioAnalysisClient = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (a AudioEnergyAnalyzer) analyzeRemote(ctx context.Context, data []byte) (out canvasrender.AudioEnergyAnalysis, ok bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.remoteURL+"/analyze-audio", bytes.NewReader(data))
	if err != nil {
		return out, false
	}
	ts, sig := canvasrender.SignPayload(a.secret, time.Now(), data)
	req.Header.Set(canvasrender.HeaderTimestamp, ts)
	req.Header.Set(canvasrender.HeaderSignature, sig)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := audioAnalysisClient.Do(req)
	if err != nil {
		return out, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 8<<10)).Decode(&out) != nil {
		return out, false
	}
	if len(out.EnergyCurve) != 96 || out.IntroMS < 0 || out.BuildMS < out.IntroMS || out.ClimaxMS < out.BuildMS || out.DurationMS < out.ClimaxMS {
		return out, false
	}
	for _, v := range out.EnergyCurve {
		if math.IsNaN(v) || v < 0 || v > 1 {
			return out, false
		}
	}
	return out, true
}

func (s *AudioStudioService) analyzeBGM(ctx context.Context, meta *CanvasAudioMetadata, data []byte, ext string, duration int) int {
	a, err := s.analyzer.Analyze(ctx, data, ext)
	if err != nil {
		return duration
	}
	meta.EnergyCurve = a.EnergyCurve
	meta.IntroMS = a.IntroMS
	meta.BuildMS = a.BuildMS
	meta.ClimaxMS = a.ClimaxMS
	if a.DurationMS > 0 && (duration == 0 || a.DurationMS < 600000) {
		return a.DurationMS
	}
	return duration
}

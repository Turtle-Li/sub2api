package canvasrender

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os/exec"
	"time"
)

const MaxAudioAnalysisBytes = 32 << 20
const energyPoints = 96
const analysisHz = 8000
const analysisSeconds = 600

// AudioEnergyAnalysis reports coarse envelope features, not musical beat positions.
type AudioEnergyAnalysis struct {
	DurationMS  int       `json:"duration_ms"`
	EnergyCurve []float64 `json:"energy_curve"`
	IntroMS     int       `json:"intro_ms"`
	BuildMS     int       `json:"build_ms"`
	ClimaxMS    int       `json:"climax_ms"`
}

func AnalyzeAudioBytes(ctx context.Context, data []byte, _ string) (AudioEnergyAnalysis, error) {
	if len(data) == 0 || len(data) > MaxAudioAnalysisBytes {
		return AudioEnergyAnalysis{}, errors.New("invalid audio analysis size")
	}
	binaryPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return analyzeWAVOrNeutral(data), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// No nested network/file inputs. The output duration and number of threads are bounded.
	cmd := exec.CommandContext(ctx, binaryPath, "-nostdin", "-v", "error", "-protocol_whitelist", "pipe", "-threads", "1", "-i", "pipe:0", "-map", "0:a:0", "-ac", "1", "-ar", "8000", "-t", "600", "-f", "s16le", "pipe:1")
	cmd.Stdin = bytes.NewReader(data)
	pcm, err := cmd.Output()
	if err != nil || len(pcm) < 2 {
		if ctx.Err() != nil {
			return AudioEnergyAnalysis{}, ctx.Err()
		}
		if fallback := analyzeWAVOrNeutral(data); fallback.DurationMS > 0 {
			return fallback, nil
		}
		return AudioEnergyAnalysis{}, errors.New("could not decode audio for analysis")
	}
	return analyzePCM(pcm, analysisHz, 1), nil
}

func analyzeWAVOrNeutral(data []byte) AudioEnergyAnalysis {
	neutral := AudioEnergyAnalysis{EnergyCurve: make([]float64, energyPoints)}
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return analyzeMP3WithoutDecoder(data)
	}
	order := binary.LittleEndian
	var hz, channels int
	for i := 12; i+8 <= len(data); {
		n := int(order.Uint32(data[i+4 : i+8]))
		if n > len(data)-i-8 {
			break
		}
		chunk := data[i+8 : i+8+n]
		switch string(data[i : i+4]) {
		case "fmt ":
			if n < 16 || order.Uint16(chunk[:2]) != 1 || order.Uint16(chunk[14:16]) != 16 {
				return neutral
			}
			channels = int(order.Uint16(chunk[2:4]))
			hz = int(order.Uint32(chunk[4:8]))
			if channels < 1 || channels > 8 || hz < 1000 || hz > 192000 {
				return neutral
			}
		case "data":
			if hz > 0 && n >= channels*2 {
				return analyzePCM(chunk[:min(n, hz*channels*2*analysisSeconds)], hz, channels)
			}
		}
		i += 8 + n + (n % 2)
	}
	return neutral
}

func analyzePCM(pcm []byte, hz, channels int) AudioEnergyAnalysis {
	frames := len(pcm) / (channels * 2)
	a := AudioEnergyAnalysis{DurationMS: frames * 1000 / hz, EnergyCurve: make([]float64, energyPoints)}
	// Smooth 50 ms RMS windows, then area-average to the display envelope.
	chunk := max(1, hz/20)
	rms := make([]float64, (frames+chunk-1)/chunk)
	for j := range rms {
		start, end := j*chunk, min((j+1)*chunk, frames)
		var power float64
		for i := start * channels; i < end*channels; i++ {
			v := float64(int16(binary.LittleEndian.Uint16(pcm[2*i : 2*i+2])))
			power += v * v
		}
		rms[j] = math.Sqrt(power / float64((end-start)*channels))
	}
	return measureEnergy(a, rms, chunk*1000/hz)
}

func measureEnergy(a AudioEnergyAnalysis, rms []float64, windowMS int) AudioEnergyAnalysis {
	var peak float64
	climax := 0
	smooth := make([]float64, len(rms))
	for i := range rms {
		lo, hi := max(0, i-2), min(len(rms), i+3)
		for j := lo; j < hi; j++ {
			smooth[i] += rms[j]
		}
		smooth[i] /= float64(hi - lo)
		if smooth[i] > peak {
			peak = smooth[i]
			climax = i
		}
	}
	if peak == 0 {
		return a
	}
	for i := range a.EnergyCurve {
		lo, hi := i*len(smooth)/energyPoints, max(i*len(smooth)/energyPoints+1, (i+1)*len(smooth)/energyPoints)
		for j := lo; j < hi; j++ {
			a.EnergyCurve[i] += smooth[j] / peak
		}
		a.EnergyCurve[i] /= float64(hi - lo)
	}
	sustained := func(floor float64) int {
		for i := 0; i < climax; i++ {
			yes := true
			for j := i; j <= min(climax, i+3); j++ {
				if smooth[j] < peak*floor {
					yes = false
					break
				}
			}
			if yes {
				return i
			}
		}
		return climax
	}
	a.IntroMS = sustained(0.25) * windowMS
	a.BuildMS = max(a.IntroMS, sustained(0.55)*windowMS)
	a.ClimaxMS = climax * windowMS
	return a
}

func ComputeBGMClimaxStartOffsetMS(bgmDurationMS, bgmClimaxMS, videoTotalMS, videoClimaxOffsetMS int) int {
	return min(max(0, bgmClimaxMS-videoClimaxOffsetMS), max(0, bgmDurationMS-videoTotalMS))
}

// ComputeBGMClimaxStartOffsetLoopMS computes the cyclic in-point when BGM loops,
// so short tracks can still align their climax with the requested video shot.
func ComputeBGMClimaxStartOffsetLoopMS(bgmDurationMS, bgmClimaxMS, videoClimaxOffsetMS int) int {
	if bgmDurationMS <= 0 {
		return 0
	}
	offset := (bgmClimaxMS - videoClimaxOffsetMS) % bgmDurationMS
	if offset < 0 {
		offset += bgmDurationMS
	}
	return offset
}

// SnapBGMStartToBreathDipMS uses the centers of equal-width envelope bins.
// It approximates musical breaths; a flat or monotonic envelope does not move
// the cut. Keep the natural start when alignment already yields zero.
func SnapBGMStartToBreathDipMS(curve []float64, durationMS, targetStartMS, searchBeforeMS, searchAfterMS int) int {
	target := min(max(0, targetStartMS), max(0, durationMS))
	if target == 0 || len(curve) < 3 {
		return target
	}
	before, after := min(max(0, searchBeforeMS), target), min(max(0, searchAfterMS), durationMS-target)
	best, bestDistance, bestScore := target, math.Inf(1), math.Inf(1)
	for i := 1; i < len(curve)-1; i++ {
		center := int(math.Round((float64(i) + .5) * float64(durationMS) / float64(len(curve))))
		if center < target-before || center > target+after {
			continue
		}
		left, energy, right := curve[i-1], curve[i], curve[i+1]
		if !validBGMEnergy(left) || !validBGMEnergy(energy) || !validBGMEnergy(right) || energy > min(left, right) || max(left, right)-energy < .08 {
			continue
		}
		distance := math.Abs(float64(center - target))
		score := energy + .1*distance/float64(max(1, before, after))
		if score < bestScore || (score == bestScore && distance < bestDistance) {
			best, bestDistance, bestScore = center, distance, score
		}
	}
	return best
}

func validBGMEnergy(v float64) bool { return v >= 0 && v <= 1 }

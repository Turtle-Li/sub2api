package canvasrender

import (
	"encoding/binary"
	"math"
)

type mpegAudioFrame struct{ size, samples, hz, gainBit int }

// mpegLayerIIIFrame reads MPEG audio framing and the location of the first
// channel/granule's global_gain. No sample decoding is attempted here.
func mpegLayerIIIFrame(b []byte) (mpegAudioFrame, bool) {
	var f mpegAudioFrame
	if len(b) < 4 {
		return f, false
	}
	h := binary.BigEndian.Uint32(b)
	if h>>21 != 0x7ff || (h>>17)&3 != 1 {
		return f, false
	}
	version := (h >> 19) & 3
	rate := (h >> 10) & 3
	br := (h >> 12) & 15
	if version == 1 || rate == 3 || br == 0 || br == 15 {
		return f, false
	}
	f.hz = [3]int{44100, 48000, 32000}[rate]
	mono := (h>>6)&3 == 3
	if version == 3 {
		f.samples = 1152
		f.size = 144000 * [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}[br] / f.hz
		f.gainBit = 9 + 3 + 8 + 12 + 9
		if mono {
			f.gainBit = 9 + 5 + 4 + 12 + 9
		}
	} else {
		if version == 2 {
			f.hz /= 2
		} else {
			f.hz /= 4
		}
		f.samples = 576
		f.size = 72000 * [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}[br] / f.hz
		f.gainBit = 8 + 2 + 12 + 9
		if mono {
			f.gainBit--
		}
	}
	f.size += int((h >> 9) & 1)
	f.gainBit += 32
	if (h>>16)&1 == 0 {
		f.gainBit += 16
	}
	return f, len(b) >= f.size && (f.gainBit+7)/8 < f.size
}

func mp3FirstFrame(b []byte) int {
	if len(b) < 10 || string(b[:3]) != "ID3" {
		return 0
	}
	off := 0
	for _, v := range b[6:10] {
		if v >= 128 {
			return len(b)
		}
		off = (off << 7) | int(v)
	}
	if b[3] == 4 && b[5]&16 != 0 {
		off += 10
	}
	return min(len(b), off+10)
}

// LooksLikeMP3 rejects bare ID3 tags and ADTS AAC (also an 0xff sync prefix).
func LooksLikeMP3(data []byte) bool {
	b := data[mp3FirstFrame(data):]
	f, ok := mpegLayerIIIFrame(b)
	if !ok {
		return false
	}
	next, ok := mpegLayerIIIFrame(b[f.size:])
	return ok && next.hz == f.hz
}

// Encoder global_gain is only a relative loudness proxy. Use it as a coarse
// deterministic envelope when no FFmpeg decoder is installed, not as exact RMS.
func analyzeMP3WithoutDecoder(data []byte) AudioEnergyAnalysis {
	a := AudioEnergyAnalysis{EnergyCurve: make([]float64, energyPoints)}
	if !LooksLikeMP3(data) {
		return a
	}
	var milliseconds float64
	windows := make([]float64, 0, analysisSeconds*20)
	counts := make([]int, 0, analysisSeconds*20)
	for off := mp3FirstFrame(data); off < len(data) && milliseconds < analysisSeconds*1000; {
		b := data[off:]
		f, ok := mpegLayerIIIFrame(b)
		if !ok {
			break
		}
		gain := 0
		for n := 0; n < 8; n++ {
			bit := f.gainBit + n
			gain = gain*2 + int((b[bit/8]>>uint(7-bit%8))&1)
		}
		w := int(milliseconds / 50)
		for len(windows) <= w {
			windows = append(windows, 0)
			counts = append(counts, 0)
		}
		windows[w] += math.Exp2(float64(gain-210) / 4)
		counts[w]++
		off += f.size
		milliseconds += float64(f.samples*1000) / float64(f.hz)
	}
	for i := range windows {
		if counts[i] > 0 {
			windows[i] /= float64(counts[i])
		}
	}
	a.DurationMS = int(math.Round(milliseconds))
	return measureEnergy(a, windows, 50)
}

package service

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func buildTestPCM16WAV(sampleRate, channels, numSamples int) []byte {
	bitsPerSample := 16
	blockAlign := channels * (bitsPerSample / 8)
	byteRate := sampleRate * blockAlign
	dataSize := numSamples * blockAlign
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(byteRate))
	binary.LittleEndian.PutUint16(buf[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(buf[34:36], uint16(bitsPerSample))
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	return buf
}

func TestParseFFprobeStreamJSON_VideoAudioRotationAndVFR(t *testing.T) {
	raw := []byte(`{
		"format": {"duration": "29.600000"},
		"streams": [
			{
				"codec_type": "video",
				"codec_name": "mjpeg",
				"width": 500,
				"height": 500,
				"disposition": {"attached_pic": 1}
			},
			{
				"codec_type": "video",
				"codec_name": "h264",
				"width": 1920,
				"height": 1080,
				"avg_frame_rate": "30000/1001",
				"r_frame_rate": "30000/1001",
				"duration": "29.530000",
				"start_time": "0.033000",
				"side_data_list": [{"side_data_type": "Display Matrix", "rotation": -90}]
			},
			{
				"codec_type": "audio",
				"codec_name": "aac",
				"duration": "29.600000",
				"sample_rate": "48000",
				"channels": 2
			}
		]
	}`)

	probe, err := ParseFFprobeStreamJSON(raw)
	require.NoError(t, err)
	require.True(t, probe.Measured)
	require.Equal(t, MediaDurationSourceProbed, probe.DurationSource)
	require.Equal(t, int64(29600), probe.ActualDurationMS)
	require.Equal(t, int64(29530), probe.ActualVideoDurationMS)
	require.Equal(t, int64(29600), probe.ActualAudioDurationMS)
	require.Equal(t, 1920, probe.Width)
	require.Equal(t, 1080, probe.Height)
	require.Equal(t, 90, probe.Rotation)
	require.Equal(t, 30000, probe.FPSNum)
	require.Equal(t, 1001, probe.FPSDen)
	require.Nil(t, probe.IsVFR, "deterministic is_vfr must stay unknown without packet scan")
	require.NotNil(t, probe.VFRSuspected)
	require.False(t, *probe.VFRSuspected)
	require.NotNil(t, probe.HasAudio)
	require.True(t, *probe.HasAudio)
	require.Equal(t, 48000, probe.AudioSampleRate)
	require.Equal(t, 2, probe.AudioChannels)
	require.NotNil(t, probe.StreamStartTimeMS)
	require.Equal(t, int64(33), *probe.StreamStartTimeMS)
}

func TestParseFFprobeStreamJSON_VideoOnlyAndVFRSuspectedAndZeroDenom(t *testing.T) {
	raw := []byte(`{
		"format": {"duration": "5.000"},
		"streams": [
			{
				"codec_type": "video",
				"codec_name": "h264",
				"width": 1280,
				"height": 720,
				"avg_frame_rate": "24000/1000",
				"r_frame_rate": "30/1",
				"duration": "N/A",
				"tags": {"rotate": "270"}
			}
		]
	}`)

	probe, err := ParseFFprobeStreamJSON(raw)
	require.NoError(t, err)
	require.True(t, probe.Measured)
	require.Equal(t, int64(5000), probe.ActualDurationMS)
	require.Equal(t, int64(0), probe.ActualVideoDurationMS, "must not copy container duration into stream duration")
	require.Equal(t, int64(0), probe.ActualAudioDurationMS)
	require.Equal(t, 24, probe.FPSNum)
	require.Equal(t, 1, probe.FPSDen)
	require.Equal(t, 270, probe.Rotation)
	require.NotNil(t, probe.HasAudio)
	require.False(t, *probe.HasAudio)
	require.NotNil(t, probe.VFRSuspected)
	require.True(t, *probe.VFRSuspected)
	require.Nil(t, probe.IsVFR)

	encoded, err := json.Marshal(probe)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"measured":true`)
	require.Contains(t, string(encoded), `"has_audio":false`)
	require.Contains(t, string(encoded), `"vfr_suspected":true`)

	// Explicit zero-denominator FPS strings must never divide by zero or populate invalid FPS.
	rawZero := []byte(`{
		"format": {"duration": "4.000"},
		"streams": [
			{
				"codec_type": "video",
				"codec_name": "h264",
				"width": 640,
				"height": 360,
				"avg_frame_rate": "30/0",
				"r_frame_rate": "0/0"
			}
		]
	}`)
	pZero, err := ParseFFprobeStreamJSON(rawZero)
	require.NoError(t, err)
	require.Equal(t, 0, pZero.FPSNum)
	require.Equal(t, 0, pZero.FPSDen)
	require.Nil(t, pZero.VFRSuspected)

	// Zero-denom avg_frame_rate falls back cleanly to valid r_frame_rate.
	rawFallback := []byte(`{
		"format": {"duration": "4.000"},
		"streams": [
			{
				"codec_type": "video",
				"codec_name": "h264",
				"width": 640,
				"height": 360,
				"avg_frame_rate": "0/0",
				"r_frame_rate": "24000/1001"
			}
		]
	}`)
	pFB, err := ParseFFprobeStreamJSON(rawFallback)
	require.NoError(t, err)
	require.Equal(t, 24000, pFB.FPSNum)
	require.Equal(t, 1001, pFB.FPSDen)
	require.Nil(t, pFB.VFRSuspected)
}

func TestParseWAVAudioProbe_RejectsTruncatedCompressedAndMismatchedHeaders(t *testing.T) {
	valid := buildTestPCM16WAV(48000, 2, 48000)
	require.NotNil(t, ParseWAVAudioProbe(valid))

	// 1. Truncated WAV (declared dataSize exceeds actual file bytes) MUST return nil.
	truncated := append([]byte(nil), valid[:len(valid)-100]...)
	require.Nil(t, ParseWAVAudioProbe(truncated))

	// 2. Non-PCM/IEEE Float format (e.g. ADPCM format=2) MUST return nil.
	adpcm := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint16(adpcm[20:22], 2)
	require.Nil(t, ParseWAVAudioProbe(adpcm))

	// 3. Mismatched byteRate MUST return nil.
	badRate := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(badRate[28:32], 12345)
	require.Nil(t, ParseWAVAudioProbe(badRate))

	// 4. Short fmt chunk (< 16 bytes) MUST return nil.
	shortFmt := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(shortFmt[16:20], 12)
	require.Nil(t, ParseWAVAudioProbe(shortFmt))

	// 4b. Non-frame-aligned dataSize (stereo 16-bit blockAlign=4, dataSize=192001) MUST return nil.
	nonAligned := make([]byte, 44+192001)
	copy(nonAligned, valid[:44])
	binary.LittleEndian.PutUint32(nonAligned[4:8], uint32(36+192001))
	binary.LittleEndian.PutUint32(nonAligned[40:44], 192001)
	require.Nil(t, ParseWAVAudioProbe(nonAligned))

	// 4c. Corrupt RIFF declared size extending past actual file length MUST return nil.
	badRiffLarge := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(badRiffLarge[4:8], uint32(len(valid)+100))
	require.Nil(t, ParseWAVAudioProbe(badRiffLarge))

	// 4d. RIFF declared size cutting off data chunk MUST return nil.
	badRiffSmall := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint32(badRiffSmall[4:8], uint32(40))
	require.Nil(t, ParseWAVAudioProbe(badRiffSmall))

	// 5. Valid IEEE Float 32-bit WAV MUST parse cleanly.
	floatWav := make([]byte, 44+48000*4)
	copy(floatWav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(floatWav[4:8], uint32(36+48000*4))
	copy(floatWav[8:12], "WAVE")
	copy(floatWav[12:16], "fmt ")
	binary.LittleEndian.PutUint32(floatWav[16:20], 16)
	binary.LittleEndian.PutUint16(floatWav[20:22], 3) // IEEE Float
	binary.LittleEndian.PutUint16(floatWav[22:24], 1)
	binary.LittleEndian.PutUint32(floatWav[24:28], 48000)
	binary.LittleEndian.PutUint32(floatWav[28:32], 48000*4)
	binary.LittleEndian.PutUint16(floatWav[32:34], 4)
	binary.LittleEndian.PutUint16(floatWav[34:36], 32)
	copy(floatWav[36:40], "data")
	binary.LittleEndian.PutUint32(floatWav[40:44], 48000*4)
	fp := ParseWAVAudioProbe(floatWav)
	require.NotNil(t, fp)
	require.True(t, fp.Measured)
	require.Equal(t, int64(1000), fp.ActualAudioDurationMS)
}

func TestProbeAudioMedia_WAVAndFallbackWithoutFFprobe(t *testing.T) {
	wav := buildTestPCM16WAV(48000, 2, 48000) // exactly 1000ms
	sha, probe, dur := ProbeAudioMedia(context.Background(), wav, "audio/wav")
	require.Len(t, sha, 64)
	require.Equal(t, ComputeBytesSHA256(wav), sha)
	require.Equal(t, 1000, dur)
	require.NotNil(t, probe)
	require.True(t, probe.Measured)
	require.Equal(t, MediaDurationSourceProbed, probe.DurationSource)
	require.Equal(t, int64(1000), probe.ActualAudioDurationMS)
	require.Equal(t, 48000, probe.AudioSampleRate)
	require.Equal(t, 2, probe.AudioChannels)
	require.Equal(t, "pcm", probe.AudioCodec)

	// Force missing ffprobe via empty PATH and non-WAV bytes -> must be honest estimated, measured=false.
	t.Setenv("PATH", "")
	mp3Fake := append([]byte("ID3"), make([]byte, 32000)...)
	sha2, probe2, dur2 := ProbeAudioMedia(context.Background(), mp3Fake, "audio/mpeg")
	require.Len(t, sha2, 64)
	require.Greater(t, dur2, 0)
	require.NotNil(t, probe2)
	require.False(t, probe2.Measured)
	require.Equal(t, MediaDurationSourceEstimated, probe2.DurationSource)
	require.Equal(t, int64(0), probe2.ActualDurationMS, "estimated duration must never populate actual_duration_ms")
	require.Equal(t, int64(0), probe2.ActualAudioDurationMS)

	encoded, err := json.Marshal(probe2)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"measured":false`)

	timing := BuildTTSTimingUnavailable("你好世界", probe2)
	require.Equal(t, TTSTimingSourceUnavailable, timing.TimingSource)
	require.Equal(t, 0, timing.ActualDurationMS, "unmeasured probe must not fabricate actual_duration_ms on tts_timing")
	timingWAV := BuildTTSTimingUnavailable("你好世界", probe)
	require.Equal(t, TTSTimingSourceUnavailable, timingWAV.TimingSource)
	require.Equal(t, 1000, timingWAV.ActualDurationMS)
	require.Equal(t, "你好世界", timingWAV.Text)
}

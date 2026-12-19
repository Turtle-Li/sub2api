package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	MediaDurationSourceProbed      = "probed"
	MediaDurationSourceEstimated   = "estimated"
	MediaDurationSourceUnavailable = "unavailable"

	TTSTimingSourceProviderWord     = "provider_word"
	TTSTimingSourceProviderSentence = "provider_sentence"
	TTSTimingSourceASR              = "asr"
	TTSTimingSourceUnavailable      = "unavailable"

	MediaResourceTypeVideo = "video"
	MediaResourceTypeAudio = "audio"
	MediaResourceTypeImage = "image"

	MediaHeaderContentSHA256       = "X-TTAPI-Content-Sha256"
	MediaHeaderAudioDurationMS     = "X-TTAPI-Audio-Duration-Ms"
	MediaHeaderContainerDurationMS = "X-TTAPI-Container-Duration-Ms"
	MediaHeaderAudioSampleRate     = "X-TTAPI-Audio-Sample-Rate"
	MediaHeaderAudioChannels       = "X-TTAPI-Audio-Channels"
	MediaHeaderAudioMeasured       = "X-TTAPI-Audio-Measured"
	MediaHeaderTimingSource        = "X-TTAPI-Timing-Source"
)

// MediaStreamProbe captures measured stream-level media attributes.
// Measured is always emitted when a probe object is present so consumers can
// distinguish unprobed/estimated records from real stream probes.
type MediaStreamProbe struct {
	Measured              bool   `json:"measured"`
	DurationSource        string `json:"duration_source,omitempty"`
	ActualDurationMS      int64  `json:"actual_duration_ms,omitempty"`
	ActualVideoDurationMS int64  `json:"actual_video_duration_ms,omitempty"`
	ActualAudioDurationMS int64  `json:"actual_audio_duration_ms,omitempty"`
	Width                 int    `json:"width,omitempty"`
	Height                int    `json:"height,omitempty"`
	Rotation              int    `json:"rotation,omitempty"`
	FPSNum                int    `json:"fps_num,omitempty"`
	FPSDen                int    `json:"fps_den,omitempty"`
	IsVFR                 *bool  `json:"is_vfr,omitempty"`
	VFRSuspected          *bool  `json:"vfr_suspected,omitempty"`
	VideoCodec            string `json:"video_codec,omitempty"`
	HasAudio              *bool  `json:"has_audio,omitempty"`
	AudioCodec            string `json:"audio_codec,omitempty"`
	AudioSampleRate       int    `json:"audio_sample_rate,omitempty"`
	AudioChannels         int    `json:"audio_channels,omitempty"`
	StreamStartTimeMS     *int64 `json:"stream_start_time_ms,omitempty"`
}

// Clone returns a deep copy so sibling takes never share mutable pointer fields.
func (p *MediaStreamProbe) Clone() *MediaStreamProbe {
	if p == nil {
		return nil
	}
	cp := *p
	if p.IsVFR != nil {
		v := *p.IsVFR
		cp.IsVFR = &v
	}
	if p.VFRSuspected != nil {
		v := *p.VFRSuspected
		cp.VFRSuspected = &v
	}
	if p.HasAudio != nil {
		v := *p.HasAudio
		cp.HasAudio = &v
	}
	if p.StreamStartTimeMS != nil {
		v := *p.StreamStartTimeMS
		cp.StreamStartTimeMS = &v
	}
	return &cp
}

// EffectiveDurationMS returns the best measured duration in milliseconds without
// synthesizing a value from unmeasured records.
func (p *MediaStreamProbe) EffectiveDurationMS() int64 {
	if p == nil || !p.Measured {
		return 0
	}
	if p.ActualAudioDurationMS > 0 && p.ActualVideoDurationMS == 0 {
		return p.ActualAudioDurationMS
	}
	if p.ActualDurationMS > 0 {
		return p.ActualDurationMS
	}
	if p.ActualVideoDurationMS > 0 {
		return p.ActualVideoDurationMS
	}
	if p.ActualAudioDurationMS > 0 {
		return p.ActualAudioDurationMS
	}
	return 0
}

// TTSTimingSegment represents a single sentence or word timing span.
type TTSTimingSegment struct {
	Text    string `json:"text"`
	StartMS int    `json:"start_ms"`
	EndMS   int    `json:"end_ms"`
}

// TTSTimingContract expresses honest TTS timing alignment metadata.
// Providers that return raw audio without timestamps MUST set TimingSource="unavailable"
// and leave Sentences/Words empty rather than fabricating uniform splits.
type TTSTimingContract struct {
	Text             string             `json:"text,omitempty"`
	ActualDurationMS int                `json:"actual_duration_ms,omitempty"`
	TimingSource     string             `json:"timing_source"`
	Sentences        []TTSTimingSegment `json:"sentences,omitempty"`
	Words            []TTSTimingSegment `json:"words,omitempty"`
}

// Clone returns a deep copy of TTSTimingContract.
func (t *TTSTimingContract) Clone() *TTSTimingContract {
	if t == nil {
		return nil
	}
	cp := *t
	if len(t.Sentences) > 0 {
		cp.Sentences = append([]TTSTimingSegment(nil), t.Sentences...)
	}
	if len(t.Words) > 0 {
		cp.Words = append([]TTSTimingSegment(nil), t.Words...)
	}
	return &cp
}

// MediaAssetRef carries stable immutable identity, lineage, and controlled
// re-fetch path (never signed external URLs, hosts, or credentials).
type MediaAssetRef struct {
	ResourceType     string `json:"resource_type"`
	ResourceID       string `json:"resource_id"`
	TakeID           string `json:"take_id,omitempty"`
	ContentSHA256    string `json:"content_sha256,omitempty"`
	ByteSize         int64  `json:"byte_size,omitempty"`
	MimeType         string `json:"mime_type,omitempty"`
	Fetchable        bool   `json:"fetchable"`
	FetchPath        string `json:"fetch_path,omitempty"`
	DeliveryMode     string `json:"delivery_mode,omitempty"`
	ParentResourceID string `json:"parent_resource_id,omitempty"`
	BatchID          string `json:"batch_id,omitempty"`
	CustomID         string `json:"custom_id,omitempty"`
	NodeID           string `json:"node_id,omitempty"`
	SiblingAssetID   string `json:"sibling_asset_id,omitempty"`
	OutputIndex      *int   `json:"output_index,omitempty"`
	Variant          string `json:"variant,omitempty"`
}

// Clone returns a deep copy of MediaAssetRef.
func (r *MediaAssetRef) Clone() *MediaAssetRef {
	if r == nil {
		return nil
	}
	cp := *r
	if r.OutputIndex != nil {
		idx := *r.OutputIndex
		cp.OutputIndex = &idx
	}
	return &cp
}

// BGMSpareMediaMetadata is the strict allowlist persisted in canvas_bgm_spare_pool.media_metadata.
// It intentionally excludes user identity, prompts, sibling IDs, or upstream tasks.
type BGMSpareMediaMetadata struct {
	ContentSHA256 string            `json:"content_sha256,omitempty"`
	MediaProbe    *MediaStreamProbe `json:"media_probe,omitempty"`
}

// Clone returns a deep copy of BGMSpareMediaMetadata.
func (m *BGMSpareMediaMetadata) Clone() *BGMSpareMediaMetadata {
	if m == nil {
		return nil
	}
	return &BGMSpareMediaMetadata{
		ContentSHA256: NormalizeSHA256Hex(m.ContentSHA256),
		MediaProbe:    m.MediaProbe.Clone(),
	}
}

// NormalizeSHA256Hex validates and lowercases a 64-character hexadecimal SHA-256 digest.
func NormalizeSHA256Hex(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if len(s) != 64 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return ""
		}
	}
	return s
}

// ComputeBytesSHA256 returns the lowercase 64-char hex SHA-256 of data.
func ComputeBytesSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// BuildTTSTimingUnavailable creates an honest unavailable timing contract for raw audio TTS.
func BuildTTSTimingUnavailable(text string, probe *MediaStreamProbe) *TTSTimingContract {
	out := &TTSTimingContract{
		Text:         strings.TrimSpace(text),
		TimingSource: TTSTimingSourceUnavailable,
	}
	if ms := probe.EffectiveDurationMS(); ms > 0 && ms <= math.MaxInt32 {
		out.ActualDurationMS = int(ms)
	}
	return out
}

type ffprobeMediaJSON struct {
	Streams []ffprobeStreamJSON `json:"streams"`
	Format  struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

type ffprobeStreamJSON struct {
	CodecType    string `json:"codec_type"`
	CodecName    string `json:"codec_name"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	AvgFrameRate string `json:"avg_frame_rate"`
	RFrameRate   string `json:"r_frame_rate"`
	Duration     string `json:"duration"`
	StartTime    string `json:"start_time"`
	SampleRate   string `json:"sample_rate"`
	Channels     int    `json:"channels"`
	Disposition  struct {
		AttachedPic int `json:"attached_pic"`
	} `json:"disposition"`
	Tags         map[string]string `json:"tags"`
	SideDataList []struct {
		SideDataType string `json:"side_data_type"`
		Rotation     any    `json:"rotation"`
	} `json:"side_data_list"`
}

// ParseFFprobeStreamJSON parses sandboxed ffprobe JSON output into a MediaStreamProbe.
// It separates container vs stream durations, ignores attached cover-art streams,
// parses rational FPS safely, and marks VFRSuspected rather than claiming deterministic IsVFR.
func ParseFFprobeStreamJSON(raw []byte) (*MediaStreamProbe, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, errors.New("empty ffprobe output")
	}
	var parsed ffprobeMediaJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	probe := &MediaStreamProbe{
		Measured:       true,
		DurationSource: MediaDurationSourceUnavailable,
	}
	if ms, ok := parseFFprobeSecondsMS(parsed.Format.Duration); ok {
		probe.ActualDurationMS = ms
		probe.DurationSource = MediaDurationSourceProbed
	}

	var foundVideo bool
	var foundAudio bool
	for _, s := range parsed.Streams {
		switch strings.ToLower(strings.TrimSpace(s.CodecType)) {
		case "video":
			if s.Disposition.AttachedPic != 0 || foundVideo {
				continue
			}
			foundVideo = true
			probe.VideoCodec = strings.ToLower(strings.TrimSpace(s.CodecName))
			if s.Width > 0 && s.Height > 0 {
				probe.Width = s.Width
				probe.Height = s.Height
			}
			if ms, ok := parseFFprobeSecondsMS(s.Duration); ok {
				probe.ActualVideoDurationMS = ms
				probe.DurationSource = MediaDurationSourceProbed
			}
			if startMS, ok := parseFFprobeSignedSecondsMS(s.StartTime); ok {
				probe.StreamStartTimeMS = &startMS
			}
			if rot, ok := extractFFprobeRotation(s); ok {
				probe.Rotation = rot
			}
			avgNum, avgDen, avgOK := parseFFprobeRational(s.AvgFrameRate)
			rNum, rDen, rOK := parseFFprobeRational(s.RFrameRate)
			switch {
			case avgOK:
				probe.FPSNum, probe.FPSDen = avgNum, avgDen
			case rOK:
				probe.FPSNum, probe.FPSDen = rNum, rDen
			}
			if avgOK && rOK {
				avgVal := float64(avgNum) / float64(avgDen)
				rVal := float64(rNum) / float64(rDen)
				suspected := false
				if avgVal > 0 && rVal > 0 {
					diff := math.Abs(avgVal-rVal) / math.Max(avgVal, rVal)
					suspected = diff > 0.02
				}
				probe.VFRSuspected = &suspected
			}
		case "audio":
			if foundAudio {
				continue
			}
			foundAudio = true
			probe.AudioCodec = strings.ToLower(strings.TrimSpace(s.CodecName))
			if ms, ok := parseFFprobeSecondsMS(s.Duration); ok {
				probe.ActualAudioDurationMS = ms
				probe.DurationSource = MediaDurationSourceProbed
			}
			if sr, err := strconv.Atoi(strings.TrimSpace(s.SampleRate)); err == nil && sr > 0 {
				probe.AudioSampleRate = sr
			}
			if s.Channels > 0 {
				probe.AudioChannels = s.Channels
			}
		}
	}
	if !foundVideo && !foundAudio && probe.ActualDurationMS == 0 {
		return nil, errors.New("ffprobe found no usable media streams")
	}
	hasAudio := foundAudio
	probe.HasAudio = &hasAudio
	return probe, nil
}

func parseFFprobeSecondsMS(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "n/a") {
		return 0, false
	}
	sec, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec <= 0 {
		return 0, false
	}
	ms := math.Round(sec * 1000)
	if ms < 1 || ms > float64(1<<53-1) {
		return 0, false
	}
	return int64(ms), true
}

func parseFFprobeSignedSecondsMS(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "n/a") {
		return 0, false
	}
	sec, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) {
		return 0, false
	}
	ms := math.Round(sec * 1000)
	if math.Abs(ms) > float64(1<<53-1) {
		return 0, false
	}
	return int64(ms), true
}

func parseFFprobeRational(raw string) (int, int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "n/a") {
		return 0, 0, false
	}
	parts := strings.Split(s, "/")
	if len(parts) == 1 {
		n, err := strconv.Atoi(parts[0])
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		return n, 1, true
	}
	if len(parts) != 2 {
		return 0, 0, false
	}
	n, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	d, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || n <= 0 || d <= 0 {
		return 0, 0, false
	}
	g := gcdInt(n, d)
	return n / g, d / g, true
}

func gcdInt(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	if a <= 0 {
		return 1
	}
	return a
}

func extractFFprobeRotation(s ffprobeStreamJSON) (int, bool) {
	for k, v := range s.Tags {
		if strings.EqualFold(strings.TrimSpace(k), "rotate") {
			if deg, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return normalizeRotationDegrees(deg), true
			}
		}
	}
	for _, sd := range s.SideDataList {
		if sd.Rotation == nil {
			continue
		}
		switch v := sd.Rotation.(type) {
		case float64:
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				// FFmpeg Display Matrix reports counter-clockwise rotation (e.g. -90 for 90° CW).
				deg := int(math.Round(-v))
				return normalizeRotationDegrees(deg), true
			}
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
				deg := int(math.Round(-f))
				return normalizeRotationDegrees(deg), true
			}
		}
	}
	return 0, false
}

func normalizeRotationDegrees(deg int) int {
	r := deg % 360
	if r < 0 {
		r += 360
	}
	return r
}

// ParseWAVAudioProbe validates and parses fixed-bitrate uncompressed RIFF/WAVE
// (PCM format=1 or IEEE Float format=3) in pure Go. Malformed, compressed,
// non-frame-aligned, or truncated WAV payloads return nil so callers fall back
// to bounded ffprobe or honest unmeasured metadata.
func ParseWAVAudioProbe(data []byte) *MediaStreamProbe {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil
	}
	riffSize := binary.LittleEndian.Uint32(data[4:8])
	riffEnd := uint64(riffSize) + 8
	if riffSize < 36 || riffEnd > uint64(len(data)) {
		// Declared RIFF payload extends past actual file length (truncated/corrupt).
		return nil
	}
	var audioFormat, channels, blockAlign, bitsPerSample uint16
	var sampleRate, byteRate, dataSize uint32
	var foundFmt, foundData bool
	offset := uint64(12)
	for chunks := 0; chunks < 64 && offset+8 <= riffEnd; chunks++ {
		chunkID := string(data[offset : offset+4])
		chunkSize := binary.LittleEndian.Uint32(data[offset+4 : offset+8])
		chunkStart := offset + 8
		if chunkStart > riffEnd {
			break
		}
		if chunkID == "fmt " {
			if chunkSize < 16 || chunkStart+uint64(chunkSize) > riffEnd {
				return nil
			}
			audioFormat = binary.LittleEndian.Uint16(data[chunkStart : chunkStart+2])
			channels = binary.LittleEndian.Uint16(data[chunkStart+2 : chunkStart+4])
			sampleRate = binary.LittleEndian.Uint32(data[chunkStart+4 : chunkStart+8])
			byteRate = binary.LittleEndian.Uint32(data[chunkStart+8 : chunkStart+12])
			blockAlign = binary.LittleEndian.Uint16(data[chunkStart+12 : chunkStart+14])
			bitsPerSample = binary.LittleEndian.Uint16(data[chunkStart+14 : chunkStart+16])
			foundFmt = true
		} else if chunkID == "data" {
			avail := riffEnd - chunkStart
			if chunkSize == 0 || uint64(chunkSize) > avail {
				// Truncated or unspecified data chunk cannot be treated as measured.
				return nil
			}
			dataSize = chunkSize
			foundData = true
			break
		}
		step := uint64(chunkSize)
		if step%2 == 1 {
			step++
		}
		next := chunkStart + step
		if next <= offset || next > riffEnd {
			break
		}
		offset = next
	}
	if !foundFmt || !foundData {
		return nil
	}
	// Strictly allow uncompressed fixed-bitrate PCM (1) and IEEE Float (3).
	switch audioFormat {
	case 1:
		if bitsPerSample != 8 && bitsPerSample != 16 && bitsPerSample != 24 && bitsPerSample != 32 {
			return nil
		}
	case 3:
		if bitsPerSample != 32 && bitsPerSample != 64 {
			return nil
		}
	default:
		return nil
	}
	if channels < 1 || channels > 16 || sampleRate < 8000 || sampleRate > 384000 {
		return nil
	}
	expectedBlockAlign := channels * (bitsPerSample / 8)
	if expectedBlockAlign == 0 || blockAlign != expectedBlockAlign {
		return nil
	}
	expectedByteRate := uint64(sampleRate) * uint64(expectedBlockAlign)
	if expectedByteRate == 0 || uint64(byteRate) != expectedByteRate {
		return nil
	}
	if dataSize < uint32(expectedBlockAlign) || dataSize%uint32(expectedBlockAlign) != 0 {
		return nil
	}
	ms := int64(math.Round(float64(dataSize) / float64(byteRate) * 1000.0))
	if ms < 1 {
		return nil
	}
	hasAudio := true
	return &MediaStreamProbe{
		Measured:              true,
		DurationSource:        MediaDurationSourceProbed,
		ActualDurationMS:      ms,
		ActualAudioDurationMS: ms,
		HasAudio:              &hasAudio,
		AudioCodec:            "pcm",
		AudioSampleRate:       int(sampleRate),
		AudioChannels:         int(channels),
	}
}

// ProbeAudioMedia computes content SHA-256 and measured audio probe metadata once.
// When ffprobe is unavailable for non-WAV formats, probe.Measured stays false and
// probe.DurationSource is "estimated", while fallbackDurationMS preserves legacy DurationMS behavior.
func ProbeAudioMedia(ctx context.Context, data []byte, mimeType string) (contentSHA256 string, probe *MediaStreamProbe, fallbackDurationMS int) {
	if len(data) == 0 {
		return "", &MediaStreamProbe{
			Measured:       false,
			DurationSource: MediaDurationSourceUnavailable,
		}, 0
	}
	contentSHA256 = ComputeBytesSHA256(data)
	if mimeType == "audio/wav" {
		if wav := ParseWAVAudioProbe(data); wav != nil {
			return contentSHA256, wav, int(wav.ActualAudioDurationMS)
		}
	}
	if probed := probeAudioStreamsWithFFprobe(ctx, data); probed != nil {
		dur := int(probed.EffectiveDurationMS())
		if dur == 0 {
			dur = estimateAudioDurationFallbackMS(len(data))
		}
		return contentSHA256, probed, dur
	}
	est := estimateAudioDurationFallbackMS(len(data))
	return contentSHA256, &MediaStreamProbe{
		Measured:       false,
		DurationSource: MediaDurationSourceEstimated,
	}, est
}

func estimateAudioDurationFallbackMS(byteLen int) int {
	est := int(math.Round(float64(byteLen) / 16000.0 * 1000.0))
	if est < 100 {
		return 100
	}
	return est
}

func probeAudioStreamsWithFFprobe(ctx context.Context, data []byte) *MediaStreamProbe {
	binaryPath, err := exec.LookPath("ffprobe")
	if err != nil {
		return nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tmp, err := os.CreateTemp("", "sub2-audio-probe-*")
	if err != nil {
		return nil
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(data); err != nil {
		return nil
	}
	if err := tmp.Close(); err != nil {
		return nil
	}
	cmd := exec.CommandContext(probeCtx, binaryPath,
		"-v", "error",
		"-max_alloc", "67108864",
		"-cpucount", "1",
		"-protocol_whitelist", "file",
		"-show_entries", "format=duration:stream=codec_type,codec_name,duration,start_time,sample_rate,channels:stream_disposition=attached_pic",
		"-of", "json",
		tmpName,
	)
	cmd.Env = []string{"LC_ALL=C"}
	var out studioFrameBuffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil
	}
	probe, err := ParseFFprobeStreamJSON(out.Bytes())
	// A valid container duration (or a video track) is not evidence of audio.
	// Only an audio stream may supply measured TTS headers and timing.
	if err != nil || probe == nil || probe.HasAudio == nil || !*probe.HasAudio {
		return nil
	}
	return probe
}

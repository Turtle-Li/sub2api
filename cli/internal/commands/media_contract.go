package commands

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	cliDurationSourceProbed      = "probed"
	cliDurationSourceEstimated   = "estimated"
	cliDurationSourceUnavailable = "unavailable"

	cliTTSTimingSourceUnavailable = "unavailable"

	cliMaxFFprobeOutputBytes = 256 << 10
)

type cliMediaStreamProbe struct {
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

type cliMediaAssetRef struct {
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

type cliTTSTimingSegment struct {
	Text    string `json:"text"`
	StartMS int    `json:"start_ms"`
	EndMS   int    `json:"end_ms"`
}

type cliTTSTimingContract struct {
	Text             string                `json:"text,omitempty"`
	ActualDurationMS int                   `json:"actual_duration_ms,omitempty"`
	TimingSource     string                `json:"timing_source"`
	Sentences        []cliTTSTimingSegment `json:"sentences,omitempty"`
	Words            []cliTTSTimingSegment `json:"words,omitempty"`
}

func normalizeCLISHA256(raw string) string {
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

func computeCLIBytesSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func buildImageArchiveMediaRef(jobID, sha, mimeType string, size int64) *cliMediaAssetRef {
	cleanJob := strings.TrimSpace(jobID)
	if cleanJob == "" {
		return nil
	}
	return &cliMediaAssetRef{
		ResourceType:  "archive",
		ResourceID:    cleanJob,
		ContentSHA256: normalizeCLISHA256(sha),
		ByteSize:      size,
		MimeType:      strings.TrimSpace(mimeType),
		Fetchable:     true,
		FetchPath:     "/image/jobs/" + url.PathEscape(cleanJob) + "/download",
		DeliveryMode:  "zip_archive",
		BatchID:       cleanJob,
		Variant:       "zip_archive",
	}
}

func buildImageMediaRef(jobID, itemID string, outputIndex int, sha, mimeType string, size int64, thumbnail, fromArchive bool) *cliMediaAssetRef {
	cleanJob := strings.TrimSpace(jobID)
	cleanItem := strings.TrimSpace(itemID)
	if cleanJob == "" || cleanItem == "" || outputIndex < 0 {
		return nil
	}
	idx := outputIndex
	variant := "original"
	deliveryMode := "direct"
	var fetchPath string
	switch {
	case thumbnail:
		variant = "thumbnail"
		fetchPath = "/image/jobs/" + url.PathEscape(cleanJob) + "/items/" + url.PathEscape(cleanItem) + "/thumbnail"
	case fromArchive:
		deliveryMode = "result_archive"
		fetchPath = "/image/jobs/" + url.PathEscape(cleanJob) + "/result-files"
	default:
		fetchPath = "/image/jobs/" + url.PathEscape(cleanJob) + "/items/" + url.PathEscape(cleanItem) + "/content"
		if idx > 0 {
			fetchPath += "?image_index=" + strconv.Itoa(idx)
		}
	}
	idxStr := strconv.Itoa(idx)
	return &cliMediaAssetRef{
		ResourceType:  "image",
		ResourceID:    cleanJob + ":" + cleanItem + ":" + idxStr,
		TakeID:        cleanItem + ":" + idxStr,
		ContentSHA256: normalizeCLISHA256(sha),
		ByteSize:      size,
		MimeType:      strings.TrimSpace(mimeType),
		Fetchable:     true,
		FetchPath:     fetchPath,
		DeliveryMode:  deliveryMode,
		BatchID:       cleanJob,
		CustomID:      cleanItem,
		OutputIndex:   &idx,
		Variant:       variant,
	}
}

func buildVideoMediaRef(jobID, sha, mimeType string, size int64, isPoster bool) *cliMediaAssetRef {
	cleanJob := strings.TrimSpace(jobID)
	if cleanJob == "" {
		return nil
	}
	if isPoster {
		return &cliMediaAssetRef{
			ResourceType:  "image",
			ResourceID:    cleanJob + ":poster",
			TakeID:        cleanJob,
			ContentSHA256: normalizeCLISHA256(sha),
			ByteSize:      size,
			MimeType:      strings.TrimSpace(mimeType),
			Fetchable:     true,
			FetchPath:     "/video/jobs/" + url.PathEscape(cleanJob) + "/poster",
			Variant:       "poster",
		}
	}
	return &cliMediaAssetRef{
		ResourceType:  "video",
		ResourceID:    cleanJob,
		TakeID:        cleanJob,
		ContentSHA256: normalizeCLISHA256(sha),
		ByteSize:      size,
		MimeType:      strings.TrimSpace(mimeType),
		Fetchable:     true,
		FetchPath:     "/video/jobs/" + url.PathEscape(cleanJob) + "/content",
		Variant:       "original",
	}
}

func buildAudioAssetMediaRef(assetID, sha, mimeType string, size int64) *cliMediaAssetRef {
	cleanID := strings.TrimSpace(assetID)
	if cleanID == "" {
		return nil
	}
	return &cliMediaAssetRef{
		ResourceType:  "audio",
		ResourceID:    cleanID,
		TakeID:        cleanID,
		ContentSHA256: normalizeCLISHA256(sha),
		ByteSize:      size,
		MimeType:      strings.TrimSpace(mimeType),
		Fetchable:     true,
		FetchPath:     "/canvases/audio/assets/" + url.PathEscape(cleanID) + "/content",
	}
}

// mergeAudioAssetMediaRef preserves server-supplied lineage fields (batch_id, node_id,
// sibling_asset_id, parent_resource_id, variant such as take_a/take_b) while overlaying
// locally verified digest, byte size, and MIME type.
func mergeAudioAssetMediaRef(serverRef *cliMediaAssetRef, assetID, sha, mimeType string, size int64) *cliMediaAssetRef {
	base := buildAudioAssetMediaRef(assetID, sha, mimeType, size)
	if serverRef == nil {
		return base
	}
	cp := *serverRef
	if serverRef.OutputIndex != nil {
		idx := *serverRef.OutputIndex
		cp.OutputIndex = &idx
	}
	if cp.ResourceType == "" {
		cp.ResourceType = "audio"
	}
	if cp.ResourceID == "" && base != nil {
		cp.ResourceID = base.ResourceID
	}
	if cp.TakeID == "" && base != nil {
		cp.TakeID = base.TakeID
	}
	if norm := normalizeCLISHA256(sha); norm != "" {
		cp.ContentSHA256 = norm
	}
	if size > 0 {
		cp.ByteSize = size
	}
	if cleanMIME := strings.TrimSpace(mimeType); cleanMIME != "" {
		cp.MimeType = cleanMIME
	}
	cp.Fetchable = true
	if cp.FetchPath == "" && base != nil {
		cp.FetchPath = base.FetchPath
	}
	return &cp
}

// probeLocalImageFile measures actual image pixel dimensions for PNG, JPEG, and WebP
// without using external binaries or confusing thumbnails with originals.
func probeLocalImageFile(path string) *cliMediaStreamProbe {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	// Read prefix large enough for image headers / WebP VP8/VP8L/VP8X chunks.
	var head [65536]byte
	n, _ := f.Read(head[:])
	if n < 12 {
		return nil
	}
	b := head[:n]
	if w, h, ok := parseWebPDimensions(b); ok {
		return &cliMediaStreamProbe{Measured: true, Width: w, Height: h}
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(b)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		return &cliMediaStreamProbe{Measured: true, Width: cfg.Width, Height: cfg.Height}
	}
	return nil
}

// parseWebPDimensions parses VP8X, VP8L, and VP8 chunk headers in RIFF/WEBP containers.
func parseWebPDimensions(b []byte) (int, int, bool) {
	if len(b) < 25 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return 0, 0, false
	}
	offset := 12
	for offset+8 <= len(b) {
		chunk := string(b[offset : offset+4])
		size := int(binary.LittleEndian.Uint32(b[offset+4 : offset+8]))
		dataStart := offset + 8
		if size < 0 || dataStart > len(b) {
			break
		}
		avail := len(b) - dataStart
		switch chunk {
		case "VP8X":
			if avail >= 10 {
				w := 1 + (int(b[dataStart+4]) | int(b[dataStart+5])<<8 | int(b[dataStart+6])<<16)
				h := 1 + (int(b[dataStart+7]) | int(b[dataStart+8])<<8 | int(b[dataStart+9])<<16)
				if w > 0 && h > 0 {
					return w, h, true
				}
			}
		case "VP8L":
			if avail >= 5 && b[dataStart] == 0x2f {
				bits := binary.LittleEndian.Uint32(b[dataStart+1 : dataStart+5])
				w := int(bits&0x3fff) + 1
				h := int((bits>>14)&0x3fff) + 1
				if w > 0 && h > 0 {
					return w, h, true
				}
			}
		case "VP8 ":
			if avail >= 10 && b[dataStart+3] == 0x9d && b[dataStart+4] == 0x01 && b[dataStart+5] == 0x2a {
				w := int(binary.LittleEndian.Uint16(b[dataStart+6:dataStart+8])) & 0x3fff
				h := int(binary.LittleEndian.Uint16(b[dataStart+8:dataStart+10])) & 0x3fff
				if w > 0 && h > 0 {
					return w, h, true
				}
			}
		}
		step := size
		if step%2 == 1 {
			step++
		}
		if dataStart+step <= offset {
			break
		}
		offset = dataStart + step
	}
	return 0, 0, false
}

type cliBoundedBuffer struct {
	buf      bytes.Buffer
	max      int
	overflow bool
}

func (b *cliBoundedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.max {
		b.overflow = true
		return 0, errors.New("ffprobe output exceeded limit")
	}
	return b.buf.Write(p)
}

func validateStrictWAVProbe(audioFormat, channels, blockAlign, bitsPerSample uint16, sampleRate, byteRate, dataSize uint32) *cliMediaStreamProbe {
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
	return &cliMediaStreamProbe{
		Measured:              true,
		DurationSource:        cliDurationSourceProbed,
		ActualDurationMS:      ms,
		ActualAudioDurationMS: ms,
		HasAudio:              &hasAudio,
		AudioCodec:            "pcm",
		AudioSampleRate:       int(sampleRate),
		AudioChannels:         int(channels),
	}
}

func parseCLIWAVProbe(data []byte) *cliMediaStreamProbe {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil
	}
	riffSize := binary.LittleEndian.Uint32(data[4:8])
	riffEnd := uint64(riffSize) + 8
	if riffSize < 36 || riffEnd > uint64(len(data)) {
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
	return validateStrictWAVProbe(audioFormat, channels, blockAlign, bitsPerSample, sampleRate, byteRate, dataSize)
}

// probeLocalWAVFile parses fixed-bitrate WAV headers by seeking over RIFF chunks
// without reading the whole audio payload into memory.
func probeLocalWAVFile(path string) *cliMediaStreamProbe {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || st.Size() < 44 {
		return nil
	}
	fileSize := st.Size()
	var riff [12]byte
	if _, err := io.ReadFull(f, riff[:]); err != nil {
		return nil
	}
	if string(riff[0:4]) != "RIFF" || string(riff[8:12]) != "WAVE" {
		return nil
	}
	riffSize := binary.LittleEndian.Uint32(riff[4:8])
	riffEnd := int64(riffSize) + 8
	if riffSize < 36 || riffEnd > fileSize {
		return nil
	}
	var audioFormat, channels, blockAlign, bitsPerSample uint16
	var sampleRate, byteRate, dataSize uint32
	var foundFmt, foundData bool
	var offset int64 = 12
	for chunks := 0; chunks < 64 && offset+8 <= riffEnd; chunks++ {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil
		}
		var hdr [8]byte
		if _, err := io.ReadFull(f, hdr[:]); err != nil {
			return nil
		}
		chunkID := string(hdr[0:4])
		chunkSize := binary.LittleEndian.Uint32(hdr[4:8])
		chunkStart := offset + 8
		if chunkID == "fmt " {
			if chunkSize < 16 || chunkStart+int64(chunkSize) > riffEnd {
				return nil
			}
			var fmtBody [16]byte
			if _, err := io.ReadFull(f, fmtBody[:]); err != nil {
				return nil
			}
			audioFormat = binary.LittleEndian.Uint16(fmtBody[0:2])
			channels = binary.LittleEndian.Uint16(fmtBody[2:4])
			sampleRate = binary.LittleEndian.Uint32(fmtBody[4:8])
			byteRate = binary.LittleEndian.Uint32(fmtBody[8:12])
			blockAlign = binary.LittleEndian.Uint16(fmtBody[12:14])
			bitsPerSample = binary.LittleEndian.Uint16(fmtBody[14:16])
			foundFmt = true
		} else if chunkID == "data" {
			avail := riffEnd - chunkStart
			if chunkSize == 0 || int64(chunkSize) > avail {
				return nil
			}
			dataSize = chunkSize
			foundData = true
			break
		}
		step := int64(chunkSize)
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
	return validateStrictWAVProbe(audioFormat, channels, blockAlign, bitsPerSample, sampleRate, byteRate, dataSize)
}

func probeLocalMediaWithFFprobe(ctx context.Context, path string) *cliMediaStreamProbe {
	binaryPath, err := exec.LookPath("ffprobe")
	if err != nil {
		return nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, binaryPath,
		"-v", "error",
		"-max_alloc", "67108864",
		"-cpucount", "1",
		"-protocol_whitelist", "file",
		"-show_entries", "format=duration:stream=codec_type,codec_name,width,height,avg_frame_rate,r_frame_rate,duration,start_time,sample_rate,channels:stream_disposition=attached_pic:stream_tags=rotate:stream_side_data=rotation",
		"-of", "json",
		path,
	)
	cmd.Env = []string{"LC_ALL=C"}
	out := &cliBoundedBuffer{max: cliMaxFFprobeOutputBytes}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil || out.overflow {
		return nil
	}
	return parseCLIFFprobeJSON(out.buf.Bytes())
}

func probeLocalAudioFile(ctx context.Context, path string) *cliMediaStreamProbe {
	if wav := probeLocalWAVFile(path); wav != nil {
		return wav
	}
	return probeLocalMediaWithFFprobe(ctx, path)
}

func probeTTSFromServerHeadersOrBytes(ctx context.Context, headers http.Header, raw []byte, path string) *cliMediaStreamProbe {
	// Older servers can label a video-only container's duration as measured
	// audio. For shared container formats, prefer direct stream evidence.
	if path != "" && ((len(raw) >= 8 && string(raw[4:8]) == "ftyp") ||
		bytes.HasPrefix(raw, []byte("OggS")) || bytes.HasPrefix(raw, []byte{0x1a, 0x45, 0xdf, 0xa3})) {
		if p := probeLocalMediaWithFFprobe(ctx, path); p != nil {
			return p
		}
		path = "" // No second attempt if the local probe failed.
	}
	measuredRaw := firstNonEmpty(headers.Get("X-TTAPI-Audio-Measured"), headers.Get("X-TTAI-Audio-Measured"), headers.Get("X-Sub2-Audio-Measured"))
	audioDurRaw := firstNonEmpty(headers.Get("X-TTAPI-Audio-Duration-Ms"), headers.Get("X-TTAI-Audio-Duration-Ms"), headers.Get("X-Sub2-Audio-Duration-Ms"))
	containerDurRaw := firstNonEmpty(headers.Get("X-TTAPI-Container-Duration-Ms"), headers.Get("X-TTAI-Container-Duration-Ms"), headers.Get("X-Sub2-Container-Duration-Ms"))
	srRaw := firstNonEmpty(headers.Get("X-TTAPI-Audio-Sample-Rate"), headers.Get("X-TTAI-Audio-Sample-Rate"), headers.Get("X-Sub2-Audio-Sample-Rate"))
	chRaw := firstNonEmpty(headers.Get("X-TTAPI-Audio-Channels"), headers.Get("X-TTAI-Audio-Channels"), headers.Get("X-Sub2-Audio-Channels"))
	if strings.EqualFold(measuredRaw, "true") {
		hasAudio := true
		p := &cliMediaStreamProbe{
			Measured:       true,
			DurationSource: cliDurationSourceUnavailable,
			HasAudio:       &hasAudio,
		}
		if ms, err := strconv.ParseInt(strings.TrimSpace(audioDurRaw), 10, 64); err == nil && ms > 0 {
			p.ActualAudioDurationMS = ms
			p.DurationSource = cliDurationSourceProbed
		}
		if ms, err := strconv.ParseInt(strings.TrimSpace(containerDurRaw), 10, 64); err == nil && ms > 0 {
			p.ActualDurationMS = ms
			p.DurationSource = cliDurationSourceProbed
		}
		if sr, err := strconv.Atoi(strings.TrimSpace(srRaw)); err == nil && sr > 0 {
			p.AudioSampleRate = sr
		}
		if ch, err := strconv.Atoi(strings.TrimSpace(chRaw)); err == nil && ch > 0 {
			p.AudioChannels = ch
		}
		if p.ActualAudioDurationMS > 0 || p.ActualDurationMS > 0 || p.AudioSampleRate > 0 {
			return p
		}
	}
	if wav := parseCLIWAVProbe(raw); wav != nil {
		return wav
	}
	if path != "" {
		if p := probeLocalMediaWithFFprobe(ctx, path); p != nil {
			return p
		}
	}
	if strings.EqualFold(measuredRaw, "false") {
		return &cliMediaStreamProbe{
			Measured:       false,
			DurationSource: cliDurationSourceEstimated,
		}
	}
	return &cliMediaStreamProbe{
		Measured:       false,
		DurationSource: cliDurationSourceUnavailable,
	}
}

func parseCLIFFprobeJSON(raw []byte) *cliMediaStreamProbe {
	var parsed struct {
		Streams []struct {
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
				Rotation any `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return nil
	}
	probe := &cliMediaStreamProbe{
		Measured:       true,
		DurationSource: cliDurationSourceUnavailable,
	}
	if ms, ok := parseCLISecMS(parsed.Format.Duration); ok {
		probe.ActualDurationMS = ms
		probe.DurationSource = cliDurationSourceProbed
	}
	var foundVideo, foundAudio bool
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
			if ms, ok := parseCLISecMS(s.Duration); ok {
				probe.ActualVideoDurationMS = ms
				probe.DurationSource = cliDurationSourceProbed
			}
			if startMS, ok := parseCLISignedSecMS(s.StartTime); ok {
				probe.StreamStartTimeMS = &startMS
			}
			for k, v := range s.Tags {
				if strings.EqualFold(strings.TrimSpace(k), "rotate") {
					if deg, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
						r := deg % 360
						if r < 0 {
							r += 360
						}
						probe.Rotation = r
					}
				}
			}
			if probe.Rotation == 0 {
				for _, sd := range s.SideDataList {
					if f, ok := sd.Rotation.(float64); ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
						r := int(math.Round(-f)) % 360
						if r < 0 {
							r += 360
						}
						probe.Rotation = r
						break
					}
				}
			}
			avgNum, avgDen, avgOK := parseCLIRational(s.AvgFrameRate)
			rNum, rDen, rOK := parseCLIRational(s.RFrameRate)
			if avgOK {
				probe.FPSNum, probe.FPSDen = avgNum, avgDen
			} else if rOK {
				probe.FPSNum, probe.FPSDen = rNum, rDen
			}
			if avgOK && rOK {
				avgVal := float64(avgNum) / float64(avgDen)
				rVal := float64(rNum) / float64(rDen)
				suspected := false
				if avgVal > 0 && rVal > 0 {
					suspected = math.Abs(avgVal-rVal)/math.Max(avgVal, rVal) > 0.02
				}
				probe.VFRSuspected = &suspected
			}
		case "audio":
			if foundAudio {
				continue
			}
			foundAudio = true
			probe.AudioCodec = strings.ToLower(strings.TrimSpace(s.CodecName))
			if ms, ok := parseCLISecMS(s.Duration); ok {
				probe.ActualAudioDurationMS = ms
				probe.DurationSource = cliDurationSourceProbed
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
		return nil
	}
	hasAudio := foundAudio
	probe.HasAudio = &hasAudio
	return probe
}

func parseCLISecMS(raw string) (int64, bool) {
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

func parseCLISignedSecMS(raw string) (int64, bool) {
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

func parseCLIRational(raw string) (int, int, bool) {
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
	n, e1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	d, e2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if e1 != nil || e2 != nil || n <= 0 || d <= 0 {
		return 0, 0, false
	}
	a, b := n, d
	for b != 0 {
		a, b = b, a%b
	}
	return n / a, d / a, true
}

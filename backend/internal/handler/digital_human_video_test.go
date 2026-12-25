package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func makeHandlerTestWAV(durationSec float64) []byte {
	const sampleRate = 8000
	numSamples := int(float64(sampleRate) * durationSec)
	dataSize := numSamples * 2
	buf := bytes.NewBuffer(make([]byte, 0, 44+dataSize))
	_, _ = buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	_, _ = buf.WriteString("WAVE")
	_, _ = buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(buf, binary.LittleEndian, uint16(16))
	_, _ = buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataSize))
	_, _ = buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

func TestDigitalHumanStudioSubmissionDecodeAndPrepare(t *testing.T) {
	wav9s := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(makeHandlerTestWAV(9.2))

	// Dry-run quote without seconds or prompt resolves billed seconds = 10 from audio duration.
	raw := []byte(`{
		"model":"dh-infinitetalk-fast",
		"media":[
			{"type":"reference_video","url":"https://assets.example.com/plate.mp4"},
			{"type":"reference_audio","url":"` + wav9s + `"}
		]
	}`)
	q, err := decodeStudioSubmissionMode(raw, true)
	require.NoError(t, err)
	require.Equal(t, "pulse", q.Model)
	require.Equal(t, 0, q.Seconds)
	require.NoError(t, q.prepareDigitalHuman(context.Background(), 0, true))
	require.Equal(t, 10, q.Seconds)
	require.Equal(t, "480x480", q.Size)
	require.Equal(t, "avatar_square", q.CropMode)

	// Dry-run quote referencing an audio asset passes through asset duration_ms cleanly.
	rawAssetQuote := []byte(`{
		"model":"dh-infinitetalk-pro",
		"size":"448x832",
		"crop_mode":"none",
		"media":[
			{"type":"reference_image","url":"https://signed.example.com/front.png"},
			{"type":"reference_audio","url":"data:audio/mpeg;base64,AA=="}
		]
	}`)
	qAsset, err := decodeStudioSubmissionMode(rawAssetQuote, true)
	require.NoError(t, err)
	require.NoError(t, qAsset.prepareDigitalHuman(context.Background(), 18_400, true))
	require.Equal(t, 19, qAsset.Seconds)
	require.Equal(t, "448x832", qAsset.Size)
	require.Equal(t, "none", qAsset.CropMode)

	// Long clip (95s) is accepted under 180s ceiling; over 180s is rejected.
	qLong, err := decodeStudioSubmissionMode(rawAssetQuote, true)
	require.NoError(t, err)
	require.NoError(t, qLong.prepareDigitalHuman(context.Background(), 95_000, true))
	require.Equal(t, 95, qLong.Seconds)

	qTooLong, err := decodeStudioSubmissionMode(rawAssetQuote, true)
	require.NoError(t, err)
	require.Error(t, qTooLong.prepareDigitalHuman(context.Background(), 185_000, true))
}

func TestDigitalHumanLegacyStudioQuoteAndRead(t *testing.T) {
	for legacy, canonical := range map[string]string{"dh-latentsync-lite": "echo", "dh-infinitetalk-fast": "pulse", "dh-nova": "nova"} {
		q, err := decodeStudioSubmissionMode([]byte(`{"model":"`+legacy+`","seconds":10}`), true)
		require.NoError(t, err)
		require.NoError(t, q.prepareDigitalHuman(t.Context(), 0, true))
		require.Equal(t, canonical, q.Model)
		spec, ok := service.DigitalHumanModelSpecFor(canonical)
		require.True(t, ok)
		require.Equal(t, spec.DefaultSize, q.Size)
		group := &service.Group{ID: 1, Platform: service.PlatformOpenAI, AllowImageGeneration: true, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{canonical}}}
		key := &service.APIKey{ID: 2, UserID: 3, Group: group, GroupID: &group.ID}
		job := service.VideoStudioJob{KeyID: 2, UserID: 3, GroupID: 1, Model: legacy, Lane: service.VideoLaneDigitalHuman}
		require.True(t, matchesStudioReadGrant(key, job))
		group.ModelAllowlist.Models = []string{legacy}
		job.Model = canonical
		require.True(t, matchesStudioGrant(key, job))
	}
}

func TestDigitalHumanReceiptStateMapping(t *testing.T) {
	id := "dhv_0123456789abcdef0123456789abcdef"
	var res studioResult
	res.status = http.StatusAccepted
	res.payload.ID = id
	res.payload.Status = "in_progress"

	state, review := studioReceiptState("dh-infinitetalk-fast", id, res)
	require.Equal(t, "running", state)
	require.False(t, review)

	res.payload.Status = "completed"
	state, review = studioReceiptState(service.DigitalHumanModelInfiniteTalkFast, id, res)
	require.Equal(t, "completed", state)
	require.False(t, review)

	res.payload.Status = "review"
	state, _ = studioReceiptState(service.DigitalHumanModelInfiniteTalkFast, id, res)
	require.Equal(t, "uncertain", state)
}

func TestStudioVideoLaneSelectionAndRejection(t *testing.T) {
	muse := service.VideoStudioJob{Model: service.MuseVideoModel, Receipt: "muse_task_0123456789abcdef0123"}
	ep, ok := studioCreateEndpoint(muse)
	require.True(t, ok)
	require.Equal(t, service.MuseVideoCreate, ep)
	status, content := studioReadEndpoints(muse)
	require.Equal(t, service.MuseVideoStatus, status)
	require.Equal(t, service.MuseVideoContent, content)
	for _, job := range []service.VideoStudioJob{{Model: "unknown", Receipt: muse.Receipt}, {Model: muse.Model, Lane: "future", Receipt: muse.Receipt}} {
		_, ok := studioCreateEndpoint(job)
		require.False(t, ok)
		status, content := studioReadEndpoints(job)
		require.Empty(t, status)
		require.Empty(t, content)
	}
	var result studioResult
	result.status = 503
	result.payload.ID = "ccv_0123456789abcdef0123456789abcdef"
	for _, code := range []string{"video_input_upload_failed", "video_catalog_unavailable"} {
		result.payload.Error.Type = code
		id, state, review := studioCreateOutcome(service.CCVideoModel, result)
		require.Equal(t, result.payload.ID, id)
		require.Equal(t, "failed", state)
		require.False(t, review)
	}
	result.payload.Error.Type = "upstream_error"
	_, state, _ := studioCreateOutcome(service.CCVideoModel, result)
	require.Equal(t, "uncertain", state)
	result.payload.Error.Message = service.ErrDigitalHumanInputStage.Error()
	require.Equal(t, result.payload.Error.Message, studioFailureMessage(result))
	result.payload.Error.Message = "https://private.invalid/?token=secret"
	require.NotContains(t, studioFailureMessage(result), "secret")
}

func TestDigitalHumanVideoPublicHandlerQuotePayload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{}
	cfg.DigitalHuman.Enabled = true
	cfg.Gateway.VideoStudioEnabled = true

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/cli/v1/video/quote", nil)
	c.Set(cliQuoteOnly, true)
	c.Set(resolvedAssetAudioDurationMSKey, 14_100)
	_ = middleware.VideoStudioBoundReadKey

	payload := service.DigitalHumanVideoPublic(&service.DigitalHumanVideoJob{
		DurableVideoJob: service.DurableVideoJob{
			PublicID:   "dhv_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Model:      service.DigitalHumanModelInfiniteTalkFast,
			Seconds:    15,
			Resolution: "480p",
			State:      "pending",
		},
		Size:      "480x480",
		CropMode:  "avatar_square",
		InputKind: "plate_video",
	})
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"status":"in_progress"`)
	require.Contains(t, string(raw), `"crop_mode":"avatar_square"`)
	require.Contains(t, string(raw), `"input_kind":"plate_video"`)
}

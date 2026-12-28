package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

const testStudioPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAEklEQVR4nGP4b8zAkPafAUIBACO3BS8QBf+HAAAAAElFTkSuQmCC"

func TestVideoStudioCCMediaLimitsAndLegacyIsolation(t *testing.T) {
	decode := func(q studioSubmission) (studioSubmission, error) {
		raw, err := json.Marshal(q)
		require.NoError(t, err)
		return decodeStudioSubmissionMode(raw, true)
	}
	const audio = "data:audio/wav;base64,UklGRjAwMDBXQVZF"
	const video = "data:video/mp4;base64,MDAwMGZ0eXBpc29tdGVzdA=="
	for _, id := range []string{service.CCVideoModel, service.CCVideoPortraitModel} {
		m := service.VideoStudioModel{ID: id, SupportsFrames: true, MaxReferences: 50, ReferenceKinds: []string{"image", "audio", "video"}, MinSeconds: 5, MaxSeconds: 30}
		q := studioSubmission{Model: id, Prompt: strings.Repeat("镜", 15000), Seconds: 5}
		for value, n := range map[string]int{testStudioPNG: 30, audio: 10, video: 10} {
			var refs studioReferences
			for range n {
				refs = append(refs, value)
			}
			bad := q
			bad.References = append(refs, value)
			_, err := bad.providerBody(t.Context(), m)
			require.Error(t, err)
			q.References = append(q.References, refs...)
		}
		parsed, err := decode(q)
		require.NoError(t, err)
		body, err := parsed.providerBody(t.Context(), m)
		require.NoError(t, err)
		r, err := service.ParseCCVideoRequest("application/json", body)
		require.NoError(t, err)
		require.Len(t, r.Media, 50)
		require.True(t, r.Media.HasVideo())
		q.Prompt += "字"
		_, err = decode(q)
		require.Error(t, err)
		q = studioSubmission{Model: id, Prompt: "pan", Seconds: 5, Media: r.Media}
		parsed, err = decode(q)
		require.NoError(t, err)
		require.Equal(t, 50, parsed.parameters().ReferenceCount)
		_, err = parsed.providerBody(t.Context(), m)
		require.NoError(t, err)
		q.References = studioReferences{testStudioPNG}
		_, err = decode(q)
		require.Error(t, err)
	}
	for _, fields := range []string{
		`"media":[],"first_frame":""`, `"media":[],"references":[]`, `"media":null`,
		`"media":[{"type":"reference_image","url":"http://localhost/a"}]`,
		`"media":[{"type":"reference_video","url":"data:audio/wav;base64,UklGRjAwMDBXQVZF"}]`,
		`"media":[{"type":"last_frame","url":"https://cdn.example.org/x"}]`,
		`"media":[{"type":"first_frame","url":"https://cdn.example.org/x","unrecognized":true}]`,
	} {
		_, err := decodeStudioSubmissionMode([]byte(`{"model":"seedance-2.5","prompt":"x","seconds":5,`+fields+`}`), true)
		require.Error(t, err, fields)
	}
	for _, id := range []string{service.GoodPutH3Model, service.KlingVideoModel, service.GoodPutWanVideoModel, service.MuseVideoModel} {
		q := studioSubmission{Model: id, Prompt: strings.Repeat("a", 8192), Seconds: 6}
		_, err := decode(q)
		require.NoError(t, err, id)
		q.Prompt += "a"
		_, err = decode(q)
		require.Error(t, err, id)
		q.Prompt = "pan"
		q.Media = service.CCMediaList{{Type: "reference_image", URL: "https://cdn.example.org/i"}}
		_, err = decode(q)
		require.Error(t, err, id)
		q.Media = nil
		q.First = testStudioPNG
		q.References = studioReferences{testStudioPNG}
		_, err = q.providerBody(t.Context(), service.VideoStudioModel{ID: id, MinSeconds: 5, MaxSeconds: 10, SupportsFrames: true, MaxReferences: 10})
		require.Error(t, err, id)
		q.First = ""
		for range 10 {
			q.References = append(q.References, testStudioPNG)
		}
		_, err = decode(q)
		require.Error(t, err, id)
	}
}

func TestVideoStudioRequestSeparatesRolesAndUsesNativePayloads(t *testing.T) {
	m := service.VideoStudioModel{ID: service.GoodPutH3Model, MinSeconds: 4, MaxSeconds: 15, MaxReferences: 2, SupportsFrames: true, Sizes: []string{"1344x768"}}
	q := studioSubmission{Model: m.ID, Prompt: "camera moves", Seconds: 5, Size: m.Sizes[0], First: testStudioPNG, Last: testStudioPNG}
	b, err := q.providerBody(t.Context(), m)
	require.NoError(t, err)
	_, err = service.ParseGoodPutVideoRequest("application/json", b)
	require.NoError(t, err)
	require.Contains(t, string(b), "last_frame")
	q.First = ""
	_, err = q.providerBody(t.Context(), m)
	require.Error(t, err)
	q.First = testStudioPNG
	q.References = []string{testStudioPNG}
	_, err = q.providerBody(t.Context(), m)
	require.Error(t, err)
	m.ID = service.MuseVideoModel
	m.SupportsFrames = false
	q.Model = m.ID
	q.Seconds = service.MuseVideoDefaultSeconds
	_, err = q.providerBody(t.Context(), m)
	require.Error(t, err)
	q.First = ""
	q.Last = ""
	q.References = []string{testStudioPNG, testStudioPNG}
	b, err = q.providerBody(t.Context(), m)
	require.NoError(t, err)
	native, err := service.ParseMuseMediaRequest(service.MuseVideoCreate, "application/json", b)
	require.NoError(t, err)
	require.Equal(t, service.MuseVideoDefaultSeconds, native.Duration)
	require.Contains(t, string(b), `"duration":6`)
	require.NotContains(t, string(b), "first_frame")
	require.Contains(t, string(b), "images")
	q.References = []string{"https://media.example/image"}
	_, err = q.providerBody(t.Context(), m)
	require.Error(t, err)
	q.References = []string{"data:image/jpeg;base64," + strings.TrimPrefix(testStudioPNG, "data:image/png;base64,")}
	_, err = q.providerBody(t.Context(), m)
	require.Error(t, err)
}

func TestVideoStudioH3RejectsKnownLandscapeTextOrderBeforeDispatch(t *testing.T) {
	m := service.VideoStudioModel{ID: service.GoodPutH3Model, MinSeconds: 4, MaxSeconds: 15, SupportsFrames: true, Sizes: []string{"1344x768"}}
	q := studioSubmission{Model: m.ID, Prompt: "Clouds move", Seconds: 4, Size: "1344x768"}
	_, err := q.providerBody(t.Context(), m)
	require.ErrorContains(t, err, "5 秒")
	q.First = testStudioPNG
	_, err = q.providerBody(t.Context(), m)
	require.NoError(t, err)
}

func TestVideoStudioMuseAutomaticDurationWireContract(t *testing.T) {
	ctx := t.Context()
	m := service.VideoStudioModel{
		ID: service.MuseVideoModel, MinSeconds: 4, MaxSeconds: 30, DefaultSeconds: 6,
		Sizes:          []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
		MaxReferences:  10,
		ReferenceKinds: []string{"image", "video", "audio", "file"},
		MuseOptions: &service.VideoStudioMuseOptions{
			ResolutionMaxBytes: 64, ExtraMaxBytes: 4096, TimeoutMax: 600, NativeSizeMaxBytes: 64,
			VideoModes: []string{"edit", "extend"},
		},
	}
	const start = `{"request_id":"01636b55-d5ba-46a0-87d8-292de0c73810","quote_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","model":"muse-video","prompt":"pan"`
	parse := func(field string) (studioSubmission, error) {
		return decodeStudioSubmission([]byte(start + field + `}`))
	}
	a, err := parse("")
	require.NoError(t, err)
	require.Equal(t, service.MuseVideoDefaultSeconds, a.Seconds)
	require.Equal(t, service.VideoStudioDurationSelectable, a.parameters().DurationMode)
	b, err := parse(`,"seconds":6`)
	require.NoError(t, err)
	require.Equal(t, a.fingerprint(), b.fingerprint(), "implicit and canonical default seconds are the same paid intent")
	longShot, err := parse(`,"seconds":30,"size":"21:9"`)
	require.NoError(t, err)
	require.NotEqual(t, a.fingerprint(), longShot.fingerprint())
	body30, err := longShot.providerBody(ctx, m)
	require.NoError(t, err)
	require.Contains(t, string(body30), `"duration":30`)
	require.Contains(t, string(body30), `"aspect_ratio":"21:9"`)

	tooShort, err := parse(`,"seconds":3`)
	require.NoError(t, err)
	_, err = tooShort.providerBody(ctx, m)
	require.ErrorContains(t, err, "4-30s")

	tooLong, err := parse(`,"seconds":31`)
	require.NoError(t, err)
	_, err = tooLong.providerBody(ctx, m)
	require.ErrorContains(t, err, "4-30s")

	// video_mode requires a reference video
	editNoVideo, err := parse(`,"seconds":10,"video_mode":"edit"`)
	require.NoError(t, err)
	_, err = editNoVideo.providerBody(ctx, m)
	require.ErrorContains(t, err, "参考视频")

	sampleMP4 := "data:video/mp4;base64," + base64.StdEncoding.EncodeToString([]byte("\x00\x00\x00\x18ftypmp42sample"))
	editWithVideo, err := parse(`,"seconds":15,"video_mode":"edit","references":["` + sampleMP4 + `"]`)
	require.NoError(t, err)
	require.Equal(t, "edit", editWithVideo.parameters().VideoMode)
	editBody, err := editWithVideo.providerBody(ctx, m)
	require.NoError(t, err)
	require.Contains(t, string(editBody), `"video_mode":"edit"`)
	require.Contains(t, string(editBody), `"duration":15`)

	for _, v := range []string{"0", "-1", "null", `"6"`, "6.5", "true"} {
		_, err = parse(`,"seconds":` + v)
		require.Error(t, err, v)
	}
	for _, id := range []string{service.GoodPutH3Model, service.GoodPutH3FastModel} {
		h3 := strings.Replace(start, service.MuseVideoModel, id, 1)
		_, err = decodeStudioSubmission([]byte(h3 + `}`))
		require.Error(t, err, "H3 still requires an explicit selectable duration")
		req, err := decodeStudioSubmission([]byte(h3 + `,"seconds":8}`))
		require.NoError(t, err)
		require.Equal(t, 8, req.Seconds)
		require.Equal(t, service.VideoStudioDurationSelectable, req.parameters().DurationMode)
	}
}
func TestVideoStudioRequestIdentityAndUnknownReceipt(t *testing.T) {
	q := studioSubmission{ID: "01636b55-d5ba-46a0-87d8-292de0c73810", Model: service.MuseVideoModel, Prompt: "orbit", Seconds: 6, Quote: strings.Repeat("a", 64)}
	b, _ := json.Marshal(q)
	parsed, err := decodeStudioSubmission(b)
	require.NoError(t, err)
	require.Equal(t, q.fingerprint(), parsed.fingerprint())
	for _, invalid := range []string{strings.TrimSuffix(string(b), "}") + `,"seconds":5}`, string(b) + "{}", strings.Replace(string(b), "request_id", "unrecognized", 1)} {
		_, err := decodeStudioSubmission([]byte(invalid))
		require.Error(t, err)
	}
	parsed.Seconds++
	require.NotEqual(t, q.fingerprint(), parsed.fingerprint())
	r := studioResult{status: 202}
	_, state, _ := studioCreateOutcome(q.Model, r)
	require.Equal(t, "uncertain", state)
	r.status = 502
	_, state, _ = studioCreateOutcome(q.Model, r)
	require.Equal(t, "uncertain", state)
	r.status = 202
	r.payload.ID = "muse_task_0123456789abcdef0123"
	r.payload.Status = "completed"
	_, state, _ = studioCreateOutcome(q.Model, r)
	require.Equal(t, "queued", state, "Muse must observe completion via original lookup to settle")
	state, _ = studioReceiptState(q.Model, "other", r)
	require.Empty(t, state)
}

func TestVideoStudioRejectsDamagedRasterUnknownArrayAndExhaustedBudget(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(testStudioPNG, "data:image/png;base64,"))
	require.NoError(t, err)
	// The MIME signature and dimensions survive a truncated IDAT. A paid task still must not be sent.
	require.Error(t, validateStudioImage(t.Context(), "data:image/png;base64,"+base64.StdEncoding.EncodeToString(raw[:len(raw)-18])))
	ctx, release := httputil.WithRequestBodyMemoryBudget(t.Context(), httputil.NewBodyMemoryBudget(63))
	defer release()
	require.ErrorIs(t, validateStudioImage(ctx, testStudioPNG), httputil.ErrRequestBodyMemoryBudget)
	q := studioSubmission{ID: "01636b55-d5ba-46a0-87d8-292de0c73810", Model: service.MuseVideoModel, Prompt: "pan", Seconds: 6, Quote: strings.Repeat("a", 64)}
	b, err := json.Marshal(q)
	require.NoError(t, err)
	_, err = decodeStudioSubmission([]byte(strings.TrimSuffix(string(b), "}") + `,"references":["","",""]}`))
	require.Error(t, err)
}

func TestVideoStudioBooleanOptionsRequireJSONBooleans(t *testing.T) {
	const legacy = `{"request_id":"01636b55-d5ba-46a0-87d8-292de0c73810","model":"wan/wan3.0-video","quote_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","prompt":"pan","seconds":5,"size":"1280x720","seed":0}`
	q, err := decodeStudioSubmission([]byte(legacy))
	require.NoError(t, err)
	encoded, err := json.Marshal(q)
	require.NoError(t, err)
	require.Equal(t, legacy, string(encoded), "omitting the options must preserve historical fingerprint input")

	for _, field := range []string{"audio", "watermark", "prompt_extend"} {
		t.Run(field, func(t *testing.T) {
			for _, value := range []string{`"false"`, "1", "null", "{}", "[]"} {
				_, err := decodeStudioSubmission([]byte(strings.TrimSuffix(legacy, "}") + `,"` + field + `":` + value + "}"))
				require.Error(t, err, value)
			}
			_, err := decodeStudioSubmission([]byte(strings.TrimSuffix(legacy, "}") + `,"` + field + `":true,"` + field + `":false}`))
			require.Error(t, err, "duplicate option")
		})
	}
}

func TestVideoStudioConstraintErrorListsAllowedSizesAndSeconds(t *testing.T) {
	m := service.VideoStudioModel{
		ID:         service.GoodPutH3Model,
		MinSeconds: 4,
		MaxSeconds: 15,
		Sizes:      []string{"1344x768", "768x1344"},
	}
	q := studioSubmission{Model: m.ID, Prompt: "waves", Seconds: 5, Size: "1280x720"}
	_, err := q.providerBody(t.Context(), m)
	require.Error(t, err)
	require.Contains(t, err.Error(), "1344x768, 768x1344")
	require.Contains(t, err.Error(), "4-15s")
	require.Contains(t, err.Error(), "1280x720")
}

func makeStudioVideoDataURL(mimeType string, brand string, totalBytes int) string {
	raw := make([]byte, totalBytes)
	raw[3] = 0x18
	copy(raw[4:8], "ftyp")
	copy(raw[8:12], brand)
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

func TestVideoStudioMuseUpload40MiBAnd60MiBBodyContract(t *testing.T) {
	ctx := t.Context()
	museModel := service.VideoStudioModel{
		ID: service.MuseVideoModel, MinSeconds: 4, MaxSeconds: 30, DefaultSeconds: 6,
		Sizes:          []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
		MaxReferences:  10,
		ReferenceKinds: []string{"image", "video", "audio", "file"},
		MuseOptions: &service.VideoStudioMuseOptions{
			ResolutionMaxBytes: 64, ExtraMaxBytes: 4096, TimeoutMax: 600, NativeSizeMaxBytes: 64,
			VideoModes: []string{"edit", "extend"},
		},
	}

	// 1. Muse accepts >8 MiB MP4 and QuickTime MOV reference videos up to 40 MiB
	//    and >24 MiB request bodies up to 60 MiB.
	const bigVideoBytes = 19 << 20 // ~25.3 MiB Base64 (>24 MiB standard body limit, <=60 MiB Muse limit)
	bigMP4 := makeStudioVideoDataURL("video/mp4", "mp42", bigVideoBytes)
	bigMuseReq := studioSubmission{
		ID:         "01636b55-d5ba-46a0-87d8-292de0c73810",
		Model:      service.MuseVideoModel,
		Quote:      strings.Repeat("a", 64),
		Prompt:     "continue seamlessly",
		Seconds:    15,
		Size:       "16:9",
		VideoMode:  "extend",
		References: studioReferences{bigMP4},
	}
	rawBigMuse, err := json.Marshal(bigMuseReq)
	require.NoError(t, err)
	require.Greater(t, len(rawBigMuse), VideoStudioBodyLimit)
	require.LessOrEqual(t, len(rawBigMuse), VideoStudioMuseBodyLimit)

	parsedMuse, err := decodeStudioSubmission(rawBigMuse)
	require.NoError(t, err)
	museBody, err := parsedMuse.providerBody(ctx, museModel)
	require.NoError(t, err)
	require.Contains(t, string(museBody), `"video_mode":"extend"`)
	require.LessOrEqual(t, len(museBody), VideoStudioMuseBodyLimit)

	// QuickTime MOV > 8 MiB also passes for Muse.
	mov9MiB := makeStudioVideoDataURL("video/quicktime", "qt  ", 9<<20)
	movReq := bigMuseReq
	movReq.References = studioReferences{mov9MiB}
	_, err = movReq.providerBody(ctx, museModel)
	require.NoError(t, err)

	// 2. Muse rejects video > 40 MiB and rejects non-video > 8 MiB.
	tooBigVideo := makeStudioVideoDataURL("video/mp4", "mp42", studioMuseVideoRefLimit+3)
	tooBigReq := bigMuseReq
	tooBigReq.References = studioReferences{tooBigVideo}
	_, err = tooBigReq.providerBody(ctx, museModel)
	require.ErrorContains(t, err, "40 MiB")

	bigPDF := "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(append([]byte("%PDF-1.7\n"), make([]byte, studioRefLimit)...))
	bigPDFReq := bigMuseReq
	bigPDFReq.VideoMode = ""
	bigPDFReq.References = studioReferences{bigPDF}
	_, err = bigPDFReq.providerBody(ctx, museModel)
	require.ErrorContains(t, err, "8 MiB")

	// 3. Non-Muse models remain capped at 24 MiB request body and 8 MiB video reference.
	nonMuseBig := studioSubmission{
		ID:         "01636b55-d5ba-46a0-87d8-292de0c73810",
		Model:      service.CCVideoModel,
		Quote:      strings.Repeat("a", 64),
		Prompt:     "waves",
		Seconds:    5,
		Size:       "1280x720",
		References: studioReferences{bigMP4},
	}
	rawNonMuseBig, err := json.Marshal(nonMuseBig)
	require.NoError(t, err)
	require.Greater(t, len(rawNonMuseBig), VideoStudioBodyLimit)
	_, err = decodeStudioSubmission(rawNonMuseBig)
	require.ErrorIs(t, err, errStudioBodyTooLarge)

	wanModel := service.VideoStudioModel{
		ID: service.GoodPutWan27R2VModel, MinSeconds: 2, MaxSeconds: 10,
		Sizes: []string{"1280x720"}, MaxReferences: 5, ReferenceKinds: []string{"image", "video"},
	}
	wan9MiB := studioSubmission{
		Model: wanModel.ID, Prompt: "pan", Seconds: 5, Size: "1280x720",
		References: studioReferences{makeStudioVideoDataURL("video/mp4", "mp42", 9<<20)},
	}
	_, err = wan9MiB.providerBody(ctx, wanModel)
	require.ErrorContains(t, err, "8 MiB")

	// 4. Muse accepts middleware-minted presigned asset:// HTTPS video URLs for extend,
	//    while still rejecting arbitrary client-supplied HTTPS URLs.
	const signedURL = "https://storage.example.invalid/signed/clip.mp4?sig=ok"
	signedCtx := context.WithValue(ctx, studioAssetKindsKey{}, map[string]string{signedURL: "video/mp4"})
	signedMuseReq := bigMuseReq
	signedMuseReq.References = studioReferences{signedURL}
	signedBody, err := signedMuseReq.providerBody(signedCtx, museModel)
	require.NoError(t, err)
	require.Contains(t, string(signedBody), signedURL)
	require.Contains(t, string(signedBody), `"video_mode":"extend"`)

	// Without studioAssetKindsKey context, client-supplied HTTPS URL is rejected.
	_, err = signedMuseReq.providerBody(ctx, museModel)
	require.Error(t, err)

	// 5. Decode rejects raw payloads > 60 MiB even for Muse.
	oversizeRaw := append([]byte(`{"model":"muse-video","prompt":"`), bytes.Repeat([]byte("a"), VideoStudioMuseBodyLimit)...)
	oversizeRaw = append(oversizeRaw, []byte(`"}`)...)
	_, err = decodeStudioSubmissionMode(oversizeRaw, true)
	require.ErrorIs(t, err, errStudioBodyTooLarge)
}

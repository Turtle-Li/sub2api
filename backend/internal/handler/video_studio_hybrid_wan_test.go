package handler

import (
	"context"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestVideoStudioHybridWanFallbackProof(t *testing.T) {
	p := studioDispatch{job: service.VideoStudioJob{Model: service.GoodPutWanVideoModel, Lane: service.VideoLaneCC}, fallbackBody: []byte("original")}
	r := studioResult{status: 503}
	for _, code := range []string{"video_unavailable", "video_catalog_unavailable", "video_no_eligible_account", "cc_video_no_eligible_account", "video_input_unavailable", "video_input_upload_failed", "quote_changed", "margin_floor_blocked", "video_quote_changed", "video_tier_temporarily_unavailable"} {
		r.payload.Error.Code = code
		require.True(t, p.allowGoodPutFallback(r, "", false, true))
		require.False(t, p.allowGoodPutFallback(r, "", false, false))
		require.False(t, p.allowGoodPutFallback(r, "receipt", false, true))
		require.False(t, p.allowGoodPutFallback(r, "", true, true))
		other := r
		other.payload.ID = "unknown"
		require.False(t, p.allowGoodPutFallback(other, "", false, true))
		other = r
		other.payload.Status = "review"
		require.False(t, p.allowGoodPutFallback(other, "", false, true))
		other = r
		other.status = 502
		require.False(t, p.allowGoodPutFallback(other, "", false, true))
	}
	for _, code := range []string{"", "upstream_error", "video_limit", "insufficient_balance", "submission_unconfirmed"} {
		r.payload.Error.Code = code
		require.False(t, p.allowGoodPutFallback(r, "", false, true))
	}
	r.payload.Error.Code = "video_unavailable"
	p.job.Lane = ""
	require.False(t, p.allowGoodPutFallback(r, "", false, true))
	p.job.Lane = service.VideoLaneCC
	p.fallbackBody = nil
	require.False(t, p.allowGoodPutFallback(r, "", false, true))
}
func TestVideoStudioHybridWanLaneIsolation(t *testing.T) {
	cc, gp := "ccv_"+strings.Repeat("a", 32), "gpv_"+strings.Repeat("b", 32)
	p := studioDispatch{job: service.VideoStudioJob{Model: service.GoodPutWanVideoModel, UserID: 12, GroupID: 3, KeyID: 7}}
	g := &service.Group{ID: 3, Platform: service.PlatformOpenAI, AllowImageGeneration: true, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{p.job.Model}}}
	k := &service.APIKey{ID: 7, UserID: 12, GroupID: &g.ID, Group: g}
	for _, id := range []string{gp, cc} {
		p.job.Receipt = id
		if id == cc {
			p.job.Lane = service.VideoLaneCC
		}
		require.True(t, matchesStudioGrant(k, p.job))
		require.True(t, matchesStudioReadGrant(k, p.job))
		wrong := *k
		wrong.UserID++
		require.False(t, matchesStudioReadGrant(&wrong, p.job))
		status, content := studioReadEndpoints(p.job)
		require.Equal(t, id == cc, p.job.IsCCLane())
		if id == cc {
			require.Empty(t, status)
			require.Empty(t, content)
		} else {
			require.Equal(t, service.GoodPutVideoStatus, status)
			require.Equal(t, service.GoodPutVideoContent, content)
		}
		r := studioResult{status: 200}
		r.payload.ID = id
		r.payload.Status = "completed"
		got, state, review := p.createOutcome(r)
		require.Equal(t, id, got)
		require.Equal(t, "completed", state)
		require.Equal(t, id == gp, review)
		if id == cc {
			r.payload.ID = gp
		} else {
			r.payload.ID = cc
		}
		got, state, _ = p.createOutcome(r)
		require.Empty(t, got)
		require.Equal(t, "uncertain", state)
	}
}
func TestVideoStudioHybridWanOptions(t *testing.T) {
	yes, no, seed := true, false, int64(0)
	require.True(t, (studioSubmission{Watermark: &no, PromptExtend: &no}).hybridCompatible())
	for _, q := range []studioSubmission{{Seed: &seed}, {Audio: &no}, {Audio: &yes}, {Watermark: &yes}, {PromptExtend: &yes}} {
		require.False(t, q.hybridCompatible())
	}
}
func TestVideoStudioWan27SignedAndInlineReferences(t *testing.T) {
	m := service.VideoStudioModel{ID: service.GoodPutWan27R2VModel, MaxReferences: 5, ReferenceKinds: []string{"image", "video"}, MinSeconds: 2, MaxSeconds: 15, Sizes: []string{"1280x720"}}
	const signed = "https://example.org/opaque?sig=private"
	const local = "https://127.0.0.1/private"
	const clip = "data:video/mp4;base64,MDAwMGZ0eXBpc29tdGVzdA=="
	q := studioSubmission{Model: m.ID, Prompt: "waves", Seconds: 10, Size: "1280x720", References: studioReferences{signed}}
	_, err := q.providerBody(t.Context(), m)
	require.Error(t, err)
	kinds := map[string]string{signed: "video/mp4", local: "video/mp4"}
	ctx := context.WithValue(t.Context(), studioAssetKindsKey{}, kinds)
	ctx = context.WithValue(ctx, studioAssetURIsKey{}, map[string]string{signed: "asset://example#video"})
	require.Equal(t, []string{"video"}, q.parametersForContext(ctx).ReferenceKinds)
	original := q
	original.References = studioReferences{"asset://example#video"}
	require.Equal(t, original.fingerprint(), q.fingerprintForContext(ctx))
	require.Equal(t, signed, q.References[0])
	for _, url := range []string{signed, clip} {
		q.References = studioReferences{url}
		q.Seconds = 10
		b, err := q.providerBody(ctx, m)
		require.NoError(t, err)
		require.Contains(t, string(b), "reference_video")
		q.Seconds = 11
		_, err = q.providerBody(ctx, m.ForReferenceVideo(true))
		require.ErrorContains(t, err, "10 秒")
	}
	q.Seconds = 10
	for _, url := range []string{local, "data:video/mp4;base64,AA==", "http://example.org/file.mp4"} {
		q.References = studioReferences{url}
		_, err = q.providerBody(ctx, m)
		require.Error(t, err)
	}
	kinds[signed] = "image/png"
	q.Seconds = 15
	q.References = studioReferences{signed, testStudioPNG}
	b, err := q.providerBody(ctx, m)
	require.NoError(t, err)
	require.Contains(t, string(b), "reference_image")
}

//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type ccDiscardObjectStore struct {
	*fakeMediaCloudObjectStore
}

func (s ccDiscardObjectStore) Put(_ context.Context, _ string, _ string, body io.Reader, _ int64) error {
	_, err := io.Copy(io.Discard, body)
	return err
}

type ccHistoryRepo struct{ APIKeyRepository }

func (ccHistoryRepo) HasBoundCCVideoHistory(_ context.Context, user, key, group int64) (bool, error) {
	return user == 1 && key == 9 && group == 23, nil
}

func TestCCVideoDelistedOwnershipPosterExpiryAndArchiveLimit(t *testing.T) {
	k, _ := ccTestCard(CCVideoModel)
	k.Group.ModelAllowlist = GroupModelAllowlist{}
	now := time.Now()
	j := VideoStudioJob{ID: "old", Model: "seedance-legacy-delisted", UserID: k.UserID, KeyID: k.ID, GroupID: k.Group.ID, Receipt: "ccv_0123456789abcdef0123456789abcdef", CreatedAt: now.Add(-48 * time.Hour), Status: "running", Phase: "delivery_delayed"}
	require.True(t, j.IsCCLane())
	require.False(t, IsCCVideoModel(j.Model))
	require.True(t, (VideoStudioJob{Lane: VideoLaneCC}).IsCCLane())
	require.True(t, (DurableVideoJob{Lane: VideoLaneCC}).IsCCLane())
	vis := j.Visible(now)
	require.Nil(t, vis.ExpiresAt)
	require.Equal(t, "held", vis.BillingStatus)
	require.Equal(t, "poll_only", vis.RetryPolicy)
	j.Status = "completed"
	j.MediaArchivedAt = &now
	require.Equal(t, "completed", j.Visible(now).Status)
	require.Equal(t, "expired", j.Visible(now.Add(25*time.Hour)).Status)
	ledger := &ccTestLedger{job: DurableVideoJob{PublicID: j.Receipt, Model: j.Model, UserID: j.UserID, APIKeyID: j.KeyID, GroupID: j.GroupID, StudioRequestID: j.ID, State: "completed"}}
	gw := ccTestGateway(ledger, goodPutReconcileTransport{})
	cache := newStubPosterCache()
	cache.values[j.posterKey()] = validTestPosterJPEG(t)
	gw.cache = cache
	poster, err := gw.ReadVideoStudioPoster(t.Context(), j, k)
	require.NoError(t, err)
	require.Equal(t, cache.values[j.posterKey()], poster)
	for _, mutate := range []func(*APIKey){func(a *APIKey) { a.ID++ }, func(a *APIKey) { a.UserID++ }, func(a *APIKey) { g := *a.Group; g.ID++; a.Group = &g; a.GroupID = &g.ID }} {
		other := *k
		mutate(&other)
		job, err := gw.FindCCVideoJob(t.Context(), &other, j.Receipt)
		require.NoError(t, err)
		require.Nil(t, job)
		_, err = gw.ReadVideoStudioPoster(t.Context(), j, &other)
		require.ErrorIs(t, err, ErrVideoStudioNotFound)
	}
	svc := APIKeyService{apiKeyRepo: ccHistoryRepo{}, cfg: gw.cfg}
	require.ErrorIs(t, svc.authorizeStudioChannel(t.Context(), "video", k), ErrStudioAgentInvalid)
	require.NoError(t, svc.authorizeStudioChannel(WithVideoStudioHistoryRead(t.Context()), "video", k))
	k.ID++
	require.ErrorIs(t, svc.authorizeStudioChannel(WithVideoStudioHistoryRead(t.Context()), "video", k), ErrStudioAgentInvalid)
	j.Lane = VideoLaneCC
	b, err := json.Marshal(j)
	require.NoError(t, err)
	require.NotContains(t, string(b), "lane")
	require.NotContains(t, string(b), j.Receipt)
	cloud := NewMediaCloudService(&fakeMediaCloudStore{saveResult: true}, ccDiscardObjectStore{newFakeMediaCloudObjectStore()}, nil, gw.cfg)
	f, err := os.CreateTemp(t.TempDir(), "movie")
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	require.NoError(t, f.Truncate(CCVideoArchiveMaxBytes))
	j.Status = "running"
	_, err = cloud.ArchiveVideo(t.Context(), j, f, CCVideoArchiveMaxBytes, "video/mp4", nil)
	require.NoError(t, err)
	_, err = cloud.ArchiveVideo(t.Context(), j, f, CCVideoArchiveMaxBytes+1, "video/mp4", nil)
	require.Error(t, err)
	j.Lane, j.Receipt = "", ""
	_, err = cloud.ArchiveVideo(t.Context(), j, f, VideoArchiveMaxBytes+1, "video/mp4", nil)
	require.Error(t, err)
}

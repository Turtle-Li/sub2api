//go:build integration

package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestMediaCloudRepositoryPolicyUsageArchiveAndFIFO(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	mcRepo := NewMediaCloudRepository(integrationDB)
	membershipRepo := NewMembershipRepository(integrationDB)
	videoStore := &apiKeyRepository{sql: integrationDB}

	// 1. Verify migration 306 populated default quotas & retention days on membership_tiers.
	catalog, err := membershipRepo.Catalog(ctx)
	require.NoError(t, err)
	require.Len(t, catalog.Tiers, 7)
	wantDays := []int{3, 7, 14, 21, 30, 30, 30}
	for i, tier := range catalog.Tiers {
		require.NotNil(t, tier.MediaStorageQuotaMB)
		require.NotNil(t, tier.MediaRetentionDays)
		require.Equal(t, service.DefaultMediaStorageQuotaMB(i), *tier.MediaStorageQuotaMB)
		require.Equal(t, wantDays[i], *tier.MediaRetentionDays)
	}

	// 2. Create test user and assign Lv.2 (default 2048 MB, 30 days).
	u := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash"})
	admin := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.com", PasswordHash: "hash", Role: service.RoleAdmin})
	lv2 := 2
	_, err = membershipRepo.SetOverride(ctx, u.ID, admin.ID, &lv2, "media cloud test")
	require.NoError(t, err)

	policy, err := mcRepo.UserMediaCloudPolicy(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 2, policy.MembershipLevel)
	require.Equal(t, *catalog.Tiers[2].MediaStorageQuotaMB, policy.QuotaMB)
	require.Equal(t, *catalog.Tiers[2].MediaRetentionDays, policy.RetentionDays)

	// 3. Seed one archived video and one completed batch image job for this user.
	g := mustCreateGroup(t, client, &service.Group{
		Name:           "MediaCloud " + uuid.NewString(),
		Platform:       service.PlatformOpenAI,
		ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{service.GoodPutH3Model}},
	})
	k := mustCreateApiKey(t, client, &service.APIKey{UserID: u.ID, GroupID: &g.ID, Key: "sk-" + uuid.NewString(), Name: "MediaCloudKey"})

	now := time.Now().UTC().Truncate(time.Second)
	vidID := uuid.NewString()
	won, err := videoStore.ClaimVideoStudioJob(ctx, service.VideoStudioJob{
		ID: vidID, UserID: u.ID, KeyID: k.ID, GroupID: g.ID,
		Model: service.GoodPutH3Model, Seconds: 5, Size: "1344x768", Fingerprint: "fp-vid-1",
	})
	require.NoError(t, err)
	require.True(t, won)
	require.NoError(t, videoStore.UpdateVideoStudioJob(ctx, u.ID, vidID, "gpv_mc1", "completed", false))
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_studio_jobs SET created_at = $3 WHERE user_id = $1 AND id = $2`, u.ID, vidID, now.Add(-3*time.Hour))
	require.NoError(t, err)

	saved, err := mcRepo.SaveVideoStudioArchive(ctx, service.VideoStudioArchiveMetadata{
		UserID:           u.ID,
		JobID:            vidID,
		MediaObjectKey:   "video-studio/u/vid1/video.mp4",
		MediaContentType: "video/mp4",
		MediaSizeBytes:   15 * 1024 * 1024,
		PosterObjectKey:  "video-studio/u/vid1/poster.jpg",
		ArchivedAt:       now.Add(-3 * time.Hour),
		ExpiresAt:        now.Add(29 * 24 * time.Hour),
	})
	require.NoError(t, err)
	require.True(t, saved)

	// Duplicate archive call must be a safe no-op.
	savedAgain, err := mcRepo.SaveVideoStudioArchive(ctx, service.VideoStudioArchiveMetadata{
		UserID: u.ID, JobID: vidID, MediaObjectKey: "other", MediaContentType: "video/mp4", MediaSizeBytes: 1,
		ArchivedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	require.NoError(t, err)
	require.False(t, savedAgain)

	// Verify FindVideoStudioJob scans archive columns accurately.
	found, err := videoStore.FindVideoStudioJob(ctx, u.ID, vidID)
	require.NoError(t, err)
	require.Equal(t, "video-studio/u/vid1/video.mp4", found.MediaObjectKey)
	require.Equal(t, "video-studio/u/vid1/poster.jpg", found.PosterObjectKey)
	require.Equal(t, int64(15*1024*1024), found.MediaSizeBytes)
	require.True(t, found.Visible(now).MediaArchived)

	// Seed two batch image jobs: one old (evictable) and one brand-new (protected by grace period).
	oldBatchID := "imgbatch_" + uuid.NewString()[:16]
	newBatchID := "imgbatch_" + uuid.NewString()[:16]
	_, err = integrationDB.ExecContext(ctx, `
		INSERT INTO batch_image_jobs (batch_id, user_id, provider, model, status, item_count, success_count, created_at, finished_at, output_expires_at)
		VALUES
		  ($1, $3, 'openai_images', 'gpt-image-2', 'completed', 2, 2, $4, $4, $6),
		  ($2, $3, 'openai_images', 'gpt-image-2', 'completed', 1, 1, $5, $5, $6)
	`, oldBatchID, newBatchID, u.ID, now.Add(-2*time.Hour), now.Add(-2*time.Minute), now.Add(29*24*time.Hour))
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `
		INSERT INTO batch_image_items (job_id, custom_id, status, source_byte_length, image_count)
		VALUES
		  ($1, 'c1', 'succeeded', $3, 1),
		  ($1, 'c2', 'succeeded', $4, 1),
		  ($2, 'c1', 'succeeded', $5, 1)
	`, oldBatchID, newBatchID, 4*1024*1024, 6*1024*1024, 5*1024*1024)
	require.NoError(t, err)

	// 4. Verify combined usage query sums images + videos accurately.
	usage, err := mcRepo.UserMediaCloudUsage(ctx, u.ID, now)
	require.NoError(t, err)
	require.Equal(t, int64(1), usage.VideoCount)
	require.Equal(t, int64(15*1024*1024), usage.VideoBytes)
	require.Equal(t, int64(2), usage.ImageCount)
	require.Equal(t, int64(15*1024*1024), usage.ImageBytes)
	require.Equal(t, int64(30*1024*1024), usage.UsedBytes)

	// 5. Verify FIFO order (oldest video -> old image; brand-new image excluded by 10m grace period).
	assets, err := mcRepo.ListUserEvictableMediaAssets(ctx, u.ID, now, 10*time.Minute, 20)
	require.NoError(t, err)
	require.Len(t, assets, 2)
	require.Equal(t, "video", assets[0].Kind)
	require.Equal(t, vidID, assets[0].ID)
	require.Equal(t, "image", assets[1].Kind)
	require.Equal(t, oldBatchID, assets[1].ID)
	require.Equal(t, int64(10*1024*1024), assets[1].SizeBytes)

	// 6. Verify expired video listing and deletion marking.
	expVidID := uuid.NewString()
	won, err = videoStore.ClaimVideoStudioJob(ctx, service.VideoStudioJob{
		ID: expVidID, UserID: u.ID, KeyID: k.ID, GroupID: g.ID,
		Model: service.GoodPutH3Model, Seconds: 5, Size: "1344x768", Fingerprint: "fp-vid-exp",
	})
	require.NoError(t, err)
	require.True(t, won)
	require.NoError(t, videoStore.UpdateVideoStudioJob(ctx, u.ID, expVidID, "gpv_mcexp", "completed", false))
	savedExp, err := mcRepo.SaveVideoStudioArchive(ctx, service.VideoStudioArchiveMetadata{
		UserID: u.ID, JobID: expVidID, MediaObjectKey: "video-studio/u/exp/video.mp4",
		MediaContentType: "video/mp4", MediaSizeBytes: 2 * 1024 * 1024,
		ArchivedAt: now.Add(-8 * 24 * time.Hour), ExpiresAt: now.Add(-time.Hour),
	})
	require.NoError(t, err)
	require.True(t, savedExp)

	expired, err := mcRepo.ListExpiredVideoArchives(ctx, now, 50)
	require.NoError(t, err)
	foundExp := false
	for _, item := range expired {
		if item.ID == expVidID {
			foundExp = true
			break
		}
	}
	require.True(t, foundExp, "expected expired video archive to be listed")

	require.NoError(t, mcRepo.MarkVideoArchiveDeleted(ctx, u.ID, expVidID, "expired", now))
	afterDelete, err := videoStore.FindVideoStudioJob(ctx, u.ID, expVidID)
	require.NoError(t, err)
	require.NotNil(t, afterDelete.MediaDeletedAt)
	require.Equal(t, "expired", afterDelete.MediaDeleteReason)
	require.Equal(t, "expired", afterDelete.Visible(now).Status)
}

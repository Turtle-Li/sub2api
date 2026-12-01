//go:build integration

package repository

import (
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
	"time"
)

func TestStudioAgentTwoKindsRealIdentitySettlementAndRotation(t *testing.T) {
	ctx := t.Context()
	client := testEntClient(t)
	repo := &apiKeyRepository{client: client, sql: integrationDB}
	cfg := &config.Config{}
	cfg.Gateway.VideoStudioEnabled = true
	keys := service.NewAPIKeyService(repo, NewUserRepository(client, integrationDB), NewGroupRepository(client, integrationDB), NewUserSubscriptionRepository(client), nil, nil, cfg)
	owner := mustCreateUser(t, client, &service.User{Balance: 2})
	other := mustCreateUser(t, client, &service.User{Balance: 2})
	group := func(platform string, models ...string) *service.Group {
		return mustCreateGroup(t, client, &service.Group{Name: "media-qa-" + uuid.NewString(), Platform: platform, IsExclusive: true, RateMultiplier: 1, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: models}})
	}
	gem := group(service.PlatformGemini, "gemini-3-pro-image-preview")
	img := group(service.PlatformOpenAI, "gpt-image-2.6-sunburst")
	muse := group(service.PlatformOpenAI, service.MuseVideoModel, service.MuseImageModel)
	h3 := group(service.PlatformOpenAI, service.GoodPutH3Model)
	cfg.Gateway.VideoStudioMuseGroupID = muse.ID
	cfg.Gateway.GoodPutVideoPublicGroupID = h3.ID
	cfg.Gateway.VideoStudioH3GroupID = h3.ID
	cfg.Gateway.VideoStudioShareConfiguredGroups = true
	exec := func(q string, a ...any) {
		t.Helper()
		_, err := integrationDB.ExecContext(ctx, q, a...)
		require.NoError(t, err)
	}
	for _, g := range []*service.Group{gem, img, muse, h3} {
		exec(`INSERT INTO user_allowed_groups(user_id,group_id) VALUES($1,$2)`, owner.ID, g.ID)
	}
	for _, g := range []*service.Group{gem, img, muse} {
		exec(`UPDATE groups SET allow_batch_image_generation=true WHERE id=$1`, g.ID)
	}
	for _, g := range []*service.Group{muse, h3} {
		exec(`UPDATE groups SET allow_image_generation=true WHERE id=$1`, g.ID)
	}
	_, _, err := keys.IssueStudioAgentKey(ctx, other.ID, "video", []int64{h3.ID})
	require.ErrorIs(t, err, service.ErrStudioAgentChannels, "wallet sharing is not an API grant")
	_, _, err = keys.IssueStudioAgentKey(ctx, owner.ID, "image", []int64{gem.ID, gem.ID})
	require.ErrorIs(t, err, service.ErrStudioAgentChannels)
	iid, ik, err := keys.IssueStudioAgentKey(ctx, owner.ID, "image", []int64{gem.ID, img.ID})
	require.NoError(t, err)
	vid, vk, err := keys.IssueStudioAgentKey(ctx, owner.ID, "video", []int64{muse.ID, h3.ID})
	require.NoError(t, err)
	require.NotEqual(t, iid, vid)
	require.NotEqual(t, ik, vk)
	_, _, err = keys.IssueStudioAgentKey(ctx, owner.ID, "image", []int64{gem.ID})
	require.ErrorIs(t, err, service.ErrStudioAgentExists)
	imageChannels, err := keys.StudioAgentDirectory(ctx, "image", ik)
	require.NoError(t, err)
	require.Len(t, imageChannels, 2)
	videoChannels, err := keys.StudioAgentDirectory(ctx, "video", vk)
	require.NoError(t, err)
	require.Len(t, videoChannels, 2)
	binding := func(kind, token string, g *service.Group) *service.APIKey {
		t.Helper()
		k, e := keys.ResolveStudioAgentBinding(ctx, kind, token, g.ID)
		require.NoError(t, e)
		require.Positive(t, k.ID)
		require.Equal(t, g.ID, *k.GroupID)
		require.Equal(t, owner.ID, k.UserID)
		require.True(t, service.IsStudioAgentLedgerKey(k.Key))
		return k
	}
	first := binding("image", ik, gem)
	second := binding("image", ik, img)
	mk := binding("video", vk, muse)
	hk := binding("video", vk, h3)
	require.NotEqual(t, first.ID, second.ID)
	require.NotEqual(t, mk.ID, hk.ID)
	for _, bad := range []struct {
		kind, token string
		group       int64
	}{{"image", vk, img.ID}, {"video", ik, h3.ID}, {"image", ik, muse.ID}, {"video", vk, img.ID}} {
		_, e := keys.ResolveStudioAgentBinding(ctx, bad.kind, bad.token, bad.group)
		require.ErrorIs(t, e, service.ErrStudioAgentInvalid)
	}
	for _, raw := range []string{ik, vk, first.Key} {
		_, e := keys.GetByKey(ctx, raw)
		require.ErrorIs(t, e, service.ErrAPIKeyNotFound)
	}
	exec(`DELETE FROM user_allowed_groups WHERE user_id=$1 AND group_id=$2`, owner.ID, gem.ID)
	_, err = keys.ResolveStudioAgentBinding(ctx, "image", ik, gem.ID)
	require.ErrorIs(t, err, service.ErrStudioAgentInvalid)
	d, err := keys.StudioAgentDirectory(ctx, "image", ik)
	require.NoError(t, err)
	require.Len(t, d, 1)
	// A normal H3 ledger uses the channel-bound positive key ID: exactly one settled debit, including after revocation.
	acct := mustCreateAccount(t, client, &service.Account{Name: "offline-" + uuid.NewString(), Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI})
	ledger := &usageBillingRepository{db: integrationDB}
	job := service.DurableVideoJob{ID: uuid.NewString(), UserID: owner.ID, APIKeyID: hk.ID, GroupID: h3.ID, AccountID: acct.ID, Model: service.GoodPutH3Model, HoldAmount: .75, ReferenceAmount: .75, Seconds: 5, Currency: "CNY", Multiplier: 1}
	receipt := "gpv_" + uuid.NewString()
	j := service.VideoStudioJob{ID: uuid.NewString(), KeyID: hk.ID, UserID: owner.ID, GroupID: h3.ID, Model: job.Model, Seconds: 5, Size: "1344x768", Fingerprint: strings.Repeat("f", 64)}
	claimed, e := repo.ClaimVideoStudioJob(ctx, j)
	require.NoError(t, e)
	require.True(t, claimed)
	require.NoError(t, ledger.ReserveVideoJob(ctx, job, true))
	require.NoError(t, ledger.AttachVideoReceipt(ctx, job.ID, receipt, "offline-native"))
	require.NoError(t, repo.UpdateVideoStudioJob(ctx, owner.ID, j.ID, receipt, "queued", false))
	before, e := repo.FindBoundVideoStudioJob(ctx, owner.ID, hk.ID, h3.ID, j.ID)
	require.NoError(t, e)
	require.Nil(t, before.ChargedAmount)
	_, e = repo.FindBoundVideoStudioJob(ctx, owner.ID, mk.ID, muse.ID, j.ID)
	require.ErrorIs(t, e, service.ErrVideoStudioNotFound)
	require.ErrorIs(t, keys.RevokeStudioAgentKey(ctx, other.ID, "video", vid), service.ErrAPIKeyNotFound)
	require.NoError(t, keys.RevokeStudioAgentKey(ctx, owner.ID, "video", vid))
	_, e = keys.ResolveStudioAgentBinding(ctx, "video", vk, h3.ID)
	require.ErrorIs(t, e, service.ErrStudioAgentInvalid)
	firstSettle, e := ledger.CompleteGoodPutVideoJob(ctx, job.ID, 5)
	require.NoError(t, e)
	require.True(t, firstSettle)
	twice, e := ledger.CompleteGoodPutVideoJob(ctx, job.ID, 5)
	require.NoError(t, e)
	require.False(t, twice)
	var balance, frozen float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT balance,frozen_balance FROM users WHERE id=$1`, owner.ID).Scan(&balance, &frozen))
	require.InDelta(t, 1.25, balance, 1e-8)
	require.Zero(t, frozen)
	items, e := repo.ListBoundVideoStudioJobs(ctx, owner.ID, hk.ID, h3.ID, "", 25)
	require.NoError(t, e)
	require.Len(t, items, 1)
	require.NotNil(t, items[0].ChargedAmount)
	require.Equal(t, .75, *items[0].ChargedAmount)
	require.Equal(t, "CNY", *items[0].ChargedCurrency)
	_, next, e := keys.IssueStudioAgentKey(ctx, owner.ID, "video", []int64{h3.ID})
	require.NoError(t, e)
	nk := binding("video", next, h3)
	require.NotEqual(t, hk.ID, nk.ID)
	items, e = repo.ListBoundVideoStudioJobs(ctx, owner.ID, nk.ID, h3.ID, "", 24)
	require.NoError(t, e)
	require.Empty(t, items)
	_, e = repo.FindBoundVideoStudioJob(ctx, owner.ID, nk.ID, h3.ID, j.ID)
	require.ErrorIs(t, e, service.ErrVideoStudioNotFound)
	exec(`UPDATE api_keys SET expires_at=$1 WHERE id=$2`, time.Now().Add(-time.Hour), nk.ID)
	d, e = keys.StudioAgentDirectory(ctx, "video", next)
	require.NoError(t, e)
	require.Empty(t, d)
}

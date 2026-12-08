//go:build integration

package repository

import (
	"database/sql"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestVirtualBundleMigrationAndRepository(t *testing.T) {
	ctx := t.Context()
	db := testEmptyDatabase(t)
	require.NoError(t, ApplyMigrations(ctx, db))
	raw, err := migrations.FS.ReadFile("fork_202612082030_virtual_bundle_groups.sql")
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(raw))
	if err != nil {
		_ = tx.Rollback()
	}
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	var defaults string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT string_agg(value,',' ORDER BY key) FROM settings WHERE key IN ('virtual_bundle_groups_enabled','virtual_bundle_max_depth')`).Scan(&defaults))
	require.Equal(t, "false,2", defaults)
	for _, table := range []string{"usage_logs", "batch_image_jobs", "goodput_video_jobs", "hiapi_video_jobs", "muse_studio_video_jobs", "workbuddy_video_jobs"} {
		var nullable string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT is_nullable FROM information_schema.columns WHERE table_schema='public' AND table_name=$1 AND column_name='entry_group_id'`, table).Scan(&nullable))
		require.Equal(t, "YES", nullable)
	}
	r := newAPIKeyRepositoryWithSQL(nil, db)
	profiles, err := r.BundleProfiles(ctx)
	require.NoError(t, err)
	require.Len(t, profiles, 3)
	for _, p := range profiles {
		require.True(t, p.Builtin)
		require.NoError(t, p.Validate())
	}
	codex := profiles[0]
	require.Equal(t, "codex", codex.Code)
	original := codex.Name
	codex.Name = "Edited"
	updated, err := r.SaveBundleProfile(ctx, codex.ID, codex)
	require.NoError(t, err)
	require.Greater(t, updated.Revision, codex.Revision)
	require.ErrorIs(t, r.DeleteBundleProfile(ctx, codex.ID), service.ErrBundleBuiltinProfileDelete)
	reset, err := r.ResetBundleProfile(ctx, codex.ID)
	require.NoError(t, err)
	require.Equal(t, original, reset.Name)
	custom := codex
	custom.ID = 0
	custom.Code = "custom_client"
	custom.Builtin = false
	made, err := r.SaveBundleProfile(ctx, 0, custom)
	require.NoError(t, err)
	require.False(t, made.Builtin)
	require.NoError(t, r.DeleteBundleProfile(ctx, made.ID))
	custom.Match = service.BundleMatchRules{Headers: []service.BundleProfileMatch{{Key: "anthropic-version", Value: "2023-06-01"}}}
	_, err = r.SaveBundleProfile(ctx, 0, custom)
	require.ErrorIs(t, err, service.ErrBundleProfile)

	var leaf int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO groups(name,platform,subscription_type) VALUES('bundle test leaf','openai','standard') RETURNING id`).Scan(&leaf))
	_, err = db.ExecContext(ctx, `UPDATE settings SET value=CASE key WHEN 'virtual_bundle_max_depth' THEN '3' ELSE 'true' END WHERE key IN ('virtual_bundle_groups_enabled','virtual_bundle_max_depth')`)
	require.NoError(t, err)
	routes := func(target int64) *[]service.BundleRoute {
		return &[]service.BundleRoute{{Capability: "chat", Endpoint: "responses", MatchType: "any", TargetID: target, Enabled: true}}
	}
	childName, parentName := "test child", "test parent"
	child, err := r.WriteBundle(ctx, 0, service.VirtualBundleWrite{Name: &childName, Routes: routes(leaf), PublishImmediately: true})
	require.NoError(t, err)
	parent, err := r.WriteBundle(ctx, 0, service.VirtualBundleWrite{Name: &parentName, Routes: routes(child.GroupID), PublishImmediately: true})
	require.NoError(t, err)
	graph, err := r.ReadBundleGraph(ctx, parent.GroupID, false)
	require.NoError(t, err)
	ep, ok := service.ClassifyBundleEndpoint("POST", "/v1/responses")
	require.True(t, ok)
	d, err := graph.Resolve(parent.GroupID, ep, "gpt-5", false, false, true, 0, nil)
	require.NoError(t, err)
	require.Equal(t, leaf, d.LeafGroupID)
	var user, key int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash) VALUES('bundle-test@example.invalid','test-placeholder') RETURNING id`).Scan(&user))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,key,name,group_id) VALUES($1,'sk-bundle-test','test',$2) RETURNING id`, user, parent.GroupID).Scan(&key))
	require.NoError(t, lockBundleFunding(ctx, db, key, d, false))
	assertBundleTeamFundingACL(t, db, user, d)
	_, err = db.ExecContext(ctx, `UPDATE settings SET value='2' WHERE key='virtual_bundle_max_depth'`)
	require.Error(t, err, "depth cannot shrink past a published ancestor path")
	assertBundleVideoAccounting(t, db, r, user)
	_, err = db.ExecContext(ctx, `INSERT INTO api_key_capability_scopes(api_key_id,allowed_capabilities) VALUES($1,'["video"]')`, key)
	require.Error(t, err)
	_, err = r.WriteBundle(ctx, child.GroupID, service.VirtualBundleWrite{ExpectedUpdatedAt: &child.UpdatedAt, Routes: routes(parent.GroupID)})
	require.ErrorIs(t, err, service.ErrBundleCycle)
	_, err = db.ExecContext(ctx, `UPDATE groups SET subscription_type='subscription' WHERE id=$1`, leaf)
	require.Error(t, err)
	_, err = r.SetBundleState(ctx, child.GroupID, "disabled")
	require.NoError(t, err)
	require.ErrorIs(t, lockBundleFunding(ctx, db, key, d, false), service.ErrBundleNoRoute)
	var cache string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT capabilities_cache::text FROM group_bundles WHERE group_id=$1`, parent.GroupID).Scan(&cache))
	require.Equal(t, "[]", cache)
	assertBundleBatchIsolation(t, db, user, key, parent.GroupID, leaf)
}

func assertBundleBatchIsolation(t *testing.T, db *sql.DB, user, key, entry, leaf int64) {
	t.Helper()
	ctx := t.Context()
	repo := newBatchImageRepositoryWithSQL(db)
	job, err := repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{BatchID: "batch_bundle_owner", UserID: user, APIKeyID: &key, EntryGroupID: &entry, ExecutionGroupID: &leaf, Model: "gpt-image-1", Provider: service.BatchImageProviderOpenAI, ImageSize: "1K", ItemCount: 1})
	require.NoError(t, err)
	require.Equal(t, &entry, job.EntryGroupID)
	require.Equal(t, &leaf, job.ExecutionGroupID)
	_, err = repo.GetBatchImageJobByBatchIDForOwner(ctx, user, key, job.BatchID)
	require.ErrorIs(t, err, service.ErrBatchImageJobNotFound)
	bundleCtx := service.WithBundleDecision(ctx, service.ResolvedBundleDecision{EntryGroupID: entry, LeafGroupID: leaf})
	found, err := repo.GetBatchImageJobByBatchIDForOwner(bundleCtx, user, key, job.BatchID)
	require.NoError(t, err)
	require.Equal(t, job.ID, found.ID)
	_, err = repo.GetBatchImageJobByBatchIDForOwner(bundleCtx, user, key+1, job.BatchID)
	require.ErrorIs(t, err, service.ErrBatchImageJobNotFound)
	_, err = repo.CreateBatchImageJob(ctx, service.CreateBatchImageJobParams{BatchID: "batch_bundle_revoked", UserID: user, APIKeyID: &key, EntryGroupID: &entry, ExecutionGroupID: &leaf, Model: "gpt-image-2", Provider: service.BatchImageProviderOpenAI, ImageSize: "1K", ItemCount: 1})
	require.NoError(t, err)
	routes, err := newAPIKeyRepositoryWithSQL(nil, db).BundleBatchJobRoutes(ctx, user, key, entry)
	require.NoError(t, err)
	require.ElementsMatch(t, []service.BundleBatchJobRoute{{LeafGroupID: leaf, Model: "gpt-image-1"}, {LeafGroupID: leaf, Model: "gpt-image-2"}}, routes)
	listCtx := service.WithBundleBatchJobListing(ctx, service.BundleBatchJobListing{EntryGroupID: entry, Routes: []service.BundleBatchJobRoute{{LeafGroupID: leaf, Model: job.Model}}})
	listed, err := repo.ListBatchImageJobsForOwner(listCtx, user, key, service.BatchImageJobFilter{Limit: 1})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, job.ID, listed[0].ID)
}

func assertBundleVideoAccounting(t *testing.T, db *sql.DB, r *apiKeyRepository, user int64) {
	t.Helper()
	ctx := t.Context()
	var account, key, leaf int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO groups(name,platform,subscription_type,models_list_config) VALUES('bundle H3 leaf','openai','standard',jsonb_build_object('enabled',true,'models',jsonb_build_array($1::text))) RETURNING id`, service.GoodPutH3Model).Scan(&leaf))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO accounts(name,platform,type) VALUES('bundle video account','openai','apikey') RETURNING id`).Scan(&account))
	_, err := db.ExecContext(ctx, `UPDATE users SET balance=2 WHERE id=$1`, user)
	require.NoError(t, err)
	name := "video bundle"
	routes := []service.BundleRoute{{Capability: "video", Endpoint: "videos", MatchType: "any", TargetID: leaf, Enabled: true}}
	bundle, err := r.WriteBundle(ctx, 0, service.VirtualBundleWrite{Name: &name, Routes: &routes, PublishImmediately: true})
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,key,name,group_id,quota) VALUES($1,'sk-bundle-video-test','test',$2,1.5) RETURNING id`, user, bundle.GroupID).Scan(&key))
	g, err := r.ReadBundleGraph(ctx, bundle.GroupID, false)
	require.NoError(t, err)
	ep, ok := service.ClassifyBundleEndpoint("POST", "/v1/videos")
	require.True(t, ok)
	d, err := g.Resolve(bundle.GroupID, ep, service.GoodPutH3Model, false, false, false, 0, nil)
	require.NoError(t, err)
	require.Equal(t, leaf, d.LeafGroupID)
	bctx := service.WithBundleDecision(ctx, d)
	ledger := &usageBillingRepository{db: db}
	job := service.DurableVideoJob{ID: uuid.NewString(), UserID: user, APIKeyID: key, GroupID: leaf, AccountID: account, Model: d.Model, HoldAmount: .75, ReferenceAmount: .75, Seconds: 5, Currency: "USD", Multiplier: 1}
	require.NoError(t, ledger.ReserveVideoJob(bctx, job, true))
	public := "gpv_" + uuid.NewString()
	require.NoError(t, ledger.AttachVideoReceipt(ctx, job.ID, public, "native"))
	got, err := ledger.FindVideoJob(ctx, public, user, key, leaf)
	require.NoError(t, err)
	require.Nil(t, got)
	got, err = ledger.FindVideoJob(bctx, public, user, key, leaf)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, &bundle.GroupID, got.EntryGroupID)
	applied, err := ledger.CompleteGoodPutVideoJob(ctx, job.ID, 5)
	require.NoError(t, err)
	require.True(t, applied)
	var loggedEntry, loggedLeaf int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT entry_group_id,group_id FROM usage_logs WHERE api_key_id=$1`, key).Scan(&loggedEntry, &loggedLeaf))
	require.Equal(t, bundle.GroupID, loggedEntry)
	require.Equal(t, leaf, loggedLeaf)
}

func assertBundleTeamFundingACL(t *testing.T, db *sql.DB, owner int64, d service.ResolvedBundleDecision) {
	t.Helper()
	ctx := t.Context()
	var principal, team, key int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO users(email,password_hash) VALUES($1,'!TEAM_PRINCIPAL_NO_LOGIN!') RETURNING id`, "team-principal-"+uuid.NewString()+service.TeamPrincipalEmailDomain).Scan(&principal))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO teams(slug,name,owner_user_id,principal_user_id,allowed_group_ids) VALUES('bundle-test','Bundle',$1,$2,jsonb_build_array($3::bigint)) RETURNING id`, owner, principal, d.EntryGroupID).Scan(&team))
	_, err := db.ExecContext(ctx, `INSERT INTO team_principals(user_id,team_id) VALUES($1,$2)`, principal, team)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO api_keys(user_id,key,name,group_id) VALUES($1,$2,'bundle member',$3) RETURNING id`, principal, "sk-team-"+uuid.NewString(), d.EntryGroupID).Scan(&key))
	_, err = db.ExecContext(ctx, `INSERT INTO team_members(team_id,user_id,role) VALUES($1,$2,'owner')`, team, owner)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO team_api_key_bindings(api_key_id,team_id,member_user_id,created_by_user_id) VALUES($1,$2,$3,$3)`, key, team, owner)
	require.NoError(t, err)
	require.NoError(t, lockBundleFunding(ctx, db, key, d, true))
	_, err = db.ExecContext(ctx, `UPDATE team_members SET allowed_models='["gpt-other"]' WHERE team_id=$1 AND user_id=$2`, team, owner)
	require.NoError(t, err)
	require.ErrorIs(t, lockBundleFunding(ctx, db, key, d, true), service.ErrBundleNoRoute)
}

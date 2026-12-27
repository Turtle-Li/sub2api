package service

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func TestDispatchMediaPricePermission(t *testing.T) {
	d, mock, _ := mediaTestRuntime(t)
	for _, tc := range []struct {
		op, permission, execution, reason string
		full, mixed                       bool
	}{
		{"apply", "dispatch.apply.video", "l2_approved", "FORBIDDEN", false, false},
		{"apply", "dispatch.apply.llm_observe", "l2_approved", "FORBIDDEN", false, false},
		{"apply", "dispatch.apply.media_price", "l2_approved", "FORBIDDEN", true, false},
		{"apply", "dispatch.apply.media_price", "l1", "FORBIDDEN", false, false},
		{"apply", "dispatch.apply.media_price", "l2_approved", "FORBIDDEN", false, true},
		{"rollback", "dispatch.apply.media_price", "l2_approved", "INVALID_REQUEST", false, false},
	} {
		expectDispatchIdentity(mock, seedRevision, 2)
		ctx := adminaccess.WithPrincipal(t.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{FullAccess: tc.full, GlobalPermissions: []string{tc.permission}}})
		b := dispatchApply{Key: "media", Site: "site", Domain: "media.price", Execution: tc.execution, MediaPrice: &dispatchMediaPrice{}}
		if tc.mixed {
			b.Video = &dispatchVideo{}
		}
		_, err := d.Execute(ctx, tc.op, nil, mediaJSON(t, b))
		require.EqualError(t, err, tc.reason)
	}
}

type mediaTestSettings struct {
	SettingRepository
	rate string
}

func (s *mediaTestSettings) GetValue(_ context.Context, key string) (string, error) {
	if key == SettingKeyPricingCurrencySettings {
		return s.rate, nil
	}
	return "", ErrSettingNotFound
}

type mediaTestCache struct {
	APIKeyAuthCacheInvalidator
	ids []int64
}

func (c *mediaTestCache) InvalidateAuthCacheByGroupID(_ context.Context, id int64) {
	c.ids = append(c.ids, id)
}

func mediaTestRuntime(t *testing.T) (*DispatchRuntime, sqlmock.Sqlmock, *mediaTestCache) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, mock.ExpectationsWereMet()); _ = db.Close() })
	settings := &SettingService{settingRepo: &mediaTestSettings{rate: `{"settlement_currency":"USD","usd_to_cny_rate":7}`}}
	cache := &mediaTestCache{}
	return NewDispatchRuntime(db, nil, settings, &MediaPublishService{settingService: settings, authCache: cache}), mock, cache
}

func mediaJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return raw
}

func mediaTestSeed(t *testing.T, mock sqlmock.Sqlmock) {
	t.Helper()
	mock.ExpectQuery("SELECT payload,sha256").WithArgs(seedRevision).WillReturnRows(sqlmock.NewRows([]string{"payload", "hash", "cap"}).AddRow(mediaJSON(t, compiledSeed.payload), ccHash(compiledSeed.payload), compiledSeed.payload.RequiredCapability))
}

func mediaTestProcess(mock sqlmock.Sqlmock) {
	mock.ExpectQuery("SELECT process_id,slot").WillReturnRows(sqlmock.NewRows([]string{"id", "slot", "version", "capability", "last"}).AddRow("worker", "worker", "v2", RegistryCapability, time.Now()))
}

func mediaTestRows(t *testing.T, groups ...dispatchMediaGroup) *sqlmock.Rows {
	t.Helper()
	rows := sqlmock.NewRows([]string{"id", "name", "managed", "revision", "rate", "image_independent", "image_rate", "video_independent", "video_rate", "min_rate", "allow", "cards", "prices"})
	for _, g := range groups {
		rows.AddRow(g.ID, "media", g.Managed, g.Revision, g.Rate, g.ImageIndependent, g.ImageRate, g.VideoIndependent, g.VideoRate, g.MinRate, mediaJSON(t, GroupModelAllowlist{Enabled: true, Models: g.AllowModels}), mediaJSON(t, g.pricing), mediaJSON(t, g.Prices))
	}
	return rows
}

const mediaSelect = `SELECT g.id,g.name,g.dispatch_managed,g.pricing_revision.*LEAST.*user_group_rate_multipliers.*g.deleted_at IS NULL.*g.platform='openai'.*g.status='active'.*g.subscription_type='standard'`
const mediaByID = mediaSelect + `.*g.id=ANY.*ORDER BY g.id`

func mediaFixture(model, storage string) (dispatchProposal, dispatchMediaGroup, dispatchMediaGroup) {
	g := dispatchMediaGroup{dispatchMediaGroupView: dispatchMediaGroupView{ID: 50, Revision: 12, Rate: 1, MinRate: .8, ImageIndependent: true, ImageRate: 1, VideoIndependent: true, VideoRate: .91, AllowModels: []string{model}}}
	u := dispatchMediaPriceUpdate{Group: 50, Expected: 12, TargetStorage: storage, Currency: "CNY"}
	m := &dispatchMediaPrice{ModelID: model, Provider: "kie", UpstreamCurrency: "USD", UpstreamCosts: map[string]float64{"default": .01}}
	after := g
	after.Revision++
	old, price := .10, .30
	card := ChannelModelPricing{Models: []string{model}, Currency: "CNY", Platform: PlatformOpenAI, ManagedBy: "manual", BillingMode: BillingModeImage, PerRequestPrice: &old}
	switch model {
	case KieSeedream55Model:
		card.Models = append(card.Models, "unrelated-image")
		card.Intervals = []PricingInterval{{TierLabel: "1K", PerRequestPrice: &old}, {TierLabel: "2K", PerRequestPrice: &old, SortOrder: 1}}
		m.UpstreamCosts = map[string]float64{"1k": .02, "2K": .03}
		u.Tiers = map[string]float64{"1K": .182, "2K": .273}
		other := card.Clone()
		other.Models = []string{"unrelated-image"}
		after.pricing = []ChannelModelPricing{other}
	case "suno-v6":
		card.BillingMode, card.Currency, u.Currency = BillingModePerRequest, "USD", "USD"
		m.UpstreamCurrency, m.UpstreamCosts = "CNY", map[string]float64{"DEFAULT": 1.26}
		u.PerRequestPrice = &price
	case GoodPutWanVideoModel:
		m.Provider = "goodput"
		card.BillingMode = BillingModeVideo
		u.Tiers = map[string]float64{"720p": .6}
	}
	if storage == mediaVideoStorage {
		u.Currency = "USD"
		g.Prices = map[string]map[string]float64{model: {"480p": .3, "720p": .5}, "unrelated-video": {"720p": 1}}
		after.Prices = map[string]map[string]float64{model: {"480p": .3, "720p": .6}, "unrelated-video": {"720p": 1}}
		u.ExpectedCardHash = ccHash(g.Prices[model])
	} else {
		g.pricing = []ChannelModelPricing{card}
		u.ExpectedCardHash, u.BillingMode = ccHash(card), string(card.BillingMode)
		next := card.Clone()
		next.Models, next.PricingRevision = []string{model}, 13
		switch model {
		case KieSeedream55Model:
			one, two := .182, .273
			next.Intervals[0].PerRequestPrice, next.Intervals[1].PerRequestPrice = &one, &two
		case "suno-v6":
			next.PerRequestPrice = &price
		case GoodPutWanVideoModel:
			v := .6
			next.Intervals = []PricingInterval{{TierLabel: "720p", PerRequestPrice: &v}}
		}
		after.pricing = append(after.pricing, next)
	}
	m.Updates = []dispatchMediaPriceUpdate{u}
	return dispatchProposal{Domain: "media.price", Proposal: "proposal", Site: "site", Action: "update_media_price", Requested: "l2", Required: 1, MediaPrice: m}, g, after
}

func TestDispatchMediaPriceCatalog(t *testing.T) {
	d, mock, _ := mediaTestRuntime(t)
	mediaTestProcess(mock)
	capabilities, err := d.Execute(t.Context(), "capabilities", nil, nil)
	require.NoError(t, err)
	capMap, ok := capabilities.(dispatchMap)
	require.True(t, ok)
	require.Equal(t, dispatchMap{"l1_allowed": false, "mode": "l2_only"}, capMap["media_price"])
	_, g, _ := mediaFixture(KieSeedream55Model, mediaCardStorage)
	_, video, _ := mediaFixture(GoodPutWanVideoModel, mediaVideoStorage)
	g.Prices = video.Prices
	g.VideoIndependent = false
	g.AllowModels = nil
	extra := dispatchMediaGroup{dispatchMediaGroupView: dispatchMediaGroupView{ID: 12, AllowModels: []string{GoodPutH3FastModel}}}
	expectDispatchIdentity(mock, seedRevision, 2)
	mediaTestSeed(t, mock)
	mock.ExpectQuery("SELECT g.id,g.name.*g.dispatch_canary").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(mediaSelect + " ORDER BY g.id").WillReturnRows(mediaTestRows(t, g, extra, dispatchMediaGroup{}))
	got, err := d.Execute(t.Context(), "catalog", nil, nil)
	require.NoError(t, err)
	cat, ok := got.(dispatchMap)
	require.True(t, ok)
	require.Equal(t, 7., cat["usd_to_cny_rate"])
	views, ok := cat["media_groups"].([]dispatchMediaGroupView)
	require.True(t, ok)
	require.Len(t, views, 2)
	require.Equal(t, int64(12), views[0].ID)
	v := views[1]
	require.Equal(t, []float64{.8, 1, .8}, []float64{v.MinRate, v.MinImage, v.MinVideo})
	require.Len(t, v.Cards, 1)
	require.Equal(t, ccHash(g.pricing[0]), v.Cards[0]["card_hash"])
	require.Equal(t, map[string]float64{"1K": .1, "2K": .1}, v.Cards[0]["tiers"])
	require.Len(t, v.Prices, 1)
	require.Equal(t, g.Prices[GoodPutWanVideoModel], v.Prices[GoodPutWanVideoModel])
	require.Equal(t, ccHash(g.Prices[GoodPutWanVideoModel]), v.Hashes[GoodPutWanVideoModel])
}

func TestDispatchMediaPriceGuards(t *testing.T) {
	d, mock, _ := mediaTestRuntime(t)
	for _, tc := range []struct{ name, reason string }{
		{"l1", "APPROVAL_REQUIRED"}, {"margin", "margin_floor_breached"}, {"missing", "missing_upstream_cost"},
		{"locked", "price_card_locked"}, {"currency", "price_card_mismatch"}, {"revision", "REVISION_CONFLICT"},
		{"hash", "REVISION_CONFLICT"}, {"empty hash", "REVISION_CONFLICT"}, {"card missing", "REVISION_CONFLICT"},
		{"group missing", "group_not_found"}, {"factor", "invalid_effective_factor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, g, _ := mediaFixture("suno-v6", mediaCardStorage)
			u := &b.MediaPrice.Updates[0]
			switch tc.name {
			case "l1":
				b.Requested = "l1"
			case "margin":
				*u.PerRequestPrice = math.Nextafter(.2925, 0) // 1.26 / 7 * 1.30 / .8
			case "missing":
				b.MediaPrice.UpstreamCosts = map[string]float64{"1K": 1}
			case "locked":
				until := time.Now().Add(time.Hour)
				g.pricing[0].LockedUntil = &until
				u.ExpectedCardHash = ccHash(g.pricing[0])
			case "currency":
				u.Currency = "CNY"
			case "revision":
				g.Revision++
			case "hash":
				u.ExpectedCardHash = "stale"
			case "empty hash":
				u.ExpectedCardHash = ""
			case "card missing":
				g.pricing[0].Models = []string{"suno-*"}
			case "group missing":
				g.ID = 111
			case "factor":
				g.MinRate = 0
			}
			mediaTestProcess(mock)
			mock.ExpectQuery(mediaByID + "$").WithArgs("{50}").WillReturnRows(mediaTestRows(t, g))
			p, _, err := d.publish.dispatchPlan(t.Context(), d.db, dispatchIdentity{Site: "site", Writes: true}, compiledSeed, b, nil)
			require.NoError(t, err)
			require.False(t, p.Dry || p.Eligible)
			require.Contains(t, p.Blockers, tc.reason)
		})
	}
	for _, name := range []string{"provider", "unknown", "action", "mixed", "duplicate", "empty", "oversize", "nan", "infinite", "negative", "zero", "price cap", "storage", "currency", "mode", "ambiguous cost", "video tier case", "video tier unknown"} {
		t.Run(name, func(t *testing.T) {
			b, _, _ := mediaFixture(KieSeedream55Model, mediaCardStorage)
			if name == "video tier case" || name == "video tier unknown" {
				b, _, _ = mediaFixture(GoodPutWanVideoModel, mediaVideoStorage)
			}
			m, u := b.MediaPrice, &b.MediaPrice.Updates[0]
			switch name {
			case "provider":
				m.Provider = "goodput"
			case "unknown":
				m.ModelID = "minimax-h3"
			case "action":
				b.Action = "upsert_model"
			case "mixed":
				b.LLM = &dispatchLLM{}
			case "duplicate":
				m.Updates = append(m.Updates, *u)
			case "empty":
				m.Updates = nil
			case "oversize":
				m.Updates = make([]dispatchMediaPriceUpdate, 65)
			case "nan":
				m.UpstreamCosts["1k"] = math.NaN()
			case "infinite":
				u.Tiers["2K"] = math.Inf(1)
			case "negative":
				m.UpstreamCosts["1k"] = -1
			case "zero":
				u.Tiers["2K"] = 0
			case "price cap":
				u.Tiers["2K"] = 10000.01
			case "storage":
				u.TargetStorage = mediaVideoStorage
			case "currency":
				u.Currency = "USD"
			case "mode":
				u.BillingMode = "video"
			case "ambiguous cost":
				m.UpstreamCosts["1K"] = 2
			case "video tier case":
				u.Tiers = map[string]float64{"720P": 1}
			case "video tier unknown":
				u.Tiers = map[string]float64{"2k": 1}
			}
			var p dispatchPlan
			require.EqualError(t, p.checkMediaPrice(t.Context(), d.db, d.settings, b), "INVALID_REQUEST")
		})
	}
}

func TestDispatchMediaPriceMultiGroupAndApproval(t *testing.T) {
	d, mock, _ := mediaTestRuntime(t)
	b, g, _ := mediaFixture("suno-v6", mediaCardStorage)
	other := g
	other.ID, other.MinRate = 9, .78
	u := b.MediaPrice.Updates[0]
	u.Group = other.ID
	b.MediaPrice.Updates = append(b.MediaPrice.Updates, u)
	mediaTestProcess(mock)
	mock.ExpectQuery(mediaByID + "$").WithArgs("{9,50}").WillReturnRows(mediaTestRows(t, other, g))
	i := dispatchIdentity{Site: "site", Writes: true, Revision: seedRevision, Version: 2}
	p, _, err := d.publish.dispatchPlan(t.Context(), d.db, i, compiledSeed, b, nil)
	require.NoError(t, err)
	require.True(t, p.Dry) // .30 * .78 = 1.26 / 7 * 1.30, exactly
	require.Equal(t, .78, p.Factor)
	require.Equal(t, map[string]int64{"9:suno-v6": 12, "50:suno-v6": 12}, p.Revisions.Groups)
	p.ID, p.Hash, p.Expires = "plan", "digest", time.Now().Add(time.Minute)
	saved := savedDispatchPlan{Proposal: b, Plan: p}
	a := dispatchApply{Domain: b.Domain, Proposal: b.Proposal, Expected: p.Revisions, PlanID: p.ID, PlanHash: p.Hash, Execution: "l2_approved", MediaPrice: b.MediaPrice}
	require.EqualError(t, checkApply(a, i, saved, p), "APPROVAL_REQUIRED")
	a.Approval = dispatchApproval{Channel: "feishu", Approver: "admin", Action: "approve", At: time.Now()}
	require.NoError(t, checkApply(a, i, saved, p))
	a.Execution = "l1"
	require.EqualError(t, checkApply(a, i, saved, p), "APPROVAL_REQUIRED")
	a.Execution = "l2_approved"
	changed := *b.MediaPrice
	changed.UpstreamCosts = map[string]float64{"default": .01}
	a.MediaPrice = &changed
	require.EqualError(t, checkApply(a, i, saved, p), "PLAN_MISMATCH")
}

func TestDispatchMediaPricePlanApplyReadback(t *testing.T) {
	for _, tc := range []struct {
		model, storage, scenario string
		factor                   float64
	}{
		{KieSeedream55Model, mediaCardStorage, "shared", 1},
		{"suno-v6", mediaCardStorage, "request", .8},
		{GoodPutWanVideoModel, mediaCardStorage, "card", .91},
		{GoodPutWanVideoModel, mediaVideoStorage, "tiers", .91},
		{KieSeedream55Model, mediaCardStorage, "restore", 1},
		{GoodPutWanVideoModel, mediaVideoStorage, "concurrent", .91},
		{"suno-v6", mediaCardStorage, "lease", .8},
		{"suno-v6", mediaCardStorage, "drift", .8},
		{KieSeedream55Model, mediaCardStorage, "rate", 1},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			d, mock, cache := mediaTestRuntime(t)
			ctx := adminaccess.WithPrincipal(t.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{GlobalPermissions: []string{"dispatch.plan", "dispatch.apply.media_price"}}})
			b, g, after := mediaFixture(tc.model, tc.storage)
			expectDispatchIdentity(mock, seedRevision, 2)
			mediaTestSeed(t, mock)
			mediaTestProcess(mock)
			mock.ExpectQuery(mediaByID + "$").WithArgs("{50}").WillReturnRows(mediaTestRows(t, g))
			var saved string
			mock.ExpectExec("INSERT INTO dispatch_idempotency").WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), tierPolicyArg(func(v driver.Value) bool {
				s, ok := v.(string)
				if !ok {
					return false
				}
				saved = s
				return true
			})).WillReturnResult(sqlmock.NewResult(1, 1))
			got, err := d.Execute(ctx, "plan", nil, mediaJSON(t, b))
			require.NoError(t, err)
			plan, ok := got.(dispatchPlan)
			require.True(t, ok)
			require.True(t, plan.Dry, "%v", plan.Blockers)
			require.False(t, plan.Eligible)
			require.Equal(t, "L2", plan.Risk)
			require.Contains(t, plan.Denials, "media_price_requires_l2")
			require.Equal(t, tc.factor, plan.Factor)
			require.Equal(t, ccHash(b.MediaPrice), plan.SpecHash)
			require.Len(t, plan.Margin["primary_checks"], max(1, len(b.MediaPrice.Updates[0].Tiers)))
			require.Equal(t, int64(12), plan.Revisions.Groups["50:"+tc.model])
			a := dispatchApply{Domain: b.Domain, Site: b.Site, Proposal: b.Proposal, MediaPrice: b.MediaPrice, PlanID: plan.ID, PlanHash: plan.Hash, Expected: plan.Revisions, Key: "adjust", Holder: "leader", Fence: 7, Execution: "l2_approved", Approval: dispatchApproval{Channel: "feishu", At: time.Now().UTC(), Approver: "admin", Action: "approve"}}
			body := mediaJSON(t, a)
			expectDispatchIdentity(mock, seedRevision, 2)
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT pointer_version .*FOR UPDATE").WillReturnRows(sqlmock.NewRows([]string{"v"}).AddRow(2))
			mock.ExpectExec("SELECT key FROM settings").WillReturnResult(sqlmock.NewResult(0, 0))
			expectDispatchIdentity(mock, seedRevision, 2)
			mock.ExpectQuery("SELECT request_hash,response_json").WillReturnRows(sqlmock.NewRows([]string{"hash", "response"}))
			mediaTestSeed(t, mock)
			mock.ExpectQuery("SELECT response_json FROM dispatch_idempotency").WithArgs(plan.ID).WillReturnRows(sqlmock.NewRows([]string{"plan"}).AddRow(saved))
			mediaTestProcess(mock)
			if tc.scenario == "drift" {
				g.pricing[0].ManagedBy = "dispatch"
			}
			if tc.scenario == "rate" {
				st, ok := d.settings.settingRepo.(*mediaTestSettings)
				require.True(t, ok)
				st.rate = `{"settlement_currency":"USD","usd_to_cny_rate":7.01}`
			}
			mock.ExpectQuery(mediaByID + " FOR UPDATE OF g").WithArgs("{50}").WillReturnRows(mediaTestRows(t, g))
			if tc.scenario == "drift" || tc.scenario == "rate" {
				mock.ExpectRollback()
				_, err = d.Execute(ctx, "apply", nil, body)
				if tc.scenario == "drift" {
					require.EqualError(t, err, "REVISION_CONFLICT")
				} else {
					require.EqualError(t, err, "PLAN_BLOCKED")
				}
				return
			}
			oldData, newData := mediaJSON(t, g.pricing), mediaJSON(t, after.pricing)
			if tc.storage == mediaVideoStorage {
				oldData, newData = mediaJSON(t, g.Prices), mediaJSON(t, after.Prices)
			}
			write := func(revision int64, from, to []byte) {
				mock.ExpectExec("SELECT set_config").WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec("UPDATE groups SET "+tc.storage+"=.*pricing_revision=pricing_revision.*updated_at=now.*AND "+tc.storage+"=").WithArgs(string(to), 50, revision, string(from)).WillReturnResult(sqlmock.NewResult(0, 1))
				if tc.model == GoodPutWanVideoModel {
					mock.ExpectExec("INSERT INTO video_studio_price_directory").WithArgs("{50}").WillReturnResult(sqlmock.NewResult(0, 1))
				}
			}
			write(12, oldData, newData)
			var evidence string
			mock.ExpectExec("INSERT INTO dispatch_idempotency.*verification").WithArgs("write:adjust", "media.price:l2_approved", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), "", "site", tierPolicyArg(func(v driver.Value) bool {
				s, ok := v.(string)
				if !ok {
					return false
				}
				evidence = s
				return true
			})).WillReturnResult(sqlmock.NewResult(1, 1))
			mock.ExpectExec("LOCK TABLE dispatch_leases").WillReturnResult(sqlmock.NewResult(0, 0))
			mock.ExpectQuery("SELECT holder_id,fencing_token").WillReturnRows(sqlmock.NewRows([]string{"holder", "token", "valid"}).AddRow("leader", 7, tc.scenario != "lease"))
			if tc.scenario == "lease" {
				mock.ExpectRollback()
				_, err = d.Execute(ctx, "apply", nil, body)
				require.EqualError(t, err, "STALE_FENCING_TOKEN")
				require.Empty(t, cache.ids)
				return
			}
			mock.ExpectCommit()
			read := mock.ExpectQuery(mediaByID + "$").WithArgs("{50}")
			switch tc.scenario {
			case "restore", "concurrent":
				if tc.scenario == "restore" {
					read.WillReturnError(errors.New("readback unavailable"))
				} else {
					after.Prices[tc.model]["720p"] = 10 // manual change without a revision bump
					read.WillReturnRows(mediaTestRows(t, after))
				}
				mock.ExpectBegin()
				expectPublicationStatus(mock, publicationRolledBack)
				mock.ExpectQuery(mediaByID + " FOR UPDATE OF g").WithArgs("{50}").WillReturnRows(mediaTestRows(t, after))
				if tc.scenario == "restore" {
					write(13, newData, oldData)
					mock.ExpectCommit()
					_, err = d.Execute(ctx, "apply", nil, body)
					require.EqualError(t, err, "APPLY_VERIFY_ROLLBACK")
					require.Equal(t, []int64{50, 50}, cache.ids)
				} else {
					mock.ExpectRollback()
					expectPublicationStatus(mock, publicationRollbackFailed)
					_, err = d.Execute(ctx, "apply", nil, body)
					require.EqualError(t, err, "APPLY_ROLLBACK_FAILED")
					var dispatchErr *DispatchError
					require.ErrorAs(t, err, &dispatchErr)
					require.Equal(t, 500, dispatchErr.Status)
					require.Equal(t, []int64{50}, cache.ids)
				}
			default:
				read.WillReturnRows(mediaTestRows(t, after))
				expectPublicationStatus(mock, publicationVerified)
				got, err = d.Execute(ctx, "apply", nil, body)
				require.NoError(t, err)
				res, ok := got.(dispatchResult)
				require.True(t, ok)
				require.True(t, res.Verified && !res.Idempotent)
				require.Equal(t, int64(13), res.Groups["50:"+tc.model])
				require.Equal(t, []int64{50}, cache.ids)
				require.Contains(t, evidence, b.MediaPrice.Updates[0].ExpectedCardHash)
				mock.ExpectQuery("SELECT verification,domain").WillReturnRows(sqlmock.NewRows([]string{"verification", "domain"}).AddRow(evidence, "media.price:l2_approved"))
				mock.ExpectQuery(mediaByID + "$").WithArgs("{50}").WillReturnRows(mediaTestRows(t, after))
				ok, err := provePublication(ctx, d.db, "site", "write:adjust", res)
				require.NoError(t, err)
				require.True(t, ok)
			}
		})
	}
}

//go:build unit

package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func hybridWanFixture(t *testing.T) (*registrySnapshot, *APIKey, []VideoStudioCatalogueAccount) {
	t.Helper()
	k, a := ccTestCard(CCVideoModel)
	k.Group.ModelAllowlist.Models = []string{GoodPutWanVideoModel}
	k.Group.ModelPricing = nil
	k.Group.VideoModelPrices = map[string]map[string]float64{GoodPutWanVideoModel: {"480p": .3, "720p": .6, "1080p": 1.2}}
	m := ccModelSpec{ID: "wan-3.0", Family: "wan", ProtocolAdapter: "cc_wan_v1", HybridTargetModel: GoodPutWanVideoModel, Origin: CCVideoOrigin, Label: "万相", Status: "active", PricingMode: "per_second", MinSeconds: 5, DefaultSeconds: 5, MaxSeconds: 30, Resolutions: []string{"720p", "1080p"}, Ratios: []string{"16:9"}, SupportsMedia: true, SupportsFrames: true, FrameRefExclusive: true, MaxReferenceImages: 10, MaxReferenceAudios: 5, MaxReferenceVideos: 5, MaxPromptChars: 15000}
	sku := ccSKU{ID: "w3-c1", LogicalModel: m.ID, Material: "all", Resolution: "720p", UpstreamCost: 3.5, UpstreamUnit: "request", BillingGranularity: "per_request", Status: "active", MinSeconds: 5, MaxSeconds: 30, BaselineCostMin: 1, BaselineCostMax: 10, Ratios: m.Ratios}
	plus := sku
	plus.ID, plus.Resolution, plus.UpstreamCost = "w3-p-c1", "1080p", 4
	r, err := compileRegistry("hybrid", 1, VideoModelRegistryPayload{SchemaVersion: 1, RequiredCapability: 6, Models: []ccModelSpec{m}, SKUs: []ccSKU{sku, plus}})
	require.NoError(t, err)
	old := activeRegistry.Swap(r)
	resetCCVideoCatalogForTest(t)
	t.Cleanup(func() { activeRegistry.Store(old) })
	return r, k, a
}
func TestHybridWanRegistryAndTariffs(t *testing.T) {
	r, k, a := hybridWanFixture(t)
	m, ok := HybridCCBackingSpec(GoodPutWanVideoModel)
	require.True(t, ok)
	require.Equal(t, "wan-3.0", m.ID)
	require.False(t, IsCCVideoModel(GoodPutWanVideoModel))
	require.NotContains(t, studioCatalogue(), m.ID)
	payload := r.payload
	payload.RequiredCapability = 2
	require.Equal(t, 6, requiredRegistryCapability(payload))
	require.False(t, IsCCVideoServable(m.ID))
	b := dispatchProposal{Action: "upsert_model", Required: 6, Video: &dispatchVideo{Model: m, SKUs: r.payload.SKUs, Dry: true}}
	next, err := candidateRegistry(compiledSeed, b)
	require.NoError(t, err)
	require.Equal(t, 6, next.payload.RequiredCapability)
	b.Video.Updates = []dispatchUpdate{{Group: 23, Action: "add"}}
	_, err = candidateRegistry(compiledSeed, b)
	require.Error(t, err)
	a[0].Account.Credentials["cc_sku_policy"] = ccSKUPolicy{Mode: "registry_managed", Families: []string{"wan"}, Adapters: []string{"cc_wan_v1"}}
	require.True(t, r.allowsSKU(&a[0].Account, GoodPutWanVideoModel, "w3-c1"))
	a[0].Account.Credentials["cc_sku_policy"] = ccSKUPolicy{Mode: "registry_managed", Families: []string{"happywan"}}
	require.False(t, r.allowsSKU(&a[0].Account, GoodPutWanVideoModel, "w3-c1"))
	delete(a[0].Account.Credentials, "cc_sku_policy")
	bad := m
	bad.ID = "wan-3.1"
	p := r.payload
	p.Models = []ccModelSpec{m, bad}
	_, err = compileRegistry("dup", 2, p)
	require.ErrorContains(t, err, "duplicate hybrid target")
	bad.HybridTargetModel = CCVideoModel
	require.Error(t, validateCCSpec(bad))
	bad = m
	bad.ProtocolAdapter = "cc_happywan_v1"
	require.Error(t, validateCCSpec(bad))
	table := ccPriceTable(k.Group, GoodPutWanVideoModel, 1, a)
	for sec := 2; sec <= 30; sec++ {
		d, _ := table.quote(k, "1280x720", sec, false)
		require.Equal(t, sec >= 8, d.OK, "720p %d", sec)
		require.Equal(t, sec >= 5 && sec < 8, d.BlockedByMarginFloor, "floor %d", sec)
		if d.OK {
			require.Equal(t, m.ID, d.Plan.LogicalModel)
			require.Equal(t, "w3-c1", d.Plan.UpstreamModel)
			require.InDelta(t, .6*float64(sec), d.Plan.FinalAmount, 1e-8)
		}
		d, _ = table.quote(k, "1920x1080", sec, true)
		require.Equal(t, sec >= 5, d.OK, "1080p %d", sec)
		d, _ = table.quote(k, "832x480", sec, false)
		require.False(t, d.OK)
	}
	m.Status = "canary"
	r.models[m.ID] = m
	d, _ := ccPriceTable(k.Group, m.ID, 1, a).quote(k, "1280x720", 8, false)
	require.False(t, d.OK)
	k.Group.DispatchCanary = true
	d, _ = ccPriceTable(k.Group, m.ID, 1, a).quote(k, "1280x720", 8, false)
	require.True(t, d.OK)
	a[0].Account.Credentials["model_mapping"] = map[string]any{"unknown": "unknown"}
	d, _ = ccPriceTable(k.Group, m.ID, 1, a).quote(k, "1280x720", 8, false)
	require.False(t, d.OK)
}
func TestDispatchHybridWanWindows(t *testing.T) {
	r, k, _ := hybridWanFixture(t)
	m := r.payload.Models[0]
	for _, factor := range []float64{1, .1} {
		p := dispatchPlan{Margin: dispatchMap{}, Dry: true}
		p.auditDispatchTariff(r, m, r.payload.SKUs, k.Group.VideoModelPrices[m.HybridTargetModel], factor)
		windows := p.Margin["fallback_windows"].([]dispatchMap)
		require.Len(t, windows, 2)
		require.Equal(t, factor < 1, windows[0]["always_blocked"])
		if factor == 1 {
			require.Empty(t, p.Blockers)
			require.Equal(t, 8, windows[0]["min_profitable_seconds"])
			require.Equal(t, 5, windows[1]["min_profitable_seconds"])
		} else {
			require.NotEmpty(t, p.Blockers)
		}
	}
}
func TestCCVideoHybridWanSubmission(t *testing.T) {
	for _, lost := range []bool{false, true} {
		_, k, a := hybridWanFixture(t)
		posts := 0
		gw := ccTestGateway(&ccTestLedger{}, goodPutReconcileTransport{call: func(req *http.Request, id int64) (*http.Response, error) {
			posts++
			require.Equal(t, http.MethodPost, req.Method)
			raw, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.Contains(t, string(raw), `"model":"w3-c1"`)
			if lost {
				return nil, io.ErrUnexpectedEOF
			}
			return ccTestHTTP(`{"status":"RUNNING","task_id":"native"}`), nil
		}})
		gw.cfg.Gateway.GoodPutVideoWanEnabled = true
		gw.cfg.Gateway.GoodPutVideoWanGroupID = 23
		ctx := WithVideoStudioSubmission(t.Context(), "job", 4.8, PricingCurrencyCNY)
		req := &CCVideoRequest{Prompt: "waves", Model: GoodPutWanVideoModel, Size: "1280x720", Seconds: 8}
		require.False(t, gw.PrepareHybridCC(ctx, k, req, 4.9, PricingCurrencyCNY))
		require.True(t, gw.PrepareHybridCC(ctx, k, req, 4.8, PricingCurrencyCNY))
		job, err := gw.SubmitCCVideoJob(ctx, k, req)
		require.NoError(t, err)
		require.Equal(t, 1, posts)
		require.NotNil(t, job)
		require.Equal(t, GoodPutWanVideoModel, job.Model)
		require.Equal(t, "wan-3.0", job.CCPlan.LogicalModel)
		require.True(t, ValidCCReservation(*job, k.Group, 1, a))
		require.False(t, CCRejectedBeforeSend(job, errCCNotSent))
		if lost {
			require.Equal(t, "review", job.State)
		}
	}
	require.True(t, CCRejectedBeforeSend(nil, errCCNotSent))
	require.False(t, CCRejectedBeforeSend(nil, errors.Join(errCCNotSent, errCCUnconfirmed)))
	require.False(t, CCRejectedBeforeSend(nil, io.ErrUnexpectedEOF))
}
func TestGoodPutFailureDiagnostics(t *testing.T) {
	for _, raw := range []string{`"error":{"code":"bad_input","message":"invalid host.example.net 192.168.0.1 https://test.invalid/x data:video/mp4;base64,abcd prompt=private"}`, `"error":"invalid token=private"`, `"detail":"invalid secret=private"`, `"reason":"invalid bearer private"`, `"message":"invalid api_key=private"`} {
		task, err := decodeGoodPutVideoTask(strings.NewReader(`{"id":"video_abc","status":"failed",`+raw+`}`), "")
		require.NoError(t, err)
		require.Contains(t, task.FailureMessage(), "invalid")
		if strings.Contains(raw, "bad_input") {
			require.Equal(t, "bad_input", task.FailureCode())
		}
		for _, s := range []string{"private", "example.net", "192.168", "https://", "abcd"} {
			require.NotContains(t, task.FailureDetail(), s)
		}
		public, err := json.Marshal(task.Public(GoodPutWan27R2VModel, 0))
		require.NoError(t, err)
		require.Contains(t, string(public), VideoFailedMessage)
		require.NotContains(t, string(public), "invalid")
	}
	task, err := decodeGoodPutVideoTask(strings.NewReader(`{"id":"video_abc","status":"failed","error":{"code":"`+strings.Repeat("a", 80)+`","message":"`+strings.Repeat("错", 250)+`"}}`), "")
	require.NoError(t, err)
	require.Len(t, task.FailureCode(), 64)
	require.Len(t, []rune(task.FailureDetail()), 200)
}
func TestGoodPutWan27VideoLimitAndQuotes(t *testing.T) {
	id := GoodPutWan27R2VModel
	require.NoError(t, ValidateGoodPutVideoIntent(id, "1280x720", 15, true))
	require.ErrorContains(t, ValidateGoodPutVideoIntentWithMedia(id, "1280x720", 11, true, true), "10 秒")
	req := goodPutVideoPayload{Model: id, Prompt: "waves", Size: "1280x720", Seconds: "11", Media: []goodPutVideoMedia{{Type: "reference_video", URL: "https://example.com/a.mp4"}}}
	_, err := parseGoodPutWanVideo(req)
	require.ErrorContains(t, err, "from 2 to 10")
	req.Seconds = "10"
	_, err = parseGoodPutWanVideo(req)
	require.NoError(t, err)
	orig := VideoStudioModel{ID: id, MaxSeconds: 15, Quotes: map[int]float64{10: 6, 15: 9}, SizeQuotes: map[string]map[int]float64{"1280x720": {10: 6, 15: 9}}}
	v := orig.ForReferenceVideo(true)
	require.Equal(t, 10, v.MaxSeconds)
	require.NotContains(t, v.Quotes, 15)
	require.NotContains(t, v.SizeQuotes["1280x720"], 15)
	require.Contains(t, orig.Quotes, 15)
	require.Contains(t, orig.SizeQuotes["1280x720"], 15)
}
func TestGoodPutWan27InputStage(t *testing.T) {
	ctx := t.Context()
	uri := func(typ, raw string) string {
		return "data:video/" + typ + ";base64," + base64.StdEncoding.EncodeToString([]byte(raw))
	}
	for typ, data := range map[string]string{"mp4": "0000ftypisomtestvideo", "quicktime": "0000ftypqt  testvideo", "webm": "\x1a\x45\xdf\xa3testvideo"} {
		var st goodPutInputStage
		store := &ccMemoryStore{}
		url, err := st.upload(ctx, store, "private", 2, uri(typ, data))
		require.NoError(t, err)
		require.Contains(t, url, "https://cos.example.org/private/goodput-inputs/"+st.id+"/2?")
		st.cleanup(ctx)
		require.Equal(t, store.puts, store.deleted)
	}
	var st goodPutInputStage
	var ge *GoodPutVideoError
	video := uri("mp4", "0000ftypisomtestvideo")
	_, err := st.upload(ctx, nil, "", 0, video)
	require.ErrorAs(t, err, &ge)
	require.Equal(t, 422, ge.Status)
	require.True(t, ge.submissionRejected)
	store := &ccMemoryStore{failSign: true}
	_, err = st.upload(ctx, store, "private", 0, uri("mp4", "bad"))
	require.Error(t, err)
	require.Empty(t, store.puts)
	_, err = st.upload(ctx, store, "private", 0, video)
	require.ErrorAs(t, err, &ge)
	require.Equal(t, 503, ge.Status)
	require.True(t, ge.submissionRejected)
	st.cleanup(ctx)
	require.Equal(t, store.puts, store.deleted)
}

func TestCCVideoHybridUnitEvidence(t *testing.T) {
	hybridWanFixture(t)
	snapshot, err := parseCCVideoPricingResponse(strings.NewReader(`{"success":true,"group_ratio":{"default":1},"data":[
 {"model_name":"w3-c1","model_price":3.5,"enable_groups":["default"],"per_second_billing":false},
 {"model_name":"w3-p-c1","model_price":4,"enable_groups":["default"],"description":"1080p 5-30s"},
 {"model_name":"cc-wan3-480","model_price":1,"enable_groups":["default"],"upstream_unit":"second","per_second_billing":false},
 {"model_name":"w3-c2","model_price":3.5,"enable_groups":["default"],"billing_granularity":"per_request"}] }`))
	require.NoError(t, err)
	require.Contains(t, snapshot.Models, "w3-c1")
	require.True(t, snapshot.Conflicts["w3-p-c1"])
	require.True(t, snapshot.Conflicts["cc-wan3-480"])
	require.Contains(t, snapshot.Discovered, "w3-c2")
}

type wanStageLedger struct {
	*goodPutReconcileStore
	detail string
}

func (l *wanStageLedger) ReserveVideoJob(_ context.Context, j DurableVideoJob, _ bool) error {
	l.job = &j
	return nil
}
func (l *wanStageLedger) AttachVideoReceipt(_ context.Context, id, public, native string) error {
	l.job.PublicID = public
	l.job.NativeID = native
	return nil
}
func (l *wanStageLedger) FinishVideoJob(ctx context.Context, id, state string) (bool, error) {
	l.detail = GoodPutFailureDetail(ctx)
	return l.goodPutReconcileStore.FinishVideoJob(ctx, id, state)
}

func TestGoodPutWan27SubmissionLifecycle(t *testing.T) {
	const catalog = `{"models":[{"public_model":"wan/wan2.7-r2v","price":{"mode":"meter","currency":"CNY","per_video_second_tiers":{"720p":"0.60","1080p":"1.00"},"meter_prices":[{"meter":"video_seconds_720p","unit":"second","price_per_unit":"0.60"},{"meter":"video_seconds_1080p","unit":"second","price_per_unit":"1.00"}]}}]}`
	const inline = "data:video/mp4;base64,MDAwMGZ0eXBpc29tdGVzdA=="
	for _, outcome := range []string{"accepted", "rejected", "unconfirmed", "unavailable", "sign_error"} {
		t.Run(outcome, func(t *testing.T) {
			k, _ := ccTestCard(CCVideoModel)
			id := GoodPutWan27R2VModel
			k.Group.ModelPricing = nil
			k.Group.ModelAllowlist.Models = []string{id}
			k.Group.VideoModelPrices = map[string]map[string]float64{id: {"720p": .6, "1080p": 1}}
			acc := ccTestAccount()
			acc.Credentials = map[string]any{"api_key": "dummy", "base_url": goodPutVideoOrigin + "/v1", "model_mapping": map[string]any{id: id}}
			ledger := &wanStageLedger{goodPutReconcileStore: &goodPutReconcileStore{}}
			obj := &ccMemoryStore{failSign: outcome == "sign_error"}
			posts := 0
			gw := ccTestGateway(&ccTestLedger{}, goodPutReconcileTransport{call: func(req *http.Request, account int64) (*http.Response, error) {
				if req.Method == http.MethodGet {
					if req.URL.String() == goodPutVideoCatalogURL {
						return ccTestHTTP(catalog), nil
					}
					return ccTestHTTP(`{"id":"video_test","status":"failed","error":{"code":"format","message":"invalid https://example.org/private prompt=private"}}`), nil
				}
				posts++
				raw, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.NotContains(t, string(raw), "data:video")
				require.Contains(t, string(raw), "/goodput-inputs/")
				if outcome == "unconfirmed" {
					return nil, io.ErrUnexpectedEOF
				}
				resp := ccTestHTTP(`{"id":"video_test","status":"queued"}`)
				if outcome == "rejected" {
					resp.StatusCode = 400
				}
				return resp, nil
			}})
			gw.cfg.Gateway.GoodPutVideoWanEnabled = true
			gw.cfg.Gateway.GoodPutVideoWanGroupID = 23
			gw.usageBillingRepo = ledger
			gw.billingService = &BillingService{}
			gw.accountRepo = &openAIRecordUsageAccountRepoStub{account: acc}
			if outcome != "unavailable" {
				gw.SetMediaCloud(NewMediaCloudService(&fakeMediaCloudStore{}, obj, nil, gw.cfg))
			}
			req, err := ParseGoodPutVideoRequest("application/json", []byte(`{"model":"wan/wan2.7-r2v","prompt":"waves","seconds":5,"size":"1280x720","media":[{"type":"reference_video","url":"`+inline+`"}]}`))
			require.NoError(t, err)
			_, err = gw.SubmitGoodPutVideoJob(t.Context(), k, acc, req)
			require.Equal(t, inline, req.payload.Media[0].URL)
			if outcome == "unavailable" || outcome == "sign_error" {
				require.Error(t, err)
				require.Zero(t, posts)
				require.Nil(t, ledger.job)
				require.Equal(t, obj.puts, obj.deleted)
				return
			}
			require.Equal(t, 1, posts)
			require.Len(t, obj.puts, 1)
			switch outcome {
			case "rejected":
				require.Error(t, err)
				require.Equal(t, obj.puts, obj.deleted)
			case "unconfirmed":
				require.Error(t, err)
				require.Empty(t, obj.deleted)
			case "accepted":
				require.NoError(t, err)
				require.Empty(t, obj.deleted)
				ledger.job.CreatedAt = time.Now()
				gw.reconcileGoodPutVideo(t.Context())
				require.Contains(t, ledger.detail, "format: invalid")
				require.NotContains(t, ledger.detail, "private")
				require.Equal(t, []string{"failed"}, ledger.states)
			}
		})
	}
}

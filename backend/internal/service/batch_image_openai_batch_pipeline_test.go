//go:build unit

package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type economyRepo struct {
	*fakeBatchImageRepository
	counts     map[int64]int
	checkpoint atomic.Bool
}

func (r *economyRepo) CountInflightBatchImageJobsByAccountAndProvider(_ context.Context, id int64, provider string) (int, error) {
	if provider != BatchImageProviderOpenAIBatch {
		return 0, errors.New("wrong provider")
	}
	return r.counts[id], nil
}

func (r *economyRepo) UpdateBatchImageJobProviderInputRef(_ context.Context, id, ref string) error {
	r.jobs[id].ProviderInputRef = batchImageStringPtr(ref)
	r.checkpoint.Store(true)
	return nil
}

func TestBatchImageEconomySelection(t *testing.T) {
	s, repo, _, _, _ := newTestBatchImagePublicService(true)
	s.Config.BatchImage.OpenAIBatchEnabled = true
	s.ProviderRegistry = NewBatchImageProviderRegistryFromConfig(s.Config)
	a, b, c := economyAccount(1), economyAccount(2), economyAccount(3)
	a.Extra[AccountExtraOpenAIImageSizeTiers] = []string{"1K"}
	s.AccountRepo = &publicBatchImageAccountRepo{accounts: []Account{*a, *b, *c}}
	r := &economyRepo{fakeBatchImageRepository: repo, counts: map[int64]int{2: 5, 3: 4}}
	s.Repo = r
	q := economyRequest()
	q.AspectRatio = "16:9"
	q, err := s.validateSubmitRequest(q)
	require.NoError(t, err)
	p, got, err := s.selectProviderAndAccountForRequest(t.Context(), testBatchImageOwner(), q)
	require.NoError(t, err)
	require.Equal(t, c.ID, got.ID)
	require.Equal(t, BatchImageProviderOpenAIBatch, p.Name())
	r.counts[3] = 5
	_, _, err = s.selectProviderAndAccountForRequest(t.Context(), testBatchImageOwner(), q)
	require.ErrorIs(t, err, ErrBatchImageNoAccountAvailable)
}

func TestBatchImageEconomyPricing(t *testing.T) {
	s, _, _, _, _ := newTestBatchImagePublicService(true)
	billing := NewBillingService(&config.Config{}, nil)
	billing.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingSettlementCurrencyCNY, USDToCNYRate: 6.75})
	s.Pricing = &BatchImageModelPricingResolver{Resolver: NewModelPricingResolver(nil, billing)}
	a := economyAccount(15)
	price1, price2, price4 := 0.3, 0.6, 1.2
	g := &Group{ID: 24, Status: StatusActive, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, AllowImageGeneration: true, AllowBatchImageGeneration: true, ImagePrice1K: &price1, ImagePrice2K: &price2, ImagePrice4K: &price4, RateMultiplier: 1, BatchImageDiscountMultiplier: 0.5, BatchImageHoldMultiplier: 0.1}
	s.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{g.ID: g}}
	traits := batchImageProviderTraits(BatchImageProviderOpenAIBatch)
	require.True(t, traits.HasUpstreamBatchDiscount && traits.OpenAIWalletPricing && traits.UpscaleCapable && traits.RequiresStrictOfficialAccount && !traits.UserBatchDiscountByDefault)
	require.Equal(t, "openai:v1/batches", batchImageUsageUpstreamEndpoint(BatchImageProviderOpenAIBatch))
	for _, studio := range []bool{false, true} {
		for size, unit := range map[string]float64{"1K": price1, "2K": price2, "4K": price4} {
			for _, d := range []float64{0, 0.8, 1, 1.1} {
				s.Config.BatchImage.OpenAIBatchUserDiscountMultiplier = d
				q := economyRequest()
				q.ImageSize = size
				snapshot, err := s.resolvePricingSnapshot(t.Context(), BatchImageOwner{UserID: 1, GroupID: &g.ID, StudioWallet: studio}, q, BatchImageProviderOpenAIBatch, a)
				require.NoError(t, err)
				want := 1.0
				if d == 0.8 {
					want = d
				}
				require.InDelta(t, unit*want, snapshot.BillableUnitPrice, 1e-9)
				require.GreaterOrEqual(t, snapshot.HoldMultiplier, want)
				j := &BatchImageJob{Provider: BatchImageProviderOpenAIBatch, AccountRateMultiplier: 1, SuccessCount: 2, BaseUnitPrice: unit, PricingSnapshotVersion: 1, BatchDiscountMultiplier: want}
				for _, svc := range []*BatchImageSettlementService{{}, {Pricing: &fakeBatchImagePricingResolver{unitPrice: unit}}} {
					require.InDelta(t, unit, svc.accountQuotaCost(t.Context(), j, a, snapshot.BillableUnitPrice), 1e-9)
				}
			}
		}
	}
}

func TestBatchImageEconomyReconciliation(t *testing.T) {
	for _, mode := range []string{"absent", "persist-failed", "lost-response", "list-error", "missing-account", "definite-rejection", "incomplete-list"} {
		t.Run(mode, func(t *testing.T) {
			s, base, _, _, _ := newTestBatchImagePublicService(true)
			repo := &economyRepo{fakeBatchImageRepository: base}
			s.Repo = repo
			a := economyAccount(51)
			a.Credentials["organization_id"] = "org"
			a.Credentials["project_id"] = "proj"
			s.AccountRepo = &publicBatchImageAccountRepo{accounts: []Account{*a}}
			billing := s.BillingRepo.(*fakeBatchImageBillingRepo)
			var creates, deletes atomic.Int32
			var submitted atomic.Pointer[OpenAIBatchCreateRequest]
			p := economyProvider(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer unit-key-9876" || r.Header.Get("OpenAI-Organization") != "org" || r.Header.Get("OpenAI-Project") != "proj" {
					t.Error("headers")
				}
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/files":
					f, h, err := r.FormFile("file")
					if err != nil {
						t.Error(err)
						return
					}
					defer f.Close()
					data, _ := io.ReadAll(f)
					if r.FormValue("purpose") != "batch" || !strings.HasPrefix(h.Filename, "sub2api-prod-imgbatch_") || !json.Valid(data) {
						t.Error("invalid multipart")
					}
					fmt.Fprint(w, `{"id":"file-in"}`)
				case "POST /v1/batches":
					if !repo.checkpoint.Load() {
						t.Error("missing checkpoint")
					}
					creates.Add(1)
					var q OpenAIBatchCreateRequest
					if json.NewDecoder(r.Body).Decode(&q) != nil || q.InputFileID != "file-in" || q.CompletionWindow != "24h" || q.Endpoint != openAIBatchEndpoint || q.Metadata["sub2api_env"] != "prod" || len(q.Metadata["key_fp"]) != 12 || len(q.Metadata["req_hash8"]) != 8 {
						t.Error("invalid metadata")
					}
					submitted.Store(&q)
					switch mode {
					case "persist-failed":
						fmt.Fprint(w, `{"id":"batch_saved","status":"validating"}`)
					case "definite-rejection":
						w.WriteHeader(400)
					case "lost-response":
						conn, _, err := w.(http.Hijacker).Hijack()
						if err != nil {
							t.Error(err)
							return
						}
						conn.Close()
					default:
						w.WriteHeader(408)
					}
				case "GET /v1/batches":
					if mode == "list-error" {
						w.WriteHeader(503)
						return
					}
					if mode == "incomplete-list" {
						fmt.Fprint(w, `{"data":[],"has_more":true}`)
						return
					}
					id := submitted.Load().Metadata["sub2api_batch_id"]
					if mode == "absent" {
						fmt.Fprint(w, `{"data":[],"has_more":false}`)
						return
					}
					if r.URL.Query().Get("after") == "" {
						fmt.Fprintf(w, `{"data":[{"id":"wrong","metadata":{"sub2api_batch_id":%q,"sub2api_env":"test"}}],"has_more":true,"last_id":"wrong"}`, id)
						return
					}
					fmt.Fprintf(w, `{"data":[{"id":"batch_saved","input_file_id":"file-in","output_file_id":"file-out","error_file_id":"file-err","metadata":{"sub2api_batch_id":%q,"sub2api_env":"prod"}}]}`, id)
				case "DELETE /v1/files/file-in":
					deletes.Add(1)
					w.WriteHeader(404)
				default:
					t.Error(r.URL.Path)
					w.WriteHeader(500)
				}
			})
			s.ProviderRegistry = NewBatchImageProviderRegistry(p)
			if mode == "persist-failed" {
				repo.providerSubmitErr = errors.New("database unreachable")
			}
			_, err := s.Submit(t.Context(), testBatchImageOwner(), economyRequest(), "same")
			require.Equal(t, int32(1), creates.Load(), "%v", err)
			require.Len(t, billing.reserves, 1)
			if mode == "definite-rejection" {
				require.Error(t, err)
				require.Len(t, billing.releases, 1)
				require.Equal(t, int32(1), deletes.Load())
				return
			}
			require.ErrorIs(t, err, ErrBatchImageSubmitPending)
			require.Empty(t, billing.releases)
			require.Zero(t, deletes.Load())
			repo.providerSubmitErr = nil
			job := repo.jobs[submitted.Load().Metadata["sub2api_batch_id"]]
			require.NotNil(t, job)
			require.Equal(t, "file-in", *job.ProviderInputRef)
			_, err = s.Cancel(t.Context(), testBatchImageOwner(), job.BatchID)
			require.ErrorIs(t, err, ErrBatchImageSubmitPending)
			_, _ = s.Submit(t.Context(), testBatchImageOwner(), economyRequest(), "same")
			require.Equal(t, int32(1), creates.Load())
			require.Len(t, billing.reserves, 1)
			job.UpdatedAt = time.Now().Add(-time.Hour)
			queue := &recordingBatchImageQueue{}
			resolver := &fakeBatchImageAccountResolver{account: a}
			if mode == "missing-account" {
				resolver.err = ErrAccountNotFound
			}
			recovery := &BatchImageBillingRecoveryService{Repo: repo, Billing: billing, AccountResolver: resolver, ProviderRegistry: s.ProviderRegistry, Queue: queue}
			n, err := recovery.ReleaseStaleUnsubmittedOnce(t.Context())
			require.NoError(t, err)
			switch mode {
			case "absent":
				require.Equal(t, 1, n)
				require.Len(t, billing.releases, 1)
				require.Equal(t, int32(1), deletes.Load())
				require.Equal(t, BatchImageJobStatusFailed, job.Status)
			case "persist-failed", "lost-response":
				require.Zero(t, n)
				require.Empty(t, billing.releases)
				require.Zero(t, deletes.Load())
				require.Equal(t, BatchImageJobStatusSubmitted, job.Status)
				require.Equal(t, "batch_saved", *job.ProviderJobName)
				require.Equal(t, "file-out|file-err", *job.ProviderOutputRef)
				require.Equal(t, []string{job.BatchID}, queue.enqueued)
			default:
				require.Zero(t, n)
				require.Empty(t, billing.releases)
				require.Zero(t, deletes.Load())
				require.Equal(t, BatchImageJobStatusUploading, job.Status)
				require.Empty(t, queue.enqueued)
			}
		})
	}
}

func TestBatchImageEconomyTerminalSettlement(t *testing.T) {
	for _, state := range []string{"completed", "expired", "cancelled", "error-only", "failed", "cancelled-empty"} {
		t.Run(state, func(t *testing.T) {
			p := economyProvider(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/batches/batch_1":
					switch state {
					case "error-only":
						fmt.Fprint(w, `{"status":"expired","error_file_id":"file-err"}`)
					case "failed", "cancelled-empty":
						fmt.Fprintf(w, `{"status":%q}`, strings.TrimSuffix(state, "-empty"))
					default:
						fmt.Fprintf(w, `{"status":%q,"output_file_id":"file-out","error_file_id":"file-err"}`, state)
					}
				case "/v1/files/file-out/content":
					fmt.Fprint(w, `{"custom_id":"one","response":{"status_code":200,"body":{"data":[{"b64_json":"aW1n"}]}}}`)
				case "/v1/files/file-err/content":
					fmt.Fprintln(w, `{"custom_id":"two","error":{"code":"moderation_blocked"}}`)
					fmt.Fprintln(w, `{"custom_id":"one","error":{"code":"batch_expired"}}`)
				default:
					t.Error(r.URL.Path)
				}
			})
			repo := newFakeBatchImageRepository()
			j := testSettlingBatchImageJob("imgbatch_terminal")
			j.Provider, j.Model, j.Status, j.ImageSize = BatchImageProviderOpenAIBatch, economyModel, BatchImageJobStatusSubmitted, "1K"
			j.SuccessCount, j.FailCount, j.ItemCount = 0, 0, 2
			j.PricingSnapshotVersion, j.BillableUnitPrice = 1, 0.4
			j.ProviderJobName, j.ProviderOutputRef = batchImageStringPtr("batch_1"), nil
			repo.jobs[j.BatchID] = j
			repo.items[j.BatchID] = []CreateBatchImageItemParams{{JobID: j.BatchID, CustomID: "one", Status: BatchImageItemStatusPending}, {JobID: j.BatchID, CustomID: "two", Status: BatchImageItemStatusPending}}
			billing := &fakeBatchImageBillingRepo{}
			proc := &BatchImageProviderProcessor{Repo: repo, ProviderRegistry: NewBatchImageProviderRegistry(p), AccountResolver: &fakeBatchImageAccountResolver{account: economyAccount(*j.AccountID)}, BillingRepo: billing}
			_, err := proc.Process(t.Context(), j.BatchID)
			require.NoError(t, err)
			if state == "failed" || state == "cancelled-empty" {
				require.Len(t, billing.releases, 1)
				require.Empty(t, billing.captures)
				return
			}
			require.Equal(t, BatchImageJobStatusSettling, j.Status)
			settlement := &BatchImageSettlementService{Repo: repo, BillingRepo: billing, Pricing: &fakeBatchImagePricingResolver{unitPrice: 9}}
			result, err := settlement.Settle(t.Context(), j.BatchID)
			require.NoError(t, err)
			require.Len(t, billing.captures, 1)
			if state == "error-only" {
				require.Zero(t, result.ActualCost)
				require.Equal(t, 2, j.FailCount)
			} else {
				require.Equal(t, 0.4, result.ActualCost)
				require.Equal(t, 1, j.SuccessCount)
				require.Equal(t, 1, j.FailCount)
			}
		})
	}
}

func TestBatchImageEconomyTerminalCleanup(t *testing.T) {
	svc, repo, _ := newTestBatchImageCleanupService()
	j := repo.jobs["imgbatch_cleanup"]
	j.ImageSize, j.Provider = "4K", BatchImageProviderOpenAIBatch
	j.ProviderInputRef = batchImageStringPtr("file-in")
	j.ProviderOutputRef = batchImageStringPtr("file-out|file-err")
	svc.Config.BatchImage.DeliveryCOSPrefix = "batch-image/delivery"
	store := newBatchImageUpscaleObjectStoreTest()
	svc.DeliveryStore = store
	repo.items[j.BatchID] = []CreateBatchImageItemParams{{JobID: j.BatchID, CustomID: "one", Status: BatchImageItemStatusSuccess}}
	key, err := batchImageUpscaleObjectKey(svc.Config, j.BatchID, "one", 0, "png")
	require.NoError(t, err)
	store.setObject(key, "image/png", []byte("image"))
	deleted := make(chan string, 3)
	p := economyProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" {
			t.Error(r.Method)
		}
		deleted <- r.URL.Path
		w.WriteHeader(http.StatusNotFound)
	})
	p.cfg.BatchImage.OpenAIBatchEnabled = false
	svc.ProviderRegistry = NewBatchImageProviderRegistry(p)
	svc.AccountResolver = &fakeBatchImageAccountResolver{account: economyAccount(*j.AccountID)}
	require.NoError(t, svc.CleanupInput(t.Context(), j.BatchID))
	require.NoError(t, svc.CleanupOutput(t.Context(), j.BatchID, "ttl"))
	require.NotContains(t, store.objects, key)
	require.NotNil(t, j.OutputDeletedAt)
	require.Len(t, deleted, 3)
	for _, id := range []string{"file-in", "file-out", "file-err"} {
		require.Equal(t, "/v1/files/"+id, <-deleted)
	}
}

func TestBatchImageEconomyUploadCrash(t *testing.T) {
	s, repo, _, _, _ := newTestBatchImagePublicService(true)
	j := testSettlingBatchImageJob("imgbatch_crash")
	j.Status, j.Provider = BatchImageJobStatusUploading, BatchImageProviderOpenAIBatch
	j.ProviderJobName, j.ProviderOutputRef = nil, nil
	j.ProviderInputRef = batchImageStringPtr("file-before-crash")
	j.UpdatedAt = time.Now().Add(-time.Hour)
	repo.jobs[j.BatchID] = j
	var deletes atomic.Int32
	p := economyProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/batches":
			fmt.Fprint(w, `{"data":[],"has_more":false}`)
		case "DELETE /v1/files/file-before-crash":
			deletes.Add(1)
			w.WriteHeader(204)
		default:
			t.Error("unexpected request during recovery")
			w.WriteHeader(500)
		}
	})
	recovery := &BatchImageBillingRecoveryService{Repo: repo, Billing: s.BillingRepo, ProviderRegistry: NewBatchImageProviderRegistry(p)}
	for _, resolver := range []BatchImageAccountResolver{nil, &fakeBatchImageAccountResolver{account: economyAccount(*j.AccountID)}} {
		recovery.AccountResolver = resolver
		n, err := recovery.ReleaseStaleUnsubmittedOnce(t.Context())
		require.NoError(t, err)
		if resolver == nil {
			require.Zero(t, n)
			require.Zero(t, deletes.Load())
			require.Empty(t, s.BillingRepo.(*fakeBatchImageBillingRepo).releases)
		} else {
			require.Equal(t, 1, n)
			require.Equal(t, int32(1), deletes.Load())
			require.Len(t, s.BillingRepo.(*fakeBatchImageBillingRepo).releases, 1)
		}
	}
}

func TestBatchImageEconomyUpscaleRecovery(t *testing.T) {
	for size, code := range map[string]string{"2K": "ALIYUN_BACKPRESSURE", "4K": "ALIYUN_UPLOAD"} {
		t.Run(size, func(t *testing.T) {
			source := batchImageUpscaleTestPNG(3, 2)
			p := economyProvider(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"custom_id":"one","response":{"status_code":200,"body":{"data":[{"b64_json":%q}]}}}`, base64.StdEncoding.EncodeToString(source))
			})
			mini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) }))
			defer mini.Close()
			cfg, up := newBatchImageUpscaleTestService(mini.URL, "batch-image/delivery")
			up.cfg.MaxQueue = 0
			up.cloudSlots = make(chan struct{}, 1)
			var calls atomic.Int32
			up.cloudUpscale = func(_ context.Context, b []byte, scale int, _ func() error) (*ImageUpscaleResult, error) {
				if calls.Add(1) == 1 {
					return nil, imageUpscaleError(code, 503, true, nil)
				}
				return &ImageUpscaleResult{Data: batchImageUpscaleTestPNG(3*scale, 2*scale), Width: 3 * scale, Height: 2 * scale, MimeType: "image/png", Scale: scale}, nil
			}
			require.NoError(t, up.acquire(t.Context()))
			defer up.release()
			repo := &checkpointIndexerRepo{newFakeBatchImageRepository(), newBatchImageCheckpointMemory()}
			j := testSettlingBatchImageJob("imgbatch_upscale")
			j.Provider, j.Model, j.ImageSize, j.Status = BatchImageProviderOpenAIBatch, economyModel, size, BatchImageJobStatusIndexing
			j.ItemCount, j.SuccessCount, j.FailCount = 1, 0, 0
			j.ProviderOutputRef = batchImageStringPtr("file-out")
			repo.jobs[j.BatchID] = j
			repo.items[j.BatchID] = []CreateBatchImageItemParams{{JobID: j.BatchID, CustomID: "one", Status: BatchImageItemStatusPending}}
			fast, slow := newBatchImageHighResolutionFinalizeSlots(1), newBatchImageHighResolutionFinalizeSlots(1)
			releaseFast, _ := fast.TryAcquire()
			defer releaseFast()
			releaseSlow, _ := slow.TryAcquire()
			store := &scriptedBatchImageUpscalePutStore{batchImageUpscaleTestStore: newBatchImageUpscaleTestStore()}
			store.put = func(context.Context, string, string, io.Reader, int64) error { return errors.New("upload interrupted") }
			proc := &BatchImageProviderProcessor{Repo: repo, ProviderRegistry: NewBatchImageProviderRegistry(p), AccountResolver: &fakeBatchImageAccountResolver{account: economyAccount(*j.AccountID)}, HighResolutionFinalizer: fast, EconomyHighResolutionFinalizer: slow, Indexer: &BatchImageResultIndexer{Repo: repo, Config: cfg, Upscaler: up, UpscaleStore: store}}
			result, err := proc.Process(t.Context(), j.BatchID)
			require.NoError(t, err)
			require.Positive(t, result.RequeueAfter)
			require.Zero(t, calls.Load())
			releaseSlow()
			for pass := 1; pass <= 2; pass++ {
				result, err = proc.Process(t.Context(), j.BatchID)
				require.NoError(t, err)
				require.Positive(t, result.RequeueAfter)
				require.Equal(t, BatchImageJobStatusIndexing, j.Status)
				require.Equal(t, int32(pass), calls.Load())
			}
			cp, err := repo.GetBatchImageCheckpoint(t.Context(), j.BatchID, "one", BatchImageCheckpointFinal)
			require.NoError(t, err)
			require.NotNil(t, cp)
			proc.Indexer.UpscaleStore = store.batchImageUpscaleTestStore
			_, err = proc.Process(t.Context(), j.BatchID)
			require.NoError(t, err)
			require.Equal(t, int32(2), calls.Load())
			require.Equal(t, BatchImageJobStatusSettling, j.Status)
			require.Len(t, store.objects, 1)
		})
	}
	for _, code := range []string{"ALIYUN_BACKPRESSURE", "ALIYUN_CREDENTIAL_UNAVAILABLE", "ALIYUN_CLIENT", "ALIYUN_UPLOAD_AUTH", "ALIYUN_UPLOAD_POLICY", "ALIYUN_UPLOAD"} {
		require.True(t, safeBatchImageUpscaleRetry(imageUpscaleError(code, 503, true, nil)))
	}
	require.False(t, safeBatchImageUpscaleRetry(imageUpscaleError("ALIYUN_PROCESS", 503, true, nil)))
}

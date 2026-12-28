package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// makeTestWAV constructs a valid minimal 16-bit mono 8kHz PCM WAV of exact durationSec.
func makeTestWAV(durationSec float64) []byte {
	const sampleRate = 8000
	const bitsPerSample = 16
	const channels = 1
	numSamples := int(float64(sampleRate) * durationSec)
	dataSize := numSamples * channels * (bitsPerSample / 8)
	buf := bytes.NewBuffer(make([]byte, 0, 44+dataSize))
	_, _ = buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	_, _ = buf.WriteString("WAVE")
	_, _ = buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*channels*(bitsPerSample/8)))
	_ = binary.Write(buf, binary.LittleEndian, uint16(channels*(bitsPerSample/8)))
	_ = binary.Write(buf, binary.LittleEndian, uint16(bitsPerSample))
	_, _ = buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataSize))
	_, _ = buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

type fakeDHJobRepo struct {
	archiveKeys           map[string]string
	segments              map[string][]DigitalHumanSegment
	mu                    sync.Mutex
	jobs                  map[string]*DigitalHumanVideoJob
	byPublicID            map[string]*DigitalHumanVideoJob
	monthlyCostByProvider map[string]float64
	doneCh                chan string
	failErr               error
	failReserve           error
	recordSubmissionErr   error
	monthlyLedgerErr      error
}

func newFakeDHJobRepo() *fakeDHJobRepo {
	return &fakeDHJobRepo{
		jobs:       make(map[string]*DigitalHumanVideoJob),
		byPublicID: make(map[string]*DigitalHumanVideoJob),
		doneCh:     make(chan string, 16),
	}
}

func (r *fakeDHJobRepo) PersistDigitalHumanArchiveAttempt(_ context.Context, id string, lease time.Time, previous, candidate string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.archiveKeys == nil {
		r.archiveKeys = map[string]string{}
	}
	if job := r.jobs[id]; job != nil && job.State == "review" && !job.NextPollAt.Equal(lease) {
		return "", errors.New("lease lost")
	}
	if previous != "" && previous != r.archiveKeys[id] {
		return "", errors.New("key changed")
	}
	if previous != "" || r.archiveKeys[id] == "" {
		r.archiveKeys[id] = candidate
	}
	return r.archiveKeys[id], nil
}

func (r *fakeDHJobRepo) DigitalHumanVideoJobs() DigitalHumanVideoJobRepository { return r }

func (r *fakeDHJobRepo) Apply(context.Context, *UsageBillingCommand) (*UsageBillingApplyResult, error) {
	return &UsageBillingApplyResult{}, nil
}
func (r *fakeDHJobRepo) ReserveBatchImageBalance(context.Context, *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	return nil, nil
}
func (r *fakeDHJobRepo) CaptureBatchImageBalance(context.Context, *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	return nil, nil
}
func (r *fakeDHJobRepo) ReleaseBatchImageBalance(context.Context, *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	return nil, nil
}

func (r *fakeDHJobRepo) ReserveDigitalHumanJob(_ context.Context, job DigitalHumanVideoJob, _ bool) error {
	if r.failReserve != nil {
		return r.failReserve
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := job
	r.jobs[cp.ID] = &cp
	r.byPublicID[cp.PublicID] = &cp
	return nil
}

func (r *fakeDHJobRepo) FindDigitalHumanJob(_ context.Context, publicID string, userID, keyID, groupID int64) (*DigitalHumanVideoJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.byPublicID[publicID]
	if j == nil || j.UserID != userID || j.APIKeyID != keyID || j.GroupID != groupID {
		return nil, nil
	}
	cp := *j
	return &cp, nil
}

func (r *fakeDHJobRepo) CompleteDigitalHumanJob(_ context.Context, id, provider, externalJobID, mediaObjectKey string, billedSec, estimatedCostUSD float64) (bool, error) {
	r.mu.Lock()
	j := r.jobs[id]
	if j != nil {
		j.State = "completed"
		j.Provider = provider
		j.NativeID = externalJobID
		j.MediaObjectKey = mediaObjectKey
		j.BilledSec = billedSec
		j.EstimatedCostUSD = estimatedCostUSD
	}
	r.mu.Unlock()
	r.doneCh <- "completed:" + id
	return j != nil, nil
}

func (r *fakeDHJobRepo) FailDigitalHumanJob(_ context.Context, id, provider, externalJobID, code, message string) (bool, error) {
	r.mu.Lock()
	j := r.jobs[id]
	if j != nil {
		j.State = "failed"
		j.Provider = provider
		j.NativeID = externalJobID
		j.FailureCode = code
		j.FailureMessage = message
	}
	r.mu.Unlock()
	r.doneCh <- "failed:" + id
	return j != nil, r.failErr
}

func (r *fakeDHJobRepo) ReviewDigitalHumanJob(_ context.Context, id, provider, externalJobID, reason, code, message string) (bool, error) {
	r.mu.Lock()
	j := r.jobs[id]
	if j != nil {
		j.State = "review"
		j.Provider = provider
		j.NativeID = externalJobID
		j.ReviewReason = reason
		j.FailureCode = code
		j.FailureMessage = message
	}
	r.mu.Unlock()
	r.doneCh <- "review:" + id
	return j != nil, nil
}

func (r *fakeDHJobRepo) ClaimDueReviewDigitalHumanJobs(_ context.Context, limit int) ([]*DigitalHumanVideoJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*DigitalHumanVideoJob
	for _, j := range r.jobs {
		if j != nil && j.State == "review" && !j.NextPollAt.After(time.Now()) {
			j.NextPollAt = time.Now().Add(5 * time.Minute)
			cp := *j
			out = append(out, &cp)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (r *fakeDHJobRepo) RescheduleDigitalHumanReview(_ context.Context, id string, lease time.Time, delay time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j := r.jobs[id]; j != nil && j.State == "review" && j.NextPollAt.Equal(lease) {
		j.NextPollAt = time.Now().Add(delay)
	}
	return nil
}
func (r *fakeDHJobRepo) RecordDigitalHumanSubmission(_ context.Context, id string, idx int, provider, native, stageKey string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.recordSubmissionErr != nil {
		return r.recordSubmissionErr
	}
	if idx < 0 {
		r.jobs[id].NativeID = native
		r.jobs[id].Provider = provider
		if stageKey != "" {
			r.jobs[id].StagedOutputKey = stageKey
		}
	} else {
		r.segments[id][idx].NativeID = native
		r.segments[id][idx].Provider = provider
		if stageKey != "" {
			r.segments[id][idx].StagedOutputKey = stageKey
		}
		r.segments[id][idx].State = "submitted"
	}
	return nil
}
func (r *fakeDHJobRepo) PlanDigitalHumanSegments(_ context.Context, id string, ms int, segs []DigitalHumanSegment) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.segments == nil {
		r.segments = map[string][]DigitalHumanSegment{}
	}
	r.segments[id] = append([]DigitalHumanSegment(nil), segs...)
	r.jobs[id].IsSegmented = true
	r.jobs[id].MasterDurationMS = ms
	return nil
}
func (r *fakeDHJobRepo) SaveDigitalHumanSegment(_ context.Context, id string, seg DigitalHumanSegment) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.segments[id][seg.Index] = seg
	return nil
}
func (r *fakeDHJobRepo) ListDigitalHumanSegments(_ context.Context, id string) ([]DigitalHumanSegment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]DigitalHumanSegment(nil), r.segments[id]...), nil
}
func (r *fakeDHJobRepo) RecordDigitalHumanStitch(_ context.Context, id, key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.jobs[id].StitchedStageKey = key
	return nil
}

func (r *fakeDHJobRepo) SumDigitalHumanMonthlyCostUSD(_ context.Context, provider string, _ time.Time) (float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.monthlyLedgerErr != nil {
		return 0, r.monthlyLedgerErr
	}
	var total float64
	if r.monthlyCostByProvider != nil {
		total += r.monthlyCostByProvider[provider]
	}
	for _, j := range r.jobs {
		if j != nil && !j.IsSegmented && j.Provider == provider && j.EstimatedCostUSD > 0 {
			total += j.EstimatedCostUSD
		}
	}
	for _, segs := range r.segments {
		for _, seg := range segs {
			if seg.Provider == provider && seg.EstimatedCostUSD > 0 {
				total += seg.EstimatedCostUSD
			}
		}
	}
	return total, nil
}

func (r *fakeDHJobRepo) QueryDigitalHumanMonthlyLedger(_ context.Context, provider string, _ time.Time) (DigitalHumanMonthlyLedgerSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.monthlyLedgerErr != nil {
		return DigitalHumanMonthlyLedgerSnapshot{}, r.monthlyLedgerErr
	}
	var snap DigitalHumanMonthlyLedgerSnapshot
	if r.monthlyCostByProvider != nil {
		snap.SettledUSD += r.monthlyCostByProvider[provider]
	}
	for _, j := range r.jobs {
		if j == nil || j.IsSegmented || j.Provider != provider {
			continue
		}
		if j.EstimatedCostUSD > 0 {
			snap.SettledUSD += j.EstimatedCostUSD
		} else if j.State == "pending" || j.State == "submitting" || j.State == "review" {
			if j.Tier == DigitalHumanTierA1 {
				snap.InFlightA1++
			} else {
				snap.InFlightB1++
			}
		}
	}
	for jobID, segs := range r.segments {
		parent := r.jobs[jobID]
		for _, seg := range segs {
			if seg.Provider != provider {
				continue
			}
			if seg.EstimatedCostUSD > 0 {
				snap.SettledUSD += seg.EstimatedCostUSD
			} else if seg.State == "submitted" || seg.State == "review" || seg.State == "generated" {
				if parent != nil && parent.Tier == DigitalHumanTierA1 {
					snap.InFlightA1++
				} else {
					snap.InFlightB1++
				}
			}
		}
	}
	return snap, nil
}

type fakeDHObjectStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	deleted []string
	putErr  error
}

func newFakeDHObjectStore() *fakeDHObjectStore {
	return &fakeDHObjectStore{objects: make(map[string][]byte)}
}

func (s *fakeDHObjectStore) Put(_ context.Context, key, _ string, body io.Reader, _ int64) error {
	if s.putErr != nil {
		return s.putErr
	}
	b, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.objects[key] = b
	s.mu.Unlock()
	return nil
}

func (s *fakeDHObjectStore) Stat(_ context.Context, key string) (DeliveryObjectStat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.objects[key]
	return testVideoStat(b, "video/mp4", ok)
}
func (s *fakeDHObjectStore) PutIfAbsent(_ context.Context, key, _ string, r io.Reader, _ int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.putErr != nil {
		return false, s.putErr
	}
	if _, exists := s.objects[key]; exists {
		return false, nil
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return false, err
	}
	s.objects[key] = b
	return true, nil
}

func (s *fakeDHObjectStore) Open(_ context.Context, key string) (io.ReadCloser, int64, string, error) {
	s.mu.Lock()
	b, ok := s.objects[key]
	s.mu.Unlock()
	if !ok {
		return nil, 0, "", ErrStudioThumbnailObjectMissing
	}
	return io.NopCloser(bytes.NewReader(b)), int64(len(b)), "video/mp4", nil
}

func (s *fakeDHObjectStore) PresignPut(_ context.Context, key string, _ time.Duration) (string, error) {
	return "https://signed.example.com/" + key + "?sig=put", nil
}

func (s *fakeDHObjectStore) Delete(_ context.Context, keys []string) error {
	s.mu.Lock()
	for _, k := range keys {
		delete(s.objects, k)
		s.deleted = append(s.deleted, k)
	}
	s.mu.Unlock()
	return nil
}

func (s *fakeDHObjectStore) PresignGet(_ context.Context, key, _ string, _ time.Duration) (string, error) {
	return "https://signed.example.com/" + key + "?sig=1", nil
}

type dhTestMediaCloudStore struct{}

func (s *dhTestMediaCloudStore) UserMediaCloudPolicy(context.Context, int64) (MediaCloudPolicy, error) {
	return defaultMediaCloudPolicy(1), nil
}
func (s *dhTestMediaCloudStore) UserMediaCloudUsage(context.Context, int64, time.Time) (*UserMediaCloudUsage, error) {
	return &UserMediaCloudUsage{}, nil
}
func (s *dhTestMediaCloudStore) SaveVideoStudioArchive(context.Context, VideoStudioArchiveMetadata) (bool, error) {
	return true, nil
}
func (s *dhTestMediaCloudStore) ListExpiredVideoArchives(context.Context, time.Time, int) ([]MediaCloudAsset, error) {
	return nil, nil
}
func (s *dhTestMediaCloudStore) MarkVideoArchiveDeleted(context.Context, int64, string, string, time.Time) error {
	return nil
}
func (s *dhTestMediaCloudStore) ListOverQuotaUserIDs(context.Context, time.Time, int) ([]int64, error) {
	return nil, nil
}
func (s *dhTestMediaCloudStore) ListUserEvictableMediaAssets(context.Context, int64, time.Time, time.Duration, int) ([]MediaCloudAsset, error) {
	return nil, nil
}

func TestDigitalHumanPrivateFailureCodes(t *testing.T) {
	for _, code := range []string{"HEYGEN_FAILED", "VIDU_FAILED", "runninghub_1006", "MODAL_UPLOAD_TIMEOUT", "COLAB_DH_WORKER_ERROR"} {
		job := &DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{State: "failed", FailureCode: code, FailureMessage: "private diagnostic"}}
		body, err := json.Marshal(DigitalHumanVideoPublic(job))
		require.NoError(t, err)
		require.Contains(t, string(body), `"code":"digital_human_failed"`)
		require.NotContains(t, string(body), "private diagnostic")
		require.NotContains(t, UserSafeMediaActivityError(code, 0), strings.ToUpper(code))
		require.Equal(t, code, job.FailureCode)
	}
}

func TestDigitalHumanPublicLineup(t *testing.T) {
	ids := []string{"echo", "pulse", "aura", "nova", "aria"}
	require.Equal(t, ids, DigitalHumanModels())
	var studioIDs []string
	for _, id := range studioCatalogue() {
		if IsDigitalHumanVideoModel(id) {
			studioIDs = append(studioIDs, id)
		}
	}
	require.Equal(t, ids, studioIDs)
	for i, name := range []string{"Echo", "Pulse", "Aura", "Nova", "Aria"} {
		m := studioModel(ids[i])
		guide := CreativeCapabilityModel{ID: m.ID}
		enrichCapabilityModelGuide(MediaStudioVideo, &guide)
		require.Equal(t, "数字人 · "+name, m.Label)
		require.Equal(t, []int{80, 85, 90, 95, 98}[i], m.DisplayPriority)
		require.Equal(t, i == 1, m.Recommended)
		require.Equal(t, ids[i] != DigitalHumanModelNova, m.SupportsPlateVideo)
		require.Equal(t, i != 0, m.SupportsPortraitImage)
		require.Equal(t, m.Label, guide.Label)
		require.Equal(t, m.Tags, guide.Tags)
		require.Equal(t, m.BestFor, guide.BestFor)
		require.Equal(t, m.DefaultSize, guide.DefaultSize)
		require.NotEmpty(t, guide.BestFor)
		require.NotRegexp(t, `(?i)vidu|heygen|infinitetalk|latentsync|runninghub|modal|colab|s3|avatar 6`, guide.Label+guide.BestFor+strings.Join(guide.Tags, " "))
	}
}

func TestDigitalHumanLegacyAliasesAndVoiceIsolation(t *testing.T) {
	for i, legacy := range []string{"dh-latentsync-lite", "dh-infinitetalk-fast", "dh-infinitetalk-pro", "dh-nova", "dh-aria"} {
		id := DigitalHumanModels()[i]
		input := " " + strings.ToUpper(legacy) + " "
		require.Equal(t, []string{id, legacy}, DigitalHumanModelAliases(input))
		require.Equal(t, []string{id, legacy}, DigitalHumanModelAliases(id))
		spec, ok := DigitalHumanModelSpecFor(input)
		require.True(t, ok)
		require.Equal(t, id, spec.ID)
		require.Equal(t, VideoLaneDigitalHuman, inferCatalogVendor(input, PlatformOpenAI))
		require.Equal(t, VideoLaneDigitalHuman, videoStudioModelFamily(input))
		require.Equal(t, id, DigitalHumanVideoPublic(&DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{Model: legacy}})["model"])
		require.Equal(t, id, (VideoStudioJob{Model: legacy}).Visible(time.Now()).Model)
		for _, stored := range []string{input, id} {
			allow := GroupModelAllowlist{Enabled: true, Models: []string{stored}}
			group := &Group{ID: 77, Platform: PlatformOpenAI, AllowImageGeneration: true, IsExclusive: true, ModelAllowlist: allow}
			gw := &OpenAIGatewayService{cfg: &config.Config{}}
			require.True(t, gw.StudioModelGroupForRead(group, legacy))
			require.False(t, gw.StudioModelGroup(group, id))
			require.True(t, allow.Allows(legacy))
			require.True(t, allow.Allows(id))
			require.Equal(t, []string{id}, allow.FilterForListing([]string{legacy, id}))
		}
	}
	require.Equal(t, "other", CanonicalDigitalHumanModel(" Other "))
	require.False(t, DigitalHumanGroupAllowsModel(nil, "pulse"))
	require.False(t, DigitalHumanGroupAllowsModel(&Group{ModelAllowlist: GroupModelAllowlist{Models: []string{"dh-*"}}}, "pulse"))
	for _, id := range []string{"nova-tts", "echo-1", "dh-unknown", "gemini-3.8-flash-tts"} {
		require.False(t, IsDigitalHumanVideoModel(id))
	}
	require.Equal(t, "Charon", NormalizeGeminiTTSVoice("echo"))
	require.Equal(t, "Kore", NormalizeGeminiTTSVoice("nova"))
}

func TestDigitalHumanNativePricingAcrossCatalogAndBilling(t *testing.T) {
	cfg := &config.Config{DigitalHuman: config.DefaultDigitalHumanConfig()}
	cfg.DigitalHuman.LongClipThresholdSeconds, cfg.DigitalHuman.LongClipSurchargeMultiplier = 30, 2
	billing := NewBillingService(cfg, nil)
	billing.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 6.75})
	gw := &OpenAIGatewayService{cfg: cfg, billingService: billing}
	key := &APIKey{Group: &Group{Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard, RateMultiplier: 1}}
	for _, tc := range []struct {
		model, size string
		rate        float64
	}{
		{DigitalHumanModelNova, "540p", 0.24}, {DigitalHumanModelNova, "720p", 0.36},
		{DigitalHumanModelNova, "1080p", 0.48}, {DigitalHumanModelNova, "", 0.48},
		{DigitalHumanModelAria, "1080p", 0.68}, {DigitalHumanModelAria, "", 0.68},
	} {
		m := studioModel(tc.model)
		require.True(t, gw.priceVideoStudioModel(t.Context(), key, &m, 1))
		pub := PublicVideoModel{ID: tc.model}
		applyDigitalHumanCatalogMetadata(&pub, cfg)
		require.Equal(t, 180, m.LongClipThresholdSeconds)
		require.Equal(t, 1.0, m.LongClipSurchargeMultiplier)
		require.Equal(t, m.LongClipThresholdSeconds, pub.LongClipThresholdSeconds)
		require.Equal(t, m.LongClipSurchargeMultiplier, pub.LongClipSurchargeMultiplier)
		for _, n := range []int{5, 60, 61, 180} {
			want := float64(n) * tc.rate
			quote, ok := m.QuoteFor(tc.size, n)
			require.True(t, ok)
			require.InDelta(t, want, quote, 1e-6)
			usage := &OpenAIForwardResult{VideoCount: 1, VideoDurationSeconds: n, VideoResolution: tc.size}
			for _, cost := range []*CostBreakdown{
				billing.CalculateVideoCost(tc.model, tc.size, 1, n, nil, 1),
				gw.calculateOpenAIVideoCost(t.Context(), tc.model, key, usage, 1),
			} {
				finalizeUsageCurrency(cost, key, false)
				require.InDelta(t, want, cost.ActualCost, 1e-6)
			}
		}
	}
}

func TestDigitalHumanPricingAndGroupOverride(t *testing.T) {
	cfg := &config.Config{}
	cfg.DigitalHuman.Enabled = true
	cfg.Gateway.VideoStudioEnabled = true
	cfg.Gateway.DigitalHumanGroupID = 77

	billing := NewBillingService(cfg, nil)
	billing.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 6.75})

	gw := &OpenAIGatewayService{
		cfg:            cfg,
		billingService: billing,
	}

	g := &Group{
		ID:                   77,
		Name:                 "数字人分组",
		Platform:             PlatformOpenAI,
		Status:               StatusActive,
		SubscriptionType:     SubscriptionTypeStandard,
		AllowImageGeneration: true,
		RateMultiplier:       1.0,
		ModelAllowlist: GroupModelAllowlist{
			Enabled: true,
			Models: []string{
				DigitalHumanModelLatentSyncLite,
				DigitalHumanModelInfiniteTalkFast,
				DigitalHumanModelInfiniteTalkPro,
			},
		},
	}
	key := &APIKey{ID: VideoStudioWalletSlot, UserID: 10, GroupID: &g.ID, Group: g}

	// Default suggested rates across SD square, SD full-frame and HD full-frame
	for _, tc := range []struct {
		model   string
		size    string
		seconds int
		want    float64
	}{
		{DigitalHumanModelLatentSyncLite, "original", 10, 1.2},
		{DigitalHumanModelLatentSyncLite, "original", 30, 3.6},
		{DigitalHumanModelInfiniteTalkFast, "480x480", 10, 1.8},
		{DigitalHumanModelInfiniteTalkFast, "448x832", 10, 2.2},
		{DigitalHumanModelInfiniteTalkFast, "832x480", 10, 2.2},
		{DigitalHumanModelInfiniteTalkFast, "720x1280", 10, 3.6},
		{DigitalHumanModelInfiniteTalkPro, "480x480", 10, 2.4},
		{DigitalHumanModelInfiniteTalkPro, "448x832", 10, 3.2},
		{DigitalHumanModelInfiniteTalkPro, "1280x720", 10, 4.8},
		{DigitalHumanModelInfiniteTalkPro, "448x832", 30, 9.6},
	} {
		m := studioModel(tc.model)
		require.NotRegexp(t, `(?i)latentsync|infinitetalk`, m.Label, "public label must not expose underlying model names")
		m.KeyID = key.ID
		m.GroupID = g.ID
		require.True(t, gw.priceVideoStudioModel(context.Background(), key, &m, 1.0), tc.model)
		require.Equal(t, PricingCurrencyCNY, m.Currency)
		got, ok := m.QuoteFor(tc.size, tc.seconds)
		require.True(t, ok, tc.model)
		require.InDelta(t, tc.want, got, 1e-6, "%s %s %ds", tc.model, tc.size, tc.seconds)
		require.Len(t, m.QuoteID, 64)
	}

	// Admin override via video_model_prices updates quote and pricing_revision
	mBefore := studioModel(DigitalHumanModelInfiniteTalkFast)
	mBefore.KeyID, mBefore.GroupID = key.ID, g.ID
	require.True(t, gw.priceVideoStudioModel(context.Background(), key, &mBefore, 1.0))

	g.VideoModelPrices = map[string]map[string]float64{
		DigitalHumanModelInfiniteTalkFast: {"480p": 0.25},
		DigitalHumanModelInfiniteTalkPro:  {"480p": 0.40, "720p": 0.52},
	}
	mAfter := studioModel(DigitalHumanModelInfiniteTalkFast)
	mAfter.KeyID, mAfter.GroupID = key.ID, g.ID
	require.True(t, gw.priceVideoStudioModel(context.Background(), key, &mAfter, 1.0))
	fast10, ok := mAfter.QuoteFor("480x480", 10)
	require.True(t, ok)
	require.InDelta(t, 2.5, fast10, 1e-6)
	require.NotEqual(t, mBefore.QuoteID, mAfter.QuoteID)
	require.NotEmpty(t, mBefore.legacyDigitalHumanQuoteID)
	require.True(t, mBefore.AcceptsQuote(mBefore.legacyDigitalHumanQuoteID, false))
	require.False(t, mAfter.AcceptsQuote(mBefore.legacyDigitalHumanQuoteID, false))
	public, err := json.Marshal(mBefore)
	require.NoError(t, err)
	require.NotContains(t, string(public), mBefore.legacyDigitalHumanQuoteID)

	mPro := studioModel(DigitalHumanModelInfiniteTalkPro)
	mPro.KeyID, mPro.GroupID = key.ID, g.ID
	require.True(t, gw.priceVideoStudioModel(context.Background(), key, &mPro, 1.0))
	proFull10, ok := mPro.QuoteFor("448x832", 10)
	require.True(t, ok)
	require.InDelta(t, 5.2, proFull10, 1e-6)

	flat, legacyCard := 0.99, 0.31
	g.VideoPrice480P = &flat
	g.VideoModelPrices = map[string]map[string]float64{"dh-infinitetalk-fast": {"480p": 0.26}}
	require.Equal(t, 0.26, gw.resolveDigitalHumanRawRate(t.Context(), key, "pulse", "480p"))
	require.Equal(t, 0.26, billing.getVideoUnitPrice("pulse", "480p", g.VideoPriceConfig()))
	g.VideoModelPrices["pulse"] = map[string]float64{"480p": 0.27}
	require.Equal(t, 0.27, gw.resolveDigitalHumanRawRate(t.Context(), key, "dh-infinitetalk-fast", "480p"))
	g.ModelPricing = []ChannelModelPricing{{Models: []string{"dh-infinitetalk-fast"}, BillingMode: BillingModeVideo, Currency: PricingCurrencyCNY, Intervals: []PricingInterval{{TierLabel: "480p", PerRequestPrice: &legacyCard}}}}
	gw.resolver = NewModelPricingResolver(nil, billing)
	require.Equal(t, 0.27, gw.resolveDigitalHumanRawRate(t.Context(), key, "pulse", "480p"))
	delete(g.VideoModelPrices, "pulse")
	// The resolver converts CNY-authored cards to USD reference units before settlement.
	require.InDelta(t, legacyCard/6.75, gw.resolveDigitalHumanRawRate(t.Context(), key, "pulse", "480p"), 1e-12)
	old, current := studioModel("dh-infinitetalk-fast"), studioModel("pulse")
	require.True(t, gw.priceVideoStudioModel(t.Context(), key, &old, 1))
	require.True(t, gw.priceVideoStudioModel(t.Context(), key, &current, 1))
	require.Equal(t, current.QuoteID, old.QuoteID)
	require.Equal(t, current.SizeQuotes, old.SizeQuotes)
	quoted, ok := current.QuoteFor("480x480", 10)
	require.True(t, ok)
	for _, id := range []string{"pulse", "dh-infinitetalk-fast"} {
		cost := gw.calculateOpenAIVideoCost(t.Context(), id, key, &OpenAIForwardResult{VideoCount: 1, VideoDurationSeconds: 10, VideoResolution: "480p"}, 1)
		require.InDelta(t, 10*legacyCard, cost.ActualCost, 1e-6)
		finalizeUsageCurrency(cost, key, false)
		require.Equal(t, quoted, QuantizeUsageBillingAmount(cost.ActualCost))
	}
}

func TestDigitalHumanRequestValidationAndAudioProbe(t *testing.T) {
	plate, err := ParseDigitalHumanVideoRequest(context.Background(), []byte(`{"model":"dh-latentsync-lite","video_url":"https://assets.example.com/plate.mp4","audio_url":"https://assets.example.com/audio.wav","seconds":10}`))
	require.NoError(t, err)
	require.Equal(t, "echo", plate.Model)
	wav3s := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(makeTestWAV(3.2))
	wav12s := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(makeTestWAV(12.1))
	wav75s := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(makeTestWAV(75.0))
	wav181s := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(makeTestWAV(181.0))

	// 1. Short audio (3.2s) clamps up to 5s minimum
	req, err := ParseDigitalHumanVideoRequest(context.Background(), []byte(`{
		"model":"dh-infinitetalk-fast",
		"media":[
			{"type":"reference_image","url":"https://assets.example.com/portrait.png"},
			{"type":"reference_audio","url":"`+wav3s+`"}
		]
	}`))
	require.NoError(t, err)
	require.Equal(t, 5, req.Seconds)
	require.Equal(t, "pulse", req.Model)
	require.Equal(t, DigitalHumanInputPortraitImage, req.InputKind)
	require.Equal(t, "480x480", req.Size)
	require.Equal(t, "avatar_square", req.CropMode)

	// 1b. Fast tier supports HD full-frame 16:9 / 9:16 with automatic crop_mode=none and 1:1 non-cropped framing
	reqFastHD, err := ParseDigitalHumanVideoRequest(context.Background(), []byte(`{
		"model":"dh-infinitetalk-fast",
		"size":"1280x720",
		"media":[
			{"type":"reference_video","url":"https://assets.example.com/plate.mp4"},
			{"type":"reference_audio","url":"`+wav3s+`"}
		]
	}`))
	require.NoError(t, err)
	require.Equal(t, "1280x720", reqFastHD.Size)
	require.Equal(t, "none", reqFastHD.CropMode)

	reqSquareNoCrop, err := ParseDigitalHumanVideoRequest(context.Background(), []byte(`{
		"model":"dh-infinitetalk-fast",
		"size":"720x720",
		"crop_mode":"none",
		"media":[
			{"type":"reference_image","url":"https://assets.example.com/portrait.png"},
			{"type":"reference_audio","url":"`+wav3s+`"}
		]
	}`))
	require.NoError(t, err)
	require.Equal(t, "720x720", reqSquareNoCrop.Size)
	require.Equal(t, "none", reqSquareNoCrop.CropMode)

	// 2. 12.1s audio rounds up to 13s; submitting seconds=10 is rejected (anti-arbitrage)
	req13, err := ParseDigitalHumanVideoRequest(context.Background(), []byte(`{
		"model":"dh-infinitetalk-pro",
		"size":"448x832",
		"crop_mode":"none",
		"media":[
			{"type":"reference_video","url":"https://assets.example.com/plate.mp4"},
			{"type":"reference_audio","url":"`+wav12s+`"}
		]
	}`))
	require.NoError(t, err)
	require.Equal(t, 13, req13.Seconds)
	require.Equal(t, DigitalHumanInputPlateVideo, req13.InputKind)
	require.Equal(t, "448x832", req13.Size)
	require.Equal(t, "none", req13.CropMode)

	_, err = ParseDigitalHumanVideoRequest(context.Background(), []byte(`{
		"model":"dh-infinitetalk-pro",
		"seconds":10,
		"media":[
			{"type":"reference_video","url":"https://assets.example.com/plate.mp4"},
			{"type":"reference_audio","url":"`+wav12s+`"}
		]
	}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "13 秒")

	// 3. Long clip (75s) accepted under 180s ceiling; >180s audio rejected
	req75, err := ParseDigitalHumanVideoRequest(context.Background(), []byte(`{
		"model":"dh-infinitetalk-fast",
		"media":[
			{"type":"reference_video","url":"https://assets.example.com/plate.mp4"},
			{"type":"reference_audio","url":"`+wav75s+`"}
		]
	}`))
	require.NoError(t, err)
	require.Equal(t, 75, req75.Seconds)

	_, err = ParseDigitalHumanVideoRequest(context.Background(), []byte(`{
		"model":"dh-infinitetalk-fast",
		"media":[
			{"type":"reference_video","url":"https://assets.example.com/plate.mp4"},
			{"type":"reference_audio","url":"`+wav181s+`"}
		]
	}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "180 秒上限")

	// 4. LatentSync rejects single portrait image (video plate only)
	_, err = ParseDigitalHumanVideoRequest(context.Background(), []byte(`{
		"model":"dh-latentsync-lite",
		"seconds":10,
		"media":[
			{"type":"reference_image","url":"https://assets.example.com/portrait.png"},
			{"type":"reference_audio","url":"https://assets.example.com/voice.mp3"}
		]
	}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "仅支持视频底片")

	// 5. Rejects providing both video plate and portrait image simultaneously
	_, err = ParseDigitalHumanVideoRequest(context.Background(), []byte(`{
		"model":"dh-infinitetalk-fast",
		"seconds":10,
		"media":[
			{"type":"reference_video","url":"https://assets.example.com/plate.mp4"},
			{"type":"reference_image","url":"https://assets.example.com/portrait.png"},
			{"type":"reference_audio","url":"https://assets.example.com/voice.mp3"}
		]
	}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "二选一")
}

func TestDigitalHumanAsyncLifecycleAndModalBillingSync(t *testing.T) {
	// Mock HTTPS output + mock worker server (no real network/GPU).
	outputBytes := []byte("fake-mp4-stream-payload")
	outputSum := sha256.Sum256(outputBytes)
	outputSHA := hex.EncodeToString(outputSum[:])
	objStore := newFakeDHObjectStore()
	var workerMu sync.Mutex
	var lastWorkerReq map[string]any
	workerMode := "ok"
	var workerSrv *httptest.Server
	workerSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/billing":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"month_utc":"` + time.Now().UTC().Format("2006-01") + `","spent_usd":4.59,"budget_usd":30}`))
		case "/output.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(outputBytes)
		case "/lipsync":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			workerMu.Lock()
			lastWorkerReq = body
			mode := workerMode
			workerMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			switch mode {
			case "ok":
				if putURL, ok := body["output_put_url"].(string); ok && putURL != "" {
					if key := strings.TrimPrefix(strings.SplitN(putURL, "?", 2)[0], "https://signed.example.com/"); key != "" {
						objStore.mu.Lock()
						objStore.objects[key] = append([]byte(nil), outputBytes...)
						objStore.mu.Unlock()
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id":           "modal_job_1",
					"output_url":   workerSrv.URL + "/output.mp4",
					"duration_sec": 10,
					"billed_sec":   35.0,
					"gpu_name":     "H100",
					"bytes":        len(outputBytes),
					"sha256":       outputSHA,
				})
			case "refuse":
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":"busy"}`))
			case "uncertain":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"id":"modal_job_uncertain","error":"post_crash"}`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer workerSrv.Close()

	origClient := dhClient
	dhClient = workerSrv.Client()
	origFetch := dhMediaFetch
	dhMediaFetch = dhClient.Do
	origPrepareMaster := dhPrepareMaster
	if _, lookErr := exec.LookPath("ffmpeg"); lookErr != nil {
		dhPrepareMaster = func(s *OpenAIGatewayService, ctx context.Context, req DigitalHumanRequest, dir string, seconds int) (string, float64, error) {
			rawPath := filepath.Join(dir, "master_audio.wav")
			if err := s.fetchDHMedia(ctx, req.audioStageKey, req.AudioURL, rawPath, dhStitchMaxAudioBytes); err != nil {
				return "", 0, err
			}
			rawBytes, err := os.ReadFile(rawPath)
			if err != nil {
				return "", 0, err
			}
			_, probe, fallbackMS := ProbeAudioMedia(ctx, rawBytes, "audio/wav")
			var durMS int64
			if probe != nil {
				durMS = probe.EffectiveDurationMS()
			}
			if durMS <= 0 && fallbackMS > 0 {
				durMS = int64(fallbackMS)
			}
			durSec := float64(durMS) / 1000.0
			if err := validateDHDuration(durSec, seconds); err != nil {
				return "", 0, err
			}
			return rawPath, durSec, nil
		}
	}
	defer func() { dhPrepareMaster = origPrepareMaster }()
	defer func() { dhMediaFetch = origFetch }()
	defer func() { dhClient = origClient }()

	dhCfg := config.DefaultDigitalHumanConfig()
	dhCfg.Enabled = true
	dhCfg.B1Providers = []string{"modal"}
	dhCfg.ModalEnabled = true
	dhCfg.ModalEndpointURL = workerSrv.URL + "/lipsync"
	dhCfg.ModalToken = "test-modal-token"
	dhCfg.ModalMonthlyFreeBudgetUSD = 28
	dhCfg.ModalCooldownSeconds = 1

	dispatcher, err := NewDigitalHumanDispatcher(dhCfg)
	require.NoError(t, err)

	// Verify Modal billing sync updates in-memory spend without waking GPU.
	summary, err := dispatcher.SyncModalBilling(context.Background())
	require.NoError(t, err)
	require.InDelta(t, 4.59, summary.SpentUSD, 1e-6)
	snap := dispatcher.Snapshot()
	require.InDelta(t, 4.59, snap.ModalSpentUSD, 1e-6)
	require.InDelta(t, 23.41, snap.ModalRemainingUSD, 1e-6)

	cfg := &config.Config{}
	cfg.DigitalHuman = dhCfg
	cfg.Gateway.VideoStudioEnabled = true
	cfg.Gateway.DigitalHumanGroupID = 88

	billing := NewBillingService(cfg, nil)
	billing.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 6.75})
	repo := newFakeDHJobRepo()
	mcStore := &dhTestMediaCloudStore{}

	gw := &OpenAIGatewayService{
		cfg:              cfg,
		billingService:   billing,
		usageBillingRepo: repo,
		mediaCloud:       NewMediaCloudService(mcStore, objStore, nil, cfg),
	}
	gw.SetDigitalHumanDispatcher(func() *DigitalHumanDispatcher { return dispatcher })
	defer func() { _ = gw.StopDigitalHumanJobs(context.Background()) }()

	g := &Group{
		ID:                   88,
		Platform:             PlatformOpenAI,
		Status:               StatusActive,
		SubscriptionType:     SubscriptionTypeStandard,
		AllowImageGeneration: true,
		RateMultiplier:       1.0,
		ModelAllowlist: GroupModelAllowlist{
			Enabled: true,
			Models:  []string{DigitalHumanModelInfiniteTalkFast},
		},
	}
	key := &APIKey{ID: VideoStudioWalletSlot, UserID: 42, GroupID: &g.ID, Group: g}

	wav6s := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(makeTestWAV(6.2))
	req, err := ParseDigitalHumanVideoRequest(context.Background(), []byte(`{
		"model":"dh-infinitetalk-fast",
		"media":[
			{"type":"reference_video","url":"https://assets.example.com/plate.mp4"},
			{"type":"reference_audio","url":"`+wav6s+`"}
		]
	}`))
	require.NoError(t, err)
	require.Equal(t, 7, req.Seconds)

	require.Equal(t, "pulse", req.Model)
	req.Model = "dh-infinitetalk-fast" // Direct callers can bypass the HTTP parser.
	job, err := gw.SubmitDigitalHumanVideoJob(context.Background(), key, req)
	require.NoError(t, err)
	require.Equal(t, "pulse", job.Model)
	require.True(t, IsDigitalHumanVideoTaskID(job.PublicID))
	require.Equal(t, "pending", job.State)
	require.InDelta(t, 1.26, job.HoldAmount, 1e-6) // 7s * 0.18 CNY

	select {
	case outcome := <-repo.doneCh:
		require.Equal(t, "completed:"+job.ID, outcome)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for async digital human job completion")
	}

	finished, err := gw.FindDigitalHumanVideoJob(context.Background(), key, job.PublicID)
	require.NoError(t, err)
	require.NotNil(t, finished)
	require.Equal(t, "completed", finished.State)
	require.Equal(t, "pulse", finished.Model)
	require.Equal(t, "modal", finished.Provider)
	require.NotEmpty(t, finished.MediaObjectKey)

	// Confirm staging audio object was cleaned up and worker got signed HTTPS URL + 4-step avatar_square params.
	workerMu.Lock()
	require.Contains(t, lastWorkerReq["audio_url"], "https://signed.example.com/digital-human-staging/")
	require.Equal(t, "avatar_square", lastWorkerReq["crop_mode"])
	require.Equal(t, "480x480", lastWorkerReq["target_size"])
	require.Equal(t, float64(4), lastWorkerReq["inference_steps"])
	workerMu.Unlock()
	require.Eventually(t, func() bool { objStore.mu.Lock(); defer objStore.mu.Unlock(); return len(objStore.deleted) > 0 }, time.Second, 10*time.Millisecond)

	// Explicit refusal -> fails cleanly and releases hold (refund)
	workerMu.Lock()
	workerMode = "refuse"
	workerMu.Unlock()
	jobFail, err := gw.SubmitDigitalHumanVideoJob(context.Background(), key, req)
	require.NoError(t, err)
	select {
	case outcome := <-repo.doneCh:
		require.Equal(t, "failed:"+jobFail.ID, outcome)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for failed digital human job")
	}

	// Uncertain paid submission -> enters review without auto-refund or replay
	time.Sleep(1100 * time.Millisecond) // clear 1s test cooldown
	workerMu.Lock()
	workerMode = "uncertain"
	workerMu.Unlock()
	jobReview, err := gw.SubmitDigitalHumanVideoJob(context.Background(), key, req)
	require.NoError(t, err)
	select {
	case outcome := <-repo.doneCh:
		require.Equal(t, "review:"+jobReview.ID, outcome)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for review digital human job")
	}
	reviewed, err := gw.FindDigitalHumanVideoJob(context.Background(), key, jobReview.PublicID)
	require.NoError(t, err)
	require.Equal(t, "review", reviewed.State)
	require.Equal(t, "dispatch_uncertain", reviewed.ReviewReason)

	require.NoError(t, gw.StopDigitalHumanJobs(context.Background()))
}

type dhPlazaSettingRepo struct {
	SettingRepository
	values map[string]string
}

func (r *dhPlazaSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if v, ok := r.values[key]; ok {
		return v, nil
	}
	return "", ErrSettingNotFound
}

func (r *dhPlazaSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := r.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

type dhPlazaGroupRepo struct {
	GroupRepository
	groups map[int64]*Group
}

func (r *dhPlazaGroupRepo) GetByID(_ context.Context, id int64) (*Group, error) {
	g, ok := r.groups[id]
	if !ok || g == nil {
		return nil, ErrGroupNotFound
	}
	cp := *g
	return &cp, nil
}

func (r *dhPlazaGroupRepo) GetByIDLite(ctx context.Context, id int64) (*Group, error) {
	return r.GetByID(ctx, id)
}

func (r *dhPlazaGroupRepo) ListActive(context.Context) ([]Group, error) {
	var groups []Group
	for _, g := range r.groups {
		groups = append(groups, *g)
	}
	return groups, nil
}

type dhPlazaAccountRepo struct {
	AccountRepository
}

func (r *dhPlazaAccountRepo) ListSchedulableByGroupIDAndPlatform(context.Context, int64, string) ([]Account, error) {
	return nil, nil
}

func TestModelPlazaMediaDigitalHumanProjection(t *testing.T) {
	cfg := &config.Config{DigitalHuman: config.DefaultDigitalHumanConfig()}
	cfg.DigitalHuman.Enabled = true
	cfg.Gateway.VideoStudioEnabled = true
	cfg.Gateway.DigitalHumanGroupID = 91

	settings := NewSettingService(&dhPlazaSettingRepo{
		values: map[string]string{
			modelPlazaMediaProjectionSetting: `{"enabled":true,"group_ids":[91],"include_published_bundles":false}`,
		},
	}, cfg)

	billing := NewBillingService(cfg, nil)
	billing.currencyPolicy.Store(PricingCurrencySettings{SettlementCurrency: PricingCurrencyCNY, USDToCNYRate: 6.75})

	g := &Group{
		ID:                   91,
		Name:                 "数字人 / 口播对口型",
		Description:          "数字人模型矩阵",
		Platform:             PlatformOpenAI,
		Status:               StatusActive,
		SubscriptionType:     SubscriptionTypeStandard,
		AllowImageGeneration: true,
		RateMultiplier:       1.0,
		ModelAllowlist: GroupModelAllowlist{
			Enabled: true,
			Models:  []string{"dh-aria", "dh-nova", "dh-infinitetalk-pro", "dh-infinitetalk-fast", "dh-latentsync-lite"},
		},
	}

	gw := &OpenAIGatewayService{
		cfg:            cfg,
		billingService: billing,
		accountRepo:    &dhPlazaAccountRepo{},
	}

	plaza := NewModelPlazaMediaService(&dhPlazaGroupRepo{groups: map[int64]*Group{91: g}}, settings, gw, nil, nil, nil, billing, cfg)
	catalog, err := plaza.Project(context.Background(), nil, false, nil)
	require.NoError(t, err)
	require.Len(t, catalog.Groups, 1)
	pg := catalog.Groups[0]
	require.Equal(t, MediaPlazaKindDigitalHuman, pg.Kind)
	require.Len(t, pg.Models, 3)

	byID := map[string]MediaPlazaModel{}
	for _, m := range pg.Models {
		byID[m.ID] = m
	}

	fast := byID[DigitalHumanModelInfiniteTalkFast]
	require.True(t, fast.Recommended)
	require.NotRegexp(t, `(?i)infinitetalk|latentsync`, fast.Label)
	require.NotNil(t, fast.Limits)
	require.True(t, fast.Limits.SupportsPlateVideo)
	require.True(t, fast.Limits.SupportsPortraitImage)
	require.Equal(t, []string{"480x480", "448x832", "832x480", "720x720", "720x1280", "1280x720"}, fast.Limits.Sizes)
	require.Len(t, fast.Pricing.Tiers, 3)
	require.NotNil(t, fast.Example)
	require.InDelta(t, 1.8, fast.Example.Amount, 1e-6) // 10s * 0.18 CNY

	pro := byID[DigitalHumanModelInfiniteTalkPro]
	require.NotRegexp(t, `(?i)infinitetalk|latentsync`, pro.Label)
	require.Len(t, pro.Pricing.Tiers, 3)
	require.InDelta(t, 0.24, *pro.Pricing.Tiers[0].PricePerSecond, 1e-6)
	require.InDelta(t, 0.32, *pro.Pricing.Tiers[1].PricePerSecond, 1e-6)
	require.InDelta(t, 0.48, *pro.Pricing.Tiers[2].PricePerSecond, 1e-6)

	lite := byID[DigitalHumanModelLatentSyncLite]
	require.NotRegexp(t, `(?i)infinitetalk|latentsync`, lite.Label)
	require.NotNil(t, lite.Limits)
	require.True(t, lite.Limits.SupportsPlateVideo)
	require.False(t, lite.Limits.SupportsPortraitImage)
	require.InDelta(t, 1.2, lite.Example.Amount, 1e-6) // 10s * 0.12 CNY

	cfg.DigitalHuman.ViduEnabled, cfg.DigitalHuman.HeyGenEnabled = true, true
	cfg.DigitalHuman.ViduAPIKey, cfg.DigitalHuman.HeyGenAPIKey = "vidu-test", "heygen-test"
	g.ModelAllowlist.Models = append(g.ModelAllowlist.Models, "nova", "pulse", "echo")
	g.VideoModelPrices = map[string]map[string]float64{"dh-infinitetalk-fast": {"480p": 0.29}}
	plaza.InvalidateCache()
	catalog, err = plaza.Project(t.Context(), nil, false, nil)
	require.NoError(t, err)
	require.Len(t, catalog.Groups[0].Models, 5)
	want := []string{"echo", "pulse", "aura", "nova", "aria"}
	for i, m := range catalog.Groups[0].Models {
		require.Equal(t, want[i], m.ID)
		byID[m.ID] = m
	}
	require.InDelta(t, 2.9, byID["pulse"].Example.Amount, 1e-6)
	groups := &dhPlazaGroupRepo{groups: map[int64]*Group{91: g}}
	public, err := NewForkModelCatalogService(groups, nil, nil, plaza, gw, nil, nil, nil, billing, cfg).GetCatalog(t.Context())
	require.NoError(t, err)
	require.Len(t, public.Video.Models, len(want))
	for i, m := range public.Video.Models {
		require.Equal(t, want[i], m.ID)
		require.Equal(t, VideoLaneDigitalHuman, m.Vendor)
		require.Equal(t, i == 1, m.Recommended)
	}
	require.InDelta(t, 0.29, *public.Video.Models[1].Tiers[0].PricePerSecond, 1e-6)
	studio, err := gw.videoStudioModels(t.Context(), []videoCatalogueWallet{{key: &APIKey{GroupID: &g.ID, Group: g}, factor: 1}})
	require.NoError(t, err)
	require.Len(t, studio, len(want))
	video := creativeMediaModule{Enabled: true}
	for i, m := range studio {
		require.Equal(t, want[i], m.ID)
		video.Models = append(video.Models, CreativeCapabilityModel{ID: m.ID, Delegable: true})
	}
	video.Models = append(video.Models, CreativeCapabilityModel{ID: "dh-nova"})
	dh := filterDigitalHumanCapabilityModule(video, true)
	require.Equal(t, "pulse", dh.DefaultModel)
	require.Len(t, dh.Models, len(want))
	for i, m := range dh.Models {
		require.Equal(t, want[i], m.ID)
	}
	for id, rates := range map[string][]float64{DigitalHumanModelNova: {0.24, 0.36, 0.48}, DigitalHumanModelAria: {0.68}} {
		m := byID[id]
		require.NotNil(t, m.Limits)
		require.Equal(t, id == DigitalHumanModelAria, m.Limits.SupportsPlateVideo)
		require.True(t, m.Limits.SupportsPortraitImage)
		require.Equal(t, "1080p", m.Limits.DefaultSize)
		require.Equal(t, 180, m.Pricing.LongClipThresholdSeconds)
		require.Equal(t, 1.0, m.Pricing.LongClipSurchargeMultiplier)
		require.Len(t, m.Pricing.Tiers, len(rates))
		for i, rate := range rates {
			require.Equal(t, m.Limits.Sizes[i], m.Pricing.Tiers[i].Label)
			require.InDelta(t, rate, *m.Pricing.Tiers[i].PricePerSecond, 1e-6)
		}
		require.InDelta(t, rates[len(rates)-1]*10, m.Example.Amount, 1e-6)
	}

	// Capabilities module alias normalization
	mods, err := NormalizeCapabilityModules("video,dh")
	require.NoError(t, err)
	require.Equal(t, []string{"video", "digital_human"}, mods)
}

func TestPrepareDigitalHumanMediaURLDistinguishesUnconfiguredFromUploadFailure(t *testing.T) {
	inlineVideo := "data:video/mp4;base64," + base64.StdEncoding.EncodeToString([]byte("0000ftypisom"))

	// Unconfigured object storage -> ErrDigitalHumanInputStage (422)
	gwNoStore := &OpenAIGatewayService{}
	_, _, err := gwNoStore.prepareDigitalHumanMediaURL(context.Background(), 89, "job-1", DigitalHumanInputPlateVideo, inlineVideo)
	require.ErrorIs(t, err, ErrDigitalHumanInputStage)

	// Configured object storage that fails/times out on Put -> ErrDigitalHumanInputUpload (503)
	failingStore := newFakeDHObjectStore()
	failingStore.putErr = errors.New("put COS delivery object failed (category=timeout)")
	gwFailing := &OpenAIGatewayService{
		mediaCloud: NewMediaCloudService(&dhTestMediaCloudStore{}, failingStore, nil, &config.Config{}),
	}
	_, _, err = gwFailing.prepareDigitalHumanMediaURL(context.Background(), 89, "job-1", DigitalHumanInputPlateVideo, inlineVideo)
	require.ErrorIs(t, err, ErrDigitalHumanInputUpload)
	require.NotErrorIs(t, err, ErrDigitalHumanInputStage)
}

//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestBatchImagePublicService_SelectAccountPriority(t *testing.T) {
	for _, tt := range []struct {
		name         string
		priorities   [2]int
		firstBlocked bool
		wantID       int64
	}{
		{name: "lower priority value wins even with higher ID", priorities: [2]int{1, 9}, wantID: 202},
		{name: "lower priority value wins regardless of repository order", priorities: [2]int{9, 1}, wantID: 101},
		{name: "equal priorities keep lower ID first", priorities: [2]int{5, 5}, wantID: 101},
		{name: "preferred but unschedulable account is skipped", priorities: [2]int{1, 9}, firstBlocked: true, wantID: 101},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc, _, _, _, _ := newTestBatchImagePublicService(true)
			accounts := []Account{testBatchImageAccount(202, AccountTypeAPIKey), testBatchImageAccount(101, AccountTypeAPIKey)}
			accounts[0].Priority = tt.priorities[0]
			accounts[1].Priority = tt.priorities[1]
			accounts[0].Schedulable = !tt.firstBlocked
			svc.AccountRepo = &publicBatchImageAccountRepo{accounts: accounts}

			provider, account, err := svc.selectProviderAndAccountForRequest(context.Background(), testBatchImageOwner(), BatchImageSubmitRequest{Provider: BatchImageProviderGeminiAPI, Model: "gemini-2.5-flash-image"})
			require.NoError(t, err)
			require.NotNil(t, provider)
			require.NotNil(t, account)
			require.Equal(t, tt.wantID, account.ID)
		})
	}
}

func TestBatchImageAccountSupportsProviderModelRejectsUnsupportedMappedOpenAIModel(t *testing.T) {
	account := Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{"model_mapping": map[string]any{
			"gpt-image-2.5-sunburst": "gpt-image-1.5",
		}},
	}
	require.False(t, batchImageAccountSupportsProviderModel(BatchImageProviderOpenAI, &account, "gpt-image-2.5-sunburst"))

	account.Credentials["model_mapping"] = map[string]any{
		"gpt-image-2.5-sunburst": "gpt-image-2.5-sunburst-2026-09-08",
	}
	require.True(t, batchImageAccountSupportsProviderModel(BatchImageProviderOpenAI, &account, "gpt-image-2.5-sunburst"))
}

func TestBatchImagePublicService_Submit(t *testing.T) {
	ctx := context.Background()

	t.Run("quantizes only the aggregate hold to wallet precision", func(t *testing.T) {
		svc, repo, _, _, _ := newTestBatchImagePublicService(true)
		groupID := int64(7)
		price := 0.150820714 / 2
		svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{
			groupID: {ID: groupID, Platform: PlatformGemini, RateMultiplier: 1,
				AllowImageGeneration: true, AllowBatchImageGeneration: true,
				ImagePrice1K: &price, BatchImageDiscountMultiplier: 1, BatchImageHoldMultiplier: 1},
		}}
		owner := BatchImageOwner{UserID: 11, APIKeyID: 22, GroupID: &groupID}
		quote, _, err := svc.CLIImageQuote(ctx, owner, validBatchImageSubmitRequest())
		require.NoError(t, err)
		require.Equal(t, 0.150820714, quote.HoldAmount)
		got, err := svc.Submit(ctx, owner, validBatchImageSubmitRequest(), "precision")
		require.NoError(t, err)
		job := repo.jobs[got.ID]
		require.Equal(t, price, job.HoldUnitPrice)
		require.Equal(t, 0.150820714, job.EstimatedCost)
		require.Equal(t, 0.15082071, *job.HoldAmount)
		again, err := svc.Submit(ctx, owner, validBatchImageSubmitRequest(), "precision")
		require.NoError(t, err)
		require.Equal(t, got.ID, again.ID)
		reserves := svc.BillingRepo.(*fakeBatchImageBillingRepo).reserves
		require.Len(t, reserves, 1)
		require.Equal(t, *job.HoldAmount, reserves[0].HoldAmount)
	})

	t.Run("rejects when disabled", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(false)
		_, err := svc.Submit(ctx, testBatchImageOwner(), validBatchImageSubmitRequest(), "")
		require.ErrorIs(t, err, ErrBatchImageDisabled)
	})

	t.Run("accepts valid request stores refs and enqueues once", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		req.SessionID = batchImageStringPtr("batch-session-123")

		got, err := svc.Submit(ctx, testBatchImageOwner(), req, "")
		require.NoError(t, err)
		require.Equal(t, "image.batch", got.Object)
		require.Equal(t, "queued", got.Status)
		require.Equal(t, BatchImageProviderGeminiAPI, got.Provider)
		require.Equal(t, 2, got.ItemCount)
		require.Equal(t, 0.25, got.EstimatedCost)
		require.Len(t, repo.jobs, 1)
		require.Len(t, gemini.submits, 1)
		require.Equal(t, []string{got.ID}, queue.enqueued)
		billing := svc.BillingRepo.(*fakeBatchImageBillingRepo)
		require.Len(t, billing.reserves, 1)
		require.Equal(t, BatchImageHoldRequestID(got.ID), billing.reserves[0].RequestID)
		require.InDelta(t, 0.3, billing.reserves[0].HoldAmount, 1e-12)
		require.Empty(t, billing.releases)
		authCache := svc.AuthCache.(*fakeBatchImageAuthCacheInvalidator)
		require.Equal(t, []int64{11}, authCache.userIDs)

		job := repo.jobs[got.ID]
		require.Equal(t, BatchImageJobStatusSubmitted, job.Status)
		require.Equal(t, "providers/gemini_api/job", batchImageDerefString(job.ProviderJobName))
		require.Equal(t, "files/gemini_api/input", batchImageDerefString(job.ProviderInputRef))
		require.Equal(t, "files/gemini_api/output", batchImageDerefString(job.ProviderOutputRef))
		require.NotNil(t, job.AccountID)
		require.Equal(t, int64(101), *job.AccountID)
		require.Equal(t, 1, job.PricingSnapshotVersion)
		require.InDelta(t, 0.25, job.BaseUnitPrice, 1e-12)
		require.InDelta(t, 1.0, job.GroupRateMultiplier, 1e-12)
		require.InDelta(t, 1.0, job.AccountRateMultiplier, 1e-12)
		require.InDelta(t, 0.5, job.BatchDiscountMultiplier, 1e-12)
		require.InDelta(t, 0.6, job.HoldMultiplier, 1e-12)
		require.InDelta(t, 0.125, job.BillableUnitPrice, 1e-12)
		require.InDelta(t, 0.15, job.HoldUnitPrice, 1e-12)
		require.Equal(t, "batch-session-123", batchImageDerefString(job.SessionID))
	})

	t.Run("combines user group image rate account rate discount and hold margin", func(t *testing.T) {
		svc, repo, _, _, _ := newTestBatchImagePublicService(true)
		groupID := int64(7)
		accountMultiplier := 1.25
		accountRepo := svc.AccountRepo.(*publicBatchImageAccountRepo)
		accountRepo.accounts[0].RateMultiplier = &accountMultiplier
		svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{
			groupID: {
				ID:                           groupID,
				Platform:                     PlatformGemini,
				RateMultiplier:               2.0,
				AllowImageGeneration:         true,
				AllowBatchImageGeneration:    true,
				ImageRateIndependent:         false,
				BatchImageDiscountMultiplier: 0.8,
				BatchImageHoldMultiplier:     0.6,
			},
		}}
		userRate := 0.5
		svc.UserGroupRateRepo = &publicBatchImageUserGroupRateRepo{rates: map[int64]*float64{groupID: &userRate}}

		got, err := svc.Submit(ctx, BatchImageOwner{UserID: 11, APIKeyID: 22, GroupID: &groupID}, validBatchImageSubmitRequest(), "")
		require.NoError(t, err)
		require.InDelta(t, 0.25, got.EstimatedCost, 1e-12)

		job := repo.jobs[got.ID]
		require.InDelta(t, 0.25, job.BaseUnitPrice, 1e-12)
		require.InDelta(t, 0.5, job.GroupRateMultiplier, 1e-12)
		require.InDelta(t, 1.25, job.AccountRateMultiplier, 1e-12)
		require.InDelta(t, 0.8, job.BatchDiscountMultiplier, 1e-12)
		// 配置的 hold(0.6) < discount(0.8) 属于会导致结算死锁的脏数据，
		// 快照时被钳制为 discount，保证 holdAmount >= 实际成本上限。
		require.InDelta(t, 0.8, job.HoldMultiplier, 1e-12)
		require.InDelta(t, 0.125, job.BillableUnitPrice, 1e-12)
		require.InDelta(t, 0.125, job.HoldUnitPrice, 1e-12)
		require.InDelta(t, 0.25, *job.HoldAmount, 1e-12)
	})

	t.Run("uses configured group 1k image price for batch image base price", func(t *testing.T) {
		svc, repo, _, _, _ := newTestBatchImagePublicService(true)
		groupID := int64(7)
		imagePrice := 0.134
		svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{
			groupID: {
				ID:                           groupID,
				Platform:                     PlatformGemini,
				RateMultiplier:               1.0,
				AllowImageGeneration:         true,
				AllowBatchImageGeneration:    true,
				ImagePrice1K:                 &imagePrice,
				BatchImageDiscountMultiplier: 0.5,
				BatchImageHoldMultiplier:     0.6,
			},
		}}

		got, err := svc.Submit(ctx, BatchImageOwner{UserID: 11, APIKeyID: 22, GroupID: &groupID}, validBatchImageSubmitRequest(), "")
		require.NoError(t, err)
		require.InDelta(t, 0.134, got.EstimatedCost, 1e-12)

		job := repo.jobs[got.ID]
		require.InDelta(t, 0.134, job.BaseUnitPrice, 1e-12)
		require.InDelta(t, 0.067, job.BillableUnitPrice, 1e-12)
		require.InDelta(t, 0.0804, job.HoldUnitPrice, 1e-12)
		require.InDelta(t, 0.1608, *job.HoldAmount, 1e-12)
	})

	t.Run("pricing missing rejects before provider submit", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		svc.Pricing = &fakeBatchImagePricingResolver{err: ErrBatchImageSettlementPricingMissing}

		_, err := svc.Submit(ctx, testBatchImageOwner(), validBatchImageSubmitRequest(), "")
		require.ErrorIs(t, err, ErrBatchImageSettlementPricingMissing)
		require.Empty(t, repo.jobs)
		require.Empty(t, queue.enqueued)
		require.Empty(t, gemini.submits)
	})

	t.Run("group batch image disabled rejects before provider submit", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		groupID := int64(7)
		svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{
			groupID: {
				ID:                           groupID,
				Platform:                     PlatformGemini,
				RateMultiplier:               1,
				AllowBatchImageGeneration:    false,
				BatchImageDiscountMultiplier: 0.5,
				BatchImageHoldMultiplier:     0.6,
			},
		}}

		_, err := svc.Submit(ctx, BatchImageOwner{UserID: 11, APIKeyID: 22, GroupID: &groupID}, validBatchImageSubmitRequest(), "")
		require.ErrorIs(t, err, ErrBatchImageGroupDisabled)
		require.Empty(t, repo.jobs)
		require.Empty(t, queue.enqueued)
		require.Empty(t, gemini.submits)
	})

	t.Run("group pricing load failure rejects before provider submit", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		groupID := int64(404)

		_, err := svc.Submit(ctx, BatchImageOwner{UserID: 11, APIKeyID: 22, GroupID: &groupID}, validBatchImageSubmitRequest(), "")
		require.ErrorIs(t, err, ErrBatchImageSettlementPricingMissing)
		require.Empty(t, repo.jobs)
		require.Empty(t, queue.enqueued)
		require.Empty(t, gemini.submits)
	})

	t.Run("generates custom ids deterministically", func(t *testing.T) {
		svc, _, _, gemini, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		req.Items[0].CustomID = ""
		req.Items[1].CustomID = ""

		_, err := svc.Submit(ctx, testBatchImageOwner(), req, "")
		require.NoError(t, err)
		require.Len(t, gemini.submits, 1)
		require.Equal(t, "item_000001", gemini.submits[0].Items[0].CustomID)
		require.Equal(t, "item_000002", gemini.submits[0].Items[1].CustomID)
	})

	t.Run("expands output count into separate billable items", func(t *testing.T) {
		svc, repo, _, gemini, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		req.Items = []BatchImageSubmitItem{
			{CustomID: "cover", Prompt: "hero", OutputCount: 3, ReferenceImages: []BatchImageReferenceInput{{MimeType: "image/png", Data: []byte("ref")}}},
		}

		got, err := svc.Submit(ctx, testBatchImageOwner(), req, "")
		require.NoError(t, err)
		require.Equal(t, 3, got.ItemCount)
		require.InDelta(t, 0.375, got.EstimatedCost, 1e-12)
		require.Len(t, gemini.submits, 1)
		require.Len(t, gemini.submits[0].Items, 3)
		require.Equal(t, []string{"cover_01", "cover_02", "cover_03"}, []string{
			gemini.submits[0].Items[0].CustomID,
			gemini.submits[0].Items[1].CustomID,
			gemini.submits[0].Items[2].CustomID,
		})
		require.Len(t, gemini.submits[0].Items[0].ReferenceImages, 1)
		require.Len(t, repo.items[got.ID], 3)
	})

	t.Run("accepts nine references per item for gemini 3.1 flash image", func(t *testing.T) {
		svc, _, _, gemini, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		req.Model = "gemini-3.1-flash-image"
		req.Items = req.Items[:1]
		for index := 1; index <= 9; index++ {
			req.Items[0].ReferenceImages = append(
				req.Items[0].ReferenceImages,
				BatchImageReferenceInput{
					ID:       fmt.Sprintf("ref-%02d", index),
					MimeType: "image/png",
					Data:     []byte{byte(index)},
				},
			)
		}

		_, err := svc.Submit(ctx, testBatchImageOwner(), req, "")
		require.NoError(t, err)
		require.Len(t, gemini.submits, 1)
		require.Len(t, gemini.submits[0].Items[0].ReferenceImages, 9)
	})

	t.Run("expands shared references without changing semantic request hash", func(t *testing.T) {
		svc, _, _, gemini, _ := newTestBatchImagePublicService(true)
		shared := []BatchImageSharedReferenceInput{
			{SharedReferenceID: "shared-front", MimeType: "image/png", Data: []byte("front")},
			{SharedReferenceID: "shared-back", MimeType: "image/png", Data: []byte("back")},
		}
		compact := validBatchImageSubmitRequest()
		compact.Model = "gemini-3.1-flash-image"
		compact.SharedReferenceImages = shared
		compact.Items[0].ReferenceImages = []BatchImageReferenceInput{
			{ID: "product-front", Type: "product_truth", SharedReferenceID: "shared-front"},
			{ID: "product-back", Type: "product_truth", SharedReferenceID: "shared-back"},
			{ID: "scene-one", Type: "scene", MimeType: "image/jpeg", Data: []byte("scene-1")},
		}
		compact.Items[1].ReferenceImages = []BatchImageReferenceInput{
			{ID: "product-back-view", Type: "product_truth", SharedReferenceID: "shared-back"},
			{ID: "product-front-view", Type: "product_truth", SharedReferenceID: "shared-front"},
			{ID: "scene-two", Type: "scene", MimeType: "image/jpeg", Data: []byte("scene-2")},
		}

		expanded := compact
		expanded.SharedReferenceImages = nil
		expanded.Items = append([]BatchImageSubmitItem(nil), compact.Items...)
		expanded.Items[0].ReferenceImages = []BatchImageReferenceInput{
			{ID: "product-front", Type: "product_truth", MimeType: "image/png", Data: []byte("front")},
			{ID: "product-back", Type: "product_truth", MimeType: "image/png", Data: []byte("back")},
			{ID: "scene-one", Type: "scene", MimeType: "image/jpeg", Data: []byte("scene-1")},
		}
		expanded.Items[1].ReferenceImages = []BatchImageReferenceInput{
			{ID: "product-back-view", Type: "product_truth", MimeType: "image/png", Data: []byte("back")},
			{ID: "product-front-view", Type: "product_truth", MimeType: "image/png", Data: []byte("front")},
			{ID: "scene-two", Type: "scene", MimeType: "image/jpeg", Data: []byte("scene-2")},
		}
		normalizedCompact, err := svc.validateSubmitRequest(compact)
		require.NoError(t, err)
		normalizedExpanded, err := svc.validateSubmitRequest(expanded)
		require.NoError(t, err)
		require.Equal(
			t,
			HashBatchImageSubmitRequest(normalizedExpanded),
			HashBatchImageSubmitRequest(normalizedCompact),
		)

		_, err = svc.Submit(ctx, testBatchImageOwner(), compact, "")
		require.NoError(t, err)
		require.Len(t, gemini.submits, 1)
		require.Len(t, gemini.submits[0].Items, 2)
		require.Equal(
			t,
			[]string{"product-front", "product-back", "scene-one"},
			[]string{
				gemini.submits[0].Items[0].ReferenceImages[0].ID,
				gemini.submits[0].Items[0].ReferenceImages[1].ID,
				gemini.submits[0].Items[0].ReferenceImages[2].ID,
			},
		)
		require.Equal(
			t,
			[]string{"product-back-view", "product-front-view", "scene-two"},
			[]string{
				gemini.submits[0].Items[1].ReferenceImages[0].ID,
				gemini.submits[0].Items[1].ReferenceImages[1].ID,
				gemini.submits[0].Items[1].ReferenceImages[2].ID,
			},
		)
		require.Equal(t, []byte("front"), gemini.submits[0].Items[0].ReferenceImages[0].Data)
		require.Equal(t, []byte("back"), gemini.submits[0].Items[0].ReferenceImages[1].Data)
		require.Equal(t, []byte("scene-1"), gemini.submits[0].Items[0].ReferenceImages[2].Data)
		require.Equal(t, []byte("back"), gemini.submits[0].Items[1].ReferenceImages[0].Data)
		require.Equal(t, []byte("front"), gemini.submits[0].Items[1].ReferenceImages[1].Data)
		require.Equal(t, []byte("scene-2"), gemini.submits[0].Items[1].ReferenceImages[2].Data)
	})

	t.Run("validates request fields", func(t *testing.T) {
		tests := []struct {
			name   string
			mutate func(*BatchImageSubmitRequest)
			want   error
		}{
			{name: "missing_model", mutate: func(r *BatchImageSubmitRequest) { r.Model = "" }, want: ErrBatchImageInvalidModel},
			{name: "empty_items", mutate: func(r *BatchImageSubmitRequest) { r.Items = nil }, want: ErrBatchImageInvalidItems},
			{name: "duplicate_custom_ids", mutate: func(r *BatchImageSubmitRequest) { r.Items[1].CustomID = r.Items[0].CustomID }, want: ErrBatchImageDuplicateCustomIDInRequest},
			{name: "empty_prompt", mutate: func(r *BatchImageSubmitRequest) { r.Items[0].Prompt = " " }, want: ErrBatchImageInvalidItems},
			{name: "prompt_too_long", mutate: func(r *BatchImageSubmitRequest) { r.Items[0].Prompt = strings.Repeat("x", 9) }, want: ErrBatchImagePromptTooLong},
			{name: "unsupported_provider", mutate: func(r *BatchImageSubmitRequest) { r.Provider = "other" }, want: ErrBatchImageUnsupportedProvider},
			{name: "vertex_requires_upscaler_for_2k", mutate: func(r *BatchImageSubmitRequest) { r.Provider = BatchImageProviderVertex; r.ImageSize = "2K" }, want: ErrBatchImageUpscaleUnavailable},
			{name: "too_many_outputs_per_item", mutate: func(r *BatchImageSubmitRequest) {
				r.Items[0].OutputCount = 5
			}, want: ErrBatchImageInvalidItems},
			{name: "too_many_reference_images_for_flash", mutate: func(r *BatchImageSubmitRequest) {
				r.Model = "gemini-2.5-flash-image"
				r.Items[0].ReferenceImages = []BatchImageReferenceInput{
					{MimeType: "image/png", Data: []byte("1")},
					{MimeType: "image/png", Data: []byte("2")},
					{MimeType: "image/png", Data: []byte("3")},
					{MimeType: "image/png", Data: []byte("4")},
				}
			}, want: ErrBatchImageTooManyReferenceImages},
			{name: "too_many_reference_images_for_gemini_3_1_flash", mutate: func(r *BatchImageSubmitRequest) {
				r.Model = "gemini-3.1-flash-image"
				for index := 1; index <= 15; index++ {
					r.Items[0].ReferenceImages = append(
						r.Items[0].ReferenceImages,
						BatchImageReferenceInput{
							MimeType: "image/png",
							Data:     []byte{byte(index)},
						},
					)
				}
			}, want: ErrBatchImageTooManyReferenceImages},
			{name: "shared_and_item_references_obey_per_item_model_limit", mutate: func(r *BatchImageSubmitRequest) {
				r.Model = "gemini-3.1-flash-image"
				for index := 1; index <= 14; index++ {
					r.SharedReferenceImages = append(
						r.SharedReferenceImages,
						BatchImageSharedReferenceInput{
							SharedReferenceID: fmt.Sprintf("shared-%02d", index),
							MimeType:          "image/png",
							Data:              []byte{byte(index)},
						},
					)
					r.Items[0].ReferenceImages = append(
						r.Items[0].ReferenceImages,
						BatchImageReferenceInput{
							SharedReferenceID: fmt.Sprintf("shared-%02d", index),
						},
					)
				}
				r.Items[0].ReferenceImages = append(
					r.Items[0].ReferenceImages,
					BatchImageReferenceInput{
						MimeType: "image/png",
						Data:     []byte("item-specific"),
					},
				)
			}, want: ErrBatchImageTooManyReferenceImages},
			{name: "bad_reference_mime", mutate: func(r *BatchImageSubmitRequest) {
				r.Items[0].ReferenceImages = []BatchImageReferenceInput{{MimeType: "application/octet-stream", Data: []byte("x")}}
			}, want: ErrBatchImageInvalidReferenceImage},
			{name: "reference_requires_data_or_file_uri", mutate: func(r *BatchImageSubmitRequest) {
				r.Items[0].ReferenceImages = []BatchImageReferenceInput{{MimeType: "image/png"}}
			}, want: ErrBatchImageInvalidReferenceImage},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				svc, _, _, _, _ := newTestBatchImagePublicService(true)
				req := validBatchImageSubmitRequest()
				tt.mutate(&req)

				_, err := svc.Submit(ctx, testBatchImageOwner(), req, "")
				require.ErrorIs(t, err, tt.want)
			})
		}
	})

	t.Run("rejects too many items", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		req.Items = append(req.Items, BatchImageSubmitItem{CustomID: "too_many", Prompt: "x"})

		_, err := svc.Submit(ctx, testBatchImageOwner(), req, "")
		require.ErrorIs(t, err, ErrBatchImageInvalidItems)
	})

	t.Run("rejects too many output images", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		svc.Config.BatchImage.MaxOutputImagesPerJob = 3
		req := validBatchImageSubmitRequest()
		req.Items[0].OutputCount = 2
		req.Items[1].OutputCount = 2

		_, err := svc.Submit(ctx, testBatchImageOwner(), req, "")
		require.ErrorIs(t, err, ErrBatchImageTooManyOutputImages)
	})

	t.Run("applies output image limits by resolution", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		svc.Config.BatchImage.MaxItemsPerJobDefault = 100
		svc.Config.BatchImage.MaxOutputImagesPerJob = 50
		svc.Config.BatchImage.MaxOutputImagesPerJob1K = 50
		svc.Config.BatchImage.MaxOutputImagesPerJob2K = 15
		svc.Config.BatchImage.MaxOutputImagesPerJob4K = 10
		svc.Config.ImageUpscale = config.ImageUpscaleConfig{
			Enabled:          true,
			BaseURL:          "https://upscale.test",
			APIKeyVaultRef:   "vault://test#api_key",
			VaultAgentSocket: "/tmp/upscale-vault.sock",
		}
		for _, tt := range []struct {
			imageSize string
			limit     int
		}{
			{imageSize: "1K", limit: 50},
			{imageSize: "2K", limit: 15},
			{imageSize: "4K", limit: 10},
		} {
			t.Run(tt.imageSize, func(t *testing.T) {
				request := validBatchImageSubmitRequest()
				request.ImageSize = tt.imageSize
				request.Items = make([]BatchImageSubmitItem, tt.limit)
				for index := range request.Items {
					request.Items[index] = BatchImageSubmitItem{
						CustomID: fmt.Sprintf("item_%03d", index),
						Prompt:   "hero",
					}
				}
				_, err := svc.validateSubmitRequest(request)
				require.NoError(t, err)

				request.Items = append(request.Items, BatchImageSubmitItem{
					CustomID: "one_over_limit",
					Prompt:   "hero",
				})
				_, err = svc.validateSubmitRequest(request)
				require.ErrorIs(t, err, ErrBatchImageTooManyOutputImages)
			})
		}
	})

	t.Run("legacy global output ceiling cannot raise 1K tier", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		svc.Config.BatchImage.MaxItemsPerJobDefault = 100
		svc.Config.BatchImage.MaxOutputImagesPerJob = 200
		request := validBatchImageSubmitRequest()
		request.Items = make([]BatchImageSubmitItem, 51)
		for index := range request.Items {
			request.Items[index] = BatchImageSubmitItem{
				CustomID: fmt.Sprintf("legacy_%03d", index),
				Prompt:   "hero",
			}
		}

		_, err := svc.validateSubmitRequest(request)
		require.ErrorIs(t, err, ErrBatchImageTooManyOutputImages)
	})

	t.Run("rejects high resolution overflow before side effects", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		svc.Config.BatchImage.MaxItemsPerJobDefault = 100
		svc.Config.BatchImage.MaxOutputImagesPerJob = 50
		svc.Config.BatchImage.MaxOutputImagesPerJob2K = 15
		svc.Config.ImageUpscale = config.ImageUpscaleConfig{
			Enabled:          true,
			BaseURL:          "https://upscale.test",
			APIKeyVaultRef:   "vault://test#api_key",
			VaultAgentSocket: "/tmp/upscale-vault.sock",
		}
		request := validBatchImageSubmitRequest()
		request.ImageSize = "2K"
		request.Items = make([]BatchImageSubmitItem, 16)
		for index := range request.Items {
			request.Items[index] = BatchImageSubmitItem{
				CustomID: fmt.Sprintf("overflow_%03d", index),
				Prompt:   "hero",
			}
		}

		_, err := svc.Submit(ctx, testBatchImageOwner(), request, "")
		require.ErrorIs(t, err, ErrBatchImageTooManyOutputImages)
		require.Empty(t, repo.jobs)
		require.Empty(t, queue.enqueued)
		require.Empty(t, gemini.submits)
		require.Empty(t, svc.BillingRepo.(*fakeBatchImageBillingRepo).reserves)
	})

	t.Run("rejects too many reference images across request", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		svc.Config.BatchImage.MaxReferenceImagesPerJob = 3
		req := validBatchImageSubmitRequest()
		req.Model = "gemini-2.5-flash-image"
		req.Items[0].ReferenceImages = []BatchImageReferenceInput{
			{MimeType: "image/png", Data: []byte("1")},
			{MimeType: "image/png", Data: []byte("2")},
		}
		req.Items[1].ReferenceImages = []BatchImageReferenceInput{
			{MimeType: "image/png", Data: []byte("3")},
			{MimeType: "image/png", Data: []byte("4")},
		}

		_, err := svc.Submit(ctx, testBatchImageOwner(), req, "")
		require.ErrorIs(t, err, ErrBatchImageTooManyReferenceImages)
	})

	t.Run("rejects too much inline reference image data across request", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		svc.Config.BatchImage.MaxReferenceImagesPerJob = 10
		svc.Config.BatchImage.MaxReferenceInlineBytesPerJob = 4
		req := validBatchImageSubmitRequest()
		req.Model = "gemini-2.5-flash-image"
		req.Items[0].ReferenceImages = []BatchImageReferenceInput{{MimeType: "image/png", Data: []byte("123")}}
		req.Items[1].ReferenceImages = []BatchImageReferenceInput{{MimeType: "image/png", Data: []byte("456")}}

		_, err := svc.Submit(ctx, testBatchImageOwner(), req, "")
		require.ErrorIs(t, err, ErrBatchImageReferenceImagesTooLarge)
	})

	t.Run("selects requested provider", func(t *testing.T) {
		svc, _, _, gemini, vertex := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		req.Provider = BatchImageProviderVertex

		got, err := svc.Submit(ctx, testBatchImageOwner(), req, "")
		require.NoError(t, err)
		require.Equal(t, BatchImageProviderVertex, got.Provider)
		require.Empty(t, gemini.submits)
		require.Len(t, vertex.submits, 1)
	})

	t.Run("insufficient balance rejects before provider submit", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		billing := &fakeBatchImageBillingRepo{err: ErrBatchImageInsufficientBalance}
		svc.BillingRepo = billing

		_, err := svc.Submit(ctx, testBatchImageOwner(), validBatchImageSubmitRequest(), "")
		require.ErrorIs(t, err, ErrBatchImageInsufficientBalance)
		require.Empty(t, queue.enqueued)
		require.Empty(t, gemini.submits)
		require.Len(t, billing.reserves, 1)
		require.Empty(t, billing.releases)
		require.Len(t, repo.jobs, 1)
		for _, job := range repo.jobs {
			require.Equal(t, BatchImageJobStatusFailed, job.Status)
			require.Equal(t, "INSUFFICIENT_BALANCE", batchImageDerefString(job.LastErrorCode))
			require.NotNil(t, job.UserDeletedAt)
		}
	})

	t.Run("provider failure marks failed and does not enqueue", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		gemini.submitErr = errors.New("projects/secret-provider-job failed")
		billing := svc.BillingRepo.(*fakeBatchImageBillingRepo)

		_, err := svc.Submit(ctx, testBatchImageOwner(), validBatchImageSubmitRequest(), "")
		require.ErrorIs(t, err, ErrBatchImageProviderSubmitFailed)
		require.Empty(t, queue.enqueued)
		require.Len(t, billing.reserves, 1)
		require.Len(t, billing.releases, 1)
		require.Equal(t, BatchImageReleaseRequestID(billing.reserves[0].BatchID), billing.releases[0].RequestID)
		require.Len(t, repo.jobs, 1)
		for _, job := range repo.jobs {
			require.Equal(t, BatchImageJobStatusFailed, job.Status)
			require.Equal(t, "PROVIDER_SUBMIT_FAILED", batchImageDerefString(job.LastErrorCode))
			require.Equal(t, "upstream provider operation failed", batchImageDerefString(job.LastErrorMessage))
			require.NotNil(t, job.UserDeletedAt)
			for _, item := range repo.items[job.BatchID] {
				require.Equal(t, BatchImageItemStatusFailed, item.Status)
				require.Equal(t, "PROVIDER_SUBMIT_FAILED", batchImageDerefString(item.ErrorCode))
				require.Equal(t, "upstream provider operation failed", batchImageDerefString(item.ErrorMessage))
			}
		}
	})

	t.Run("provider failure cleanup survives client context cancellation", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		gemini.submitErr = context.Canceled
		billing := svc.BillingRepo.(*fakeBatchImageBillingRepo)
		billing.requireLiveReleaseContext = true
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := svc.Submit(cancelled, testBatchImageOwner(), validBatchImageSubmitRequest(), "")

		require.ErrorIs(t, err, ErrBatchImageProviderSubmitFailed)
		require.Empty(t, queue.enqueued)
		require.Len(t, billing.releases, 1)
		for _, job := range repo.jobs {
			require.Equal(t, BatchImageJobStatusFailed, job.Status)
			require.NotNil(t, job.UserDeletedAt)
			for _, item := range repo.items[job.BatchID] {
				require.Equal(t, BatchImageItemStatusFailed, item.Status)
			}
		}
	})

	t.Run("provider submit survives client disconnect after durable job creation", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		providerStarted := make(chan struct{})
		providerRelease := make(chan struct{})
		gemini.submitHook = func(providerCtx context.Context) error {
			close(providerStarted)
			select {
			case <-providerCtx.Done():
				return providerCtx.Err()
			case <-providerRelease:
				return nil
			}
		}
		callerCtx, cancelCaller := context.WithCancel(context.Background())
		req := validBatchImageSubmitRequest()
		type submitResult struct {
			batch *BatchImagePublicBatch
			err   error
		}
		result := make(chan submitResult, 1)
		go func() {
			batch, err := svc.Submit(
				callerCtx,
				testBatchImageOwner(),
				req,
				"client-disconnect",
			)
			result <- submitResult{batch: batch, err: err}
		}()

		<-providerStarted
		cancelCaller()
		pending, err := svc.FindIdempotentSubmit(
			context.Background(),
			testBatchImageOwner(),
			req,
			"client-disconnect",
		)
		require.Nil(t, pending)
		require.ErrorIs(t, err, ErrBatchImageSubmitPending)
		close(providerRelease)
		got := <-result

		require.NoError(t, got.err)
		require.NotNil(t, got.batch)
		require.Equal(t, BatchImageJobStatusSubmitted, repo.jobs[got.batch.ID].Status)
		require.Equal(t, "providers/gemini_api/job", batchImageDerefString(repo.jobs[got.batch.ID].ProviderJobName))
		require.Equal(t, []string{got.batch.ID}, queue.enqueued)
		replayed, err := svc.FindIdempotentSubmit(
			context.Background(),
			testBatchImageOwner(),
			req,
			"client-disconnect",
		)
		require.NoError(t, err)
		require.Equal(t, got.batch.ID, replayed.ID)
		require.Len(t, gemini.submits, 1)
	})

	t.Run("committed provider submit survives lost commit acknowledgement", func(t *testing.T) {
		svc, repo, queue, _, _ := newTestBatchImagePublicService(true)
		store := newFakeOpenAIImageBatchStore()
		provider := NewOpenAIImagesBatchProvider(store, nil, testOpenAIImageBatchObjectPrefix)
		svc.ProviderRegistry = NewBatchImageProviderRegistry(provider)
		svc.AccountRepo = &publicBatchImageAccountRepo{accounts: []Account{{
			ID:          303,
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Concurrency: 1,
			Credentials: map[string]any{"api_key": "test-secret"},
		}}}
		repo.providerSubmitErr = errors.New("commit acknowledgement lost")
		repo.providerSubmitErrAfterCommit = true
		req := validBatchImageSubmitRequest()
		req.Provider = BatchImageProviderOpenAI
		req.Model = "gpt-image-2.5-sunburst"

		got, err := svc.Submit(ctx, testBatchImageOwner(), req, "lost-commit-ack")
		require.NoError(t, err)
		require.NotNil(t, got)
		require.Equal(t, BatchImageProviderOpenAI, got.Provider)
		require.Equal(t, BatchImageJobStatusSubmitted, repo.jobs[got.ID].Status)
		require.Equal(t, []string{got.ID}, queue.enqueued)

		manifestExists, err := store.Exists(ctx, provider.inputKey(got.ID))
		require.NoError(t, err)
		require.True(t, manifestExists)
		cancelExists, err := store.Exists(ctx, provider.cancelKey(got.ID))
		require.NoError(t, err)
		require.False(t, cancelExists)
	})

	t.Run("confirmed uncommitted provider submit is aborted", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		updateErr := errors.New("provider submit transaction rejected")
		repo.providerSubmitErr = updateErr

		got, err := svc.Submit(ctx, testBatchImageOwner(), validBatchImageSubmitRequest(), "uncommitted-submit")
		require.Nil(t, got)
		require.ErrorIs(t, err, updateErr)
		require.Empty(t, queue.enqueued)
		require.Equal(t, 1, gemini.cancelCount)
		require.Equal(t, []CleanupTarget{CleanupTargetInput}, gemini.cleanupTargets)
		for _, job := range repo.jobs {
			require.Equal(t, BatchImageJobStatusUploading, job.Status)
			require.Empty(t, batchImageDerefString(job.ProviderJobName))
		}
	})

	t.Run("uncertain provider submit keeps provider objects and schedules recovery", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		repo.providerSubmitErr = errors.New("provider submit commit response lost")
		repo.getBatchImageJobByBatchIDErr = errors.New("database temporarily unavailable")
		repo.providerSubmitErrAfterCommit = true

		got, err := svc.Submit(ctx, testBatchImageOwner(), validBatchImageSubmitRequest(), "uncertain-submit")
		require.Nil(t, got)
		require.ErrorIs(t, err, ErrBatchImageSubmitPending)
		require.Equal(t, 0, gemini.cancelCount)
		require.Empty(t, gemini.cleanupTargets)
		require.Len(t, queue.enqueued, 1)
	})

	t.Run("unresolved commit with stale uploading read preserves provider objects", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		repo.providerSubmitErr = errors.New("provider submit commit still resolving")
		repo.providerSubmitCommitUncertain = true

		got, err := svc.Submit(ctx, testBatchImageOwner(), validBatchImageSubmitRequest(), "stale-confirmation-read")
		require.Nil(t, got)
		require.ErrorIs(t, err, ErrBatchImageSubmitPending)
		require.Equal(t, 0, gemini.cancelCount)
		require.Empty(t, gemini.cleanupTargets)
		require.Len(t, queue.enqueued, 1)
		for _, job := range repo.jobs {
			require.Equal(t, BatchImageJobStatusUploading, job.Status)
			require.Empty(t, batchImageDerefString(job.ProviderJobName))
		}
	})

	t.Run("provider failure with release failure enqueues billing retry", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		gemini.submitErr = errors.New("projects/secret-provider-job failed")
		billing := svc.BillingRepo.(*fakeBatchImageBillingRepo)
		billing.releaseErr = errors.New("billing database timeout")

		_, err := svc.Submit(ctx, testBatchImageOwner(), validBatchImageSubmitRequest(), "")
		require.ErrorIs(t, err, ErrBatchImageBillingHoldFailed)
		require.Len(t, billing.reserves, 1)
		require.Len(t, billing.releases, 1)
		require.Len(t, repo.jobs, 1)
		for _, job := range repo.jobs {
			require.Equal(t, BatchImageJobStatusFailed, job.Status)
			require.Equal(t, "BILLING_RELEASE_FAILED", batchImageDerefString(job.LastErrorCode))
			require.Equal(t, []string{job.BatchID}, queue.enqueued)
		}
	})

	t.Run("queue failure is recorded after provider submit", func(t *testing.T) {
		svc, repo, queue, _, _ := newTestBatchImagePublicService(true)
		queue.err = errors.New("redis unavailable")
		billing := svc.BillingRepo.(*fakeBatchImageBillingRepo)

		_, err := svc.Submit(ctx, testBatchImageOwner(), validBatchImageSubmitRequest(), "")
		require.ErrorIs(t, err, ErrBatchImageQueueFailed)
		require.Len(t, billing.reserves, 1)
		require.Empty(t, billing.releases)
		require.Len(t, repo.jobs, 1)
		for _, job := range repo.jobs {
			require.Equal(t, BatchImageJobStatusSubmitted, job.Status)
			require.Equal(t, "QUEUE_FAILED", batchImageDerefString(job.LastErrorCode))
			require.Contains(t, repo.events[job.BatchID], "queue_failed")
		}
	})

	t.Run("idempotency returns same batch without provider resubmit", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		req.SessionID = batchImageStringPtr("original-session")

		first, err := svc.Submit(ctx, testBatchImageOwner(), req, "client-key")
		require.NoError(t, err)
		req.SessionID = batchImageStringPtr("retry-session")
		second, err := svc.Submit(ctx, testBatchImageOwner(), req, "client-key")
		require.NoError(t, err)

		require.Equal(t, first.ID, second.ID)
		require.Equal(t, "original-session", batchImageDerefString(repo.jobs[first.ID].SessionID))
		require.Len(t, gemini.submits, 1)
		require.Equal(t, []string{first.ID}, queue.enqueued)
	})

	t.Run("idempotency conflict rejects changed request", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		first, err := svc.Submit(ctx, testBatchImageOwner(), req, "client-key")
		require.NoError(t, err)

		req.Items[0].Prompt = "diff"
		second, err := svc.Submit(ctx, testBatchImageOwner(), req, "client-key")
		require.Nil(t, second)
		require.ErrorIs(t, err, ErrBatchImageIdempotencyConflict)
		require.NotEmpty(t, first.ID)
	})

	t.Run("idempotency preflight returns a provider-backed batch without side effects", func(t *testing.T) {
		svc, _, queue, gemini, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		first, err := svc.Submit(ctx, testBatchImageOwner(), req, "preflight-client-key")
		require.NoError(t, err)

		replayed, err := svc.FindIdempotentSubmit(
			ctx,
			testBatchImageOwner(),
			req,
			"preflight-client-key",
		)

		require.NoError(t, err)
		require.NotNil(t, replayed)
		require.Equal(t, first.ID, replayed.ID)
		require.Len(t, gemini.submits, 1)
		require.Equal(t, []string{first.ID}, queue.enqueued)
	})

	t.Run("idempotency does not expose a pre-provider upload as accepted", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		normalized, normalizeErr := svc.validateSubmitRequest(req)
		require.NoError(t, normalizeErr)
		apiKeyID := int64(22)
		key := "pending-client-key"
		requestHash := hashBatchImageIdempotencyRequest(normalized, false)
		repo.jobs["imgbatch_pending_submit"] = &BatchImageJob{
			BatchID:        "imgbatch_pending_submit",
			UserID:         11,
			APIKeyID:       &apiKeyID,
			Status:         BatchImageJobStatusUploading,
			Provider:       BatchImageProviderGeminiAPI,
			Model:          req.Model,
			TaskName:       normalized.TaskName,
			IdempotencyKey: batchImageStringPtr(key),
			RequestHash:    batchImageStringPtr(requestHash),
			CreatedAt:      time.Now(),
		}

		replayed, err := svc.FindIdempotentSubmit(
			ctx,
			testBatchImageOwner(),
			req,
			key,
		)

		require.Nil(t, replayed)
		require.ErrorIs(t, err, ErrBatchImageSubmitPending)
		_, err = svc.Submit(ctx, testBatchImageOwner(), req, key)
		require.ErrorIs(t, err, ErrBatchImageSubmitPending)
		require.Empty(t, gemini.submits)
		require.Empty(t, queue.enqueued)
	})

	t.Run("idempotency reports a failed pre-provider attempt as failed", func(t *testing.T) {
		svc, repo, _, _, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		normalized, normalizeErr := svc.validateSubmitRequest(req)
		require.NoError(t, normalizeErr)
		apiKeyID := int64(22)
		key := "failed-client-key"
		requestHash := hashBatchImageIdempotencyRequest(normalized, false)
		repo.jobs["imgbatch_failed_submit"] = &BatchImageJob{
			BatchID:        "imgbatch_failed_submit",
			UserID:         11,
			APIKeyID:       &apiKeyID,
			Status:         BatchImageJobStatusFailed,
			Provider:       BatchImageProviderGeminiAPI,
			Model:          req.Model,
			TaskName:       normalized.TaskName,
			IdempotencyKey: batchImageStringPtr(key),
			RequestHash:    batchImageStringPtr(requestHash),
			CreatedAt:      time.Now(),
		}

		replayed, err := svc.FindIdempotentSubmit(
			ctx,
			testBatchImageOwner(),
			req,
			key,
		)

		require.Nil(t, replayed)
		require.ErrorIs(t, err, ErrBatchImagePreviousSubmitFailed)
	})

	t.Run("idempotency insert race recovers the winning batch", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		normalized, err := svc.validateSubmitRequest(req)
		require.NoError(t, err)

		apiKeyID := int64(22)
		requestHash := hashBatchImageIdempotencyRequest(normalized, false)
		winner := &BatchImageJob{
			BatchID:         "imgbatch_idempotency_winner",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			Status:          BatchImageJobStatusSubmitted,
			Provider:        BatchImageProviderGeminiAPI,
			Model:           req.Model,
			ProviderJobName: batchImageStringPtr("provider-idempotency-winner"),
			TaskName:        normalized.TaskName,
			IdempotencyKey:  batchImageStringPtr("client-key"),
			RequestHash:     batchImageStringPtr(requestHash),
			CreatedAt:       time.Now(),
		}
		repo.jobs[winner.BatchID] = winner
		svc.Repo = &idempotencyRaceBatchImageRepository{
			fakeBatchImageRepository: repo,
			initialLookupMiss:        true,
		}

		got, err := svc.Submit(ctx, testBatchImageOwner(), req, "client-key")
		require.NoError(t, err)
		require.Equal(t, winner.BatchID, got.ID)
		require.Equal(t, []string{winner.BatchID}, queue.enqueued)
		require.Empty(t, gemini.submits)
		require.Empty(t, svc.BillingRepo.(*fakeBatchImageBillingRepo).reserves)
	})

	t.Run("idempotency ignores generated task name and matches legacy hashes", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		req := validBatchImageSubmitRequest()
		normalized, err := svc.validateSubmitRequest(req)
		require.NoError(t, err)

		firstGenerated := normalized
		firstGenerated.TaskName = "2026-07-26 15:00:00"
		secondGenerated := normalized
		secondGenerated.TaskName = "2026-07-26 15:00:01"
		require.Equal(
			t,
			hashBatchImageIdempotencyRequest(firstGenerated, false),
			hashBatchImageIdempotencyRequest(secondGenerated, false),
		)

		apiKeyID := int64(22)
		legacyHash := HashBatchImageSubmitRequest(firstGenerated)
		repo.jobs["imgbatch_legacy_idempotency"] = &BatchImageJob{
			BatchID:         "imgbatch_legacy_idempotency",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			Status:          BatchImageJobStatusSubmitted,
			Provider:        BatchImageProviderGeminiAPI,
			Model:           req.Model,
			ProviderJobName: batchImageStringPtr("provider-legacy-idempotency"),
			TaskName:        firstGenerated.TaskName,
			IdempotencyKey:  batchImageStringPtr("legacy-client-key"),
			RequestHash:     batchImageStringPtr(legacyHash),
			CreatedAt:       time.Now(),
		}

		got, err := svc.Submit(ctx, testBatchImageOwner(), req, "legacy-client-key")
		require.NoError(t, err)
		require.Equal(t, "imgbatch_legacy_idempotency", got.ID)
		require.Equal(t, []string{"imgbatch_legacy_idempotency"}, queue.enqueued)
		require.Empty(t, gemini.submits)
	})

	t.Run("public response does not expose internals", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		got, err := svc.Submit(ctx, testBatchImageOwner(), validBatchImageSubmitRequest(), "")
		require.NoError(t, err)

		body, err := json.Marshal(got)
		require.NoError(t, err)
		requireBatchImagePublicJSONHasNoInternals(t, string(body))
	})
}

func TestBatchImagePublicServiceOpenAIModelRoutingAndSourceTier(t *testing.T) {
	ctx := context.Background()
	svc, repo, _, _, _ := newTestBatchImagePublicService(true)
	openAI := &publicBatchImageProvider{name: BatchImageProviderOpenAI}
	svc.ProviderRegistry = NewBatchImageProviderRegistry(openAI)
	account := testBatchImageAccount(404, AccountTypeOAuth)
	account.Platform = PlatformOpenAI
	account.Credentials["model_mapping"] = map[string]any{
		"gpt-image-2.5-sunburst": "gpt-image-2.5-sunburst",
	}
	svc.AccountRepo = &publicBatchImageAccountRepo{accounts: []Account{account}}
	svc.Config.ImageUpscale = config.ImageUpscaleConfig{
		Enabled:          true,
		BaseURL:          "https://upscale.example.test",
		APIKeyVaultRef:   "vault://secret/data/infrastructure/upscale#api_key",
		VaultAgentSocket: imageUpscaleVaultSocket,
	}

	request := BatchImageSubmitRequest{
		Model:   "gpt-image-2.5-sunburst",
		Quality: " HIGH ", Complexity: "medium", Background: "opaque",
		AspectRatio: "16:9",
		ImageSize:   "2K",
		SharedReferenceImages: []BatchImageSharedReferenceInput{
			{SharedReferenceID: "product", MimeType: "image/png", Data: []byte("shared-product")},
		},
		Items: []BatchImageSubmitItem{
			{
				CustomID: "red",
				Prompt:   "red cup",
				ReferenceImages: []BatchImageReferenceInput{
					{ID: "red-product", Type: "product_truth", SharedReferenceID: "product"},
					{ID: "red-scene", Type: "scene", MimeType: "image/jpeg", Data: []byte("red-scene")},
				},
			},
			{
				CustomID: "blue",
				Prompt:   "blue bag",
				ReferenceImages: []BatchImageReferenceInput{
					{ID: "blue-product", Type: "product_truth", SharedReferenceID: "product"},
					{ID: "blue-scene", Type: "scene", MimeType: "image/jpeg", Data: []byte("blue-scene")},
				},
			},
		},
	}

	created, err := svc.Submit(ctx, testBatchImageOwner(), request, "")
	require.NoError(t, err)
	require.Equal(t, BatchImageProviderOpenAI, created.Provider)
	require.Equal(t, "2K", created.ImageSize)
	require.Len(t, openAI.submits, 1)
	providerInput := openAI.submits[0]
	require.Equal(t, ImageBillingSize1K, providerInput.ImageSize)
	require.True(t, providerInput.ExplicitImageConfig)
	require.Equal(t, "high", providerInput.Quality)
	require.Equal(t, "medium", providerInput.Complexity)
	require.Equal(t, "opaque", providerInput.Background)
	require.Equal(t, "16:9", providerInput.AspectRatio)
	require.Len(t, providerInput.Items, 2)
	require.Equal(t, "red cup", providerInput.Items[0].Prompt)
	require.Equal(t, []byte("shared-product"), providerInput.Items[0].ReferenceImages[0].Data)
	require.Equal(t, []byte("red-scene"), providerInput.Items[0].ReferenceImages[1].Data)
	require.Equal(t, "blue bag", providerInput.Items[1].Prompt)
	require.Equal(t, []byte("shared-product"), providerInput.Items[1].ReferenceImages[0].Data)
	require.Equal(t, []byte("blue-scene"), providerInput.Items[1].ReferenceImages[1].Data)
	require.Equal(t, "2K", repo.jobs[created.ID].ImageSize)
}

func TestBatchImagePublicServiceOneKSendsExplicitSourceImageConfig(t *testing.T) {
	svc, _, _, gemini, _ := newTestBatchImagePublicService(true)
	request := validBatchImageSubmitRequest()
	request.ImageSize = ImageBillingSize1K
	request.AspectRatio = "16:9"

	created, err := svc.Submit(context.Background(), testBatchImageOwner(), request, "")
	require.NoError(t, err)
	require.Equal(t, ImageBillingSize1K, created.ImageSize)
	require.Len(t, gemini.submits, 1)
	require.Equal(t, ImageBillingSize1K, gemini.submits[0].ImageSize)
	require.Equal(t, "16:9", gemini.submits[0].AspectRatio)
	require.True(t, gemini.submits[0].ExplicitImageConfig)
}

func TestBatchImagePublicServiceRejectsUnsupportedOpenAIAspectRatio(t *testing.T) {
	svc, _, _, _, _ := newTestBatchImagePublicService(true)
	request := validBatchImageSubmitRequest()
	request.Model = "gpt-image-2.5-flare"
	request.Provider = BatchImageProviderOpenAI
	request.AspectRatio = "7:3"

	_, err := svc.validateSubmitRequest(request)
	require.ErrorIs(t, err, ErrBatchImageInvalidItems)
	require.Contains(t, err.Error(), "supported aspect ratios: 1:1, 2:3, 3:2, 3:4, 4:3, 4:5, 5:4, 9:16, 16:9, 21:9")
}

func TestBatchImagePublicServiceRejectsProviderModelPlatformMismatch(t *testing.T) {
	svc, _, _, _, _ := newTestBatchImagePublicService(true)

	gptRequest := validBatchImageSubmitRequest()
	gptRequest.Model = "gpt-image-2.5-flare"
	gptRequest.Provider = BatchImageProviderGeminiAPI
	_, err := svc.validateSubmitRequest(gptRequest)
	require.ErrorIs(t, err, ErrBatchImageUnsupportedProvider)

	geminiRequest := validBatchImageSubmitRequest()
	geminiRequest.Provider = BatchImageProviderOpenAI
	_, err = svc.validateSubmitRequest(geminiRequest)
	require.ErrorIs(t, err, ErrBatchImageUnsupportedProvider)

	legacyOpenAIRequest := validBatchImageSubmitRequest()
	legacyOpenAIRequest.Model = "gpt-image-1.5"
	legacyOpenAIRequest.Provider = BatchImageProviderOpenAI
	_, err = svc.validateSubmitRequest(legacyOpenAIRequest)
	require.ErrorIs(t, err, ErrBatchImageInvalidModel)
	require.NotContains(t, defaultBatchImageModelCandidates(), "gpt-image-1.5")
	require.NotContains(t, defaultBatchImageModelCandidates(), "gemini-2.0-flash-exp-image-generation")
	require.NotContains(t, defaultBatchImageModelCandidates(), "gemini-3-pro-image-preview")
	require.NotContains(t, defaultBatchImageModelCandidates(), "gemini-3.1-flash-image-preview")
}

func TestBatchImagePublicServiceProviderPricingRules(t *testing.T) {
	ctx := context.Background()
	billing := NewBillingService(&config.Config{}, nil)
	billing.currencyPolicy.Store(PricingCurrencySettings{
		SettlementCurrency: PricingSettlementCurrencyCNY,
		USDToCNYRate:       6.75,
	})

	t.Run("standard OpenAI group uses wallet price without FX or batch discount", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		svc.Pricing = &BatchImageModelPricingResolver{Resolver: NewModelPricingResolver(nil, billing)}
		groupID := int64(801)
		price2K := 0.603
		svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{
			groupID: {
				ID:                           groupID,
				Platform:                     PlatformOpenAI,
				SubscriptionType:             SubscriptionTypeStandard,
				RateMultiplier:               0.25,
				AllowImageGeneration:         true,
				AllowBatchImageGeneration:    true,
				ImageRateIndependent:         true,
				ImageRateMultiplier:          0.6,
				ImagePrice2K:                 &price2K,
				BatchImageDiscountMultiplier: 0.5,
				BatchImageHoldMultiplier:     0.6,
			},
		}}
		req := validBatchImageSubmitRequest()
		req.Provider = BatchImageProviderOpenAI
		req.Model = "gpt-image-2.5-sunburst"
		req.ImageSize = "2K"
		account := testBatchImageAccount(801, AccountTypeAPIKey)
		account.Platform = PlatformOpenAI

		snapshot, err := svc.resolvePricingSnapshot(ctx, BatchImageOwner{UserID: 11, GroupID: &groupID}, req, BatchImageProviderOpenAI, &account)
		require.NoError(t, err)
		require.Equal(t, PricingSettlementCurrencyCNY, snapshot.Currency)
		require.InDelta(t, 0.603, snapshot.BaseUnitPrice, 1e-12)
		require.InDelta(t, 0.6, snapshot.GroupRateMultiplier, 1e-12)
		require.InDelta(t, 1.0, snapshot.BatchDiscountMultiplier, 1e-12)
		require.InDelta(t, 1.0, snapshot.HoldMultiplier, 1e-12)
		require.InDelta(t, 0.3618, snapshot.BillableUnitPrice, 1e-12)
		require.InDelta(t, 0.3618, snapshot.HoldUnitPrice, 1e-12)
		require.InDelta(t, 0.7236, snapshot.EstimatedCost, 1e-12)
		require.InDelta(t, 0.7236, snapshot.HoldAmount, 1e-12)
	})

	t.Run("Gemini group keeps FX normalization and batch discount", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		svc.Pricing = &BatchImageModelPricingResolver{Resolver: NewModelPricingResolver(nil, billing)}
		groupID := int64(802)
		price1K := 0.134
		svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{
			groupID: {
				ID:                           groupID,
				Platform:                     PlatformGemini,
				SubscriptionType:             SubscriptionTypeStandard,
				RateMultiplier:               1,
				AllowImageGeneration:         true,
				AllowBatchImageGeneration:    true,
				ImagePrice1K:                 &price1K,
				BatchImageDiscountMultiplier: 0.5,
				BatchImageHoldMultiplier:     0.6,
			},
		}}
		req := validBatchImageSubmitRequest()
		req.ImageSize = "1K"
		account := testBatchImageAccount(802, AccountTypeAPIKey)

		snapshot, err := svc.resolvePricingSnapshot(ctx, BatchImageOwner{UserID: 11, GroupID: &groupID}, req, BatchImageProviderGeminiAPI, &account)
		require.NoError(t, err)
		require.Equal(t, PricingSettlementCurrencyCNY, snapshot.Currency)
		require.InDelta(t, 0.9045, snapshot.BaseUnitPrice, 1e-12)
		require.InDelta(t, 0.5, snapshot.BatchDiscountMultiplier, 1e-12)
		require.InDelta(t, 0.6, snapshot.HoldMultiplier, 1e-12)
		require.InDelta(t, 0.45225, snapshot.BillableUnitPrice, 1e-12)
		require.InDelta(t, 0.5427, snapshot.HoldUnitPrice, 1e-12)
	})
}

func TestBatchImagePublicService_List(t *testing.T) {
	ctx := context.Background()
	svc, repo, _, _, _ := newTestBatchImagePublicService(true)
	visibleKeyID := int64(22)
	otherKeyID := int64(23)

	repo.jobs["visible-1"] = &BatchImageJob{
		BatchID:   "visible-1",
		UserID:    11,
		APIKeyID:  &visibleKeyID,
		Status:    BatchImageJobStatusCompleted,
		Provider:  BatchImageProviderVertex,
		Model:     "gemini-3.1-flash-lite-image",
		ItemCount: 1,
		CreatedAt: time.Now(),
	}
	repo.jobs["hidden-other-key"] = &BatchImageJob{
		BatchID:   "hidden-other-key",
		UserID:    11,
		APIKeyID:  &otherKeyID,
		Status:    BatchImageJobStatusCompleted,
		Provider:  BatchImageProviderVertex,
		Model:     "gemini-3.1-flash-lite-image",
		ItemCount: 1,
		CreatedAt: time.Now(),
	}

	got, err := svc.List(ctx, BatchImageOwner{UserID: 11, APIKeyID: visibleKeyID}, BatchImageJobsQuery{Limit: 20})
	require.NoError(t, err)
	require.Equal(t, "list", got.Object)
	require.Len(t, got.Data, 1)
	require.Equal(t, "visible-1", got.Data[0].ID)
	require.False(t, got.HasMore)
}

func TestBatchImageJobToPublicIncludesSanitizedTerminalError(t *testing.T) {
	job := &BatchImageJob{
		BatchID:       "imgbatch_failed_before_provider",
		Status:        BatchImageJobStatusFailed,
		Provider:      BatchImageProviderGeminiAPI,
		Model:         "gemini-3.1-flash-image",
		LastErrorCode: batchImageStringPtr("SUBMIT_STALE_BEFORE_PROVIDER"),
		LastErrorMessage: batchImageStringPtr(
			"submit failed for projects/secret-provider-job",
		),
		CreatedAt: time.Now(),
	}

	got := BatchImageJobToPublic(job)

	require.NotNil(t, got.Error)
	require.Equal(t, "SUBMIT_STALE_BEFORE_PROVIDER", got.Error.Code)
	require.Equal(t, "upstream provider operation failed", got.Error.Message)
	require.Equal(t, "service", got.Error.Source)
}

func TestPublicBatchImageStatusDistinguishesLocalSubmitFromProviderQueue(t *testing.T) {
	require.Equal(t, "submitting", PublicBatchImageStatus(BatchImageJobStatusCreated))
	require.Equal(t, "submitting", PublicBatchImageStatus(BatchImageJobStatusUploading))
	require.Equal(t, "queued", PublicBatchImageStatus(BatchImageJobStatusSubmitted))
	require.Equal(t, "running", PublicBatchImageStatus(BatchImageJobStatusRunning))
}

func TestBatchImagePublicService_ListModels(t *testing.T) {
	ctx := context.Background()

	t.Run("requires explicit account model mapping", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)

		got, err := svc.ListModels(ctx, testBatchImageOwner())
		require.NoError(t, err)
		require.Equal(t, "list", got.Object)
		require.Empty(t, got.Data)
	})

	t.Run("returns priced models from selected account group", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		groupID := int64(7)
		svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{
			groupID: {
				ID:                           groupID,
				Platform:                     PlatformGemini,
				RateMultiplier:               1,
				AllowImageGeneration:         true,
				AllowBatchImageGeneration:    true,
				BatchImageDiscountMultiplier: 0.5,
				BatchImageHoldMultiplier:     0.6,
			},
		}}
		accountRepo := svc.AccountRepo.(*publicBatchImageAccountRepo)
		accountRepo.accounts = []Account{testBatchImageMappedAccount(303, AccountTypeAPIKey, map[string]any{
			"gemini-2.5-flash-image": "gemini-2.5-flash-image",
		})}

		got, err := svc.ListModels(ctx, BatchImageOwner{UserID: 11, APIKeyID: 22, GroupID: &groupID})
		require.NoError(t, err)
		require.Equal(t, []BatchImagePublicModel{{
			ID:       "gemini-2.5-flash-image",
			Object:   "image.batch.model",
			Provider: BatchImageProviderGeminiAPI,
			Prices:   map[string]BatchImageModelPriceRange{"1K": {Min: 0.125, Max: 0.125}, "2K": {Min: 0.125, Max: 0.125}, "4K": {Min: 0.125, Max: 0.125}},
		}, {
			ID:       "gemini-2.5-flash-image",
			Object:   "image.batch.model",
			Provider: BatchImageProviderVertex,
			Prices:   map[string]BatchImageModelPriceRange{"1K": {Min: 0.125, Max: 0.125}, "2K": {Min: 0.125, Max: 0.125}, "4K": {Min: 0.125, Max: 0.125}},
		}}, got.Data)
	})

	t.Run("returns only GPT Image models for an OpenAI group", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		openAI := &publicBatchImageProvider{name: BatchImageProviderOpenAI}
		svc.ProviderRegistry = NewBatchImageProviderRegistry(
			&publicBatchImageProvider{name: BatchImageProviderGeminiAPI},
			openAI,
		)
		groupID := int64(8)
		svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{
			groupID: {
				ID:                        groupID,
				Platform:                  PlatformOpenAI,
				AllowImageGeneration:      true,
				AllowBatchImageGeneration: true,
			},
		}}
		account := testBatchImageMappedAccount(404, AccountTypeOAuth, map[string]any{
			"gpt-image-2.5-flare":    "gpt-image-2.5-flare",
			"gemini-2.5-flash-image": "gemini-2.5-flash-image",
		})
		account.Platform = PlatformOpenAI
		svc.AccountRepo = &publicBatchImageAccountRepo{accounts: []Account{account}}

		got, err := svc.ListModels(ctx, BatchImageOwner{UserID: 11, APIKeyID: 22, GroupID: &groupID})
		require.NoError(t, err)
		require.Equal(t, []BatchImagePublicModel{{
			ID:       "gpt-image-2.5-flare",
			Object:   "image.batch.model",
			Provider: BatchImageProviderOpenAI,
			Prices:   map[string]BatchImageModelPriceRange{"1K": {}, "2K": {}, "4K": {}},
		}}, got.Data)
	})

	t.Run("expands wildcard mappings against batch image candidates", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		accountRepo := svc.AccountRepo.(*publicBatchImageAccountRepo)
		accountRepo.accounts = []Account{testBatchImageMappedAccount(303, AccountTypeAPIKey, map[string]any{
			"gemini-*": "gemini-3.1-flash-lite-image",
		})}

		got, err := svc.ListModels(ctx, testBatchImageOwner())
		require.NoError(t, err)
		require.NotEmpty(t, got.Data)
		ids := make([]string, 0, len(got.Data))
		for _, model := range got.Data {
			ids = append(ids, model.ID)
		}
		require.Contains(t, ids, "gemini-3.1-flash-image")
		require.Contains(t, ids, "gemini-3.1-flash-lite-image")
		require.Contains(t, ids, "gemini-2.5-flash-image")
		require.NotContains(t, ids, "gemini-2.0-flash-exp-image-generation")
		require.NotContains(t, ids, "gemini-3-pro-image-preview")
		require.NotContains(t, ids, "gemini-3.1-flash-image-preview")
	})

	t.Run("filters models without batch image pricing", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		svc.Pricing = &fakeBatchImagePricingResolver{
			unitPrice:     0.25,
			missingModels: map[string]bool{"gemini-3.1-flash-lite-image": true},
		}
		accountRepo := svc.AccountRepo.(*publicBatchImageAccountRepo)
		accountRepo.accounts = []Account{testBatchImageMappedAccount(303, AccountTypeAPIKey, map[string]any{
			"gemini-2.5-flash-image":      "gemini-2.5-flash-image",
			"gemini-3.1-flash-lite-image": "gemini-3.1-flash-lite-image",
		})}

		got, err := svc.ListModels(ctx, testBatchImageOwner())
		require.NoError(t, err)
		ids := make([]string, 0, len(got.Data))
		for _, model := range got.Data {
			ids = append(ids, model.ID)
		}
		require.Contains(t, ids, "gemini-2.5-flash-image")
		require.NotContains(t, ids, "gemini-3.1-flash-lite-image")
	})

	t.Run("rejects when group disables batch image", func(t *testing.T) {
		svc, _, _, _, _ := newTestBatchImagePublicService(true)
		groupID := int64(7)
		svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{
			groupID: {ID: groupID, AllowBatchImageGeneration: false},
		}}

		_, err := svc.ListModels(ctx, BatchImageOwner{UserID: 11, APIKeyID: 22, GroupID: &groupID})
		require.ErrorIs(t, err, ErrBatchImageGroupDisabled)
	})
}

func TestBatchImagePublicService_StatusItemsAndCancel(t *testing.T) {
	ctx := context.Background()

	t.Run("status is owner scoped and maps public status", func(t *testing.T) {
		svc, repo, _, _, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		accountID := int64(101)
		repo.jobs["imgbatch_status"] = &BatchImageJob{
			BatchID:         "imgbatch_status",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderGeminiAPI,
			Model:           "gemini-2.5-flash-image",
			Status:          BatchImageJobStatusIndexing,
			ProviderJobName: batchImageStringPtr("providers/internal/job"),
			CreatedAt:       time.Now(),
		}

		got, err := svc.Get(ctx, testBatchImageOwner(), "imgbatch_status")
		require.NoError(t, err)
		require.Equal(t, "processing_results", got.Status)
		body, err := json.Marshal(got)
		require.NoError(t, err)
		requireBatchImagePublicJSONHasNoInternals(t, string(body))

		_, err = svc.Get(ctx, BatchImageOwner{UserID: 11, APIKeyID: 999}, "imgbatch_status")
		require.ErrorIs(t, err, ErrBatchImageJobNotFound)
	})

	t.Run("items are filtered paginated and sanitized", func(t *testing.T) {
		svc, repo, _, _, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		repo.jobs["imgbatch_items"] = &BatchImageJob{
			BatchID:   "imgbatch_items",
			UserID:    11,
			APIKeyID:  &apiKeyID,
			Provider:  BatchImageProviderGeminiAPI,
			Model:     "gemini-2.5-flash-image",
			Status:    BatchImageJobStatusCompleted,
			CreatedAt: time.Now(),
		}
		sourceObject := "gs://bucket/internal/output.jsonl"
		mime := "image/png"
		ext := "png"
		code := "SAFETY_BLOCKED"
		msg := "blocked in gs://bucket/internal/output.jsonl"
		repo.items["imgbatch_items"] = []CreateBatchImageItemParams{
			{JobID: "imgbatch_items", CustomID: "ok_1", Status: BatchImageItemStatusSuccess, ProviderSourceObject: &sourceObject, MimeType: &mime, FileExtension: &ext, ImageCount: 1},
			{JobID: "imgbatch_items", CustomID: "bad_1", Status: BatchImageItemStatusFailed, ProviderSourceObject: &sourceObject, ErrorCode: &code, ErrorMessage: &msg},
			{JobID: "imgbatch_items", CustomID: "ok_2", Status: BatchImageItemStatusSuccess, MimeType: &mime, FileExtension: &ext, ImageCount: 1},
		}

		page, err := svc.ListItems(ctx, testBatchImageOwner(), "imgbatch_items", BatchImageItemsQuery{Limit: 1})
		require.NoError(t, err)
		require.True(t, page.HasMore)
		require.Len(t, page.Data, 1)
		require.Equal(t, "ok_1", page.Data[0].CustomID)

		filtered, err := svc.ListItems(ctx, testBatchImageOwner(), "imgbatch_items", BatchImageItemsQuery{Status: "failed", Limit: 100})
		require.NoError(t, err)
		require.False(t, filtered.HasMore)
		require.Len(t, filtered.Data, 1)
		require.Equal(t, "failed", filtered.Data[0].Status)
		require.NotNil(t, filtered.Data[0].Error)
		require.Equal(t, batchImageSafetyBlockedPublicMessage, filtered.Data[0].Error.Message)
		require.NotContains(t, filtered.Data[0].Error.Message, "gs://")

		body, err := json.Marshal(filtered)
		require.NoError(t, err)
		requireBatchImagePublicJSONHasNoInternals(t, string(body))
		require.NotContains(t, string(body), "download_url")

		_, err = svc.ListItems(ctx, BatchImageOwner{UserID: 12, APIKeyID: 22}, "imgbatch_items", BatchImageItemsQuery{})
		require.ErrorIs(t, err, ErrBatchImageJobNotFound)
	})

	t.Run("private archive items expose readiness without a false error", func(t *testing.T) {
		marker := batchImageCOSArchiveMarker(1)
		item := BatchImageItemToPublic(&BatchImageItem{
			CustomID:             "archived",
			Status:               BatchImageItemStatusResultAvailable,
			ProviderSourceObject: &marker,
			ImageCount:           1,
		})
		require.Equal(t, BatchImageItemStatusResultAvailable, item.Status)
		require.Nil(t, item.Error)
		require.Equal(t, 1, item.ImageCount)
	})

	t.Run("cancel active job calls provider and waits for confirmed terminal state", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		accountID := int64(101)
		holdAmount := 0.5
		holdID := BatchImageHoldRequestID("imgbatch_cancel")
		repo.jobs["imgbatch_cancel"] = &BatchImageJob{
			BatchID:         "imgbatch_cancel",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderGeminiAPI,
			Model:           "gemini-2.5-flash-image",
			Status:          BatchImageJobStatusSubmitted,
			ProviderJobName: batchImageStringPtr("providers/internal/job"),
			EstimatedCost:   holdAmount,
			HoldAmount:      &holdAmount,
			HoldID:          &holdID,
			CreatedAt:       time.Now(),
		}

		got, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_cancel")
		require.NoError(t, err)
		require.Equal(t, "queued", got.Status)
		require.Equal(t, 1, gemini.cancelCount)
		require.Equal(t, 1, gemini.getCount)
		billing := svc.BillingRepo.(*fakeBatchImageBillingRepo)
		require.Empty(t, billing.releases)
		require.Equal(t, []string{"imgbatch_cancel"}, queue.ensured)
		require.Equal(t, 1, queue.lockAttempts)
		require.Equal(t, 1, queue.lockReleaseCount)
		require.Equal(t, BatchImageJobStatusSubmitted, repo.jobs["imgbatch_cancel"].Status)
		require.Contains(t, repo.events["imgbatch_cancel"], "job_cancel_requested")
	})

	t.Run("remote success is restored for delivery instead of cancelled", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		accountID := int64(101)
		holdAmount := 0.5
		holdID := BatchImageHoldRequestID("imgbatch_remote_success")
		repo.jobs["imgbatch_remote_success"] = &BatchImageJob{
			BatchID:         "imgbatch_remote_success",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderGeminiAPI,
			Model:           "gemini-3.1-flash-image",
			Status:          BatchImageJobStatusSubmitted,
			ProviderJobName: batchImageStringPtr("providers/internal/job"),
			HoldAmount:      &holdAmount,
			HoldID:          &holdID,
			CreatedAt:       time.Now(),
		}
		gemini.getStatuses = []*BatchProviderStatus{{
			InternalState:     BatchProviderStateSucceeded,
			RawState:          "JOB_STATE_SUCCEEDED",
			ProviderOutputRef: "gs://private/output/result.jsonl",
		}}

		got, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_remote_success")
		require.NoError(t, err)
		require.Equal(t, "queued", got.Status)
		require.Zero(t, gemini.cancelCount)
		require.Equal(t, 1, gemini.getCount)
		require.Empty(t, gemini.submits)
		require.Equal(t, []string{"imgbatch_remote_success"}, queue.ensured)
		require.Equal(t, "gs://private/output/result.jsonl", batchImageDerefString(repo.jobs["imgbatch_remote_success"].ProviderOutputRef))
		require.Equal(t, BatchImageJobStatusSubmitted, repo.jobs["imgbatch_remote_success"].Status)
		require.Empty(t, svc.BillingRepo.(*fakeBatchImageBillingRepo).releases)
		body, marshalErr := json.Marshal(got)
		require.NoError(t, marshalErr)
		require.NotContains(t, string(body), "gs://")
	})

	t.Run("cancel race that reaches remote success restores the existing result", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		accountID := int64(101)
		repo.jobs["imgbatch_cancel_race"] = &BatchImageJob{
			BatchID:         "imgbatch_cancel_race",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderGeminiAPI,
			Model:           "gemini-3.1-flash-image",
			Status:          BatchImageJobStatusSubmitted,
			ProviderJobName: batchImageStringPtr("providers/internal/job"),
			CreatedAt:       time.Now(),
		}
		gemini.getStatuses = []*BatchProviderStatus{
			{InternalState: BatchProviderStateRunning, RawState: "JOB_STATE_RUNNING"},
			{InternalState: BatchProviderStateSucceeded, RawState: "JOB_STATE_SUCCEEDED", ProviderOutputRef: "gs://private/output/race.jsonl"},
		}
		gemini.cancelErr = errors.New("projects/private/jobs/secret is already complete")

		got, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_cancel_race")
		require.NoError(t, err)
		require.Equal(t, "queued", got.Status)
		require.Equal(t, 1, gemini.cancelCount)
		require.Equal(t, 2, gemini.getCount)
		require.Empty(t, gemini.submits)
		require.Equal(t, []string{"imgbatch_cancel_race"}, queue.ensured)
		require.Equal(t, "gs://private/output/race.jsonl", batchImageDerefString(repo.jobs["imgbatch_cancel_race"].ProviderOutputRef))
		require.Empty(t, svc.BillingRepo.(*fakeBatchImageBillingRepo).releases)
	})

	t.Run("remote terminal reconciliation fails closed when queue repair fails", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		accountID := int64(101)
		repo.jobs["imgbatch_queue_failure"] = &BatchImageJob{
			BatchID:         "imgbatch_queue_failure",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderGeminiAPI,
			Model:           "gemini-3.1-flash-image",
			Status:          BatchImageJobStatusSubmitted,
			ProviderJobName: batchImageStringPtr("providers/internal/job"),
			CreatedAt:       time.Now(),
		}
		gemini.getStatuses = []*BatchProviderStatus{{InternalState: BatchProviderStateSucceeded}}
		queue.ensureErr = errors.New("redis private topology unavailable")

		_, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_queue_failure")
		require.ErrorIs(t, err, ErrBatchImageCancelFailed)
		require.Zero(t, gemini.cancelCount)
		require.NotContains(t, infraerrors.Message(err), "redis")
	})

	t.Run("indexing job continues without another provider cancellation", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		accountID := int64(101)
		repo.jobs["imgbatch_indexing"] = &BatchImageJob{
			BatchID:         "imgbatch_indexing",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderGeminiAPI,
			Model:           "gemini-3.1-flash-image",
			Status:          BatchImageJobStatusIndexing,
			ProviderJobName: batchImageStringPtr("providers/internal/job"),
			CreatedAt:       time.Now(),
		}

		got, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_indexing")
		require.NoError(t, err)
		require.Equal(t, "processing_results", got.Status)
		require.Zero(t, gemini.getCount)
		require.Zero(t, gemini.cancelCount)
		require.Equal(t, []string{"imgbatch_indexing"}, queue.ensured)
	})

	t.Run("job lock conflict fails closed before touching the provider", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		accountID := int64(101)
		repo.jobs["imgbatch_locked"] = &BatchImageJob{
			BatchID:         "imgbatch_locked",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderGeminiAPI,
			Status:          BatchImageJobStatusSubmitted,
			ProviderJobName: batchImageStringPtr("providers/internal/job"),
			CreatedAt:       time.Now(),
		}
		queue.lockAcquired = false

		_, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_locked")
		require.ErrorIs(t, err, ErrBatchImageCancelFailed)
		require.Zero(t, gemini.getCount)
		require.Zero(t, gemini.cancelCount)
		require.Empty(t, queue.ensured)
	})

	t.Run("durable local cancel intent is accepted while worker holds job lock", func(t *testing.T) {
		svc, repo, queue, _, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		accountID := int64(101)
		baseProvider := &publicBatchImageProvider{name: BatchImageProviderOpenAI}
		openAI := &publicDurableCancelProvider{publicBatchImageProvider: baseProvider}
		svc.ProviderRegistry = NewBatchImageProviderRegistry(openAI)
		repo.jobs["imgbatch_openai_locked"] = &BatchImageJob{
			BatchID:         "imgbatch_openai_locked",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderOpenAI,
			Model:           "gpt-image-2.5-sunburst",
			Status:          BatchImageJobStatusSubmitted,
			ProviderJobName: batchImageStringPtr("openai-images:imgbatch_openai_locked"),
			CreatedAt:       time.Now(),
		}
		queue.lockAcquired = false

		got, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_openai_locked")
		require.NoError(t, err)
		require.Equal(t, "queued", got.Status)
		require.Equal(t, 1, openAI.persistCount)
		require.Zero(t, baseProvider.getCount)
		require.Zero(t, baseProvider.cancelCount)
		require.Empty(t, queue.ensured)
		require.Contains(t, repo.events["imgbatch_openai_locked"], "job_cancel_requested")
	})

	t.Run("refreshes the job lock while provider status is blocked", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		accountID := int64(101)
		repo.jobs["imgbatch_slow_status"] = &BatchImageJob{
			BatchID:         "imgbatch_slow_status",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderGeminiAPI,
			Status:          BatchImageJobStatusSubmitted,
			ProviderJobName: batchImageStringPtr("providers/internal/job"),
			CreatedAt:       time.Now(),
		}
		// A one-second lease exercises the production boundary where the refresh
		// interval must remain strictly shorter than the lock TTL.
		svc.Config.BatchImage.JobLockTTLSeconds = 1
		providerStarted := make(chan struct{})
		providerContinue := make(chan struct{})
		queue.lockRefreshCh = make(chan struct{}, 1)
		gemini.getHook = func(ctx context.Context) {
			close(providerStarted)
			select {
			case <-providerContinue:
			case <-ctx.Done():
			}
		}
		type cancelResult struct {
			batch *BatchImagePublicBatch
			err   error
		}
		resultCh := make(chan cancelResult, 1)
		go func() {
			batch, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_slow_status")
			resultCh <- cancelResult{batch: batch, err: err}
		}()

		select {
		case <-providerStarted:
		case <-time.After(time.Second):
			t.Fatal("provider status check did not start")
		}
		select {
		case <-queue.lockRefreshCh:
		case <-time.After(900 * time.Millisecond):
			t.Fatal("cancel lock was not refreshed before its TTL elapsed")
		}
		close(providerContinue)
		result := <-resultCh
		require.NoError(t, result.err)
		require.NotNil(t, result.batch)
		require.Equal(t, 1, gemini.cancelCount)
		require.Equal(t, 1, queue.lockReleaseCount)
	})

	t.Run("lost job lock cancels provider status and fails closed", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		accountID := int64(101)
		repo.jobs["imgbatch_lost_lock"] = &BatchImageJob{
			BatchID:         "imgbatch_lost_lock",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderGeminiAPI,
			Status:          BatchImageJobStatusSubmitted,
			ProviderJobName: batchImageStringPtr("providers/internal/job"),
			CreatedAt:       time.Now(),
		}
		svc.Config.BatchImage.JobLockTTLSeconds = 1
		providerStarted := make(chan struct{})
		queue.lockRefreshErr = ErrBatchImageLockNotAcquired
		gemini.getHook = func(ctx context.Context) {
			close(providerStarted)
			<-ctx.Done()
		}
		resultCh := make(chan error, 1)
		go func() {
			_, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_lost_lock")
			resultCh <- err
		}()

		select {
		case <-providerStarted:
		case <-time.After(time.Second):
			t.Fatal("provider status check did not start")
		}
		select {
		case err := <-resultCh:
			require.ErrorIs(t, err, ErrBatchImageCancelFailed)
		case <-time.After(2 * time.Second):
			t.Fatal("cancel did not stop after losing its job lock")
		}
		require.Zero(t, gemini.cancelCount)
		require.Empty(t, queue.ensured)
		require.Equal(t, 1, queue.lockReleaseCount)
	})

	t.Run("provider-backed cancel requires strict queue repair support", func(t *testing.T) {
		svc, repo, queue, gemini, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		accountID := int64(101)
		repo.jobs["imgbatch_legacy_queue"] = &BatchImageJob{
			BatchID:         "imgbatch_legacy_queue",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderGeminiAPI,
			Status:          BatchImageJobStatusSubmitted,
			ProviderJobName: batchImageStringPtr("providers/internal/job"),
			CreatedAt:       time.Now(),
		}
		svc.Queue = &publicBatchImageQueueWithoutEnsurer{BatchImageQueue: queue}

		_, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_legacy_queue")
		require.ErrorIs(t, err, ErrBatchImageCancelFailed)
		require.Zero(t, gemini.getCount)
		require.Zero(t, gemini.cancelCount)
	})

	t.Run("cancel terminal job is idempotent", func(t *testing.T) {
		svc, repo, _, gemini, _ := newTestBatchImagePublicService(true)
		apiKeyID := int64(22)
		repo.jobs["imgbatch_done"] = &BatchImageJob{
			BatchID:   "imgbatch_done",
			UserID:    11,
			APIKeyID:  &apiKeyID,
			Provider:  BatchImageProviderGeminiAPI,
			Model:     "gemini-2.5-flash-image",
			Status:    BatchImageJobStatusCompleted,
			CreatedAt: time.Now(),
		}

		got, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_done")
		require.NoError(t, err)
		require.Equal(t, "completed", got.Status)
		require.Zero(t, gemini.cancelCount)
	})

	t.Run("cancel hides provider raw errors behind public error", func(t *testing.T) {
		svc, repo, _, gemini, _ := newTestBatchImagePublicService(true)
		gemini.cancelErr = errors.New("projects/secret-provider-job not found")
		apiKeyID := int64(22)
		accountID := int64(101)
		repo.jobs["imgbatch_cancel_error"] = &BatchImageJob{
			BatchID:         "imgbatch_cancel_error",
			UserID:          11,
			APIKeyID:        &apiKeyID,
			AccountID:       &accountID,
			Provider:        BatchImageProviderGeminiAPI,
			Model:           "gemini-2.5-flash-image",
			Status:          BatchImageJobStatusSubmitted,
			ProviderJobName: batchImageStringPtr("providers/internal/job"),
			CreatedAt:       time.Now(),
		}

		_, err := svc.Cancel(ctx, testBatchImageOwner(), "imgbatch_cancel_error")
		require.ErrorIs(t, err, ErrBatchImageCancelFailed)
		require.Equal(t, "BATCH_IMAGE_CANCEL_FAILED", infraerrors.Reason(err))
		require.NotContains(t, infraerrors.Message(err), "projects/")
	})
}

func newTestBatchImagePublicService(enabled bool) (*BatchImagePublicService, *fakeBatchImageRepository, *publicBatchImageQueue, *publicBatchImageProvider, *publicBatchImageProvider) {
	repo := newFakeBatchImageRepository()
	queue := &publicBatchImageQueue{lockAcquired: true}
	gemini := &publicBatchImageProvider{name: BatchImageProviderGeminiAPI}
	vertex := &publicBatchImageProvider{name: BatchImageProviderVertex}
	svc := &BatchImagePublicService{
		Repo:        repo,
		AccountRepo: &publicBatchImageAccountRepo{accounts: []Account{testBatchImageAccount(101, AccountTypeAPIKey), testBatchImageAccount(202, AccountTypeServiceAccount)}},
		Queue:       queue,
		ProviderRegistry: NewBatchImageProviderRegistry(
			gemini,
			vertex,
		),
		Pricing:     &fakeBatchImagePricingResolver{unitPrice: 0.25},
		BillingRepo: &fakeBatchImageBillingRepo{},
		AuthCache:   &fakeBatchImageAuthCacheInvalidator{},
		Config: &config.Config{BatchImage: config.BatchImageConfig{
			Enabled:                 enabled,
			MaxItemsPerJobDefault:   2,
			MaxPromptCharsPerItem:   8,
			DefaultResponseMimeType: "image/png",
			DefaultImageSize:        "1K",
		}},
	}
	return svc, repo, queue, gemini, vertex
}

func testBatchImageOwner() BatchImageOwner {
	return BatchImageOwner{UserID: 11, APIKeyID: 22}
}

type fakeBatchImageAuthCacheInvalidator struct {
	keys     []string
	userIDs  []int64
	groupIDs []int64
}

func (f *fakeBatchImageAuthCacheInvalidator) InvalidateAuthCacheByKey(_ context.Context, key string) {
	f.keys = append(f.keys, key)
}

func (f *fakeBatchImageAuthCacheInvalidator) InvalidateAuthCacheByUserID(_ context.Context, userID int64) {
	f.userIDs = append(f.userIDs, userID)
}

func (f *fakeBatchImageAuthCacheInvalidator) InvalidateAuthCacheByGroupID(_ context.Context, groupID int64) {
	f.groupIDs = append(f.groupIDs, groupID)
}

func validBatchImageSubmitRequest() BatchImageSubmitRequest {
	return BatchImageSubmitRequest{
		Model:            "gemini-2.5-flash-image",
		Provider:         BatchImageProviderGeminiAPI,
		ResponseMimeType: "image/png",
		AspectRatio:      "1:1",
		ImageSize:        "1K",
		Metadata:         map[string]string{"project": "campaign-a", "secret": strings.Repeat("x", 300)},
		Items: []BatchImageSubmitItem{
			{CustomID: "cover_001", Prompt: "hero"},
			{CustomID: "cover_002", Prompt: "clean"},
		},
	}
}

func testBatchImageAccount(id int64, accountType string) Account {
	return Account{
		ID:            id,
		Platform:      PlatformGemini,
		Type:          accountType,
		Status:        StatusActive,
		Schedulable:   true,
		Priority:      int(id),
		Credentials:   map[string]any{"api_key": "test-secret"},
		Concurrency:   1,
		RateLimitedAt: nil,
	}
}

func testBatchImageMappedAccount(id int64, accountType string, mapping map[string]any) Account {
	account := testBatchImageAccount(id, accountType)
	account.Credentials["model_mapping"] = mapping
	return account
}

func requireBatchImagePublicJSONHasNoInternals(t *testing.T, body string) {
	t.Helper()
	for _, forbidden := range []string{
		"provider_job_name",
		"provider_input_ref",
		"provider_output_ref",
		"gcs_input_uri",
		"gcs_output_uri",
		"account_id",
		"service_account",
		"api_key",
		"download_url",
		"providers/",
		"files/",
		"gs://",
	} {
		require.NotContains(t, body, forbidden)
	}
}

type publicBatchImageAccountRepo struct {
	accounts []Account
}

func (r *publicBatchImageAccountRepo) GetByID(_ context.Context, id int64) (*Account, error) {
	for i := range r.accounts {
		if r.accounts[i].ID == id {
			return &r.accounts[i], nil
		}
	}
	return nil, errors.New("account not found")
}

func (r *publicBatchImageAccountRepo) GetByIDs(_ context.Context, ids []int64) ([]*Account, error) {
	var out []*Account
	for i := range r.accounts {
		if slices.Contains(ids, r.accounts[i].ID) {
			out = append(out, &r.accounts[i])
		}
	}
	return out, nil
}

func (r *publicBatchImageAccountRepo) ListSchedulableByPlatform(_ context.Context, platform string) ([]Account, error) {
	out := make([]Account, 0, len(r.accounts))
	for _, account := range r.accounts {
		if account.Platform == platform {
			out = append(out, account)
		}
	}
	return out, nil
}

func (r *publicBatchImageAccountRepo) ListSchedulableUngroupedByPlatform(_ context.Context, platform string) ([]Account, error) {
	var accounts []Account
	for _, acc := range r.accounts {
		if acc.Platform == platform && acc.matchesSchedulingGroup(nil) {
			accounts = append(accounts, acc)
		}
	}
	return accounts, nil
}

func (r *publicBatchImageAccountRepo) ListSchedulableByGroupIDAndPlatform(ctx context.Context, _ int64, platform string) ([]Account, error) {
	return r.ListSchedulableByPlatform(ctx, platform)
}

type publicBatchImageQueue struct {
	enqueued         []string
	ensured          []string
	err              error
	ensureErr        error
	lockErr          error
	lockAcquired     bool
	lockAttempts     int
	lockReleaseCount int
	lockRefreshCh    chan struct{}
	lockRefreshErr   error
}

type publicBatchImageQueueWithoutEnsurer struct {
	BatchImageQueue
}

type idempotencyRaceBatchImageRepository struct {
	*fakeBatchImageRepository
	initialLookupMiss bool
}

func (r *idempotencyRaceBatchImageRepository) GetBatchImageJobByIdempotencyKey(
	ctx context.Context,
	userID int64,
	apiKeyID int64,
	key string,
) (*BatchImageJob, error) {
	if r.initialLookupMiss {
		r.initialLookupMiss = false
		return nil, ErrBatchImageJobNotFound
	}
	return r.fakeBatchImageRepository.GetBatchImageJobByIdempotencyKey(ctx, userID, apiKeyID, key)
}

func (r *idempotencyRaceBatchImageRepository) CreateBatchImageJob(
	context.Context,
	CreateBatchImageJobParams,
) (*BatchImageJob, error) {
	return nil, ErrBatchImageJobExists
}

func (q *publicBatchImageQueue) Enqueue(_ context.Context, batchID string) error {
	if q.err != nil {
		return q.err
	}
	for _, existing := range q.enqueued {
		if existing == batchID {
			return ErrBatchImageAlreadyQueued
		}
	}
	q.enqueued = append(q.enqueued, batchID)
	return nil
}

func (q *publicBatchImageQueue) Reserve(context.Context, time.Duration) (ReservedBatchImageJob, error) {
	return ReservedBatchImageJob{}, ErrBatchImageQueueEmpty
}

func (q *publicBatchImageQueue) RequeueAfter(context.Context, string, time.Duration) error {
	return nil
}

func (q *publicBatchImageQueue) Ack(context.Context, string) error {
	return nil
}

func (q *publicBatchImageQueue) Heartbeat(context.Context, string) error {
	return nil
}

func (q *publicBatchImageQueue) MoveDueDelayedToReady(context.Context, int) (int, error) {
	return 0, nil
}

func (q *publicBatchImageQueue) RecoverStaleActive(context.Context, time.Duration, int) (int, error) {
	return 0, nil
}

func (q *publicBatchImageQueue) TryAcquireJobLock(_ context.Context, batchID string, _ time.Duration) (BatchImageJobLock, bool, error) {
	q.lockAttempts++
	if q.lockErr != nil || !q.lockAcquired {
		return nil, false, q.lockErr
	}
	return &publicBatchImageJobLock{queue: q, batchID: batchID}, true, nil
}

func (q *publicBatchImageQueue) EnsureEnqueued(_ context.Context, batchID string) (bool, error) {
	if q.ensureErr != nil {
		return false, q.ensureErr
	}
	q.ensured = append(q.ensured, batchID)
	for _, existing := range q.enqueued {
		if existing == batchID {
			return false, nil
		}
	}
	q.enqueued = append(q.enqueued, batchID)
	return true, nil
}

type publicBatchImageJobLock struct {
	queue   *publicBatchImageQueue
	batchID string
}

func (l *publicBatchImageJobLock) Release(context.Context) error {
	if l != nil && l.queue != nil {
		l.queue.lockReleaseCount++
	}
	return nil
}

func (l *publicBatchImageJobLock) Refresh(context.Context, time.Duration) error {
	if l == nil || l.queue == nil {
		return nil
	}
	if l.queue.lockRefreshCh != nil {
		select {
		case l.queue.lockRefreshCh <- struct{}{}:
		default:
		}
	}
	return l.queue.lockRefreshErr
}

func (l *publicBatchImageJobLock) Ack(ctx context.Context) error {
	return l.queue.Ack(ctx, l.batchID)
}

func (l *publicBatchImageJobLock) RequeueAfter(ctx context.Context, delay time.Duration) error {
	return l.queue.RequeueAfter(ctx, l.batchID, delay)
}

func (l *publicBatchImageJobLock) EnsureEnqueued(ctx context.Context) (bool, error) {
	return l.queue.EnsureEnqueued(ctx, l.batchID)
}

type publicBatchImageProvider struct {
	name           string
	submits        []BatchImageInput
	submitErr      error
	submitHook     func(context.Context) error
	cancelCount    int
	cancelErr      error
	getCount       int
	getStatuses    []*BatchProviderStatus
	getErrors      []error
	getHook        func(context.Context)
	result         string
	cleanupTargets []CleanupTarget
	cleanupErr     error
}

type publicDurableCancelProvider struct {
	*publicBatchImageProvider
	persistCount int
	persistErr   error
}

func (p *publicDurableCancelProvider) PersistCancelIntent(context.Context, *BatchImageJob) error {
	p.persistCount++
	return p.persistErr
}

func (p *publicBatchImageProvider) Name() string { return p.name }

func (p *publicBatchImageProvider) SupportsAccount(*Account) bool { return true }

func (p *publicBatchImageProvider) Submit(ctx context.Context, _ *BatchImageJob, _ *Account, input BatchImageInput) (*BatchProviderJob, error) {
	p.submits = append(p.submits, input)
	if p.submitHook != nil {
		if err := p.submitHook(ctx); err != nil {
			return nil, err
		}
	}
	if p.submitErr != nil {
		return nil, p.submitErr
	}
	return &BatchProviderJob{
		ProviderJobName:   "providers/" + p.name + "/job",
		ProviderInputRef:  "files/" + p.name + "/input",
		ProviderOutputRef: "files/" + p.name + "/output",
	}, nil
}

func (p *publicBatchImageProvider) Get(ctx context.Context, _ *BatchImageJob, _ *Account) (*BatchProviderStatus, error) {
	if p.getHook != nil {
		p.getHook(ctx)
	}
	index := p.getCount
	p.getCount++
	if index < len(p.getErrors) && p.getErrors[index] != nil {
		return nil, p.getErrors[index]
	}
	if index < len(p.getStatuses) {
		return p.getStatuses[index], nil
	}
	return &BatchProviderStatus{InternalState: BatchProviderStateQueued}, nil
}

func (p *publicBatchImageProvider) Cancel(context.Context, *BatchImageJob, *Account) error {
	p.cancelCount++
	return p.cancelErr
}

func (p *publicBatchImageProvider) OpenResult(context.Context, *BatchImageJob, *Account) (io.ReadCloser, string, error) {
	return io.NopCloser(strings.NewReader(p.result)), "application/jsonl", nil
}

func (p *publicBatchImageProvider) Cleanup(_ context.Context, _ *BatchImageJob, _ *Account, target CleanupTarget) error {
	p.cleanupTargets = append(p.cleanupTargets, target)
	return p.cleanupErr
}

var _ BatchImageAccountSelectionRepository = (*publicBatchImageAccountRepo)(nil)
var _ BatchImageQueue = (*publicBatchImageQueue)(nil)
var _ BatchImageQueueEnsurer = (*publicBatchImageQueue)(nil)
var _ BatchImageQueue = (*publicBatchImageQueueWithoutEnsurer)(nil)
var _ BatchImageProvider = (*publicBatchImageProvider)(nil)

type publicBatchImageGroupRepo struct {
	groups map[int64]*Group
}

func (r *publicBatchImageGroupRepo) GetByIDLite(_ context.Context, id int64) (*Group, error) {
	if r != nil && r.groups != nil {
		if group, ok := r.groups[id]; ok {
			return group, nil
		}
	}
	return nil, ErrGroupNotFound
}

type publicBatchImageUserGroupRateRepo struct {
	rates map[int64]*float64
}

func (r *publicBatchImageUserGroupRateRepo) GetByUserAndGroup(_ context.Context, _ int64, groupID int64) (*float64, error) {
	if r != nil && r.rates != nil {
		return r.rates[groupID], nil
	}
	return nil, nil
}

var _ BatchImageGroupPricingRepository = (*publicBatchImageGroupRepo)(nil)
var _ BatchImageUserGroupRateRepository = (*publicBatchImageUserGroupRateRepo)(nil)

func TestBatchImageNanoBanana3ReferencesAndUnicodePrompt(t *testing.T) {
	svc, _, _, _, _ := newTestBatchImagePublicService(true)
	svc.Config.BatchImage.MaxPromptCharsPerItem = 24000
	req := validBatchImageSubmitRequest()
	req.Model = "gemini-nano-banana-3"
	require.Equal(t, 14, svc.ModelCapabilities(req.Model).MaxReferenceImages)
	require.Equal(t, 14, maxBatchImageReferenceImagesForModel(req.Model+"-preview"))
	req.Items[0].ReferenceImages = []BatchImageReferenceInput{{MimeType: "image/png", Data: []byte("ref")}}
	for _, n := range []int{10000, 24000, 24001} {
		req.Items[0].Prompt = strings.Repeat("图", n)
		_, err := svc.validateSubmitRequest(req)
		if n > 24000 {
			require.ErrorIs(t, err, ErrBatchImagePromptTooLong)
		} else {
			require.NoError(t, err)
		}
	}
}

func TestBatchImageOpenAINativeValidationAndIdempotency(t *testing.T) {
	svc, _, _, _, _ := newTestBatchImagePublicService(true)
	req := validBatchImageSubmitRequest()
	req.Model, req.Provider = "gpt-image-2.6-flare", BatchImageProviderOpenAI
	caps := svc.ModelCapabilities(req.Model)
	require.Equal(t, []string{"1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9"}, caps.AspectRatios)
	require.Equal(t, []string{"image/png", "image/jpeg", "image/webp", "image/gif", "image/svg+xml"}, caps.ResponseMimeTypes)
	for _, model := range []string{"gpt-image-2", "gpt-image-2.5-sunburst"} {
		require.Equal(t, caps.ResponseMimeTypes[:3], svc.ModelCapabilities(model).ResponseMimeTypes)
	}
	count, duration := 2, 2000
	req.ResponseMimeType, req.FrameCount, req.FrameDurationMS = "image/gif", &count, &duration
	req.Quality, req.Complexity, req.Background = " MAX ", " MeDiuM ", " OPAQUE "
	normalized, err := svc.validateSubmitRequest(req)
	require.NoError(t, err)
	require.Equal(t, "max", normalized.Quality)
	require.Equal(t, "medium", normalized.Complexity)
	require.Equal(t, "opaque", normalized.Background)
	for _, change := range []func(*BatchImageSubmitRequest){
		func(q *BatchImageSubmitRequest) { q.Quality = "xhigh" },
		func(q *BatchImageSubmitRequest) { q.Complexity = "" },
		func(q *BatchImageSubmitRequest) { q.Background = "auto" },
		func(q *BatchImageSubmitRequest) { q.FrameCount = nil },
		func(q *BatchImageSubmitRequest) { q.FrameDurationMS = nil },
	} {
		other := normalized
		change(&other)
		require.NotEqual(t, HashBatchImageSubmitRequest(normalized), HashBatchImageSubmitRequest(other))
		require.NotEqual(t, hashBatchImageIdempotencyRequest(normalized, false), hashBatchImageIdempotencyRequest(other, false))
	}
	for _, mime := range caps.ResponseMimeTypes {
		base := req
		base.ResponseMimeType, base.FrameCount, base.FrameDurationMS = mime, nil, nil
		require.NoError(t, svc.ValidateSubmitRequest(base))
		if batchImageGenerationOnlyMime(mime) {
			q := base
			q.ImageSize = "2K"
			require.ErrorIs(t, svc.ValidateSubmitRequest(q), ErrBatchImageInvalidItems)
			q = base
			q.Items = append([]BatchImageSubmitItem(nil), base.Items...)
			q.Items[1].ReferenceImages = []BatchImageReferenceInput{{SharedReferenceID: "shared"}}
			q.SharedReferenceImages = []BatchImageSharedReferenceInput{{SharedReferenceID: "shared", MimeType: "image/png", Data: []byte("r")}}
			require.ErrorIs(t, svc.ValidateSubmitRequest(q), ErrBatchImageInvalidItems)
			q = base
			q.Model, q.Quality = "gpt-image-2.5-flare", ""
			require.ErrorIs(t, svc.ValidateSubmitRequest(q), ErrBatchImageInvalidItems)
		}
		base.Background = "transparent"
		if mime == "image/png" || mime == "image/webp" {
			require.NoError(t, svc.ValidateSubmitRequest(base))
		} else {
			require.ErrorIs(t, svc.ValidateSubmitRequest(base), ErrBatchImageInvalidItems)
		}
	}
	for _, mutate := range []func(*BatchImageSubmitRequest){
		func(q *BatchImageSubmitRequest) { q.FrameCount = new(int) },
		func(q *BatchImageSubmitRequest) { v := 17; q.FrameCount = &v },
		func(q *BatchImageSubmitRequest) { v := 19; q.FrameDurationMS = &v },
		func(q *BatchImageSubmitRequest) { v := 2001; q.FrameDurationMS = &v },
		func(q *BatchImageSubmitRequest) { q.ResponseMimeType = "image/png" },
		func(q *BatchImageSubmitRequest) { q.ResponseMimeType = "image/svg+xml" },
		func(q *BatchImageSubmitRequest) { q.Quality = "unknown" },
		func(q *BatchImageSubmitRequest) { q.Complexity = "auto" },
		func(q *BatchImageSubmitRequest) { q.Background = "clear" },
		func(q *BatchImageSubmitRequest) {
			q.ResponseMimeType = "image/bmp"
			q.FrameCount = nil
			q.FrameDurationMS = nil
		},
		func(q *BatchImageSubmitRequest) { *q = validBatchImageSubmitRequest(); q.Quality = "high" },
		func(q *BatchImageSubmitRequest) {
			*q = validBatchImageSubmitRequest()
			q.Provider = ""
			q.Model = "gpt-image-2"
			q.Complexity = "high"
		},
		func(q *BatchImageSubmitRequest) {
			*q = validBatchImageSubmitRequest()
			q.Provider = ""
			q.Model = "gpt-image-2.5-flare"
			q.Quality = "max"
		},
	} {
		q := req
		mutate(&q)
		require.ErrorIs(t, svc.ValidateSubmitRequest(q), ErrBatchImageInvalidItems)
	}
}

func TestBatchImageOpenAISourceTierSelectionAndFallback(t *testing.T) {
	svc, _, _, _, _ := newTestBatchImagePublicService(true)
	svc.ProviderRegistry = NewBatchImageProviderRegistry(&publicBatchImageProvider{name: BatchImageProviderOpenAI})
	accounts := []Account{newOpenAIImageSizeTestAccount(1, 1, "1K"), newOpenAIImageSizeTestAccount(2, 2, "2K")}
	svc.AccountRepo = &publicBatchImageAccountRepo{accounts: accounts}
	exec := &GatewayOpenAIImageBatchItemExecutor{Gateway: &OpenAIGatewayService{accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}}}
	group := int64(1)
	for ratio, want := range map[string]int64{"1:1": 1, "16:9": 2, "9:16": 2, "21:9": 2} {
		req := BatchImageSubmitRequest{Model: "gpt-image-2.6-flare", AspectRatio: ratio}
		_, acc, err := svc.selectProviderAndAccountForRequest(t.Context(), testBatchImageOwner(), req)
		require.NoError(t, err)
		require.Equal(t, want, acc.ID)
		fallback := exec.fallbackOpenAIImageAccounts(t.Context(), &group, 99, req.Model, ratio)
		require.Len(t, fallback, 1)
		require.Equal(t, want, fallback[0].ID)
	}
	_, _, _, err := exec.executeSingleAccount(t.Context(), &accounts[0], OpenAIImageBatchItemRequest{Model: "gpt-image-2.6-flare", AspectRatio: "16:9", Prompt: "test"}, func() error { t.Fatal("attempt claimed"); return nil })
	require.ErrorIs(t, err, ErrBatchImageNoAccountAvailable)
}

func TestBatchImageResponseMimeTypeNormalizationGuard(t *testing.T) {
	svc, _, _, _, _ := newTestBatchImagePublicService(true)

	geminiUpperSVG := validBatchImageSubmitRequest()
	geminiUpperSVG.ResponseMimeType = "IMAGE/SVG+XML; charset=utf-8"
	require.ErrorIs(t, svc.ValidateSubmitRequest(geminiUpperSVG), ErrBatchImageInvalidItems)

	geminiUpperGIF := validBatchImageSubmitRequest()
	geminiUpperGIF.ResponseMimeType = "IMAGE/GIF"
	require.ErrorIs(t, svc.ValidateSubmitRequest(geminiUpperGIF), ErrBatchImageInvalidItems)

	gptAliasJPG := validBatchImageSubmitRequest()
	gptAliasJPG.Provider = ""
	gptAliasJPG.Model = "gpt-image-2.6-flare"
	gptAliasJPG.ResponseMimeType = "IMAGE/JPG"
	normalized, err := svc.validateSubmitRequest(gptAliasJPG)
	require.NoError(t, err)
	require.Equal(t, "image/jpeg", normalized.ResponseMimeType)
}

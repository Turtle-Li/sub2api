package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/gif"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
)

const (
	// BatchImageDirectCheckpointRef marks OpenAI-provider-backed batch jobs
	// whose per-item results are staged in BatchImageCheckpointSource and
	// published directly as per-item binary objects in delivery COS (skipping
	// combined results.jsonl upload/download round-trips).
	BatchImageDirectCheckpointRef = "studio-local-checkpoint:direct:v1"

	batchImageDirectPublishMaxConcurrency = 4
	batchImageDirectWaveSize1K            = 4
)

func batchImageUsesDirectCheckpoints(job *BatchImageJob) bool {
	return job != nil && batchImageDerefString(job.ProviderOutputRef) == BatchImageDirectCheckpointRef
}

// batchImageUsesPerItemCOSObjects reports whether a job stores its final output
// images as individual binary COS objects under the delivery prefix instead of
// a single combined JSONL file.
func batchImageUsesPerItemCOSObjects(job *BatchImageJob) bool {
	if job == nil {
		return false
	}
	if batchImageJobRequiresUpscale(job) || batchImageUsesDirectCheckpoints(job) || batchImageUsesShanghai(job) {
		return true
	}
	return batchImageDerefString(job.ProviderOutputRef) == BatchImageShanghaiAckedRef
}

func batchImageShanghaiSlotForKey(cfg *config.Config, objectKey string) (*batchImageShanghaiSlot, error) {
	if cfg == nil || shanghaidelivery.ValidateControlURL(cfg.BatchImage.ShanghaiDeliveryURL) != nil {
		return nil, batchImageDeliveryError("shanghai", "SHANGHAI_CONTROL_NOT_CONFIGURED", nil)
	}
	if strings.TrimSpace(objectKey) == "" {
		return nil, batchImageDeliveryError("shanghai", "SHANGHAI_SLOT_INVALID", nil)
	}
	id := shanghaidelivery.SlotID(objectKey)
	return &batchImageShanghaiSlot{
		endpoint: cfg.BatchImage.ShanghaiDeliveryURL + "/v1/slots/" + id,
		id:       id,
		client:   batchImageShanghaiHTTP,
	}, nil
}

func batchImageShanghaiAllowsUser(cfg *config.Config, userID int64) bool {
	if cfg == nil || userID <= 0 {
		return false
	}
	if cfg.BatchImage.ShanghaiDeliveryAllUsers {
		return cfg.BatchImage.ShanghaiDeliveryCanaryUserID == 0
	}
	return cfg.BatchImage.ShanghaiDeliveryCanaryUserID > 0 && userID == cfg.BatchImage.ShanghaiDeliveryCanaryUserID
}

func (d batchImageUpscaleDelivery) canUseShanghaiDirectPublish(job *BatchImageJob, mimeType string, width, height int) bool {
	if batchImageGenerationOnlyMime(mimeType) || d.config == nil || job == nil || strings.TrimSpace(d.config.BatchImage.ShanghaiDeliveryURL) == "" {
		return false
	}
	if !batchImageShanghaiAllowsUser(d.config, job.UserID) {
		return false
	}
	if shanghaidelivery.ValidateControlURL(d.config.BatchImage.ShanghaiDeliveryURL) != nil {
		return false
	}
	if _, ok := d.store.(batchImageShanghaiSigner); !ok {
		return false
	}
	return shanghaidelivery.Extension(mimeType) != "" && shanghaidelivery.ValidDimensions(width, height)
}

// stageDirectToShanghai pushes a decoded binary image over the Tailscale
// jumpbox to Shanghai staging storage without holding the DB job row lock.
// Returning (nil, nil, err) allows the caller to fall back cleanly to direct
// COS upload. Any failed stage cleans up stale slot state so retries with
// different upscale bytes do not leak Shanghai disk.
func (d batchImageUpscaleDelivery) stageDirectToShanghai(
	ctx context.Context,
	batchID, customID, objectKey string,
	checkpoint *BatchImageResultCheckpoint,
) (*batchImageShanghaiSlot, *shanghaidelivery.Image, error) {
	slot, err := batchImageShanghaiSlotForKey(d.config, objectKey)
	if err != nil {
		return nil, nil, err
	}
	if err := d.trackShanghaiSlot(ctx, slot, batchID, customID, objectKey, checkpoint, false); err != nil {
		return nil, nil, err
	}
	state, err := slot.status(ctx)
	if err != nil {
		d.cleanDirectSlot(ctx, slot, shanghaidelivery.CancelStageFailed)
		return nil, nil, err
	}
	img, err := slot.stage(ctx, checkpoint, state)
	if err != nil {
		d.cleanDirectSlot(ctx, slot, shanghaidelivery.CancelStageFailed)
		return nil, nil, err
	}
	return slot, img, nil
}

func (d batchImageUpscaleDelivery) publishShanghaiForKey(
	ctx context.Context,
	job *BatchImageJob,
	objectKey string,
	slot *batchImageShanghaiSlot,
	image *shanghaidelivery.Image,
) (*batchImageUpscaledOutput, error) {
	signer, ok := d.store.(batchImageShanghaiSigner)
	if !ok || d.writeFencer == nil || slot == nil || image == nil {
		return nil, batchImageDeliveryError("shanghai", "SHANGHAI_SIGNER_UNAVAILABLE", nil)
	}
	ext := shanghaidelivery.Extension(image.MimeType)
	if ext == "" || shanghaidelivery.SlotID(objectKey) != slot.id {
		return nil, batchImageDeliveryError("shanghai", "SHANGHAI_SLOT_INVALID", nil)
	}
	putCtx, cancel := context.WithTimeout(ctx, batchImageShanghaiTimeout)
	defer cancel()
	permit, err := d.writeFencer.BeginBatchImageUpscaleWrite(putCtx, job.BatchID)
	if err != nil || permit == nil {
		if errors.Is(err, ErrBatchImageIndexStateConflict) {
			return nil, err
		}
		return nil, batchImageDeliveryError("shanghai", "SHANGHAI_WRITE_FENCE_UNAVAILABLE", err)
	}
	putURL, putErr := signer.PresignPut(putCtx, objectKey, batchImageShanghaiSigningTTL)
	headURL, headErr := signer.PresignHead(putCtx, objectKey, batchImageShanghaiSigningTTL)
	var verified shanghaidelivery.Slot
	err = errors.Join(putErr, headErr)
	if err == nil {
		err = slot.send(putCtx, http.MethodPost, "/publish", shanghaidelivery.Publish{PutURL: putURL, HeadURL: headURL}, &verified)
	}
	releaseErr := permit.Release()
	err = errors.Join(err, releaseErr)
	if err != nil || !verified.Published || !validShanghaiImage(verified.Image) || *verified.Image != *image {
		return nil, batchImageDeliveryError("shanghai", "SHANGHAI_COS_RECEIPT_UNCONFIRMED", err)
	}
	return &batchImageUpscaledOutput{
		mimeType:    image.MimeType,
		extension:   ext,
		imageCount:  1,
		sizeBytes:   image.Bytes,
		previewSize: &BatchImagePreviewSize{Width: image.Width, Height: image.Height},
	}, nil
}

type directCheckpointPreparedItem struct {
	customID       string
	failed         bool
	errorCode      string
	errorMessage   string
	checkpoint     *BatchImageResultCheckpoint
	fromCheckpoint bool
	objectKey      string
	alreadyInCOS   bool
	shanghaiSlot   *batchImageShanghaiSlot
	shanghaiImage  *shanghaidelivery.Image
	fatalErr       error
}

// indexDirectCheckpoints indexes OpenAI-provider-backed batch jobs directly
// from DB source checkpoints into per-item binary COS objects, bypassing the
// legacy results.jsonl combine/upload/download round-trips.
//
// Phase 1 (parallel, wave-bounded, with serialized final checkpoint writes):
//   - 1K jobs run up to 4 concurrent workers with waveSize=4 (at most 4 decoded
//     1K images resident in memory per wave).
//   - 2K/4K upscale jobs strictly cap both workers and waveSize to
//     min(4, Upscaler.batchUpscaleConcurrency()) so single-slot Mini stays
//     serialized and peak 4K memory never exceeds the legacy upscale pipeline.
//
// Phase 2 (serialized on the main goroutine):
// publish canonical checkpoint bytes via Shanghai intranet to
// COS under the DB write fence (with immediate slot DELETE and seamless direct
// COS fallback), capture local thumbnails, and commit all item rows.
func (i *BatchImageResultIndexer) indexDirectCheckpoints(
	ctx context.Context,
	job *BatchImageJob,
	expected map[string]struct{},
	d batchImageUpscaleDelivery,
) (*BatchImageIndexResult, error) {
	if d.checkpoints == nil || d.store == nil {
		return nil, batchImageDeliveryError("result_index", "DIRECT_DELIVERY_UNAVAILABLE", nil)
	}
	if d.writeFencer == nil {
		return nil, ErrBatchImageUpscaleWriteFenceFailed
	}

	customIDs := make([]string, 0, len(expected))
	for cid := range expected {
		customIDs = append(customIDs, cid)
	}
	sort.Strings(customIDs)

	requiresUpscale := batchImageJobRequiresUpscale(job)
	upscaleCtx := ctx
	cancelUpscale := func() {}
	if requiresUpscale && i.Upscaler != nil {
		upscaleCtx, cancelUpscale = imageUpscaleOperationContext(ctx, i.Upscaler.cfg, len(customIDs))
	}
	defer cancelUpscale()

	existsStore, _ := d.store.(interface {
		Exists(context.Context, string) (bool, error)
	})

	maxWorkers := batchImageDirectPublishMaxConcurrency
	waveSize := batchImageDirectWaveSize1K
	if requiresUpscale {
		upscaleConc := 1
		if i.Upscaler != nil {
			upscaleConc = i.Upscaler.batchUpscaleConcurrency()
		}
		if upscaleConc < 1 {
			upscaleConc = 1
		}
		if upscaleConc < maxWorkers {
			maxWorkers = upscaleConc
		}
		waveSize = maxWorkers
	}

	now := time.Now()
	items := make([]CreateBatchImageItemParams, 0, len(customIDs))
	result := &BatchImageIndexResult{}

	for waveStart := 0; waveStart < len(customIDs); waveStart += waveSize {
		waveEnd := waveStart + waveSize
		if waveEnd > len(customIDs) {
			waveEnd = len(customIDs)
		}
		waveIDs := customIDs[waveStart:waveEnd]
		if requiresUpscale && i.Upscaler != nil {
			snap := i.Upscaler.DispatcherSnapshot()
			slog.InfoContext(ctx, "batch_image.upscale_wave_start",
				"batch_id", job.BatchID,
				"image_size", job.ImageSize,
				"wave_start", waveStart,
				"wave_size", len(waveIDs),
				"remaining_items", len(customIDs)-waveStart,
				"colab_warm_cached", snap.ColabWarmCached,
				"last_decision_action", snap.LastDecision.Action,
				"last_decision_saving_sec", snap.LastDecision.SavingSec,
			)
		}
		workers := maxWorkers
		if len(waveIDs) < workers {
			workers = len(waveIDs)
		}
		if workers < 1 {
			workers = 1
		}

		prepared := make([]directCheckpointPreparedItem, len(waveIDs))
		workCh := make(chan int, len(waveIDs))
		for idx := range waveIDs {
			workCh <- idx
		}
		close(workCh)

		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range workCh {
					prepared[idx] = i.prepareDirectCheckpointItem(ctx, upscaleCtx, job, waveIDs[idx], requiresUpscale, d, existsStore)
				}
			}()
		}
		wg.Wait()

		clearWave := func() {
			for idx := range prepared {
				if prepared[idx].checkpoint != nil {
					clearBytes(prepared[idx].checkpoint.Data)
					prepared[idx].checkpoint = nil
				}
			}
		}

		for idx := range prepared {
			p := &prepared[idx]
			if p.fatalErr != nil {
				for rest := idx; rest < len(prepared); rest++ {
					if prepared[rest].shanghaiSlot != nil {
						d.cleanDirectSlot(ctx, prepared[rest].shanghaiSlot, shanghaidelivery.CancelBatchAborted)
					}
				}
				clearWave()
				return nil, p.fatalErr
			}
			if p.failed {
				items = append(items, CreateBatchImageItemParams{
					JobID:        job.BatchID,
					CustomID:     p.customID,
					Status:       BatchImageItemStatusFailed,
					ErrorCode:    batchImageOptionalStringPtr(p.errorCode),
					ErrorMessage: batchImageOptionalStringPtr(p.errorMessage),
					IndexedAt:    &now,
				})
				result.FailCount++
				continue
			}

			cp := p.checkpoint
			if requiresUpscale && !p.fromCheckpoint && cp != nil {
				// Now that the final upscale checkpoint bytes are authoritative,
				// stage them to the Shanghai jumpbox for fast intranet COS publish.
				if !p.alreadyInCOS && p.shanghaiSlot == nil && cp != nil &&
					d.canUseShanghaiDirectPublish(job, cp.MimeType, cp.Width, cp.Height) {
					slot, img, stageErr := d.stageDirectToShanghai(ctx, job.BatchID, p.customID, p.objectKey, cp)
					if stageErr == nil && slot != nil && img != nil {
						p.shanghaiSlot = slot
						p.shanghaiImage = img
					} else if ctx.Err() == nil {
						slog.WarnContext(ctx, "batch_image.shanghai_direct_stage_fallback",
							"batch_id", job.BatchID,
							"custom_id", p.customID,
							"error", stageErr,
						)
					}
				}
			}

			output, publishErr := d.publishDirectPreparedItem(ctx, job, p)
			if p.checkpoint != nil {
				clearBytes(p.checkpoint.Data)
				p.checkpoint = nil
			}
			if publishErr != nil {
				var deliveryFailure *batchImageDeliveryFailure
				if ctx.Err() != nil || errors.As(publishErr, &deliveryFailure) ||
					errors.Is(publishErr, ErrBatchImageIndexStateConflict) ||
					errors.Is(publishErr, ErrBatchImageUpscaleWriteFenceFailed) {
					for rest := idx + 1; rest < len(prepared); rest++ {
						if prepared[rest].shanghaiSlot != nil {
							d.cleanDirectSlot(ctx, prepared[rest].shanghaiSlot, shanghaidelivery.CancelBatchAborted)
						}
					}
					clearWave()
					return nil, publishErr
				}
				code, message := batchImageUpscaleFailure(publishErr)
				if d.checkpoints != nil && safeBatchImageUpscaleRetry(publishErr) {
					for rest := idx + 1; rest < len(prepared); rest++ {
						if prepared[rest].shanghaiSlot != nil {
							d.cleanDirectSlot(ctx, prepared[rest].shanghaiSlot, shanghaidelivery.CancelBatchAborted)
						}
					}
					clearWave()
					return nil, batchImageDeliveryError("final_archive", code, publishErr)
				}
				i.Alerts.observeBatchImage(ctx, job.BatchID, "final_archive", code)
				items = append(items, CreateBatchImageItemParams{
					JobID:        job.BatchID,
					CustomID:     p.customID,
					Status:       BatchImageItemStatusFailed,
					ErrorCode:    batchImageOptionalStringPtr(code),
					ErrorMessage: batchImageOptionalStringPtr(message),
					IndexedAt:    &now,
				})
				result.FailCount++
				continue
			}

			items = append(items, CreateBatchImageItemParams{
				JobID:                job.BatchID,
				CustomID:             p.customID,
				Status:               BatchImageItemStatusSuccess,
				ProviderSourceObject: batchImageOptionalStringPtr(batchImageUpscaleMarker),
				SourceByteLength:     batchImagePositiveInt64Ptr(output.sizeBytes),
				MimeType:             batchImageOptionalStringPtr(output.mimeType),
				FileExtension:        batchImageOptionalStringPtr(output.extension),
				ImageCount:           output.imageCount,
				PreviewSize:          output.previewSize,
				IndexedAt:            &now,
			})
			result.SuccessCount++
		}
		clearWave()
	}

	result.TotalCount = len(items)
	return i.commitItems(ctx, job, items, result)
}

func (i *BatchImageResultIndexer) prepareDirectCheckpointItem(
	ctx, upscaleCtx context.Context,
	job *BatchImageJob,
	customID string,
	requiresUpscale bool,
	d batchImageUpscaleDelivery,
	existsStore interface {
		Exists(context.Context, string) (bool, error)
	},
) directCheckpointPreparedItem {
	out := directCheckpointPreparedItem{customID: customID}
	if err := ctx.Err(); err != nil {
		out.fatalErr = err
		return out
	}

	source, err := d.checkpoints.GetBatchImageCheckpoint(ctx, job.BatchID, customID, BatchImageCheckpointSource)
	if err != nil {
		out.fatalErr = batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_READ_FAILED", err)
		return out
	}
	if source == nil || len(bytes.TrimSpace(source.Data)) == 0 {
		out.failed = true
		out.errorCode = "MISSING_RESULT"
		out.errorMessage = "provider output did not contain a result for this item"
		return out
	}
	parsedLine, parseErr := ParseBatchImageResultLine(source.Data, 1)
	if parseErr != nil || parsedLine == nil || parsedLine.CustomID != customID {
		clearBytes(source.Data)
		out.failed = true
		out.errorCode = "INVALID_RESULT_LINE"
		out.errorMessage = "provider returned an unreadable result line"
		return out
	}
	if parsedLine.Status != BatchImageParsedStatusSucceeded {
		clearBytes(source.Data)
		code := strings.TrimSpace(parsedLine.ErrorCode)
		if code == "" {
			code = "PROVIDER_ITEM_FAILED"
		}
		out.failed = true
		out.errorCode = code
		out.errorMessage = truncateBatchImageMessage(parsedLine.ErrorMessage, batchImageMaxErrorMessageLength)
		return out
	}
	parsed, err := ExtractBatchImagePartsFromResultLine(source.Data)
	clearBytes(source.Data)
	if err != nil || parsed == nil || parsed.CustomID != customID || len(parsed.Images) != 1 || strings.TrimSpace(parsed.Images[0].Base64Data) == "" {
		out.failed = true
		out.errorCode = "EMPTY_IMAGE_OUTPUT"
		out.errorMessage = "provider returned no image output"
		return out
	}

	var cp *BatchImageResultCheckpoint
	if requiresUpscale {
		var fromCP bool
		cp, fromCP, err = d.computeAndPersist(ctx, upscaleCtx, job, customID, parsed.Images[0].Base64Data)
		if err != nil {
			var deliveryFailure *batchImageDeliveryFailure
			if ctx.Err() != nil || errors.As(err, &deliveryFailure) ||
				errors.Is(err, ErrBatchImageIndexStateConflict) ||
				errors.Is(err, ErrBatchImageUpscaleWriteFenceFailed) {
				out.fatalErr = err
				return out
			}
			code, message := batchImageUpscaleFailure(err)
			if safeBatchImageUpscaleRetry(err) {
				out.fatalErr = batchImageDeliveryError("upscale", code, err)
				return out
			}
			out.failed = true
			out.errorCode = code
			out.errorMessage = message
			return out
		}
		out.fromCheckpoint = fromCP
	} else {
		normalized, prepErr := prepareUpscaleSourceBase64(parsed.Images[0].Base64Data, imageUpscaleMaxSourceBytes)
		if prepErr != nil {
			out.failed = true
			out.errorCode = "INVALID_SOURCE_IMAGE"
			out.errorMessage = sanitizeBatchImagePublicMessage(prepErr.Error())
			return out
		}
		raw, decErr := decodePreparedUpscaleSourceBase64(normalized)
		if decErr != nil {
			out.failed = true
			out.errorCode = "INVALID_SOURCE_IMAGE"
			out.errorMessage = sanitizeBatchImagePublicMessage(decErr.Error())
			return out
		}
		width, height, mimeType, cfgErr := batchImageDirectConfig(raw, parsed.Images[0].MimeType)
		if cfgErr != nil {
			clearBytes(raw)
			out.failed = true
			out.errorCode = "INVALID_SOURCE_IMAGE"
			out.errorMessage = sanitizeBatchImagePublicMessage(cfgErr.Error())
			return out
		}
		cp = &BatchImageResultCheckpoint{
			Data:     raw,
			MimeType: mimeType,
			Width:    width,
			Height:   height,
		}
	}

	out.checkpoint = cp
	ext := batchImageFileExtension(cp.MimeType)
	key, keyErr := batchImageUpscaleObjectKey(d.config, job.BatchID, customID, 0, ext)
	if keyErr != nil {
		out.fatalErr = batchImageDeliveryError("final_archive", "IMAGE_OBJECT_KEY_INVALID", keyErr)
		return out
	}
	out.objectKey = key

	// Crash-resume deduplication: if the deterministic object was already
	// published to COS by a previous attempt, skip re-uploading.
	if existsStore != nil {
		checkCtx, cancelCheck := context.WithTimeout(ctx, 5*time.Second)
		exists, existsErr := existsStore.Exists(checkCtx, key)
		cancelCheck()
		if existsErr == nil && exists {
			if d.canUseShanghaiDirectPublish(job, cp.MimeType, cp.Width, cp.Height) {
				slot, err := batchImageShanghaiSlotForKey(d.config, key)
				if err == nil {
					err = d.trackShanghaiSlot(ctx, slot, job.BatchID, customID, key, cp, true)
				}
				if err != nil {
					slog.WarnContext(ctx, "batch_image.shanghai_resume_cleanup_failed", "batch_id", job.BatchID, "custom_id", customID, "error", err)
				}
			}
			out.alreadyInCOS = true
			return out
		}
	}

	// Stage raw binary bytes onto the Shanghai jumpbox concurrently over the
	// 55ms Tailscale direct link when the bytes are already authoritative (1K
	// or recovered final upscale checkpoint). Freshly upscaled 2K/4K bytes are
	// staged in Phase 2 to minimize slot lifetime before ordered publication.
	if (!requiresUpscale || out.fromCheckpoint) && d.canUseShanghaiDirectPublish(job, cp.MimeType, cp.Width, cp.Height) {
		slot, img, stageErr := d.stageDirectToShanghai(ctx, job.BatchID, customID, key, cp)
		if stageErr == nil && slot != nil && img != nil {
			out.shanghaiSlot = slot
			out.shanghaiImage = img
		} else if ctx.Err() == nil {
			slog.WarnContext(ctx, "batch_image.shanghai_direct_stage_fallback",
				"batch_id", job.BatchID,
				"custom_id", customID,
				"error", stageErr,
			)
		}
	}
	return out
}

// GIF and SVG are original-only outputs. Never rasterize, re-encode, or
// send their bytes through the Shanghai raster delivery path.
func batchImageDirectConfig(raw []byte, mime string) (int, int, string, error) {
	switch mime {
	case "image/gif":
		cfg, err := gif.DecodeConfig(bytes.NewReader(raw))
		return cfg.Width, cfg.Height, mime, err
	case "image/svg+xml":
		if !batchImageIsSVG(raw[:min(len(raw), 64<<10)]) {
			return 0, 0, "", errors.New("invalid SVG image")
		}
		return 0, 0, mime, nil
	default:
		return decodeUpscaleImageConfig(raw)
	}
}

func batchImageCheckpointPreview(cp *BatchImageResultCheckpoint) *BatchImagePreviewSize {
	if cp.Width <= 0 || cp.Height <= 0 {
		return nil
	}
	return &BatchImagePreviewSize{Width: cp.Width, Height: cp.Height}
}

func (d batchImageUpscaleDelivery) publishDirectPreparedItem(
	ctx context.Context,
	job *BatchImageJob,
	p *directCheckpointPreparedItem,
) (*batchImageUpscaledOutput, error) {
	if p == nil || p.checkpoint == nil {
		return nil, batchImageDeliveryError("final_archive", "IMAGE_FINAL_CHECKPOINT_MISSING", nil)
	}
	cp := p.checkpoint
	ext := batchImageFileExtension(cp.MimeType)

	if p.alreadyInCOS {
		if d.thumbnails != nil && len(cp.Data) > 0 && !batchImageGenerationOnlyMime(cp.MimeType) {
			d.thumbnails.persistSource(ctx, job, p.customID, cp.Data)
		}
		return &batchImageUpscaledOutput{
			mimeType:    cp.MimeType,
			extension:   ext,
			imageCount:  1,
			sizeBytes:   int64(len(cp.Data)),
			previewSize: batchImageCheckpointPreview(cp),
		}, nil
	}

	// Prefer Shanghai jumpbox publish (local Shanghai intranet -> COS) and clean
	// up the Shanghai slot immediately after publishing so multi-item batches
	// never leak controller disk.
	if p.shanghaiSlot != nil && p.shanghaiImage != nil {
		output, err := d.publishShanghaiForKey(ctx, job, p.objectKey, p.shanghaiSlot, p.shanghaiImage)
		if err == nil {
			d.cleanDirectSlot(ctx, p.shanghaiSlot, "")
			if d.thumbnails != nil && len(cp.Data) > 0 {
				d.thumbnails.persistSource(ctx, job, p.customID, cp.Data)
			}
			return output, nil
		}
		if ctx.Err() != nil || errors.Is(err, ErrBatchImageIndexStateConflict) {
			d.cleanDirectSlot(ctx, p.shanghaiSlot, shanghaidelivery.CancelBatchAborted)
			return nil, err
		}
		slog.WarnContext(ctx, "batch_image.shanghai_direct_publish_fallback",
			"batch_id", job.BatchID,
			"custom_id", p.customID,
			"error", err,
		)
	}

	// Fallback: direct COS Put under the transactional write fence.
	output, err := d.publish(ctx, job, p.customID, cp)
	if err != nil {
		d.cleanDirectSlot(ctx, p.shanghaiSlot, shanghaidelivery.CancelBatchAborted)
	} else {
		d.cleanDirectSlot(ctx, p.shanghaiSlot, shanghaidelivery.CancelFallbackVerified)
	}
	return output, err
}

const (
	batchImageOpenAIDirectMaxConcurrency = 4
	batchImageOpenAIAdvanceBudget        = 120 * time.Second
	batchImageOpenAICancelCheckInterval  = 2 * time.Second
)

var (
	errImageBatchPollReview    = errors.New("image task requires review")
	errImageBatchPollTransient = errors.New("temporary image task lookup failure")
)

type imageBatchPollDelay struct{ delay time.Duration }

func (e *imageBatchPollDelay) Error() string { return errImageBatchItemPending.Error() }
func (e *imageBatchPollDelay) Unwrap() error { return errImageBatchItemPending }

type directImagePollKey struct{}

func imageBatchPollBackoff(elapsed time.Duration) time.Duration {
	delay := 2 * time.Second
	for elapsed >= delay && delay < 32*time.Second {
		elapsed -= delay
		delay *= 2
	}
	return delay + rand.N(delay/4)
}

// Both legacy and direct delivery write this immutable RFC3339 marker before
// the paid POST. A worker restart or a new GET must never renew the deadline.
func (p *OpenAIImagesBatchProvider) pollImageTask(ctx context.Context, req OpenAIImageBatchItemRequest, lookup func(context.Context) (*OpenAIImageBatchItemResult, error)) (*OpenAIImageBatchItemResult, error) {
	started := time.Now()
	if p != nil && strings.HasSuffix(req.StateKey, ".started.upstream") {
		body, _, _, err := p.store.Open(ctx, strings.TrimSuffix(req.StateKey, ".upstream"))
		var marker []byte
		if err == nil {
			marker, err = io.ReadAll(io.LimitReader(body, 65))
			_ = body.Close()
		}
		if err != nil {
			// A storage outage must not restart the clock forever. The job's
			// submission time is a conservative fallback when the marker is unreadable.
			if repo, ok := p.checkpoints.(BatchImageRepository); ok {
				if job, readErr := repo.GetBatchImageJobByBatchID(ctx, req.BatchID); readErr == nil && job != nil {
					since := job.CreatedAt
					if job.SubmittedAt != nil {
						since = *job.SubmittedAt
					}
					if !since.IsZero() && time.Since(since) >= batchImageOpenAIItemTimeout {
						return nil, p.pollReview(ctx, req.BatchID, "ATTEMPT_TIME_UNAVAILABLE")
					}
				}
			}
			return nil, &imageBatchPollDelay{imageBatchPollBackoff(time.Minute)}
		}
		started, err = time.Parse(time.RFC3339Nano, string(marker))
		if err != nil || started.After(time.Now().Add(time.Minute)) {
			return nil, p.pollReview(ctx, req.BatchID, "INVALID_ATTEMPT_TIME")
		}
	}
	limit := batchImageOpenAIItemTimeout
	if p != nil && p.itemExecutionTimeout > 0 {
		limit = p.itemExecutionTimeout
	}
	deadline := started.Add(limit)
	if !time.Now().Before(deadline) {
		return nil, p.pollReview(ctx, req.BatchID, "POLL_DEADLINE_EXCEEDED")
	}
	pollCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	result, err := lookup(pollCtx)
	if err == nil {
		return result, nil
	}
	if errors.Is(err, errImageBatchPollReview) {
		return nil, p.pollReview(ctx, req.BatchID, strings.TrimPrefix(err.Error(), errImageBatchPollReview.Error()+": "))
	}
	if !errors.Is(err, errImageBatchItemPending) && !errors.Is(err, errImageBatchPollTransient) && !errors.Is(err, errBatchImageOpenAIAccountBusy) {
		return nil, err
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return nil, p.pollReview(ctx, req.BatchID, "POLL_DEADLINE_EXCEEDED")
	}
	// The sequential driver uses a fixed queue interval. Its processor also
	// honors the durable delivery retry table before calling the provider.
	if p != nil && ctx.Value(directImagePollKey{}) == nil && errors.Is(err, errImageBatchPollTransient) {
		if retries, ok := p.checkpoints.(BatchImageDeliveryRetryStore); ok {
			if _, retryErr := retries.RecordBatchImageDeliveryFailure(ctx, req.BatchID, "provider_poll", "POLL_TRANSIENT"); retryErr != nil {
				slog.WarnContext(ctx, "batch_image.poll_backoff_unavailable", "batch_id", req.BatchID, "error", retryErr)
			}
		}
	}
	return nil, &imageBatchPollDelay{min(remaining, imageBatchPollBackoff(time.Since(started)))}
}

func (p *OpenAIImagesBatchProvider) pollReview(ctx context.Context, batchID, reason string) error {
	err := fmt.Errorf("%w: %s", errImageBatchPollReview, reason)
	if ctx.Value(directImagePollKey{}) != nil || p == nil {
		return err
	}
	// The sequential driver only understands pending or terminal item
	// failures. Leave the attempt intact until the processor sees the fence.
	if _, ok := p.checkpoints.(BatchImageRepository); ok {
		if saveErr := p.holdForPollReview(ctx, batchID, reason); saveErr != nil {
			slog.ErrorContext(ctx, "batch_image.poll_review_save_failed", "batch_id", batchID, "error", saveErr)
		}
		return errImageBatchItemPending
	}
	return err
}

func (p *OpenAIImagesBatchProvider) holdForPollReview(ctx context.Context, batchID, reason string) error {
	repo, ok := p.checkpoints.(BatchImageRepository)
	if !ok {
		return fmt.Errorf("%w: %s", errImageBatchPollReview, reason)
	}
	// Write the review marker first. The indexing transition preserves it,
	// and the processor then ACKs without settlement or receipt cleanup.
	if err := repo.RecordBatchImageJobSubmitFailure(ctx, batchID, batchImageIndexReview, reason, false); err != nil {
		return err
	}
	if err := repo.TransitionBatchImageJobStatus(ctx, batchID, BatchImageJobStatusIndexing, BatchImageTransitionOptions{
		EventType: "provider_poll_review", EventPayload: map[string]any{"reason": reason},
		ErrorCode: batchImageStringPtr(batchImageIndexReview), ErrorMessage: batchImageStringPtr(reason),
	}); err != nil {
		return err
	}
	slog.ErrorContext(ctx, "batch_image.poll_review_required", "batch_id", batchID, "provider", p.Name(), "reason", reason)
	return nil
}

func (p *OpenAIImagesBatchProvider) usesDirectCheckpoints(job *BatchImageJob, shanghai bool) bool {
	return p != nil &&
		p.checkpoints != nil &&
		p.config != nil &&
		p.config.BatchImage.DeliveryEnabled &&
		p.config.BatchImage.DirectCheckpointDelivery &&
		strings.TrimSpace(p.config.BatchImage.DeliveryCOSPrefix) != "" &&
		!shanghai &&
		job != nil &&
		batchImageProviderOutputRef(job) == ""
}

// advanceDirectCheckpoints executes remaining items for OpenAI-provider-backed
// batches with bounded concurrency (<=4 and <=account.Concurrency), stages
// every item outcome (success or failure) in DB BatchImageCheckpointSource,
// and transitions directly to SUCCEEDED(BatchImageDirectCheckpointRef) inside
// the same Advance once all items are complete — eliminating both the 5s
// per-item requeue stalls and the 2MB*N results.jsonl COS round-trip.
func (p *OpenAIImagesBatchProvider) advanceDirectCheckpoints(
	ctx context.Context,
	job *BatchImageJob,
	batchID string,
	account *Account,
	advance bool,
) (*BatchProviderStatus, error) {
	staged, err := p.checkpoints.ListBatchImageCheckpointIDs(ctx, batchID, BatchImageCheckpointSource)
	if err != nil {
		return nil, batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_READ_FAILED", err)
	}
	if job.ItemCount > 0 && len(staged) >= job.ItemCount {
		if advance {
			if cleanupErr := p.cleanupItemObjects(ctx, batchID, job.ItemCount); cleanupErr != nil {
				slog.WarnContext(ctx, "batch_image.direct_attempt_cleanup_deferred", "batch_id", batchID, "error", cleanupErr)
			}
		}
		return batchImageOpenAISucceededStatus(BatchImageDirectCheckpointRef), nil
	}

	cancelled, err := p.cancelRequested(ctx, batchID)
	if err != nil {
		return nil, err
	}
	if cancelled && len(staged) == 0 {
		return &BatchProviderStatus{RawState: "CANCELLED", InternalState: BatchProviderStateCancelled, Done: true}, nil
	}
	if !advance {
		return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
	}
	if p.executor == nil {
		return nil, ErrBatchImageProviderSubmitFailed
	}

	manifest, err := p.openManifest(ctx, job, batchID)
	if err != nil {
		return nil, err
	}

	type indexedItem struct {
		index int
		item  BatchImageInputItem
	}
	pending := make([]indexedItem, 0, len(manifest.Input.Items))
	for idx, item := range manifest.Input.Items {
		if _, ok := staged[item.CustomID]; ok {
			continue
		}
		pending = append(pending, indexedItem{index: idx, item: item})
	}
	if len(pending) == 0 {
		if cleanupErr := p.cleanupItemObjects(ctx, batchID, len(manifest.Input.Items)); cleanupErr != nil {
			slog.WarnContext(ctx, "batch_image.direct_attempt_cleanup_deferred", "batch_id", batchID, "error", cleanupErr)
		}
		return batchImageOpenAISucceededStatus(BatchImageDirectCheckpointRef), nil
	}

	// Capacity pre-check once before launching new upstream paid work.
	if len(staged) == 0 {
		available, capacityErr := p.checkpoints.BatchImageCheckpointCapacityAvailable(ctx)
		if capacityErr != nil {
			return nil, batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_UNAVAILABLE", capacityErr)
		}
		if !available {
			return nil, batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_BACKLOG", nil)
		}
	}

	// Lightweight cached cancel check to avoid hitting cross-border COS multiple
	// times per item while still observing cancellation within <=2s.
	var (
		cancelMu        sync.Mutex
		cancelCached    = cancelled
		cancelCheckedAt = time.Now()
	)
	checkCancelled := func(checkCtx context.Context) (bool, error) {
		cancelMu.Lock()
		if cancelCached {
			cancelMu.Unlock()
			return true, nil
		}
		if time.Since(cancelCheckedAt) < batchImageOpenAICancelCheckInterval {
			cancelMu.Unlock()
			return false, nil
		}
		cancelMu.Unlock()

		c, cErr := p.cancelRequested(checkCtx, batchID)
		if cErr != nil {
			return false, cErr
		}
		cancelMu.Lock()
		cancelCheckedAt = time.Now()
		if c {
			cancelCached = true
		}
		cancelMu.Unlock()
		return c, nil
	}

	conc := batchImageOpenAIDirectMaxConcurrency
	if account != nil && account.Concurrency > 0 && account.Concurrency < conc {
		conc = account.Concurrency
	}
	if len(pending) < conc {
		conc = len(pending)
	}
	if conc < 1 {
		conc = 1
	}

	advanceStart := time.Now()
	resumable, canResume := p.executor.(resumableImageBatchItemExecutor)
	initialStaged := len(staged)

	var (
		stateMu           sync.Mutex
		checkpointMu      sync.Mutex
		realOutcomeStaged atomic.Bool
		cancelSeen        atomic.Bool
		hasPending        bool
		pollDelay         time.Duration
		hasBusy           bool
		hasAlreadyClaim   bool
		budgetExceeded    bool
		firstFatalErr     error
	)

	stageLine := func(customID string, line []byte, isRealOutcome bool) error {
		line = append(bytes.TrimSpace(line), '\n')
		if len(line) <= 1 || len(line) > batchImageOpenAIResultMaxBytes {
			return ErrBatchImageProviderInvalidInput
		}
		checkpointMu.Lock()
		defer checkpointMu.Unlock()
		_, stageErr := checkpointBatchImageResult(ctx, p.checkpoints, batchID, customID, BatchImageCheckpointSource,
			BatchImageResultCheckpoint{Data: line, MimeType: "application/x-ndjson"})
		if stageErr != nil {
			return batchImageDeliveryError("source_checkpoint", "PROVIDER_RESULT_CHECKPOINT_WRITE_FAILED", stageErr)
		}
		if isRealOutcome {
			realOutcomeStaged.Store(true)
		}
		stateMu.Lock()
		staged[customID] = struct{}{}
		stateMu.Unlock()
		return nil
	}

	handleCancellation := func(customID string) error {
		cancelSeen.Store(true)
		// Preserve CANCELLED terminal state when no real item result has been
		// recorded yet; only write per-item cancellation lines once at least
		// one real outcome exists and must still be delivered.
		if initialStaged == 0 && !realOutcomeStaged.Load() {
			return nil
		}
		line := batchImageOpenAIFailureLine(customID, "PROVIDER_BATCH_CANCELLED", "cancelled before a result was available")
		return stageLine(customID, line, false)
	}

	workCh := make(chan indexedItem, len(pending))
	for _, entry := range pending {
		workCh <- entry
	}
	close(workCh)

	var wg sync.WaitGroup
	for w := 0; w < conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for entry := range workCh {
				if ctx.Err() != nil {
					return
				}
				stateMu.Lock()
				if firstFatalErr != nil {
					stateMu.Unlock()
					return
				}
				stateMu.Unlock()

				// Respect per-Advance time budget after at least one item has started.
				if time.Since(advanceStart) >= batchImageOpenAIAdvanceBudget {
					stateMu.Lock()
					budgetExceeded = true
					stateMu.Unlock()
					return
				}

				item := entry.item
				itemIndex := entry.index

				isCancelled, cancelErr := checkCancelled(ctx)
				if cancelErr != nil {
					stateMu.Lock()
					if firstFatalErr == nil {
						firstFatalErr = cancelErr
					}
					stateMu.Unlock()
					return
				}
				if isCancelled {
					if err := handleCancellation(item.CustomID); err != nil {
						stateMu.Lock()
						if firstFatalErr == nil {
							firstFatalErr = err
						}
						stateMu.Unlock()
						return
					}
					continue
				}

				attemptKey := p.itemAttemptKey(batchID, itemIndex)
				previouslyStarted := false
				if startedExists, startedErr := p.store.Exists(ctx, attemptKey); startedErr != nil {
					stateMu.Lock()
					if firstFatalErr == nil {
						firstFatalErr = ErrBatchImageProviderStorageUnavailable.WithCause(startedErr)
					}
					stateMu.Unlock()
					return
				} else if startedExists {
					// Blue-green handoff compatibility: if a previous release already
					// wrote itemResultKey to COS before this release took over, migrate
					// that result into the local DB checkpoint instead of dropping it.
					legacyResultKey := p.itemResultKey(batchID, itemIndex)
					if legacyExists, legacyCheckErr := p.store.Exists(ctx, legacyResultKey); legacyCheckErr != nil {
						stateMu.Lock()
						if firstFatalErr == nil {
							firstFatalErr = ErrBatchImageProviderStorageUnavailable.WithCause(legacyCheckErr)
						}
						stateMu.Unlock()
						return
					} else if legacyExists {
						body, _, _, openErr := p.store.Open(ctx, legacyResultKey)
						if openErr != nil {
							stateMu.Lock()
							if firstFatalErr == nil {
								firstFatalErr = ErrBatchImageProviderStorageUnavailable.WithCause(openErr)
							}
							stateMu.Unlock()
							return
						}
						legacyPayload, readErr := io.ReadAll(io.LimitReader(body, batchImageOpenAIResultMaxBytes+1))
						_ = body.Close()
						if readErr != nil || len(legacyPayload) == 0 || len(legacyPayload) > batchImageOpenAIResultMaxBytes {
							stateMu.Lock()
							if firstFatalErr == nil {
								firstFatalErr = ErrBatchImageProviderStorageUnavailable.WithCause(readErr)
							}
							stateMu.Unlock()
							return
						}
						if err := stageLine(item.CustomID, legacyPayload, true); err != nil {
							stateMu.Lock()
							if firstFatalErr == nil {
								firstFatalErr = err
							}
							stateMu.Unlock()
							return
						}
						continue
					}
					if canResume {
						previouslyStarted = true
					} else {
						line := batchImageOpenAIFailureLine(item.CustomID, "PROVIDER_ATTEMPT_OUTCOME_UNKNOWN", "the previous upstream attempt ended before its result was durably recorded")
						if err := stageLine(item.CustomID, line, true); err != nil {
							stateMu.Lock()
							if firstFatalErr == nil {
								firstFatalErr = err
							}
							stateMu.Unlock()
							return
						}
						continue
					}
				}

				started := previouslyStarted
				executionTimeout := p.itemExecutionTimeout
				if executionTimeout <= 0 {
					executionTimeout = batchImageOpenAIItemTimeout
				}
				itemCtx, cancelItem := context.WithTimeout(ctx, executionTimeout)
				execute := p.executor.Execute
				if previouslyStarted {
					execute = func(execCtx context.Context, a *Account, r OpenAIImageBatchItemRequest, _ func() error) (*OpenAIImageBatchItemResult, error) {
						return resumable.Resume(context.WithValue(execCtx, directImagePollKey{}, true), a, r)
					}
				}
				request := manifest.Input.openAIItemRequest(item)
				request.StateKey = attemptKey + ".upstream"
				request.BatchID = batchID
				request.GroupID = batchImageJobFallbackGroupID(job)
				canSubmit := func() error {
					if err := itemCtx.Err(); err != nil {
						return err
					}
					c, cErr := checkCancelled(itemCtx)
					if cErr != nil {
						return cErr
					}
					if c {
						return errBatchImageOpenAICancelled
					}
					return itemCtx.Err()
				}

				var result *OpenAIImageBatchItemResult
				var executeErr error
				for attempt := 0; ; attempt++ {
					result, executeErr = execute(itemCtx, account, request, func() error {
						if err := canSubmit(); err != nil {
							return err
						}
						if attempt > 0 {
							slog.InfoContext(itemCtx, "batch_image.upstream_submit_retry", "batch_id", batchID, "provider", p.Name(), "model", request.Model, "retry", attempt)
							return nil
						}
						marker := []byte(time.Now().UTC().Format(time.RFC3339Nano))
						claimed, claimErr := p.store.PutIfAbsent(itemCtx, attemptKey, "text/plain", bytes.NewReader(marker), int64(len(marker)))
						if claimErr != nil {
							return ErrBatchImageProviderStorageUnavailable.WithCause(claimErr)
						}
						if !claimed {
							return errBatchImageOpenAIAttemptAlreadyClaimed
						}
						if err := canSubmit(); err != nil {
							if deleteErr := p.store.Delete(ctx, []string{attemptKey}); deleteErr != nil {
								return ErrBatchImageProviderStorageUnavailable.WithCause(deleteErr)
							}
							return err
						}
						started = true
						return nil
					})
					if !started || previouslyStarted || result != nil {
						break
					}
					delay, retry := batchImageSubmitRetryDelay(itemCtx, attempt, executeErr)
					if !retry {
						break
					}
					if executeErr = sleepWithContext(itemCtx, delay); executeErr != nil {
						break
					}
					if executeErr = canSubmit(); executeErr != nil {
						break
					}
				}
				itemTimedOut := errors.Is(executeErr, context.DeadlineExceeded) && ctx.Err() == nil
				cancelItem()

				if ctx.Err() != nil {
					return
				}
				if errors.Is(executeErr, errImageBatchPollReview) {
					stateMu.Lock()
					firstFatalErr = executeErr
					stateMu.Unlock()
					return
				}
				if errors.Is(executeErr, errImageBatchItemPending) {
					stateMu.Lock()
					var wait *imageBatchPollDelay
					if errors.As(executeErr, &wait) && wait.delay > pollDelay {
						pollDelay = wait.delay
					}
					hasPending = true
					stateMu.Unlock()
					continue
				}
				if errors.Is(executeErr, errBatchImageOpenAIAccountBusy) && !started {
					stateMu.Lock()
					hasBusy = true
					stateMu.Unlock()
					continue
				}
				if errors.Is(executeErr, errBatchImageOpenAICancelled) {
					if err := handleCancellation(item.CustomID); err != nil {
						stateMu.Lock()
						if firstFatalErr == nil {
							firstFatalErr = err
						}
						stateMu.Unlock()
						return
					}
					continue
				}
				if errors.Is(executeErr, errBatchImageOpenAIAttemptAlreadyClaimed) && !started {
					stateMu.Lock()
					hasAlreadyClaim = true
					stateMu.Unlock()
					continue
				}
				if executeErr != nil && !started {
					stateMu.Lock()
					if firstFatalErr == nil {
						firstFatalErr = executeErr
					}
					stateMu.Unlock()
					return
				}

				var line []byte
				if itemTimedOut {
					line = batchImageOpenAIFailureLine(item.CustomID, "PROVIDER_ITEM_TIMEOUT", "the upstream image request exceeded its per-item execution deadline")
				} else if executeErr != nil {
					line = batchImageOpenAIFailureLine(item.CustomID, "PROVIDER_ITEM_FAILED", sanitizeBatchImagePublicMessage(executeErr.Error()))
				} else {
					var lineErr error
					line, lineErr = batchImageOpenAISuccessLine(item.CustomID, result)
					if lineErr != nil {
						line = batchImageOpenAIFailureLine(item.CustomID, "EMPTY_IMAGE_OUTPUT", "OpenAI Images returned no usable image output")
					}
				}
				if err := stageLine(item.CustomID, line, true); err != nil {
					stateMu.Lock()
					if firstFatalErr == nil {
						firstFatalErr = err
					}
					stateMu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(firstFatalErr, errImageBatchPollReview) {
		if err := p.holdForPollReview(ctx, batchID, firstFatalErr.Error()); err != nil {
			return nil, err
		}
		// Re-read the persisted review state without transitioning it to running.
		return &BatchProviderStatus{RawState: "POLL_REVIEW", InternalState: BatchProviderStateQueued, SuggestedRequeueAfter: batchImageOpenAIContinueDelay}, nil
	}
	if firstFatalErr != nil {
		return nil, firstFatalErr
	}

	// Check if all items are now durably staged in DB checkpoints.
	allStaged := true
	for _, item := range manifest.Input.Items {
		if _, ok := staged[item.CustomID]; !ok {
			allStaged = false
			break
		}
	}
	if allStaged {
		if cleanupErr := p.cleanupItemObjects(ctx, batchID, len(manifest.Input.Items)); cleanupErr != nil {
			slog.WarnContext(ctx, "batch_image.direct_attempt_cleanup_deferred", "batch_id", batchID, "error", cleanupErr)
		}
		return batchImageOpenAISucceededStatus(BatchImageDirectCheckpointRef), nil
	}

	if (cancelCached || cancelSeen.Load()) && len(staged) == 0 {
		return &BatchProviderStatus{RawState: "CANCELLED", InternalState: BatchProviderStateCancelled, Done: true}, nil
	}
	if cancelSeen.Load() && len(staged) > 0 {
		return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
	}
	if hasPending || hasBusy {
		delay := pollDelay
		if delay <= 0 {
			delay = 2 * time.Second
		}
		if hasBusy && !hasPending {
			delay = batchImageOpenAIAccountBusyDelay
		}
		return batchImageOpenAIRunningStatus(delay), nil
	}
	if budgetExceeded || hasAlreadyClaim {
		return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
	}
	return batchImageOpenAIRunningStatus(batchImageOpenAIContinueDelay), nil
}

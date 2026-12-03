package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func (s *OpenAIGatewayService) upscaleOpenAIImageResults(
	ctx context.Context,
	parsed *OpenAIImagesRequest,
	results []openAIResponsesImageResult,
) error {
	if parsed == nil {
		return imageUpscaleError("INVALID_REQUEST", 0, false, nil)
	}
	if _, required := RequestedImageUpscaleScale(parsed.Size); !required {
		return nil
	}
	if s == nil || s.imageUpscaler == nil || !s.imageUpscaler.Active() {
		return imageUpscaleError("UNAVAILABLE", 0, false, nil)
	}
	upscaleCtx, cancelUpscale := imageUpscaleOperationContext(ctx, s.imageUpscaler.cfg, len(results))
	defer cancelUpscale()
	workClass := imageUpscaleWorkInteractive
	if len(results) > 1 {
		workClass = imageUpscaleWorkBatch
	}

	type workItem struct {
		index      int
		scale      int
		actualSize string
		required   bool
	}
	plan := make([]workItem, len(results))
	for i := range results {
		actualSize := detectOpenAIImageResultSize(results[i].Result)
		width, height, ok := parseImageBillingDimensions(actualSize)
		if !ok {
			return imageUpscaleError("INVALID_SOURCE_IMAGE", 0, false, nil)
		}
		scale, required := imageUpscaleScaleForDimensions(parsed.Size, width, height)
		plan[i] = workItem{index: i, scale: scale, actualSize: actualSize, required: required}
	}

	type slotOut struct {
		result *ImageUpscaleResult
		err    error
	}
	outputs := make([]slotOut, len(results))
	var firstErrOnce sync.Once
	var firstErr error
	maxConc := min(len(results), s.imageUpscaler.batchUpscaleConcurrency())
	if maxConc <= 1 {
		for _, w := range plan {
			if !w.required {
				continue
			}
			var res *ImageUpscaleResult
			var err error
			if workClass == imageUpscaleWorkBatch {
				res, err = s.imageUpscaler.UpscaleBase64Batch(upscaleCtx, results[w.index].Result, w.scale)
			} else {
				res, err = s.imageUpscaler.UpscaleBase64(upscaleCtx, results[w.index].Result, w.scale)
			}
			if err != nil {
				for i := range outputs {
					if outputs[i].result != nil {
						clearBytes(outputs[i].result.Data)
					}
				}
				return err
			}
			outputs[w.index] = slotOut{result: res}
		}
	} else {
		workerCtx, cancelWorkers := context.WithCancel(upscaleCtx)
		defer cancelWorkers()
		recordErr := func(err error) {
			if err == nil {
				return
			}
			firstErrOnce.Do(func() {
				firstErr = err
				cancelWorkers()
			})
		}
		sem := make(chan struct{}, maxConc)
		var wg sync.WaitGroup
		for _, w := range plan {
			if !w.required {
				continue
			}
			w := w
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-workerCtx.Done():
					err := imageUpscaleError("JOB_TIMEOUT", 0, true, workerCtx.Err())
					outputs[w.index].err = err
					recordErr(err)
					return
				}
				var res *ImageUpscaleResult
				var err error
				if workClass == imageUpscaleWorkBatch {
					res, err = s.imageUpscaler.UpscaleBase64Batch(workerCtx, results[w.index].Result, w.scale)
				} else {
					res, err = s.imageUpscaler.UpscaleBase64(workerCtx, results[w.index].Result, w.scale)
				}
				outputs[w.index] = slotOut{result: res, err: err}
				recordErr(err)
			}()
		}
		wg.Wait()
	}

	if firstErr == nil {
		for i := range outputs {
			if outputs[i].err != nil {
				firstErr = outputs[i].err
				break
			}
		}
	}
	if firstErr != nil {
		for i := range outputs {
			if outputs[i].result != nil {
				clearBytes(outputs[i].result.Data)
			}
		}
		return firstErr
	}
	for _, w := range plan {
		if !w.required {
			results[w.index].Size = w.actualSize
			continue
		}
		res := outputs[w.index].result
		results[w.index].Result = base64.StdEncoding.EncodeToString(res.Data)
		results[w.index].OutputFormat = strings.TrimPrefix(res.MimeType, "image/")
		results[w.index].Size = fmt.Sprintf("%dx%d", res.Width, res.Height)
		clearBytes(res.Data)
	}
	return nil
}

func (s *OpenAIGatewayService) upscaleOpenAIImagesResponse(
	ctx context.Context,
	account *Account,
	parsed *OpenAIImagesRequest,
	body []byte,
) ([]byte, error) {
	if s == nil || s.imageUpscaler == nil || !s.imageUpscaler.Active() {
		return nil, imageUpscaleError("UNAVAILABLE", 0, false, nil)
	}
	if parsed == nil {
		return nil, imageUpscaleError("INVALID_REQUEST", 0, false, nil)
	}
	_, required := RequestedImageUpscaleScale(parsed.Size)
	if !required {
		return body, nil
	}
	if !gjson.ValidBytes(body) {
		return nil, imageUpscaleError("INVALID_IMAGE_RESPONSE", 0, false, nil)
	}
	items := gjson.GetBytes(body, "data")
	itemList := items.Array()
	if !items.IsArray() || len(itemList) == 0 {
		return nil, imageUpscaleError("MISSING_IMAGE_OUTPUT", 0, false, nil)
	}
	expectedCount := parsed.N
	if expectedCount <= 0 {
		expectedCount = 1
	}
	if len(itemList) != expectedCount {
		return nil, imageUpscaleError(
			"INVALID_IMAGE_COUNT",
			0,
			false,
			fmt.Errorf("upstream returned %d images, expected %d", len(itemList), expectedCount),
		)
	}
	upscaleCtx, cancelUpscale := imageUpscaleOperationContext(ctx, s.imageUpscaler.cfg, len(itemList))
	defer cancelUpscale()
	workClass := imageUpscaleWorkInteractive
	if len(itemList) > 1 {
		workClass = imageUpscaleWorkBatch
	}

	type rewrittenItem struct {
		resultEncoded  string
		resultURL      string
		resultMimeType string
		resultWidth    int
		resultHeight   int
		err            error
	}
	outcomes := make([]rewrittenItem, len(itemList))
	var firstErrOnce sync.Once
	var firstErr error
	maxConc := min(len(itemList), s.imageUpscaler.batchUpscaleConcurrency())
	workerCtx, cancelWorkers := context.WithCancel(upscaleCtx)
	defer cancelWorkers()
	recordErr := func(err error) {
		if err == nil {
			return
		}
		firstErrOnce.Do(func() {
			firstErr = err
			cancelWorkers()
		})
	}
	sem := make(chan struct{}, maxConc)
	var wg sync.WaitGroup

	for index, item := range itemList {
		encoded := strings.TrimSpace(item.Get("b64_json").String())
		rawURL := strings.TrimSpace(item.Get("url").String())
		if encoded == "" && rawURL == "" {
			cancelWorkers()
			wg.Wait()
			return nil, imageUpscaleError("MISSING_IMAGE_OUTPUT", 0, false, nil)
		}
		if encoded != "" {
			normalized, normalizeErr := prepareUpscaleSourceBase64(encoded, imageUpscaleMaxSourceBytes)
			if normalizeErr != nil {
				cancelWorkers()
				wg.Wait()
				return nil, normalizeErr
			}
			source, decodeErr := decodePreparedUpscaleSourceBase64(normalized)
			if decodeErr != nil {
				cancelWorkers()
				wg.Wait()
				return nil, decodeErr
			}
			width, height, detectedMime, configErr := decodeUpscaleImageConfig(source)
			clearBytes(source)
			if configErr != nil {
				cancelWorkers()
				wg.Wait()
				return nil, imageUpscaleError("INVALID_SOURCE_IMAGE", 0, false, configErr)
			}
			scale, needsUpscale := imageUpscaleScaleForDimensions(parsed.Size, width, height)
			if !needsUpscale {
				outcomes[index] = rewrittenItem{
					resultEncoded:  encoded,
					resultMimeType: detectedMime,
					resultWidth:    width,
					resultHeight:   height,
				}
				continue
			}
			runItem := func(idx int, enc string, sc int) {
				var result *ImageUpscaleResult
				var upscaleErr error
				if workClass == imageUpscaleWorkBatch {
					result, upscaleErr = s.imageUpscaler.UpscaleBase64Batch(workerCtx, enc, sc)
				} else {
					result, upscaleErr = s.imageUpscaler.UpscaleBase64(workerCtx, enc, sc)
				}
				if upscaleErr != nil {
					outcomes[idx].err = upscaleErr
					recordErr(upscaleErr)
					return
				}
				outcomes[idx] = rewrittenItem{
					resultEncoded:  base64.StdEncoding.EncodeToString(result.Data),
					resultURL:      result.URL,
					resultMimeType: result.MimeType,
					resultWidth:    result.Width,
					resultHeight:   result.Height,
				}
				clearBytes(result.Data)
			}
			if maxConc <= 1 {
				runItem(index, encoded, scale)
				if outcomes[index].err != nil {
					return nil, outcomes[index].err
				}
				continue
			}
			idx, enc, sc := index, encoded, scale
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-workerCtx.Done():
					err := imageUpscaleError("JOB_TIMEOUT", 0, true, workerCtx.Err())
					outcomes[idx].err = err
					recordErr(err)
					return
				}
				runItem(idx, enc, sc)
			}()
		} else {
			runURLItem := func(idx int, u string) {
				result, upscaleErr := s.imageUpscaler.upscaleBase64FromLoaderToRequestedSize(workerCtx, parsed.Size, workClass, func(loadCtx context.Context) (string, error) {
					if len(u) >= len("data:") && strings.EqualFold(u[:len("data:")], "data:") {
						return u, nil
					}
					loaded, loadErr := s.fetchOpenAIImageURLBase64(loadCtx, account, u)
					if loadErr != nil {
						return "", imageUpscaleError("SOURCE_DOWNLOAD_FAILED", 0, true, loadErr)
					}
					return loaded, nil
				})
				if upscaleErr != nil {
					outcomes[idx].err = upscaleErr
					recordErr(upscaleErr)
					return
				}
				outcomes[idx] = rewrittenItem{
					resultEncoded:  base64.StdEncoding.EncodeToString(result.Data),
					resultURL:      result.URL,
					resultMimeType: result.MimeType,
					resultWidth:    result.Width,
					resultHeight:   result.Height,
				}
				clearBytes(result.Data)
			}
			if maxConc <= 1 {
				runURLItem(index, rawURL)
				if outcomes[index].err != nil {
					return nil, outcomes[index].err
				}
				continue
			}
			idx, u := index, rawURL
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-workerCtx.Done():
					err := imageUpscaleError("JOB_TIMEOUT", 0, true, workerCtx.Err())
					outcomes[idx].err = err
					recordErr(err)
					return
				}
				runURLItem(idx, u)
			}()
		}
	}
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}
	for i := range outcomes {
		if outcomes[i].err != nil {
			return nil, outcomes[i].err
		}
	}

	// Apply sjson mutations sequentially in deterministic index order.
	updated := body
	for index, item := range itemList {
		out := outcomes[index]
		if out.resultURL == "" && (parsed == nil || parsed.ResponseFormat != "url" || item.Get("b64_json").Exists()) {
			var err error
			updated, err = sjson.SetBytes(updated, fmt.Sprintf("data.%d.b64_json", index), out.resultEncoded)
			if err != nil {
				return nil, imageUpscaleError("RESPONSE_REWRITE_FAILED", 0, false, err)
			}
		}
		if (parsed != nil && parsed.ResponseFormat == "url") || item.Get("url").Exists() || out.resultURL != "" {
			dataURL := out.resultURL
			if dataURL == "" {
				dataURL = "data:" + out.resultMimeType + ";base64," + out.resultEncoded
			}
			var err error
			updated, err = sjson.SetBytes(updated, fmt.Sprintf("data.%d.url", index), dataURL)
			if err != nil {
				return nil, imageUpscaleError("RESPONSE_REWRITE_FAILED", 0, false, err)
			}
		}
		updated, _ = sjson.SetBytes(updated, fmt.Sprintf("data.%d.size", index), fmt.Sprintf("%dx%d", out.resultWidth, out.resultHeight))
		if index == 0 {
			updated, _ = sjson.SetBytes(updated, "size", fmt.Sprintf("%dx%d", out.resultWidth, out.resultHeight))
		}
	}
	return updated, nil
}

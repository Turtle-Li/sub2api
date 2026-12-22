package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	_ "golang.org/x/image/webp"
)

const (
	GoodPutWanImageModel            = "wan2.7-image"
	GoodPutWanImageUpstreamModel    = "wan/wan2.7-image"
	goodPutWanImagePreferCents      = 19 // Strictly cheaper than Aliyun official ¥0.20/image (currently ¥0.10, 50% off)
	goodPutWanImageHardCeilingCents = 20 // Never exceed Aliyun official ¥0.20/image list price
	goodPutWanImageMaxBytes         = 24 << 20
	goodPutWanImageCacheTTL         = 60 * time.Second
	goodPutWanImageErrorCacheTTL    = 15 * time.Second
)

func isGoodPutOriginURL(raw string) bool {
	base := strings.TrimSuffix(strings.TrimSpace(raw), "/")
	return base == goodPutVideoOrigin || base == goodPutVideoOrigin+"/v1"
}

func isGoodPutWanImageMapping(model, target string) bool {
	return model == GoodPutWanImageModel && target == GoodPutWanImageUpstreamModel
}

func isGoodPutWanImageAccount(a *Account, requestedModel string) bool {
	if a == nil || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || requestedModel != GoodPutWanImageModel {
		return false
	}
	if !isGoodPutOriginURL(a.GetCredential("base_url")) {
		return false
	}
	return a.GetModelMapping()[GoodPutWanImageModel] == GoodPutWanImageUpstreamModel
}

func defaultGoodPutWanImageBridgeModel() bridgeModel {
	sizes := []bridgeSize{
		{ImageSize: "1K", AspectRatio: "1:1", Size: "1024*1024"},
		{ImageSize: "1K", AspectRatio: "2:3", Size: "683*1024"},
		{ImageSize: "1K", AspectRatio: "3:2", Size: "1024*683"},
		{ImageSize: "1K", AspectRatio: "3:4", Size: "768*1024"},
		{ImageSize: "1K", AspectRatio: "4:3", Size: "1024*768"},
		{ImageSize: "1K", AspectRatio: "4:5", Size: "819*1024"},
		{ImageSize: "1K", AspectRatio: "5:4", Size: "1024*819"},
		{ImageSize: "1K", AspectRatio: "9:16", Size: "576*1024"},
		{ImageSize: "1K", AspectRatio: "16:9", Size: "1024*576"},
		{ImageSize: "2K", AspectRatio: "1:1", Size: "2048*2048"},
		{ImageSize: "2K", AspectRatio: "2:3", Size: "1365*2048"},
		{ImageSize: "2K", AspectRatio: "3:2", Size: "2048*1365"},
		{ImageSize: "2K", AspectRatio: "3:4", Size: "1536*2048"},
		{ImageSize: "2K", AspectRatio: "4:3", Size: "2048*1536"},
		{ImageSize: "2K", AspectRatio: "4:5", Size: "1638*2048"},
		{ImageSize: "2K", AspectRatio: "5:4", Size: "2048*1638"},
		{ImageSize: "2K", AspectRatio: "9:16", Size: "1152*2048"},
		{ImageSize: "2K", AspectRatio: "16:9", Size: "2048*1152"},
	}
	return bridgeModel{
		Model:          GoodPutWanImageModel,
		ProfileVersion: "2",
		BatchImageModelCapabilities: BatchImageModelCapabilities{
			ImageSizes:         []string{"1K", "2K"},
			AspectRatios:       []string{"1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9"},
			DefaultImageSize:   "2K",
			DefaultAspectRatio: "1:1",
			MaxReferenceImages: 9,
			ResponseMimeTypes:  []string{"image/png", "image/jpeg", "image/webp"},
		},
		Sizes: sizes,
	}
}

func goodPutWanImageCatalogPrice(reader io.Reader) (*big.Rat, bool) {
	const maxCatalogBytes = 256 << 10
	body, err := io.ReadAll(io.LimitReader(reader, maxCatalogBytes+1))
	if err != nil || len(body) > maxCatalogBytes {
		return nil, false
	}
	var catalog struct {
		Models []struct {
			Model string          `json:"public_model"`
			Price json.RawMessage `json:"price"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &catalog); err != nil {
		return nil, false
	}
	var matched *big.Rat
	for _, item := range catalog.Models {
		if item.Model != GoodPutWanImageUpstreamModel {
			continue
		}
		if matched != nil {
			return nil, false
		}
		rat, ok := parseGoodPutImageMeterPrice(item.Price)
		if !ok {
			return nil, false
		}
		matched = rat
	}
	return matched, matched != nil
}

func parseGoodPutImageMeterPrice(data json.RawMessage) (*big.Rat, bool) {
	var price struct {
		Mode     string                     `json:"mode"`
		Currency string                     `json:"currency"`
		Image    string                     `json:"per_image"`
		Seconds  *json.RawMessage           `json:"per_video_second"`
		ResTiers map[string]string          `json:"per_video_second_tiers"`
		Tiers    []json.RawMessage          `json:"tiers"`
		Windows  []json.RawMessage          `json:"windows"`
		Chars    *json.RawMessage           `json:"per_1k_characters"`
		Input    *json.RawMessage           `json:"input_per_1m"`
		Output   *json.RawMessage           `json:"output_per_1m"`
		Read     *json.RawMessage           `json:"cache_read_per_1m"`
		Cache    *json.RawMessage           `json:"cache_creation_per_1m"`
		Meters   []goodPutVideoCatalogMeter `json:"meter_prices"`
	}
	if err := json.Unmarshal(data, &price); err != nil || price.Mode != "meter" || price.Currency != "CNY" ||
		len(price.Tiers)+len(price.Windows)+len(price.ResTiers) != 0 ||
		price.Seconds != nil || price.Chars != nil || price.Input != nil || price.Output != nil || price.Read != nil || price.Cache != nil {
		return nil, false
	}
	if len(price.Meters) != 1 || price.Meters[0].Meter != "images" || price.Meters[0].Unit != "image" {
		return nil, false
	}
	if !goodPutDecimalPrice.MatchString(price.Image) || !goodPutDecimalPrice.MatchString(price.Meters[0].Price) {
		return nil, false
	}
	rate, ok := new(big.Rat).SetString(price.Image)
	meterRate, parsed := new(big.Rat).SetString(price.Meters[0].Price)
	if !ok || !parsed || rate.Sign() <= 0 || rate.Cmp(meterRate) != 0 {
		return nil, false
	}
	return rate, true
}

func (e *bridgeImageExecutor) goodPutWanImageAvailable() bool {
	return e != nil && e.provider == BatchImageProviderWan &&
		e.gateway != nil && e.gateway.httpUpstream != nil && e.gateway.concurrencyService != nil
}

func (e *bridgeImageExecutor) resolveGoodPutWanImagePrice(ctx context.Context, account *Account) (*big.Rat, bool) {
	if !e.goodPutWanImageAvailable() || account == nil {
		return nil, false
	}
	proxy, err := ResolveAccountProxyURL(account)
	if err != nil {
		return nil, false
	}

	now := time.Now()
	e.goodPutPriceMu.Lock()
	if !e.goodPutPriceFetchedAt.IsZero() && e.goodPutPriceProxy == proxy {
		ttl := goodPutWanImageErrorCacheTTL
		if e.goodPutPriceRat != nil {
			ttl = goodPutWanImageCacheTTL
		}
		if now.Sub(e.goodPutPriceFetchedAt) < ttl {
			cached := e.goodPutPriceRat
			e.goodPutPriceMu.Unlock()
			if cached == nil {
				return nil, false
			}
			return new(big.Rat).Set(cached), true
		}
	}
	e.goodPutPriceMu.Unlock()

	if _, err := e.gateway.validateUpstreamBaseURL(goodPutVideoCatalogURL); err != nil {
		e.storeGoodPutPriceCache(proxy, nil)
		return nil, false
	}
	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	reqCtx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(reqCtx))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, goodPutVideoCatalogURL, nil)
	if err != nil {
		e.storeGoodPutPriceCache(proxy, nil)
		return nil, false
	}
	req.Header.Set("Accept", "application/json")
	resp, err := e.gateway.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	if err != nil {
		e.storeGoodPutPriceCache(proxy, nil)
		return nil, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		e.storeGoodPutPriceCache(proxy, nil)
		return nil, false
	}
	rat, ok := goodPutWanImageCatalogPrice(resp.Body)
	if !ok {
		e.storeGoodPutPriceCache(proxy, nil)
		return nil, false
	}
	e.storeGoodPutPriceCache(proxy, rat)
	return new(big.Rat).Set(rat), true
}

func (e *bridgeImageExecutor) storeGoodPutPriceCache(proxy string, rat *big.Rat) {
	e.goodPutPriceMu.Lock()
	defer e.goodPutPriceMu.Unlock()
	e.goodPutPriceProxy = proxy
	e.goodPutPriceFetchedAt = time.Now()
	if rat == nil {
		e.goodPutPriceRat = nil
	} else {
		e.goodPutPriceRat = new(big.Rat).Set(rat)
	}
}

func (e *bridgeImageExecutor) goodPutWanImageModel() bridgeModel {
	if m, ok := e.models[GoodPutWanImageModel]; ok && len(m.Sizes) > 0 {
		return m
	}
	return defaultGoodPutWanImageBridgeModel()
}

func (e *bridgeImageExecutor) executeGoodPutWanImage(ctx context.Context, account *Account, r OpenAIImageBatchItemRequest, before func() error) (*OpenAIImageBatchItemResult, error) {
	if !e.goodPutWanImageAvailable() || !isGoodPutWanImageAccount(account, r.Model) {
		return nil, ErrBatchImageProviderUnsupportedAccount
	}
	if len(r.ReferenceImages) > 0 {
		return nil, ErrBatchImageProviderUnsupportedAccount
	}
	m := e.goodPutWanImageModel()
	sizeStr := m.size(r.ImageSize, r.AspectRatio)
	if strings.TrimSpace(r.Prompt) == "" || utf8.RuneCountInString(r.Prompt) > 6000 || sizeStr == "" ||
		(r.ResponseMimeType != "" && !slices.Contains(m.ResponseMimeTypes, r.ResponseMimeType)) {
		return nil, ErrBatchImageProviderInvalidInput
	}
	apiKey := batchImageProviderAPIKey(account)
	if apiKey == "" {
		return nil, ErrBatchImageProviderUnsupportedAccount
	}

	// Enforce GoodPut price ceiling before spending or marking attempt started.
	rat, ok := e.resolveGoodPutWanImagePrice(ctx, account)
	if !ok || rat.Cmp(big.NewRat(goodPutWanImageHardCeilingCents, 100)) > 0 {
		if ok && e.gateway != nil {
			notifyGoodPutCeilingBlocked(e.gateway.cfg, GoodPutWanImageModel, fmt.Sprintf("GoodPut 生图单价 ¥%s/张 超过安全天花板 ¥0.20/张", rat.FloatString(2)))
		}
		return nil, errors.New("goodput wan2.7-image price unavailable or exceeds ceiling")
	}

	if _, err := e.gateway.validateUpstreamBaseURL(goodPutVideoOrigin); err != nil {
		return nil, err
	}
	proxy, err := ResolveAccountProxyURL(account)
	if err != nil {
		return nil, err
	}

	slot, err := e.gateway.tryAcquireAccountSlot(ctx, account.ID, account.Concurrency)
	if err != nil {
		return nil, err
	}
	if slot == nil || !slot.Acquired {
		return nil, errBatchImageOpenAIAccountBusy
	}
	if slot.ReleaseFunc != nil {
		defer slot.ReleaseFunc()
	}

	payload, err := json.Marshal(struct {
		Model  string `json:"model"`
		Prompt string `json:"prompt"`
		Size   string `json:"size"`
		N      int    `json:"n"`
	}{
		Model:  GoodPutWanImageUpstreamModel,
		Prompt: r.Prompt,
		Size:   sizeStr,
		N:      1,
	})
	if err != nil {
		return nil, ErrBatchImageProviderInvalidInput
	}

	if before != nil {
		if err := before(); err != nil {
			return nil, err
		}
	}

	reqCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	reqCtx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(reqCtx))
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, goodPutVideoOrigin+"/v1/images/generations", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := e.gateway.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	if err != nil {
		return nil, errors.New("goodput wan image submission outcome unknown")
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, &batchImageTemporarySubmitRejection{retryAfter: parseGoodPutRetryAfter(resp.Header.Get("Retry-After"))}
	}
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, goodPutWanImageMaxBytes+1))
	if readErr != nil || len(respBody) > goodPutWanImageMaxBytes {
		return nil, errors.New("goodput wan image response unreadable; outcome unknown")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("goodput wan image rejected with status %d", resp.StatusCode)
	}

	var parsed struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
			URL     string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil || len(parsed.Data) != 1 {
		return nil, errors.New("goodput wan image did not return one confirmed image")
	}
	item := parsed.Data[0]
	if encoded := strings.TrimSpace(item.B64JSON); encoded != "" {
		return decodeGoodPutImageBase64(encoded)
	}
	imageURL := strings.TrimSpace(item.URL)
	if imageURL == "" {
		return nil, errors.New("goodput wan image missing image content")
	}
	rawBytes, err := e.downloadGoodPutImageURL(ctx, account, proxy, imageURL)
	if err != nil {
		return nil, err
	}
	return decodeGoodPutImageBytes(rawBytes)
}

func (e *bridgeImageExecutor) downloadGoodPutImageURL(ctx context.Context, account *Account, proxy, rawURL string) ([]byte, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil || !strings.EqualFold(parsedURL.Scheme, "https") || parsedURL.Host == "" {
		return nil, errors.New("goodput wan image URL is invalid")
	}
	dlCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	// Never send GoodPut Authorization header to third-party OSS/CDN download URLs.
	dlCtx = WithHTTPUpstreamPublicHostsOnly(dlCtx)
	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := e.gateway.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	if err != nil {
		return nil, errors.New("failed to download goodput wan image")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("goodput wan image download returned status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, goodPutWanImageMaxBytes+1))
	if err != nil || len(data) == 0 || len(data) > goodPutWanImageMaxBytes {
		return nil, errors.New("goodput wan image download exceeds size limit")
	}
	return data, nil
}

func decodeGoodPutImageBase64(encoded string) (*OpenAIImageBatchItemResult, error) {
	if len(encoded) == 0 || len(encoded) > base64.StdEncoding.EncodedLen(goodPutWanImageMaxBytes) {
		return nil, errors.New("goodput wan image exceeds size limit")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errors.New("invalid base64 in goodput wan image response")
	}
	return decodeGoodPutImageBytes(data)
}

func decodeGoodPutImageBytes(data []byte) (*OpenAIImageBatchItemResult, error) {
	if len(data) == 0 || len(data) > goodPutWanImageMaxBytes {
		return nil, errors.New("invalid image bytes from goodput wan image")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 64*1024*1024 ||
		(format != "png" && format != "jpeg" && format != "webp") {
		return nil, errors.New("unsupported image content from goodput wan image")
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return nil, errors.New("corrupt image content from goodput wan image")
	}
	return &OpenAIImageBatchItemResult{
		Base64Data: base64.StdEncoding.EncodeToString(data),
		MimeType:   "image/" + format,
	}, nil
}

func parseGoodPutRetryAfter(header string) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return 5 * time.Second
	}
	if secs, err := strconv.Atoi(header); err == nil && secs >= 0 && secs <= 3600 {
		return time.Duration(secs) * time.Second
	}
	return 5 * time.Second
}

func batchImageRequestHasReferences(req BatchImageSubmitRequest) bool {
	if len(req.SharedReferenceImages) > 0 {
		return true
	}
	for _, item := range req.Items {
		if len(item.ReferenceImages) > 0 {
			return true
		}
	}
	return false
}

// orderWanImageAccounts prioritizes GoodPut when text-only wan2.7-image is
// strictly cheaper than official Aliyun pricing (<= ¥0.19/image), prefers Kie.ai
// ahead of official VSO when reference images are present, for wan2.7-image-pro,
// or when GoodPut returns to official list price (¥0.20), and skips GoodPut
// completely when reference images are present or price exceeds ¥0.20.
func orderWanImageAccounts(ctx context.Context, provider BatchImageProvider, accounts []Account, model string, hasReferences bool) []Account {
	if len(accounts) == 0 {
		return accounts
	}
	if model == KieWan27ImageProModel {
		var kie []Account
		var other []Account
		for _, account := range accounts {
			if isKieImageAccount(&account, model) {
				kie = append(kie, account)
			} else {
				other = append(other, account)
			}
		}
		return append(kie, other...)
	}
	if model != GoodPutWanImageModel {
		return accounts
	}
	var goodPut []Account
	var kie []Account
	var other []Account
	for _, account := range accounts {
		switch {
		case isGoodPutWanImageAccount(&account, model):
			goodPut = append(goodPut, account)
		case isKieImageAccount(&account, model):
			kie = append(kie, account)
		default:
			other = append(other, account)
		}
	}
	nonGoodPut := append(kie, other...)
	if len(goodPut) == 0 {
		return nonGoodPut
	}
	if hasReferences {
		return nonGoodPut
	}
	p, ok := provider.(*OpenAIImagesBatchProvider)
	if !ok {
		return nonGoodPut
	}
	exec, ok := p.executor.(*bridgeImageExecutor)
	if !ok || !exec.goodPutWanImageAvailable() {
		return nonGoodPut
	}
	rat, verified := exec.resolveGoodPutWanImagePrice(ctx, &goodPut[0])
	if !verified || rat.Cmp(big.NewRat(goodPutWanImageHardCeilingCents, 100)) > 0 {
		if verified && exec.gateway != nil {
			notifyGoodPutCeilingBlocked(exec.gateway.cfg, GoodPutWanImageModel, fmt.Sprintf("GoodPut 生图单价 ¥%s/张 超过安全天花板 ¥0.20/张（已自动切换至备用渠道）", rat.FloatString(2)))
		}
		return nonGoodPut
	}
	if rat.Cmp(big.NewRat(goodPutWanImagePreferCents, 100)) <= 0 {
		return append(goodPut, nonGoodPut...)
	}
	return append(nonGoodPut, goodPut...)
}

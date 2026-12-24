package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	goodPutVideoTaskPrefix = "gpv_"
	videoDownloadMaxBytes  = 100_000_000
)

var (
	errGoodPutVideoNotDispatched = errors.New("GoodPut video request was not dispatched")
	goodPutNativeVideoID         = regexp.MustCompile(`^video_[A-Za-z0-9_.~=-]{1,768}$`)
	goodPutPublicVideoID         = regexp.MustCompile(`^gpv_[0-9a-f]{32}$`)
)

func IsGoodPutVideoTaskID(id string) bool {
	return goodPutPublicVideoID.MatchString(id)
}

func (s *OpenAIGatewayService) HasGoodPutVideoPrice(ctx context.Context, key *APIKey, model string) bool {
	return s.hasGoodPutVideoPrice(ctx, s.apiKeyWithFreshGroupMediaPricing(ctx, key), model)
}

func (s *OpenAIGatewayService) hasGoodPutVideoPrice(ctx context.Context, key *APIKey, model string) bool {
	if key == nil || (!IsGoodPutVideoGroup(key.Group) && !isVideoStudioModelOnly(key.Group)) || !slices.Contains(key.Group.ModelAllowlist.Models, model) {
		return false
	}
	if spec, ok := goodPutWanSpec(model); ok {
		for _, tier := range spec.tiers {
			if !goodPutWanHasConfiguredPriceForModel(key.Group, model, tier.resolution) {
				return false
			}
		}
		return true
	}
	return s.hasExplicitVideoPrice(ctx, key, model)
}

func (s *OpenAIGatewayService) hasExplicitVideoPrice(ctx context.Context, key *APIKey, model string) bool {
	if resolved := s.resolveOpenAIChannelPricing(ctx, model, key); resolved != nil {
		if resolved.Mode != BillingModeVideo {
			return false
		}
		if resolved.Source == PricingSourceGroup {
			if !slices.Contains(resolved.channelPricing.Models, model) {
				return false
			}
			// A group video card takes precedence over legacy prices at settlement.
			quote, err := s.billingService.CalculateCostUnified(CostInput{
				Ctx: ctx, Model: model, GroupID: key.GroupID, Group: key.Group,
				UsageUnits: 1, SizeTier: VideoBillingResolution720P, RateMultiplier: 1,
				Resolver: s.resolver, Resolved: resolved,
			})
			return err == nil && quote.TotalCost > 0 && !math.IsInf(quote.TotalCost, 0)
		}
	}
	price := key.Group.GetVideoPriceForModel(model, VideoBillingResolution720P)
	if model == KlingVideoModel {
		price = LookupVideoModelPrice(key.Group.VideoModelPrices, model, VideoBillingResolution720P)
	}
	return price != nil && *price > 0 && !math.IsInf(*price, 0)
}

type GoodPutVideoError struct {
	Status             int
	Code               string
	Message            string
	submissionRejected bool
}

func (e *GoodPutVideoError) Error() string { return e.Message }

type GoodPutVideoTask struct {
	failureCode, failureMessage string
	nativeID                    string
	state                       string
	seconds                     int
	resolution                  string
	progress                    int
	created                     int64
}

func (t GoodPutVideoTask) ID() string {
	digest := sha256.Sum256([]byte(t.nativeID))
	return goodPutVideoTaskPrefix + hex.EncodeToString(digest[:16])
}

func (t GoodPutVideoTask) NativeID() string { return t.nativeID }
func (t GoodPutVideoTask) Completed() bool  { return t.state == "completed" }

// BillableSeconds returns zero when the receipt does not substantiate a
// charge within the originally quoted duration for this model.
func (t GoodPutVideoTask) BillableSeconds(model string, quotedSeconds int, quotedResolution string) int {
	if !t.Completed() || t.seconds > quotedSeconds {
		return 0
	}
	if spec, ok := goodPutWanSpec(model); ok {
		if t.seconds >= spec.minSeconds && t.seconds <= spec.maxSeconds &&
			t.resolution != "" && t.resolution == quotedResolution {
			return t.seconds
		}
		return 0
	}
	switch model {
	case GoodPutH3Model:
		if t.seconds >= 4 && t.seconds <= 15 {
			return t.seconds
		}
	case GoodPutH3FastModel:
		if t.seconds >= 5 && t.seconds <= 14 {
			return t.seconds
		}
	}
	return 0
}

func (t GoodPutVideoTask) Public(model string, billedSeconds int) gin.H {
	out := gin.H{"id": t.ID(), "object": "video", "model": model, "status": t.state,
		"progress": min(100, max(0, t.progress)), "created_at": t.created}
	switch t.state {
	case "completed":
		if billedSeconds > 0 {
			out["usage"] = gin.H{"duration_seconds": billedSeconds}
		}
		out["video_url"] = "/v1/videos/" + t.ID() + "/content"
	case "failed":
		out["error"] = gin.H{"code": "generation_failed", "message": VideoFailedMessage}
	}
	return out
}

func (s *OpenAIGatewayService) GetGoodPutVideoTask(ctx context.Context, account *Account, nativeID string) (GoodPutVideoTask, error) {
	if !goodPutNativeVideoID.MatchString(nativeID) {
		return GoodPutVideoTask{}, &GoodPutVideoError{Status: 404, Code: "not_found_error", Message: "未找到该视频任务"}
	}
	return s.sendGoodPutVideo(ctx, account, http.MethodGet, goodPutVideoOrigin+"/v1/videos/"+nativeID, nativeID, nil)
}

func (s *OpenAIGatewayService) prepareGoodPutVideoSubmission(ctx context.Context, account *Account, create *GoodPutVideoRequest, stage *goodPutInputStage) ([]byte, error) {
	if !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityGoodPutVideo) || account.GetModelMapping()[create.info.Model] != create.info.Model {
		return nil, errors.New("GoodPut video account does not provide this model")
	}
	if err := s.checkGoodPutVideoCatalogPrice(ctx, account, create.info.Model); err != nil {
		return nil, err
	}
	payload := create.payload
	if payload.Model == GoodPutWan27R2VModel {
		payload.Media = slices.Clone(payload.Media)
		for i, m := range payload.Media {
			if m.Type == "reference_video" && strings.HasPrefix(m.URL, "data:") {
				signed, err := stage.upload(ctx, s.ccStore(), s.ccObjectPrefix(), i, m.URL)
				if err != nil {
					return nil, err
				}
				payload.Media[i].URL = signed
			}
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode GoodPut video request: %w", err)
	}
	return body, nil
}

func (s *OpenAIGatewayService) sendGoodPutVideo(ctx context.Context, account *Account, method, target, nativeID string, body []byte) (GoodPutVideoTask, error) {
	resp, err := s.doGoodPutVideoRequest(ctx, account, method, target, body)
	if err != nil {
		return GoodPutVideoTask{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	return decodeGoodPutVideoTask(resp.Body, nativeID)
}

func decodeGoodPutVideoTask(reader io.Reader, expectedNativeID string) (GoodPutVideoTask, error) {
	var receipt struct {
		ID                             string          `json:"id"`
		Status                         string          `json:"status"`
		Progress                       int             `json:"progress"`
		CreatedAt                      int64           `json:"created_at"`
		Usage                          json.RawMessage `json:"usage"`
		Error, Message, Detail, Reason json.RawMessage
	}
	if err := json.NewDecoder(io.LimitReader(reader, 256<<10)).Decode(&receipt); err != nil ||
		!goodPutNativeVideoID.MatchString(receipt.ID) || (expectedNativeID != "" && receipt.ID != expectedNativeID) {
		return GoodPutVideoTask{}, errors.New("invalid GoodPut video receipt")
	}
	switch receipt.Status {
	case "failed":
		task := GoodPutVideoTask{nativeID: receipt.ID, state: receipt.Status, progress: receipt.Progress, created: receipt.CreatedAt}
		var failure struct{ Code, Message json.RawMessage }
		_ = json.Unmarshal(receipt.Error, &failure)
		if code := goodPutDiagnostic(failure.Code); goodPutFailureCode.MatchString(code) {
			task.failureCode = code[:min(len(code), 64)]
		}
		task.failureMessage = goodPutDiagnostic(failure.Message, receipt.Error, receipt.Message, receipt.Detail, receipt.Reason)
		return task, nil
	case "queued", "in_progress":
		return GoodPutVideoTask{nativeID: receipt.ID, state: receipt.Status, progress: receipt.Progress, created: receipt.CreatedAt}, nil
	case "completed":
		task := GoodPutVideoTask{nativeID: receipt.ID, state: receipt.Status, progress: 100, created: receipt.CreatedAt}
		var usage struct {
			Seconds int             `json:"duration_seconds"`
			SR      json.RawMessage `json:"SR"`
			Count   json.RawMessage `json:"video_count"`
		}
		if json.Unmarshal(receipt.Usage, &usage) == nil {
			task.seconds = usage.Seconds
			var sr string
			if err := json.Unmarshal(usage.SR, &sr); err != nil {
				sr = string(usage.SR) // GoodPut documents numeric SR; accept its tier label as well.
			}
			if len(usage.Count) == 0 || string(usage.Count) == "1" {
				task.resolution, _ = LookupVideoBillingResolution(sr)
			}
		}
		return task, nil
	}
	return GoodPutVideoTask{}, errors.New("invalid GoodPut video status")
}

// WriteGoodPutVideoContent is called only after the bound task reports completion.
// It does not follow result links or forward the GoodPut Key to a storage origin.
func (s *OpenAIGatewayService) WriteGoodPutVideoContent(ctx context.Context, c *gin.Context, account *Account, task GoodPutVideoTask) error {
	if !task.Completed() || !goodPutNativeVideoID.MatchString(task.nativeID) {
		return errors.New("cannot download an incomplete GoodPut video task")
	}
	resp, err := s.doGoodPutVideoRequest(ctx, account, http.MethodGet, goodPutVideoOrigin+"/v1/videos/"+task.nativeID+"/content", nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return writeBoundVideoMP4(c, resp)
}

func writeBoundVideoMP4(c *gin.Context, resp *http.Response) error {
	contentType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || resp.ContentLength > videoDownloadMaxBytes ||
		(contentType != "video/mp4" && contentType != "application/octet-stream") {
		return errors.New("video content is unavailable or exceeds the download limit")
	}
	reader := bufio.NewReader(resp.Body)
	if prefix, err := reader.Peek(12); err != nil || string(prefix[4:8]) != "ftyp" {
		return errors.New("upstream did not return a valid MP4 download")
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Type", "video/mp4")
	c.Header("X-Content-Type-Options", "nosniff")
	if resp.ContentLength >= 0 {
		c.Header("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	c.Status(http.StatusOK)
	MarkResponseCommitted(c)
	written, err := io.Copy(c.Writer, io.LimitReader(reader, videoDownloadMaxBytes))
	if err != nil {
		return fmt.Errorf("copy video content: %w", err)
	}
	if resp.ContentLength >= 0 && written != resp.ContentLength {
		return errors.New("incomplete video download")
	}
	if resp.ContentLength < 0 && written == videoDownloadMaxBytes {
		if _, err := reader.Peek(1); !errors.Is(err, io.EOF) {
			return errors.New("video download exceeded its limit or did not terminate cleanly")
		}
	}
	return nil
}

func (s *OpenAIGatewayService) doGoodPutVideoRequest(ctx context.Context, account *Account, method, target string, body []byte) (*http.Response, error) {
	if !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityGoodPutVideo) {
		return nil, fmt.Errorf("invalid GoodPut video account: %w", errGoodPutVideoNotDispatched)
	}
	if _, err := s.validateUpstreamBaseURL(goodPutVideoOrigin); err != nil {
		return nil, fmt.Errorf("GoodPut video origin is unavailable under the outbound URL policy: %w", errGoodPutVideoNotDispatched)
	}
	proxy, err := ResolveAccountProxyURL(account)
	if err != nil {
		return nil, fmt.Errorf("GoodPut video account proxy is unavailable: %w", errGoodPutVideoNotDispatched)
	}
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil || token == "" {
		return nil, fmt.Errorf("GoodPut video account credential is unavailable: %w", errGoodPutVideoNotDispatched)
	}
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(ctx))
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("cannot construct GoodPut video request: %w", errGoodPutVideoNotDispatched)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.GetBody = nil
	}
	resp, err := s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	if err != nil {
		return nil, errors.New("connection to GoodPut video failed; do not replay an uncertain submission automatically")
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	return nil, classifyGoodPutVideoError(resp)
}

func classifyGoodPutVideoError(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return &GoodPutVideoError{Status: resp.StatusCode, Code: "invalid_request_error", Message: "视频参数或素材不符合要求，请检查格式、大小和时长", submissionRejected: true}
	case http.StatusUnauthorized, http.StatusForbidden:
		return &GoodPutVideoError{Status: 502, Code: "upstream_error", Message: "视频通道暂不可用，请稍后重试", submissionRejected: true}
	case http.StatusRequestEntityTooLarge:
		return &GoodPutVideoError{Status: 413, Code: "invalid_request_error", Message: "视频请求过大，请压缩素材后重试", submissionRejected: true}
	case http.StatusNotFound:
		return &GoodPutVideoError{Status: 404, Code: "not_found_error", Message: "视频任务或模型不可用，请核对后再查询", submissionRejected: true}
	case http.StatusTooManyRequests:
		var payload struct {
			Error struct{ Code string } `json:"error"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&payload); err == nil && payload.Error.Code == "credit_balance_exhausted" {
			return &GoodPutVideoError{Status: 429, Code: "credit_balance_exhausted", Message: "视频通道暂不可用，请稍后重试", submissionRejected: true}
		}
		return &GoodPutVideoError{Status: 429, Code: "rate_limit_error", Message: "上游通道繁忙，请稍后重试", submissionRejected: true}
	default:
		return errors.New("GoodPut video upstream did not accept the request")
	}
}

var goodPutFailureCode = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
var goodPutDiagnosticHost = regexp.MustCompile(`(?i)\b(?:[a-z0-9-]+\.)+[a-z]{2,}\b|\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`)

func goodPutDiagnostic(fields ...json.RawMessage) string {
	for _, raw := range fields {
		var text string
		if json.Unmarshal(raw, &text) == nil && strings.TrimSpace(text) != "" {
			return sanitizeCCDiagnostic(goodPutDiagnosticHost.ReplaceAllString(sanitizeCCDiagnostic(text), "[host]"))
		}
	}
	return ""
}
func (t GoodPutVideoTask) FailureCode() string    { return t.failureCode }
func (t GoodPutVideoTask) FailureMessage() string { return t.failureMessage }
func (t GoodPutVideoTask) FailureDetail() string {
	return sanitizeCCDiagnostic(strings.Trim(strings.Join([]string{t.failureCode, t.failureMessage}, ": "), ": "))
}
func (t GoodPutVideoTask) LogFailure(model string, accountID int64) bool {
	if t.state != "failed" {
		return false
	}
	slog.Warn("goodput_video.task_failed", "task_id", t.ID(), "model", model, "account_id", accountID, "failure_code", t.FailureCode(), "failure_message", t.FailureMessage())
	return true
}

type goodPutInputStage struct {
	store ccInputStore
	id    string
	keys  []string
}

func (st *goodPutInputStage) upload(ctx context.Context, store ccInputStore, prefix string, i int, value string) (string, error) {
	if store == nil {
		return "", &GoodPutVideoError{Status: http.StatusUnprocessableEntity, Code: "video_input_unavailable", Message: ErrCCInputUnavailable.Error(), submissionRejected: true}
	}
	head, raw, _ := strings.Cut(value, ",")
	typ := strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64")
	invalid := &GoodPutVideoError{Status: 400, Code: "invalid_request_error", Message: "参考视频格式不受支持、内容不符或超过 8 MiB", submissionRejected: true}
	if head != "data:"+typ+";base64" || !slices.Contains([]string{"video/mp4", "video/webm", "video/quicktime"}, typ) || len(raw) > base64.StdEncoding.EncodedLen(8<<20) {
		return "", invalid
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(data) == 0 || len(data) > 8<<20 || !MatchesVideoStudioMediaType(data, typ) {
		return "", invalid
	}
	if st.id == "" {
		st.id = uuid.NewString()
		st.store = store
	}
	key := path.Join(prefix, "goodput-inputs", st.id, strconv.Itoa(i))
	st.keys = append(st.keys, key)
	upload, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	op := "put"
	err = store.Put(upload, key, typ, bytes.NewReader(data), int64(len(data)))
	if err == nil {
		op = "presign"
		var signed string
		signed, err = store.PresignGet(upload, key, "", time.Hour)
		if err == nil && strings.HasPrefix(signed, "https://") && goodPutVideoMediaURL(signed, "video") {
			return signed, nil
		}
	}
	slog.Warn("goodput_video.input_stage_failed", "operation", op, "index", i, "staging_id", st.id)
	return "", &GoodPutVideoError{Status: http.StatusServiceUnavailable, Code: "video_input_upload_failed", Message: ErrCCInputUpload.Error(), submissionRejected: true}
}
func (st *goodPutInputStage) cleanup(ctx context.Context) {
	if len(st.keys) == 0 {
		return
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if st.store.Delete(bounded, st.keys) != nil {
		slog.Warn("goodput_video.input_cleanup_failed", "staging_id", st.id)
	}
}

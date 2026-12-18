package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	MuseVideoModel                                             = "muse-video"
	MuseVideoCreate                   GrokMediaEndpoint        = "muse_video_create"
	MuseVideoStatus                   GrokMediaEndpoint        = "muse_video_status"
	MuseVideoContent                  GrokMediaEndpoint        = "muse_video_content"
	OpenAIEndpointCapabilityMuseVideo OpenAIEndpointCapability = "muse_video"
	MuseVideoBillingPerSecond                                  = "per_second"
	MuseVideoBillingPerRequest                                 = "per_request"
	museVideoMaxBytes                                          = 100_000_000
)

var (
	museNativeTaskID  = regexp.MustCompile(`^task_[0-9a-f]{20}$`)
	museVideoFilename = regexp.MustCompile(`^[0-9a-f]{32}\.(mp4|webm|mov)$`)
	ErrMuseMediaModel = errors.New("requested Muse media model is not available on this endpoint")
)

func (e GrokMediaEndpoint) IsMuseVideo() bool {
	return e == MuseVideoCreate || e == MuseVideoStatus || e == MuseVideoContent
}

func IsMuseVideoTaskID(id string) bool {
	return strings.HasPrefix(id, "muse_") && museNativeTaskID.MatchString(strings.TrimPrefix(id, "muse_"))
}

func museGroupCardPrice(card *ChannelModelPricing, resolution string) (float64, bool) {
	if card == nil {
		return 0, false
	}
	for _, interval := range card.Intervals {
		if strings.EqualFold(strings.TrimSpace(interval.TierLabel), resolution) &&
			interval.PerRequestPrice != nil && finitePositiveVideoCost(*interval.PerRequestPrice) {
			return *interval.PerRequestPrice, true
		}
	}
	if card.PerRequestPrice != nil && finitePositiveVideoCost(*card.PerRequestPrice) {
		return *card.PerRequestPrice, true
	}
	if card.BillingMode == BillingModePerRequest {
		for _, interval := range card.Intervals {
			label := strings.TrimSpace(interval.TierLabel)
			if (label == "" || strings.EqualFold(label, "default")) &&
				interval.PerRequestPrice != nil && finitePositiveVideoCost(*interval.PerRequestPrice) {
				return *interval.PerRequestPrice, true
			}
		}
	}
	return 0, false
}

// museVideoGroupPricing resolves Muse's effective billing strategy ("per_request"
// or "per_second") from explicit group pricing. A token override is rejected so
// video requests cannot settle as free token calls.
func museVideoGroupPricing(g *Group) (strategy string, card *ChannelModelPricing, unitPrice float64, ok bool) {
	if g == nil {
		return "", nil, 0, false
	}
	card = matchGroupModelPricing(g, MuseVideoModel)
	if card != nil {
		switch card.BillingMode {
		case BillingModeToken:
			return "", card, 0, false
		case BillingModePerRequest:
			if price, valid := museGroupCardPrice(card, VideoBillingResolution720P); valid {
				return MuseVideoBillingPerRequest, card, price, true
			}
			return "", card, 0, false
		case BillingModeVideo:
			if price, valid := museGroupCardPrice(card, VideoBillingResolution720P); valid {
				return MuseVideoBillingPerSecond, card, price, true
			}
		}
	}
	price := g.GetVideoPriceForModel(MuseVideoModel, VideoBillingResolution720P)
	if price != nil && !math.IsNaN(*price) && !math.IsInf(*price, 0) && *price > 0 {
		return MuseVideoBillingPerSecond, card, *price, true
	}
	return "", card, 0, false
}

func (s *OpenAIGatewayService) HasMuseVideoPrice(ctx context.Context, key *APIKey) bool {
	if key == nil || key.Group == nil {
		return false
	}
	key = s.apiKeyWithFreshGroupMediaPricing(ctx, key)
	_, _, _, ok := museVideoGroupPricing(key.Group)
	return ok
}

type museNativeVideoTask struct {
	ID       string          `json:"id"`
	Status   string          `json:"status"`
	Progress int             `json:"progress"`
	Kind     string          `json:"kind"`
	Created  int64           `json:"created_at"`
	Elapsed  *float64        `json:"elapsed"`
	Error    json.RawMessage `json:"error"`
	Result   struct {
		Filename string `json:"filename"`
		Bytes    int64  `json:"bytes"`
	} `json:"result"`
}

const museOutputTimeoutReason = "output_timeout"

func (t museNativeVideoTask) public(id string) gin.H {
	out := gin.H{"id": id, "task_id": id, "object": "video.task", "model": MuseVideoModel,
		"status": t.Status, "progress": min(100, max(0, t.Progress)), "created_at": t.Created}
	if t.Elapsed != nil {
		out["elapsed"] = *t.Elapsed
	}
	if t.Status == "failed" {
		failure := gin.H{"code": "generation_failed", "message": VideoFailedMessage}
		var cause string
		// Unknown native errors can contain prompts, account details or media URLs.
		if json.Unmarshal(t.Error, &cause) == nil && cause == "等待生成超时，未出现新的生成结果" {
			failure["reason"] = museOutputTimeoutReason
			failure["message"] = "生成超时，未能取得可播放的视频，请先查询原任务"
		}
		out["error"] = failure
	}
	return out
}

// ForwardMuseVideo calls the configured account only. A create error never
// triggers failover: the native service may already have accepted the task.
func (s *OpenAIGatewayService) ForwardMuseVideo(ctx context.Context, c *gin.Context, account *Account, endpoint GrokMediaEndpoint, id string, body []byte) (*OpenAIForwardResult, gin.H, error) {
	route, err := s.museVideoRoute(ctx, account, endpoint)
	if err != nil {
		return nil, nil, err
	}
	return s.forwardMuseVideo(ctx, c, account, endpoint, id, body, route)
}

type museVideoOrigin struct{ base, proxy, token string }

func (s *OpenAIGatewayService) museVideoRoute(ctx context.Context, account *Account, endpoint GrokMediaEndpoint) (museVideoOrigin, error) {
	if account == nil || !endpoint.IsMuseVideo() || !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityMuseVideo) {
		return museVideoOrigin{}, errors.New("the Muse video account is not configured")
	}
	base, proxy, token, err := s.museUpstream(ctx, account)
	return museVideoOrigin{base, proxy, token}, err
}
func (s *OpenAIGatewayService) forwardMuseVideo(ctx context.Context, c *gin.Context, account *Account, endpoint GrokMediaEndpoint, id string, body []byte, route museVideoOrigin) (*OpenAIForwardResult, gin.H, error) {
	base, proxy, token := route.base, route.proxy, route.token
	ctx, cancel := context.WithTimeout(WithHTTPUpstreamRedirectsDisabled(ctx), 120*time.Second)
	defer cancel()
	started := time.Now()
	target := base + "/videos"
	if endpoint.IsVideoLookupRequest() {
		if !IsMuseVideoTaskID(id) {
			return nil, nil, errors.New("invalid Muse video task ID")
		}
		target += "/" + strings.TrimPrefix(id, "muse_")
	}
	resp, err := s.doMuseRequest(ctx, account, endpoint.httpMethod(), target, proxy, token, "", body)
	SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(started).Milliseconds())
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if endpoint == MuseVideoCreate && resp.StatusCode == http.StatusConflict {
			if q, ok := ctx.Value(videoStudioQuoteKey{}).(videoStudioQuote); ok && q.requestID != "" {
				return nil, nil, errors.New("muse submission receipt is uncertain")
			}
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			if endpoint.IsVideoLookupRequest() {
				writeMuseVideoPollError(c, resp.StatusCode, "rate_limit_error")
				return nil, nil, errors.New("video lookup rate limited")
			}
			if c != nil && c.Writer != nil && !c.Writer.Written() {
				c.JSON(resp.StatusCode, gin.H{"error": gin.H{"type": "rate_limit_error", "message": VideoBusyMessage}, "charged": false, "retry_policy": "retry_after_delay"})
			}
			return nil, nil, &museRejected{resp.StatusCode}
		}
		return nil, nil, museUpstreamError(c, resp.StatusCode, endpoint.IsVideoLookupRequest())
	}
	raw, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		return nil, nil, fmt.Errorf("read Muse video task: %w", err)
	}
	var task museNativeVideoTask
	if err := json.Unmarshal(raw, &task); err != nil || !museNativeTaskID.MatchString(task.ID) ||
		(task.Kind != "" && task.Kind != "video") || !validMuseTaskStatus(task.Status) {
		return nil, nil, errors.New("invalid Muse video task response")
	}
	publicID := "muse_" + task.ID
	result := &OpenAIForwardResult{
		ResponseID: publicID, Model: MuseVideoModel, BillingModel: MuseVideoModel,
		UpstreamModel: MuseVideoModel, Duration: time.Since(started),
	}
	if endpoint == MuseVideoCreate {
		return result, task.public(publicID), nil
	}
	if publicID != id {
		return nil, nil, errors.New("the Muse video task ID did not match")
	}
	completed := task.Status == "completed"
	if completed && !museVideoFilename.MatchString(task.Result.Filename) {
		return nil, nil, errors.New("invalid Muse video output filename")
	}
	c.Header("Cache-Control", "private, no-store")
	if endpoint == MuseVideoContent {
		if !completed {
			writeMuseVideoPollError(c, http.StatusConflict, "invalid_request_error")
			return nil, nil, errors.New("video output from Muse is not ready")
		}
		if err := s.writeMuseVideoContent(ctx, c, account, base, proxy, task.Result.Filename); err != nil {
			return nil, nil, err
		}
	} else {
		out := task.public(id)
		if completed {
			s.bindMuseStudioPoster(ctx, id, account, base, proxy, task.Result.Filename)
			content := grokMediaContentProxyURL(c, id)
			out["url"] = content
			out["video"] = gin.H{"url": content}
			out["result"] = gin.H{"url": content, "kind": "video", "bytes": task.Result.Bytes}
		}
		c.JSON(http.StatusOK, out)
	}
	if completed {
		result.VideoCount = 1
	}
	return result, task.public(id), nil
}

func (s *OpenAIGatewayService) museUpstream(ctx context.Context, account *Account) (base, proxy, token string, err error) {
	base, err = s.validateUpstreamBaseURL(account.GetCredential("base_url"))
	if err != nil {
		return "", "", "", errors.New("invalid Muse account base URL")
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", "", "", errors.New("invalid Muse account base URL")
	}
	base = strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1") + "/v1"
	proxy, err = ResolveAccountProxyURL(account)
	if err != nil {
		return "", "", "", errors.New("the Muse account proxy is unavailable")
	}
	token, _, err = s.GetAccessToken(ctx, account)
	if err != nil {
		return "", "", "", errors.New("the Muse account credential is unavailable")
	}
	return base, proxy, token, nil
}

func (s *OpenAIGatewayService) doMuseRequest(ctx context.Context, account *Account, method, target, proxy, token, idempotencyKey string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("cannot construct Muse media request")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	if method == http.MethodPost {
		// net/http can replay a request with an Idempotency-Key on a stale
		// connection when GetBody is set. Leave ambiguous attempts to callers.
		req.GetBody = nil
	}
	resp, err := s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	if err != nil {
		return nil, errors.New("connection to Muse media upstream failed")
	}
	return resp, nil
}

func validMuseTaskStatus(status string) bool {
	return status == "queued" || status == "processing" || status == "failed" || status == "completed"
}

func writeMuseVideoPollError(c *gin.Context, status int, code string) {
	if c != nil && c.Writer != nil && !c.Writer.Written() {
		c.JSON(status, gin.H{"error": gin.H{"type": code, "message": VideoPollMessage}, "retry_policy": "poll_only", "resubmit_allowed": false})
	}
}

func museUpstreamError(c *gin.Context, status int, lookup bool) error {
	switch {
	case status == http.StatusNotFound && lookup:
		writeGrokMediaErrorResponse(c, status, "not_found_error", "未找到该任务", "")
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		writeGrokMediaErrorResponse(c, status, "invalid_request_error", "参数或素材不符合要求，请检查格式、大小和时长", "")
	case status == http.StatusConflict:
		writeGrokMediaErrorResponse(c, status, "invalid_request_error", "该提交标识已用于其他请求，请先核对原任务", "")
	case status == http.StatusTooManyRequests:
		writeGrokMediaErrorResponse(c, status, "rate_limit_error", "上游通道繁忙，请稍后重试", "")
	}
	if !lookup && (status == http.StatusBadRequest || status == http.StatusUnprocessableEntity || status == http.StatusTooManyRequests) {
		return &museRejected{status}
	}
	return fmt.Errorf("upstream Muse returned HTTP %d", status)
}

func (s *OpenAIGatewayService) writeMuseVideoContent(ctx context.Context, c *gin.Context, account *Account, base, proxy, filename string) error {
	// Ignore provider URLs. Build the native path at the validated account origin.
	resp, err := s.doMuseRequest(ctx, account, http.MethodGet, base+"/media/"+filename, proxy, "", "", nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || resp.ContentLength < 12 || resp.ContentLength > museVideoMaxBytes {
		return errors.New("video output from Muse is unavailable or exceeds the size limit")
	}
	reader := bufio.NewReader(resp.Body)
	header, err := reader.Peek(12)
	mediaType := museReferenceTypes[filename[strings.LastIndexByte(filename, '.'):]]
	detected := sniffMuseMedia(header)
	quicktimeMP4 := mediaType == "video/quicktime" && detected == "video/mp4"
	if err != nil || (detected != mediaType && !quicktimeMP4) {
		return errors.New("output from Muse does not match its video format")
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Type", mediaType)
	c.Header("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	c.Status(http.StatusOK)
	MarkResponseCommitted(c)
	if _, err := io.CopyN(c.Writer, reader, resp.ContentLength); err != nil {
		return fmt.Errorf("copy Muse video content: %w", err)
	}
	return nil
}

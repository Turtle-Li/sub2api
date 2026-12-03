package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
)

const workBuddyVideoTaskPath = "/v1/videos/"

var (
	workBuddyNativeVideoID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,199}$`)
	workBuddyPublicVideoID = regexp.MustCompile(`^vjob_[0-9a-f]{32}$`)
	// Only local preflight or a pinned relay rejection *before* picking an
	// upstream account may return this sentinel. No generic HTTP status can.
	ErrWorkBuddyVideoNotAccepted = errors.New("preferred video route did not accept the task")
)

func IsWorkBuddyVideoTaskID(id string) bool { return workBuddyPublicVideoID.MatchString(id) }

func (s *OpenAIGatewayService) workBuddyVideoOrigin() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	return config.WorkBuddyVideoOrigin(s.cfg.Gateway.WorkBuddyVideoBaseURL)
}

func (s *OpenAIGatewayService) WorkBuddyVideoAccountMatches(account *Account, model string) bool {
	return s.workBuddyVideoAccountMatches(account, model, account != nil && strings.TrimSpace(account.GetCredential("api_key")) != "")
}

func (s *OpenAIGatewayService) workBuddyVideoAccountMatches(account *Account, model string, hasKey bool) bool {
	origin := s.workBuddyVideoOrigin()
	return origin != "" && account.supportsWorkBuddyVideoWithKey(hasKey) &&
		config.WorkBuddyVideoOrigin(account.GetCredential("base_url")) == origin &&
		workBuddyVideoNativeModel(model) != "" && account.GetModelMapping()[model] == workBuddyVideoNativeModel(model)
}

func (s *OpenAIGatewayService) PreferWorkBuddyVideoH3(group *Group) bool {
	if s.workBuddyVideoOrigin() == "" || !s.cfg.Gateway.WorkBuddyVideoPreferH3 {
		return false
	}
	if isConfiguredUnifiedVideoGroup(s.cfg, group) {
		return group.ModelAllowlist.Allows(GoodPutH3Model)
	}
	return !IsGoodPutWanVideoGroup(group) && s.CanSubmitGoodPutVideo(group)
}

func isConfiguredKlingVideoGroup(cfg *config.Config, group *Group) bool {
	if cfg == nil || group == nil || group.ID <= 0 || group.SubscriptionType != SubscriptionTypeStandard {
		return false
	}
	if isConfiguredUnifiedVideoGroup(cfg, group) {
		return group.ModelAllowlist.Allows(KlingVideoModel)
	}
	return IsKlingVideoGroup(group) && cfg.Gateway.VideoStudioKlingGroupID == group.ID
}

func (s *OpenAIGatewayService) CanSubmitKlingVideo(group *Group) bool {
	return s.workBuddyVideoOrigin() != "" && s.cfg.Gateway.WorkBuddyVideoKlingEnabled && isConfiguredKlingVideoGroup(s.cfg, group)
}

// Only the selected relay is trusted to open its signed result URL. Sub2 never
// follows it, forwards viewer credentials, or redelivers the submission.
func (s *OpenAIGatewayService) newWorkBuddyVideoRequest(ctx context.Context, account *Account, job *DurableVideoJob, method, suffix string, body []byte) (*http.Request, string, error) {
	if !s.WorkBuddyVideoAccountMatches(account, job.Model) || job.AccountID != account.ID || job.RelayOrigin != s.workBuddyVideoOrigin() {
		return nil, "", ErrWorkBuddyVideoNotAccepted
	}
	if _, err := s.validateUpstreamBaseURL(job.RelayOrigin); err != nil {
		return nil, "", ErrWorkBuddyVideoNotAccepted
	}
	proxy, err := ResolveAccountProxyURL(account)
	if err != nil {
		return nil, "", ErrWorkBuddyVideoNotAccepted
	}
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(ctx), method, job.RelayOrigin+workBuddyVideoTaskPath+suffix, bytes.NewReader(body))
	if err != nil {
		return nil, "", ErrWorkBuddyVideoNotAccepted
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(account.GetCredential("api_key")))
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.GetBody = nil
	}
	return req, proxy, nil
}

type workBuddyVideoReceipt struct {
	ID, Model, Status string
	TaskID            string                 `json:"task_id"`
	Data              []struct{ URL string } `json:"data"`
	Usage             struct {
		Duration int     `json:"output_video_duration"`
		Credit   float64 `json:"credit"`
	}
	Error struct{ Code, Type string }
}

func (s *OpenAIGatewayService) requestWorkBuddyVideoReceipt(req *http.Request, proxy string, account *Account, job *DurableVideoJob) (workBuddyVideoReceipt, error) {
	var out workBuddyVideoReceipt
	resp, err := s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	if err != nil {
		return out, errors.New("video relay acknowledgement unavailable")
	}
	defer func() { _ = resp.Body.Close() }()
	const maxReceipt = 128 << 10
	buf, err := io.ReadAll(io.LimitReader(resp.Body, maxReceipt+1))
	if err != nil || len(buf) > maxReceipt || json.Unmarshal(buf, &out) != nil {
		return out, errors.New("invalid video relay receipt")
	}
	if req.Method == http.MethodPost && out.ID == "" && out.TaskID == "" && out.Status == "" && len(out.Data) == 0 && out.Error.Type == "api_error" &&
		((resp.StatusCode == http.StatusServiceUnavailable && out.Error.Code == "no_account") ||
			(resp.StatusCode == http.StatusBadRequest && out.Error.Code == "model_unavailable")) {
		// Pinned relay videos.go emits these two exact codes only before its
		// first native submission. Read errors, other 4xx/5xx or an ID never qualify.
		return out, ErrWorkBuddyVideoNotAccepted
	}
	if (resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted) ||
		!workBuddyNativeVideoID.MatchString(out.ID) || (out.TaskID != "" && out.TaskID != out.ID) || (job.NativeID != "" && job.NativeID != out.ID) ||
		(out.Model != "" && out.Model != workBuddyVideoNativeModel(job.Model)) {
		return out, errors.New("video relay returned an unverified receipt")
	}
	return out, nil
}

func WorkBuddyVideoPublic(job *DurableVideoJob) gin.H {
	status := job.State
	if status == "pending" || status == "submitting" {
		status = "in_progress"
	}
	if job.ReviewReason == GoodPutReviewUsageUnverified {
		status = "completed"
	}
	progress := 0
	if status == "completed" {
		progress = 100
	}
	out := gin.H{"id": job.PublicID, "object": "video", "model": job.Model, "status": status, "progress": progress,
		"created_at": job.CreatedAt.Unix(), "seconds": job.Seconds, "resolution": job.Resolution}
	switch status {
	case "completed":
		out["video_url"] = workBuddyVideoTaskPath + job.PublicID + "/content"
		if job.BilledSeconds > 0 {
			out["usage"] = gin.H{"duration_seconds": job.BilledSeconds}
		}
	case "failed":
		out["error"] = gin.H{"code": "video_failed", "message": "Video generation failed"}
	case "review":
		out["error"] = gin.H{"code": "outcome_unconfirmed", "message": "Video outcome is being reviewed; do not resubmit"}
	}
	return out
}

func (s *OpenAIGatewayService) openWorkBuddyVideoContent(ctx context.Context, account *Account, job *DurableVideoJob) (*http.Response, error) {
	if !workBuddyNativeVideoID.MatchString(job.NativeID) || (job.State != "completed" && job.ReviewReason != GoodPutReviewUsageUnverified) {
		return nil, errors.New("video is not available for download")
	}
	req, proxy, err := s.newWorkBuddyVideoRequest(ctx, account, job, http.MethodGet, job.NativeID+"/content", nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	if err != nil {
		return nil, errors.New("video relay download is unavailable")
	}
	return resp, nil
}

func (s *OpenAIGatewayService) WriteWorkBuddyVideoContent(ctx context.Context, c *gin.Context, account *Account, job *DurableVideoJob) error {
	resp, err := s.openWorkBuddyVideoContent(ctx, account, job)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	return writeBoundVideoMP4(c, resp)
}

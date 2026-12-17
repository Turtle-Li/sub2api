package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
)

const workBuddyVideoReceiptWindow = 12 * time.Hour

type WorkBuddyVideoJobRepository interface {
	DurableVideoJobRepository
	ReleaseWorkBuddyVideoForFallback(context.Context, string) (bool, error)
	CompleteWorkBuddyVideoJob(context.Context, string, int) (bool, error)
	ReviewWorkBuddyVideoJob(context.Context, string, string) (bool, error)
	ResolveWorkBuddyVideoReview(context.Context, WorkBuddyVideoReviewCommand) (*DurableVideoJob, bool, error)
}

type workBuddyVideoLedgerProvider interface {
	WorkBuddyVideoJobs() WorkBuddyVideoJobRepository
}

func (s *OpenAIGatewayService) workBuddyVideoJobs() WorkBuddyVideoJobRepository {
	repo := s.usageBillingRepo
	if lanes, ok := repo.(*UsageBillingLaneCombiner); ok && lanes != nil {
		repo = lanes.repo
	}
	if provider, ok := repo.(workBuddyVideoLedgerProvider); ok {
		return provider.WorkBuddyVideoJobs()
	}
	return nil
}

func belongsToWorkBuddyVideoGroup(group *Group, model string) bool {
	if isVideoStudioModelOnly(group) && group.ModelAllowlist.Allows(model) {
		return model == GoodPutH3Model || model == KlingVideoModel
	}
	return (model == GoodPutH3Model && IsGoodPutVideoGroup(group) && group.ModelAllowlist.Allows(model)) ||
		(model == KlingVideoModel && IsKlingVideoGroup(group))
}

func (s *OpenAIGatewayService) FindWorkBuddyVideoJob(ctx context.Context, key *APIKey, id string) (*DurableVideoJob, error) {
	repo := s.workBuddyVideoJobs()
	if repo == nil || key == nil || key.GroupID == nil || !IsWorkBuddyVideoTaskID(id) {
		return nil, nil
	}
	job, err := repo.FindVideoJob(ctx, id, key.UserID, key.ID, *key.GroupID)
	if err != nil || job == nil {
		return job, err
	}
	if !belongsToWorkBuddyVideoGroup(key.Group, job.Model) || time.Since(job.CreatedAt) >= workBuddyVideoReceiptWindow {
		return nil, nil
	}
	return job, nil
}

// Require the separate Kling price: neither an unrelated flat group price nor
// a channel/default fallback enables its catalogue or paid submission.
func (s *OpenAIGatewayService) hasKlingVideoPrice(ctx context.Context, key *APIKey) bool {
	if key == nil || (!IsKlingVideoGroup(key.Group) && (!isVideoStudioModelOnly(key.Group) || !key.Group.ModelAllowlist.Allows(KlingVideoModel))) {
		return false
	}
	return s.hasExplicitVideoPrice(ctx, key, KlingVideoModel)
}

func (s *OpenAIGatewayService) HasKlingVideoPrice(ctx context.Context, key *APIKey) bool {
	return s.hasKlingVideoPrice(ctx, s.apiKeyWithFreshGroupMediaPricing(ctx, key))
}

func (s *OpenAIGatewayService) SubmitWorkBuddyVideoJob(ctx context.Context, key *APIKey, account *Account, info GrokMediaRequestInfo, body []byte) (*DurableVideoJob, error) {
	repo := s.workBuddyVideoJobs()
	if repo == nil || key == nil || key.GroupID == nil || !runtimegate.SharedWorkAllowed() {
		return nil, &GoodPutVideoError{Status: 503, Code: "video_unavailable", Message: "Video billing is unavailable"}
	}
	key = s.apiKeyWithFreshGroupMediaPricing(ctx, key)
	h3 := info.Model == GoodPutH3Model
	if (h3 && !s.PreferWorkBuddyVideoH3(key.Group)) || (!h3 && !s.CanSubmitKlingVideo(key.Group)) || !belongsToWorkBuddyVideoGroup(key.Group, info.Model) {
		return nil, &GoodPutVideoError{Status: 403, Code: "video_group_not_enabled", Message: "This video model is not enabled for this group"}
	}
	if (h3 && !s.hasGoodPutVideoPrice(ctx, key, info.Model)) || (!h3 && !s.hasKlingVideoPrice(ctx, key)) {
		return nil, &GoodPutVideoError{Status: 503, Code: "video_price_unavailable", Message: "Video pricing is not configured for this model"}
	}
	job, err := s.quoteDurableVideoJob(ctx, key, account, info)
	if err != nil {
		return nil, &GoodPutVideoError{Status: 503, Code: "video_price_unavailable", Message: "Video generation requires a positive wallet quote"}
	}
	if !acceptsStudioQuote(ctx, job.HoldAmount, job.Currency) {
		return nil, &GoodPutVideoError{Status: 409, Code: "studio_quote_changed", Message: "Video studio quote changed; confirm the new price"}
	}
	job.RelayOrigin = s.workBuddyVideoOrigin()
	if !s.WorkBuddyVideoAccountMatches(account, info.Model) {
		return nil, ErrWorkBuddyVideoNotAccepted
	}
	publicEnabled := (h3 && s.goodPutPublicGroup(key.Group)) || (info.Model == KlingVideoModel && isConfiguredKlingVideoGroup(s.cfg, key.Group))
	if err := repo.ReserveVideoJob(ctx, job, publicEnabled); err != nil {
		switch {
		case errors.Is(err, ErrGoodPutVideoFunds), errors.Is(err, ErrGoodPutVideoLimit):
			return nil, &GoodPutVideoError{Status: 429, Code: "video_limit", Message: err.Error()}
		case errors.Is(err, ErrGoodPutVideoGroup):
			return nil, &GoodPutVideoError{Status: 403, Code: "video_group_not_enabled", Message: "This video model is not enabled for this group"}
		default:
			return nil, err
		}
	}
	cacheCtx, stopCache := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	s.invalidateGoodPutWallet(cacheCtx, job.EffectiveBillingUserID())
	stopCache()

	var receipt workBuddyVideoReceipt
	dispatch, cancel := context.WithTimeout(ctx, 45*time.Second)
	if ctx.Err() != nil || !runtimegate.SharedWorkAllowed() {
		err = ErrWorkBuddyVideoNotAccepted
	} else {
		var req *http.Request
		var proxy string
		req, proxy, err = s.newWorkBuddyVideoRequest(dispatch, account, &job, http.MethodPost, "generations", body)
		if err == nil {
			receipt, err = s.requestWorkBuddyVideoReceipt(req, proxy, account, &job)
		}
	}
	cancel()

	save, stopSave := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stopSave()
	uncertain := &GoodPutVideoError{Status: 502, Code: "video_outcome_unconfirmed", Message: "Submission could not be confirmed; do not resubmit"}
	if errors.Is(err, ErrWorkBuddyVideoNotAccepted) {
		fallback := h3 && ctx.Err() == nil && runtimegate.SharedWorkAllowed()
		var released bool
		var releaseErr error
		if fallback {
			released, releaseErr = repo.ReleaseWorkBuddyVideoForFallback(save, job.ID)
		} else {
			released, releaseErr = repo.FinishVideoJob(save, job.ID, "failed")
		}
		s.afterDurableVideoFinish(save, job, "failed", released, releaseErr)
		if releaseErr != nil || !released {
			return nil, uncertain
		}
		return nil, ErrWorkBuddyVideoNotAccepted
	}
	if err != nil {
		slog.Warn("workbuddy video submission uncertain", "reservation_id", job.ID, "model", job.Model)
		return nil, uncertain
	}
	job.PublicID = "vjob_" + strings.ReplaceAll(job.ID, "-", "")
	job.NativeID, job.State, job.CreatedAt = receipt.ID, "queued", time.Now()
	if err := repo.AttachVideoReceipt(save, job.ID, job.PublicID, job.NativeID); err != nil {
		if err := repo.AttachVideoReceipt(save, job.ID, job.PublicID, job.NativeID); err != nil {
			// Compare a recovered candidate against this binding without logging a native ID or result URL.
			binding := sha256.Sum256([]byte(job.ID + "\x00" + job.NativeID))
			slog.Error("workbuddy video receipt persistence failed", "reservation_id", job.ID, "task_id", job.PublicID,
				"receipt_binding_sha256", hex.EncodeToString(binding[:]))
			return nil, uncertain
		}
	}
	return &job, nil
}

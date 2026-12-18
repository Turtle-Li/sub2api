package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

// FrozenHoldSource identifies which ledger table (or residual reconciliation) holds frozen balance.
const (
	FrozenHoldSourceCCVideo        = "cc_video_jobs"
	FrozenHoldSourceGoodPutVideo   = "goodput_video_jobs"
	FrozenHoldSourceWorkBuddyVideo = "workbuddy_video_jobs"
	FrozenHoldSourceHiAPIVideo     = "hiapi_video_jobs"
	FrozenHoldSourceMuseVideo      = "muse_studio_video_jobs"
	FrozenHoldSourceBatchImage     = "batch_image_jobs"
	FrozenHoldSourceCanvasBGM      = "canvas_bgm_jobs"
	FrozenHoldSourceCLITeamSync    = "cli_team_sync"
	FrozenHoldSourceRefundFunding  = "payment_wallet_fundings"
	FrozenHoldSourceOrphanResidual = "orphan_residual"
)

// FrozenHoldAction defines how an admin resolves a stuck frozen hold.
const (
	FrozenHoldActionReleaseToBalance = "release_to_balance"
	FrozenHoldActionConfirmCaptured  = "confirm_captured"
)

var (
	ErrFrozenHoldUnsupported = infraerrors.New(http.StatusNotImplemented, "FROZEN_HOLD_UNAVAILABLE", "Frozen balance diagnostics are unavailable")
	ErrFrozenHoldInvalid     = infraerrors.New(http.StatusBadRequest, "FROZEN_HOLD_INVALID", "Invalid frozen hold release request")
	ErrFrozenHoldNotFound    = infraerrors.New(http.StatusNotFound, "FROZEN_HOLD_NOT_FOUND", "Frozen hold record not found")
	ErrFrozenHoldConflict    = infraerrors.New(http.StatusConflict, "FROZEN_HOLD_CONFLICT", "Frozen hold cannot be released in its current state")
)

// FrozenHoldItem describes a single active or review hold across user billing ledgers.
type FrozenHoldItem struct {
	DeliveryPhase        string     `json:"delivery_phase,omitempty"`
	FailureCode          string     `json:"failure_code,omitempty"`
	ArchiveAttempts      int        `json:"archive_attempts"`
	UpstreamSucceededAt  *time.Time `json:"upstream_succeeded_at,omitempty"`
	AllowRetryArchive    bool       `json:"allow_retry_archive"`
	Source               string     `json:"source"`
	RecordID             string     `json:"record_id"`
	PublicID             string     `json:"public_id,omitempty"`
	NativeID             string     `json:"native_id,omitempty"`
	Model                string     `json:"model,omitempty"`
	State                string     `json:"state"`
	ReviewReason         string     `json:"review_reason,omitempty"`
	HoldAmount           float64    `json:"hold_amount"`
	Currency             string     `json:"currency,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	Releasable           bool       `json:"releasable"`
	AllowConfirmCaptured bool       `json:"allow_confirm_captured,omitempty"`
	BlockReason          string     `json:"block_reason,omitempty"`
}

// UserFrozenHoldsReport aggregates user.frozen_balance against every ledger holding funds.
type UserFrozenHoldsReport struct {
	UserID              int64            `json:"user_id"`
	Balance             float64          `json:"balance"`
	FrozenBalance       float64          `json:"frozen_balance"`
	WalletFrozenPaid    float64          `json:"wallet_frozen_paid"`
	TrackedHoldTotal    float64          `json:"tracked_hold_total"`
	OrphanFrozenBalance float64          `json:"orphan_frozen_balance"`
	Items               []FrozenHoldItem `json:"items"`
}

// ReleaseFrozenHoldInput specifies a targeted, audited frozen-balance settlement action.
type ReleaseFrozenHoldInput struct {
	ConfirmUnrecoverable bool   `json:"confirm_unrecoverable"`
	Source               string `json:"source"`
	RecordID             string `json:"record_id"`
	Action               string `json:"action"`
	Reason               string `json:"reason"`
}

// ReleaseFrozenHoldResult returns the post-settlement wallet snapshot.
type ReleaseFrozenHoldResult struct {
	UserID        int64   `json:"user_id"`
	Source        string  `json:"source"`
	RecordID      string  `json:"record_id,omitempty"`
	Action        string  `json:"action"`
	Amount        float64 `json:"amount"`
	Balance       float64 `json:"balance"`
	FrozenBalance float64 `json:"frozen_balance"`
}

// UserFrozenHoldRepository is an optional narrow repository implemented by the SQL user repo.
type UserFrozenHoldRepository interface {
	GetUserFrozenHolds(ctx context.Context, userID int64) (*UserFrozenHoldsReport, error)
	ReleaseUserFrozenHold(ctx context.Context, userID int64, input ReleaseFrozenHoldInput) (*ReleaseFrozenHoldResult, error)
}

// AdminFrozenHoldService is an optional narrow service implemented by adminServiceImpl.
type AdminFrozenHoldService interface {
	GetUserFrozenHolds(ctx context.Context, userID int64) (*UserFrozenHoldsReport, error)
	ReleaseUserFrozenHold(ctx context.Context, userID int64, input ReleaseFrozenHoldInput) (*ReleaseFrozenHoldResult, error)
}

func (in *ReleaseFrozenHoldInput) NormalizeAndValidate() error {
	if in == nil {
		return ErrFrozenHoldInvalid
	}
	in.Source = strings.TrimSpace(in.Source)
	if in.Source == "cc_video" {
		in.Source = FrozenHoldSourceCCVideo
	}
	in.RecordID = strings.TrimSpace(in.RecordID)
	in.Action = strings.TrimSpace(in.Action)
	in.Reason = strings.TrimSpace(in.Reason)

	if in.Action == "" {
		in.Action = FrozenHoldActionReleaseToBalance
	}
	if in.Action != FrozenHoldActionReleaseToBalance && in.Action != FrozenHoldActionConfirmCaptured {
		return infraerrors.New(http.StatusBadRequest, "FROZEN_HOLD_INVALID_ACTION", "action must be release_to_balance or confirm_captured")
	}
	if len(in.Reason) < 2 || len(in.Reason) > 300 {
		return infraerrors.New(http.StatusBadRequest, "FROZEN_HOLD_REASON_REQUIRED", "reason must be between 2 and 300 characters")
	}
	switch in.Source {
	case FrozenHoldSourceCCVideo,
		FrozenHoldSourceGoodPutVideo,
		FrozenHoldSourceWorkBuddyVideo,
		FrozenHoldSourceHiAPIVideo,
		FrozenHoldSourceMuseVideo,
		FrozenHoldSourceCanvasBGM,
		FrozenHoldSourceCLITeamSync:
		if in.RecordID == "" {
			return infraerrors.New(http.StatusBadRequest, "FROZEN_HOLD_RECORD_REQUIRED", "record_id is required for this source")
		}
	case FrozenHoldSourceOrphanResidual:
		in.RecordID = ""
	case FrozenHoldSourceRefundFunding:
		return infraerrors.New(http.StatusConflict, "FROZEN_HOLD_REFUND_PROTECTED", "payment refund holds must be resolved through payment refund review")
	case FrozenHoldSourceBatchImage:
		return infraerrors.New(http.StatusConflict, "FROZEN_HOLD_BATCH_IMAGE_MANAGED", "batch image holds are managed by the batch image lifecycle and recovery worker")
	default:
		return infraerrors.New(http.StatusBadRequest, "FROZEN_HOLD_INVALID_SOURCE", fmt.Sprintf("unsupported frozen hold source: %s", in.Source))
	}
	return nil
}

func (s *adminServiceImpl) GetUserFrozenHolds(ctx context.Context, userID int64) (*UserFrozenHoldsReport, error) {
	if userID <= 0 {
		return nil, ErrUserNotFound
	}
	repo, ok := s.userRepo.(UserFrozenHoldRepository)
	if !ok || repo == nil {
		return nil, ErrFrozenHoldUnsupported
	}
	return repo.GetUserFrozenHolds(ctx, userID)
}

func (s *adminServiceImpl) ReleaseUserFrozenHold(ctx context.Context, userID int64, input ReleaseFrozenHoldInput) (*ReleaseFrozenHoldResult, error) {
	if userID <= 0 {
		return nil, ErrUserNotFound
	}
	if err := input.NormalizeAndValidate(); err != nil {
		return nil, err
	}
	repo, ok := s.userRepo.(UserFrozenHoldRepository)
	if !ok || repo == nil {
		return nil, ErrFrozenHoldUnsupported
	}
	res, err := repo.ReleaseUserFrozenHold(ctx, userID, input)
	if err != nil {
		return nil, err
	}

	logger.L().Info("admin.user.frozen_hold.released",
		zap.Int64("user_id", userID),
		zap.String("source", res.Source),
		zap.String("record_id", res.RecordID),
		zap.String("action", res.Action),
		zap.Float64("amount", res.Amount),
		zap.Float64("new_balance", res.Balance),
		zap.Float64("new_frozen_balance", res.FrozenBalance),
		zap.String("reason", input.Reason),
	)

	cacheCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if s.billingCacheService != nil {
		if invErr := s.billingCacheService.InvalidateUserBalance(cacheCtx, userID); invErr != nil {
			logger.L().Warn("admin.user.frozen_hold.invalidate_balance_cache_failed",
				zap.Int64("user_id", userID),
				zap.Error(invErr),
			)
		}
	}
	if s.authCacheInvalidator != nil {
		s.authCacheInvalidator.InvalidateAuthCacheByUserID(cacheCtx, userID)
	}
	return res, nil
}

// AdminCCArchiveRecovery is intentionally separate from generic wallet release.
type AdminCCArchiveRecovery interface {
	RequeueCCArchive(context.Context, int64, string) error
}

func (s *adminServiceImpl) RequeueCCArchive(ctx context.Context, userID int64, id string) error {
	repo, ok := s.userRepo.(AdminCCArchiveRecovery)
	if !ok {
		return ErrFrozenHoldUnsupported
	}
	if err := repo.RequeueCCArchive(ctx, userID, id); err != nil {
		return err
	}
	signalCCArchiveWork()
	return nil
}

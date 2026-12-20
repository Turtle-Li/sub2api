package service

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrTeamVoiceQuotaExhausted               = infraerrors.Conflict("TEAM_VOICE_QUOTA_EXHAUSTED", "团队声纹总配额已满，请先删除闲置团队声纹释放上游槽位，或由团队管理员向平台申请扩充团队声纹上限。")
	ErrTeamVoiceApprovalRequired             = infraerrors.Forbidden("TEAM_VOICE_QUOTA_APPROVAL_REQUIRED", "当前无可用的个人声纹配额；如需使用团队声纹配额，请先在团队工作区向管理员提交申请。")
	ErrTeamVoiceDeleteForbidden              = infraerrors.Forbidden("TEAM_VOICE_DELETE_FORBIDDEN", "团队共享声纹属于团队资产，仅支持由团队管理员在团队工作区删除。")
	ErrTeamVoiceRequestLimit                 = infraerrors.Conflict("TEAM_VOICE_REQUEST_LIMIT", "您当前待审批的声纹配额申请过多，请等待管理员处理后再提交。")
	ErrTeamVoiceRequestNotFound              = infraerrors.NotFound("TEAM_VOICE_REQUEST_NOT_FOUND", "声纹配额申请记录不存在。")
	ErrTeamVoiceRequestStateConflict         = infraerrors.Conflict("TEAM_VOICE_REQUEST_STATE_CONFLICT", "当前申请状态不允许执行此操作。")
	ErrTeamVoiceCapacityRequestPending       = infraerrors.Conflict("TEAM_VOICE_CAPACITY_REQUEST_PENDING", "当前已有待平台管理员审批的团队声纹扩容申请，请等待处理或先撤回后再提交。")
	ErrTeamVoiceCapacityLimitNotHigher       = infraerrors.BadRequest("TEAM_VOICE_CAPACITY_LIMIT_NOT_HIGHER", "申请的目标声纹上限须高于团队当前有效上限。")
	ErrTeamVoiceCapacityRequestNotFound      = infraerrors.NotFound("TEAM_VOICE_CAPACITY_REQUEST_NOT_FOUND", "团队声纹扩容申请记录不存在。")
	ErrTeamVoiceCapacityRequestStateConflict = infraerrors.Conflict("TEAM_VOICE_CAPACITY_REQUEST_STATE_CONFLICT", "当前扩容申请状态不允许执行此操作。")
	ErrTeamVoiceUpstreamDeleteFailed         = infraerrors.ServiceUnavailable("TEAM_VOICE_UPSTREAM_DELETE_FAILED", "上游声纹删除失败，暂未释放本地与上游槽位，请稍后重试。")
	ErrVoiceCleanupAccountMissing            = errors.New("bound upstream account missing; cannot confirm upstream voice deletion")
	ErrVoiceCleanupUnsupportedProvider       = errors.New("unsupported voice provider; cannot confirm upstream voice deletion")
)

// TeamVoiceQuotaSummary summarizes a team's voice enrollment capacity and usage.
type TeamVoiceQuotaSummary struct {
	TeamID                 int64                     `json:"team_id"`
	MembershipLevel        int                       `json:"membership_level"`
	BaseMaxVoices          int                       `json:"base_max_voices"`
	MembershipMaxVoices    int                       `json:"membership_max_voices"`
	MaxVoices              int                       `json:"max_voices"`
	UsedVoices             int                       `json:"used_voices"`
	ReservedGrants         int                       `json:"reserved_grants"`
	AvailableVoices        int                       `json:"available_voices"`
	PendingRequests        int                       `json:"pending_requests"`
	PendingUpstreamDeletes int                       `json:"pending_upstream_deletes"`
	MyAvailableGrants      int                       `json:"my_available_grants"`
	CanManage              bool                      `json:"can_manage"`
	PendingCapacityRequest *TeamVoiceCapacityRequest `json:"pending_capacity_request,omitempty"`
}

// TeamVoiceCapacityRequest records a team admin's request to the platform admin
// for raising the team's shared custom-voice ceiling (teams.max_custom_voices).
type TeamVoiceCapacityRequest struct {
	ID              int64      `json:"id"`
	TeamID          int64      `json:"team_id"`
	TeamName        string     `json:"team_name,omitempty"`
	RequesterUserID int64      `json:"requester_user_id"`
	RequesterName   string     `json:"requester_name,omitempty"`
	RequesterEmail  string     `json:"requester_email,omitempty"`
	CurrentLimit    int        `json:"current_limit"`
	RequestedLimit  int        `json:"requested_limit"`
	ApprovedLimit   *int       `json:"approved_limit,omitempty"`
	Reason          string     `json:"reason"`
	Status          string     `json:"status"` // pending / approved / rejected / cancelled
	ReviewNote      string     `json:"review_note,omitempty"`
	ReviewedBy      *int64     `json:"reviewed_by,omitempty"`
	ReviewerName    string     `json:"reviewer_name,omitempty"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type TeamVoiceCapacityRequestCreate struct {
	RequestedLimit int    `json:"requested_limit"`
	Reason         string `json:"reason"`
}

func (in *TeamVoiceCapacityRequestCreate) Validate() error {
	if in == nil {
		return ErrTeamInvalid
	}
	if in.RequestedLimit < 1 || in.RequestedLimit > 200 {
		return ErrTeamInvalid
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || utf8.RuneCountInString(in.Reason) > 500 {
		return ErrTeamInvalid
	}
	return nil
}

type TeamVoiceCapacityRequestReview struct {
	Action        string `json:"action"` // approve | reject
	ApprovedLimit *int   `json:"approved_limit,omitempty"`
	ReviewNote    string `json:"review_note,omitempty"`
}

func (in *TeamVoiceCapacityRequestReview) Validate() error {
	if in == nil {
		return ErrTeamInvalid
	}
	in.Action = strings.ToLower(strings.TrimSpace(in.Action))
	if in.Action != "approve" && in.Action != "reject" {
		return ErrTeamInvalid
	}
	if in.ApprovedLimit != nil && (*in.ApprovedLimit < 1 || *in.ApprovedLimit > 200) {
		return ErrTeamInvalid
	}
	in.ReviewNote = strings.TrimSpace(in.ReviewNote)
	if utf8.RuneCountInString(in.ReviewNote) > 500 {
		return ErrTeamInvalid
	}
	return nil
}

// TeamVoiceCapacityRequestStore is an optional extension implemented by TeamWorkspaceRepository
// for team-to-platform voice ceiling expansion requests.
type TeamVoiceCapacityRequestStore interface {
	CreateTeamVoiceCapacityRequest(ctx context.Context, teamID, actor int64, input TeamVoiceCapacityRequestCreate) (*TeamVoiceCapacityRequest, error)
	CancelTeamVoiceCapacityRequest(ctx context.Context, teamID, actor, requestID int64) (*TeamVoiceCapacityRequest, error)
	ListAdminTeamVoiceCapacityRequests(ctx context.Context, status string, limit int) ([]TeamVoiceCapacityRequest, error)
	ReviewAdminTeamVoiceCapacityRequest(ctx context.Context, adminActor, requestID int64, input TeamVoiceCapacityRequestReview) (*TeamVoiceCapacityRequest, error)
}

// TeamVoiceAsset is a team-owned shared cloned voice visible to all active team members.
type TeamVoiceAsset struct {
	PublicID        string    `json:"id"`
	VoiceID         string    `json:"voice_id"`
	TeamID          int64     `json:"team_id"`
	AccountID       int64     `json:"-"`
	UpstreamVoiceID string    `json:"-"`
	Provider        string    `json:"provider"`
	Platform        string    `json:"platform"`
	TargetModel     string    `json:"target_model"`
	Name            string    `json:"name"`
	Description     string    `json:"description,omitempty"`
	Language        string    `json:"language,omitempty"`
	Status          string    `json:"status"` // ready / pending / pending_reconcile / disabled_locally
	CreatedByUserID *int64    `json:"created_by_user_id,omitempty"`
	CreatedByName   string    `json:"created_by_name,omitempty"`
	GrantID         *int64    `json:"team_voice_grant_id,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// TeamVoiceQuotaRequest records a member's request for team voice enrollment slots.
type TeamVoiceQuotaRequest struct {
	ID              int64      `json:"id"`
	TeamID          int64      `json:"team_id"`
	RequesterUserID int64      `json:"requester_user_id"`
	RequesterName   string     `json:"requester_name,omitempty"`
	RequesterEmail  string     `json:"requester_email,omitempty"`
	RequestedCount  int        `json:"requested_count"`
	ApprovedCount   int        `json:"approved_count"`
	ConsumedCount   int        `json:"consumed_count"`
	RemainingCount  int        `json:"remaining_count"`
	Status          string     `json:"status"` // pending / approved / rejected / revoked / consumed
	Purpose         string     `json:"purpose"`
	ReviewNote      string     `json:"review_note,omitempty"`
	ReviewedBy      *int64     `json:"reviewed_by,omitempty"`
	ReviewerName    string     `json:"reviewer_name,omitempty"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
	CanRevoke       bool       `json:"can_revoke"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type TeamVoiceWorkspaceView struct {
	Summary          TeamVoiceQuotaSummary      `json:"summary"`
	Voices           []TeamVoiceAsset           `json:"voices"`
	Requests         []TeamVoiceQuotaRequest    `json:"requests"`
	CapacityRequests []TeamVoiceCapacityRequest `json:"capacity_requests,omitempty"`
}

type TeamVoiceQuotaRequestCreate struct {
	RequestedCount int    `json:"requested_count"`
	Purpose        string `json:"purpose"`
}

func (in *TeamVoiceQuotaRequestCreate) Validate() error {
	if in == nil {
		return ErrTeamInvalid
	}
	if in.RequestedCount == 0 {
		in.RequestedCount = 1
	}
	if in.RequestedCount < 1 || in.RequestedCount > 20 {
		return ErrTeamInvalid
	}
	in.Purpose = strings.TrimSpace(in.Purpose)
	if in.Purpose == "" || utf8.RuneCountInString(in.Purpose) > 500 {
		return ErrTeamInvalid
	}
	return nil
}

type TeamVoiceQuotaRequestReview struct {
	Action        string `json:"action"` // approve | reject
	ApprovedCount *int   `json:"approved_count,omitempty"`
	ReviewNote    string `json:"review_note,omitempty"`
}

func (in *TeamVoiceQuotaRequestReview) Validate() error {
	if in == nil {
		return ErrTeamInvalid
	}
	in.Action = strings.ToLower(strings.TrimSpace(in.Action))
	if in.Action != "approve" && in.Action != "reject" {
		return ErrTeamInvalid
	}
	if in.ApprovedCount != nil && (*in.ApprovedCount < 1 || *in.ApprovedCount > 20) {
		return ErrTeamInvalid
	}
	in.ReviewNote = strings.TrimSpace(in.ReviewNote)
	if utf8.RuneCountInString(in.ReviewNote) > 500 {
		return ErrTeamInvalid
	}
	return nil
}

// PendingUpstreamVoiceDelete represents a locally-disabled custom voice that
// still occupies a provider slot (e.g., DashScope 1000-voice limit) and needs
// background upstream deletion.
type PendingUpstreamVoiceDelete struct {
	ID              int64
	PublicID        string
	AccountID       int64
	Provider        string
	UpstreamVoiceID string
}

// TeamVoiceQuotaStore is an optional extension implemented by TeamWorkspaceRepository.
type TeamVoiceQuotaStore interface {
	GetTeamVoiceWorkspace(ctx context.Context, teamID, actor int64) (*TeamVoiceWorkspaceView, error)
	CreateTeamVoiceQuotaRequest(ctx context.Context, teamID, actor int64, input TeamVoiceQuotaRequestCreate) (*TeamVoiceQuotaRequest, error)
	ReviewTeamVoiceQuotaRequest(ctx context.Context, teamID, actor, requestID int64, input TeamVoiceQuotaRequestReview) (*TeamVoiceQuotaRequest, error)
	RevokeTeamVoiceQuotaRequest(ctx context.Context, teamID, actor, requestID int64, note string) (*TeamVoiceQuotaRequest, error)
	GetTeamVoiceForAdminAction(ctx context.Context, teamID, actor int64, voiceID string) (*TeamVoiceAsset, error)
	FinalizeTeamVoiceDeletion(ctx context.Context, teamID, actor int64, publicID, expectedStatus string, upstreamErased bool) error
}

// VoiceUpstreamCleanupStore provides persistence hooks for the background upstream slot reaper.
type VoiceUpstreamCleanupStore interface {
	ListPendingUpstreamVoiceDeletes(ctx context.Context, limit int) ([]PendingUpstreamVoiceDelete, error)
	MarkVoiceUpstreamDeleted(ctx context.Context, id int64) error
	TouchPendingUpstreamVoiceDelete(ctx context.Context, id int64) error
}

// VoiceUpstreamEraser deletes a voice from its bound upstream provider account.
type VoiceUpstreamEraser interface {
	GetAccountByID(ctx context.Context, accountID int64) (*Account, error)
	DeleteDashScopeVoice(ctx context.Context, account *Account, upstreamVoiceID string) error
	DeleteGrokCustomVoice(ctx context.Context, account *Account, upstreamVoiceID string) error
}

const (
	voiceUpstreamReaperInterval = 3 * time.Minute
	voiceUpstreamReaperBatch    = 20
)

// VoiceUpstreamReaper periodically retries upstream voice deletion for any rows
// left in status='disabled_locally' so upstream provider caps (such as
// DashScope's 1,000-voice account ceiling) never leak permanently.
type VoiceUpstreamReaper struct {
	store  VoiceUpstreamCleanupStore
	eraser VoiceUpstreamEraser

	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
}

func NewVoiceUpstreamReaper(store VoiceUpstreamCleanupStore, eraser VoiceUpstreamEraser) *VoiceUpstreamReaper {
	if store == nil || eraser == nil {
		return nil
	}
	r := &VoiceUpstreamReaper{
		store:  store,
		eraser: eraser,
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	go r.loop()
	return r
}

func (r *VoiceUpstreamReaper) Stop() {
	if r == nil {
		return
	}
	r.stopOnce.Do(func() {
		close(r.stopCh)
	})
	<-r.doneCh
}

func (r *VoiceUpstreamReaper) loop() {
	defer close(r.doneCh)
	ticker := time.NewTicker(voiceUpstreamReaperInterval)
	defer ticker.Stop()
	// Run an initial sweep shortly after startup without blocking startup.
	select {
	case <-time.After(20 * time.Second):
		r.SweepOnce(context.Background())
	case <-r.stopCh:
		return
	}
	for {
		select {
		case <-ticker.C:
			r.SweepOnce(context.Background())
		case <-r.stopCh:
			return
		}
	}
}

// SweepOnce attempts to delete up to one batch of disabled_locally voices upstream.
func (r *VoiceUpstreamReaper) SweepOnce(parent context.Context) (erasedCount, failedCount int) {
	if r == nil || r.store == nil || r.eraser == nil {
		return 0, 0
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()

	items, err := r.store.ListPendingUpstreamVoiceDeletes(ctx, voiceUpstreamReaperBatch)
	if err != nil {
		slog.Warn("voice upstream reaper list failed", "error", err)
		return 0, 0
	}
	for _, item := range items {
		if ctx.Err() != nil {
			break
		}
		if err := r.EraseOne(ctx, item); err != nil {
			failedCount++
			_ = r.store.TouchPendingUpstreamVoiceDelete(ctx, item.ID)
			slog.Warn("voice upstream reaper delete failed; will retry",
				"voice_id", item.PublicID, "account_id", item.AccountID, "provider", item.Provider, "error", err)
			continue
		}
		if err := r.store.MarkVoiceUpstreamDeleted(ctx, item.ID); err != nil {
			failedCount++
			slog.Warn("voice upstream reaper mark deleted failed", "voice_id", item.PublicID, "error", err)
			continue
		}
		erasedCount++
	}
	if erasedCount > 0 {
		slog.Info("voice upstream reaper freed upstream voice slots", "erased", erasedCount, "failed", failedCount)
	}
	return erasedCount, failedCount
}

// EraseOne calls the bound upstream provider to delete a voice slot.
// Unlike admission routing, cleanup runs even if the account is paused/unschedulable,
// as long as the account still exists with valid credentials.
// Missing account or unknown provider NEVER claims upstream erasure.
func (r *VoiceUpstreamReaper) EraseOne(ctx context.Context, item PendingUpstreamVoiceDelete) error {
	if strings.TrimSpace(item.UpstreamVoiceID) == "" {
		return nil
	}
	if item.AccountID <= 0 {
		return ErrVoiceCleanupAccountMissing
	}
	acc, err := r.eraser.GetAccountByID(ctx, item.AccountID)
	if err != nil {
		if errors.Is(err, ErrAccountNotFound) {
			return ErrVoiceCleanupAccountMissing
		}
		return err
	}
	if acc == nil {
		return ErrVoiceCleanupAccountMissing
	}
	switch item.Provider {
	case CustomVoiceProviderDashScope:
		return r.eraser.DeleteDashScopeVoice(ctx, acc, item.UpstreamVoiceID)
	case CustomVoiceProviderGrok:
		return r.eraser.DeleteGrokCustomVoice(ctx, acc, item.UpstreamVoiceID)
	default:
		return ErrVoiceCleanupUnsupportedProvider
	}
}

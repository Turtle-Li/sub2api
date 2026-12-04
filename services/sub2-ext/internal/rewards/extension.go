package rewards

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/assertion"
	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/outbox"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

type rewardsCore interface {
	GrantBonusCredits(context.Context, string, coreclient.BonusGrantRequest) (outbox.Result, error)
	GetBonusCredits(context.Context, int64, int, int, string) (coreclient.BonusCredits, error)
	GetCaptchaStatus(context.Context) (coreclient.CaptchaStatus, error)
	VerifyCaptcha(context.Context, coreclient.CaptchaProof, string) error
	LookupUsers(context.Context, []int64) ([]coreclient.RewardUser, error)
	SyncRewardsPolicy(context.Context, coreclient.RewardsPolicySync) error
}

type RewardsService struct {
	db     *sql.DB
	pool   *pgxpool.Pool
	core   rewardsCore
	jobs   *outbox.Store
	cards  *CardCollectionService
	now    func() time.Time
	paused bool
	log    *slog.Logger
}

func New(pool *pgxpool.Pool, core rewardsCore, paused bool, observer outbox.Observer, log *slog.Logger) (*RewardsService, *outbox.Store) {
	if log == nil {
		log = slog.Default()
	}
	db := stdlib.OpenDBFromPool(pool)
	s := &RewardsService{db: db, pool: pool, core: core, paused: paused, now: time.Now, log: log}
	s.cards = newCardCollectionServiceWithCache(db, nil, cardQueueCapacity)
	s.cards.core = core
	s.jobs = outbox.New(pool, map[string]outbox.Handler{grantKind: s.grantHandler()}, observer, log)
	return s, s.jobs
}

func (s *RewardsService) Close() error                           { return s.db.Close() }
func (s *RewardsService) CardCollection() *CardCollectionService { return s.cards }

type rewardError struct {
	Status          int
	Reason, Message string
}

func (e *rewardError) Error() string                    { return e.Message }
func newError(status int, reason, message string) error { return &rewardError{status, reason, message} }

var ErrServiceUnavailable = newError(503, "SERVICE_UNAVAILABLE", "service temporarily unavailable")
var ErrUserNotFound = newError(404, "USER_NOT_FOUND", "User not found")
var errMaintenance = newError(503, "MAINTENANCE_WINDOW", "Rewards are temporarily paused for maintenance")

func fromCoreError(err error) error {
	var h *coreclient.HTTPError
	if errors.As(err, &h) && h.Status >= 400 && h.Status < 500 && h.Status != 401 && h.Status != 403 && h.Code != "" && h.Message != "" {
		return newError(h.Status, h.Code, h.Message)
	}
	return ErrServiceUnavailable
}

type Membership struct {
	Level          int
	TotalRecharged float64
	TierName       string
}
type rewardIdentityKey struct{}

func requestMembership(ctx context.Context, uid int64) (*Membership, error) {
	a, ok := ctx.Value(rewardIdentityKey{}).(assertion.ExtAssertion)
	if !ok || !a.Authed || a.UserID != uid {
		return nil, ErrUserNotFound
	}
	amount, err := strconv.ParseFloat(a.TotalRecharged, 64)
	if err != nil {
		return nil, ErrUserNotFound
	}
	return &Membership{Level: a.MembershipLevel, TotalRecharged: amount, TierName: a.MembershipTierName}, nil
}

type RewardPage struct{ Page, Size int }

func (p RewardPage) valid() bool {
	return p.Page >= 1 && p.Page <= 1000000 && p.Size >= 1 && p.Size <= 100
}
func (s *RewardsService) Credits(ctx context.Context, uid int64, page RewardPage, event string) (RewardData, error) {
	if !page.valid() || (event != "" && event != "grant" && event != "expired" && event != "revoked") {
		return nil, rewardInvalid("Invalid credit ledger filters")
	}
	c, err := s.core.GetBonusCredits(ctx, uid, page.Page, page.Size, event)
	if err != nil {
		return nil, fromCoreError(err)
	}
	return RewardData{"items": c.LedgerItems, "total": c.LedgerTotal, "page": c.Page, "page_size": c.PageSize, "retention_days": c.RetentionDays}, nil
}
func (s *RewardsService) captchaStatus(ctx context.Context) (RewardCaptchaStatus, error) {
	status, err := s.core.GetCaptchaStatus(ctx)
	return RewardCaptchaStatus{Configured: status.Configured, ActiveProvider: status.ActiveProvider}, err
}
func (s *RewardsService) safeCaptchaStatus(ctx context.Context) RewardCaptchaStatus {
	status, err := s.captchaStatus(ctx)
	if err != nil {
		return RewardCaptchaStatus{}
	}
	return status
}
func (s *CardCollectionService) requireExistingUser(ctx context.Context, uid int64) error {
	users, err := s.core.LookupUsers(ctx, []int64{uid})
	if err != nil {
		return fromCoreError(err)
	}
	if len(users) != 1 || users[0].ID != uid {
		return errCardUserNotFound
	}
	return nil
}

func lockWallet(ctx context.Context, tx *sql.Tx, uid int64) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO user_reward_wallets(user_id) VALUES($1) ON CONFLICT DO NOTHING`, uid); err != nil {
		return err
	}
	var locked int64
	return tx.QueryRowContext(ctx, `SELECT user_id FROM user_reward_wallets WHERE user_id=$1 FOR UPDATE`, uid).Scan(&locked)
}

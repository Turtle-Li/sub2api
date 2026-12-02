package service

import (
	"context"
	"time"

	"github.com/shopspring/decimal"
)

type UserBonusBucket struct {
	ID              int64     `json:"id"`
	BucketKey       string    `json:"bucket_key"`
	GrantedAmount   float64   `json:"granted_amount"`
	RemainingAmount float64   `json:"remaining_amount"`
	ExpiresAt       time.Time `json:"expires_at"`
}

func (s *UserService) hydrateUserBonusBalance(ctx context.Context, u *User) error {
	return hydrateUserBonusBalance(ctx, s.userRepo, u)
}

func (s *AuthService) HydrateUserBonusBalance(ctx context.Context, u *User) error {
	return hydrateUserBonusBalance(ctx, s.userRepo, u)
}

func hydrateUserBonusBalance(ctx context.Context, userRepo UserRepository, u *User) error {
	u.BonusBalanceBuckets = make([]UserBonusBucket, 0)
	repo, ok := userRepo.(interface {
		GetActiveBonusBuckets(context.Context, int64) ([]UserBonusBucket, error)
	})
	if !ok {
		return nil
	}
	buckets, err := repo.GetActiveBonusBuckets(ctx, u.ID)
	if err != nil {
		return err
	}
	u.BonusBalanceBuckets = buckets
	total := decimal.Zero
	for _, b := range buckets {
		total = total.Add(decimal.NewFromFloat(b.RemainingAmount))
	}
	u.BonusBalance = total.InexactFloat64()
	return nil
}

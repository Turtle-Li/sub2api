package dto

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUserMappersMembershipConcurrencyFloor(t *testing.T) {
	tier10 := 10
	tier5 := 5

	t.Run("tier floor lifts user-facing concurrency while preserving admin base concurrency", func(t *testing.T) {
		u := &service.User{
			ID:                    42,
			Email:                 "gold@example.test",
			Role:                  service.RoleUser,
			Status:                service.StatusActive,
			Concurrency:           3,
			MembershipLevel:       2,
			MembershipConcurrency: &tier10,
		}

		userDTO := UserFromService(u)
		require.NotNil(t, userDTO)
		require.Equal(t, 10, userDTO.Concurrency)
		require.Equal(t, 10, userDTO.EffectiveConcurrency)

		adminDTO := UserFromServiceAdmin(u)
		require.NotNil(t, adminDTO)
		require.Equal(t, 3, adminDTO.Concurrency)
		require.Equal(t, 10, adminDTO.EffectiveConcurrency)
	})

	t.Run("manual higher concurrency wins for both user and admin DTOs", func(t *testing.T) {
		u := &service.User{
			ID:                    43,
			Email:                 "vip@example.test",
			Role:                  service.RoleUser,
			Status:                service.StatusActive,
			Concurrency:           20,
			MembershipLevel:       1,
			MembershipConcurrency: &tier5,
		}

		userDTO := UserFromService(u)
		require.Equal(t, 20, userDTO.Concurrency)
		require.Equal(t, 20, userDTO.EffectiveConcurrency)

		adminDTO := UserFromServiceAdmin(u)
		require.Equal(t, 20, adminDTO.Concurrency)
		require.Equal(t, 20, adminDTO.EffectiveConcurrency)
	})

	t.Run("unlimited concurrency 0 stays unlimited", func(t *testing.T) {
		u := &service.User{
			ID:                    44,
			Email:                 "unlimited@example.test",
			Role:                  service.RoleUser,
			Status:                service.StatusActive,
			Concurrency:           0,
			MembershipLevel:       2,
			MembershipConcurrency: &tier10,
		}

		userDTO := UserFromService(u)
		require.Equal(t, 0, userDTO.Concurrency)
		require.Equal(t, 0, userDTO.EffectiveConcurrency)

		adminDTO := UserFromServiceAdmin(u)
		require.Equal(t, 0, adminDTO.Concurrency)
		require.Equal(t, 0, adminDTO.EffectiveConcurrency)
	})
}

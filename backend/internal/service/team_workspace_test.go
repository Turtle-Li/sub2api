package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTeamCreateValidateOptionalSlug(t *testing.T) {
	t.Run("allows omitted or blank slug", func(t *testing.T) {
		for _, rawSlug := range []string{"", "   ", "\t\n"} {
			in := TeamCreate{Slug: rawSlug, Name: "  Star AI Studio  ", Description: "team desc"}
			require.NoError(t, in.Validate())
			require.Equal(t, "", in.Slug)
			require.Equal(t, "Star AI Studio", in.Name)
		}
	})

	t.Run("normalizes valid non-empty slug", func(t *testing.T) {
		in := TeamCreate{Slug: "  Star-AI.Studio_01  ", Name: "Star AI"}
		require.NoError(t, in.Validate())
		require.Equal(t, "star-ai.studio_01", in.Slug)
	})

	t.Run("rejects invalid non-empty slug", func(t *testing.T) {
		for _, badSlug := range []string{"-leading-dash", "has space", "中文标识", strings.Repeat("a", 65)} {
			in := TeamCreate{Slug: badSlug, Name: "Star AI"}
			require.ErrorIs(t, in.Validate(), ErrTeamInvalid, "slug=%q", badSlug)
		}
	})

	t.Run("still requires valid name and bounded description", func(t *testing.T) {
		emptyName := TeamCreate{Name: "   "}
		require.ErrorIs(t, emptyName.Validate(), ErrTeamInvalid)

		longDesc := TeamCreate{Name: "Valid Team", Description: strings.Repeat("x", 4001)}
		require.ErrorIs(t, longDesc.Validate(), ErrTeamInvalid)
	})

	t.Run("embedded TeamRedeemCreateTeam allows omitted slug", func(t *testing.T) {
		in := TeamRedeemCreateTeam{
			TeamCreate:      TeamCreate{Name: "Enterprise Team", Description: "Seat plan"},
			Code:            "TM-TEST-0001",
			BillingTimezone: "Asia/Shanghai",
		}
		require.NoError(t, in.Validate())
		require.Equal(t, "", in.Slug)
	})
}

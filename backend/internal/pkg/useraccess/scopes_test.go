package useraccess

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMilestone1Scopes(t *testing.T) {
	ids := Milestone1SupportedScopes()
	require.Equal(t, []string{"account:read", "canvas:read", "media:image:read", "media:video:read", "voice:read"}, ids)
	got, e := Parse(strings.Join(ids, " "))
	require.NoError(t, e)
	require.Equal(t, ids, got)
	ids[0] = "admin"
	require.False(t, Validate(ids))
	for _, s := range catalogue {
		m, ok := Metadata(s.ID)
		require.True(t, ok)
		require.NotEmpty(t, m.DescriptionZH)
		require.NotEmpty(t, m.DescriptionEN)
		require.True(t, Validate([]string{s.ID}))
	}
	for _, raw := range []string{"", "mcp", "admin", "keys:*", "account:read admin", "account:read account:read", "voice:read\ncanvas:read"} {
		_, err := Parse(raw)
		require.Error(t, err)
	}
}

func TestBGMRequiresExplicitPaidScope(t *testing.T) {
	require.NotContains(t, Milestone1SupportedScopes(), AudioBGM)
	require.Contains(t, SupportedScopes(), "media:audio:bgm")
	scope, ok := Metadata(AudioBGM)
	require.True(t, ok)
	require.False(t, scope.ReadOnly)
	require.Equal(t, "生成配乐", scope.LabelZH)
	require.Equal(t, "Generate BGM", scope.LabelEN)
}

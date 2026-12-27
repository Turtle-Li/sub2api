//go:build integration

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestDigitalAssetPersonalVoiceDirectChanges(t *testing.T) {
	ctx := context.Background()
	repo := NewTeamWorkspaceRepository(integrationDB, nil, nil)
	user := mustCreateUser(t, integrationEntClient, &service.User{})
	account := mustCreateAccount(t, integrationEntClient, &service.Account{Name: "voice-mirror"})
	list := func() []service.DigitalAsset {
		t.Helper()
		view, err := repo.ListPersonalDigitalAssets(ctx, user.ID, service.DigitalAssetListFilter{})
		require.NoError(t, err)
		return view.Items
	}
	require.Empty(t, list())
	id := "cv_" + uuid.NewString()
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO user_custom_voices(public_id,user_id,account_id,provider,platform,upstream_voice_id,preferred_name,status)
		VALUES ($1,$2,$3,'provider','platform',$1,'initial','ready')`, id, user.ID, account.ID)
	require.NoError(t, err)
	items := list()
	require.Len(t, items, 1)
	require.Equal(t, "initial", items[0].Name)
	require.Len(t, list(), 1)
	_, err = integrationDB.ExecContext(ctx, `UPDATE user_custom_voices SET preferred_name='changed',description='description' WHERE public_id=$1`, id)
	require.NoError(t, err)
	items = list()
	require.Len(t, items, 1)
	require.Equal(t, "changed", items[0].Name)
	require.Equal(t, "description", items[0].Description)
	_, err = integrationDB.ExecContext(ctx, `UPDATE user_custom_voices SET deleted_at=NOW() WHERE public_id=$1`, id)
	require.NoError(t, err)
	require.Empty(t, list())
}

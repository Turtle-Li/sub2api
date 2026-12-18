//go:build integration

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Exercise real PostgreSQL JSONB, legacy administrator writes, the trigger,
// and both registry-based predicates without changing the active pointer.
func TestDispatchRegistryDirectoryAndManualOwnership(t *testing.T) {
	ctx := t.Context()
	group := mustCreateGroup(t, testEntClient(t), &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI})
	cleanupCommittedGroup(t, group.ID)
	tx, e := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, e)
	defer tx.Rollback()
	_, e = tx.ExecContext(ctx, `INSERT INTO video_model_registry_models(model_id,family,protocol_adapter,origin,status,pricing_mode) VALUES('seedance-2.6','seedance','cc_seedance_v1',$1,'active','per_second')`, service.CCVideoOrigin)
	require.NoError(t, e)
	_, e = tx.ExecContext(ctx, `SELECT set_config('sub2.dispatch_write','on',true)`)
	require.NoError(t, e)
	var revision int64
	e = tx.QueryRowContext(ctx, `UPDATE groups SET status='active',subscription_type='standard',allow_image_generation=true,dispatch_managed=true,models_list_config='{"enabled":true,"models":["seedance-2.6"]}',model_pricing='[{"models":["seedance-2.6"],"managed_by":"dispatch","pricing_revision":2,"intervals":[{"tier_label":"480p","per_request_price":0.33}]}]' WHERE id=$1 RETURNING pricing_revision`, group.ID).Scan(&revision)
	require.NoError(t, e)
	var directory, known, nonHiAPI bool
	e = tx.QueryRowContext(ctx, `SELECT video_studio_directory_card(g) IS NOT NULL,models_list_config->'models' ?| ARRAY(`+videoStudioKnownModelsSQL+`),models_list_config->'models' ?| ARRAY(`+videoStudioNonHiAPISQL+`) FROM groups g WHERE id=$1`, group.ID).Scan(&directory, &known, &nonHiAPI)
	require.NoError(t, e)
	require.True(t, directory && known && nonHiAPI)
	_, e = tx.ExecContext(ctx, `SELECT set_config('sub2.dispatch_write','off',true)`)
	require.NoError(t, e)
	var owner string
	var groupRev, cardRev int64
	e = tx.QueryRowContext(ctx, `UPDATE groups SET model_pricing='[{"models":["seedance-2.6"],"intervals":[{"tier_label":"480p","per_request_price":0.38}]}]' WHERE id=$1 RETURNING pricing_revision,model_pricing->0->>'managed_by',(model_pricing->0->>'pricing_revision')::bigint`, group.ID).Scan(&groupRev, &owner, &cardRev)
	require.NoError(t, e)
	require.Equal(t, "manual", owner)
	require.Equal(t, revision+1, groupRev)
	require.Equal(t, groupRev, cardRev)
}

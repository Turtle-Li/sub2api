package repository

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func expectMediaBytes(m sqlmock.Sqlmock, images, videos bool, used int64) {
	m.ExpectQuery("SELECT to_regclass").WillReturnRows(sqlmock.NewRows([]string{"images", "videos", "retry"}).AddRow(images, videos, videos))
	query := "SELECT 0::bigint"
	if images {
		query += ".*octet_length\\(payload\\).*FROM batch_image_result_checkpoints"
	}
	if videos {
		query += ".*octet_length\\(delivery_bytes\\).*octet_length\\(retry_payload\\).*FROM cc_video_jobs"
	}
	m.ExpectQuery(query).WillReturnRows(sqlmock.NewRows([]string{"used"}).AddRow(used))
}

func TestBatchImageMediaByteaSharedLimit(t *testing.T) {
	for _, tc := range []struct {
		name           string
		images, videos bool
		used           int64
	}{
		{"image only", true, false, mediaByteaLimit},
		{"video only", false, true, mediaByteaLimit - 1},
		{"combined over", true, true, mediaByteaLimit - 3},
		{"combined exact", true, true, mediaByteaLimit - 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, m, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			ctx := t.Context()
			repo := &batchImageRepository{db: db, sql: db}
			ledger := videoJobLedger{&usageBillingRepository{db: db}, ccVideoTable}
			expectMediaBytes(m, tc.images, tc.videos, tc.used)
			available, err := repo.BatchImageCheckpointCapacityAvailable(ctx)
			require.NoError(t, err)
			require.Equal(t, tc.used < mediaByteaLimit, available)
			for _, image := range []bool{true, false} {
				if image && !tc.images || !image && !tc.videos {
					continue
				}
				m.ExpectBegin()
				if image {
					m.ExpectQuery("SELECT EXISTS .*FOR UPDATE OF j").WillReturnRows(sqlmock.NewRows([]string{"eligible"}).AddRow(true))
					m.ExpectQuery("SELECT EXISTS .*FROM batch_image_result_checkpoints").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
				}
				m.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 1))
				expectMediaBytes(m, tc.images, tc.videos, tc.used)
				fits := tc.used <= mediaByteaLimit-4
				if fits {
					write := "UPDATE cc_video_jobs"
					if image {
						write = "INSERT INTO batch_image_result_checkpoints"
					}
					m.ExpectExec(write).WillReturnResult(sqlmock.NewResult(0, 1))
					m.ExpectCommit()
				} else {
					m.ExpectRollback()
				}
				var saved bool
				if image {
					saved, err = repo.SaveBatchImageCheckpoint(ctx, "job", "item", "final_image", service.BatchImageResultCheckpoint{Data: []byte("test")})
				} else {
					saved, err = ledger.SaveCCPreSettlementDelivery(ctx, "job", "lease", "video/mp4", "", []byte("test"))
				}
				require.Equal(t, fits, saved)
				if fits {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, service.ErrMediaDBCapacityExceeded)
				}
				require.NoError(t, m.ExpectationsWereMet())
			}
		})
	}
}

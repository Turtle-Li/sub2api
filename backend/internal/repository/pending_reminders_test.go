//go:build unit

package repository

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestTeamWorkspaceRepositoryPendingReminders_TeamAndAdmin(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &TeamWorkspaceRepository{db: db}

	mock.ExpectQuery(`SELECT r\.team_id, COALESCE\(t\.name, ''\), COUNT\(\*\)\s+FROM team_voice_quota_requests r`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"team_id", "name", "count"}).
			AddRow(int64(2), "R&D Team", int64(4)))
	mock.ExpectQuery(`SELECT COUNT\(\*\)\s+FROM payment_invoice_requests\s+WHERE status IN \('PENDING', 'PROCESSING'\)`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(3)))
	mock.ExpectQuery(`SELECT COUNT\(\*\)\s+FROM support_kb_gaps\s+WHERE status = 'pending'`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(2)))
	mock.ExpectQuery(`SELECT COUNT\(\*\)\s+FROM team_voice_capacity_requests r`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))

	summary, err := repo.PendingReminders(context.Background(), 42, true, true)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())

	require.Equal(t, int64(10), summary.Total)
	require.Equal(t, int64(4), summary.ByPath["/teams"])
	require.Equal(t, int64(3), summary.ByPath["/admin/orders/invoices"])
	require.Equal(t, int64(3), summary.ByPath["/admin/orders"])
	require.Equal(t, int64(2), summary.ByPath["/admin/support-kb"])
	require.Equal(t, int64(1), summary.ByPath["/admin/teams"])
	require.Equal(t, int64(4), summary.Team.ByTeamID[2].PendingVoiceRequests)
	require.Equal(t, int64(3), summary.Admin.PendingInvoiceRequests)
	require.Equal(t, int64(2), summary.Admin.PendingSupportKBGaps)
	require.Equal(t, int64(1), summary.Admin.PendingTeamVoiceCapacityRequest)
}

func TestTeamWorkspaceRepositoryPendingReminders_NonAdminSkipsInvoicesAndDegradesOnMissingTable(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &TeamWorkspaceRepository{db: db}

	// Non-admin user: invoice query must NOT be executed; undefined voice table degrades gracefully.
	mock.ExpectQuery(`SELECT r\.team_id, COALESCE\(t\.name, ''\), COUNT\(\*\)\s+FROM team_voice_quota_requests r`).
		WithArgs(int64(99)).
		WillReturnError(&pq.Error{Code: "42P01", Message: `relation "team_voice_quota_requests" does not exist`})

	summary, err := repo.PendingReminders(context.Background(), 99, false, true)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
	require.Equal(t, int64(0), summary.Total)
	require.Empty(t, summary.Items)
}

func TestTeamWorkspaceRepositoryMembers_RegularMemberSeesAllNonRemovedWithPeerRedaction(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	repo := &TeamWorkspaceRepository{db: db}

	// readTeamAccess query for actor=42 with role='member'
	mock.ExpectQuery(`SELECT t\.principal_user_id,t\.owner_user_id,t\.status,\s+CASE WHEN \$3::boolean THEN 'site_admin' ELSE m\.role END,\s+CASE WHEN \$3::boolean THEN TRUE ELSE COALESCE\(m\.wallet_enabled,TRUE\) END\s+FROM teams t`).
		WithArgs(int64(2), int64(42), false).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "owner_user_id", "status", "role", "wallet_enabled"}).
			AddRow(int64(200), int64(10), "active", "member", true))

	// Members query: non-manager receives all non-removed members (including owner) with CASE redaction for peers.
	mock.ExpectQuery(`SELECT CASE\s+WHEN \(\$3 AND caller\.role IN \('owner','admin'\)\) OR m\.user_id=\$2 THEN[\s\S]+details_redacted[\s\S]+WHERE m\.team_id=\$1 AND \(\(\$3 AND caller\.role IN \('owner','admin'\)\) OR m\.status<>'removed'\) AND m\.user_id>\$4`).
		WithArgs(int64(2), int64(42), false, int64(0), 50).
		WillReturnRows(sqlmock.NewRows([]string{"doc"}).
			AddRow([]byte(`{"team_id":2,"user_id":10,"role":"owner","status":"active","email":"owner@example.com","username":"Boss","details_redacted":true}`)).
			AddRow([]byte(`{"team_id":2,"user_id":42,"role":"member","status":"active","email":"member@example.com","username":"Alice","details_redacted":false}`)))

	rows, err := repo.Members(context.Background(), 2, 42, 0, 50)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
	require.Len(t, rows, 2)
	require.Contains(t, string(rows[0]), `"role":"owner"`)
	require.Contains(t, string(rows[0]), `"details_redacted":true`)
	require.Contains(t, string(rows[1]), `"user_id":42`)
	require.Contains(t, string(rows[1]), `"details_redacted":false`)
	_ = service.ReminderScopeTeam
}

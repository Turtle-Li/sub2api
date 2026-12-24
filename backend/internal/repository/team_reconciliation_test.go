package repository

import (
	"bytes"
	"encoding/csv"
	"io"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func expectTeamReportOwner(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`SELECT t.principal_user_id,t.owner_user_id,t.status`).WithArgs(7, 42, false).
		WillReturnRows(sqlmock.NewRows([]string{"principal", "owner", "status", "role", "enabled"}).AddRow(900, 42, "active", "owner", true))
}

func TestTeamReportUnassignedKeyAndCSV(t *testing.T) {
	db, mock := newSQLMock(t)
	r := &TeamWorkspaceRepository{db: db}
	now := time.Now().UTC()
	filter := service.TeamReportFilter{View: "breakdown", Dimension: "api_key", Start: now.Add(-time.Hour), End: now.Add(time.Hour)}
	begin := func() {
		mock.ExpectBegin()
		mock.ExpectExec(`SET LOCAL statement_timeout`).WillReturnResult(sqlmock.NewResult(0, 0))
		expectTeamReportOwner(mock)
	}
	begin()
	const doc = `{"items":[{"key":null},{"key":"19"}]}`
	mock.ExpectQuery(`SELECT NULLIF\(api_key_id, 0\)::text AS key,.*FROM team_usage_attributions`).
		WillReturnRows(sqlmock.NewRows([]string{"doc"}).AddRow([]byte(doc)))
	mock.ExpectCommit()
	raw, err := r.Report(t.Context(), 7, 42, filter)
	require.NoError(t, err)
	require.JSONEq(t, doc, string(raw))

	begin()
	mock.ExpectQuery(`SELECT pg_try_advisory_xact_lock`).WillReturnRows(sqlmock.NewRows([]string{"locked"}).AddRow(true))
	mock.ExpectQuery(`SELECT COUNT.*FROM team_usage_attributions`).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`SELECT created_at,id,request_id,COALESCE\(NULLIF\(api_key_id, 0\)::text, ''\)`).
		WillReturnRows(sqlmock.NewRows(make([]string, 20)).
			AddRow(now, 2, "cli_video:job", "", "42", "", "", "", "1", "provider", "m", "video", 0, 0, 0, 0, 0, "3", "2", "2").
			AddRow(now, 1, "request", "19", "42", "", "", "", "1", "provider", "m", "token", 5, 0, 0, 0, 0, "1", "1", "1"))
	mock.ExpectCommit()
	var buf bytes.Buffer
	filter.View = "export"
	require.NoError(t, r.ExportReport(t.Context(), 7, 42, filter, func() io.Writer { return &buf }))
	records, err := csv.NewReader(&buf).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 3)
	require.Equal(t, "api_key_id", records[0][3])
	require.Empty(t, records[1][3])
	require.Equal(t, "19", records[2][3])
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestTeamWalletLedgerIncludesActor(t *testing.T) {
	db, mock := newSQLMock(t)
	expectTeamReportOwner(mock)
	const member = `{"actor_user_id":42,"actor_username":"member","actor_email":"user@example.org"}`
	const event = `{"actor_user_id":null,"actor_username":"","actor_email":""}`
	mock.ExpectQuery(`SELECT l.id,l.created_at.*'actor_username',COALESCE\(au.username,''\),'actor_email',COALESCE\(au.email,''\).*LEFT JOIN users au ON au.id = l.actor_user_id.*'actor_user_id',NULL,'actor_username','','actor_email',''.*FROM wallet_principal_events`).
		WithArgs(7, 900, 20, 0).WillReturnRows(sqlmock.NewRows([]string{"doc"}).AddRow([]byte(member)).AddRow([]byte(event)))
	rows, err := (&TeamWorkspaceRepository{db: db}).WalletLedger(t.Context(), 7, 42, false, 0, 20)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.JSONEq(t, member, string(rows[0]))
	require.JSONEq(t, event, string(rows[1]))
	require.NoError(t, mock.ExpectationsWereMet())
}

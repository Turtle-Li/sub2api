//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func TestAppendWalletScopeWhereCondition(t *testing.T) {
	t.Parallel()

	base := []string{"user_id = $1"}
	baseArgs := []any{int64(7)}

	gotAll, gotArgs := appendWalletScopeWhereCondition(append([]string(nil), base...), baseArgs, "all", "u")
	if len(gotAll) != 1 || len(gotArgs) != 1 {
		t.Fatalf("expected all scope to add no condition, got %v / %v", gotAll, gotArgs)
	}

	gotTeam, _ := appendWalletScopeWhereCondition(append([]string(nil), base...), baseArgs, "team", "u")
	if len(gotTeam) != 2 || !strings.Contains(gotTeam[1], "EXISTS (") || !strings.Contains(gotTeam[1], "team_usage_attributions") || !strings.Contains(gotTeam[1], "team_wallet_ledger") {
		t.Fatalf("unexpected team condition: %v", gotTeam)
	}

	gotPersonal, _ := appendWalletScopeWhereCondition(append([]string(nil), base...), baseArgs, "personal", "u")
	if len(gotPersonal) != 2 || !strings.Contains(gotPersonal[1], "NOT (EXISTS (") {
		t.Fatalf("unexpected personal condition: %v", gotPersonal)
	}
}

func TestBuildMediaActivityWhereWalletScope(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	whereTeam, _ := buildMediaActivityWhere(service.MediaActivityListFilter{
		StartTime:   now.Add(-time.Hour),
		EndTime:     now,
		WalletScope: "team",
	}, 1)
	if !strings.Contains(whereTeam, "team_id IS NOT NULL AND team_id > 0") {
		t.Fatalf("expected team clause, got %s", whereTeam)
	}

	wherePersonal, _ := buildMediaActivityWhere(service.MediaActivityListFilter{
		StartTime:   now.Add(-time.Hour),
		EndTime:     now,
		WalletScope: "personal",
	}, 1)
	if !strings.Contains(wherePersonal, "(team_id IS NULL OR team_id <= 0)") {
		t.Fatalf("expected personal clause, got %s", wherePersonal)
	}
}

func TestMediaActivityInsertArgsIncludesMetaJSON(t *testing.T) {
	t.Parallel()

	inst := true
	args := mediaActivityInsertArgs(service.MediaActivityEntry{
		UserID:    42,
		Source:    service.MediaActivitySourceCLI,
		Operation: service.MediaActivityOpBGM,
		Model:     "suno-v4",
		Meta: &service.MediaActivityMeta{
			Instrumental:     &inst,
			DurationSec:      60,
			Style:            "cinematic",
			PersonalFallback: true,
		},
	})
	if len(args) != 22 {
		t.Fatalf("expected 22 insert args, got %d", len(args))
	}
	raw, ok := args[21].(string)
	if !ok {
		t.Fatalf("expected 22nd arg to be JSON string, got %T", args[21])
	}
	var parsed service.MediaActivityMeta
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("failed to unmarshal meta json %q: %v", raw, err)
	}
	if parsed.Instrumental == nil || !*parsed.Instrumental || parsed.DurationSec != 60 || parsed.Style != "cinematic" || !parsed.PersonalFallback {
		t.Fatalf("unexpected parsed meta: %+v", parsed)
	}
}

func TestHydrateUsageLogTeamWallets_RealMemberAndLegacyPrincipalFallback(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer func() { _ = db.Close() }()

	repo := &usageLogRepository{sql: db}
	logs := []service.UsageLog{
		{
			UserID:    42,
			APIKeyID:  101,
			RequestID: "req-member-team",
			User:      &service.User{ID: 42, Email: "alice@example.com"},
		},
		{
			UserID:    200,
			APIKeyID:  102,
			RequestID: "req-legacy-service-zero",
			User:      &service.User{ID: 200, Email: "team-principal-2@team.sub2api.invalid"},
		},
		{
			UserID:    42,
			APIKeyID:  101,
			RequestID: "req-personal",
			User:      &service.User{ID: 42, Email: "alice@example.com"},
		},
	}

	mock.ExpectQuery(`SELECT tua\.request_id, tua\.api_key_id, tua\.team_id, COALESCE\(t\.name, ''\)`).
		WillReturnRows(sqlmock.NewRows([]string{"request_id", "api_key_id", "team_id", "name"}).
			AddRow("req-member-team", int64(101), int64(2), "Core R&D"))
	mock.ExpectQuery(`SELECT twl\.ref_id, twl\.team_id, COALESCE\(t\.name, ''\)`).
		WillReturnRows(sqlmock.NewRows([]string{"ref_id", "team_id", "name"}))
	mock.ExpectQuery(`SELECT principal_user_id, id, COALESCE\(name, ''\)`).
		WillReturnRows(sqlmock.NewRows([]string{"principal_user_id", "id", "name"}).
			AddRow(int64(200), int64(2), "Core R&D"))

	if err := repo.hydrateUsageLogTeamWallets(context.Background(), logs); err != nil {
		t.Fatalf("hydrateUsageLogTeamWallets failed: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}

	if logs[0].WalletScope != "team" || logs[0].TeamID == nil || *logs[0].TeamID != 2 || logs[0].TeamName != "Core R&D" {
		t.Fatalf("expected member team log to resolve team metadata, got %+v", logs[0])
	}
	if logs[1].WalletScope != "team" || logs[1].TeamID == nil || *logs[1].TeamID != 2 || logs[1].TeamName != "Core R&D" {
		t.Fatalf("expected legacy principal log to fall back to teams table, got %+v", logs[1])
	}
	if logs[2].WalletScope != "personal" || logs[2].TeamID != nil || logs[2].TeamName != "" {
		t.Fatalf("expected personal log to stay personal, got %+v", logs[2])
	}
}

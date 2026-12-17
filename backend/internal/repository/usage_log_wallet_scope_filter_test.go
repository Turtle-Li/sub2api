//go:build unit

package repository

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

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

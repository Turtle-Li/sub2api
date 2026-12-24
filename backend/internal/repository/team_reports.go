package repository

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const teamReportConditions = ` team_id=$1 AND created_at >= $2 AND created_at < $3 AND ($4::boolean OR member_user_id=$5)`

const teamReportMetrics = `jsonb_build_object(
	'request_count',COUNT(*),'debited_amount',COALESCE(SUM(debited_amount),0),'total_cost',COALESCE(SUM(total_cost),0),
	'actual_cost',COALESCE(SUM(actual_cost),0),'input_tokens',COALESCE(SUM(input_tokens),0),'output_tokens',COALESCE(SUM(output_tokens),0),
	'cache_creation_tokens',COALESCE(SUM(cache_creation_tokens),0),'cache_read_tokens',COALESCE(SUM(cache_read_tokens),0),
	'image_count',COALESCE(SUM(image_count),0),'cache_hit_rate', SUM(cache_read_tokens::numeric) FILTER (WHERE billing_mode='token' AND image_count=0)
	/ NULLIF(SUM(input_tokens::numeric + cache_creation_tokens + cache_read_tokens) FILTER (WHERE billing_mode='token' AND image_count=0),0))`

func (r *TeamWorkspaceRepository) teamReportTransaction(ctx context.Context) (*sql.Tx, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `SET LOCAL statement_timeout='30s'`); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func (r *TeamWorkspaceRepository) Report(ctx context.Context, teamID, actor int64, filter service.TeamReportFilter) (json.RawMessage, error) {
	if err := filter.Validate(); err != nil {
		return nil, err
	}
	tx, err := r.teamReportTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := readTeamAccess(ctx, tx, teamID, actor, false, false)
	if err != nil {
		return nil, err
	}
	args := []any{teamID, filter.Start, filter.End, a.manager(), actor}
	var query string
	switch filter.View {
	case "overview":
		query = `SELECT ` + teamReportMetrics + ` FROM team_usage_attributions WHERE ` + teamReportConditions
	case "breakdown", "trend":
		var dimension string
		if filter.View == "trend" {
			dimension = `to_char(created_at AT TIME ZONE 'UTC','YYYY-MM-DD')`
		} else {
			switch filter.Dimension {
			case "member":
				dimension = `member_user_id::text`
			case "api_key":
				dimension = `NULLIF(api_key_id, 0)::text`
			case "project":
				dimension = `project_id::text`
			case "cost_center":
				dimension = `NULLIF(cost_center,'')`
			case "model":
				dimension = `NULLIF(model,'')`
			case "group":
				dimension = `group_id::text`
			default:
				return nil, service.ErrTeamInvalid
			}
		}
		order := `(metrics->>'debited_amount')::numeric DESC,key NULLS LAST`
		limit := `LIMIT 100`
		if filter.View == "trend" {
			order = `key`
			limit = ``
		}
		// Cast the selected aggregate in the outer ORDER BY using its alias;
		// in the grouped SELECT the aggregate expression must be selected first.
		query = `SELECT jsonb_build_object('items',COALESCE(jsonb_agg(metrics||jsonb_build_object('key',key) ORDER BY ` + order + `),'[]'::jsonb)) FROM (
			SELECT key,metrics FROM (SELECT ` + dimension + ` AS key,` + teamReportMetrics + ` AS metrics FROM team_usage_attributions WHERE ` + teamReportConditions + `
			GROUP BY 1) grouped ORDER BY ` + order + ` ` + limit + `) ranked`
	default:
		return nil, service.ErrTeamInvalid
	}
	var doc json.RawMessage
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&doc); err != nil {
		return nil, err
	}
	return doc, tx.Commit()
}

func teamCSVText(value string) string {
	trimmed := strings.TrimLeft(value, " \t\r\n")
	if (value != "" && strings.ContainsRune("\t\r\n", rune(value[0]))) ||
		(trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0]))) {
		return "'" + value
	}
	return value
}

func (r *TeamWorkspaceRepository) ExportReport(ctx context.Context, teamID, actor int64, filter service.TeamReportFilter, start func() io.Writer) error {
	if err := filter.Validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	tx, err := r.teamReportTransaction(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := readTeamAccess(ctx, tx, teamID, actor, false, false)
	if err != nil {
		return err
	}
	var acquired bool
	if err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('team-report-export:'||$1::bigint::text,0))`, teamID).Scan(&acquired); err != nil {
		return err
	}
	if !acquired {
		return infraerrors.Conflict("TEAM_EXPORT_BUSY", "An export for this team is already running")
	}
	args := []any{teamID, filter.Start, filter.End, a.manager(), actor}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM team_usage_attributions WHERE `+teamReportConditions+` LIMIT 50001) capped`, args...).Scan(&count); err != nil {
		return err
	}
	if count > 50000 {
		return infraerrors.BadRequest("TEAM_EXPORT_TOO_LARGE", "Select a narrower range (maximum 50000 rows)")
	}
	w := start()
	if _, err = io.WriteString(w, "\ufeff"); err != nil {
		return err
	}
	out := csv.NewWriter(w)
	if err = out.Write([]string{"id", "created_at", "request_id", "api_key_id", "member_user_id", "project_id", "project_code", "cost_center", "group_id", "platform",
		"model", "billing_mode", "input_tokens", "output_tokens", "cache_creation_tokens", "cache_read_tokens", "image_count", "total_cost", "actual_cost", "debited_amount"}); err != nil {
		return err
	}
	var cursorAt time.Time
	var cursorID int64
	for remaining := count; remaining > 0; {
		rows, err := tx.QueryContext(ctx, `SELECT created_at,id,request_id,COALESCE(NULLIF(api_key_id, 0)::text, ''),COALESCE(member_user_id::text,''),COALESCE(project_id::text,''),
			project_code,cost_center,COALESCE(group_id::text,''),platform,model,billing_mode,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,
			image_count,total_cost::text,actual_cost::text,debited_amount::text FROM team_usage_attributions WHERE `+teamReportConditions+`
			AND ($7::bigint=0 OR (created_at,id) < ($6::timestamptz,$7::bigint)) ORDER BY created_at DESC,id DESC LIMIT 500`,
			append(args, cursorAt, cursorID)...)
		if err != nil {
			return err
		}
		n := 0
		for rows.Next() {
			var req, key, member, project, projectCode, center, group, platform, model, mode, raw, actual, debit string
			var input, output, cacheCreate, cacheRead, images int64
			if err = rows.Scan(&cursorAt, &cursorID, &req, &key, &member, &project, &projectCode, &center, &group, &platform, &model, &mode,
				&input, &output, &cacheCreate, &cacheRead, &images, &raw, &actual, &debit); err != nil {
				_ = rows.Close()
				return err
			}
			if err = out.Write([]string{strconv.FormatInt(cursorID, 10), cursorAt.UTC().Format(time.RFC3339Nano), teamCSVText(req), key,
				member, project, teamCSVText(projectCode), teamCSVText(center), group, teamCSVText(platform), teamCSVText(model), teamCSVText(mode),
				strconv.FormatInt(input, 10), strconv.FormatInt(output, 10), strconv.FormatInt(cacheCreate, 10), strconv.FormatInt(cacheRead, 10), strconv.FormatInt(images, 10), raw, actual, debit}); err != nil {
				_ = rows.Close()
				return err
			}
			n++
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("team export lost its report snapshot")
		}
		remaining -= n
		out.Flush()
		if err = out.Error(); err != nil {
			return err
		}
	}
	out.Flush()
	if err = out.Error(); err != nil {
		return err
	}
	return tx.Commit()
}

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type mediaActivityRepository struct {
	db           *sql.DB
	reviewCursor atomic.Pointer[mediaActivityReviewCursor]
}

type mediaActivityReviewCursor struct {
	operation int16
	createdAt time.Time
	id        int64
}

func NewMediaActivityRepository(db *sql.DB) service.MediaActivityRepository {
	if db == nil {
		return nil
	}
	return &mediaActivityRepository{db: db}
}

func mediaActivityInsertArgs(e service.MediaActivityEntry) []any {
	var teamID sql.NullInt64
	if e.TeamID != nil && *e.TeamID > 0 {
		teamID = sql.NullInt64{Int64: *e.TeamID, Valid: true}
	}
	var finishedAt sql.NullTime
	if e.FinishedAt != nil && !e.FinishedAt.IsZero() {
		finishedAt = sql.NullTime{Time: e.FinishedAt.UTC(), Valid: true}
	}
	var holdAmt sql.NullFloat64
	if e.HoldAmount != nil {
		holdAmt = sql.NullFloat64{Float64: *e.HoldAmount, Valid: true}
	}
	var chargedAmt sql.NullFloat64
	if e.ChargedAmount != nil {
		chargedAmt = sql.NullFloat64{Float64: *e.ChargedAmount, Valid: true}
	}
	created := e.CreatedAt.UTC()
	if created.IsZero() {
		created = time.Now().UTC()
	}
	updated := e.UpdatedAt.UTC()
	if updated.IsZero() {
		updated = created
	}
	repeat := e.RepeatCount
	if repeat <= 0 {
		repeat = 1
	}
	metaJSON := "{}"
	if e.Meta != nil && !e.Meta.IsEmpty() {
		if b, err := json.Marshal(e.Meta); err == nil && len(b) > 0 {
			metaJSON = string(b)
		}
	}
	return []any{
		created, updated, finishedAt, e.UserID, teamID,
		e.Source, e.Operation, e.GrantID, e.OperationID, e.ResourceID,
		e.Model, e.Status, e.HTTPStatus, e.ErrorCode, e.ErrorDetail,
		holdAmt, chargedAmt, e.Currency, e.RefundState, e.DurationMs, repeat, metaJSON,
	}
}

func (r *mediaActivityRepository) InsertBatch(ctx context.Context, entries []service.MediaActivityEntry) error {
	if r == nil || r.db == nil || len(entries) == 0 {
		return nil
	}
	const cols = 22
	const insertHeader = `INSERT INTO media_activity_logs (
		created_at, updated_at, finished_at, user_id, team_id,
		source, operation, grant_id, operation_id, resource_id,
		model, status, http_status, error_code, error_detail,
		hold_amount, charged_amount, currency, refund_state, duration_ms, repeat_count, meta
	) VALUES `

	var sb strings.Builder
	_, _ = sb.WriteString(insertHeader)

	args := make([]any, 0, len(entries)*cols)
	for i, e := range entries {
		if i > 0 {
			_ = sb.WriteByte(',')
		}
		base := i * cols
		_ = sb.WriteByte('(')
		for c := 1; c <= cols; c++ {
			if c > 1 {
				_ = sb.WriteByte(',')
			}
			_ = sb.WriteByte('$')
			_, _ = sb.WriteString(strconv.Itoa(base + c))
		}
		_ = sb.WriteByte(')')
		args = append(args, mediaActivityInsertArgs(e)...)
	}
	if _, err := r.db.ExecContext(ctx, sb.String(), args...); err == nil {
		return nil
	} else if len(entries) == 1 || ctx.Err() != nil {
		return err
	} else {
		// Isolate poison rows so one malformed entry never drops the whole batch.
		slog.Warn("media_activity_batch_insert_fallback_single_row", "rows", len(entries), "error", err)
	}

	const singleInsert = insertHeader + `($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`
	var lastErr error
	for _, e := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, rowErr := r.db.ExecContext(ctx, singleInsert, mediaActivityInsertArgs(e)...); rowErr != nil {
			lastErr = rowErr
			slog.Warn("media_activity_single_row_insert_failed", "user_id", e.UserID, "op", e.Operation, "error", rowErr)
		}
	}
	return lastErr
}

const mediaActivitySafeDurationExpr = `CASE WHEN $9 > 0 THEN $9 ELSE LEAST(2147483647, GREATEST(duration_ms, (EXTRACT(EPOCH FROM ($8 - created_at)) * 1000)::BIGINT))::INT END`

// Lock and return the prior bucket in the same statement. A replay after
// reconciliation no longer matches, so it cannot reverse a review twice.
func mediaActivityTerminalQuery(predicate, operationExpr string) string {
	return mediaActivityTransitionQuery(predicate+` AND (status IN (1,4) OR (status=5 AND $1::smallint IN (2,3)))`, operationExpr, `status=old_status`)
}

func mediaActivityTransitionQuery(predicate, operationExpr, statusGuard string) string {
	return `WITH prior AS (SELECT id AS old_id,created_at AS old_created,operation AS old_operation,status AS old_status,
 error_code AS old_code,COALESCE(charged_amount,0)::double precision AS old_charge,duration_ms AS old_duration
 FROM media_activity_logs WHERE ` + predicate + ` FOR UPDATE)
 UPDATE media_activity_logs SET status=$1, operation=` + operationExpr + `,
 http_status=CASE WHEN $2>0 THEN $2 ELSE http_status END,
 error_code=CASE WHEN old_status=5 OR $3<>'' THEN $3 ELSE error_code END,
 error_detail=CASE WHEN old_status=5 OR $4<>'' THEN $4 ELSE error_detail END,
 charged_amount=COALESCE($5,charged_amount),currency=CASE WHEN $6<>'' THEN $6 ELSE currency END,
 refund_state=$7,finished_at=$8,duration_ms=` + mediaActivitySafeDurationExpr + `,updated_at=NOW()
 FROM prior WHERE id=old_id AND created_at=old_created AND ` + statusGuard + `
 RETURNING source,operation,status,error_code,COALESCE(charged_amount,0)::double precision,duration_ms,created_at,
 old_status,old_code,old_charge,old_duration,repeat_count,old_operation`
}

func scanMediaActivityTransition(rows *sql.Rows, fallbackTime time.Time, deltas []service.MediaActivityHourlyDelta) ([]service.MediaActivityHourlyDelta, int, error) {
	defer func() { _ = rows.Close() }()
	matched := 0
	for rows.Next() {
		var src, op, st, oldStatus, oldOperation int16
		var oldCode string
		var oldCharge float64
		var oldDuration, repeat int64
		var errCode string
		var charged float64
		var durMs int32
		var createdAt time.Time
		if err := rows.Scan(&src, &op, &st, &errCode, &charged, &durMs, &createdAt, &oldStatus, &oldCode, &oldCharge, &oldDuration, &repeat, &oldOperation); err != nil {
			return deltas, matched, err
		}
		matched++
		ts := fallbackTime
		if !createdAt.IsZero() {
			ts = createdAt.UTC()
		}
		if oldStatus == service.MediaActivityStatusReview {
			deltas = append(deltas, service.MediaActivityHourlyDelta{BucketHour: ts.Truncate(time.Hour), Source: src, Operation: oldOperation, Status: oldStatus, ErrorCode: oldCode, RequestCount: -1, RepeatSum: -repeat, ChargedSum: -oldCharge, DurationMsSum: -max(0, oldDuration)})
		}
		deltas = append(deltas, service.MediaActivityHourlyDelta{
			BucketHour:    ts.Truncate(time.Hour),
			Source:        src,
			Operation:     op,
			Status:        st,
			ErrorCode:     errCode,
			RequestCount:  1,
			RepeatSum:     repeat,
			ChargedSum:    charged,
			DurationMsSum: max(0, int64(durMs)),
		})
	}
	return deltas, matched, rows.Err()
}

func (r *mediaActivityRepository) UpdateTerminalBatch(ctx context.Context, updates []service.MediaActivityTerminalUpdate) ([]service.MediaActivityHourlyDelta, error) {
	if r == nil || r.db == nil || len(updates) == 0 {
		return nil, nil
	}
	deltas := make([]service.MediaActivityHourlyDelta, 0, len(updates))
	var lastErr error

	for _, u := range updates {
		if ctx.Err() != nil {
			return deltas, ctx.Err()
		}
		since := u.CreatedHint.UTC()
		if since.IsZero() {
			since = time.Now().UTC().Add(-24 * time.Hour)
		} else {
			since = since.Add(-15 * time.Minute)
		}
		finished := u.FinishedAt.UTC()
		if finished.IsZero() {
			finished = time.Now().UTC()
		}
		fallbackBucketTime := finished
		if !u.CreatedHint.IsZero() {
			fallbackBucketTime = u.CreatedHint.UTC()
		}
		var charged sql.NullFloat64
		if u.ChargedAmount != nil {
			charged = sql.NullFloat64{Float64: *u.ChargedAmount, Valid: true}
		}

		matched := 0
		if u.OperationID != "" {
			rows, err := r.db.QueryContext(ctx, mediaActivityTerminalQuery(`operation_id=$10
				  AND ($13::smallint<>7 OR operation IN (7, 2))
				  AND ($12::bigint = 0 OR user_id=$12)
				  AND created_at >= $11`, `CASE WHEN $13::smallint=7 THEN 7 ELSE operation END`),
				u.Status, u.HTTPStatus, u.ErrorCode, u.ErrorDetail,
				charged, u.Currency, u.RefundState, finished, u.DurationMs,
				u.OperationID, since, u.UserID, u.Operation)
			if err != nil {
				lastErr = err
				slog.Warn("media_activity_terminal_update_op_failed", "operation_id", u.OperationID, "error", err)
				continue
			}
			var scanErr error
			deltas, matched, scanErr = scanMediaActivityTransition(rows, fallbackBucketTime, deltas)
			if scanErr != nil {
				lastErr = scanErr
				continue
			}
		}
		if matched == 0 && u.ResourceID != "" {
			rows, err := r.db.QueryContext(ctx, mediaActivityTerminalQuery(`resource_id=$10
				  AND (operation=$11 OR ($11::smallint=7 AND operation IN (7, 2)))
				  AND ($13::bigint = 0 OR user_id=$13)
				  AND created_at >= $12`, `$11`),
				u.Status, u.HTTPStatus, u.ErrorCode, u.ErrorDetail,
				charged, u.Currency, u.RefundState, finished, u.DurationMs,
				u.ResourceID, u.Operation, since, u.UserID)
			if err != nil {
				lastErr = err
				slog.Warn("media_activity_terminal_update_res_failed", "resource_id", u.ResourceID, "error", err)
				continue
			}
			var scanErr error
			deltas, _, scanErr = scanMediaActivityTransition(rows, fallbackBucketTime, deltas)
			if scanErr != nil {
				lastErr = scanErr
				continue
			}
		}
	}
	return deltas, lastErr
}

func (r *mediaActivityRepository) UpsertHourlyBatch(ctx context.Context, deltas []service.MediaActivityHourlyDelta) error {
	if r == nil || r.db == nil || len(deltas) == 0 {
		return nil
	}
	return upsertMediaActivityHourly(ctx, r.db, deltas)
}

func upsertMediaActivityHourly(ctx context.Context, db sqlExecutor, deltas []service.MediaActivityHourlyDelta) error {
	const cols = 9
	var sb strings.Builder
	_, _ = sb.WriteString(`INSERT INTO media_activity_hourly (
		bucket_hour, source, operation, status, error_code,
		request_count, repeat_sum, charged_sum, duration_ms_sum
	) VALUES `)

	args := make([]any, 0, len(deltas)*cols)
	for i, d := range deltas {
		if i > 0 {
			_ = sb.WriteByte(',')
		}
		base := i * cols
		_ = sb.WriteByte('(')
		for c := 1; c <= cols; c++ {
			if c > 1 {
				_ = sb.WriteByte(',')
			}
			_ = sb.WriteByte('$')
			_, _ = sb.WriteString(strconv.Itoa(base + c))
		}
		_ = sb.WriteByte(')')
		args = append(args,
			d.BucketHour.UTC().Truncate(time.Hour),
			d.Source, d.Operation, d.Status, d.ErrorCode,
			d.RequestCount, d.RepeatSum, d.ChargedSum, d.DurationMsSum,
		)
	}
	_, _ = sb.WriteString(` ON CONFLICT (bucket_hour, source, operation, status, error_code) DO UPDATE SET
		request_count = media_activity_hourly.request_count + EXCLUDED.request_count,
		repeat_sum = media_activity_hourly.repeat_sum + EXCLUDED.repeat_sum,
		charged_sum = media_activity_hourly.charged_sum + EXCLUDED.charged_sum,
		duration_ms_sum = media_activity_hourly.duration_ms_sum + EXCLUDED.duration_ms_sum,
		updated_at = NOW()`)

	_, err := db.ExecContext(ctx, sb.String(), args...)
	return err
}

func (r *mediaActivityRepository) beginReadOnlyTx(ctx context.Context) (*sql.Tx, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL statement_timeout = '2000ms'`); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func buildMediaActivityWhere(filter service.MediaActivityListFilter, startIdx int) (string, []any) {
	return buildMediaActivityWhereBounds(filter, startIdx, false, "")
}

func buildMediaActivityWhereBounds(
	filter service.MediaActivityListFilter,
	startIdx int,
	endExclusive bool,
	statusOverrideSQL string,
) (string, []any) {
	endOp := "<="
	if endExclusive {
		endOp = "<"
	}
	clauses := []string{
		fmt.Sprintf("created_at >= $%d", startIdx),
		fmt.Sprintf("created_at %s $%d", endOp, startIdx+1),
	}
	args := []any{filter.StartTime.UTC(), filter.EndTime.UTC()}
	next := startIdx + 2

	if filter.UserID != nil && *filter.UserID > 0 {
		clauses = append(clauses, fmt.Sprintf("user_id = $%d", next))
		args = append(args, *filter.UserID)
		next++
	}
	if filter.TeamID != nil && *filter.TeamID > 0 {
		clauses = append(clauses, fmt.Sprintf("team_id = $%d", next))
		args = append(args, *filter.TeamID)
		next++
	}
	switch strings.ToLower(strings.TrimSpace(filter.WalletScope)) {
	case "team":
		clauses = append(clauses, "team_id IS NOT NULL AND team_id > 0")
	case "personal":
		clauses = append(clauses, "(team_id IS NULL OR team_id <= 0)")
	}
	if filter.Source != nil && *filter.Source > 0 {
		clauses = append(clauses, fmt.Sprintf("source = $%d", next))
		args = append(args, *filter.Source)
		next++
	}
	if filter.Operation != nil && *filter.Operation > 0 {
		clauses = append(clauses, fmt.Sprintf("operation = $%d", next))
		args = append(args, *filter.Operation)
		next++
	}
	if statusOverrideSQL != "" {
		clauses = append(clauses, statusOverrideSQL)
	} else if filter.FailuresOnly {
		clauses = append(clauses, "status IN (3, 4, 5)")
	} else if filter.Status != nil && *filter.Status > 0 {
		clauses = append(clauses, fmt.Sprintf("status = $%d", next))
		args = append(args, *filter.Status)
		next++
	}
	if code := strings.TrimSpace(filter.ErrorCode); code != "" {
		clauses = append(clauses, fmt.Sprintf("error_code = $%d", next))
		args = append(args, code)
		next++
	}
	if gid := strings.TrimSpace(filter.GrantID); gid != "" {
		clauses = append(clauses, fmt.Sprintf("grant_id = $%d", next))
		args = append(args, gid)
		next++
	}
	if rid := strings.TrimSpace(filter.ResourceID); rid != "" {
		clauses = append(clauses, fmt.Sprintf("resource_id = $%d", next))
		args = append(args, rid)
		next++
	}
	if filter.Cursor != nil {
		clauses = append(clauses, fmt.Sprintf("(created_at, id) < ($%d, $%d)", next, next+1))
		args = append(args, filter.Cursor.CreatedAt.UTC(), filter.Cursor.ID)
	}
	return strings.Join(clauses, " AND "), args
}

func (r *mediaActivityRepository) List(ctx context.Context, filter service.MediaActivityListFilter) (*service.MediaActivityListResult, error) {
	if r == nil || r.db == nil {
		return &service.MediaActivityListResult{Items: []service.MediaActivityEntry{}}, nil
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}

	tx, err := r.beginReadOnlyTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	where, args := buildMediaActivityWhere(filter, 1)
	args = append(args, limit+1)
	query := fmt.Sprintf(`SELECT
		id, created_at, updated_at, finished_at, user_id, team_id,
		source, operation, grant_id, operation_id, resource_id,
		model, status, http_status, error_code, error_detail,
		hold_amount, charged_amount, currency, refund_state, duration_ms, repeat_count,
		COALESCE(meta, '{}'::jsonb)
	FROM media_activity_logs
	WHERE %s
	ORDER BY created_at DESC, id DESC
	LIMIT $%d`, where, len(args))

	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.MediaActivityEntry, 0, limit+1)
	for rows.Next() {
		entry, err := scanMediaActivityRow(rows, filter.AdminView)
		if err != nil {
			return nil, err
		}
		items = append(items, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}

	if len(items) > 0 {
		r.hydrateDisplayMetadata(ctx, tx, items, filter.AdminView, false)
	}

	res := &service.MediaActivityListResult{
		Items:   items,
		HasMore: hasMore,
	}
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		res.NextCursor = service.EncodeMediaActivityCursor(last.CreatedAt, last.ID)
	}
	return res, nil
}

func (r *mediaActivityRepository) hydrateDisplayMetadata(ctx context.Context, tx *sql.Tx, items []service.MediaActivityEntry, adminView, detail bool) {
	grantSet := make(map[string]struct{})
	grantIDs := make([]string, 0)
	userSet := make(map[int64]struct{})
	userIDs := make([]int64, 0)
	teamSet := make(map[int64]struct{})
	teamIDs := make([]int64, 0)

	for _, it := range items {
		if it.GrantID != "" {
			if _, ok := grantSet[it.GrantID]; !ok {
				grantSet[it.GrantID] = struct{}{}
				grantIDs = append(grantIDs, it.GrantID)
			}
		}
		if it.TeamID != nil && *it.TeamID > 0 {
			if _, ok := teamSet[*it.TeamID]; !ok {
				teamSet[*it.TeamID] = struct{}{}
				teamIDs = append(teamIDs, *it.TeamID)
			}
		}
		if adminView && it.UserID > 0 {
			if _, ok := userSet[it.UserID]; !ok {
				userSet[it.UserID] = struct{}{}
				userIDs = append(userIDs, it.UserID)
			}
		}
	}

	if len(teamIDs) > 0 {
		teamNames := make(map[int64]string, len(teamIDs))
		rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(name, '') FROM teams WHERE id = ANY($1)`, pq.Array(teamIDs))
		if err == nil {
			for rows.Next() {
				var id int64
				var name string
				if rows.Scan(&id, &name) == nil && strings.TrimSpace(name) != "" {
					teamNames[id] = strings.TrimSpace(name)
				}
			}
			_ = rows.Close()
		}
		for i := range items {
			if items[i].TeamID != nil {
				if name, ok := teamNames[*items[i].TeamID]; ok {
					items[i].TeamName = name
				}
			}
		}
	}

	if len(grantIDs) > 0 {
		grantNames := make(map[string]string, len(grantIDs))
		rows, err := tx.QueryContext(ctx, `SELECT id, device_name FROM cli_oauth_grants WHERE id = ANY($1)`, pq.Array(grantIDs))
		if err == nil {
			for rows.Next() {
				var id, name string
				if rows.Scan(&id, &name) == nil {
					grantNames[id] = name
				}
			}
			_ = rows.Close()
		}
		for i := range items {
			if name, ok := grantNames[items[i].GrantID]; ok {
				items[i].DeviceName = name
			}
		}
	}

	if adminView && len(userIDs) > 0 {
		type userInfo struct{ email, username string }
		users := make(map[int64]userInfo, len(userIDs))
		rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(email,''), COALESCE(username,'') FROM users WHERE id = ANY($1)`, pq.Array(userIDs))
		if err == nil {
			for rows.Next() {
				var id int64
				var email, username string
				if rows.Scan(&id, &email, &username) == nil {
					users[id] = userInfo{email: email, username: username}
				}
			}
			_ = rows.Close()
		}
		for i := range items {
			if info, ok := users[items[i].UserID]; ok {
				items[i].UserEmail = info.email
				items[i].Username = info.username
			}
		}
	}

	r.hydrateMissingMediaSpecs(ctx, tx, items)
	for i := range items {
		items[i].NormalizeVideoOperation()
	}
	if adminView {
		hydrateDigitalHumanActivity(ctx, tx, items, detail)
	}

	if !adminView {
		// Enforce strict end-user field allowlist AFTER hydrating TeamName & DeviceName
		// so device lookup uses the full GrantID while internal ops identifiers never leak.
		for i := range items {
			items[i].ErrorDetail = ""
			items[i].DigitalHumanDispatch = nil
			items[i].ErrorCode = ""
			items[i].HTTPStatus = 0
			items[i].OperationID = ""
			items[i].GrantID = ""
			items[i].TeamID = nil
		}
	}
}

var mediaActivityUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (r *mediaActivityRepository) hydrateMissingMediaSpecs(ctx context.Context, tx *sql.Tx, items []service.MediaActivityEntry) {
	videoIDSet := make(map[string]struct{})
	videoIDs := make([]string, 0)
	imageIDSet := make(map[string]struct{})
	imageIDs := make([]string, 0)
	bgmIDSet := make(map[string]struct{})
	bgmIDs := make([]string, 0)
	voicePublicIDSet := make(map[string]struct{})
	voicePublicIDs := make([]string, 0)
	voiceOpIDSet := make(map[string]struct{})
	voiceOpIDs := make([]string, 0)

	for _, it := range items {
		rid := strings.TrimSpace(it.ResourceID)
		if rid == "" && it.Operation != service.MediaActivityOpVoiceEnroll {
			continue
		}
		switch it.Operation {
		case service.MediaActivityOpVideo, service.MediaActivityOpDigitalHuman:
			needsModel := strings.TrimSpace(it.Model) == ""
			needsMeta := it.Meta == nil || it.Meta.DurationSec <= 0 || strings.TrimSpace(it.Meta.Resolution) == ""
			if (needsModel || needsMeta) && mediaActivityUUIDPattern.MatchString(rid) {
				if _, ok := videoIDSet[rid]; !ok {
					videoIDSet[rid] = struct{}{}
					videoIDs = append(videoIDs, rid)
				}
			}
		case service.MediaActivityOpImage:
			needsModel := strings.TrimSpace(it.Model) == ""
			needsMeta := it.Meta == nil || strings.TrimSpace(it.Meta.Resolution) == "" || it.Meta.ImageCount <= 0
			if needsModel || needsMeta {
				if _, ok := imageIDSet[rid]; !ok {
					imageIDSet[rid] = struct{}{}
					imageIDs = append(imageIDs, rid)
				}
			}
		case service.MediaActivityOpBGM:
			needsBilling := it.ChargedAmount == nil || it.HoldAmount == nil || strings.TrimSpace(it.Currency) == ""
			if needsBilling && mediaActivityUUIDPattern.MatchString(rid) {
				if _, ok := bgmIDSet[rid]; !ok {
					bgmIDSet[rid] = struct{}{}
					bgmIDs = append(bgmIDs, rid)
				}
			}
		case service.MediaActivityOpVoiceEnroll:
			needsModelOrName := strings.TrimSpace(it.Model) == "" || it.Meta == nil || strings.TrimSpace(it.Meta.VoiceName) == ""
			needsBilling := it.ChargedAmount == nil || strings.TrimSpace(it.Currency) == ""
			if rid != "" && (needsModelOrName || needsBilling) {
				if _, ok := voicePublicIDSet[rid]; !ok {
					voicePublicIDSet[rid] = struct{}{}
					voicePublicIDs = append(voicePublicIDs, rid)
				}
			}
			if needsBilling {
				if opID := strings.TrimSpace(it.OperationID); opID != "" {
					if _, ok := voiceOpIDSet[opID]; !ok {
						voiceOpIDSet[opID] = struct{}{}
						voiceOpIDs = append(voiceOpIDs, opID)
					}
				}
			}
		}
	}

	if len(videoIDs) > 0 {
		type videoSpecKey struct {
			userID int64
			id     string
		}
		type videoSpec struct {
			model        string
			seconds      int
			size         string
			materialMode string
			videoMode    string
			refCount     int
		}
		specs := make(map[videoSpecKey]videoSpec, len(videoIDs))
		rows, err := tx.QueryContext(ctx, `SELECT
			user_id, id::text, COALESCE(model,''), seconds, COALESCE(size,''),
			COALESCE(parameters->>'material_mode',''),
			COALESCE(parameters->>'video_mode',''),
			COALESCE(NULLIF(parameters->>'reference_count','')::int, 0)
			FROM video_studio_jobs
			WHERE id = ANY($1::uuid[])`, pq.Array(videoIDs))
		if err == nil {
			for rows.Next() {
				var uid int64
				var id, model, size, matMode, vidMode string
				var secs, refCnt int
				if rows.Scan(&uid, &id, &model, &secs, &size, &matMode, &vidMode, &refCnt) == nil {
					specs[videoSpecKey{userID: uid, id: id}] = videoSpec{
						model:        strings.TrimSpace(model),
						seconds:      secs,
						size:         strings.TrimSpace(size),
						materialMode: strings.TrimSpace(matMode),
						videoMode:    strings.TrimSpace(vidMode),
						refCount:     refCnt,
					}
				}
			}
			_ = rows.Close()
		}
		for i := range items {
			if items[i].Operation != service.MediaActivityOpVideo && items[i].Operation != service.MediaActivityOpDigitalHuman {
				continue
			}
			spec, ok := specs[videoSpecKey{userID: items[i].UserID, id: strings.TrimSpace(items[i].ResourceID)}]
			if !ok {
				continue
			}
			if strings.TrimSpace(items[i].Model) == "" && spec.model != "" {
				items[i].Model = spec.model
			}
			if items[i].Meta == nil {
				items[i].Meta = &service.MediaActivityMeta{}
			}
			if items[i].Meta.DurationSec <= 0 && spec.seconds > 0 {
				items[i].Meta.DurationSec = spec.seconds
			}
			if strings.TrimSpace(items[i].Meta.Resolution) == "" && spec.size != "" {
				items[i].Meta.Resolution = spec.size
			}
			if strings.TrimSpace(items[i].Meta.Mode) == "" {
				switch {
				case spec.videoMode == "extend" || spec.videoMode == "edit":
					items[i].Meta.Mode = spec.videoMode
				case spec.materialMode == "frames":
					items[i].Meta.Mode = "first_last_frame"
					items[i].Meta.HasReferenceImage = true
				case spec.materialMode == "references" || spec.refCount > 0:
					items[i].Meta.Mode = "image_to_video"
					items[i].Meta.HasReferenceImage = true
				case spec.materialMode == "text":
					items[i].Meta.Mode = "text_to_video"
				}
			}
			if items[i].Meta.IsEmpty() {
				items[i].Meta = nil
			}
		}
	}

	if len(imageIDs) > 0 {
		type imageSpecKey struct {
			userID  int64
			batchID string
		}
		type imageSpec struct {
			model     string
			imageSize string
			itemCount int
		}
		specs := make(map[imageSpecKey]imageSpec, len(imageIDs))
		rows, err := tx.QueryContext(ctx, `SELECT
			user_id, batch_id, COALESCE(model,''), COALESCE(image_size,''), item_count
			FROM batch_image_jobs
			WHERE batch_id = ANY($1)`, pq.Array(imageIDs))
		if err == nil {
			for rows.Next() {
				var uid int64
				var bid, model, size string
				var cnt int
				if rows.Scan(&uid, &bid, &model, &size, &cnt) == nil {
					specs[imageSpecKey{userID: uid, batchID: bid}] = imageSpec{
						model:     strings.TrimSpace(model),
						imageSize: strings.TrimSpace(size),
						itemCount: cnt,
					}
				}
			}
			_ = rows.Close()
		}
		for i := range items {
			if items[i].Operation != service.MediaActivityOpImage {
				continue
			}
			spec, ok := specs[imageSpecKey{userID: items[i].UserID, batchID: strings.TrimSpace(items[i].ResourceID)}]
			if !ok {
				continue
			}
			if strings.TrimSpace(items[i].Model) == "" && spec.model != "" {
				items[i].Model = spec.model
			}
			if items[i].Meta == nil {
				items[i].Meta = &service.MediaActivityMeta{}
			}
			if strings.TrimSpace(items[i].Meta.Resolution) == "" && spec.imageSize != "" {
				items[i].Meta.Resolution = spec.imageSize
			}
			if items[i].Meta.ImageCount <= 0 && spec.itemCount > 0 {
				items[i].Meta.ImageCount = spec.itemCount
			}
			if items[i].Meta.IsEmpty() {
				items[i].Meta = nil
			}
		}
	}

	if len(bgmIDs) > 0 {
		type bgmBillingKey struct {
			userID  int64
			assetID string
		}
		type bgmBillingSpec struct {
			state        string
			holdAmount   float64
			actualAmount float64
			currency     string
		}
		specs := make(map[bgmBillingKey]bgmBillingSpec, len(bgmIDs))
		rows, err := tx.QueryContext(ctx, `SELECT
			user_id, asset_id::text, COALESCE(state,''),
			COALESCE(hold_amount, 0)::double precision,
			COALESCE(actual_amount, 0)::double precision,
			COALESCE(currency, '')
			FROM canvas_bgm_jobs
			WHERE asset_id = ANY($1::uuid[])`, pq.Array(bgmIDs))
		if err == nil {
			for rows.Next() {
				var uid int64
				var assetID, state, currency string
				var holdAmt, actualAmt float64
				if rows.Scan(&uid, &assetID, &state, &holdAmt, &actualAmt, &currency) == nil {
					specs[bgmBillingKey{userID: uid, assetID: assetID}] = bgmBillingSpec{
						state:        strings.TrimSpace(state),
						holdAmount:   holdAmt,
						actualAmount: actualAmt,
						currency:     strings.TrimSpace(currency),
					}
				}
			}
			_ = rows.Close()
		}
		for i := range items {
			if items[i].Operation != service.MediaActivityOpBGM {
				continue
			}
			spec, ok := specs[bgmBillingKey{userID: items[i].UserID, assetID: strings.TrimSpace(items[i].ResourceID)}]
			if !ok {
				continue
			}
			if items[i].HoldAmount == nil && spec.holdAmount > 0 {
				hold := spec.holdAmount
				items[i].HoldAmount = &hold
			}
			if items[i].ChargedAmount == nil {
				switch spec.state {
				case "completed":
					actual := spec.actualAmount
					items[i].ChargedAmount = &actual
				case "failed":
					zero := 0.0
					items[i].ChargedAmount = &zero
				}
			}
			if strings.TrimSpace(items[i].Currency) == "" && spec.currency != "" {
				items[i].Currency = spec.currency
			}
		}
	}

	if len(voicePublicIDs) > 0 || len(voiceOpIDs) > 0 {
		type voiceEnrollSpec struct {
			ownerUserID     int64
			createdByUserID int64
			model           string
			voiceName       string
			operationID     string
			status          string
		}
		voiceSpecs := make(map[string]voiceEnrollSpec, len(voicePublicIDs))
		if len(voicePublicIDs) > 0 {
			rows, err := tx.QueryContext(ctx, `SELECT
				public_id, user_id, COALESCE(created_by_user_id, user_id),
				COALESCE(target_model, ''), COALESCE(preferred_name, ''),
				COALESCE(enrollment_operation_id, ''), COALESCE(status, '')
				FROM user_custom_voices
				WHERE public_id = ANY($1)`, pq.Array(voicePublicIDs))
			if err == nil {
				for rows.Next() {
					var pubID, model, name, opID, status string
					var ownerUID, actorUID int64
					if rows.Scan(&pubID, &ownerUID, &actorUID, &model, &name, &opID, &status) == nil {
						voiceSpecs[strings.TrimSpace(pubID)] = voiceEnrollSpec{
							ownerUserID:     ownerUID,
							createdByUserID: actorUID,
							model:           strings.TrimSpace(model),
							voiceName:       strings.TrimSpace(name),
							operationID:     strings.TrimSpace(opID),
							status:          strings.TrimSpace(status),
						}
					}
				}
				_ = rows.Close()
			}
		}

		matchedSpecs := make(map[int]voiceEnrollSpec)
		for i := range items {
			if items[i].Operation != service.MediaActivityOpVoiceEnroll {
				continue
			}
			spec, ok := voiceSpecs[strings.TrimSpace(items[i].ResourceID)]
			if !ok {
				continue
			}
			// Enforce strict tenant isolation: allow owner (personal) or creator (team member).
			if spec.ownerUserID != items[i].UserID && spec.createdByUserID != items[i].UserID {
				continue
			}
			matchedSpecs[i] = spec
			if strings.TrimSpace(items[i].Model) == "" && spec.model != "" {
				items[i].Model = spec.model
			}
			if spec.voiceName != "" {
				if items[i].Meta == nil {
					items[i].Meta = &service.MediaActivityMeta{}
				}
				if strings.TrimSpace(items[i].Meta.VoiceName) == "" {
					items[i].Meta.VoiceName = spec.voiceName
					items[i].Meta.CustomVoice = true
				}
			}
			needsBilling := items[i].ChargedAmount == nil || strings.TrimSpace(items[i].Currency) == ""
			if needsBilling && spec.operationID != "" {
				if _, exists := voiceOpIDSet[spec.operationID]; !exists {
					voiceOpIDSet[spec.operationID] = struct{}{}
					voiceOpIDs = append(voiceOpIDs, spec.operationID)
				}
			}
		}

		if len(voiceOpIDs) > 0 {
			type voiceUsageRow struct {
				userID   int64
				amount   float64
				currency string
			}
			usageByOp := make(map[string][]voiceUsageRow, len(voiceOpIDs))
			rows, err := tx.QueryContext(ctx, `SELECT
				request_id, user_id, COALESCE(actual_cost, 0)::double precision, COALESCE(currency, '')
				FROM usage_logs
				WHERE request_id = ANY($1)
				  AND model = 'voice_enrollment'`, pq.Array(voiceOpIDs))
			if err == nil {
				for rows.Next() {
					var reqID, cur string
					var uid int64
					var amt float64
					if rows.Scan(&reqID, &uid, &amt, &cur) == nil {
						key := strings.TrimSpace(reqID)
						usageByOp[key] = append(usageByOp[key], voiceUsageRow{
							userID:   uid,
							amount:   amt,
							currency: strings.TrimSpace(cur),
						})
					}
				}
				_ = rows.Close()
			}
			for i := range items {
				if items[i].Operation != service.MediaActivityOpVoiceEnroll {
					continue
				}
				if items[i].ChargedAmount != nil && strings.TrimSpace(items[i].Currency) != "" {
					continue
				}
				opID := strings.TrimSpace(items[i].OperationID)
				spec, hasSpec := matchedSpecs[i]
				if opID == "" && hasSpec {
					opID = spec.operationID
				}
				if opID == "" {
					continue
				}
				candidates := usageByOp[opID]
				for _, u := range candidates {
					// Match the calling user or the verified owning principal of this voice.
					if u.userID != items[i].UserID && (!hasSpec || u.userID != spec.ownerUserID) {
						continue
					}
					if items[i].ChargedAmount == nil {
						charged := u.amount
						items[i].ChargedAmount = &charged
					}
					if strings.TrimSpace(items[i].Currency) == "" && u.currency != "" {
						items[i].Currency = u.currency
					}
					break
				}
			}
		}
	}
}

const (
	mediaActivityRollupMinSpan = 24*time.Hour + time.Minute
	mediaActivityTopErrorLimit = 8
	mediaActivitySubErrorLimit = 32
)

type mediaActivityStatsAcc struct {
	byOp        map[int16]*service.MediaActivityOpBreakdown
	errorCounts map[string]int64
	totalReq    int64
	succeeded   int64
	failed      int64
	inProgress  int64
	review      int64
	totalCharge float64
	totalDurMs  int64
}

func newMediaActivityStatsAcc() *mediaActivityStatsAcc {
	return &mediaActivityStatsAcc{
		byOp:        make(map[int16]*service.MediaActivityOpBreakdown),
		errorCounts: make(map[string]int64),
	}
}

func (a *mediaActivityStatsAcc) addOp(op int16, tot, succ, fail, inProg, rev int64, charged float64, dur int64) {
	a.totalReq += tot
	a.succeeded += succ
	a.failed += fail
	a.inProgress += inProg
	a.review += rev
	a.totalCharge += charged
	a.totalDurMs += dur
	b, ok := a.byOp[op]
	if !ok {
		b = &service.MediaActivityOpBreakdown{
			Operation: op,
			Label:     service.MediaActivityOpName(op),
		}
		a.byOp[op] = b
	}
	b.Total += tot
	b.Succeeded += succ
	b.Failed += fail
	b.ChargedSum += charged
}

func (a *mediaActivityStatsAcc) addError(code string, cnt int64) {
	if code == "" || cnt <= 0 {
		return
	}
	a.errorCounts[code] += cnt
}

func (a *mediaActivityStatsAcc) finalize(fromRollup bool) *service.MediaActivityStats {
	stats := &service.MediaActivityStats{
		TotalRequests:   a.totalReq,
		SucceededCount:  a.succeeded,
		FailedCount:     a.failed,
		InProgressCount: a.inProgress,
		ReviewCount:     a.review,
		TotalCharged:    a.totalCharge,
		ByOperation:     make([]service.MediaActivityOpBreakdown, 0, len(a.byOp)),
		TopErrorCodes:   make([]service.MediaActivityErrorBucket, 0, min(len(a.errorCounts), mediaActivityTopErrorLimit)),
		FromRollup:      fromRollup,
	}
	if denom := stats.SucceededCount + stats.FailedCount; denom > 0 {
		stats.SuccessRate = float64(stats.SucceededCount) * 100.0 / float64(denom)
	}
	if stats.TotalRequests > 0 {
		stats.AvgDurationMs = a.totalDurMs / stats.TotalRequests
	}

	ops := make([]int16, 0, len(a.byOp))
	for op := range a.byOp {
		ops = append(ops, op)
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i] < ops[j] })
	for _, op := range ops {
		stats.ByOperation = append(stats.ByOperation, *a.byOp[op])
	}

	if len(a.errorCounts) > 0 {
		buckets := make([]service.MediaActivityErrorBucket, 0, len(a.errorCounts))
		for code, cnt := range a.errorCounts {
			buckets = append(buckets, service.MediaActivityErrorBucket{ErrorCode: code, Count: cnt})
		}
		sort.Slice(buckets, func(i, j int) bool {
			if buckets[i].Count != buckets[j].Count {
				return buckets[i].Count > buckets[j].Count
			}
			return buckets[i].ErrorCode < buckets[j].ErrorCode
		})
		if len(buckets) > mediaActivityTopErrorLimit {
			buckets = buckets[:mediaActivityTopErrorLimit]
		}
		stats.TopErrorCodes = buckets
	}
	return stats
}

// splitRollupFullHours partitions [start, end] into an interior full-hour interval
// [fullStart, fullEnd) backed by media_activity_hourly plus exact edge slices
// [start, fullStart) and [fullEnd, end] queried from media_activity_logs.
func splitRollupFullHours(start, end time.Time) (fullStart, fullEnd time.Time, ok bool) {
	s := start.UTC()
	e := end.UTC()
	sFloor := s.Truncate(time.Hour)
	fullStart = sFloor
	if s.After(sFloor) {
		fullStart = sFloor.Add(time.Hour)
	}
	fullEnd = e.Truncate(time.Hour)
	return fullStart, fullEnd, fullStart.Before(fullEnd)
}

func shouldUseMediaActivityRollup(filter service.MediaActivityListFilter) bool {
	if !filter.AdminView ||
		filter.UserID != nil ||
		filter.TeamID != nil ||
		strings.TrimSpace(filter.WalletScope) != "" ||
		filter.GrantID != "" ||
		filter.ResourceID != "" {
		return false
	}
	// Rollup stores only terminal rows; explicit open-status filters query raw directly
	// using idx_media_activity_open.
	if filter.Status != nil &&
		(*filter.Status == service.MediaActivityStatusInProgress ||
			*filter.Status == service.MediaActivityStatusPendingReconcile) {
		return false
	}
	// Keep 24h troubleshooting windows on exact raw partitions; use hybrid rollup for 7d/30d.
	return filter.EndTime.Sub(filter.StartTime) > mediaActivityRollupMinSpan
}

func (r *mediaActivityRepository) Stats(ctx context.Context, filter service.MediaActivityListFilter) (*service.MediaActivityStats, error) {
	if r == nil || r.db == nil {
		return &service.MediaActivityStats{ByOperation: []service.MediaActivityOpBreakdown{}, TopErrorCodes: []service.MediaActivityErrorBucket{}}, nil
	}

	tx, err := r.beginReadOnlyTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if shouldUseMediaActivityRollup(filter) {
		if _, _, ok := splitRollupFullHours(filter.StartTime, filter.EndTime); ok {
			return r.statsFromRollup(ctx, tx, filter)
		}
	}

	return r.statsFromRaw(ctx, tx, filter)
}

func (r *mediaActivityRepository) statsFromRollup(ctx context.Context, tx *sql.Tx, filter service.MediaActivityListFilter) (*service.MediaActivityStats, error) {
	fullStart, fullEnd, ok := splitRollupFullHours(filter.StartTime, filter.EndTime)
	if !ok {
		return r.statsFromRaw(ctx, tx, filter)
	}

	acc := newMediaActivityStatsAcc()

	// 1. Interior full hours [fullStart, fullEnd): terminal rows from compact hourly rollup.
	if err := r.accumulateFromRollupRange(ctx, tx, filter, fullStart, fullEnd, mediaActivitySubErrorLimit, acc); err != nil {
		return nil, err
	}

	// 2. Interior full hours [fullStart, fullEnd): open rows (status 1/4) from tiny partial index idx_media_activity_open.
	var openStatusSQL string
	switch {
	case filter.FailuresOnly:
		openStatusSQL = "status = 4"
	case filter.Status == nil || *filter.Status <= 0:
		openStatusSQL = "status IN (1, 4)"
	}
	if openStatusSQL != "" {
		openFilter := filter
		openFilter.StartTime = fullStart
		openFilter.EndTime = fullEnd
		openFilter.Cursor = nil
		if err := r.accumulateFromRawRange(ctx, tx, openFilter, true, openStatusSQL, mediaActivitySubErrorLimit, acc); err != nil {
			return nil, err
		}
	}

	// 3. Partial leading edge [StartTime, fullStart) from raw partition for exact alignment with List.
	startUTC := filter.StartTime.UTC()
	if startUTC.Before(fullStart) {
		headFilter := filter
		headFilter.StartTime = startUTC
		headFilter.EndTime = fullStart
		headFilter.Cursor = nil
		if err := r.accumulateFromRawRange(ctx, tx, headFilter, true, "", mediaActivitySubErrorLimit, acc); err != nil {
			return nil, err
		}
	}

	// 4. Partial trailing edge [fullEnd, EndTime] from raw partition (also captures exact created_at == fullEnd).
	tailFilter := filter
	tailFilter.StartTime = fullEnd
	tailFilter.EndTime = filter.EndTime.UTC()
	tailFilter.Cursor = nil
	if err := r.accumulateFromRawRange(ctx, tx, tailFilter, false, "", mediaActivitySubErrorLimit, acc); err != nil {
		return nil, err
	}

	return acc.finalize(true), nil
}

func (r *mediaActivityRepository) accumulateFromRollupRange(
	ctx context.Context,
	tx *sql.Tx,
	filter service.MediaActivityListFilter,
	fullStart, fullEnd time.Time,
	errorLimit int,
	acc *mediaActivityStatsAcc,
) error {
	clauses := []string{"bucket_hour >= $1", "bucket_hour < $2"}
	args := []any{fullStart, fullEnd}
	next := 3
	if filter.Source != nil && *filter.Source > 0 {
		clauses = append(clauses, fmt.Sprintf("source = $%d", next))
		args = append(args, *filter.Source)
		next++
	}
	if filter.Operation != nil && *filter.Operation > 0 {
		clauses = append(clauses, fmt.Sprintf("operation = $%d", next))
		args = append(args, *filter.Operation)
		next++
	}
	if filter.FailuresOnly {
		// Terminal failure/review statuses come from rollup; open status=4 is merged via raw partial index.
		clauses = append(clauses, "status IN (3, 5)")
	} else if filter.Status != nil && *filter.Status > 0 {
		clauses = append(clauses, fmt.Sprintf("status = $%d", next))
		args = append(args, *filter.Status)
		next++
	} else {
		clauses = append(clauses, "status NOT IN (1, 4)")
	}
	if code := strings.TrimSpace(filter.ErrorCode); code != "" {
		clauses = append(clauses, fmt.Sprintf("error_code = $%d", next))
		args = append(args, code)
	}
	where := strings.Join(clauses, " AND ")

	rows, err := tx.QueryContext(ctx, fmt.Sprintf(`SELECT
		operation,
		COALESCE(SUM(request_count), 0),
		COALESCE(SUM(CASE WHEN status = 2 THEN request_count ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = 3 THEN repeat_sum ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status IN (1, 4) THEN request_count ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = 5 THEN request_count ELSE 0 END), 0),
		COALESCE(SUM(charged_sum), 0)::double precision,
		COALESCE(SUM(duration_ms_sum), 0)
	FROM media_activity_hourly
	WHERE %s
	GROUP BY operation
	ORDER BY operation`, where), args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	var matched int64
	for rows.Next() {
		var op int16
		var tot, succ, fail, inProg, rev, dur int64
		var charged float64
		if err := rows.Scan(&op, &tot, &succ, &fail, &inProg, &rev, &charged, &dur); err != nil {
			return err
		}
		matched += tot
		acc.addOp(op, tot, succ, fail, inProg, rev, charged, dur)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if matched == 0 {
		return nil
	}

	errRows, err := tx.QueryContext(ctx, fmt.Sprintf(`SELECT error_code, COALESCE(SUM(repeat_sum), 0) AS cnt
	FROM media_activity_hourly
	WHERE %s AND error_code <> ''
	GROUP BY error_code
	ORDER BY cnt DESC
	LIMIT %d`, where, errorLimit), args...)
	if err != nil {
		return err
	}
	defer func() { _ = errRows.Close() }()
	for errRows.Next() {
		var b service.MediaActivityErrorBucket
		if scanErr := errRows.Scan(&b.ErrorCode, &b.Count); scanErr != nil {
			return scanErr
		}
		acc.addError(b.ErrorCode, b.Count)
	}
	return errRows.Err()
}

func (r *mediaActivityRepository) statsFromRaw(ctx context.Context, tx *sql.Tx, filter service.MediaActivityListFilter) (*service.MediaActivityStats, error) {
	f := filter
	f.Cursor = nil
	acc := newMediaActivityStatsAcc()
	if err := r.accumulateFromRawRange(ctx, tx, f, false, "", mediaActivityTopErrorLimit, acc); err != nil {
		return nil, err
	}
	return acc.finalize(false), nil
}

func (r *mediaActivityRepository) accumulateFromRawRange(
	ctx context.Context,
	tx *sql.Tx,
	filter service.MediaActivityListFilter,
	endExclusive bool,
	statusOverrideSQL string,
	errorLimit int,
	acc *mediaActivityStatsAcc,
) error {
	f := filter
	f.Cursor = nil
	where, args := buildMediaActivityWhereBounds(f, 1, endExclusive, statusOverrideSQL)

	rows, err := tx.QueryContext(ctx, fmt.Sprintf(`SELECT
		operation,
		COUNT(*),
		COUNT(*) FILTER (WHERE status = 2),
		COALESCE(SUM(repeat_count) FILTER (WHERE status = 3), 0),
		COUNT(*) FILTER (WHERE status IN (1, 4)),
		COUNT(*) FILTER (WHERE status = 5),
		COALESCE(SUM(COALESCE(charged_amount, 0)), 0)::double precision,
		COALESCE(SUM(duration_ms), 0)
	FROM media_activity_logs
	WHERE %s
	GROUP BY operation
	ORDER BY operation`, where), args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	var matched int64
	for rows.Next() {
		var op int16
		var tot, succ, fail, inProg, rev, dur int64
		var charged float64
		if err := rows.Scan(&op, &tot, &succ, &fail, &inProg, &rev, &charged, &dur); err != nil {
			return err
		}
		matched += tot
		acc.addOp(op, tot, succ, fail, inProg, rev, charged, dur)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if matched == 0 {
		return nil
	}

	errRows, err := tx.QueryContext(ctx, fmt.Sprintf(`SELECT error_code, COALESCE(SUM(repeat_count), 0) AS cnt
	FROM media_activity_logs
	WHERE %s AND error_code <> ''
	GROUP BY error_code
	ORDER BY cnt DESC
	LIMIT %d`, where, errorLimit), args...)
	if err != nil {
		return err
	}
	defer func() { _ = errRows.Close() }()
	for errRows.Next() {
		var b service.MediaActivityErrorBucket
		if scanErr := errRows.Scan(&b.ErrorCode, &b.Count); scanErr != nil {
			return scanErr
		}
		acc.addError(b.ErrorCode, b.Count)
	}
	return errRows.Err()
}

func (r *mediaActivityRepository) GetDetail(ctx context.Context, createdAt time.Time, id int64, userID *int64, adminView bool) (*service.MediaActivityEntry, error) {
	if r == nil || r.db == nil || id <= 0 {
		return nil, sql.ErrNoRows
	}
	tx, err := r.beginReadOnlyTx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var row *sql.Row
	if !createdAt.IsZero() {
		if userID != nil && *userID > 0 {
			row = tx.QueryRowContext(ctx, `SELECT
				id, created_at, updated_at, finished_at, user_id, team_id,
				source, operation, grant_id, operation_id, resource_id,
				model, status, http_status, error_code, error_detail,
				hold_amount, charged_amount, currency, refund_state, duration_ms, repeat_count,
				COALESCE(meta, '{}'::jsonb)
			FROM media_activity_logs WHERE created_at=$1 AND id=$2 AND user_id=$3`, createdAt.UTC(), id, *userID)
		} else {
			row = tx.QueryRowContext(ctx, `SELECT
				id, created_at, updated_at, finished_at, user_id, team_id,
				source, operation, grant_id, operation_id, resource_id,
				model, status, http_status, error_code, error_detail,
				hold_amount, charged_amount, currency, refund_state, duration_ms, repeat_count,
				COALESCE(meta, '{}'::jsonb)
			FROM media_activity_logs WHERE created_at=$1 AND id=$2`, createdAt.UTC(), id)
		}
	} else {
		since := time.Now().UTC().Add(-30 * 24 * time.Hour)
		if userID != nil && *userID > 0 {
			row = tx.QueryRowContext(ctx, `SELECT
				id, created_at, updated_at, finished_at, user_id, team_id,
				source, operation, grant_id, operation_id, resource_id,
				model, status, http_status, error_code, error_detail,
				hold_amount, charged_amount, currency, refund_state, duration_ms, repeat_count,
				COALESCE(meta, '{}'::jsonb)
			FROM media_activity_logs WHERE created_at >= $1 AND id=$2 AND user_id=$3 LIMIT 1`, since, id, *userID)
		} else {
			row = tx.QueryRowContext(ctx, `SELECT
				id, created_at, updated_at, finished_at, user_id, team_id,
				source, operation, grant_id, operation_id, resource_id,
				model, status, http_status, error_code, error_detail,
				hold_amount, charged_amount, currency, refund_state, duration_ms, repeat_count,
				COALESCE(meta, '{}'::jsonb)
			FROM media_activity_logs WHERE created_at >= $1 AND id=$2 LIMIT 1`, since, id)
		}
	}

	entry, err := scanMediaActivityRow(row, adminView)
	if err != nil {
		return nil, err
	}
	slice := []service.MediaActivityEntry{entry}
	r.hydrateDisplayMetadata(ctx, tx, slice, adminView, true)
	return &slice[0], nil
}

type mediaActivityRowScanner interface {
	Scan(dest ...any) error
}

func scanMediaActivityRow(scanner mediaActivityRowScanner, adminView bool) (service.MediaActivityEntry, error) {
	var e service.MediaActivityEntry
	var finishedAt sql.NullTime
	var teamID sql.NullInt64
	var holdAmt, chargedAmt sql.NullFloat64
	var metaRaw []byte

	err := scanner.Scan(
		&e.ID, &e.CreatedAt, &e.UpdatedAt, &finishedAt, &e.UserID, &teamID,
		&e.Source, &e.Operation, &e.GrantID, &e.OperationID, &e.ResourceID,
		&e.Model, &e.Status, &e.HTTPStatus, &e.ErrorCode, &e.ErrorDetail,
		&holdAmt, &chargedAmt, &e.Currency, &e.RefundState, &e.DurationMs, &e.RepeatCount,
		&metaRaw,
	)
	if err != nil {
		return e, err
	}
	if finishedAt.Valid {
		t := finishedAt.Time.UTC()
		e.FinishedAt = &t
	}
	if teamID.Valid && teamID.Int64 > 0 {
		v := teamID.Int64
		e.TeamID = &v
		e.WalletScope = "team"
	} else {
		e.WalletScope = "personal"
	}
	if holdAmt.Valid {
		v := holdAmt.Float64
		e.HoldAmount = &v
	}
	if chargedAmt.Valid {
		v := chargedAmt.Float64
		e.ChargedAmount = &v
	}
	if len(metaRaw) > 0 {
		var parsed service.MediaActivityMeta
		if json.Unmarshal(metaRaw, &parsed) == nil && !parsed.IsEmpty() {
			e.Meta = &parsed
		}
	}
	e.SourceLabel = service.MediaActivitySourceName(e.Source)
	e.NormalizeVideoOperation()
	e.OpLabel = service.MediaActivityOpName(e.Operation)
	e.StatusLabel = service.MediaActivityStatusName(e.Status)
	e.RefundLabel = service.MediaActivityRefundName(e.RefundState)
	e.UserErrorHint = service.UserSafeMediaActivityError(e.ErrorCode, e.HTTPStatus)
	if !adminView {
		// Strip raw internal error detail early; GrantID/TeamID/ops fields are stripped
		// in hydrateDisplayMetadata right after DeviceName & TeamName lookup completes.
		e.ErrorDetail = ""
	}
	return e, nil
}

// ReconcileOpenBatch prioritizes open jobs, then repairs missed review resolutions.
func (r *mediaActivityRepository) ReconcileOpenBatch(ctx context.Context, olderThan time.Duration, limit int) (int, error) {
	if r == nil || r.db == nil {
		return 0, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	cutoff := time.Now().UTC().Add(-olderThan)
	// Restrict scan to async operations backed by authoritative job tables so sync/unmapped
	// operations can never clog the bounded 100-row reconciliation window.
	rows, err := r.db.QueryContext(ctx, `SELECT id, created_at, user_id, source,
		CASE WHEN operation=2 AND (lower(model) IN ('echo','pulse','aura','nova','aria') OR lower(model) LIKE 'dh-%') THEN 7 ELSE operation END, resource_id
		FROM media_activity_logs
		WHERE status IN (1, 4)
		  AND operation IN (1, 2, 4, 7)
		  AND created_at <= $1
		  AND resource_id <> ''
		ORDER BY created_at ASC
		LIMIT $2`, cutoff, limit)
	if err != nil {
		return 0, err
	}
	updated, err := r.reconcileActivityRows(ctx, rows, limit, false)
	if err != nil {
		return updated, err
	}
	if syncReleased, syncErr := r.reconcileStaleCLITeamSyncHolds(ctx, olderThan, limit); syncErr != nil {
		slog.Warn("reconcile_stale_cli_team_sync_holds_failed", "error", syncErr)
	} else {
		updated += syncReleased
	}
	if voicesRecovered, voiceErr := r.reconcileBilledPendingVoices(ctx, olderThan, limit); voiceErr != nil {
		slog.Warn("reconcile_billed_pending_voices_failed", "error", voiceErr)
	} else {
		updated += voicesRecovered
	}
	resolved, err := r.reconcileResolvedReviewBatch(ctx, limit)
	return updated + resolved, err
}

func (r *mediaActivityRepository) reconcileResolvedReviewBatch(ctx context.Context, limit int) (int, error) {
	// Walk idx_media_activity_failures in index order. Advance even past unresolved
	// rows so a full page of long-running reviews can't starve the rest forever.
	var cursor mediaActivityReviewCursor
	if last := r.reviewCursor.Load(); last != nil {
		cursor = *last
	}
	rows, err := r.db.QueryContext(ctx, `SELECT m.id, m.created_at, m.user_id, m.source,
		CASE WHEN m.operation=2 AND (lower(m.model) IN ('echo','pulse','aura','nova','aria') OR lower(m.model) LIKE 'dh-%') THEN 7 ELSE m.operation END AS normalized_operation,
		m.resource_id, m.operation AS raw_operation
		FROM media_activity_logs m
		WHERE m.status = 5 AND m.operation IN (1, 2, 4, 7) AND m.resource_id <> ''
		  AND m.created_at >= NOW() - INTERVAL '30 days'
		  AND (m.operation > $1 OR (m.operation = $1 AND (m.created_at, m.id) < ($2, $3)))
		ORDER BY m.operation, m.created_at DESC, m.id DESC LIMIT $4`, cursor.operation, cursor.createdAt, cursor.id, limit)
	if err != nil {
		return 0, err
	}
	return r.reconcileActivityRows(ctx, rows, limit, true)
}

func (r *mediaActivityRepository) reconcileActivityRows(ctx context.Context, rows *sql.Rows, limit int, reviewOnly bool) (int, error) {
	staleCutoff := time.Now().UTC().Add(-24 * time.Hour)
	type openRow struct {
		id         int64
		createdAt  time.Time
		userID     int64
		source     int16
		operation  int16
		resourceID string
	}
	open := make([]openRow, 0, limit)
	var rawOperation int16
	for rows.Next() {
		var o openRow
		dest := []any{&o.id, &o.createdAt, &o.userID, &o.source, &o.operation, &o.resourceID}
		if reviewOnly {
			dest = append(dest, &rawOperation)
		}
		if err := rows.Scan(dest...); err != nil {
			_ = rows.Close()
			return 0, err
		}
		open = append(open, o)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var nextReviewCursor *mediaActivityReviewCursor
	if reviewOnly && len(open) == limit {
		last := open[len(open)-1]
		nextReviewCursor = &mediaActivityReviewCursor{rawOperation, last.createdAt, last.id}
	}

	updated := 0
	for _, o := range open {
		var status int16
		var errCode, errDetail, currency string
		var charged sql.NullFloat64
		var refund int16
		var matched bool

		switch o.operation {
		case service.MediaActivityOpImage:
			var st, errMsg string
			var cost sql.NullFloat64
			var cur sql.NullString
			err := r.db.QueryRowContext(ctx, `SELECT status, COALESCE(last_error_message,''), actual_cost, COALESCE(currency,'')
				FROM batch_image_jobs WHERE user_id=$1 AND batch_id=$2 ORDER BY id DESC LIMIT 1`, o.userID, o.resourceID).Scan(&st, &errMsg, &cost, &cur)
			if err == nil {
				switch service.PublicBatchImageStatus(st) {
				case "completed":
					status, charged, currency, matched = service.MediaActivityStatusSucceeded, cost, cur.String, true
				case "failed", "cancelled", "expired":
					status, errCode, errDetail, refund, matched = service.MediaActivityStatusFailed, "JOB_FAILED", service.SanitizeMediaActivityErrorDetail(errMsg), service.MediaActivityRefundFull, true
				}
			}
		case service.MediaActivityOpVideo, service.MediaActivityOpDigitalHuman:
			var st string
			var review bool
			var cost sql.NullFloat64
			var cur sql.NullString
			err := r.db.QueryRowContext(ctx, `SELECT state, billing_review, charged_amount, COALESCE(charged_currency,'')
				FROM video_studio_jobs WHERE user_id=$1 AND id::text=$2 LIMIT 1`, o.userID, o.resourceID).Scan(&st, &review, &cost, &cur)
			if errors.Is(err, sql.ErrNoRows) {
				err = r.db.QueryRowContext(ctx, `SELECT state, state='review', hold_amount, currency FROM digital_human_video_jobs
				 WHERE user_id=$1 AND (studio_request_id::text=$2 OR public_id=$2 OR id::text=$2) LIMIT 1`, o.userID, o.resourceID).Scan(&st, &review, &cost, &cur)
				if err == nil {
					o.operation = service.MediaActivityOpDigitalHuman
				}
			}
			if err == nil {
				switch {
				case review || st == "uncertain":
					status, errCode, matched = service.MediaActivityStatusReview, "BILLING_REVIEW", true
				case st == "completed":
					status, charged, currency, matched = service.MediaActivityStatusSucceeded, cost, cur.String, true
				case st == "failed", st == "expired":
					status, errCode, refund, matched = service.MediaActivityStatusFailed, "JOB_FAILED", service.MediaActivityRefundFull, true
					if reviewOnly && st == "failed" {
						var code string
						if err := r.db.QueryRowContext(ctx, `SELECT failure_code FROM digital_human_video_jobs
							WHERE user_id=$1 AND state='failed' AND (studio_request_id::text=$2 OR public_id=$2 OR id::text=$2) LIMIT 1`, o.userID, o.resourceID).Scan(&code); err == nil {
							o.operation = service.MediaActivityOpDigitalHuman
							if code = service.SanitizeErrorCode(code, 0); code != "" {
								errCode = code
							}
						}
					}
				}
			}
		case service.MediaActivityOpBGM:
			var st string
			var holdAmt, actualAmt float64
			var cur string
			err := r.db.QueryRowContext(ctx, `SELECT state, hold_amount, actual_amount, currency
				FROM canvas_bgm_jobs WHERE user_id=$1 AND asset_id::text=$2 LIMIT 1`, o.userID, o.resourceID).Scan(&st, &holdAmt, &actualAmt, &cur)
			if err == nil {
				switch st {
				case "completed":
					status, charged, currency, matched = service.MediaActivityStatusSucceeded, sql.NullFloat64{Float64: actualAmt, Valid: true}, cur, true
				case "failed":
					status, errCode, refund, matched = service.MediaActivityStatusFailed, "JOB_FAILED", service.MediaActivityRefundFull, true
				case "unknown":
					status, errCode, matched = service.MediaActivityStatusReview, "BGM_REVIEW", true
				}
			}
		}

		if reviewOnly {
			if status != service.MediaActivityStatusSucceeded && status != service.MediaActivityStatusFailed {
				continue
			}
			if status == service.MediaActivityStatusFailed {
				charged = sql.NullFloat64{Valid: true} // full refund, never retain a prior review charge
			}
			n, err := r.resolveMediaActivityReview(ctx, o.createdAt, o.id, o.operation, status, errCode, errDetail, charged, currency, refund)
			if err != nil {
				return updated, err
			}
			updated += n
			continue
		}
		if !matched {
			// Escalate rows older than 24h with no matching terminal source record into review
			// so orphaned rows never permanently stall the reconciler window.
			if o.createdAt.Before(staleCutoff) {
				status = service.MediaActivityStatusReview
				errCode = "RECONCILE_STALE"
				matched = true
			} else {
				continue
			}
		}
		now := time.Now().UTC()
		res, err := r.db.ExecContext(ctx, `UPDATE media_activity_logs
			SET status=$1, operation=$10, error_code=CASE WHEN $2<>'' THEN $2 ELSE error_code END,
			    error_detail=CASE WHEN $3<>'' THEN $3 ELSE error_detail END,
			    charged_amount=COALESCE($4, charged_amount),
			    currency=CASE WHEN $5<>'' THEN $5 ELSE currency END,
			    refund_state=$6, finished_at=$7,
			    duration_ms=LEAST(2147483647, GREATEST(duration_ms, (EXTRACT(EPOCH FROM ($7 - created_at)) * 1000)::BIGINT))::INT,
			    updated_at=NOW()
			WHERE created_at=$8 AND id=$9 AND status IN (1, 4)`,
			status, errCode, errDetail, charged, currency, refund, now, o.createdAt, o.id, o.operation)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				updated++
				var ch float64
				if charged.Valid {
					ch = charged.Float64
				}
				if hErr := r.UpsertHourlyBatch(ctx, []service.MediaActivityHourlyDelta{{
					BucketHour:    o.createdAt.UTC().Truncate(time.Hour),
					Source:        o.source,
					Operation:     o.operation,
					Status:        status,
					ErrorCode:     errCode,
					RequestCount:  1,
					RepeatSum:     1,
					ChargedSum:    ch,
					DurationMsSum: max(0, now.Sub(o.createdAt).Milliseconds()),
				}}); hErr != nil {
					slog.Warn("media_activity_reconcile_hourly_upsert_failed", "activity_id", o.id, "error", hErr)
				}
			}
		}
	}
	if reviewOnly {
		r.reviewCursor.Store(nextReviewCursor)
	}
	return updated, nil
}

// Commit the compare-and-set and both bucket deltas together: if the rollup
// fails the row stays eligible for the next pass. A racing event wins only once.
func (r *mediaActivityRepository) resolveMediaActivityReview(ctx context.Context, createdAt time.Time, id int64, operation, status int16, code, detail string, charged sql.NullFloat64, currency string, refund int16) (int, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	query := mediaActivityTransitionQuery(`created_at=$10 AND id=$11 AND status = 5`, `$12`, `status = 5`)
	rows, err := tx.QueryContext(ctx, query, status, 0, code, detail, charged, currency, refund, time.Now().UTC(), 0, createdAt, id, operation)
	if err != nil {
		return 0, err
	}
	deltas, n, err := scanMediaActivityTransition(rows, createdAt, nil)
	if err != nil || n == 0 {
		return 0, err
	}
	if err := upsertMediaActivityHourly(ctx, tx, deltas); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// reconcileStaleCLITeamSyncHolds safely recovers synchronous CLI team holds (tts:/voice:)
// left behind by transient release failures or process crashes.
// Starvation-free: filters directly in SQL for rows with ZERO usage_billing_dedup proof AND
// authoritative local failure/rollback evidence, so oldest uncertain/pending_reconcile rows
// awaiting admin review can NEVER starve newer definitely-failed rows.
func (r *mediaActivityRepository) reconcileStaleCLITeamSyncHolds(ctx context.Context, olderThan time.Duration, limit int) (int, error) {
	if r == nil || r.db == nil {
		return 0, nil
	}
	if olderThan <= 0 {
		olderThan = 2 * time.Minute
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	cutoff := time.Now().UTC().Add(-olderThan)
	rows, err := r.db.QueryContext(ctx, `
		SELECT h.hold_ref, h.team_id, t.principal_user_id, h.member_user_id, h.held_amount::double precision
		FROM cli_team_budget_holds h
		JOIN teams t ON t.id = h.team_id
		LEFT JOIN LATERAL (
		    SELECT v.status, COALESCE(v.api_key_id, 0) AS api_key_id
		    FROM user_custom_voices v
		    WHERE h.hold_ref LIKE 'voice:%'
		      AND v.enrollment_operation_id = substring(h.hold_ref FROM 7)
		    ORDER BY v.id DESC LIMIT 1
		) lv ON true
		WHERE h.status = 'held'
		  AND (h.hold_ref LIKE 'tts:%' OR h.hold_ref LIKE 'voice:%')
		  AND h.updated_at < $1
		  AND NOT EXISTS (
		      SELECT 1 FROM usage_billing_dedup ud
		      WHERE ud.request_id = CASE
		          WHEN h.hold_ref LIKE 'tts:%' THEN substring(h.hold_ref FROM 5)
		          WHEN h.hold_ref LIKE 'voice:%' THEN substring(h.hold_ref FROM 7)
		          ELSE ''
		      END
		        AND (COALESCE(lv.api_key_id, 0) <= 0 OR ud.api_key_id = lv.api_key_id)
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM usage_billing_dedup_archive uda
		      WHERE uda.request_id = CASE
		          WHEN h.hold_ref LIKE 'tts:%' THEN substring(h.hold_ref FROM 5)
		          WHEN h.hold_ref LIKE 'voice:%' THEN substring(h.hold_ref FROM 7)
		          ELSE ''
		      END
		        AND (COALESCE(lv.api_key_id, 0) <= 0 OR uda.api_key_id = lv.api_key_id)
		  )
		  AND (
		      (h.hold_ref LIKE 'tts:%' AND EXISTS (
		          SELECT 1 FROM cli_idempotency_keys ik
		          WHERE ik.user_id = h.member_user_id
		            AND ik.operation = 'audio:tts'
		            AND ik.status = 'failed'
		            AND encode(sha256((ik.grant_id || ':' || ik.operation || ':' || ik.key_hash)::bytea), 'hex') = substring(h.hold_ref FROM 5)
		      ))
		      OR
		      (h.hold_ref LIKE 'voice:%' AND (
		          lv.status IN ('failed', 'disabled_locally')
		          OR (
		              lv.status IS NULL
		              AND EXISTS (
		                  SELECT 1 FROM cli_idempotency_keys ik
		                  WHERE ik.user_id = h.member_user_id
		                    AND ik.operation = 'voice:enroll'
		                    AND ik.status = 'failed'
		                    AND encode(sha256((ik.grant_id || ':' || ik.operation || ':' || ik.key_hash)::bytea), 'hex') = substring(h.hold_ref FROM 7)
		              )
		          )
		      ))
		  )
		ORDER BY h.updated_at ASC
		LIMIT $2
	`, cutoff, limit)
	if err != nil {
		if isUndefinedTableErr(err) {
			return 0, nil
		}
		return 0, err
	}
	type staleSyncHold struct {
		holdRef      string
		teamID       int64
		principalUID int64
		memberUID    int64
		heldAmount   float64
	}
	var candidates []staleSyncHold
	for rows.Next() {
		var c staleSyncHold
		if scanErr := rows.Scan(&c.holdRef, &c.teamID, &c.principalUID, &c.memberUID, &c.heldAmount); scanErr == nil {
			candidates = append(candidates, c)
		}
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return 0, rowsErr
	}

	released := 0
	var lastErr error
	for _, c := range candidates {
		isVoice := strings.HasPrefix(c.holdRef, "voice:")
		op := strings.TrimPrefix(c.holdRef, "tts:")
		if isVoice {
			op = strings.TrimPrefix(c.holdRef, "voice:")
		}
		if op == "" {
			continue
		}
		tx, err := r.db.BeginTx(ctx, nil)
		if err != nil {
			lastErr = err
			continue
		}
		// Re-verify business status (retrieving voice api_key_id when present) and billing proof
		// against BOTH hot and archived dedup tables under transaction before releasing.
		confirmedFailed := false
		var voiceAPIKeyID int64
		if isVoice {
			var vStatus string
			vErr := tx.QueryRowContext(ctx, `SELECT status, COALESCE(api_key_id, 0) FROM user_custom_voices WHERE enrollment_operation_id = $1 ORDER BY id DESC LIMIT 1`, op).Scan(&vStatus, &voiceAPIKeyID)
			if vErr == nil && (vStatus == "failed" || vStatus == "disabled_locally") {
				confirmedFailed = true
			} else if errors.Is(vErr, sql.ErrNoRows) {
				var ikStatus string
				ikErr := tx.QueryRowContext(ctx, `SELECT status FROM cli_idempotency_keys
					WHERE user_id = $1 AND operation = 'voice:enroll'
					  AND encode(sha256((grant_id || ':' || operation || ':' || key_hash)::bytea), 'hex') = $2
					ORDER BY updated_at DESC LIMIT 1`, c.memberUID, op).Scan(&ikStatus)
				if ikErr == nil && ikStatus == "failed" {
					confirmedFailed = true
				}
			}
		} else {
			var ikStatus string
			ikErr := tx.QueryRowContext(ctx, `SELECT status FROM cli_idempotency_keys
				WHERE user_id = $1 AND operation = 'audio:tts'
				  AND encode(sha256((grant_id || ':' || operation || ':' || key_hash)::bytea), 'hex') = $2
				ORDER BY updated_at DESC LIMIT 1`, c.memberUID, op).Scan(&ikStatus)
			if ikErr == nil && ikStatus == "failed" {
				confirmedFailed = true
			}
		}

		var billed bool
		if err := tx.QueryRowContext(ctx, `SELECT
			EXISTS(SELECT 1 FROM usage_billing_dedup WHERE request_id = $1 AND ($2 <= 0 OR api_key_id = $2))
			OR EXISTS(SELECT 1 FROM usage_billing_dedup_archive WHERE request_id = $1 AND ($2 <= 0 OR api_key_id = $2))`, op, voiceAPIKeyID).Scan(&billed); err != nil {
			lastErr = err
			_ = tx.Rollback()
			continue
		}
		if billed {
			slog.Warn("cli_team_sync_hold_already_billed_residual", "hold_ref", c.holdRef, "team_id", c.teamID)
			_ = tx.Rollback()
			continue
		}

		if !confirmedFailed {
			_ = tx.Rollback()
			continue
		}

		if _, _, relErr := cliTeamReleaseHoldTx(ctx, tx, c.teamID, c.principalUID, c.memberUID, c.holdRef, c.heldAmount); relErr != nil {
			slog.Warn("cli_team_sync_hold_auto_release_failed", "hold_ref", c.holdRef, "team_id", c.teamID, "error", relErr)
			lastErr = relErr
			_ = tx.Rollback()
			continue
		}
		if err := tx.Commit(); err != nil {
			lastErr = err
			continue
		}
		released++
	}
	return released, lastErr
}

// reconcileBilledPendingVoices recovers custom voice enrollments where billing already
// committed (usage_billing_dedup exists and no unsettled hold remains) but the process crashed
// or failed before transitioning user_custom_voices from 'pending_reconcile' to 'ready' /
// 'disabled_locally' and updating the idempotency receipt.
func (r *mediaActivityRepository) reconcileBilledPendingVoices(ctx context.Context, olderThan time.Duration, limit int) (int, error) {
	if r == nil || r.db == nil {
		return 0, nil
	}
	if olderThan <= 0 {
		olderThan = 2 * time.Minute
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	cutoff := time.Now().UTC().Add(-olderThan)
	rows, err := r.db.QueryContext(ctx, `
		SELECT v.id, v.public_id, v.user_id, COALESCE(v.created_by_user_id, v.user_id), v.team_id,
		       COALESCE(v.api_key_id, 0), v.enrollment_operation_id, v.upstream_voice_id, v.preferred_name, v.target_model
		FROM user_custom_voices v
		WHERE v.status = 'pending_reconcile'
		  AND v.deleted_at IS NULL
		  AND v.enrollment_operation_id IS NOT NULL
		  AND v.enrollment_operation_id <> ''
		  AND v.upstream_voice_id <> ''
		  AND v.updated_at < $1
		  AND (
		      EXISTS (
		          SELECT 1 FROM usage_billing_dedup ud
		          WHERE ud.request_id = v.enrollment_operation_id
		            AND (COALESCE(v.api_key_id, 0) <= 0 OR ud.api_key_id = v.api_key_id)
		      )
		      OR EXISTS (
		          SELECT 1 FROM usage_billing_dedup_archive uda
		          WHERE uda.request_id = v.enrollment_operation_id
		            AND (COALESCE(v.api_key_id, 0) <= 0 OR uda.api_key_id = v.api_key_id)
		      )
		  )
		  AND NOT EXISTS (
		      SELECT 1 FROM cli_team_budget_holds h
		      WHERE h.hold_ref = 'voice:' || v.enrollment_operation_id
		        AND h.status = 'held'
		  )
		ORDER BY v.updated_at ASC
		LIMIT $2
	`, cutoff, limit)
	if err != nil {
		if isUndefinedTableErr(err) {
			return 0, nil
		}
		return 0, err
	}
	type billedPendingVoice struct {
		id         int64
		publicID   string
		ownerUID   int64
		actorUID   int64
		teamID     sql.NullInt64
		apiKeyID   int64
		opID       string
		upstreamID string
		name       string
		model      string
	}
	var items []billedPendingVoice
	for rows.Next() {
		var it billedPendingVoice
		if scanErr := rows.Scan(&it.id, &it.publicID, &it.ownerUID, &it.actorUID, &it.teamID, &it.apiKeyID, &it.opID, &it.upstreamID, &it.name, &it.model); scanErr == nil {
			items = append(items, it)
		}
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return 0, rowsErr
	}

	recovered := 0
	var lastErr error
	for _, it := range items {
		tx, err := r.db.BeginTx(ctx, nil)
		if err != nil {
			lastErr = err
			continue
		}
		// Canonical lock order: teams (if team voice) -> user_custom_voices (FOR UPDATE).
		teamActive := true
		if it.teamID.Valid && it.teamID.Int64 > 0 {
			var tStatus string
			var tDeleted sql.NullTime
			if err := tx.QueryRowContext(ctx, `SELECT status, deleted_at FROM teams WHERE id = $1 FOR NO KEY UPDATE`, it.teamID.Int64).Scan(&tStatus, &tDeleted); err != nil {
				lastErr = err
				_ = tx.Rollback()
				continue
			}
			teamActive = tStatus == "active" && !tDeleted.Valid
		}

		// Re-verify billing proof (hot + archive, matching api_key_id when present) and absence of an active hold under transaction.
		var stillBilled bool
		var hasActiveHold bool
		if err := tx.QueryRowContext(ctx, `
			SELECT
				EXISTS(SELECT 1 FROM usage_billing_dedup WHERE request_id = $1 AND ($2 <= 0 OR api_key_id = $2))
					OR EXISTS(SELECT 1 FROM usage_billing_dedup_archive WHERE request_id = $1 AND ($2 <= 0 OR api_key_id = $2)),
				EXISTS(SELECT 1 FROM cli_team_budget_holds WHERE hold_ref = 'voice:' || $1 AND status = 'held')
		`, it.opID, it.apiKeyID).Scan(&stillBilled, &hasActiveHold); err != nil {
			lastErr = err
			_ = tx.Rollback()
			continue
		}
		if !stillBilled || hasActiveHold {
			_ = tx.Rollback()
			continue
		}

		finalStatus := "ready"
		markDeleted := false
		if it.teamID.Valid && it.teamID.Int64 > 0 && !teamActive {
			finalStatus = "disabled_locally"
			markDeleted = true
		}

		res, err := tx.ExecContext(ctx, `UPDATE user_custom_voices
			SET status = $2,
			    deleted_at = CASE WHEN $3::boolean THEN COALESCE(deleted_at, NOW()) ELSE NULL END,
			    updated_at = NOW()
			WHERE id = $1 AND status = 'pending_reconcile' AND deleted_at IS NULL`,
			it.id, finalStatus, markDeleted)
		if err != nil {
			lastErr = err
			_ = tx.Rollback()
			continue
		}
		if n, _ := res.RowsAffected(); n != 1 {
			_ = tx.Rollback()
			continue
		}

		// Sync idempotency receipt so replay returns the finalized status and never re-enrolls or re-bills.
		respCode := 201
		respMsg := "success"
		ownerScope := "personal"
		if it.teamID.Valid && it.teamID.Int64 > 0 {
			ownerScope = "team"
		}
		payload := map[string]any{
			"voice_id":     it.publicID,
			"public_id":    it.publicID,
			"name":         it.name,
			"target_model": it.model,
			"status":       finalStatus,
			"operation_id": it.opID,
			"owner_scope":  ownerScope,
			"reconciled":   true,
			"billed":       true,
		}
		if it.teamID.Valid && it.teamID.Int64 > 0 {
			payload["team_id"] = it.teamID.Int64
		}
		if finalStatus == "disabled_locally" {
			respCode = 200
			respMsg = "voice enrollment settled, but team is no longer active; voice disabled and queued for upstream cleanup"
			payload["team_archived"] = true
			payload["upstream_cleanup_pending"] = true
		}
		bodyBytes, _ := json.Marshal(map[string]any{"message": respMsg, "data": payload})
		if _, err := tx.ExecContext(ctx, `UPDATE cli_idempotency_keys
			SET status = 'completed',
			    resource_id = $3,
			    response_status = $4,
			    response_body = $5::jsonb,
			    updated_at = NOW()
			WHERE user_id = $1 AND operation = 'voice:enroll'
			  AND status IN ('in_progress', 'pending_reconcile')
			  AND encode(sha256((grant_id || ':' || operation || ':' || key_hash)::bytea), 'hex') = $2`,
			it.actorUID, it.opID, it.publicID, respCode, string(bodyBytes)); err != nil && !isUndefinedTableErr(err) {
			lastErr = err
			_ = tx.Rollback()
			continue
		}

		if err := tx.Commit(); err != nil {
			lastErr = err
			continue
		}
		recovered++
	}
	return recovered, lastErr
}

var validMonthlyPartitionNameRe = regexp.MustCompile(`^media_activity_logs_\d{6}$`)

func (r *mediaActivityRepository) withPartitionLockTimeout(ctx context.Context, work func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '1000ms'`); err != nil {
		return err
	}
	if err := work(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *mediaActivityRepository) execPartitionDDL(ctx context.Context, statements ...string) error {
	return r.withPartitionLockTimeout(ctx, func(tx *sql.Tx) error {
		for _, stmt := range statements {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	})
}

func expiredMediaMonth(name string, cutoff time.Time) bool {
	if !validMonthlyPartitionNameRe.MatchString(name) {
		return false
	}
	start, err := time.Parse("200601", strings.TrimPrefix(name, "media_activity_logs_"))
	return err == nil && start.AddDate(0, 1, 0).Before(cutoff)
}

// Only consider ordinary tables in the parent's schema. Recheck the identity
// and inheritance links under an exclusive lock before dropping an orphan.
const mediaOrphanSQL = `SELECT c.oid, n.nspname, c.relname
	FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
	JOIN pg_class p ON p.oid='media_activity_logs'::regclass AND p.relnamespace=c.relnamespace
	WHERE c.relkind='r' AND NOT c.relispartition AND c.relowner=p.relowner
	AND c.relname ~ '^media_activity_logs_[0-9]{6}$'
	AND NOT EXISTS (SELECT 1 FROM pg_inherits WHERE inhrelid=c.oid OR inhparent=c.oid)`

func (r *mediaActivityRepository) pruneMediaOrphans(ctx context.Context, cutoff time.Time) error {
	rows, err := r.db.QueryContext(ctx, mediaOrphanSQL)
	if err != nil {
		return err
	}
	type candidate struct {
		oid          int64
		schema, name string
	}
	var expired []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.oid, &c.schema, &c.name); err != nil {
			_ = rows.Close()
			return err
		}
		if expiredMediaMonth(c.name, cutoff) {
			expired = append(expired, c)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range expired {
		table := pq.QuoteIdentifier(c.schema) + "." + pq.QuoteIdentifier(c.name)
		err := r.withPartitionLockTimeout(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "LOCK TABLE ONLY "+table+" IN ACCESS EXCLUSIVE MODE"); err != nil {
				return err
			}
			var safe bool
			// A newly attached/replaced table, or one holding any retained
			// activity, is not an expired orphan even if its name matches.
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (`+mediaOrphanSQL+`
				AND c.oid=$1 AND c.oid=to_regclass($2))
				AND NOT EXISTS (SELECT 1 FROM ONLY `+table+` WHERE created_at >= $3)`, c.oid, table, cutoff).Scan(&safe); err != nil {
				return err
			}
			if !safe {
				return errors.New("orphan identity or retention check failed")
			}
			_, err := tx.ExecContext(ctx, "DROP TABLE IF EXISTS "+table)
			return err
		})
		if err != nil {
			slog.Warn("media_activity_drop_orphan_failed", "partition", c.name, "error", err)
		} else {
			slog.Warn("media_activity_dropped_orphan", "partition", c.name)
		}
	}
	return nil
}

func (r *mediaActivityRepository) pruneMediaDefault(ctx context.Context, cutoff time.Time) error {
	const batchSize, maxBatches = 1000, 5
	// Count only one more than we can prune per pass, even after a long outage.
	var count int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (
		SELECT 1 FROM media_activity_logs_default WHERE created_at < $1 LIMIT $2
	) expired`, cutoff, batchSize*maxBatches+1).Scan(&count); err != nil || count == 0 {
		return err
	}
	var removed int64
	defer func() { slog.Warn("media_activity_default_expired", "expired_at_least", count, "removed", removed) }()
	for range maxBatches {
		var n int64
		err := r.withPartitionLockTimeout(ctx, func(tx *sql.Tx) error {
			res, err := tx.ExecContext(ctx, `WITH expired AS (
				SELECT created_at,id FROM media_activity_logs_default WHERE created_at < $1
				ORDER BY created_at,id LIMIT $2 FOR UPDATE SKIP LOCKED
			) DELETE FROM media_activity_logs_default d USING expired e
			WHERE d.created_at=e.created_at AND d.id=e.id`, cutoff, batchSize)
			if err != nil {
				return err
			}
			n, err = res.RowsAffected()
			return err
		})
		if err != nil {
			return err
		}
		removed += n
		if n < batchSize || removed >= int64(count) {
			break
		}
	}
	return nil
}

// MaintainPartitions pre-creates the next 4 monthly partitions, drops monthly
// partitions completely older than keepDays (default 90d) via detach+drop, and
// prunes expired media_activity_hourly rollup buckets.
func (r *mediaActivityRepository) MaintainPartitions(ctx context.Context, now time.Time, keepDays int) error {
	if r == nil || r.db == nil {
		return nil
	}
	if keepDays <= 0 {
		keepDays = 90
	}
	var lastErr error
	baseMonth := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	for m := 0; m <= 4; m++ {
		start := baseMonth.AddDate(0, m, 0)
		end := start.AddDate(0, 1, 0)
		name := "media_activity_logs_" + start.Format("200601")
		if !validMonthlyPartitionNameRe.MatchString(name) {
			continue
		}
		stmt := fmt.Sprintf(
			`CREATE TABLE IF NOT EXISTS %s PARTITION OF media_activity_logs FOR VALUES FROM ('%s') TO ('%s')`,
			name, start.Format(time.RFC3339), end.Format(time.RFC3339),
		)
		if err := r.execPartitionDDL(ctx, stmt); err != nil {
			if errors.Is(err, context.Canceled) {
				return err
			}
			lower := strings.ToLower(err.Error())
			if !strings.Contains(lower, "already exists") && !strings.Contains(lower, "overlap") {
				lastErr = err
				slog.Warn("media_activity_create_partition_failed", "partition", name, "error", err)
			}
		}
	}

	cutoff := now.UTC().AddDate(0, 0, -keepDays)
	rows, err := r.db.QueryContext(ctx, `SELECT c.relname, n.nspname
		FROM pg_inherits i
		JOIN pg_class c ON c.oid = i.inhrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE i.inhparent = 'media_activity_logs'::regclass`)
	if err != nil {
		return err
	}
	var toDrop []string
	for rows.Next() {
		var name, schema string
		if err := rows.Scan(&name, &schema); err != nil {
			_ = rows.Close()
			return err
		}
		if expiredMediaMonth(name, cutoff) {
			toDrop = append(toDrop, pq.QuoteIdentifier(schema)+"."+pq.QuoteIdentifier(name))
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, name := range toDrop {
		if err := r.execPartitionDDL(ctx,
			"ALTER TABLE media_activity_logs DETACH PARTITION "+name,
			"DROP TABLE IF EXISTS "+name); err != nil {
			if errors.Is(err, context.Canceled) {
				return err
			}
			lastErr = err
			slog.Warn("media_activity_drop_partition_failed", "partition", name, "error", err)
		}
	}

	// Prune expired hourly rollup rows matching the partition retention horizon.
	if _, err := r.db.ExecContext(ctx, `DELETE FROM media_activity_hourly WHERE bucket_hour < $1`, cutoff); err != nil {
		lastErr = err
		slog.Warn("media_activity_prune_hourly_failed", "error", err)
	}
	if err := r.pruneMediaOrphans(ctx, cutoff); err != nil {
		slog.Warn("media_activity_scan_orphans_failed", "error", err)
	}
	if err := r.pruneMediaDefault(ctx, cutoff); err != nil {
		slog.Warn("media_activity_prune_default_failed", "error", err)
	}
	return lastErr
}

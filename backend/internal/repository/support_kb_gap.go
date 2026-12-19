package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.SupportKBGapStore = (*TeamWorkspaceRepository)(nil)

func (r *TeamWorkspaceRepository) IngestSupportKBGap(ctx context.Context, raw service.SupportKBGapIngestInput) (*service.SupportKBGap, bool, error) {
	if r == nil || r.db == nil {
		return nil, false, errors.New("database unavailable")
	}
	in, err := service.SanitizeSupportGapIngest(raw)
	if err != nil {
		return nil, false, err
	}
	hash := service.NormalizeSupportGapHash(in.UserQuery)
	citsBytes, err := json.Marshal(in.Citations)
	if err != nil {
		citsBytes = []byte("[]")
	}

	var gap service.SupportKBGap
	var citsRaw []byte
	var reviewedBy sql.NullInt64
	var reviewedAt sql.NullTime
	var isInsert bool

	err = r.db.QueryRowContext(ctx, `
		INSERT INTO support_kb_gaps (
			kb_id, gap_type, status, normalized_hash, user_query, assistant_reply,
			feedback_reason, retrieval_source, top_score, citations_json, hit_count
		) VALUES ($1, $2, 'pending', $3, $4, $5, $6, $7, $8, $9::jsonb, 1)
		ON CONFLICT (kb_id, normalized_hash) WHERE status = 'pending'
		DO UPDATE SET
			hit_count = support_kb_gaps.hit_count + 1,
			gap_type = CASE
				WHEN EXCLUDED.gap_type = 'thumbs_down' THEN 'thumbs_down'
				WHEN support_kb_gaps.gap_type = 'low_confidence' AND EXCLUDED.gap_type = 'unanswered_gap' THEN 'unanswered_gap'
				ELSE support_kb_gaps.gap_type
			END,
			assistant_reply = CASE WHEN EXCLUDED.assistant_reply <> '' THEN EXCLUDED.assistant_reply ELSE support_kb_gaps.assistant_reply END,
			feedback_reason = CASE WHEN EXCLUDED.feedback_reason <> '' THEN EXCLUDED.feedback_reason ELSE support_kb_gaps.feedback_reason END,
			retrieval_source = EXCLUDED.retrieval_source,
			top_score = EXCLUDED.top_score,
			citations_json = CASE WHEN jsonb_array_length(EXCLUDED.citations_json) > 0 THEN EXCLUDED.citations_json ELSE support_kb_gaps.citations_json END,
			updated_at = NOW()
		RETURNING
			id, kb_id, gap_type, status, normalized_hash, user_query, assistant_reply,
			feedback_reason, retrieval_source, top_score, citations_json, hit_count,
			suggested_doc_path, suggested_patch, admin_note, reviewed_by, reviewed_at,
			created_at, updated_at, (xmax = 0) AS is_insert`,
		in.KBID, in.GapType, hash, in.UserQuery, in.AssistantReply,
		in.FeedbackReason, in.RetrievalSource, in.TopScore, string(citsBytes),
	).Scan(
		&gap.ID, &gap.KBID, &gap.GapType, &gap.Status, &gap.NormalizedHash, &gap.UserQuery, &gap.AssistantReply,
		&gap.FeedbackReason, &gap.RetrievalSource, &gap.TopScore, &citsRaw, &gap.HitCount,
		&gap.SuggestedDocPath, &gap.SuggestedPatch, &gap.AdminNote, &reviewedBy, &reviewedAt,
		&gap.CreatedAt, &gap.UpdatedAt, &isInsert,
	)
	if err != nil {
		return nil, false, err
	}
	hydrateSupportGapNullable(&gap, citsRaw, reviewedBy, reviewedAt)
	return &gap, isInsert, nil
}

func (r *TeamWorkspaceRepository) ListSupportKBGaps(ctx context.Context, filter service.SupportKBGapListFilter) (*service.SupportKBGapListResult, error) {
	page := filter.Page
	if page < 1 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	empty := &service.SupportKBGapListResult{
		Items:    []service.SupportKBGap{},
		Total:    0,
		Page:     page,
		PageSize: pageSize,
	}
	if r == nil || r.db == nil {
		return empty, nil
	}

	// Counts across statuses (optionally scoped by kb_id)
	var counts service.SupportKBGapCounts
	kbFilter := strings.ToLower(strings.TrimSpace(filter.KBID))
	countQuery := `
		SELECT status, COUNT(*)
		FROM support_kb_gaps
		WHERE ($1 = '' OR kb_id = $1)
		GROUP BY status`
	cRows, err := r.db.QueryContext(ctx, countQuery, kbFilter)
	if err != nil {
		if isUndefinedTableDBError(err) {
			return empty, nil
		}
		return nil, err
	}
	for cRows.Next() {
		var st string
		var cnt int64
		if scanErr := cRows.Scan(&st, &cnt); scanErr != nil {
			_ = cRows.Close()
			return nil, scanErr
		}
		counts.Total += cnt
		switch st {
		case service.SupportGapStatusPending:
			counts.Pending = cnt
		case service.SupportGapStatusApproved:
			counts.Approved = cnt
		case service.SupportGapStatusResolved:
			counts.Resolved = cnt
		case service.SupportGapStatusIgnored:
			counts.Ignored = cnt
		}
	}
	_ = cRows.Close()

	where := make([]string, 0, 4)
	args := make([]any, 0, 6)
	argIdx := 1

	if kbFilter != "" {
		where = append(where, fmt.Sprintf("kb_id = $%d", argIdx))
		args = append(args, kbFilter)
		argIdx++
	}
	if st := strings.TrimSpace(filter.Status); st != "" && st != "all" {
		where = append(where, fmt.Sprintf("status = $%d", argIdx))
		args = append(args, st)
		argIdx++
	}
	if gt := strings.TrimSpace(filter.GapType); gt != "" && gt != "all" {
		where = append(where, fmt.Sprintf("gap_type = $%d", argIdx))
		args = append(args, gt)
		argIdx++
	}
	if q := strings.TrimSpace(filter.Search); q != "" {
		where = append(where, fmt.Sprintf("(user_query ILIKE $%d OR feedback_reason ILIKE $%d OR suggested_doc_path ILIKE $%d OR admin_note ILIKE $%d)", argIdx, argIdx, argIdx, argIdx))
		args = append(args, "%"+q+"%")
		argIdx++
	}

	whereSQL := ""
	if len(where) > 0 {
		whereSQL = "WHERE " + strings.Join(where, " AND ")
	}

	var total int64
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM support_kb_gaps "+whereSQL, args...).Scan(&total); err != nil {
		return nil, err
	}

	offset := (page - 1) * pageSize
	listSQL := fmt.Sprintf(`
		SELECT
			id, kb_id, gap_type, status, normalized_hash, user_query, assistant_reply,
			feedback_reason, retrieval_source, top_score, citations_json, hit_count,
			suggested_doc_path, suggested_patch, admin_note, reviewed_by, reviewed_at,
			created_at, updated_at
		FROM support_kb_gaps
		%s
		ORDER BY
			CASE status WHEN 'pending' THEN 0 WHEN 'approved' THEN 1 WHEN 'resolved' THEN 2 ELSE 3 END ASC,
			hit_count DESC,
			updated_at DESC
		LIMIT $%d OFFSET $%d`, whereSQL, argIdx, argIdx+1)
	args = append(args, pageSize, offset)

	rows, err := r.db.QueryContext(ctx, listSQL, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.SupportKBGap, 0, pageSize)
	for rows.Next() {
		var gap service.SupportKBGap
		var citsRaw []byte
		var reviewedBy sql.NullInt64
		var reviewedAt sql.NullTime
		if scanErr := rows.Scan(
			&gap.ID, &gap.KBID, &gap.GapType, &gap.Status, &gap.NormalizedHash, &gap.UserQuery, &gap.AssistantReply,
			&gap.FeedbackReason, &gap.RetrievalSource, &gap.TopScore, &citsRaw, &gap.HitCount,
			&gap.SuggestedDocPath, &gap.SuggestedPatch, &gap.AdminNote, &reviewedBy, &reviewedAt,
			&gap.CreatedAt, &gap.UpdatedAt,
		); scanErr != nil {
			return nil, scanErr
		}
		hydrateSupportGapNullable(&gap, citsRaw, reviewedBy, reviewedAt)
		items = append(items, gap)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &service.SupportKBGapListResult{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		Counts:   counts,
	}, nil
}

func (r *TeamWorkspaceRepository) ReviewSupportKBGap(ctx context.Context, id int64, actorID int64, in service.SupportKBGapReviewInput) (*service.SupportKBGap, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("database unavailable")
	}
	if id <= 0 {
		return nil, service.ErrSupportGapInvalid
	}
	status := strings.TrimSpace(in.Status)
	if status != "" && !service.IsValidSupportGapStatus(status) {
		return nil, service.ErrSupportGapInvalid
	}

	setClauses := []string{"updated_at = NOW()"}
	args := make([]any, 0, 6)
	argIdx := 1

	if status != "" {
		setClauses = append(setClauses, fmt.Sprintf("status = $%d", argIdx))
		args = append(args, status)
		argIdx++
		if status != service.SupportGapStatusPending {
			setClauses = append(setClauses, fmt.Sprintf("reviewed_by = $%d", argIdx), "reviewed_at = NOW()")
			args = append(args, actorID)
			argIdx++
		}
	}
	if in.SuggestedDocPath != nil {
		setClauses = append(setClauses, fmt.Sprintf("suggested_doc_path = $%d", argIdx))
		args = append(args, strings.TrimSpace(*in.SuggestedDocPath))
		argIdx++
	}
	if in.SuggestedPatch != nil {
		setClauses = append(setClauses, fmt.Sprintf("suggested_patch = $%d", argIdx))
		args = append(args, strings.TrimSpace(*in.SuggestedPatch))
		argIdx++
	}
	if in.AdminNote != nil {
		setClauses = append(setClauses, fmt.Sprintf("admin_note = $%d", argIdx))
		args = append(args, strings.TrimSpace(*in.AdminNote))
		argIdx++
	}

	args = append(args, id)
	query := fmt.Sprintf(`
		UPDATE support_kb_gaps
		SET %s
		WHERE id = $%d
		RETURNING
			id, kb_id, gap_type, status, normalized_hash, user_query, assistant_reply,
			feedback_reason, retrieval_source, top_score, citations_json, hit_count,
			suggested_doc_path, suggested_patch, admin_note, reviewed_by, reviewed_at,
			created_at, updated_at`, strings.Join(setClauses, ", "), argIdx)

	var gap service.SupportKBGap
	var citsRaw []byte
	var reviewedBy sql.NullInt64
	var reviewedAt sql.NullTime
	err := r.db.QueryRowContext(ctx, query, args...).Scan(
		&gap.ID, &gap.KBID, &gap.GapType, &gap.Status, &gap.NormalizedHash, &gap.UserQuery, &gap.AssistantReply,
		&gap.FeedbackReason, &gap.RetrievalSource, &gap.TopScore, &citsRaw, &gap.HitCount,
		&gap.SuggestedDocPath, &gap.SuggestedPatch, &gap.AdminNote, &reviewedBy, &reviewedAt,
		&gap.CreatedAt, &gap.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrSupportGapNotFound
	}
	if err != nil {
		return nil, err
	}
	hydrateSupportGapNullable(&gap, citsRaw, reviewedBy, reviewedAt)
	return &gap, nil
}

func (r *TeamWorkspaceRepository) DeleteSupportKBGap(ctx context.Context, id int64) error {
	if r == nil || r.db == nil {
		return errors.New("database unavailable")
	}
	if id <= 0 {
		return service.ErrSupportGapInvalid
	}
	res, err := r.db.ExecContext(ctx, `DELETE FROM support_kb_gaps WHERE id = $1`, id)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return service.ErrSupportGapNotFound
	}
	return nil
}

func hydrateSupportGapNullable(gap *service.SupportKBGap, citsRaw []byte, reviewedBy sql.NullInt64, reviewedAt sql.NullTime) {
	gap.Citations = []service.SupportKBGapCitation{}
	if len(citsRaw) > 0 {
		_ = json.Unmarshal(citsRaw, &gap.Citations)
	}
	if reviewedBy.Valid {
		v := reviewedBy.Int64
		gap.ReviewedBy = &v
	}
	if reviewedAt.Valid {
		t := reviewedAt.Time
		gap.ReviewedAt = &t
	}
}

func collectAdminSupportGapReminders(ctx context.Context, q teamQueryer, in pendingReminderCollectInput) ([]service.PendingReminderItem, error) {
	if !in.isSiteAdmin {
		return nil, nil
	}
	var count int64
	err := q.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM support_kb_gaps
		WHERE status = 'pending'`).Scan(&count)
	if err != nil {
		if isUndefinedTableDBError(err) {
			return nil, nil
		}
		return nil, err
	}
	if count <= 0 {
		return nil, nil
	}
	return []service.PendingReminderItem{
		{
			Key:        service.ReminderKeyAdminSupportKBGaps,
			Scope:      service.ReminderScopeAdmin,
			TargetPath: "/admin/support-kb",
			Count:      count,
		},
	}, nil
}

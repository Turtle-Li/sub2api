package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.TeamVoiceQuotaStore = (*TeamWorkspaceRepository)(nil)

const maxPendingVoiceQuotaRequestsPerMember = 5

func teamPrincipalVoiceCapacityTx(ctx context.Context, q teamQueryer, principalUID int64) (level int, maxVoices int, err error) {
	err = q.QueryRowContext(ctx, `SELECT COALESCE(ums.level, 0),
		COALESCE(mt.max_custom_voices, COALESCE(ums.level, 0))
		FROM users u
		LEFT JOIN user_membership_status ums ON ums.user_id = u.id
		LEFT JOIN membership_tiers mt ON mt.level = ums.level
		WHERE u.id = $1`, principalUID).Scan(&level, &maxVoices)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	if maxVoices < 0 {
		maxVoices = 0
	}
	return level, maxVoices, err
}

func teamVoiceUsageCountsTx(ctx context.Context, q teamQueryer, teamID int64) (usedVoices, reservedGrants, pendingRequests, pendingUpstreamDeletes int, err error) {
	if err = q.QueryRowContext(ctx, `SELECT
		COUNT(*) FILTER (WHERE deleted_at IS NULL AND status IN ('pending','ready','pending_reconcile')),
		COUNT(*) FILTER (WHERE status = 'disabled_locally' AND upstream_voice_id <> '')
		FROM user_custom_voices
		WHERE team_id = $1`, teamID).Scan(&usedVoices, &pendingUpstreamDeletes); err != nil {
		return 0, 0, 0, 0, err
	}
	if err = q.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(approved_count - consumed_count) FILTER (WHERE status = 'approved' AND revoked_at IS NULL AND consumed_count < approved_count), 0),
		COUNT(*) FILTER (WHERE status = 'pending')
		FROM team_voice_quota_requests
		WHERE team_id = $1`, teamID).Scan(&reservedGrants, &pendingRequests); err != nil {
		return 0, 0, 0, 0, err
	}
	return usedVoices, reservedGrants, pendingRequests, pendingUpstreamDeletes, nil
}

// revokeMemberTeamVoiceGrantsTx revokes any unconsumed approved voice grants, stamps revoked_at on
// already-consumed grants (so an in-flight 4xx enrollment refund can NEVER reactivate them),
// and rejects pending voice quota requests when a member is suspended, removed, or the team is archived.
func revokeMemberTeamVoiceGrantsTx(ctx context.Context, tx *sql.Tx, teamID, memberUserID int64, reason string) error {
	if teamID <= 0 || memberUserID <= 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE team_voice_quota_requests
		SET status = CASE WHEN consumed_count > 0 THEN 'consumed' ELSE 'revoked' END,
		    approved_count = consumed_count,
		    revoked_at = COALESCE(revoked_at, NOW()),
		    review_note = CASE WHEN review_note = '' THEN $3 ELSE review_note END,
		    updated_at = NOW()
		WHERE team_id = $1 AND requester_user_id = $2
		  AND revoked_at IS NULL
		  AND status IN ('approved', 'consumed')`,
		teamID, memberUserID, reason); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE team_voice_quota_requests
		SET status = 'rejected',
		    revoked_at = COALESCE(revoked_at, NOW()),
		    review_note = CASE WHEN review_note = '' THEN $3 ELSE review_note END,
		    reviewed_at = COALESCE(reviewed_at, NOW()),
		    updated_at = NOW()
		WHERE team_id = $1 AND requester_user_id = $2 AND status = 'pending'`,
		teamID, memberUserID, reason); err != nil {
		return err
	}
	return nil
}

func (r *TeamWorkspaceRepository) GetTeamVoiceWorkspace(ctx context.Context, teamID, actor int64) (*service.TeamVoiceWorkspaceView, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, false, false)
	if err != nil {
		return nil, err
	}
	level, maxVoices, err := teamPrincipalVoiceCapacityTx(ctx, r.db, a.principalID)
	if err != nil {
		return nil, err
	}
	usedVoices, reservedGrants, pendingRequests, pendingUpstreamDeletes, err := teamVoiceUsageCountsTx(ctx, r.db, teamID)
	if err != nil {
		return nil, err
	}
	var myAvailableGrants int
	if err := r.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(approved_count - consumed_count), 0)
		FROM team_voice_quota_requests
		WHERE team_id = $1 AND requester_user_id = $2 AND status = 'approved' AND revoked_at IS NULL AND consumed_count < approved_count`,
		teamID, actor).Scan(&myAvailableGrants); err != nil {
		return nil, err
	}
	avail := maxVoices - usedVoices - reservedGrants
	if avail < 0 {
		avail = 0
	}

	// Managers see disabled_locally records as well so they can retry upstream cleanup;
	// regular members only see live team shared voices.
	voiceWhere := `v.team_id = $1 AND v.deleted_at IS NULL AND v.status IN ('pending','ready','pending_reconcile')`
	if a.manager() {
		voiceWhere = `v.team_id = $1 AND ((v.deleted_at IS NULL AND v.status IN ('pending','ready','pending_reconcile')) OR (v.status = 'disabled_locally' AND v.upstream_voice_id <> ''))`
	}
	voiceRows, err := r.db.QueryContext(ctx, `SELECT
		v.public_id, v.team_id, v.account_id, v.upstream_voice_id, v.provider, v.platform,
		v.target_model, v.preferred_name, COALESCE(v.description, ''), COALESCE(v.language, ''),
		v.status, v.created_by_user_id, COALESCE(NULLIF(u.username, ''), u.email, ''),
		v.team_voice_grant_id, v.created_at, v.updated_at
		FROM user_custom_voices v
		LEFT JOIN users u ON u.id = v.created_by_user_id
		WHERE `+voiceWhere+`
		ORDER BY CASE WHEN v.status = 'disabled_locally' THEN 1 ELSE 0 END ASC, v.created_at DESC, v.id DESC
		LIMIT 200`, teamID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = voiceRows.Close() }()

	voices := make([]service.TeamVoiceAsset, 0)
	for voiceRows.Next() {
		var (
			item      service.TeamVoiceAsset
			createdBy sql.NullInt64
			grantID   sql.NullInt64
		)
		if err := voiceRows.Scan(
			&item.PublicID, &item.TeamID, &item.AccountID, &item.UpstreamVoiceID, &item.Provider, &item.Platform,
			&item.TargetModel, &item.Name, &item.Description, &item.Language,
			&item.Status, &createdBy, &item.CreatedByName,
			&grantID, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		item.VoiceID = item.PublicID
		if createdBy.Valid {
			v := createdBy.Int64
			item.CreatedByUserID = &v
		}
		if grantID.Valid {
			v := grantID.Int64
			item.GrantID = &v
		}
		voices = append(voices, item)
	}
	if err := voiceRows.Err(); err != nil {
		return nil, err
	}

	reqQuery := `SELECT
		r.id, r.team_id, r.requester_user_id,
		COALESCE(NULLIF(ru.username, ''), ru.email, ''), COALESCE(ru.email, ''),
		r.requested_count, r.approved_count, r.consumed_count, r.status,
		r.purpose, r.review_note, r.reviewed_by,
		COALESCE(NULLIF(au.username, ''), au.email, ''), r.reviewed_at, r.revoked_at,
		r.created_at, r.updated_at
		FROM team_voice_quota_requests r
		LEFT JOIN users ru ON ru.id = r.requester_user_id
		LEFT JOIN users au ON au.id = r.reviewed_by
		WHERE r.team_id = $1`
	reqArgs := []any{teamID}
	if !a.manager() {
		reqQuery += ` AND r.requester_user_id = $2`
		reqArgs = append(reqArgs, actor)
	}
	reqQuery += ` ORDER BY CASE WHEN r.status = 'pending' THEN 0 WHEN r.status = 'approved' THEN 1 ELSE 2 END ASC, r.created_at DESC, r.id DESC LIMIT 100`

	reqRows, err := r.db.QueryContext(ctx, reqQuery, reqArgs...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = reqRows.Close() }()

	requests := make([]service.TeamVoiceQuotaRequest, 0)
	for reqRows.Next() {
		rec, err := scanTeamVoiceQuotaRequest(reqRows)
		if err != nil {
			return nil, err
		}
		requests = append(requests, rec)
	}
	if err := reqRows.Err(); err != nil {
		return nil, err
	}

	return &service.TeamVoiceWorkspaceView{
		Summary: service.TeamVoiceQuotaSummary{
			TeamID:                 teamID,
			MembershipLevel:        level,
			MaxVoices:              maxVoices,
			UsedVoices:             usedVoices,
			ReservedGrants:         reservedGrants,
			AvailableVoices:        avail,
			PendingRequests:        pendingRequests,
			PendingUpstreamDeletes: pendingUpstreamDeletes,
			MyAvailableGrants:      myAvailableGrants,
			CanManage:              a.manager(),
		},
		Voices:   voices,
		Requests: requests,
	}, nil
}

func scanTeamVoiceQuotaRequest(scanner interface{ Scan(dest ...any) error }) (service.TeamVoiceQuotaRequest, error) {
	var (
		rec        service.TeamVoiceQuotaRequest
		reviewedBy sql.NullInt64
		reviewedAt sql.NullTime
		revokedAt  sql.NullTime
	)
	if err := scanner.Scan(
		&rec.ID, &rec.TeamID, &rec.RequesterUserID,
		&rec.RequesterName, &rec.RequesterEmail,
		&rec.RequestedCount, &rec.ApprovedCount, &rec.ConsumedCount, &rec.Status,
		&rec.Purpose, &rec.ReviewNote, &reviewedBy,
		&rec.ReviewerName, &reviewedAt, &revokedAt,
		&rec.CreatedAt, &rec.UpdatedAt,
	); err != nil {
		return rec, err
	}
	if reviewedBy.Valid {
		v := reviewedBy.Int64
		rec.ReviewedBy = &v
	}
	if reviewedAt.Valid {
		t := reviewedAt.Time
		rec.ReviewedAt = &t
	}
	if revokedAt.Valid {
		t := revokedAt.Time
		rec.RevokedAt = &t
	}
	if !revokedAt.Valid && rec.Status == "approved" && rec.ApprovedCount > rec.ConsumedCount {
		rec.RemainingCount = rec.ApprovedCount - rec.ConsumedCount
	}
	rec.CanRevoke = !revokedAt.Valid && (rec.Status == "approved" || rec.Status == "consumed")
	return rec, nil
}

func (r *TeamWorkspaceRepository) CreateTeamVoiceQuotaRequest(ctx context.Context, teamID, actor int64, input service.TeamVoiceQuotaRequestCreate) (*service.TeamVoiceQuotaRequest, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	var out service.TeamVoiceQuotaRequest
	err := r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}
		var pendingCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_voice_quota_requests
			WHERE team_id = $1 AND requester_user_id = $2 AND status = 'pending'`, teamID, actor).Scan(&pendingCount); err != nil {
			return err
		}
		if pendingCount >= maxPendingVoiceQuotaRequestsPerMember {
			return service.ErrTeamVoiceRequestLimit
		}
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO team_voice_quota_requests
			(team_id, requester_user_id, requested_count, purpose, status)
			VALUES ($1, $2, $3, $4, 'pending')
			RETURNING id`, teamID, actor, input.RequestedCount, input.Purpose).Scan(&id); err != nil {
			return err
		}
		if err := teamAudit(ctx, tx, teamID, actor, "team.voice_quota.request", "team_voice_quota_request", id); err != nil {
			return err
		}
		out, err = readTeamVoiceQuotaRequestByIDTx(ctx, tx, teamID, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *TeamWorkspaceRepository) ReviewTeamVoiceQuotaRequest(ctx context.Context, teamID, actor, requestID int64, input service.TeamVoiceQuotaRequestReview) (*service.TeamVoiceQuotaRequest, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	var out service.TeamVoiceQuotaRequest
	err := r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if !a.manager() {
			return service.ErrTeamForbidden
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}

		var requesterID int64
		var requestedCount int
		var status string
		err = tx.QueryRowContext(ctx, `SELECT requester_user_id, requested_count, status
			FROM team_voice_quota_requests
			WHERE id = $1 AND team_id = $2
			FOR UPDATE`, requestID, teamID).Scan(&requesterID, &requestedCount, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamVoiceRequestNotFound
		}
		if err != nil {
			return err
		}
		if status != "pending" {
			return service.ErrTeamVoiceRequestStateConflict
		}

		if input.Action == "reject" {
			if _, err := tx.ExecContext(ctx, `UPDATE team_voice_quota_requests
				SET status = 'rejected', review_note = $3, reviewed_by = $4, reviewed_at = NOW(), updated_at = NOW()
				WHERE id = $1 AND team_id = $2`, requestID, teamID, input.ReviewNote, actor); err != nil {
				return err
			}
			if err := teamAudit(ctx, tx, teamID, actor, "team.voice_quota.reject", "team_voice_quota_request", requestID); err != nil {
				return err
			}
			out, err = readTeamVoiceQuotaRequestByIDTx(ctx, tx, teamID, requestID)
			return err
		}

		// Approve path: verify requester is still an active member and enforce team total capacity atomically.
		var memberActive bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM team_members m
			JOIN users u ON u.id = m.user_id
			WHERE m.team_id = $1 AND m.user_id = $2 AND m.status = 'active'
			  AND u.status = 'active' AND u.deleted_at IS NULL
		)`, teamID, requesterID).Scan(&memberActive); err != nil {
			return err
		}
		if !memberActive {
			return service.ErrTeamConflict
		}

		approveCount := requestedCount
		if input.ApprovedCount != nil {
			approveCount = *input.ApprovedCount
		}
		if approveCount < 1 || approveCount > requestedCount {
			return service.ErrTeamInvalid
		}

		_, maxVoices, err := teamPrincipalVoiceCapacityTx(ctx, tx, a.principalID)
		if err != nil {
			return err
		}
		usedVoices, reservedGrants, _, _, err := teamVoiceUsageCountsTx(ctx, tx, teamID)
		if err != nil {
			return err
		}
		if usedVoices+reservedGrants+approveCount > maxVoices {
			return service.ErrTeamVoiceQuotaExhausted
		}

		if _, err := tx.ExecContext(ctx, `UPDATE team_voice_quota_requests
			SET status = 'approved', approved_count = $3, review_note = $4,
			    reviewed_by = $5, reviewed_at = NOW(), updated_at = NOW()
			WHERE id = $1 AND team_id = $2`, requestID, teamID, approveCount, input.ReviewNote, actor); err != nil {
			return err
		}
		if err := teamAudit(ctx, tx, teamID, actor, "team.voice_quota.approve", "team_voice_quota_request", requestID); err != nil {
			return err
		}
		out, err = readTeamVoiceQuotaRequestByIDTx(ctx, tx, teamID, requestID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *TeamWorkspaceRepository) RevokeTeamVoiceQuotaRequest(ctx context.Context, teamID, actor, requestID int64, note string) (*service.TeamVoiceQuotaRequest, error) {
	note = strings.TrimSpace(note)
	var out service.TeamVoiceQuotaRequest
	err := r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if !a.manager() {
			return service.ErrTeamForbidden
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}
		var status string
		var approvedCount, consumedCount int
		var revokedAt sql.NullTime
		err = tx.QueryRowContext(ctx, `SELECT status, approved_count, consumed_count, revoked_at
			FROM team_voice_quota_requests
			WHERE id = $1 AND team_id = $2
			FOR UPDATE`, requestID, teamID).Scan(&status, &approvedCount, &consumedCount, &revokedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamVoiceRequestNotFound
		}
		if err != nil {
			return err
		}
		// Allow revoking both partially-unused 'approved' grants AND fully-occupied in-flight 'consumed'
		// grants (as long as not already revoked): marking revoked_at prevents any subsequent 4xx
		// enrollment refund from reviving the grant into 'approved' without reclaiming already-ready voices.
		if revokedAt.Valid || (status != "approved" && status != "consumed") {
			return service.ErrTeamVoiceRequestStateConflict
		}
		nextStatus := "revoked"
		if consumedCount > 0 {
			nextStatus = "consumed"
		}
		if _, err := tx.ExecContext(ctx, `UPDATE team_voice_quota_requests
			SET status = $3, approved_count = consumed_count,
			    revoked_at = COALESCE(revoked_at, NOW()),
			    review_note = CASE WHEN $4 <> '' THEN $4 ELSE review_note END,
			    reviewed_by = $5, reviewed_at = NOW(), updated_at = NOW()
			WHERE id = $1 AND team_id = $2`, requestID, teamID, nextStatus, note, actor); err != nil {
			return err
		}
		if err := teamAudit(ctx, tx, teamID, actor, "team.voice_quota.revoke", "team_voice_quota_request", requestID); err != nil {
			return err
		}
		out, err = readTeamVoiceQuotaRequestByIDTx(ctx, tx, teamID, requestID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *TeamWorkspaceRepository) GetTeamVoiceForAdminAction(ctx context.Context, teamID, actor int64, voiceID string) (*service.TeamVoiceAsset, error) {
	a, err := readTeamAccess(ctx, r.db, teamID, actor, false, false)
	if err != nil {
		return nil, err
	}
	if !a.manager() {
		return nil, service.ErrTeamForbidden
	}
	trimmed := strings.TrimSpace(voiceID)
	if trimmed == "" {
		return nil, service.ErrCustomVoiceNotFound
	}
	var (
		item      service.TeamVoiceAsset
		createdBy sql.NullInt64
		grantID   sql.NullInt64
	)
	err = r.db.QueryRowContext(ctx, `SELECT
		v.public_id, v.team_id, v.account_id, v.upstream_voice_id, v.provider, v.platform,
		v.target_model, v.preferred_name, COALESCE(v.description, ''), COALESCE(v.language, ''),
		v.status, v.created_by_user_id, COALESCE(NULLIF(u.username, ''), u.email, ''),
		v.team_voice_grant_id, v.created_at, v.updated_at
		FROM user_custom_voices v
		LEFT JOIN users u ON u.id = v.created_by_user_id
		WHERE v.team_id = $1
		  AND (v.public_id = $2 OR v.upstream_voice_id = $2)
		  AND ((v.deleted_at IS NULL AND v.status IN ('ready','pending_reconcile')) OR v.status = 'disabled_locally')
		ORDER BY v.id DESC
		LIMIT 1`, teamID, trimmed).Scan(
		&item.PublicID, &item.TeamID, &item.AccountID, &item.UpstreamVoiceID, &item.Provider, &item.Platform,
		&item.TargetModel, &item.Name, &item.Description, &item.Language,
		&item.Status, &createdBy, &item.CreatedByName,
		&grantID, &item.CreatedAt, &item.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrCustomVoiceNotFound
	}
	if err != nil {
		return nil, err
	}
	item.VoiceID = item.PublicID
	if createdBy.Valid {
		v := createdBy.Int64
		item.CreatedByUserID = &v
	}
	if grantID.Valid {
		v := grantID.Int64
		item.GrantID = &v
	}
	return &item, nil
}

func (r *TeamWorkspaceRepository) FinalizeTeamVoiceDeletion(ctx context.Context, teamID, actor int64, publicID, expectedStatus string, upstreamErased bool) error {
	if expectedStatus != "ready" && expectedStatus != "disabled_locally" {
		return service.ErrTeamVoiceRequestStateConflict
	}
	return r.write(ctx, func(tx *sql.Tx) error {
		a, err := readTeamAccess(ctx, tx, teamID, actor, false, true)
		if err != nil {
			return err
		}
		if !a.manager() {
			return service.ErrTeamForbidden
		}
		nextStatus := "disabled_locally"
		if upstreamErased {
			nextStatus = "deleted"
		}
		// Strict source-state CAS prevents delete / retry-upstream-delete from ever clobbering
		// in-flight pending or pending_reconcile voice rows.
		var voiceRowID int64
		err = tx.QueryRowContext(ctx, `UPDATE user_custom_voices
			SET status = $3,
			    deleted_at = COALESCE(deleted_at, NOW()),
			    updated_at = NOW()
			WHERE team_id = $1 AND public_id = $2
			  AND status = $4
			  AND (($4 = 'ready' AND deleted_at IS NULL) OR $4 = 'disabled_locally')
			RETURNING id`, teamID, publicID, nextStatus, expectedStatus).Scan(&voiceRowID)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamVoiceRequestStateConflict
		}
		if err != nil {
			return err
		}
		action := "team.voice.disable_pending_upstream"
		if upstreamErased {
			action = "team.voice.delete"
		}
		return teamAudit(ctx, tx, teamID, actor, action, "custom_voice", voiceRowID)
	})
}

func readTeamVoiceQuotaRequestByIDTx(ctx context.Context, q teamQueryer, teamID, requestID int64) (service.TeamVoiceQuotaRequest, error) {
	row := q.QueryRowContext(ctx, `SELECT
		r.id, r.team_id, r.requester_user_id,
		COALESCE(NULLIF(ru.username, ''), ru.email, ''), COALESCE(ru.email, ''),
		r.requested_count, r.approved_count, r.consumed_count, r.status,
		r.purpose, r.review_note, r.reviewed_by,
		COALESCE(NULLIF(au.username, ''), au.email, ''), r.reviewed_at, r.revoked_at,
		r.created_at, r.updated_at
		FROM team_voice_quota_requests r
		LEFT JOIN users ru ON ru.id = r.requester_user_id
		LEFT JOIN users au ON au.id = r.reviewed_by
		WHERE r.id = $1 AND r.team_id = $2`, requestID, teamID)
	return scanTeamVoiceQuotaRequest(row)
}

// Unused time import guard for nullable time scanning.
var _ = time.Time{}

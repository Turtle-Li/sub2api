package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var (
	_ service.TeamVoiceQuotaStore           = (*TeamWorkspaceRepository)(nil)
	_ service.TeamVoiceCapacityRequestStore = (*TeamWorkspaceRepository)(nil)
)

const maxPendingVoiceQuotaRequestsPerMember = 5

func teamEffectiveVoiceCapacityTx(ctx context.Context, q teamQueryer, teamID, principalUID int64) (level, baseLimit, membershipLimit, effectiveMax int, err error) {
	err = q.QueryRowContext(ctx, `SELECT
		COALESCE(ums.level, 0),
		COALESCE(t.max_custom_voices, $3),
		COALESCE(mt.max_custom_voices, COALESCE(ums.level, 0))
		FROM teams t
		JOIN users u ON u.id = COALESCE(NULLIF($2, 0), t.principal_user_id)
		LEFT JOIN user_membership_status ums ON ums.user_id = u.id
		LEFT JOIN membership_tiers mt ON mt.level = ums.level
		WHERE t.id = $1`, teamID, principalUID, service.DefaultTeamMaxCustomVoices).Scan(&level, &baseLimit, &membershipLimit)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, 0, 0, nil
	}
	if err != nil {
		return 0, 0, 0, 0, err
	}
	if baseLimit < 0 {
		baseLimit = 0
	}
	if membershipLimit < 0 {
		membershipLimit = 0
	}
	if baseLimit == 0 {
		effectiveMax = 0
	} else {
		effectiveMax = max(baseLimit, membershipLimit)
	}
	return level, baseLimit, membershipLimit, effectiveMax, nil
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
	level, baseMaxVoices, membershipMaxVoices, maxVoices, err := teamEffectiveVoiceCapacityTx(ctx, r.db, teamID, a.principalID)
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

	var capacityRequests []service.TeamVoiceCapacityRequest
	var pendingCapacityReq *service.TeamVoiceCapacityRequest
	if a.manager() {
		capRows, capErr := r.db.QueryContext(ctx, `SELECT
			r.id, r.team_id, COALESCE(t.name, ''), r.requester_user_id,
			COALESCE(NULLIF(ru.username, ''), ru.email, ''), COALESCE(ru.email, ''),
			r.current_limit, r.requested_limit, r.approved_limit, r.reason, r.status,
			r.review_note, r.reviewed_by, COALESCE(NULLIF(au.username, ''), au.email, ''), r.reviewed_at,
			r.created_at, r.updated_at
			FROM team_voice_capacity_requests r
			JOIN teams t ON t.id = r.team_id
			LEFT JOIN users ru ON ru.id = r.requester_user_id
			LEFT JOIN users au ON au.id = r.reviewed_by
			WHERE r.team_id = $1
			ORDER BY CASE WHEN r.status = 'pending' THEN 0 ELSE 1 END ASC, r.created_at DESC, r.id DESC
			LIMIT 20`, teamID)
		if capErr == nil {
			defer func() { _ = capRows.Close() }()
			for capRows.Next() {
				item, scanErr := scanTeamVoiceCapacityRequest(capRows)
				if scanErr != nil {
					return nil, scanErr
				}
				if item.Status == "pending" && pendingCapacityReq == nil {
					cp := item
					pendingCapacityReq = &cp
				}
				capacityRequests = append(capacityRequests, item)
			}
			if err := capRows.Err(); err != nil {
				return nil, err
			}
		} else if !isUndefinedTableDBError(capErr) {
			return nil, capErr
		}
	}

	return &service.TeamVoiceWorkspaceView{
		Summary: service.TeamVoiceQuotaSummary{
			TeamID:                 teamID,
			MembershipLevel:        level,
			BaseMaxVoices:          baseMaxVoices,
			MembershipMaxVoices:    membershipMaxVoices,
			MaxVoices:              maxVoices,
			UsedVoices:             usedVoices,
			ReservedGrants:         reservedGrants,
			AvailableVoices:        avail,
			PendingRequests:        pendingRequests,
			PendingUpstreamDeletes: pendingUpstreamDeletes,
			MyAvailableGrants:      myAvailableGrants,
			CanManage:              a.manager(),
			PendingCapacityRequest: pendingCapacityReq,
		},
		Voices:           voices,
		Requests:         requests,
		CapacityRequests: capacityRequests,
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

		_, _, _, maxVoices, err := teamEffectiveVoiceCapacityTx(ctx, tx, teamID, a.principalID)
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

func scanTeamVoiceCapacityRequest(scanner interface{ Scan(dest ...any) error }) (service.TeamVoiceCapacityRequest, error) {
	var (
		rec           service.TeamVoiceCapacityRequest
		approvedLimit sql.NullInt64
		reviewedBy    sql.NullInt64
		reviewedAt    sql.NullTime
	)
	if err := scanner.Scan(
		&rec.ID, &rec.TeamID, &rec.TeamName, &rec.RequesterUserID,
		&rec.RequesterName, &rec.RequesterEmail,
		&rec.CurrentLimit, &rec.RequestedLimit, &approvedLimit, &rec.Reason, &rec.Status,
		&rec.ReviewNote, &reviewedBy, &rec.ReviewerName, &reviewedAt,
		&rec.CreatedAt, &rec.UpdatedAt,
	); err != nil {
		return rec, err
	}
	if approvedLimit.Valid {
		v := int(approvedLimit.Int64)
		rec.ApprovedLimit = &v
	}
	if reviewedBy.Valid {
		v := reviewedBy.Int64
		rec.ReviewedBy = &v
	}
	if reviewedAt.Valid {
		t := reviewedAt.Time
		rec.ReviewedAt = &t
	}
	return rec, nil
}

func readTeamVoiceCapacityRequestByIDTx(ctx context.Context, q teamQueryer, requestID int64) (service.TeamVoiceCapacityRequest, error) {
	row := q.QueryRowContext(ctx, `SELECT
		r.id, r.team_id, COALESCE(t.name, ''), r.requester_user_id,
		COALESCE(NULLIF(ru.username, ''), ru.email, ''), COALESCE(ru.email, ''),
		r.current_limit, r.requested_limit, r.approved_limit, r.reason, r.status,
		r.review_note, r.reviewed_by, COALESCE(NULLIF(au.username, ''), au.email, ''), r.reviewed_at,
		r.created_at, r.updated_at
		FROM team_voice_capacity_requests r
		JOIN teams t ON t.id = r.team_id
		LEFT JOIN users ru ON ru.id = r.requester_user_id
		LEFT JOIN users au ON au.id = r.reviewed_by
		WHERE r.id = $1`, requestID)
	return scanTeamVoiceCapacityRequest(row)
}

func (r *TeamWorkspaceRepository) CreateTeamVoiceCapacityRequest(ctx context.Context, teamID, actor int64, input service.TeamVoiceCapacityRequestCreate) (*service.TeamVoiceCapacityRequest, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	var out service.TeamVoiceCapacityRequest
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
		_, _, _, currentEffective, err := teamEffectiveVoiceCapacityTx(ctx, tx, teamID, a.principalID)
		if err != nil {
			return err
		}
		if input.RequestedLimit <= currentEffective {
			return service.ErrTeamVoiceCapacityLimitNotHigher
		}
		var hasPending bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM team_voice_capacity_requests
			WHERE team_id = $1 AND status = 'pending'
		)`, teamID).Scan(&hasPending); err != nil {
			return err
		}
		if hasPending {
			return service.ErrTeamVoiceCapacityRequestPending
		}
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO team_voice_capacity_requests
			(team_id, requester_user_id, current_limit, requested_limit, reason, status)
			VALUES ($1, $2, $3, $4, $5, 'pending')
			RETURNING id`, teamID, actor, currentEffective, input.RequestedLimit, input.Reason).Scan(&id); err != nil {
			return err
		}
		if err := teamAudit(ctx, tx, teamID, actor, "team.voice_capacity.request", "team_voice_capacity_request", id); err != nil {
			return err
		}
		out, err = readTeamVoiceCapacityRequestByIDTx(ctx, tx, id)
		return err
	})
	if err != nil {
		if errors.Is(err, service.ErrTeamConflict) {
			return nil, service.ErrTeamVoiceCapacityRequestPending
		}
		return nil, err
	}
	return &out, nil
}

func (r *TeamWorkspaceRepository) CancelTeamVoiceCapacityRequest(ctx context.Context, teamID, actor, requestID int64) (*service.TeamVoiceCapacityRequest, error) {
	var out service.TeamVoiceCapacityRequest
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
		err = tx.QueryRowContext(ctx, `SELECT status FROM team_voice_capacity_requests
			WHERE id = $1 AND team_id = $2 FOR UPDATE`, requestID, teamID).Scan(&status)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamVoiceCapacityRequestNotFound
		}
		if err != nil {
			return err
		}
		if status != "pending" {
			return service.ErrTeamVoiceCapacityRequestStateConflict
		}
		if _, err := tx.ExecContext(ctx, `UPDATE team_voice_capacity_requests
			SET status = 'cancelled', updated_at = NOW()
			WHERE id = $1 AND team_id = $2`, requestID, teamID); err != nil {
			return err
		}
		if err := teamAudit(ctx, tx, teamID, actor, "team.voice_capacity.cancel", "team_voice_capacity_request", requestID); err != nil {
			return err
		}
		out, err = readTeamVoiceCapacityRequestByIDTx(ctx, tx, requestID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *TeamWorkspaceRepository) ListAdminTeamVoiceCapacityRequests(ctx context.Context, status string, limit int) ([]service.TeamVoiceCapacityRequest, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	normalizedStatus := strings.ToLower(strings.TrimSpace(status))
	query := `SELECT
		r.id, r.team_id, COALESCE(t.name, ''), r.requester_user_id,
		COALESCE(NULLIF(ru.username, ''), ru.email, ''), COALESCE(ru.email, ''),
		r.current_limit, r.requested_limit, r.approved_limit, r.reason, r.status,
		r.review_note, r.reviewed_by, COALESCE(NULLIF(au.username, ''), au.email, ''), r.reviewed_at,
		r.created_at, r.updated_at
		FROM team_voice_capacity_requests r
		JOIN teams t ON t.id = r.team_id
		LEFT JOIN users ru ON ru.id = r.requester_user_id
		LEFT JOIN users au ON au.id = r.reviewed_by`
	args := []any{}
	if normalizedStatus != "" && normalizedStatus != "all" {
		query += ` WHERE r.status = $1`
		args = append(args, normalizedStatus)
	}
	query += ` ORDER BY CASE WHEN r.status = 'pending' THEN 0 ELSE 1 END ASC, r.created_at DESC, r.id DESC`
	if len(args) == 0 {
		query += ` LIMIT $1`
	} else {
		query += ` LIMIT $2`
	}
	args = append(args, limit)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		if isUndefinedTableDBError(err) {
			return []service.TeamVoiceCapacityRequest{}, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]service.TeamVoiceCapacityRequest, 0)
	for rows.Next() {
		item, scanErr := scanTeamVoiceCapacityRequest(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *TeamWorkspaceRepository) ReviewAdminTeamVoiceCapacityRequest(ctx context.Context, adminActor, requestID int64, input service.TeamVoiceCapacityRequestReview) (*service.TeamVoiceCapacityRequest, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	var out service.TeamVoiceCapacityRequest
	err := r.write(ctx, func(tx *sql.Tx) error {
		var teamID int64
		err := tx.QueryRowContext(ctx, `SELECT team_id FROM team_voice_capacity_requests WHERE id = $1`, requestID).Scan(&teamID)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamVoiceCapacityRequestNotFound
		}
		if err != nil {
			return err
		}
		// Canonical lock order: lock teams row first, then request row.
		a, err := readTeamAccess(ctx, tx, teamID, adminActor, true, true)
		if err != nil {
			return err
		}
		if a.role != "site_admin" {
			return service.ErrTeamForbidden
		}
		var requestedLimit int
		var status string
		err = tx.QueryRowContext(ctx, `SELECT requested_limit, status
			FROM team_voice_capacity_requests
			WHERE id = $1 AND team_id = $2
			FOR UPDATE`, requestID, teamID).Scan(&requestedLimit, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrTeamVoiceCapacityRequestNotFound
		}
		if err != nil {
			return err
		}
		if status != "pending" {
			return service.ErrTeamVoiceCapacityRequestStateConflict
		}
		if input.Action == "reject" {
			if _, err := tx.ExecContext(ctx, `UPDATE team_voice_capacity_requests
				SET status = 'rejected', review_note = $2, reviewed_by = $3, reviewed_at = NOW(), updated_at = NOW()
				WHERE id = $1`, requestID, input.ReviewNote, adminActor); err != nil {
				return err
			}
			if err := teamAudit(ctx, tx, teamID, adminActor, "team.voice_capacity.reject", "team_voice_capacity_request", requestID); err != nil {
				return err
			}
			out, err = readTeamVoiceCapacityRequestByIDTx(ctx, tx, requestID)
			return err
		}
		if a.status != "active" {
			return service.ErrTeamInactive
		}
		approvedLimit := requestedLimit
		if input.ApprovedLimit != nil {
			approvedLimit = *input.ApprovedLimit
		}
		if approvedLimit < 1 || approvedLimit > 200 {
			return service.ErrTeamInvalid
		}
		if _, err := tx.ExecContext(ctx, `UPDATE teams
			SET max_custom_voices = GREATEST(max_custom_voices, $2), updated_at = NOW()
			WHERE id = $1`, teamID, approvedLimit); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE team_voice_capacity_requests
			SET status = 'approved', approved_limit = $2, review_note = $3,
			    reviewed_by = $4, reviewed_at = NOW(), updated_at = NOW()
			WHERE id = $1`, requestID, approvedLimit, input.ReviewNote, adminActor); err != nil {
			return err
		}
		if err := teamAudit(ctx, tx, teamID, adminActor, "team.voice_capacity.approve", "team_voice_capacity_request", requestID); err != nil {
			return err
		}
		out, err = readTeamVoiceCapacityRequestByIDTx(ctx, tx, requestID)
		return err
	})
	if err != nil {
		return nil, err
	}
	service.InvalidateAllCLITeamBillingCache()
	return &out, nil
}

// Unused time import guard for nullable time scanning.
var _ = time.Time{}

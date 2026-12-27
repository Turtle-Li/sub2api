package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const (
	occupiedVoice               = `deleted_at IS NULL AND status IN ('pending','ready','pending_reconcile')`
	occupiedUpstreamSlot        = `((deleted_at IS NULL AND status IN ('pending','ready','pending_reconcile')) OR (status = 'disabled_locally' AND upstream_voice_id <> ''))`
	occupiedUpstreamSlotAliased = `((v.deleted_at IS NULL AND v.status IN ('pending','ready','pending_reconcile')) OR (v.status = 'disabled_locally' AND v.upstream_voice_id <> ''))`
)

// CLI receipts require a real OAuth grant FK. JWT enrollments instead use the
// existing idempotency table, with a per-user scope and no expiring lease: even
// a crashed, unconfirmed submission must never be automatically reclaimed.
func webVoiceScope(userID int64) string {
	return service.WebVoiceEnrollOperation + ":" + strconv.FormatInt(userID, 10)
}

func (r *cliOAuthRepository) claimWebVoice(ctx context.Context, k service.CLIPaidKey, resource string) (v service.CLIPaidReceipt, owned bool, err error) {
	scope := webVoiceScope(k.UserID)
	res, err := r.db.ExecContext(ctx, `INSERT INTO idempotency_records(scope,idempotency_key_hash,request_fingerprint,status,response_body,expires_at)
		VALUES($1,$2,$3,'in_progress',$4,'9999-12-31 00:00:00+00') ON CONFLICT(scope,idempotency_key_hash) DO NOTHING`, scope, k.KeyHash, k.RequestHash, resource)
	if err != nil {
		return v, false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 1 {
		return v, n == 1, err
	}
	var body string
	err = r.db.QueryRowContext(ctx, `SELECT request_fingerprint,status,response_body FROM idempotency_records WHERE scope=$1 AND idempotency_key_hash=$2`, scope, k.KeyHash).Scan(&v.RequestHash, &v.State, &body)
	if err != nil || v.State == "in_progress" {
		v.Resource = body
		return v, false, err
	}
	var receipt service.CLIPaidReceipt
	if err = json.Unmarshal([]byte(body), &receipt); err != nil {
		return v, false, err
	}
	receipt.RequestHash = v.RequestHash
	return receipt, false, nil
}

func (r *cliOAuthRepository) finishWebVoice(ctx context.Context, k service.CLIPaidKey, v service.CLIPaidReceipt) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return requireOneRow(r.db.ExecContext(ctx, `UPDATE idempotency_records SET status=$1,response_status=$2,response_body=$3,updated_at=CURRENT_TIMESTAMP
		WHERE scope=$4 AND idempotency_key_hash=$5 AND request_fingerprint=$6 AND status='in_progress'`, v.State, v.Code, string(body), webVoiceScope(k.UserID), k.KeyHash, k.RequestHash))
}

func requireOneRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("enrollment state changed")
	}
	return err
}

func (r *cliOAuthRepository) TeamVoiceGrantStatus(ctx context.Context, userID int64) (*service.MemberTeamVoiceStatus, error) {
	if userID <= 0 || r == nil || r.db == nil {
		return &service.MemberTeamVoiceStatus{}, nil
	}
	var st service.MemberTeamVoiceStatus
	var principalUID int64
	err := r.db.QueryRowContext(ctx, `SELECT t.id, COALESCE(t.name, ''), t.principal_user_id, m.role
		FROM team_members m
		JOIN teams t ON t.id = m.team_id
		WHERE m.user_id = $1 AND m.status = 'active'
		  AND t.status = 'active' AND t.deleted_at IS NULL
		ORDER BY m.id ASC
		LIMIT 1`, userID).Scan(&st.TeamID, &st.TeamName, &principalUID, &st.TeamRole)
	if errors.Is(err, sql.ErrNoRows) {
		return &service.MemberTeamVoiceStatus{}, nil
	}
	if err != nil {
		return nil, err
	}
	st.InActiveTeam = true
	_, baseMaxVoices, _, maxVoices, err := teamEffectiveVoiceCapacityTx(ctx, r.db, st.TeamID, principalUID)
	if err != nil {
		return nil, err
	}
	used, reserved, _, _, err := teamVoiceUsageCountsTx(ctx, r.db, st.TeamID)
	if err != nil {
		return nil, err
	}
	var approvedRemaining int
	if err := r.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(approved_count - consumed_count), 0)
		FROM team_voice_quota_requests
		WHERE team_id = $1 AND requester_user_id = $2
		  AND status = 'approved' AND revoked_at IS NULL AND consumed_count < approved_count`, st.TeamID, userID).Scan(&approvedRemaining); err != nil {
		return nil, err
	}
	st.TeamBaseMaxVoices = baseMaxVoices
	st.TeamMaxVoices = maxVoices
	st.TeamUsedVoices = used
	st.TeamReservedCount = reserved
	st.ApprovedRemaining = approvedRemaining
	return &st, nil
}

func (r *cliOAuthRepository) VoiceCounts(ctx context.Context, uid int64, ids []int64) (int, map[int64]int, error) {
	counts := map[int64]int{}
	for _, id := range ids {
		counts[id] = 0
	}
	used := 0
	if uid > 0 {
		if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM user_custom_voices WHERE user_id=$1 AND team_id IS NULL AND `+occupiedVoice, uid).Scan(&used); err != nil {
			return 0, nil, err
		}
	}
	if len(ids) == 0 {
		return used, counts, nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT account_id,count(*) FROM user_custom_voices WHERE account_id=ANY($1) AND `+occupiedUpstreamSlot+` GROUP BY account_id`, pq.Array(ids))
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return 0, nil, err
		}
		counts[id] = n
	}
	return used, counts, rows.Err()
}

// User first, then account IDs in ascending order. Separate count statements
// after locking take fresh snapshots of the preceding transaction's inserts.
func (r *cliOAuthRepository) ReserveVoice(ctx context.Context, v service.VoiceSlot) (int64, error) {
	if v.UserID <= 0 || v.LedgerID <= 0 || v.Operation == "" || v.PublicID == "" {
		return 0, errors.New("invalid voice reservation")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	billingUID := v.EffectiveBillingUserID()
	isTeamVoice := v.TeamID != nil && *v.TeamID > 0 && billingUID != v.UserID
	var consumedGrantID *int64
	if isTeamVoice {
		// Pre-reserve team principal funds and serialized daily/monthly budget caps atomically
		// (writes cli_team_budget_holds + frozen_balance + generation bump) so concurrent voice
		// enrollments can never bypass team/member balance or budget caps.
		if _, _, err := cliTeamReserveHoldTx(ctx, tx, *v.TeamID, billingUID, v.UserID, "voice:"+v.Operation, v.SettlementCost, v.Model); err != nil {
			return 0, err
		}
		// Enforce team voice quota: consume an approved non-revoked grant first; if none, only owner/admin
		// may enroll directly while unreserved team capacity remains.
		var grantID int64
		var approvedCount, consumedCount int
		grantErr := tx.QueryRowContext(ctx, `SELECT id, approved_count, consumed_count
			FROM team_voice_quota_requests
			WHERE team_id = $1 AND requester_user_id = $2
			  AND status = 'approved' AND revoked_at IS NULL AND consumed_count < approved_count
			ORDER BY id ASC
			LIMIT 1
			FOR UPDATE`, *v.TeamID, v.UserID).Scan(&grantID, &approvedCount, &consumedCount)
		if grantErr == nil {
			nextConsumed := consumedCount + 1
			nextStatus := "approved"
			if nextConsumed >= approvedCount {
				nextStatus = "consumed"
			}
			if _, err := tx.ExecContext(ctx, `UPDATE team_voice_quota_requests
				SET consumed_count = $2, status = $3, updated_at = NOW()
				WHERE id = $1`, grantID, nextConsumed, nextStatus); err != nil {
				return 0, err
			}
			consumedGrantID = &grantID
		} else if errors.Is(grantErr, sql.ErrNoRows) {
			var memberRole string
			if err := tx.QueryRowContext(ctx, `SELECT role FROM team_members WHERE team_id = $1 AND user_id = $2 AND status = 'active'`, *v.TeamID, v.UserID).Scan(&memberRole); err != nil {
				return 0, service.ErrTeamForbidden
			}
			if memberRole != "owner" && memberRole != "admin" {
				return 0, service.ErrTeamVoiceApprovalRequired
			}
			_, _, _, maxVoices, err := teamEffectiveVoiceCapacityTx(ctx, tx, *v.TeamID, billingUID)
			if err != nil {
				return 0, err
			}
			usedVoices, reservedGrants, _, _, err := teamVoiceUsageCountsTx(ctx, tx, *v.TeamID)
			if err != nil {
				return 0, err
			}
			if usedVoices+reservedGrants >= maxVoices {
				return 0, service.ErrTeamVoiceQuotaExhausted
			}
		} else {
			return 0, grantErr
		}
	} else {
		var sufficient bool
		err = tx.QueryRowContext(ctx, `SELECT balance>0 AND balance>=$2 FROM users WHERE id=$1 AND status='active' AND deleted_at IS NULL FOR UPDATE`, billingUID, v.SettlementCost).Scan(&sufficient)
		if err != nil {
			return 0, err
		}
		if !sufficient {
			return 0, service.ErrInsufficientBalance
		}
	}
	var minute, day, used int
	err = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE created_at>now()-interval '1 minute'), count(*) FROM (
		SELECT created_at FROM cli_idempotency_keys WHERE operation='voice:enroll' AND user_id=$1
		UNION ALL SELECT created_at FROM idempotency_records WHERE scope=$2
	) AS attempts WHERE created_at>now()-interval '1 day'`, v.UserID, webVoiceScope(v.UserID)).Scan(&minute, &day)
	if err != nil {
		return 0, err
	}
	if minute > 2 || day > 10 {
		return 0, service.ErrVoiceRate
	}
	if !isTeamVoice {
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM user_custom_voices WHERE user_id=$1 AND team_id IS NULL AND `+occupiedVoice, v.UserID).Scan(&used); err != nil {
			return 0, err
		}
		if used >= v.MaxCustomVoices {
			return 0, service.ErrVoiceQuota
		}
	}
	ids := slices.Clone(v.EligibleIDs)
	slices.Sort(ids)
	rows, err := tx.QueryContext(ctx, `SELECT id FROM accounts WHERE id=ANY($1) AND status='active' AND schedulable AND deleted_at IS NULL AND (NOT auto_pause_on_expired OR expires_at IS NULL OR expires_at>now()) AND (overload_until IS NULL OR overload_until<=now()) AND (rate_limit_reset_at IS NULL OR rate_limit_reset_at<=now()) AND (temp_unschedulable_until IS NULL OR temp_unschedulable_until<=now()) ORDER BY id FOR UPDATE`, pq.Array(ids))
	if err != nil {
		return 0, err
	}
	var locked []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		locked = append(locked, id)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return 0, err
	}
	var account int64
	var platform string
	err = tx.QueryRowContext(ctx, `SELECT a.id,a.platform FROM accounts a LEFT JOIN user_custom_voices v ON v.account_id=a.id AND `+occupiedUpstreamSlotAliased+` WHERE a.id=ANY($1) GROUP BY a.id HAVING count(v.id)<$2 ORDER BY count(v.id),a.id LIMIT 1`, pq.Array(locked), min(service.VoiceAccountHardLimit, v.Wallet.AccountVoiceSoftLimit)).Scan(&account, &platform)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, service.ErrVoiceCapacity
	}
	if err != nil {
		return 0, err
	}
	ownerUID := v.UserID
	var teamIDArg any
	var createdByArg any
	if isTeamVoice {
		ownerUID = billingUID
		teamIDArg = *v.TeamID
		createdByArg = v.UserID
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO user_custom_voices(public_id,user_id,team_id,created_by_user_id,team_voice_grant_id,api_key_id,group_id,account_id,provider,platform,target_model,preferred_name,language,upstream_voice_id,status,enrollment_operation_id,enrollment_cost,enrollment_currency,description) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'dashscope',$9,$10,$11,$12,'','pending',$13,$14,$15,$16)`,
		v.PublicID, ownerUID, teamIDArg, createdByArg, consumedGrantID, v.LedgerID, v.Wallet.GroupID, account, platform, v.Model, v.Name, v.Language, v.Operation, v.Wallet.VoiceEnrollmentPrice, v.Wallet.VoiceEnrollmentCurrency, v.Description)
	if err != nil {
		return 0, err
	}
	return account, tx.Commit()
}

func (r *cliOAuthRepository) TransitionVoice(ctx context.Context, user int64, op, from, to, upstream string) error {
	_, err := r.TransitionVoiceReturningStatus(ctx, user, op, from, to, upstream)
	return err
}

func (r *cliOAuthRepository) TransitionVoiceReturningStatus(ctx context.Context, user int64, op, from, to, upstream string) (string, error) {
	allowed := (from == "pending" && (to == "failed" || to == "pending_reconcile" || (to == "disabled_locally" && upstream != ""))) ||
		(from == "pending_reconcile" && to == "ready" && upstream != "")
	if !allowed {
		return "", errors.New("invalid enrollment transition")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	// Peek team association first so we always acquire the team lock BEFORE mutating
	// voice/grant rows, matching the team -> voice_quota_requests lock order used by approval/revocation.
	var voiceTeamID sql.NullInt64
	var voiceGrantID sql.NullInt64
	var voiceOwnerUID, voiceActorUID int64
	var voiceHoldCost float64
	err = tx.QueryRowContext(ctx, `SELECT user_id, COALESCE(created_by_user_id, user_id), team_id, team_voice_grant_id, COALESCE(enrollment_cost, 0)::double precision
		FROM user_custom_voices
		WHERE (user_id=$1 OR created_by_user_id=$1)
		  AND enrollment_operation_id=$2 AND status=$3 AND deleted_at IS NULL`,
		user, op, from).Scan(&voiceOwnerUID, &voiceActorUID, &voiceTeamID, &voiceGrantID, &voiceHoldCost)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.New("enrollment state changed")
	}
	if err != nil {
		return "", err
	}

	teamActive := true
	if voiceTeamID.Valid && voiceTeamID.Int64 > 0 {
		var teamStatus string
		var teamDeleted sql.NullTime
		if err := tx.QueryRowContext(ctx, `SELECT status, deleted_at FROM teams WHERE id = $1 FOR NO KEY UPDATE`, voiceTeamID.Int64).Scan(&teamStatus, &teamDeleted); err != nil {
			return "", err
		}
		teamActive = teamStatus == "active" && !teamDeleted.Valid
	}

	// If the team was archived/suspended while an enrollment was in-flight, record the upstream voice ID
	// and immediately transition to disabled_locally so VoiceUpstreamReaper reclaims the upstream slot
	// without losing billing or leaking the provider slot.
	finalStatus := to
	markDeleted := to == "failed" || to == "disabled_locally"
	if to == "ready" && voiceTeamID.Valid && voiceTeamID.Int64 > 0 && !teamActive {
		finalStatus = "disabled_locally"
		markDeleted = true
	}

	res, err := tx.ExecContext(ctx, `UPDATE user_custom_voices
		SET status=$4, upstream_voice_id=CASE WHEN $5<>'' THEN $5 ELSE upstream_voice_id END, updated_at=now(),
		    deleted_at=CASE WHEN $6::boolean THEN now() ELSE NULL END
		WHERE (user_id=$1 OR created_by_user_id=$1)
		  AND enrollment_operation_id=$2 AND status=$3 AND deleted_at IS NULL`,
		user, op, from, finalStatus, upstream, markDeleted)
	if err := requireOneRow(res, err); err != nil {
		return "", err
	}

	// If enrollment was rejected/failed (including CosyVoice deploy failure with leaked upstream ID),
	// release any pre-reserved team hold and refund the grant ONLY if not revoked and team/member remain active.
	if to == "failed" || to == "disabled_locally" {
		if voiceTeamID.Valid && voiceTeamID.Int64 > 0 && voiceOwnerUID != voiceActorUID {
			if _, _, relErr := cliTeamReleasePersistedVoiceHoldTx(ctx, tx, voiceTeamID.Int64, voiceOwnerUID, voiceActorUID, "voice:"+op, voiceHoldCost > 0); relErr != nil {
				return "", relErr
			}
		}
		if voiceGrantID.Valid && voiceGrantID.Int64 > 0 {
			var gStatus string
			var gApproved, gConsumed int
			var gRevokedAt sql.NullTime
			var gRequester int64
			gErr := tx.QueryRowContext(ctx, `SELECT requester_user_id, status, approved_count, consumed_count, revoked_at
				FROM team_voice_quota_requests
				WHERE id = $1
				FOR UPDATE`, voiceGrantID.Int64).Scan(&gRequester, &gStatus, &gApproved, &gConsumed, &gRevokedAt)
			if gErr == nil {
				memberActive := false
				if teamActive && voiceTeamID.Valid && voiceTeamID.Int64 > 0 {
					_ = tx.QueryRowContext(ctx, `SELECT EXISTS(
						SELECT 1 FROM team_members m
						JOIN users u ON u.id = m.user_id
						WHERE m.team_id = $1 AND m.user_id = $2 AND m.status = 'active'
						  AND u.status = 'active' AND u.deleted_at IS NULL
					)`, voiceTeamID.Int64, gRequester).Scan(&memberActive)
				}
				nextConsumed := gConsumed - 1
				if nextConsumed < 0 {
					nextConsumed = 0
				}
				if !gRevokedAt.Valid && teamActive && memberActive && (gStatus == "approved" || gStatus == "consumed") && gApproved > nextConsumed {
					// Grant is still valid: return 1 slot to approved pool.
					if _, err := tx.ExecContext(ctx, `UPDATE team_voice_quota_requests
						SET consumed_count = $2, status = 'approved', updated_at = NOW()
						WHERE id = $1`, voiceGrantID.Int64, nextConsumed); err != nil {
						return "", err
					}
				} else if gRevokedAt.Valid || !teamActive || !memberActive {
					// Grant was already revoked or team/member is no longer active: NEVER reactivate to approved.
					nextApproved := gApproved
					if nextApproved > nextConsumed {
						nextApproved = nextConsumed
					}
					nextStatus := "revoked"
					if nextConsumed > 0 {
						nextStatus = "consumed"
					}
					if _, err := tx.ExecContext(ctx, `UPDATE team_voice_quota_requests
						SET consumed_count = $2, approved_count = $3, status = $4,
						    revoked_at = COALESCE(revoked_at, NOW()), updated_at = NOW()
						WHERE id = $1`, voiceGrantID.Int64, nextConsumed, nextApproved, nextStatus); err != nil {
						return "", err
					}
				}
			} else if !errors.Is(gErr, sql.ErrNoRows) {
				return "", gErr
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return finalStatus, nil
}
func (r *cliOAuthRepository) DisableVoice(ctx context.Context, user int64, public string, erased bool) error {
	return disableBoundVoice(ctx, r.db, user, public, erased)
}
func (r *customVoiceRepository) DisableVoice(ctx context.Context, user int64, public string, erased bool) error {
	return disableBoundVoice(ctx, r.sql, user, public, erased)
}
func disableBoundVoice(ctx context.Context, db customVoiceSQLExecutor, user int64, public string, erased bool) error {
	state := "disabled_locally"
	if erased {
		state = "deleted"
	}
	res, err := db.ExecContext(ctx, `UPDATE user_custom_voices SET status=$3,deleted_at=now(),updated_at=now() WHERE user_id=$1 AND team_id IS NULL AND public_id=$2 AND status='ready' AND deleted_at IS NULL`, user, public, state)
	return requireOneRow(res, err)
}

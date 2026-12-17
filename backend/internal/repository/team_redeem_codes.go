package repository

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func teamRedeemDigest(code string) string {
	digest := sha256.Sum256([]byte(service.NormalizeTeamRedeemCode(code)))
	return hex.EncodeToString(digest[:])
}

func generateTeamRedeemCode() (plain, hint, digest string, err error) {
	var secret [16]byte
	if _, err = rand.Read(secret[:]); err != nil {
		return
	}
	text := strings.ToUpper(hex.EncodeToString(secret[:]))
	plain = fmt.Sprintf("TM-%s-%s-%s-%s", text[:8], text[8:16], text[16:24], text[24:])
	hint = "TM-****-" + text[28:]
	digest = teamRedeemDigest(plain)
	return
}

const effectiveTeamRedeemStatus = `CASE WHEN c.status='unused' AND c.expires_at<=statement_timestamp() THEN 'expired' ELSE c.status END`

var teamRedeemCodeView = `jsonb_build_object('id',c.id,'code_hint',c.code_hint,'code_action',c.code_action,'status',` + effectiveTeamRedeemStatus + `,
 'seat_count',c.seat_count,'per_seat_quota',c.per_seat_quota::text,'cycle_days',c.cycle_days,'cycle_count',c.cycle_count,'pool_quota',c.pool_quota::text,
 'currency',` + teamSubscriptionCurrency + `,'allow_create_team',c.allow_create_team,'bind_team_id',c.bind_team_id,'expires_at',` + teamUTC("c.expires_at") + `,
 'used_by_team_id',c.used_by_team_id,'used_by_user_id',c.used_by_user_id,'used_at',` + teamUTC("c.used_at") + `,'notes',c.notes,
 'created_by_user_id',c.created_by_user_id,'created_at',` + teamUTC("c.created_at") + `,'updated_at',` + teamUTC("c.updated_at") + `)`

func teamSiteAdmin(ctx context.Context, q teamQueryer, actor int64) error {
	var valid bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND role='admin' AND status='active' AND deleted_at IS NULL)`, actor).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return service.ErrTeamForbidden
	}
	return nil
}

func (r *TeamWorkspaceRepository) ListTeamRedeemCodes(ctx context.Context, status, action, search string, page, size int) (doc json.RawMessage, err error) {
	if (status != "" && status != "unused" && status != "used" && status != "disabled" && status != "expired") ||
		(action != "" && action != service.TeamBillingSeat && action != service.TeamGrantPool && action != service.TeamGrantSeats) ||
		page < 1 || page > 1000000 || size < 1 || size > 100 || len(search) > 100 {
		return nil, service.ErrTeamInvalid
	}
	err = r.db.QueryRowContext(ctx, `WITH matching AS (
  SELECT c.id,c.created_at FROM team_redeem_codes c WHERE c.deleted_at IS NULL AND ($1='' OR $1=`+effectiveTeamRedeemStatus+`) AND ($2='' OR c.code_action=$2)
   AND ($3='' OR strpos(c.id::text,$3)>0 OR strpos(lower(c.code_hint),lower($3))>0)
 ), totals AS (SELECT COUNT(*) AS n FROM matching), items AS (
  SELECT `+teamRedeemCodeView+` AS doc,c.created_at,c.id FROM (SELECT id FROM matching ORDER BY created_at DESC,id DESC LIMIT $5::int OFFSET (($4::bigint-1)*$5)) p
  JOIN team_redeem_codes c ON p.id=c.id
 ) SELECT jsonb_build_object('items',COALESCE((SELECT jsonb_agg(doc ORDER BY created_at DESC,id DESC) FROM items),'[]'::jsonb),
 'total',n,'page',$4::bigint,'page_size',$5::int,'pages',(n+$5-1)/$5) FROM totals`, status, action, strings.TrimSpace(search), page, size).Scan(&doc)
	return
}

func (r *TeamWorkspaceRepository) CreateTeamRedeemCodes(ctx context.Context, actor int64, in service.TeamRedeemCodeCreate) (doc json.RawMessage, err error) {
	if in.Count < 1 || in.Count > 100 || len(in.Notes) > 4000 || len(strings.TrimSpace(in.IdempotencyKey)) == 0 || len(in.IdempotencyKey) > 160 ||
		(in.AllowCreateTeam != nil && (in.Action != service.TeamBillingSeat || (*in.AllowCreateTeam && in.BindTeamID != nil))) || in.BindTeamID != nil && *in.BindTeamID <= 0 {
		return nil, service.ErrTeamInvalid
	}
	if err = in.Validate(in.Action); err != nil {
		return nil, err
	}
	err = r.write(ctx, func(tx *sql.Tx) error {
		if err := teamSiteAdmin(ctx, tx, actor); err != nil {
			return err
		}
		if err := requireTeamSubscriptionWrites(ctx, tx, false); err != nil {
			return err
		}
		if in.BindTeamID != nil {
			if _, err := teamSubscriptionLock(ctx, tx, *in.BindTeamID); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return service.ErrTeamNotFound
				}
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, fmt.Sprintf("team-code-batch:%d:%s", actor, in.IdempotencyKey)); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_redeem_codes WHERE created_by_user_id=$1 AND batch_idem_key=$2)`, actor, in.IdempotencyKey).Scan(&exists); err != nil {
			return err
		}
		// A lost plaintext receipt cannot be recovered from the digest. Retrying
		// never creates another batch, even after the first batch is soft deleted.
		if exists {
			return service.ErrTeamIdempotencyConflict
		}
		if in.ExpiresAt != nil {
			now, err := teamSubscriptionNow(ctx, tx)
			if err != nil {
				return err
			}
			if !in.ExpiresAt.After(now) {
				return service.ErrTeamInvalid
			}
		}
		items := make([]map[string]json.RawMessage, 0, in.Count)
		for range in.Count {
			code, hint, digest, err := generateTeamRedeemCode()
			if err != nil {
				return err
			}
			var id int64
			if err = tx.QueryRowContext(ctx, `INSERT INTO team_redeem_codes(code_digest,code_hint,batch_idem_key,code_action,seat_count,per_seat_quota,cycle_days,cycle_count,pool_quota,
    allow_create_team,bind_team_id,expires_at,notes,created_by_user_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,COALESCE($10,false),$11,$12,$13,$14) RETURNING id`,
				digest, hint, in.IdempotencyKey, in.Action, in.SeatCount, in.PerSeatQuota, in.CycleDays, in.CycleCount, in.PoolQuota, in.AllowCreateTeam, in.BindTeamID, in.ExpiresAt, in.Notes, actor).Scan(&id); err != nil {
				return err
			}
			var view json.RawMessage
			if err = tx.QueryRowContext(ctx, `SELECT `+teamRedeemCodeView+` FROM team_redeem_codes c WHERE c.id=$1`, id).Scan(&view); err != nil {
				return err
			}
			var item map[string]json.RawMessage
			if err = json.Unmarshal(view, &item); err != nil {
				return err
			}
			// Add the secret to the response in Go, not as a SQL parameter:
			// database query/parameter logging must not receive the plaintext.
			item["code"], err = json.Marshal(code)
			if err != nil {
				return err
			}
			items = append(items, item)
		}
		var err error
		doc, err = json.Marshal(map[string]any{"items": items})
		return err
	})
	return
}

func teamRedeemManageLock(ctx context.Context, tx *sql.Tx, actor, id int64) error {
	if err := teamSiteAdmin(ctx, tx, actor); err != nil {
		return err
	}
	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM team_redeem_codes WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrTeamRedeemUnavailable
	}
	if err != nil {
		return err
	}
	if status == "used" {
		return service.ErrTeamRedeemUsed
	}
	return nil
}

func (r *TeamWorkspaceRepository) PatchTeamRedeemCode(ctx context.Context, actor, id int64, in service.TeamRedeemCodePatch) (doc json.RawMessage, err error) {
	if in.Status != nil && *in.Status != "unused" && *in.Status != "disabled" || in.Notes != nil && len(*in.Notes) > 4000 || in.Status == nil && in.Notes == nil && in.ExpiresAt == nil {
		return nil, service.ErrTeamInvalid
	}
	var expires *time.Time
	if in.ExpiresAt != nil && json.Unmarshal(in.ExpiresAt, &expires) != nil {
		return nil, service.ErrTeamInvalid
	}
	err = r.write(ctx, func(tx *sql.Tx) error {
		if err := teamRedeemManageLock(ctx, tx, actor, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE team_redeem_codes SET status=COALESCE($2,status),notes=COALESCE($3,notes),
   expires_at=CASE WHEN $4 THEN $5::timestamptz ELSE expires_at END,updated_at=clock_timestamp() WHERE id=$1`, id, in.Status, in.Notes, in.ExpiresAt != nil, expires); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT jsonb_build_object('item',`+teamRedeemCodeView+`) FROM team_redeem_codes c WHERE c.id=$1`, id).Scan(&doc)
	})
	return
}

func (r *TeamWorkspaceRepository) DeleteTeamRedeemCode(ctx context.Context, actor, id int64) error {
	return r.write(ctx, func(tx *sql.Tx) error {
		if err := teamRedeemManageLock(ctx, tx, actor, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE team_redeem_codes SET deleted_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1`, id)
		return err
	})
}

type teamRedeemRecord struct {
	service.TeamSubscriptionInput
	id                        int64
	action, status            string
	create                    bool
	bind, usedTeam, usedActor *int64
	expires                   *time.Time
	receipt                   json.RawMessage
}

func loadTeamRedeemRecord(ctx context.Context, q teamQueryer, code string, lock bool) (row teamRedeemRecord, err error) {
	if !service.IsTeamRedeemCode(code) || len(code) > 128 {
		return row, service.ErrTeamRedeemUnavailable
	}
	query := `SELECT id,code_action,status,seat_count,per_seat_quota::text,cycle_days,cycle_count,pool_quota::text,allow_create_team,bind_team_id,used_by_team_id,
  used_by_user_id,expires_at,COALESCE(redeem_receipt,'null'::jsonb) FROM team_redeem_codes WHERE code_digest=$1 AND deleted_at IS NULL`
	if lock {
		query += ` FOR UPDATE`
	}
	err = q.QueryRowContext(ctx, query, teamRedeemDigest(code)).Scan(&row.id, &row.action, &row.status, &row.SeatCount, &row.PerSeatQuota, &row.CycleDays, &row.CycleCount,
		&row.PoolQuota, &row.create, &row.bind, &row.usedTeam, &row.usedActor, &row.expires, &row.receipt)
	if errors.Is(err, sql.ErrNoRows) {
		err = service.ErrTeamRedeemUnavailable
	}
	return
}

func (row teamRedeemRecord) available(teamID int64, now time.Time) bool {
	if row.bind != nil && *row.bind != teamID {
		return false
	}
	if teamID == 0 && (!row.create || row.action != service.TeamBillingSeat || row.bind != nil) {
		return false
	}
	return row.status != "disabled" && (row.expires == nil || now.Before(*row.expires))
}

func (r *TeamWorkspaceRepository) PreviewTeamRedeemCode(ctx context.Context, actor int64, team *int64, code string) (doc json.RawMessage, err error) {
	teamID := valueInt64(team)
	if team != nil {
		if teamID <= 0 {
			return nil, service.ErrTeamInvalid
		}
		a, err := readTeamAccess(ctx, r.db, teamID, actor, false, false)
		if err != nil {
			return nil, err
		}
		if !a.manager() {
			return nil, service.ErrTeamForbidden
		}
	}
	var now time.Time
	var currency string
	if err = r.db.QueryRowContext(ctx, `SELECT clock_timestamp(),`+teamSubscriptionCurrency).Scan(&now, &currency); err != nil {
		return nil, err
	}
	row, err := loadTeamRedeemRecord(ctx, r.db, code, false)
	if err != nil {
		return nil, err
	}
	if !row.available(teamID, now) || row.status != "unused" {
		return nil, service.ErrTeamRedeemUnavailable
	}
	var reason *string
	var expected *int64
	if row.action != service.TeamBillingSeat {
		var id int64
		var count int
		err = r.db.QueryRowContext(ctx, `SELECT c.id,c.seat_count FROM team_subscription_cycles c WHERE c.team_id=$1 AND c.status IN ('active','scheduled')
    AND c.starts_at<=$2 AND c.expires_at>$2`, teamID, now).Scan(&id, &count)
		if errors.Is(err, sql.ErrNoRows) {
			text := "TEAM_SUBSCRIPTION_NO_ACTIVE_CYCLE"
			reason = &text
		} else if err != nil {
			return nil, err
		} else {
			expected = &id
			if row.SeatCount != nil && count+*row.SeatCount > 1000 {
				text := "TEAM_SEAT_LIMIT_EXCEEDED"
				reason = &text
			}
		}
	}
	if row.expires != nil {
		utc := row.expires.UTC()
		row.expires = &utc
	}
	return json.Marshal(map[string]any{"code_action": row.action, "seat_count": row.SeatCount, "per_seat_quota": row.PerSeatQuota, "cycle_days": row.CycleDays,
		"cycle_count": row.CycleCount, "pool_quota": row.PoolQuota, "currency": currency, "expires_at": row.expires, "allow_create_team": row.create,
		"can_redeem": reason == nil, "reason": reason, "expected_cycle_id": expected})
}

func markTeamRedeemUsed(ctx context.Context, tx *sql.Tx, id, team, actor int64, doc json.RawMessage, now time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE team_redeem_codes SET status='used',used_by_team_id=$2,used_by_user_id=$3,used_at=$4,updated_at=$4,redeem_receipt=$5::jsonb WHERE id=$1`, id, team, actor, now, string(doc))
	return err
}

func (r *TeamWorkspaceRepository) RedeemTeamSubscription(ctx context.Context, teamID, actor int64, code string, expected *int64) (doc json.RawMessage, err error) {
	err = r.write(ctx, func(tx *sql.Tx) error {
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
		row, err := loadTeamRedeemRecord(ctx, tx, code, true)
		if err != nil {
			return err
		}
		if row.bind != nil && *row.bind != teamID {
			return service.ErrTeamRedeemUnavailable
		}
		if row.status == "used" {
			if valueInt64(row.usedTeam) == teamID && valueInt64(row.usedActor) == actor {
				// Existing-team redemption receipts must not replay a create-team response.
				var receipt teamSubscriptionReceipt
				if err = json.Unmarshal(row.receipt, &receipt); err != nil {
					return err
				}
				if receipt.Action == "" {
					return service.ErrTeamRedeemUsed
				}
				if _, _, err = lockAndAdvanceTeamSubscription(ctx, tx, teamID); err != nil {
					return err
				}
				doc, err = teamSubscriptionMutationDocument(ctx, tx, teamID, actor, receipt)
				return err
			}
			return service.ErrTeamRedeemUsed
		}
		if err = requireTeamSubscriptionWrites(ctx, tx, true); err != nil {
			return err
		}
		now, active, err := lockAndAdvanceTeamSubscription(ctx, tx, teamID)
		if err != nil {
			return err
		}
		if !row.available(teamID, now) {
			return service.ErrTeamRedeemUnavailable
		}
		receipt, err := grantTeamSubscriptionTx(ctx, tx, teamID, actor, active, now, row.TeamSubscriptionInput, row.action, "redeem_code", fmt.Sprint(row.id), expected)
		if err != nil {
			return err
		}
		receiptJSON, err := json.Marshal(receipt)
		if err != nil {
			return err
		}
		if err = markTeamRedeemUsed(ctx, tx, row.id, teamID, actor, receiptJSON, now); err != nil {
			return err
		}
		doc, err = teamSubscriptionMutationDocument(ctx, tx, teamID, actor, receipt)
		return err
	})
	return
}

func (r *TeamWorkspaceRepository) CreateTeamViaRedeemCode(ctx context.Context, actor int64, in service.TeamRedeemCreateTeam) (doc json.RawMessage, err error) {
	if err = in.Validate(); err != nil || strings.TrimSpace(in.Description) == "" || strings.TrimSpace(in.BillingTimezone) == "" || in.BillingTimezone == "Local" {
		return nil, service.ErrTeamInvalid
	}
	if _, err = time.LoadLocation(in.BillingTimezone); err != nil {
		return nil, service.ErrTeamInvalid
	}
	err = r.write(ctx, func(tx *sql.Tx) error {
		var activeUser bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users u WHERE u.id=$1 AND u.status='active' AND u.deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM team_principals p WHERE p.user_id=u.id))`, actor).Scan(&activeUser); err != nil {
			return err
		}
		if !activeUser {
			return service.ErrTeamForbidden
		}
		row, err := loadTeamRedeemRecord(ctx, tx, in.Code, true)
		if err != nil {
			return err
		}
		if row.bind != nil || !row.create || row.action != service.TeamBillingSeat {
			return service.ErrTeamRedeemUnavailable
		}
		if row.status == "used" {
			var stored struct {
				Fingerprint string
				Result      json.RawMessage
			}
			// A create-team replay does not obtain a lock on the existing team.
			if valueInt64(row.usedActor) == actor && json.Unmarshal(row.receipt, &stored) == nil && stored.Fingerprint == subscriptionFingerprint([]any{in.TeamCreate, in.BillingTimezone}) {
				doc = stored.Result
				return nil
			}
			return service.ErrTeamRedeemUsed
		}
		if err = requireTeamSubscriptionWrites(ctx, tx, true); err != nil {
			return err
		}
		now, err := teamSubscriptionNow(ctx, tx)
		if err != nil {
			return err
		}
		if !row.available(0, now) {
			return service.ErrTeamRedeemUnavailable
		}
		teamID, err := createTeamWorkspaceTx(ctx, tx, actor, in.TeamCreate, in.BillingTimezone, service.TeamBillingBalance)
		if err != nil {
			return err
		}
		receipt, err := grantTeamSubscriptionTx(ctx, tx, teamID, actor, 0, now, row.TeamSubscriptionInput, row.action, "redeem_code", fmt.Sprint(row.id), nil)
		if err != nil {
			return err
		}
		team, err := teamDocument(ctx, tx, teamID, "owner")
		if err != nil {
			return err
		}
		subscription, err := teamSubscriptionDocument(ctx, tx, teamID, actor, true)
		if err != nil {
			return err
		}
		doc, err = json.Marshal(map[string]any{"team": team, "subscription": subscription, "receipt": receipt})
		if err != nil {
			return err
		}
		stored, err := json.Marshal(map[string]any{"Fingerprint": subscriptionFingerprint([]any{in.TeamCreate, in.BillingTimezone}), "Result": doc})
		if err != nil {
			return err
		}
		return markTeamRedeemUsed(ctx, tx, row.id, teamID, actor, stored, now)
	})
	if err == nil {
		service.InvalidateCLITeamBillingCache(actor)
	}
	return
}

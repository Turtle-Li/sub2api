package repository

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type cliOAuthRepository struct {
	db            *sql.DB
	deviceHMACKey atomic.Pointer[[]byte]
}

func NewCLIOAuthRepository(db *sql.DB) service.CLIOAuthRepository { return &cliOAuthRepository{db: db} }

func (r *cliOAuthRepository) CreateAuthorization(ctx context.Context, grant *service.CLIOAuthGrant, code *service.CLIOAuthCode, limit int) error {
	// Grants are the only rows that outlive a request, so each new one performs
	// bounded retention work. It runs before the owner row is locked, keeping
	// cascaded deletes from blocking other updates to that user. Used refresh
	// hashes remain for the entire grant lifetime so replay detection is never
	// shortened by cleanup.
	if _, err := r.db.ExecContext(ctx, `DELETE FROM cli_oauth_grants WHERE id IN (SELECT id FROM cli_oauth_grants WHERE expires_at<$1 ORDER BY expires_at LIMIT 100 FOR UPDATE SKIP LOCKED)`, grant.CreatedAt.Add(-7*24*time.Hour)); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize the per-user limit with other authorizations for this owner.
	var ownerID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, grant.UserID).Scan(&ownerID); err != nil {
		return cliOAuthSQLError(err)
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM cli_oauth_grants WHERE user_id=$1 AND revoked_at IS NULL AND expires_at>$2`, grant.UserID, grant.CreatedAt).Scan(&count); err != nil {
		return err
	}
	if count >= limit {
		return service.ErrCLIOAuthGrantLimit
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO cli_oauth_grants (id,client_id,client_name,user_id,token_version,resource,scopes,device_name,created_at,expires_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		grant.ID, grant.ClientID, grant.ClientName, grant.UserID, grant.TokenVersion, grant.Resource, pq.Array(grant.Scopes), grant.DeviceName, grant.CreatedAt, grant.ExpiresAt)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO cli_oauth_codes (code_hash,grant_id,client_id,redirect_uri,resource,code_challenge,expires_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		code.Hash, code.GrantID, code.ClientID, code.RedirectURI, code.Resource, code.CodeChallenge, code.ExpiresAt)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *cliOAuthRepository) GetCode(ctx context.Context, hash string) (*service.CLIOAuthCode, error) {
	code := &service.CLIOAuthCode{}
	err := r.db.QueryRowContext(ctx, `SELECT code_hash,grant_id,client_id,redirect_uri,resource,code_challenge,expires_at,consumed_at FROM cli_oauth_codes WHERE code_hash=$1`, hash).
		Scan(&code.Hash, &code.GrantID, &code.ClientID, &code.RedirectURI, &code.Resource, &code.CodeChallenge, &code.ExpiresAt, &code.ConsumedAt)
	if err != nil {
		return nil, cliOAuthSQLError(err)
	}
	return code, nil
}

func (r *cliOAuthRepository) GetCredential(ctx context.Context, hash string) (*service.CLIOAuthCredential, error) {
	credential := &service.CLIOAuthCredential{}
	err := r.db.QueryRowContext(ctx, `SELECT key_hash,grant_id,kind,expires_at,used_at FROM cli_oauth_credentials WHERE key_hash=$1`, hash).
		Scan(&credential.Hash, &credential.GrantID, &credential.Kind, &credential.ExpiresAt, &credential.UsedAt)
	if err != nil {
		return nil, cliOAuthSQLError(err)
	}
	return credential, nil
}

const cliOAuthGrantColumns = `id,client_id,client_name,user_id,token_version,resource,scopes,device_name,created_at,expires_at,last_used_at,revoked_at`

func scanCLIOAuthGrant(row interface{ Scan(...any) error }) (*service.CLIOAuthGrant, error) {
	grant := &service.CLIOAuthGrant{}
	err := row.Scan(&grant.ID, &grant.ClientID, &grant.ClientName, &grant.UserID, &grant.TokenVersion, &grant.Resource, pq.Array(&grant.Scopes), &grant.DeviceName, &grant.CreatedAt, &grant.ExpiresAt, &grant.LastUsedAt, &grant.RevokedAt)
	if err != nil {
		return nil, cliOAuthSQLError(err)
	}
	return grant, nil
}

func (r *cliOAuthRepository) GetGrant(ctx context.Context, id string) (*service.CLIOAuthGrant, error) {
	return scanCLIOAuthGrant(r.db.QueryRowContext(ctx, `SELECT `+cliOAuthGrantColumns+` FROM cli_oauth_grants WHERE id=$1`, id))
}

func (r *cliOAuthRepository) ListGrants(ctx context.Context, userID int64) ([]*service.CLIOAuthGrant, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+cliOAuthGrantColumns+` FROM cli_oauth_grants WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	grants := []*service.CLIOAuthGrant{}
	for rows.Next() {
		grant, err := scanCLIOAuthGrant(rows)
		if err != nil {
			return nil, err
		}
		grants = append(grants, grant)
	}
	return grants, rows.Err()
}

func (r *cliOAuthRepository) ExchangeCode(ctx context.Context, hash, grantID string, at time.Time, access, refresh *service.CLIOAuthCredential) error {
	return r.consumeAndIssue(ctx, hash, grantID, "", at, access, refresh, false)
}

func (r *cliOAuthRepository) RotateRefresh(ctx context.Context, hash, grantID, attemptHash string, at time.Time, access, refresh *service.CLIOAuthCredential) error {
	return r.consumeAndIssue(ctx, hash, grantID, attemptHash, at, access, refresh, true)
}

func (r *cliOAuthRepository) consumeAndIssue(ctx context.Context, hash, grantID, attemptHash string, at time.Time, access, refresh *service.CLIOAuthCredential, rotating bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Always lock the grant first: rotation, code exchange, and revocation
	// serialize on the same family without code/refresh lock-order inversion.
	var grant service.CLIOAuthGrant
	if err := tx.QueryRowContext(ctx, `SELECT revoked_at,expires_at,created_at FROM cli_oauth_grants WHERE id=$1 FOR UPDATE`, grantID).Scan(&grant.RevokedAt, &grant.ExpiresAt, &grant.CreatedAt); err != nil {
		return cliOAuthSQLError(err)
	}
	if grant.RevokedAt != nil || !at.Before(grant.ExpiresAt) {
		return service.ErrCLIOAuthNotFound
	}
	var parentHash string
	if rotating {
		if err := consumeCLIRefresh(ctx, tx, hash, grantID, attemptHash, at); err != nil {
			return err
		}
		if access == nil || refresh == nil {
			return errors.New("CLI refresh requires a replacement credential pair")
		}
		parentHash = hash
		grant = grant.ExtendedForRefresh(at)
		if _, err := tx.ExecContext(ctx, `UPDATE cli_oauth_grants SET expires_at=$2, last_used_at=$3 WHERE id=$1`, grantID, grant.ExpiresAt, at); err != nil {
			return err
		}
		refresh.ExpiresAt = grant.ExpiresAt
		if access.ExpiresAt.After(grant.ExpiresAt) {
			access.ExpiresAt = grant.ExpiresAt
		}
	} else {
		var expiresAt time.Time
		var consumedAt *time.Time
		if err := tx.QueryRowContext(ctx, `SELECT expires_at,consumed_at FROM cli_oauth_codes WHERE code_hash=$1 AND grant_id=$2 FOR UPDATE`, hash, grantID).Scan(&expiresAt, &consumedAt); err != nil {
			return cliOAuthSQLError(err)
		}
		if consumedAt != nil || !at.Before(expiresAt) {
			return service.ErrCLIOAuthNotFound
		}
		if _, err := tx.ExecContext(ctx, `UPDATE cli_oauth_codes SET consumed_at=$2 WHERE code_hash=$1`, hash, at); err != nil {
			return err
		}
	}
	for _, credential := range []*service.CLIOAuthCredential{access, refresh} {
		if credential == nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO cli_oauth_credentials (key_hash,grant_id,kind,expires_at,parent_refresh_hash) VALUES ($1,$2,$3,$4,NULLIF($5,''))`, credential.Hash, grantID, credential.Kind, credential.ExpiresAt, parentHash); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// The grant lock serializes all branch changes. A replay must commit revocation
// here; every other error rolls the entire rotation back in the caller.
func consumeCLIRefresh(ctx context.Context, tx *sql.Tx, hash, grantID, attemptHash string, at time.Time) error {
	var expiresAt time.Time
	var usedAt *time.Time
	var stored sql.NullString
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT expires_at,used_at,refresh_attempt_hash,recovery_count FROM cli_oauth_credentials WHERE key_hash=$1 AND grant_id=$2 AND kind='refresh' FOR UPDATE`, hash, grantID).Scan(&expiresAt, &usedAt, &stored, &count); err != nil {
		return cliOAuthSQLError(err)
	}
	if usedAt == nil {
		if !at.Before(expiresAt) {
			return service.ErrCLIOAuthNotFound
		}
		_, err := tx.ExecContext(ctx, `UPDATE cli_oauth_credentials SET used_at=$2, refresh_attempt_hash=NULLIF($3, '') WHERE key_hash=$1`, hash, at, attemptHash)
		return err
	}
	canRecover := attemptHash != "" && stored.Valid && subtle.ConstantTimeCompare([]byte(stored.String), []byte(attemptHash)) == 1 &&
		!at.Before(*usedAt) && at.Sub(*usedAt) <= service.CLIOAuthRefreshRecoveryWindow &&
		count < service.CLIOAuthRefreshRecoveryMaxAttempts && at.Before(expiresAt)
	if canRecover {
		if err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS (
			SELECT 1 FROM cli_oauth_credentials WHERE grant_id=$1 AND kind='refresh' AND (
				(parent_refresh_hash=$2 AND used_at IS NOT NULL) OR
				(used_at IS NULL AND (parent_refresh_hash IS NULL OR parent_refresh_hash<>$2))
			))`, grantID, hash).Scan(&canRecover); err != nil {
			return err
		}
	}
	if !canRecover {
		if _, err := tx.ExecContext(ctx, `UPDATE cli_oauth_grants SET revoked_at=$2 WHERE id=$1`, grantID, at); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return service.ErrCLIOAuthNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM cli_oauth_credentials WHERE grant_id=$1 AND parent_refresh_hash=$2 AND used_at IS NULL`, grantID, hash); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE cli_oauth_credentials SET recovery_count = recovery_count + 1 WHERE key_hash=$1`, hash)
	return err
}

func (r *cliOAuthRepository) TouchGrant(ctx context.Context, id string, at time.Time) error {
	result, err := r.db.ExecContext(ctx, `UPDATE cli_oauth_grants SET last_used_at=$2 WHERE id=$1 AND revoked_at IS NULL AND expires_at>$2 AND (last_used_at IS NULL OR last_used_at <= $3)`, id, at, at.Add(-service.CLIOAuthTouchInterval))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 0 {
		return err
	}
	// A concurrent touch may have won, or revocation/deletion may have won.
	// Only the former is a successful no-op.
	var active bool
	err = r.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM cli_oauth_grants WHERE id=$1 AND revoked_at IS NULL AND expires_at>$2)`, id, at).Scan(&active)
	if err == nil && !active {
		return service.ErrCLIOAuthNotFound
	}
	return err
}

func (r *cliOAuthRepository) RevokeGrant(ctx context.Context, userID int64, id string, at time.Time) error {
	return cliOAuthResult(r.db.ExecContext(ctx, `UPDATE cli_oauth_grants SET revoked_at=COALESCE(revoked_at,$3) WHERE id=$1 AND user_id=$2`, id, userID, at))
}

func cliOAuthSQLError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrCLIOAuthNotFound
	}
	return err
}

func cliOAuthResult(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return service.ErrCLIOAuthNotFound
	}
	return nil
}

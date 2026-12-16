package repository

import (
	"context"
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
	return r.consumeAndIssue(ctx, hash, grantID, at, access, refresh, false)
}

func (r *cliOAuthRepository) RotateRefresh(ctx context.Context, hash, grantID string, at time.Time, access, refresh *service.CLIOAuthCredential) error {
	return r.consumeAndIssue(ctx, hash, grantID, at, access, refresh, true)
}

func (r *cliOAuthRepository) consumeAndIssue(ctx context.Context, hash, grantID string, at time.Time, access, refresh *service.CLIOAuthCredential, rotating bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Always lock the grant first: rotation, code exchange, and revocation
	// serialize on the same family without code/refresh lock-order inversion.
	var revokedAt *time.Time
	var grantExpiry time.Time
	if err := tx.QueryRowContext(ctx, `SELECT revoked_at,expires_at FROM cli_oauth_grants WHERE id=$1 FOR UPDATE`, grantID).Scan(&revokedAt, &grantExpiry); err != nil {
		return cliOAuthSQLError(err)
	}
	if revokedAt != nil || !at.Before(grantExpiry) {
		return service.ErrCLIOAuthNotFound
	}
	var expiresAt time.Time
	var usedAt *time.Time
	query := `SELECT expires_at,consumed_at FROM cli_oauth_codes WHERE code_hash=$1 AND grant_id=$2 FOR UPDATE`
	if rotating {
		query = `SELECT expires_at,used_at FROM cli_oauth_credentials WHERE key_hash=$1 AND grant_id=$2 AND kind='refresh' FOR UPDATE`
	}
	if err := tx.QueryRowContext(ctx, query, hash, grantID).Scan(&expiresAt, &usedAt); err != nil {
		return cliOAuthSQLError(err)
	}
	if usedAt != nil {
		if !rotating {
			return service.ErrCLIOAuthNotFound
		}
		// Do not return before committing: rolling back here would leave all
		// newer credentials usable after a detected replay.
		if _, err := tx.ExecContext(ctx, `UPDATE cli_oauth_grants SET revoked_at=$2 WHERE id=$1`, grantID, at); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return service.ErrCLIOAuthNotFound
	}
	if !at.Before(expiresAt) {
		return service.ErrCLIOAuthNotFound
	}
	query = `UPDATE cli_oauth_codes SET consumed_at=$2 WHERE code_hash=$1`
	if rotating {
		query = `UPDATE cli_oauth_credentials SET used_at=$2 WHERE key_hash=$1`
	}
	if _, err := tx.ExecContext(ctx, query, hash, at); err != nil {
		return err
	}
	for _, credential := range []*service.CLIOAuthCredential{access, refresh} {
		if credential == nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO cli_oauth_credentials (key_hash,grant_id,kind,expires_at) VALUES ($1,$2,$3,$4)`, credential.Hash, grantID, credential.Kind, credential.ExpiresAt); err != nil {
			return err
		}
	}
	return tx.Commit()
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

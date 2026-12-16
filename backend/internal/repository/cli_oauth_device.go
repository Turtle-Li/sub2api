package repository

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const cliOAuthDeviceHMACKeyName = "cli_oauth_device_hmac_key"

// DeviceCodeHMACKey loads or atomically initializes the persistent secret in
// security_secrets used for HMAC-SHA256 hashing of device user_codes and preview tokens.
func (r *cliOAuthRepository) DeviceCodeHMACKey(ctx context.Context) ([]byte, error) {
	if cached := r.deviceHMACKey.Load(); cached != nil && len(*cached) >= 32 {
		return *cached, nil
	}
	var raw string
	err := r.db.QueryRowContext(ctx, `SELECT value FROM security_secrets WHERE key=$1`, cliOAuthDeviceHMACKeyName).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		buf := make([]byte, 32)
		if _, randErr := rand.Read(buf); randErr != nil {
			return nil, randErr
		}
		generated := hex.EncodeToString(buf)
		if _, insErr := r.db.ExecContext(ctx, `INSERT INTO security_secrets (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`, cliOAuthDeviceHMACKeyName, generated); insErr != nil {
			return nil, insErr
		}
		err = r.db.QueryRowContext(ctx, `SELECT value FROM security_secrets WHERE key=$1`, cliOAuthDeviceHMACKeyName).Scan(&raw)
	}
	if err != nil {
		return nil, err
	}
	raw = strings.TrimSpace(raw)
	if len([]byte(raw)) < 32 {
		return nil, fmt.Errorf("stored secret %q must be at least 32 bytes", cliOAuthDeviceHMACKeyName)
	}
	key := []byte(raw)
	r.deviceHMACKey.Store(&key)
	return key, nil
}

func (r *cliOAuthRepository) pruneExpiredDeviceAuthorizations(ctx context.Context, pruneBefore time.Time) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM cli_oauth_device_authorizations WHERE device_code_hash IN (SELECT device_code_hash FROM cli_oauth_device_authorizations WHERE expires_at<$1 ORDER BY expires_at LIMIT 100 FOR UPDATE SKIP LOCKED)`, pruneBefore)
	return err
}

func (r *cliOAuthRepository) pruneExpiredCLIGrants(ctx context.Context, pruneBefore time.Time) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM cli_oauth_grants WHERE id IN (SELECT id FROM cli_oauth_grants WHERE expires_at<$1 ORDER BY expires_at LIMIT 100 FOR UPDATE SKIP LOCKED)`, pruneBefore)
	return err
}

func (r *cliOAuthRepository) CreateDeviceAuthorization(ctx context.Context, record *service.CLIOAuthDeviceAuthorization, pruneBefore time.Time) error {
	if err := r.pruneExpiredDeviceAuthorizations(ctx, pruneBefore); err != nil {
		return err
	}
	if err := r.pruneExpiredCLIGrants(ctx, record.CreatedAt.Add(-7*24*time.Hour)); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO cli_oauth_device_authorizations (device_code_hash,user_code_hash,client_id,resource,device_name,requested_scopes,status,created_at,expires_at,poll_interval,next_poll_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		record.DeviceCodeHash,
		record.UserCodeHash,
		record.ClientID,
		record.Resource,
		record.DeviceName,
		pq.Array(record.RequestedScopes),
		record.Status,
		record.CreatedAt,
		record.ExpiresAt,
		record.PollInterval,
		record.NextPollAt,
	)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return service.ErrCLIOAuthDeviceCollision
		}
		return err
	}
	return nil
}

const cliOAuthDeviceColumns = `device_code_hash,user_code_hash,client_id,resource,device_name,requested_scopes,grant_id,status,created_at,expires_at,decided_at,consumed_at,poll_interval,next_poll_at`

func scanCLIOAuthDevice(row interface{ Scan(...any) error }) (*service.CLIOAuthDeviceAuthorization, error) {
	rec := &service.CLIOAuthDeviceAuthorization{}
	var grantID sql.NullString
	err := row.Scan(
		&rec.DeviceCodeHash,
		&rec.UserCodeHash,
		&rec.ClientID,
		&rec.Resource,
		&rec.DeviceName,
		pq.Array(&rec.RequestedScopes),
		&grantID,
		&rec.Status,
		&rec.CreatedAt,
		&rec.ExpiresAt,
		&rec.DecidedAt,
		&rec.ConsumedAt,
		&rec.PollInterval,
		&rec.NextPollAt,
	)
	if err != nil {
		return nil, cliOAuthSQLError(err)
	}
	if grantID.Valid {
		v := grantID.String
		rec.GrantID = &v
	}
	return rec, nil
}

func (r *cliOAuthRepository) GetDeviceAuthorizationByUserCodeHash(ctx context.Context, userCodeHash string) (*service.CLIOAuthDeviceAuthorization, error) {
	return scanCLIOAuthDevice(r.db.QueryRowContext(ctx, `SELECT `+cliOAuthDeviceColumns+` FROM cli_oauth_device_authorizations WHERE user_code_hash=$1`, userCodeHash))
}

func (r *cliOAuthRepository) GetDeviceAuthorizationByCodeHash(ctx context.Context, deviceCodeHash string) (*service.CLIOAuthDeviceAuthorization, error) {
	return scanCLIOAuthDevice(r.db.QueryRowContext(ctx, `SELECT `+cliOAuthDeviceColumns+` FROM cli_oauth_device_authorizations WHERE device_code_hash=$1`, deviceCodeHash))
}

func latestWallClock(candidate time.Time) time.Time {
	live := time.Now().UTC()
	if live.After(candidate) {
		return live
	}
	return candidate
}

// ApproveDeviceAuthorization enforces strict lock ordering:
// users -> cli_oauth_grants -> cli_oauth_device_authorizations.
func (r *cliOAuthRepository) ApproveDeviceAuthorization(ctx context.Context, deviceCodeHash string, grant *service.CLIOAuthGrant, limit int, now time.Time) error {
	if err := r.pruneExpiredCLIGrants(ctx, now.Add(-7*24*time.Hour)); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var ownerID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, grant.UserID).Scan(&ownerID); err != nil {
		return cliOAuthSQLError(err)
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM cli_oauth_grants WHERE user_id=$1 AND revoked_at IS NULL AND expires_at>$2`, grant.UserID, latestWallClock(now)).Scan(&count); err != nil {
		return err
	}
	if count >= limit {
		return service.ErrCLIOAuthGrantLimit
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO cli_oauth_grants (id,client_id,client_name,user_id,token_version,resource,scopes,device_name,created_at,expires_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		grant.ID, grant.ClientID, grant.ClientName, grant.UserID, grant.TokenVersion, grant.Resource, pq.Array(grant.Scopes), grant.DeviceName, grant.CreatedAt, grant.ExpiresAt,
	); err != nil {
		return err
	}
	var status string
	var expiresAt time.Time
	if err := tx.QueryRowContext(ctx, `SELECT status,expires_at FROM cli_oauth_device_authorizations WHERE device_code_hash=$1 FOR UPDATE`, deviceCodeHash).Scan(&status, &expiresAt); err != nil {
		return cliOAuthSQLError(err)
	}
	checkedNow := latestWallClock(now)
	if !checkedNow.Before(expiresAt) {
		return service.ErrCLIOAuthDeviceExpired
	}
	if status != service.CLIDeviceStatusPending {
		return service.ErrCLIOAuthDeviceAlreadyDecided
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE cli_oauth_device_authorizations SET status=$2,grant_id=$3,decided_at=$4 WHERE device_code_hash=$1`,
		deviceCodeHash, service.CLIDeviceStatusApproved, grant.ID, checkedNow,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *cliOAuthRepository) DenyDeviceAuthorization(ctx context.Context, deviceCodeHash string, now time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var status string
	var expiresAt time.Time
	if err := tx.QueryRowContext(ctx, `SELECT status,expires_at FROM cli_oauth_device_authorizations WHERE device_code_hash=$1 FOR UPDATE`, deviceCodeHash).Scan(&status, &expiresAt); err != nil {
		return cliOAuthSQLError(err)
	}
	checkedNow := latestWallClock(now)
	if !checkedNow.Before(expiresAt) {
		return service.ErrCLIOAuthDeviceExpired
	}
	if status != service.CLIDeviceStatusPending {
		return service.ErrCLIOAuthDeviceAlreadyDecided
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE cli_oauth_device_authorizations SET status=$2,decided_at=$3 WHERE device_code_hash=$1`,
		deviceCodeHash, service.CLIDeviceStatusDenied, checkedNow,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordDevicePoll locks only the device row (never locks users or grants) to enforce RFC 8628 interval / slow_down.
func (r *cliOAuthRepository) RecordDevicePoll(ctx context.Context, deviceCodeHash string, now time.Time, slowDownStep time.Duration) (string, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var status string
	var expiresAt, nextPollAt time.Time
	var pollInterval int
	if err := tx.QueryRowContext(ctx, `SELECT status,expires_at,poll_interval,next_poll_at FROM cli_oauth_device_authorizations WHERE device_code_hash=$1 FOR UPDATE`, deviceCodeHash).
		Scan(&status, &expiresAt, &pollInterval, &nextPollAt); err != nil {
		return "", cliOAuthSQLError(err)
	}
	if status == service.CLIDeviceStatusDenied {
		return status, service.ErrCLIOAuthDeviceDenied
	}
	if status == service.CLIDeviceStatusConsumed {
		return status, service.ErrCLIOAuthNotFound
	}
	checkedNow := latestWallClock(now)
	if !checkedNow.Before(expiresAt) {
		return status, service.ErrCLIOAuthDeviceExpired
	}
	if status == service.CLIDeviceStatusApproved {
		return status, service.ErrCLIOAuthDeviceApproved
	}
	stepSec := int(slowDownStep / time.Second)
	if stepSec <= 0 {
		stepSec = 5
	}
	maxSec := int(service.CLIOAuthDeviceMaxPollInterval / time.Second)
	if checkedNow.Before(nextPollAt) {
		newInterval := pollInterval + stepSec
		if newInterval > maxSec {
			newInterval = maxSec
		}
		newNext := checkedNow.Add(time.Duration(newInterval) * time.Second)
		if _, err := tx.ExecContext(ctx, `UPDATE cli_oauth_device_authorizations SET poll_interval=$2,next_poll_at=$3 WHERE device_code_hash=$1`, deviceCodeHash, newInterval, newNext); err != nil {
			return status, err
		}
		if err := tx.Commit(); err != nil {
			return status, err
		}
		return status, service.ErrCLIOAuthDeviceSlowDown
	}
	newNext := checkedNow.Add(time.Duration(pollInterval) * time.Second)
	if _, err := tx.ExecContext(ctx, `UPDATE cli_oauth_device_authorizations SET next_poll_at=$2 WHERE device_code_hash=$1`, deviceCodeHash, newNext); err != nil {
		return status, err
	}
	if err := tx.Commit(); err != nil {
		return status, err
	}
	return status, service.ErrCLIOAuthDevicePending
}

// ExchangeDeviceAuthorization atomically validates user, grant, and approved device row
// under strict lock order: users -> cli_oauth_grants -> cli_oauth_device_authorizations -> cli_oauth_credentials.
func (r *cliOAuthRepository) ExchangeDeviceAuthorization(
	ctx context.Context,
	deviceCodeHash string,
	grantID string,
	userID int64,
	now time.Time,
	fullGrantExpiry time.Time,
	access *service.CLIOAuthCredential,
	refresh *service.CLIOAuthCredential,
	checkLockedUser func(*service.User, *service.CLIOAuthGrant) bool,
) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// 1. Lock user row first.
	lockedUser := &service.User{}
	if err := tx.QueryRowContext(ctx, `SELECT id,email,password_hash,status,deleted_at FROM users WHERE id=$1 FOR UPDATE`, userID).
		Scan(&lockedUser.ID, &lockedUser.Email, &lockedUser.PasswordHash, &lockedUser.Status, &lockedUser.DeletedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrCLIOAuthDeviceNotEligible
		}
		return err
	}

	// 2. Lock grant row second.
	lockedGrant, err := scanCLIOAuthGrant(tx.QueryRowContext(ctx, `SELECT `+cliOAuthGrantColumns+` FROM cli_oauth_grants WHERE id=$1 FOR UPDATE`, grantID))
	if err != nil {
		return err
	}

	// 3. Lock device authorization row third.
	var status string
	var deviceExpiresAt time.Time
	var boundGrantID sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT status,expires_at,grant_id FROM cli_oauth_device_authorizations WHERE device_code_hash=$1 FOR UPDATE`, deviceCodeHash).
		Scan(&status, &deviceExpiresAt, &boundGrantID); err != nil {
		return cliOAuthSQLError(err)
	}

	if !boundGrantID.Valid || boundGrantID.String != lockedGrant.ID || lockedGrant.UserID != lockedUser.ID {
		return service.ErrCLIOAuthNotFound
	}
	if status == service.CLIDeviceStatusConsumed {
		return service.ErrCLIOAuthNotFound
	}
	if status == service.CLIDeviceStatusDenied {
		return service.ErrCLIOAuthDeviceDenied
	}
	checkedNow := latestWallClock(now)
	if !checkedNow.Before(deviceExpiresAt) {
		return service.ErrCLIOAuthDeviceExpired
	}
	if lockedGrant.RevokedAt != nil {
		return service.ErrCLIOAuthDeviceNotEligible
	}
	if checkLockedUser != nil && !checkLockedUser(lockedUser, lockedGrant) {
		return service.ErrCLIOAuthDeviceNotEligible
	}
	if status != service.CLIDeviceStatusApproved {
		return service.ErrCLIOAuthDevicePending
	}
	if !checkedNow.Before(lockedGrant.ExpiresAt) {
		return service.ErrCLIOAuthDeviceExpired
	}

	// 4. Activate full 30-day grant lifetime, consume device code, and issue credentials atomically.
	if _, err := tx.ExecContext(ctx, `UPDATE cli_oauth_grants SET expires_at=$2 WHERE id=$1`, lockedGrant.ID, fullGrantExpiry); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE cli_oauth_device_authorizations SET status=$2,consumed_at=$3 WHERE device_code_hash=$1`, deviceCodeHash, service.CLIDeviceStatusConsumed, checkedNow); err != nil {
		return err
	}
	for _, credential := range []*service.CLIOAuthCredential{access, refresh} {
		if credential == nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO cli_oauth_credentials (key_hash,grant_id,kind,expires_at) VALUES ($1,$2,$3,$4)`, credential.Hash, lockedGrant.ID, credential.Kind, credential.ExpiresAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *cliOAuthRepository) ListPendingExchangeGrantIDs(ctx context.Context, userID int64, now time.Time) (map[string]bool, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT d.grant_id FROM cli_oauth_device_authorizations d INNER JOIN cli_oauth_grants g ON g.id = d.grant_id WHERE g.user_id=$1 AND d.status=$2 AND d.expires_at>$3 AND g.revoked_at IS NULL`,
		userID, service.CLIDeviceStatusApproved, now,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]bool)
	for rows.Next() {
		var gid string
		if err := rows.Scan(&gid); err != nil {
			return nil, err
		}
		out[gid] = true
	}
	return out, rows.Err()
}

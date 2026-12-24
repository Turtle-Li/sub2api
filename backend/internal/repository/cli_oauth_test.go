package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestCLIOAuthRepositoryConcurrentTouch(t *testing.T) {
	for _, active := range []bool{true, false} {
		db, mock, e := sqlmock.New()
		require.NoError(t, e)
		now := time.Now().UTC()
		mock.ExpectExec(`UPDATE cli_oauth_grants SET last_used_at=.*last_used_at <=`).WithArgs("g", now, now.Add(-time.Minute)).WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectQuery(`SELECT EXISTS`).WithArgs("g", now).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(active))
		e = NewCLIOAuthRepository(db).TouchGrant(t.Context(), "g", now)
		if active {
			require.NoError(t, e)
		} else {
			require.ErrorIs(t, e, service.ErrCLIOAuthNotFound)
		}
		require.NoError(t, mock.ExpectationsWereMet())
		mock.ExpectClose()
		require.NoError(t, db.Close())
	}
}

func TestCLIOAuthRepositoryConsumptionCommitsReplayRevocation(t *testing.T) {
	for _, rotating := range []bool{false, true} {
		t.Run(map[bool]string{false: "code", true: "refresh"}[rotating], func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			repo := NewCLIOAuthRepository(db)
			now := time.Now().UTC()
			used := now.Add(-time.Minute)
			mock.ExpectBegin()
			expectCLIGrantLock(mock, nil, now.Add(time.Hour), now)
			if rotating {
				expectCLIRefreshLock(mock, now.Add(time.Hour), &used, nil, 0)
			} else {
				mock.ExpectQuery(`SELECT expires_at,consumed_at FROM cli_oauth_codes WHERE code_hash=\$1 AND grant_id=\$2 FOR UPDATE`).WithArgs("old-hash", "grant").
					WillReturnRows(sqlmock.NewRows([]string{"expires_at", "consumed_at"}).AddRow(now.Add(time.Hour), used))
			}
			if rotating {
				mock.ExpectExec(`UPDATE cli_oauth_grants SET revoked_at=\$2 WHERE id=\$1`).WithArgs("grant", now).WillReturnResult(sqlmock.NewResult(0, 1))
				// The security change MUST commit despite returning an error to OAuth.
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			if rotating {
				err = repo.RotateRefresh(context.Background(), "old-hash", "grant", "", now, nil, nil)
			} else {
				err = repo.ExchangeCode(context.Background(), "old-hash", "grant", now, nil, nil)
			}
			require.ErrorIs(t, err, service.ErrCLIOAuthNotFound)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestCLIOAuthRepositoryConsumptionAndIssuanceAreOneTransaction(t *testing.T) {
	for _, rotating := range []bool{false, true} {
		for _, failInsert := range []bool{false, true} {
			t.Run(map[bool]string{false: "code", true: "refresh"}[rotating]+map[bool]string{false: "/commit", true: "/rollback"}[failInsert], func(t *testing.T) {
				db, mock, err := sqlmock.New()
				require.NoError(t, err)
				defer func() { _ = db.Close() }()
				repo := NewCLIOAuthRepository(db)
				now := time.Now().UTC()
				access := &service.CLIOAuthCredential{Hash: "access-digest", GrantID: "grant", Kind: "access", ExpiresAt: now.Add(10 * time.Minute)}
				refresh := &service.CLIOAuthCredential{Hash: "refresh-digest", GrantID: "grant", Kind: "refresh", ExpiresAt: now.Add(time.Hour)}
				mock.ExpectBegin()
				expectCLIGrantLock(mock, nil, now.Add(time.Hour), now)
				parent, expiry := "", refresh.ExpiresAt
				if rotating {
					parent, expiry = "old-hash", now.Add(service.CLIOAuthGrantLifetime)
					expectCLIRefreshLock(mock, now.Add(time.Hour), nil, nil, 0)
					mock.ExpectExec(`UPDATE cli_oauth_credentials SET used_at=\$2, refresh_attempt_hash=NULLIF\(\$3, ''\) WHERE key_hash=\$1`).WithArgs("old-hash", now, "digest").WillReturnResult(sqlmock.NewResult(0, 1))
					mock.ExpectExec(`UPDATE cli_oauth_grants SET expires_at=\$2, last_used_at=\$3 WHERE id=\$1`).WithArgs("grant", expiry, now).WillReturnResult(sqlmock.NewResult(0, 1))
				} else {
					mock.ExpectQuery(`SELECT expires_at,consumed_at FROM cli_oauth_codes`).WithArgs("old-hash", "grant").WillReturnRows(sqlmock.NewRows([]string{"expires_at", "consumed_at"}).AddRow(now.Add(time.Hour), nil))
					mock.ExpectExec(`UPDATE cli_oauth_codes SET consumed_at=\$2 WHERE code_hash=\$1`).WithArgs("old-hash", now).WillReturnResult(sqlmock.NewResult(0, 1))
				}
				mock.ExpectExec(`INSERT INTO cli_oauth_credentials .*parent_refresh_hash`).WithArgs(access.Hash, "grant", "access", access.ExpiresAt, parent).WillReturnResult(sqlmock.NewResult(0, 1))
				insert := mock.ExpectExec(`INSERT INTO cli_oauth_credentials .*parent_refresh_hash`).WithArgs(refresh.Hash, "grant", "refresh", expiry, parent)
				injected := errors.New("database unavailable")
				if failInsert {
					insert.WillReturnError(injected)
					mock.ExpectRollback()
				} else {
					insert.WillReturnResult(sqlmock.NewResult(0, 1))
					mock.ExpectCommit()
				}
				if rotating {
					err = repo.RotateRefresh(context.Background(), "old-hash", "grant", "digest", now, access, refresh)
				} else {
					err = repo.ExchangeCode(context.Background(), "old-hash", "grant", now, access, refresh)
				}
				if failInsert {
					require.ErrorIs(t, err, injected)
				} else {
					require.NoError(t, err)
				}
				require.NoError(t, mock.ExpectationsWereMet())
			})
		}
	}
}

func TestCLIOAuthRepositoryRejectsExpiredAndRevokedFamilies(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		repo := NewCLIOAuthRepository(db)
		now := time.Now().UTC()
		var revokedAt *time.Time
		expiry := now.Add(-time.Second)
		if revoked {
			revokedAt, expiry = &now, now.Add(time.Hour)
		}
		mock.ExpectBegin()
		expectCLIGrantLock(mock, revokedAt, expiry, now)
		mock.ExpectRollback()
		err = repo.RotateRefresh(context.Background(), "old-hash", "grant", "", now, nil, nil)
		require.ErrorIs(t, err, service.ErrCLIOAuthNotFound)
		require.NoError(t, mock.ExpectationsWereMet())
		mock.ExpectClose()
		require.NoError(t, db.Close())
	}
}

func expectCLIGrantLock(mock sqlmock.Sqlmock, revoked *time.Time, expiry, created time.Time) {
	mock.ExpectQuery(`SELECT revoked_at,expires_at,created_at FROM cli_oauth_grants WHERE id=\$1 FOR UPDATE`).WithArgs("grant").
		WillReturnRows(sqlmock.NewRows([]string{"revoked_at", "expires_at", "created_at"}).AddRow(revoked, expiry, created))
}

func expectCLIRefreshLock(mock sqlmock.Sqlmock, expiry time.Time, used *time.Time, attempt any, count int) {
	mock.ExpectQuery(`SELECT expires_at,used_at,refresh_attempt_hash,recovery_count FROM cli_oauth_credentials WHERE key_hash=\$1 AND grant_id=\$2 AND kind='refresh' FOR UPDATE`).WithArgs("old-hash", "grant").
		WillReturnRows(sqlmock.NewRows([]string{"expires_at", "used_at", "refresh_attempt_hash", "recovery_count"}).AddRow(expiry, used, attempt, count))
}

func TestCLIOAuthRepositoryRecovery(t *testing.T) {
	now := time.Now().UTC()
	limit := now.Add(time.Hour)
	for _, tc := range []struct {
		name, attempt            string
		age                      time.Duration
		count                    int
		expires                  time.Time
		checkBranch, recoverable bool
	}{
		{"last allowed recovery", "digest", 10 * time.Minute, 2, limit, true, true},
		{"advanced child or other branch", "digest", time.Minute, 0, limit, true, false},
		{"wrong attempt", "other", time.Minute, 0, limit, false, false},
		{"missing attempt", "", time.Minute, 0, limit, false, false},
		{"clock regression", "digest", -time.Second, 0, limit, false, false},
		{"outside window", "digest", 10*time.Minute + time.Second, 0, limit, false, false},
		{"exhausted", "digest", time.Minute, 3, limit, false, false},
		{"expired parent", "digest", time.Minute, 0, now, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			used := now.Add(-tc.age)
			mock.ExpectBegin()
			expectCLIGrantLock(mock, nil, now.Add(time.Minute), limit.Add(-service.CLIOAuthGrantMaxLifetime))
			expectCLIRefreshLock(mock, tc.expires, &used, "digest", tc.count)
			if tc.checkBranch {
				mock.ExpectQuery(`SELECT NOT EXISTS .*kind='refresh'.*parent_refresh_hash=\$2 AND used_at IS NOT NULL.*used_at IS NULL AND \(parent_refresh_hash IS NULL OR parent_refresh_hash<>\$2`).WithArgs("grant", "old-hash").WillReturnRows(sqlmock.NewRows([]string{"safe"}).AddRow(tc.recoverable))
			}
			if tc.recoverable {
				mock.ExpectExec(`DELETE FROM cli_oauth_credentials WHERE grant_id=\$1 AND parent_refresh_hash=\$2 AND used_at IS NULL`).WithArgs("grant", "old-hash").WillReturnResult(sqlmock.NewResult(0, 2))
				mock.ExpectExec(`UPDATE cli_oauth_credentials SET recovery_count = recovery_count \+ 1 WHERE key_hash=\$1`).WithArgs("old-hash").WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(`UPDATE cli_oauth_grants SET expires_at=\$2, last_used_at=\$3 WHERE id=\$1`).WithArgs("grant", limit, now).WillReturnResult(sqlmock.NewResult(0, 1))
				for _, kind := range []string{"access", "refresh"} {
					mock.ExpectExec(`INSERT INTO cli_oauth_credentials .*parent_refresh_hash`).WithArgs(kind+"-hash", "grant", kind, limit, "old-hash").WillReturnResult(sqlmock.NewResult(0, 1))
				}
			} else {
				mock.ExpectExec(`UPDATE cli_oauth_grants SET revoked_at=\$2 WHERE id=\$1`).WithArgs("grant", now).WillReturnResult(sqlmock.NewResult(0, 1))
			}
			mock.ExpectCommit()
			access := &service.CLIOAuthCredential{Kind: "access", Hash: "access-hash", ExpiresAt: now.Add(12 * time.Hour)}
			refresh := &service.CLIOAuthCredential{Kind: "refresh", Hash: "refresh-hash", ExpiresAt: now.Add(30 * 24 * time.Hour)}
			err = NewCLIOAuthRepository(db).RotateRefresh(context.Background(), "old-hash", "grant", tc.attempt, now, access, refresh)
			if tc.recoverable {
				require.NoError(t, err)
				require.Equal(t, limit, access.ExpiresAt)
				require.Equal(t, limit, refresh.ExpiresAt)
			} else {
				require.ErrorIs(t, err, service.ErrCLIOAuthNotFound)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestCLIOAuthRepositoryAuthorizationSerializesLimit(t *testing.T) {
	for _, atLimit := range []bool{false, true} {
		t.Run(map[bool]string{false: "create", true: "at limit"}[atLimit], func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			repo := NewCLIOAuthRepository(db)
			now := time.Now().UTC()
			grant := &service.CLIOAuthGrant{ID: "grant", ClientID: "client", ClientName: "Client", UserID: 7, TokenVersion: 42, Resource: service.CLIResource, Scopes: []string{"account:read"}, DeviceName: "Laptop", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
			code := &service.CLIOAuthCode{Hash: "code-digest", GrantID: grant.ID, ClientID: grant.ClientID, RedirectURI: "https://client.example/cb", Resource: grant.Resource, CodeChallenge: "challenge", ExpiresAt: now.Add(time.Minute)}
			count := 19
			if atLimit {
				count = 20
			}
			// Bounded retention runs before the owner row is locked.
			mock.ExpectExec(`DELETE FROM cli_oauth_grants WHERE id IN \(SELECT id FROM cli_oauth_grants WHERE expires_at<\$1 ORDER BY expires_at LIMIT 100 FOR UPDATE SKIP LOCKED\)`).WithArgs(now.Add(-7 * 24 * time.Hour)).WillReturnResult(sqlmock.NewResult(0, 2))
			mock.ExpectBegin()
			mock.ExpectQuery(`SELECT id FROM users WHERE id=\$1 AND deleted_at IS NULL FOR UPDATE`).WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
			mock.ExpectQuery(`SELECT COUNT\(\*\) FROM cli_oauth_grants WHERE user_id=\$1 AND revoked_at IS NULL AND expires_at>\$2`).WithArgs(int64(7), now).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(count))
			if atLimit {
				mock.ExpectRollback()
				require.ErrorIs(t, repo.CreateAuthorization(context.Background(), grant, code, 20), service.ErrCLIOAuthGrantLimit)
			} else {
				mock.ExpectExec(`INSERT INTO cli_oauth_grants`).WithArgs(grant.ID, grant.ClientID, grant.ClientName, grant.UserID, grant.TokenVersion, grant.Resource, pq.Array(grant.Scopes), grant.DeviceName, grant.CreatedAt, grant.ExpiresAt).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectExec(`INSERT INTO cli_oauth_codes`).WithArgs(code.Hash, code.GrantID, code.ClientID, code.RedirectURI, code.Resource, code.CodeChallenge, code.ExpiresAt).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
				require.NoError(t, repo.CreateAuthorization(context.Background(), grant, code, 20))
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

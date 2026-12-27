package admin

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/enttest"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

type balanceTestUsers struct {
	service.UserRepository
	onBegin func(*service.AdminBalanceTx)
}

func (r *balanceTestUsers) BeginAdminBalanceTx(ctx context.Context, id int64) (*service.AdminBalanceTx, error) {
	starter, ok := r.UserRepository.(interface {
		BeginAdminBalanceTx(context.Context, int64) (*service.AdminBalanceTx, error)
	})
	if !ok {
		return nil, errors.New("test repository does not support balance transactions")
	}
	tx, err := starter.BeginAdminBalanceTx(ctx, id)
	if err == nil && r.onBegin != nil {
		r.onBegin(tx)
	}
	return tx, err
}

type balanceAuthInvalidator struct {
	service.APIKeyAuthCacheInvalidator
	ids []int64
}

func (s *balanceAuthInvalidator) InvalidateAuthCacheByUserID(_ context.Context, id int64) {
	s.ids = append(s.ids, id)
}

type balanceFixture struct {
	client *dbent.Client
	admin  service.AdminService
	users  *balanceTestUsers
	auth   *balanceAuthInvalidator
	id     int64
}

func newAdminBalanceFixture(t *testing.T) *balanceFixture {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec("PRAGMA foreign_keys = ON")
	require.NoError(t, err)
	client := enttest.NewClient(t, enttest.WithOptions(dbent.Driver(entsql.OpenDB(dialect.SQLite, db))))
	t.Cleanup(func() { _ = client.Close() })
	// The PostgreSQL migration supplies timestamp defaults missing from Ent's SQLite schema.
	_, err = db.Exec(`CREATE TEMP TABLE idempotency_records (
		id INTEGER PRIMARY KEY, scope TEXT, idempotency_key_hash TEXT, request_fingerprint TEXT, status TEXT,
		response_status INTEGER, response_body TEXT, error_reason TEXT, locked_until TIMESTAMP, expires_at TIMESTAMP,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP, updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(scope,idempotency_key_hash))`)
	require.NoError(t, err)
	u := client.User.Create().SetEmail("member@example.test").SetPasswordHash("test-only").
		SetUsername("member").SetBalance(10).SetNotes("内部备注").SaveX(t.Context())
	userRepo, codes, idempotency := testutil.AdminBalanceRepositories(client, db)
	users := &balanceTestUsers{UserRepository: userRepo}
	auth := &balanceAuthInvalidator{}
	admin := service.NewAdminService(nil, users, nil, nil, nil, nil, codes,
		nil, nil, nil, nil, nil, auth, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	previous := service.DefaultIdempotencyCoordinator()
	t.Cleanup(func() { service.SetDefaultIdempotencyCoordinator(previous) })
	service.SetDefaultIdempotencyCoordinator(service.NewIdempotencyCoordinator(
		idempotency, service.DefaultIdempotencyConfig()))
	return &balanceFixture{client: client, admin: admin, users: users, auth: auth, id: u.ID}
}

func (f *balanceFixture) request(body string, restricted bool) *httptest.ResponseRecorder {
	r := gin.New()
	h := NewUserHandler(f.admin, nil, nil, nil, nil, nil, nil)
	r.POST("/users/:id/balance", h.UpdateBalance)
	req := httptest.NewRequest(http.MethodPost, "/users/"+strconv.FormatInt(f.id, 10)+"/balance", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "test-adjustment")
	if restricted {
		req = req.WithContext(adminaccess.WithPrincipal(req.Context(), &adminaccess.Principal{
			KeyID: "limited", Policy: adminaccess.Policy{GlobalPermissions: []string{"users.balance.write"}},
		}))
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestAdminUserBalanceAtomicCommitAndReplay(t *testing.T) {
	const body = `{"balance":4,"operation":"add","notes":"adjustment"}`
	for _, mode := range []string{"success", "lost commit acknowledgement", "restricted"} {
		t.Run(mode, func(t *testing.T) {
			f := newAdminBalanceFixture(t)
			ctx := t.Context()
			if mode == "lost commit acknowledgement" {
				f.users.onBegin = func(store *service.AdminBalanceTx) {
					store.Tx.OnCommit(func(next dbent.Committer) dbent.Committer {
						return dbent.CommitFunc(func(ctx context.Context, tx *dbent.Tx) error {
							if err := next.Commit(ctx, tx); err != nil {
								return err
							}
							return errors.New("lost commit acknowledgement")
						})
					})
				}
			}
			restricted := mode == "restricted"
			first := f.request(body, restricted)
			if mode == "lost commit acknowledgement" {
				require.Equal(t, http.StatusServiceUnavailable, first.Code, first.Body.String())
				require.Empty(t, f.auth.ids)
			} else {
				require.Equal(t, http.StatusOK, first.Code, first.Body.String())
				require.Equal(t, []int64{f.id}, f.auth.ids)
			}
			record := f.client.IdempotencyRecord.Query().OnlyX(ctx)
			require.Equal(t, service.IdempotencyStatusSucceeded, record.Status)
			require.Equal(t, http.StatusOK, *record.ResponseStatus)
			require.Nil(t, record.LockedUntil)
			replayed := f.request(body, restricted)
			require.Equal(t, http.StatusOK, replayed.Code, replayed.Body.String())
			require.Equal(t, "true", replayed.Header().Get("X-Idempotency-Replayed"))
			if first.Code == http.StatusOK {
				require.JSONEq(t, first.Body.String(), replayed.Body.String())
			}
			if restricted {
				require.JSONEq(t, `{"id":`+strconv.FormatInt(f.id, 10)+`}`, *record.ResponseBody)
				require.NotContains(t, replayed.Body.String(), "balance")
				require.NotContains(t, replayed.Body.String(), "内部备注")
			} else {
				require.Contains(t, replayed.Body.String(), `"balance":14`)
			}
			require.Equal(t, 14.0, f.client.User.GetX(ctx, f.id).Balance)
			code := f.client.RedeemCode.Query().OnlyX(ctx)
			require.Equal(t, service.AdjustmentTypeAdminBalance, code.Type)
			require.Equal(t, service.StatusUsed, code.Status)
			require.Equal(t, 4.0, code.Value)
			require.Equal(t, f.id, *code.UsedBy)
			require.Equal(t, "adjustment", *code.Notes)
		})
	}
}

type balanceSnapshotFailure struct{ service.UserRepository }

func (balanceSnapshotFailure) GetByID(context.Context, int64) (*service.User, error) {
	return nil, errors.New("membership view unavailable")
}

func TestAdminUserBalanceRollback(t *testing.T) {
	for _, mode := range []string{"lost claim", "adjustment failure", "snapshot failure", "negative balance", "team principal"} {
		t.Run(mode, func(t *testing.T) {
			f := newAdminBalanceFixture(t)
			ctx := t.Context()
			body := `{"balance":4,"operation":"add"}`
			switch mode {
			case "lost claim":
				f.users.onBegin = func(store *service.AdminBalanceTx) {
					_, err := store.Tx.Client().ExecContext(ctx, `UPDATE idempotency_records SET locked_until=NULL`)
					require.NoError(t, err)
				}
			case "adjustment failure":
				_, err := f.client.ExecContext(ctx, `CREATE TRIGGER reject_adjustment BEFORE INSERT ON redeem_codes
					BEGIN SELECT RAISE(ABORT, 'adjustment unavailable'); END`)
				require.NoError(t, err)
			case "snapshot failure":
				f.users.onBegin = func(store *service.AdminBalanceTx) {
					store.Users = balanceSnapshotFailure{store.Users}
				}
			case "negative balance":
				body = `{"balance":11,"operation":"subtract"}`
			case "team principal":
				f.client.User.UpdateOneID(f.id).SetEmail("team-principal-1@team.sub2api.invalid").SaveX(ctx)
			}
			w := f.request(body, false)
			require.GreaterOrEqual(t, w.Code, 400, w.Body.String())
			if mode == "lost claim" {
				require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), "IDEMPOTENCY_IN_PROGRESS")
			}
			require.Equal(t, 10.0, f.client.User.GetX(ctx, f.id).Balance)
			require.Zero(t, f.client.RedeemCode.Query().CountX(ctx))
			require.NotEqual(t, service.IdempotencyStatusSucceeded, f.client.IdempotencyRecord.Query().OnlyX(ctx).Status)
			require.Empty(t, f.auth.ids)
		})
	}
}

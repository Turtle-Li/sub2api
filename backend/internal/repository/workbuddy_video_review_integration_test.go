//go:build integration

package repository

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type workBuddyOpsFixture struct {
	ledger   service.WorkBuddyVideoJobRepository
	ops      *opsRepository
	gw       *service.OpenAIGatewayService
	group    *service.Group
	account  *service.Account
	owner    *service.User
	operator int64
	rule     *service.OpsAlertRule
	request  func(string, string, any) *httptest.ResponseRecorder
	staffJWT string
	ownerJWT string
}

func newWorkBuddyOpsFixture(t *testing.T, upstream service.HTTPUpstream) workBuddyOpsFixture {
	t.Helper()
	ctx := t.Context()
	db, c := integrationDB, testEntClient(t)
	users := NewUserRepository(c, db)
	group := mustCreateGroup(t, c, &service.Group{Name: "H3 ops " + uuid.NewString(), Platform: service.PlatformOpenAI,
		IsExclusive: true, RateMultiplier: 1, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{service.GoodPutH3Model}}})
	price := .15
	group.VideoPrice720P = &price
	account := mustCreateAccount(t, c, &service.Account{Name: "Offline WorkBuddy Ops", Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI,
		Credentials: map[string]any{"base_url": testWorkBuddyRelayOrigin + "/v1", "api_key": "local-fixture", "model_mapping": map[string]any{service.GoodPutH3Model: "cn:minimax-video-h3"}}})
	owner := mustCreateUser(t, c, &service.User{Balance: 5})
	staff := mustCreateUser(t, c, &service.User{Role: service.RoleAdmin})
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Ops.Enabled = true
	cfg.JWT.Secret, cfg.JWT.ExpireHour = uuid.NewString(), 1
	cfg.Gateway.WorkBuddyVideoBaseURL, cfg.Gateway.WorkBuddyVideoPreferH3 = testWorkBuddyRelayOrigin, true
	billing := service.NewBillingService(cfg, nil)
	ledger := &usageBillingRepository{db: db}
	gw := service.NewOpenAIGatewayService(nil, nil, ledger, users, nil, nil, nil, cfg, nil, nil,
		billing, nil, nil, upstream, nil, nil, nil, service.NewModelPricingResolver(nil, billing), nil, nil, nil, nil)
	t.Cleanup(gw.CloseOpenAIWSPool)
	ops := &opsRepository{db: db}
	opsService := service.NewOpsService(ops, nil, cfg, nil, users, nil, nil, gw, nil, nil, nil)
	h := adminhandler.NewOpsHandler(opsService)
	auth := service.NewAuthService(c, users, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	userService := service.NewUserService(users, nil, nil, nil)
	router := gin.New()
	router.POST("/:id", gin.HandlerFunc(middleware.NewAdminAuthMiddleware(auth, userService, nil, nil)), h.ResolveWorkBuddyVideoReview)
	request := func(id, token string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var data bytes.Buffer
		require.NoError(t, json.NewEncoder(&data).Encode(body))
		r := httptest.NewRequest(http.MethodPost, "/"+id, &data)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	tokenFor := func(u *service.User) string {
		t.Helper()
		current, err := users.GetByID(ctx, u.ID)
		require.NoError(t, err)
		token, err := auth.GenerateToken(ctx, current)
		require.NoError(t, err)
		return token
	}
	var rule service.OpsAlertRule
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id,name,severity FROM ops_alert_rules WHERE metric_type=$1 AND enabled`, service.OpsAlertMetricWorkBuddyVideoIncident).Scan(&rule.ID, &rule.Name, &rule.Severity))
	return workBuddyOpsFixture{ledger: ledger.WorkBuddyVideoJobs(), ops: ops, gw: gw, group: group, account: account, owner: owner,
		operator: staff.ID, rule: &rule, request: request, staffJWT: tokenFor(staff), ownerJWT: tokenFor(owner)}
}

func (f workBuddyOpsFixture) key(t *testing.T) *service.APIKey {
	t.Helper()
	key := mustCreateApiKey(t, testEntClient(t), &service.APIKey{UserID: f.owner.ID, GroupID: &f.group.ID, Quota: 5})
	key.Group, key.User = f.group, f.owner
	return key
}

func (f workBuddyOpsFixture) resolve(t *testing.T, id string, evidence service.WorkBuddyVideoReviewEvidence, applied bool, state string) service.WorkBuddyVideoReviewResult {
	t.Helper()
	w := f.request(id, f.staffJWT, evidence)
	require.Equal(t, 200, w.Code, w.Body.String())
	var body struct {
		Data service.WorkBuddyVideoReviewResult
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, applied, body.Data.Applied)
	require.Equal(t, state, body.Data.State)
	return body.Data
}

func TestWorkBuddyVideoOpsReviewLostAcknowledgementAndExpiry(t *testing.T) {
	ctx := t.Context()
	posts := 0
	f := newWorkBuddyOpsFixture(t, offlineVideoUpstream{do: func(req *http.Request, _ int64) (*http.Response, error) {
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, testWorkBuddyRelayOrigin+"/v1/videos/generations", req.URL.String())
		posts++
		return nil, io.ErrUnexpectedEOF // The relay may have accepted; acknowledgement was lost.
	}})
	key := f.key(t)
	request, err := service.ParseGoodPutVideoRequest("application/json", []byte(`{"model":"minimax/h3","seconds":5,"prompt":"local-only fixture"}`))
	require.NoError(t, err)
	body, err := request.WorkBuddyVideoBody()
	require.NoError(t, err)
	_, err = f.gw.SubmitWorkBuddyVideoJob(ctx, key, f.account, request.Info(), body)
	var uncertain *service.GoodPutVideoError
	require.ErrorAs(t, err, &uncertain)
	require.Equal(t, "video_outcome_unconfirmed", uncertain.Code)
	var reservation string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `UPDATE workbuddy_video_jobs SET next_poll_at=NOW()-INTERVAL '1 day'
		WHERE api_key_id=$1 RETURNING id`, key.ID).Scan(&reservation))
	job, err := f.ledger.ClaimVideoJob(ctx)
	require.NoError(t, err)
	require.NotNil(t, job)
	require.Equal(t, reservation, job.ID)
	require.Empty(t, job.NativeID)
	assertWorkBuddyTestWallet(t, f.owner.ID, 4.25, .75)

	scan := func(reason string) *service.OpsAlertEvent {
		t.Helper()
		events, err := f.ops.SyncWorkBuddyVideoAlerts(ctx, f.rule, &f.group.ID)
		require.NoError(t, err)
		require.Len(t, events, 1)
		e := events[0]
		require.Equal(t, service.OpsAlertStatusFiring, e.Status)
		require.Equal(t, reservation, e.Dimensions["reservation_id"])
		require.Equal(t, reason, e.Dimensions["review_reason"])
		return e
	}
	event := scan("receipt_missing")
	require.Equal(t, event.ID, scan("receipt_missing").ID)
	require.ErrorIs(t, f.ops.UpdateAlertEventStatus(ctx, event.ID, service.OpsAlertStatusManualResolved, nil), service.ErrWorkBuddyVideoReviewState)

	accept := service.WorkBuddyVideoReviewEvidence{Outcome: service.WorkBuddyVideoAccepted, AccountID: f.account.ID,
		RelayOrigin: testWorkBuddyRelayOrigin, NativeID: "fixture-WandVideo-lost-ack", Reference: "OPS-accept-42"}
	require.Equal(t, 403, f.request(reservation, f.ownerJWT, accept).Code)
	missingEvidence := accept
	missingEvidence.Reference = ""
	require.Equal(t, 400, f.request(reservation, f.staffJWT, missingEvidence).Code)
	wrongOrigin := accept
	wrongOrigin.RelayOrigin = "https://different-relay.invalid"
	require.Equal(t, 409, f.request(reservation, f.staffJWT, wrongOrigin).Code)
	wrongAccount := accept
	wrongAccount.AccountID++
	require.Equal(t, 409, f.request(reservation, f.staffJWT, wrongAccount).Code)
	accepted := f.resolve(t, reservation, accept, true, "pending")
	require.True(t, service.IsWorkBuddyVideoTaskID(accepted.TaskID))
	f.resolve(t, reservation, accept, false, "pending")
	acceptedJob, err := f.gw.FindWorkBuddyVideoJob(ctx, key, accepted.TaskID)
	require.NoError(t, err)
	require.NotNil(t, acceptedJob)
	require.Equal(t, job.CreatedAt, acceptedJob.CreatedAt)
	_, err = integrationDB.ExecContext(ctx, `UPDATE workbuddy_video_jobs SET created_at=NOW()-INTERVAL '12 hours 1 second' WHERE id=$1`, reservation)
	require.NoError(t, err)
	applied, err := f.ledger.ReviewWorkBuddyVideoJob(ctx, reservation, service.GoodPutReviewReceiptExpired)
	require.NoError(t, err)
	require.True(t, applied)
	require.Equal(t, event.ID, scan("receipt_expired").ID, "expiry reopens the original incident")
	assertWorkBuddyTestWallet(t, f.owner.ID, 4.25, .75)

	bad := accept
	bad.Outcome, bad.NativeID, bad.RejectionCode = service.WorkBuddyVideoNotDispatched, "", "receipt_expired"
	require.Equal(t, 400, f.request(reservation, f.staffJWT, bad).Code)
	bad.RejectionCode = "no_account"
	require.Equal(t, 409, f.request(reservation, f.staffJWT, bad).Code, "a positive acceptance invalidates even a purported pre-dispatch rejection")
	complete := accept
	complete.Outcome, complete.Reference, complete.BilledSeconds = service.WorkBuddyVideoCompleted, "OPS-h3-meter-42", 4
	bad = complete
	bad.BilledSeconds = 6
	require.Equal(t, 400, f.request(reservation, f.staffJWT, bad).Code)
	bad = complete
	bad.NativeID = "unrelated-receipt"
	require.Equal(t, 409, f.request(reservation, f.staffJWT, bad).Code)
	f.resolve(t, reservation, complete, true, "completed")
	f.resolve(t, reservation, complete, false, "completed")
	bad = complete
	bad.Reference = "OPS-different-evidence"
	require.Equal(t, 409, f.request(reservation, f.staffJWT, bad).Code)
	assertWorkBuddyTestWallet(t, f.owner.ID, 4.4, 0)
	expired, err := f.gw.FindWorkBuddyVideoJob(ctx, key, accepted.TaskID)
	require.NoError(t, err)
	require.Nil(t, expired, "settlement cannot reopen delivery after 12 hours")
	var count int
	var amount float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(actual_cost),0) FROM usage_logs WHERE api_key_id=$1`, key.ID).Scan(&count, &amount))
	require.Equal(t, 1, count)
	require.InDelta(t, .60, amount, 1e-8)
	current, err := f.ops.GetAlertEventByID(ctx, event.ID)
	require.NoError(t, err)
	require.Equal(t, service.OpsAlertStatusResolved, current.Status)
	for _, evidence := range []service.WorkBuddyVideoReviewEvidence{accept, complete} {
		var recordedBy int64
		var reference string
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT admin_user_id,evidence_ref FROM workbuddy_video_review_actions
			WHERE job_id=$1 AND outcome=$2`, reservation, evidence.Outcome).Scan(&recordedBy, &reference))
		require.Equal(t, f.operator, recordedBy)
		require.Equal(t, evidence.Reference, reference)
	}
	require.Equal(t, 1, posts, "Ops only acts on evidence; it never replays or polls the expired receipt")
}

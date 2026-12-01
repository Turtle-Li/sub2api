//go:build integration

package repository

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestWorkBuddyVideoCompletionCanvasContinuationSourceRevocationAndExpiry(t *testing.T) {
	ctx := t.Context()
	db, client := integrationDB, testEntClient(t)
	user := mustCreateUser(t, client, &service.User{Balance: 5})
	group := mustCreateGroup(t, client, &service.Group{Name: "Canvas Kling source " + uuid.NewString(), Platform: service.PlatformOpenAI,
		RateMultiplier: 1, IsExclusive: true, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{service.KlingVideoModel}}})
	account := mustCreateAccount(t, client, &service.Account{Name: "Offline Kling canvas", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"base_url": testWorkBuddyRelayOrigin + "/v1", "api_key": "fixture-only", "model_mapping": map[string]any{service.KlingVideoModel: "cn:kling-video-v3"}}})
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	exec(`UPDATE groups SET allow_image_generation=true WHERE id=$1`, group.ID)
	grant := func() { exec(`INSERT INTO user_allowed_groups(user_id,group_id) VALUES($1,$2)`, user.ID, group.ID) }
	grant()
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Ops.Enabled = true
	cfg.Gateway.CreativeCanvasEnabled, cfg.Gateway.VideoStudioKlingGroupID = true, group.ID
	cfg.Gateway.WorkBuddyVideoBaseURL = testWorkBuddyRelayOrigin
	keys := service.NewAPIKeyService(NewAPIKeyRepository(client, db), NewUserRepository(client, db), NewGroupRepository(client, db), nil, nil, nil, cfg)
	studio := keys.VideoStudioStore()
	sourceID := uuid.NewString()
	claimed, err := studio.ClaimVideoStudioJob(ctx, service.VideoStudioJob{ID: sourceID, UserID: user.ID, GroupID: group.ID,
		KeyID: service.VideoStudioWalletSlot, Model: service.KlingVideoModel, Seconds: 5, Size: "1280x720", Fingerprint: "canvas-workbuddy-fixture"})
	require.NoError(t, err)
	require.True(t, claimed)
	billing := &usageBillingRepository{db: db}
	ledger := billing.WorkBuddyVideoJobs()
	job := service.DurableVideoJob{ID: uuid.NewString(), StudioRequestID: sourceID, UserID: user.ID, GroupID: group.ID, AccountID: account.ID,
		Model: service.KlingVideoModel, Seconds: 5, Resolution: "720p", HoldAmount: 1.6, ReferenceAmount: 1.6, Multiplier: 1,
		Currency: "USD", RelayOrigin: testWorkBuddyRelayOrigin}
	public := "vjob_" + strings.ReplaceAll(job.ID, "-", "")
	native := "fixture-WandVideo-canvas-" + job.ID
	require.NoError(t, ledger.ReserveVideoJob(ctx, job, false))
	exec(`UPDATE workbuddy_video_jobs SET next_poll_at=NOW()-INTERVAL '1 day' WHERE id=$1`, job.ID)
	review, err := ledger.ClaimVideoJob(ctx)
	require.NoError(t, err)
	require.NotNil(t, review)
	require.Equal(t, job.ID, review.ID)
	require.Equal(t, "review", review.State)
	assertWorkBuddyTestWallet(t, user.ID, 3.4, 1.6)

	var polls, unexpected atomic.Int32
	up := offlineVideoUpstream{do: func(req *http.Request, id int64) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.String() != testWorkBuddyRelayOrigin+"/v1/videos/"+native || id != account.ID {
			unexpected.Add(1)
			return nil, fmt.Errorf("unexpected WorkBuddy canvas fixture request")
		}
		polls.Add(1)
		return offlineVideoJSON(fmt.Sprintf(`{"id":%q,"model":"cn:kling-video-v3","status":"completed","usage":{"output_video_duration":6},"data":[{"url":"https://output.invalid/fixture.mp4"}]}`, native)), nil
	}}
	conc := service.NewConcurrencyService(NewConcurrencyCache(integrationRedis, 2, 15))
	gw := service.NewOpenAIGatewayService(NewAccountRepository(client, db, nil), nil, billing, nil, nil, nil, nil, cfg, nil, conc,
		nil, nil, nil, up, nil, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(gw.CloseOpenAIWSPool)
	operator := mustCreateUser(t, client, &service.User{Role: service.RoleAdmin})
	ops := service.NewOpsService(NewOpsRepository(db), nil, cfg, nil, nil, nil, nil, gw, nil, nil, nil)
	accepted, err := ops.ResolveWorkBuddyVideoReview(ctx, service.WorkBuddyVideoReviewCommand{JobID: job.ID, AdminID: operator.ID,
		WorkBuddyVideoReviewEvidence: service.WorkBuddyVideoReviewEvidence{Outcome: service.WorkBuddyVideoAccepted, Reference: "OPS-offline-relay-dispatch",
			NativeID: native, AccountID: account.ID, RelayOrigin: job.RelayOrigin}})
	require.NoError(t, err)
	require.True(t, accepted.Applied)
	require.Equal(t, public, accepted.TaskID)
	var completed service.VideoStudioJob
	require.Eventually(t, func() bool {
		var err error
		completed, err = studio.FindVideoStudioJob(ctx, user.ID, sourceID)
		return err == nil && completed.Status == "completed"
	}, 10*time.Second, 50*time.Millisecond)
	require.Equal(t, public, completed.Receipt)
	require.NotNil(t, completed.ChargedAmount)
	require.InDelta(t, 1.6, *completed.ChargedAmount, 1e-8)
	assertWorkBuddyTestWallet(t, user.ID, 3.4, 0)

	boards := NewCreativeCanvasRepository(db)
	board, err := boards.Create(ctx, user.ID, service.CanvasCreate{Title: "Offline WorkBuddy continuation"})
	require.NoError(t, err)
	h := handler.NewCreativeCanvasHandler(boards, keys, gw, nil, cfg)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID})
	})
	r.GET("/:id", h.Get)
	r.PUT("/:id", h.Put)
	r.POST("/:id/nodes/:node/attempts", h.Bind)
	request := func(method, suffix string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var data bytes.Buffer
		if payload != nil {
			require.NoError(t, json.NewEncoder(&data).Encode(payload))
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/"+board.ID+suffix, &data))
		return w
	}
	read := func() service.CreativeCanvas {
		t.Helper()
		w := request("GET", "", nil)
		require.Equal(t, 200, w.Code, w.Body.String())
		var res struct{ Data service.CreativeCanvas }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		return res.Data
	}
	clip, first, last := uuid.NewString(), uuid.NewString(), uuid.NewString()
	doc := board.Document
	doc.Nodes = []service.CanvasNode{{ID: last, Kind: "video-draft"}, {ID: clip, Kind: "video", VideoID: sourceID}, {ID: first, Kind: "video-draft"}}
	doc.Edges = []service.CanvasEdge{{Source: clip, Target: first}, {Source: first, Target: last}}
	w := request("PUT", "", service.CanvasUpdate{Revision: board.Revision, Title: board.Title, Document: doc, GraphVersion: service.CanvasContinuationVersion})
	require.Equal(t, 200, w.Code, w.Body.String())
	bind := func(id string) *httptest.ResponseRecorder {
		return request("POST", "/nodes/"+last+"/attempts", map[string]any{"revision": board.Revision + 1, "graph_version": 2, "request_id": id})
	}
	assertSource := func(available bool) {
		t.Helper()
		view := read()
		require.Equal(t, sourceID, view.Inputs[last].VideoID, "retain private source identity, never silently switch to text")
		require.Equal(t, available, view.Inputs[last].Available)
	}
	assertSource(true)
	attempt := uuid.NewString()
	w = bind(attempt)
	require.Equal(t, 200, w.Code, w.Body.String())

	exec(`DELETE FROM user_allowed_groups WHERE user_id=$1 AND group_id=$2`, user.ID, group.ID)
	assertSource(false)
	require.Equal(t, 422, bind(attempt).Code, "an already-bound attempt cannot bypass source revocation")
	grant()
	assertSource(true)
	exec(`UPDATE workbuddy_video_jobs SET created_at=NOW()-INTERVAL '12 hours 1 second' WHERE id=$1`, job.ID)
	exec(`UPDATE video_studio_jobs SET created_at=NOW()-INTERVAL '12 hours 1 second' WHERE user_id=$1 AND id=$2`, user.ID, sourceID)
	assertSource(false)
	require.Equal(t, 422, bind(uuid.NewString()).Code, "WorkBuddy expires at 12 hours, not GoodPut's 24")
	assertWorkBuddyTestWallet(t, user.ID, 3.4, 0)
	var jobs, attempts int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM workbuddy_video_jobs WHERE user_id=$1),
		(SELECT count(*) FROM creative_canvas_attempts WHERE user_id=$1)`, user.ID).Scan(&jobs, &attempts))
	require.Equal(t, 1, jobs)
	require.Equal(t, 1, attempts)
	require.EqualValues(t, 1, polls.Load(), "only the worker checks the bound receipt")
	require.Zero(t, unexpected.Load(), "canvas never reads media from the relay or starts a paid job")
}

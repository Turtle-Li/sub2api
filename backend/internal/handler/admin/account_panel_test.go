package admin

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type testPanelReader struct {
	*stubAdminService
	filters []service.AccountListFilter
}

func (s *testPanelReader) ListAccountsFilteredLite(_ context.Context, _, _ int, f service.AccountListFilter, _, _ string) ([]service.Account, int64, error) {
	s.filters = append(s.filters, f)
	return s.accounts, int64(len(s.accounts)), nil
}

type panelLoadCache struct{ service.ConcurrencyCache }

func (panelLoadCache) GetAccountsLoadBatch(context.Context, []service.AccountWithConcurrency) (map[int64]*service.AccountLoadInfo, error) {
	return map[int64]*service.AccountLoadInfo{7: {AccountID: 7}}, nil
}

func TestPanelMissingUsageResolversLeaveEligibleRowsUnknown(t *testing.T) {
	h := &AccountHandler{}
	accounts := []service.Account{
		{ID: 1, Platform: service.PlatformKimi, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://ollama.com/v1"}},
		{ID: 2, Platform: service.PlatformOpenCodeGo, Type: service.AccountTypeAPIKey},
	}
	live, err := h.readListLive(context.Background(), accounts, service.AccountListFilter{}, false, &panelRuntimeRequest{Usage: true})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"ollama_cloud_usage", "opencode_go_usage"}, live.unavailable)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	h.writePanelRuntime(c, accounts, live, true)
	require.JSONEq(t, `{"code":0,"message":"success","data":{"items":[{"id":1},{"id":2}],"unavailable":["ollama_cloud_usage","opencode_go_usage"]}}`, w.Body.String())
}

func TestAccountPanelReadContracts(t *testing.T) {
	reader := &testPanelReader{stubAdminService: newStubAdminService()}
	reader.accounts = []service.Account{{ID: 7, Name: "Panel", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true, Concurrency: 2}}
	h := &AccountHandler{adminService: reader}
	r := gin.New()
	r.GET("/accounts", h.List)
	r.POST("/accounts/list-runtime", h.ListRuntime)
	call := func(method, path, body, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	base := "/accounts?lite=1&view=rows&include_scheduler_score=1&platform=openai&pool=none"
	rows := call("GET", base, "", "")
	require.Equal(t, 200, rows.Code, rows.Body.String())
	require.NotNil(t, reader.filters[0].Panel)
	require.Contains(t, rows.Body.String(), `"runtime_deferred":true`)
	require.NotContains(t, rows.Body.String(), `"current_concurrency"`)
	require.Zero(t, reader.schedulerScoreFilterCalls)
	require.NotEmpty(t, rows.Header().Get("ETag"))
	require.Equal(t, 304, call("GET", base, "", rows.Header().Get("ETag")).Code)
	reader.accounts[0].Extra = map[string]any{"upstream_model_metadata": strings.Repeat("private-detail", 100000)}
	reader.accounts[0].Credentials = map[string]any{"api_key": "private-input"}
	optional := "/accounts/list-runtime?platform=openai&pool=none"
	request := func(body string) map[string]any {
		w := call("POST", optional, body, "")
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Less(t, w.Body.Len(), 2048)
		require.NotContains(t, w.Body.String(), "private")
		require.NotContains(t, w.Body.String(), "credentials")
		var res struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		return res.Data
	}
	onlyItem := func(data map[string]any) any {
		t.Helper()
		rows, ok := data["items"].([]any)
		require.True(t, ok, "items must be a JSON array")
		require.Len(t, rows, 1)
		return rows[0]
	}
	missing := request(`{"ids":[7],"capacity":true}`)
	require.Contains(t, missing["unavailable"], "current_concurrency")
	require.NotContains(t, onlyItem(missing), "current_concurrency")
	f := reader.filters[len(reader.filters)-1]
	require.Equal(t, "openai", f.Platform)
	require.EqualValues(t, service.AccountListPoolNone, f.PoolID)
	require.Equal(t, []int64{7}, f.Panel.IDs)
	require.False(t, f.Panel.Scores)
	require.Zero(t, reader.schedulerScoreFilterCalls)
	unscored := request(`{"ids":[7],"scores":true}`)
	require.Contains(t, unscored["unavailable"], "scheduler_score")
	require.NotContains(t, onlyItem(unscored), "scheduler_score")
	h.concurrencyService = service.NewConcurrencyService(panelLoadCache{})
	scored := request(`{"ids":[7],"scores":true}`)
	require.Empty(t, scored["unavailable"])
	require.Contains(t, onlyItem(scored), "scheduler_score")
	for _, body := range []string{`{}`, `{"ids":[],"scores":true}`, `{"ids":[0],"capacity":true}`, `{"ids":[7]}`, `{"ids":[` + strings.Repeat("7,", 1000) + `7],"scores":true}`} {
		require.Equal(t, 400, call("POST", optional, body, "").Code)
	}
	h.concurrencyService = nil
	h.cfg = &config.Config{RunMode: config.RunModeSimple}
	before := len(reader.filters)
	simple := call("GET", base, "", "")
	require.Equal(t, 200, simple.Code)
	require.NotContains(t, simple.Body.String(), "runtime_deferred")
	require.Len(t, reader.filters, before)
	require.Equal(t, 400, call("POST", optional, `{"ids":[7],"capacity":true}`, "").Code)
}

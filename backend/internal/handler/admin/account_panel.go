package admin

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/servertiming"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type accountPanelReader interface {
	ListAccountsFilteredLite(context.Context, int, int, service.AccountListFilter, string, string) ([]service.Account, int64, error)
}

type panelRuntimeRequest struct {
	IDs             []int64 `json:"ids" binding:"required,min=1,max=1000,dive,gt=0"`
	Capacity        bool    `json:"capacity"`
	CapacityDetails bool    `json:"capacity_details"`
	Usage           bool    `json:"usage"`
	Scores          bool    `json:"scores"`
}

// The optional response is deliberately not an Account: it cannot carry raw credentials or extra.
type panelRuntimeRow struct {
	ID                 int64                          `json:"id"`
	CurrentConcurrency *int                           `json:"current_concurrency,omitempty"`
	CurrentWindowCost  *float64                       `json:"current_window_cost,omitempty"`
	ActiveSessions     *int                           `json:"active_sessions,omitempty"`
	CurrentRPM         *int                           `json:"current_rpm,omitempty"`
	SchedulerScore     *AccountSchedulerScore         `json:"scheduler_score,omitempty"`
	SchedulerScores    []AccountSchedulerGroupScore   `json:"scheduler_scores,omitempty"`
	Ollama             *service.OllamaCloudUsageState `json:"ollama_cloud_usage,omitempty"`
	OpenCode           *service.OpenCodeGoUsageState  `json:"opencode_go_usage,omitempty"`
}

func (h *AccountHandler) ListRuntime(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	var req panelRuntimeRequest
	if err := c.ShouldBindJSON(&req); err != nil || !(req.Capacity || req.Usage || req.Scores) || h.isSimpleMode() {
		response.BadRequest(c, "Invalid panel runtime request")
		return
	}
	h.listAccounts(c, &req)
}

type panelAccountRow struct {
	*dto.AccountListItem
	RuntimeDeferred bool `json:"runtime_deferred"`
	UsageDeferred   bool `json:"usage_deferred,omitempty"`
}

func (h *AccountHandler) writePanelRows(c *gin.Context, accounts []service.Account, total int64, page, size int, filter service.AccountListFilter) {
	ctx := c.Request.Context()
	end := servertiming.Observe(ctx, "stage_dto")
	items := make([]AccountWithConcurrency, len(accounts))
	for i := range accounts {
		items[i].Account = dto.AccountFromServiceShallow(&accounts[i])
		items[i].Account.Proxy = dto.ProxyFromService(accounts[i].Proxy)
	}
	h.enrichPanelParents(ctx, items)
	rows := make([]panelAccountRow, len(items))
	for i, item := range items {
		a := item.Account
		usage := a.OllamaCloudUsage != nil || a.OpenCodeGoUsage != nil
		a.OllamaCloudUsage = nil
		a.OpenCodeGoUsage = nil // not resolved yet, not "unconfigured"
		rows[i] = panelAccountRow{dto.AccountListItemFromAccount(a), true, usage}
	}
	end()
	writeAccountPage(c, rows, total, page, size, filter, true)
}

func writeAccountPage[T any](c *gin.Context, rows []T, total int64, page, size int, filter service.AccountListFilter, lite bool) {
	end := servertiming.Observe(c.Request.Context(), "stage_etag")
	etag := buildAccountsListETag(rows, total, page, size, filter.Platform, filter.Type, filter.Status, filter.Search, lite)
	end()
	if etag != "" {
		c.Header("ETag", etag)
		c.Header("Vary", "If-None-Match")
		if ifNoneMatchMatched(c.GetHeader("If-None-Match"), etag) {
			c.Status(http.StatusNotModified)
			return
		}
	}
	defer servertiming.Observe(c.Request.Context(), "stage_encode_write")()
	response.Paginated(c, rows, total, page, size)
}

func (h *AccountHandler) enrichPanelParents(ctx context.Context, items []AccountWithConcurrency) {
	ids := make([]int64, 0)
	seen := map[int64]bool{}
	for _, item := range items {
		if id := item.ParentAccountID; id != nil && !seen[*id] {
			ids = append(ids, *id)
			seen[*id] = true
		}
	}
	if len(ids) == 0 {
		return
	}
	r, ok := h.adminService.(accountPanelReader)
	if !ok {
		return
	}
	parents, _, err := r.ListAccountsFilteredLite(ctx, 1, len(ids), service.AccountListFilter{Panel: &service.AccountPanelRead{IDs: ids, ParentDisplay: true}}, "", "")
	if err != nil {
		return
	}
	pmap := make(map[int64]*service.Account, len(parents))
	for i := range parents {
		pmap[parents[i].ID] = &parents[i]
	}
	enrichShadowParentInfo(items, pmap)
}

type accountListLive struct {
	concurrency, sessions, rpm map[int64]int
	windowCosts                map[int64]float64
	scores                     map[int64]*AccountSchedulerScore
	groupScores                map[int64][]AccountSchedulerGroupScore
	unavailable                []string
}

func (h *AccountHandler) readListLive(ctx context.Context, accounts []service.Account, filter service.AccountListFilter, includeSchedulerScore bool, runtime *panelRuntimeRequest) (*accountListLive, error) {
	live := &accountListLive{unavailable: []string{}}
	if len(accounts) == 0 {
		return live, nil
	}
	usageEnd := servertiming.Observe(ctx, "stage_platform")
	if runtime == nil || runtime.Usage {
		accountPointers := make([]*service.Account, len(accounts))
		for index := range accounts {
			accountPointers[index] = &accounts[index]
		}
		if h.ollamaCloudUsage != nil {
			if err := h.ollamaCloudUsage.ResolveAccounts(ctx, accountPointers); err != nil {
				if runtime == nil {
					usageEnd()
					return nil, err
				}
				live.unavailable = append(live.unavailable, "ollama_cloud_usage")
			}
		} else if runtime != nil && slices.ContainsFunc(accountPointers, service.IsOllamaCloudUsageAccount) {
			live.unavailable = append(live.unavailable, "ollama_cloud_usage")
		}
		if h.opencodeGoUsage != nil {
			if err := h.opencodeGoUsage.ResolveOpenCodeGoUsageAccounts(ctx, accountPointers); err != nil {
				if runtime == nil {
					usageEnd()
					return nil, err
				}
				live.unavailable = append(live.unavailable, "opencode_go_usage")
			}
		} else if runtime != nil && slices.ContainsFunc(accountPointers, service.IsOpenCodeGoUsageAccount) {
			live.unavailable = append(live.unavailable, "opencode_go_usage")
		}
	}

	// Get current concurrency counts for all accounts
	usageEnd()
	accountIDs := make([]int64, len(accounts))
	for i, acc := range accounts {
		accountIDs[i] = acc.ID
	}

	pageHasOpenAIAccounts := false
	for i := range accounts {
		if accounts[i].Platform == service.PlatformOpenAI {
			pageHasOpenAIAccounts = true
			break
		}
	}
	if includeSchedulerScore && pageHasOpenAIAccounts {
		end := servertiming.Observe(ctx, "stage_score")
		filterPool, filterOK := h.listAccountSchedulerScoreFilterPool(ctx, filter.Platform, filter.Type, filter.Status, filter.Search, filter.GroupID, filter.PrivacyMode)
		var scoresOK bool
		live.scores, live.groupScores, scoresOK = h.buildOpenAIAccountSchedulerScores(ctx, accounts, filterPool)
		if runtime != nil && (!filterOK || !scoresOK) {
			live.scores, live.groupScores = nil, nil
			live.unavailable = append(live.unavailable, "scheduler_score")
		}
		end()
	}

	// The legacy list includes capacity. The panel requests only visible columns.
	capacity := runtime == nil || runtime.Capacity
	capacityEnd := servertiming.Observe(ctx, "stage_capacity")
	if capacity && h.concurrencyService != nil {
		if cc, ccErr := h.concurrencyService.GetAccountConcurrencyBatch(ctx, accountIDs); ccErr == nil && cc != nil {
			live.concurrency = cc
			if runtime != nil && len(cc) < len(accountIDs) {
				live.unavailable = append(live.unavailable, "current_concurrency")
			}
		} else {
			live.unavailable = append(live.unavailable, "current_concurrency")
		}
	} else if capacity {
		live.unavailable = append(live.unavailable, "current_concurrency")
	}

	// 识别需要查询窗口费用、会话数和 RPM 的账号（Anthropic OAuth/SetupToken 且启用了相应功能）
	windowCostAccountIDs := make([]int64, 0)
	sessionLimitAccountIDs := make([]int64, 0)
	rpmAccountIDs := make([]int64, 0)
	sessionIdleTimeouts := make(map[int64]time.Duration) // 各账号的会话空闲超时配置
	for i := range accounts {
		acc := &accounts[i]
		if (runtime == nil || runtime.Capacity && runtime.CapacityDetails) && acc.IsAnthropicOAuthOrSetupToken() {
			if acc.GetWindowCostLimit() > 0 {
				windowCostAccountIDs = append(windowCostAccountIDs, acc.ID)
			}
			if acc.GetMaxSessions() > 0 {
				sessionLimitAccountIDs = append(sessionLimitAccountIDs, acc.ID)
				sessionIdleTimeouts[acc.ID] = time.Duration(acc.GetSessionIdleTimeoutMinutes()) * time.Minute
			}
			if acc.GetBaseRPM() > 0 {
				rpmAccountIDs = append(rpmAccountIDs, acc.ID)
			}
		}
	}

	// 始终获取 RPM 计数（Redis GET，极低开销）
	if len(rpmAccountIDs) > 0 && h.rpmCache != nil {
		var err error
		live.rpm, err = h.rpmCache.GetRPMBatch(ctx, rpmAccountIDs)
		if err != nil {
			live.rpm = nil
		}
	}

	// 始终获取活跃会话数（Redis ZCARD，低开销）
	if len(sessionLimitAccountIDs) > 0 && h.sessionLimitCache != nil {
		var err error
		live.sessions, err = h.sessionLimitCache.GetActiveSessionCountBatch(ctx, sessionLimitAccountIDs, sessionIdleTimeouts)
		if err != nil {
			live.sessions = nil
		}
	}

	// 批量获取窗口费用（优先命中 60s 短缓存，未命中时单条多起点 SQL 聚合，避免 N+1 查 usage_logs）
	if len(windowCostAccountIDs) > 0 && h.accountUsageService != nil {
		startByAccount := make(map[int64]time.Time, len(windowCostAccountIDs))
		for i := range accounts {
			acc := &accounts[i]
			if !acc.IsAnthropicOAuthOrSetupToken() || acc.GetWindowCostLimit() <= 0 {
				continue
			}
			startByAccount[acc.ID] = acc.GetCurrentWindowStartTime()
		}
		if statsByAccount, statsErr := h.accountUsageService.GetAccountWindowStatsBatchByStarts(ctx, startByAccount); statsErr == nil && len(statsByAccount) > 0 {
			live.windowCosts = make(map[int64]float64, len(statsByAccount))
			for accountID, stats := range statsByAccount {
				if stats != nil {
					live.windowCosts[accountID] = stats.StandardCost // 使用标准费用
				}
			}
		}
	}

	if len(rpmAccountIDs) > len(live.rpm) {
		live.unavailable = append(live.unavailable, "current_rpm")
	}
	if len(sessionLimitAccountIDs) > len(live.sessions) {
		live.unavailable = append(live.unavailable, "active_sessions")
	}
	if len(windowCostAccountIDs) > len(live.windowCosts) {
		live.unavailable = append(live.unavailable, "current_window_cost")
	}
	capacityEnd()
	return live, nil
}

func (h *AccountHandler) writePanelRuntime(c *gin.Context, accounts []service.Account, live *accountListLive, includeUsage bool) {
	rows := make([]panelRuntimeRow, len(accounts))
	for i := range accounts {
		a := &accounts[i]
		id := a.ID
		row := panelRuntimeRow{ID: id, SchedulerScore: live.scores[id], SchedulerScores: live.groupScores[id]}
		if v, ok := live.concurrency[id]; ok {
			row.CurrentConcurrency = &v
		}
		if v, ok := live.windowCosts[id]; ok {
			row.CurrentWindowCost = &v
		}
		if v, ok := live.sessions[id]; ok {
			row.ActiveSessions = &v
		}
		if v, ok := live.rpm[id]; ok {
			row.CurrentRPM = &v
		}
		if includeUsage {
			if service.IsOllamaCloudUsageAccount(a) && !slices.Contains(live.unavailable, "ollama_cloud_usage") {
				row.Ollama = service.OllamaCloudUsageStateFromAccount(a)
				if h.ollamaCloudUsage != nil {
					h.ollamaCloudUsage.EnrichState(row.Ollama)
				}
			}
			if service.IsOpenCodeGoUsageAccount(a) && !slices.Contains(live.unavailable, "opencode_go_usage") {
				row.OpenCode = service.OpenCodeGoUsageStateFromAccount(a)
			}
		}
		rows[i] = row
	}
	response.Success(c, gin.H{"items": rows, "unavailable": live.unavailable})
}

package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/proxy"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"

	entsql "entgo.io/ent/dialect/sql"
)

// sqlQuerier 已替换为 sqlExecutor（定义在 group_repo.go），
// proxyRepository 使用同一接口以支持 ExecContext。
type proxyRepository struct {
	client         *dbent.Client
	sql            sqlExecutor
	schedulerCache service.SchedulerCache
}

const proxyProbeOutboxAccountChunkSize = 500

func NewProxyRepository(client *dbent.Client, sqlDB *sql.DB, schedulerCache service.SchedulerCache) service.ProxyRepository {
	return newProxyRepositoryWithSQL(client, sqlDB, schedulerCache)
}

func newProxyRepositoryWithSQL(client *dbent.Client, sqlq sqlExecutor, schedulerCaches ...service.SchedulerCache) *proxyRepository {
	var schedulerCache service.SchedulerCache
	if len(schedulerCaches) > 0 {
		schedulerCache = schedulerCaches[0]
	}
	return &proxyRepository{client: client, sql: sqlq, schedulerCache: schedulerCache}
}

func (r *proxyRepository) Create(ctx context.Context, proxyIn *service.Proxy) error {
	builder := r.client.Proxy.Create().
		SetName(proxyIn.Name).
		SetProtocol(proxyIn.Protocol).
		SetHost(proxyIn.Host).
		SetPort(proxyIn.Port).
		SetStatus(proxyIn.Status).
		SetFallbackMode(proxyIn.FallbackMode).
		SetExpiryWarnDays(proxyIn.ExpiryWarnDays)
	if proxyIn.Username != "" {
		builder.SetUsername(proxyIn.Username)
	}
	if proxyIn.Password != "" {
		builder.SetPassword(proxyIn.Password)
	}
	if proxyIn.ExpiresAt != nil {
		builder.SetExpiresAt(*proxyIn.ExpiresAt)
	}
	if proxyIn.BackupProxyID != nil {
		builder.SetBackupProxyID(*proxyIn.BackupProxyID)
	}
	if proxyIn.PoolID != nil {
		builder.SetPoolID(*proxyIn.PoolID)
	}

	created, err := builder.Save(ctx)
	if err == nil {
		applyProxyEntityToService(proxyIn, created)
	}
	return err
}

func (r *proxyRepository) GetByID(ctx context.Context, id int64) (*service.Proxy, error) {
	m, err := r.client.Proxy.Get(ctx, id)
	if err != nil {
		if dbent.IsNotFound(err) {
			return nil, service.ErrProxyNotFound
		}
		return nil, err
	}
	return proxyEntityToService(m), nil
}

func (r *proxyRepository) ListByIDs(ctx context.Context, ids []int64) ([]service.Proxy, error) {
	if len(ids) == 0 {
		return []service.Proxy{}, nil
	}

	proxies, err := r.client.Proxy.Query().
		Where(proxy.IDIn(ids...)).
		All(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]service.Proxy, 0, len(proxies))
	for i := range proxies {
		out = append(out, *proxyEntityToService(proxies[i]))
	}
	return out, nil
}

func (r *proxyRepository) Update(ctx context.Context, proxyIn *service.Proxy) error {
	client := r.client
	var tx *dbent.Tx
	if contextTx := dbent.TxFromContext(ctx); contextTx != nil {
		client = contextTx.Client()
	} else {
		var err error
		tx, err = r.client.Tx(ctx)
		if err != nil && err != dbent.ErrTxStarted {
			return err
		}
		if tx != nil {
			defer func() { _ = tx.Rollback() }()
			ctx = dbent.NewTxContext(ctx, tx)
			client = tx.Client()
		}
	}

	updated, affectedAccountIDs, fixedEgressAccounts, err := updateProxyAndInvalidateProbeSnapshots(ctx, client, proxyIn)
	if err != nil {
		return err
	}
	if tx != nil {
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	applyProxyEntityToService(proxyIn, updated)
	// A cached account embeds the proxy row. Evict immediately after our own
	// transaction commits so the next sticky-account lookup falls back to the
	// committed database state instead of retaining a disabled proxy forever.
	// The durable outbox remains the retry path if Redis is unavailable.
	if tx != nil {
		r.deleteSchedulerAccountSnapshots(baseContextWithoutCancel(ctx), affectedAccountIDs, fixedEgressAccounts)
	}
	return nil
}

// UpdateDetectedTimezone persists probe-derived exit metadata only when the
// proxy transport identity still matches the endpoint that was probed. This
// prevents a slow probe for an old host from overwriting a newly edited proxy.
func (r *proxyRepository) UpdateDetectedTimezone(ctx context.Context, probedProxy *service.Proxy, timezone string, detectedAt time.Time) (bool, error) {
	if probedProxy == nil {
		return false, errors.New("probed proxy is nil")
	}
	timezone = strings.TrimSpace(timezone)
	if timezone == "" {
		return false, errors.New("detected timezone is empty")
	}

	client := r.client
	var tx *dbent.Tx
	if contextTx := dbent.TxFromContext(ctx); contextTx != nil {
		client = contextTx.Client()
	} else {
		var err error
		tx, err = r.client.Tx(ctx)
		if err != nil && err != dbent.ErrTxStarted {
			return false, err
		}
		if tx != nil {
			defer func() { _ = tx.Rollback() }()
			ctx = dbent.NewTxContext(ctx, tx)
			client = tx.Client()
		}
	}

	current, err := lockProxyForUpdate(ctx, client, probedProxy.ID)
	if err != nil {
		return false, err
	}
	if !sameProxyProbeTransportIdentity(current, probedProxy) {
		// The result belongs to a previous endpoint configuration. Discard it
		// without surfacing an operational error to the successful probe call.
		return false, nil
	}
	currentEntity, err := client.Proxy.Get(ctx, probedProxy.ID)
	if dbent.IsNotFound(err) {
		return false, service.ErrProxyNotFound
	}
	if err != nil {
		return false, err
	}
	currentTimezone := ""
	if currentEntity.DetectedTimezone != nil {
		currentTimezone = *currentEntity.DetectedTimezone
	}

	timezoneChanged := currentTimezone != timezone
	_, err = client.Proxy.UpdateOneID(probedProxy.ID).
		SetDetectedTimezone(timezone).
		SetTimezoneDetectedAt(detectedAt.UTC()).
		Save(ctx)
	if dbent.IsNotFound(err) {
		return false, service.ErrProxyNotFound
	}
	if err != nil {
		return false, err
	}

	var accountIDs []int64
	var fixedEgressAccounts map[int64]*service.Account
	if timezoneChanged {
		accountIDs, err = listLiveAccountIDsByProxyID(ctx, client, probedProxy.ID)
		if err != nil {
			return false, err
		}
		if err := enqueueProxyProbeAccountChanges(ctx, client, accountIDs); err != nil {
			return false, err
		}
		fixedEgressAccounts, err = classifyFixedEgressSchedulerAccounts(ctx, client, accountIDs)
		if err != nil {
			return false, err
		}
	}

	if tx != nil {
		if err := tx.Commit(); err != nil {
			return false, err
		}
	}
	if tx != nil && timezoneChanged {
		r.deleteSchedulerAccountSnapshots(baseContextWithoutCancel(ctx), accountIDs, fixedEgressAccounts)
	}
	return true, nil
}

func baseContextWithoutCancel(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return context.WithoutCancel(ctx)
}

type proxyProbeIdentity struct {
	protocol string
	host     string
	port     int
	username string
	password string
	status   string
}

func proxyProbeIdentityFromService(proxyIn *service.Proxy) proxyProbeIdentity {
	return proxyProbeIdentity{
		protocol: proxyIn.Protocol,
		host:     proxyIn.Host,
		port:     proxyIn.Port,
		username: proxyIn.Username,
		password: proxyIn.Password,
		status:   proxyIn.Status,
	}
}

func sameProxyProbeTransportIdentity(left, right *service.Proxy) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.Protocol == right.Protocol &&
		left.Host == right.Host &&
		left.Port == right.Port &&
		left.Username == right.Username &&
		left.Password == right.Password
}

func updateProxyAndInvalidateProbeSnapshots(ctx context.Context, client *dbent.Client, proxyIn *service.Proxy) (*dbent.Proxy, []int64, map[int64]*service.Account, error) {
	currentProxy, err := lockProxyForUpdate(ctx, client, proxyIn.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	if service.FixedEgressProxyIdentityChanged(currentProxy, proxyIn) {
		bound, err := hasOpenAIOAuthParentProxyBinding(ctx, client, proxyIn.ID)
		if err != nil {
			return nil, nil, nil, err
		}
		if bound && !service.FixedEgressCredentialClearNormalization(currentProxy, proxyIn) {
			return nil, nil, nil, service.ErrFixedEgressProxyIdentityImmutable
		}
	}
	currentIdentity := proxyProbeIdentityFromService(currentProxy)
	transportIdentityChanged := !sameProxyProbeTransportIdentity(currentProxy, proxyIn)
	statusChanged := currentProxy.Status != proxyIn.Status
	builder := client.Proxy.UpdateOneID(proxyIn.ID).
		SetName(proxyIn.Name).
		SetProtocol(proxyIn.Protocol).
		SetHost(proxyIn.Host).
		SetPort(proxyIn.Port).
		SetStatus(proxyIn.Status).
		SetFallbackMode(proxyIn.FallbackMode).
		SetExpiryWarnDays(proxyIn.ExpiryWarnDays)
	if proxyIn.Username != "" {
		builder.SetUsername(proxyIn.Username)
	} else {
		builder.ClearUsername()
	}
	if proxyIn.Password != "" {
		builder.SetPassword(proxyIn.Password)
	} else {
		builder.ClearPassword()
	}
	if proxyIn.ExpiresAt != nil {
		builder.SetExpiresAt(*proxyIn.ExpiresAt)
	} else {
		builder.ClearExpiresAt()
	}
	if proxyIn.BackupProxyID != nil {
		builder.SetBackupProxyID(*proxyIn.BackupProxyID)
	} else {
		builder.ClearBackupProxyID()
	}
	if proxyIn.PoolID != nil {
		builder.SetPoolID(*proxyIn.PoolID)
	} else {
		builder.ClearPoolID()
	}
	if transportIdentityChanged {
		builder.ClearDetectedTimezone().ClearTimezoneDetectedAt()
	}

	updated, err := builder.Save(ctx)
	if dbent.IsNotFound(err) {
		return nil, nil, nil, service.ErrProxyNotFound
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if currentIdentity == proxyProbeIdentityFromService(proxyIn) {
		return updated, nil, nil, nil
	}
	accountIDs, err := invalidateProxyProbeSnapshots(ctx, client, proxyIn.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	// Every cached account embeds the proxy row, including probe-derived
	// timezone metadata. A transport edit clears that metadata above, so evict
	// every live binding even when the account had no billing probe snapshot.
	// Otherwise the scheduler can keep routing with the previous exit timezone
	// until a later account event happens to refresh its full snapshot.
	if transportIdentityChanged || statusChanged {
		boundAccountIDs, err := listLiveAccountIDsByProxyID(ctx, client, proxyIn.ID)
		if err != nil {
			return nil, nil, nil, err
		}
		accountIDs = append(accountIDs, boundAccountIDs...)
	}
	accountIDs = sortedUniqueAccountIDs(accountIDs)
	if err := enqueueProxyProbeAccountChanges(ctx, client, accountIDs); err != nil {
		return nil, nil, nil, err
	}
	fixedEgressAccounts, err := classifyFixedEgressSchedulerAccounts(ctx, client, accountIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	return updated, accountIDs, fixedEgressAccounts, nil
}

func listLiveAccountIDsByProxyID(ctx context.Context, exec sqlExecutor, proxyID int64) ([]int64, error) {
	rows, err := exec.QueryContext(ctx, `
		SELECT id
		FROM accounts
		WHERE proxy_id = $1 AND deleted_at IS NULL
		ORDER BY id
	`, proxyID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	accountIDs := make([]int64, 0)
	for rows.Next() {
		var accountID int64
		if err := rows.Scan(&accountID); err != nil {
			return nil, err
		}
		accountIDs = append(accountIDs, accountID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return accountIDs, nil
}

func (r *proxyRepository) deleteSchedulerAccountSnapshots(
	ctx context.Context,
	accountIDs []int64,
	fixedEgressAccounts map[int64]*service.Account,
) {
	if r == nil || r.schedulerCache == nil {
		return
	}
	accountIDs = sortedUniqueAccountIDs(accountIDs)
	if len(accountIDs) == 0 {
		return
	}
	propagationCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// Classification is performed under the committed proxy mutation lock and
	// therefore remains the authority for which IDs must stay fenced.  It only
	// carries the minimum identifying fields, though; never use those partial
	// rows as a scheduler payload when the post-commit enrichment read fails.
	enrichedFixedEgressAccounts := make(map[int64]*service.Account, len(fixedEgressAccounts))
	if len(fixedEgressAccounts) > 0 {
		protectedIDs := make([]int64, 0, len(fixedEgressAccounts))
		for accountID := range fixedEgressAccounts {
			protectedIDs = append(protectedIDs, accountID)
		}
		accounts, err := newAccountRepositoryWithSQL(r.client, r.sql, nil).GetByIDs(propagationCtx, protectedIDs)
		if err != nil {
			// A failed enrichment read may reduce temporary scheduler metadata, but
			// must never turn that safe failure into an unfenced full-account
			// payload. The ID-only retirement path preserves any existing safe
			// sched:meta projection while removing the full routing payload.
			logger.LegacyPrintf("repository.proxy", "[Scheduler] fixed-egress metadata enrichment failed; retiring with ID-only fence: err=%v", err)
		} else {
			for _, account := range accounts {
				if account != nil && account.IsOpenAIOAuthLike() {
					if _, protected := fixedEgressAccounts[account.ID]; protected {
						enrichedFixedEgressAccounts[account.ID] = account
					}
				}
			}
		}
	}
	for _, accountID := range accountIDs {
		var err error
		if _, protected := fixedEgressAccounts[accountID]; protected {
			if enriched, ok := enrichedFixedEgressAccounts[accountID]; ok {
				err = service.PublishSchedulerAccountSnapshot(propagationCtx, r.schedulerCache, enriched)
			} else {
				// The classification row is intentionally not a publishable
				// Account. Retire by ID so a failed/partial enrichment can never
				// overwrite sched:meta with zero-valued fields.
				err = service.RetireSchedulerAccountSnapshot(propagationCtx, r.schedulerCache, accountID)
			}
		} else {
			err = r.schedulerCache.DeleteAccount(propagationCtx, accountID)
		}
		if err != nil {
			logger.LegacyPrintf("repository.proxy", "[Scheduler] retire account snapshot after proxy change failed: account=%d err=%v", accountID, err)
		}
	}
}

func classifyFixedEgressSchedulerAccounts(ctx context.Context, exec sqlExecutor, accountIDs []int64) (map[int64]*service.Account, error) {
	protected := make(map[int64]*service.Account)
	if exec == nil || len(accountIDs) == 0 || service.FixedEgressCompatibilityModeEnabled() {
		return protected, nil
	}
	rows, err := exec.QueryContext(ctx, `
		SELECT id, platform, type
		FROM accounts
		WHERE id = ANY($1)
		  AND deleted_at IS NULL
		  AND platform = $2
		  AND type IN ($3, $4)
		ORDER BY id
		FOR UPDATE
	`, pq.Array(accountIDs), service.PlatformOpenAI, service.AccountTypeOAuth, service.AccountTypeSetupToken)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		account := &service.Account{}
		if err := rows.Scan(&account.ID, &account.Platform, &account.Type); err != nil {
			return nil, err
		}
		protected[account.ID] = account
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return protected, nil
}

// lockProxyForUpdate obtains the relation lock shared with OAuth proxy binding.
// The caller must decide fixed-egress immutability only after this lock has
// been acquired; a prior unprotected binding lookup is only an early UX check.
func lockProxyForUpdate(ctx context.Context, client *dbent.Client, proxyID int64) (*service.Proxy, error) {
	rows, err := client.QueryContext(ctx, `
		SELECT id, protocol, host, port, COALESCE(username, ''), COALESCE(password, ''), status,
			expires_at, COALESCE(fallback_mode, ''), backup_proxy_id
		FROM proxies
		WHERE id = $1 AND deleted_at IS NULL
		FOR NO KEY UPDATE
	`, proxyID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrProxyNotFound
	}
	var (
		proxy     service.Proxy
		expiresAt sql.NullTime
		backupID  sql.NullInt64
	)
	if err := rows.Scan(
		&proxy.ID,
		&proxy.Protocol,
		&proxy.Host,
		&proxy.Port,
		&proxy.Username,
		&proxy.Password,
		&proxy.Status,
		&expiresAt,
		&proxy.FallbackMode,
		&backupID,
	); err != nil {
		return nil, err
	}
	if expiresAt.Valid {
		value := expiresAt.Time
		proxy.ExpiresAt = &value
	}
	if backupID.Valid {
		value := backupID.Int64
		proxy.BackupProxyID = &value
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &proxy, nil
}

func invalidateProxyProbeSnapshots(ctx context.Context, exec sqlExecutor, proxyID int64) ([]int64, error) {
	rows, err := exec.QueryContext(ctx, `
		UPDATE accounts
		SET extra = COALESCE(extra, '{}'::jsonb)
				- 'upstream_billing_probe'
				- 'ollama_cloud_usage_snapshot'
				- 'opencode_go_usage_snapshot',
			updated_at = NOW()
		WHERE proxy_id = $1
			AND type = 'apikey'
			AND (
				(extra ? 'upstream_billing_probe'
					AND extra -> 'upstream_billing_probe' <> 'null'::jsonb)
				OR (platform IN (`+ollamaCloudUsagePlatformsSQL+`)
					AND extra ? 'ollama_cloud_usage_snapshot'
					AND extra -> 'ollama_cloud_usage_snapshot' <> 'null'::jsonb)
				-- OpenCode 快照可能挂在 opencode_go 平台账号或挂载白名单平台账号上。
				OR ((platform = 'opencode_go' OR platform IN (`+opencodeGoUsageMountPlatformsSQL+`))
					AND extra ? 'opencode_go_usage_snapshot'
					AND extra -> 'opencode_go_usage_snapshot' <> 'null'::jsonb)
			)
			AND deleted_at IS NULL
		RETURNING id
	`, proxyID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	accountIDs := make([]int64, 0)
	for rows.Next() {
		var accountID int64
		if err := rows.Scan(&accountID); err != nil {
			return nil, err
		}
		accountIDs = append(accountIDs, accountID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return accountIDs, nil
}

func enqueueProxyProbeAccountChanges(ctx context.Context, exec sqlExecutor, accountIDs []int64) error {
	accountIDs = sortedUniqueAccountIDs(accountIDs)
	for start := 0; start < len(accountIDs); start += proxyProbeOutboxAccountChunkSize {
		end := start + proxyProbeOutboxAccountChunkSize
		if end > len(accountIDs) {
			end = len(accountIDs)
		}
		payload := map[string]any{"account_ids": accountIDs[start:end]}
		if err := enqueueSchedulerOutbox(ctx, exec, service.SchedulerOutboxEventAccountBulkChanged, nil, nil, payload); err != nil {
			return err
		}
	}
	return nil
}

func (r *proxyRepository) Delete(ctx context.Context, id int64) error {
	if r == nil || r.client == nil {
		return service.ErrProxyNotFound
	}

	client := r.client
	var tx *dbent.Tx
	if contextTx := dbent.TxFromContext(ctx); contextTx != nil {
		client = contextTx.Client()
	} else {
		var err error
		tx, err = r.client.Tx(ctx)
		if err != nil && !errors.Is(err, dbent.ErrTxStarted) {
			return err
		}
		if tx != nil {
			defer func() { _ = tx.Rollback() }()
			ctx = dbent.NewTxContext(ctx, tx)
			client = tx.Client()
		}
	}

	// Lock the proxy before inspecting account bindings. This is the same first
	// lock taken by OAuth CAS/create and proxy identity updates, so a delete
	// cannot slip between a stale CountAccountsByProxyID precheck and binding.
	if _, err := lockProxyForUpdate(ctx, client, id); err != nil {
		if errors.Is(err, service.ErrProxyNotFound) {
			// Preserve the old idempotent soft-delete behavior.
			return nil
		}
		return err
	}
	rows, err := client.QueryContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM accounts
			WHERE (proxy_id = $1 OR proxy_fallback_origin_id = $1)
			  AND deleted_at IS NULL
		)
	`, id)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return service.ErrProxyInUse
	}
	var inUse bool
	if err := rows.Scan(&inUse); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if inUse {
		return service.ErrProxyInUse
	}

	if _, err := client.Proxy.Delete().Where(proxy.IDEQ(id)).Exec(ctx); err != nil {
		return err
	}
	if tx != nil {
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (r *proxyRepository) List(ctx context.Context, params pagination.PaginationParams) ([]service.Proxy, *pagination.PaginationResult, error) {
	return r.ListWithFilters(ctx, params, "", "", "")
}

// ListWithFilters lists proxies with optional filtering by protocol, status, and search query
func (r *proxyRepository) ListWithFilters(ctx context.Context, params pagination.PaginationParams, protocol, status, search string) ([]service.Proxy, *pagination.PaginationResult, error) {
	q := r.filteredProxyQuery(protocol, status, search)

	total, err := q.Count(ctx)
	if err != nil {
		return nil, nil, err
	}

	proxiesQuery := q.
		Offset(params.Offset()).
		Limit(params.Limit())
	for _, order := range proxyListOrder(params) {
		proxiesQuery = proxiesQuery.Order(order)
	}

	proxies, err := proxiesQuery.All(ctx)
	if err != nil {
		return nil, nil, err
	}

	outProxies := make([]service.Proxy, 0, len(proxies))
	for i := range proxies {
		outProxies = append(outProxies, *proxyEntityToService(proxies[i]))
	}

	return outProxies, paginationResultFromTotal(int64(total), params), nil
}

// ListWithFiltersAndAccountCount lists proxies with filters and includes account count per proxy
func (r *proxyRepository) ListWithFiltersAndAccountCount(ctx context.Context, params pagination.PaginationParams, protocol, status, search string, poolID int64) ([]service.ProxyWithAccountCount, *pagination.PaginationResult, error) {
	q := r.filteredProxyQuery(protocol, status, search)
	if poolID == service.ProxyListPoolNone {
		q = q.Where(proxy.PoolIDIsNil())
	} else if poolID > 0 {
		q = q.Where(proxy.PoolIDEQ(poolID))
	}

	total, err := q.Count(ctx)
	if err != nil {
		return nil, nil, err
	}

	if strings.EqualFold(strings.TrimSpace(params.SortBy), "account_count") {
		return r.listWithAccountCountSort(ctx, q, params, total)
	}

	proxiesQuery := q.
		Offset(params.Offset()).
		Limit(params.Limit())
	for _, order := range proxyListOrder(params) {
		proxiesQuery = proxiesQuery.Order(order)
	}

	proxies, err := proxiesQuery.All(ctx)
	if err != nil {
		return nil, nil, err
	}

	return r.buildProxyWithAccountCountResult(ctx, proxies, params, int64(total))
}

func (r *proxyRepository) filteredProxyQuery(protocol, status, search string) *dbent.ProxyQuery {
	q := r.client.Proxy.Query()
	if protocol != "" {
		q = q.Where(proxy.ProtocolEQ(protocol))
	}
	if status != "" {
		q = q.Where(proxy.StatusEQ(status))
	}
	if search = strings.TrimSpace(search); search != "" {
		q = q.Where(proxy.Or(
			proxy.NameContainsFold(search),
			proxy.HostContainsFold(search),
		))
	}
	return q
}

func (r *proxyRepository) listWithAccountCountSort(ctx context.Context, q *dbent.ProxyQuery, params pagination.PaginationParams, total int) ([]service.ProxyWithAccountCount, *pagination.PaginationResult, error) {
	proxies, err := q.
		Order(dbent.Desc(proxy.FieldID)).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}

	result, _, err := r.buildProxyWithAccountCountResult(ctx, proxies, params, int64(total))
	if err != nil {
		return nil, nil, err
	}

	sortOrder := params.NormalizedSortOrder(pagination.SortOrderDesc)
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].AccountCount == result[j].AccountCount {
			return result[i].ID > result[j].ID
		}
		if sortOrder == pagination.SortOrderAsc {
			return result[i].AccountCount < result[j].AccountCount
		}
		return result[i].AccountCount > result[j].AccountCount
	})

	return paginateSlice(result, params), paginationResultFromTotal(int64(total), params), nil
}

func (r *proxyRepository) buildProxyWithAccountCountResult(ctx context.Context, proxies []*dbent.Proxy, params pagination.PaginationParams, total int64) ([]service.ProxyWithAccountCount, *pagination.PaginationResult, error) {
	counts, err := r.GetAccountCountsForProxies(ctx)
	if err != nil {
		return nil, nil, err
	}

	result := make([]service.ProxyWithAccountCount, 0, len(proxies))
	for i := range proxies {
		proxyOut := proxyEntityToService(proxies[i])
		if proxyOut == nil {
			continue
		}
		result = append(result, service.ProxyWithAccountCount{
			Proxy:        *proxyOut,
			AccountCount: counts[proxyOut.ID],
		})
	}

	return result, paginationResultFromTotal(total, params), nil
}

func proxyListOrder(params pagination.PaginationParams) []func(*entsql.Selector) {
	sortBy := strings.ToLower(strings.TrimSpace(params.SortBy))
	sortOrder := params.NormalizedSortOrder(pagination.SortOrderDesc)

	var field string
	switch sortBy {
	case "name":
		field = proxy.FieldName
	case "protocol":
		field = proxy.FieldProtocol
	case "status":
		field = proxy.FieldStatus
	case "created_at":
		field = proxy.FieldCreatedAt
	case "expiry":
		// expires_at 可空(NULL=永不过期)。不写显式 NULLS:
		// dbent.Asc/Desc 不带 NULLS 子句,继承 PG 默认
		// (ASC→NULLS LAST、DESC→NULLS FIRST),即 NULL 视为最晚——
		// 升序垫底、降序置顶。
		field = proxy.FieldExpiresAt
	default:
		field = proxy.FieldID
	}

	if sortOrder == pagination.SortOrderAsc {
		return []func(*entsql.Selector){dbent.Asc(field), dbent.Asc(proxy.FieldID)}
	}
	return []func(*entsql.Selector){dbent.Desc(field), dbent.Desc(proxy.FieldID)}
}

func (r *proxyRepository) ListActive(ctx context.Context) ([]service.Proxy, error) {
	proxies, err := r.client.Proxy.Query().
		Where(proxy.StatusEQ(service.StatusActive)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	outProxies := make([]service.Proxy, 0, len(proxies))
	for i := range proxies {
		outProxies = append(outProxies, *proxyEntityToService(proxies[i]))
	}
	return outProxies, nil
}

// ExistsByHostPortAuth checks if a proxy with the same host, port, username, and password exists
func (r *proxyRepository) ExistsByHostPortAuth(ctx context.Context, host string, port int, username, password string) (bool, error) {
	q := r.client.Proxy.Query().
		Where(proxy.HostEQ(host), proxy.PortEQ(port))

	if username == "" {
		q = q.Where(proxy.Or(proxy.UsernameIsNil(), proxy.UsernameEQ("")))
	} else {
		q = q.Where(proxy.UsernameEQ(username))
	}
	if password == "" {
		q = q.Where(proxy.Or(proxy.PasswordIsNil(), proxy.PasswordEQ("")))
	} else {
		q = q.Where(proxy.PasswordEQ(password))
	}

	count, err := q.Count(ctx)
	return count > 0, err
}

// CountAccountsByProxyID returns the number of live accounts that currently
// use, or may explicitly revert to, a proxy. The fallback-origin relation is
// also a deletion reference because it has no database foreign key.
func (r *proxyRepository) CountAccountsByProxyID(ctx context.Context, proxyID int64) (int64, error) {
	var count int64
	if err := scanSingleRow(ctx, r.sql, `
		SELECT COUNT(*)
		FROM accounts
		WHERE (proxy_id = $1 OR proxy_fallback_origin_id = $1)
		  AND deleted_at IS NULL`, []any{proxyID}, &count); err != nil {
		return 0, err
	}
	return count, nil
}

func (r *proxyRepository) ListAccountSummariesByProxyID(ctx context.Context, proxyID int64) ([]service.ProxyAccountSummary, error) {
	rows, err := r.sql.QueryContext(ctx, `
		SELECT id, name, platform, type, notes, parent_account_id
		FROM accounts
		WHERE proxy_id = $1 AND deleted_at IS NULL
		ORDER BY id DESC
	`, proxyID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]service.ProxyAccountSummary, 0)
	for rows.Next() {
		var (
			id       int64
			name     string
			platform string
			accType  string
			notes    sql.NullString
			parentID sql.NullInt64
		)
		if err := rows.Scan(&id, &name, &platform, &accType, &notes, &parentID); err != nil {
			return nil, err
		}
		var notesPtr *string
		if notes.Valid {
			notesPtr = &notes.String
		}
		var parentIDPtr *int64
		if parentID.Valid {
			parentIDPtr = &parentID.Int64
		}
		out = append(out, service.ProxyAccountSummary{
			ID:              id,
			Name:            name,
			Platform:        platform,
			Type:            accType,
			Notes:           notesPtr,
			ParentAccountID: parentIDPtr,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// GetAccountCountsForProxies returns a map of proxy ID to account count for all proxies
func (r *proxyRepository) GetAccountCountsForProxies(ctx context.Context) (counts map[int64]int64, err error) {
	rows, err := r.sql.QueryContext(ctx, "SELECT proxy_id, COUNT(*) AS count FROM accounts WHERE proxy_id IS NOT NULL AND deleted_at IS NULL GROUP BY proxy_id")
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
			counts = nil
		}
	}()

	counts = make(map[int64]int64)
	for rows.Next() {
		var proxyID, count int64
		if err = rows.Scan(&proxyID, &count); err != nil {
			return nil, err
		}
		counts[proxyID] = count
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return counts, nil
}

// ListActiveWithAccountCount returns all active proxies with account count, sorted by creation time descending
func (r *proxyRepository) ListActiveWithAccountCount(ctx context.Context) ([]service.ProxyWithAccountCount, error) {
	proxies, err := r.client.Proxy.Query().
		Where(proxy.StatusEQ(service.StatusActive)).
		Order(dbent.Desc(proxy.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		return nil, err
	}

	// Get account counts
	counts, err := r.GetAccountCountsForProxies(ctx)
	if err != nil {
		return nil, err
	}

	// Build result with account counts
	result := make([]service.ProxyWithAccountCount, 0, len(proxies))
	for i := range proxies {
		proxyOut := proxyEntityToService(proxies[i])
		if proxyOut == nil {
			continue
		}
		result = append(result, service.ProxyWithAccountCount{
			Proxy:        *proxyOut,
			AccountCount: counts[proxyOut.ID],
		})
	}

	return result, nil
}

func proxyEntityToService(m *dbent.Proxy) *service.Proxy {
	if m == nil {
		return nil
	}
	out := &service.Proxy{
		ID:                 m.ID,
		Name:               m.Name,
		Protocol:           m.Protocol,
		Host:               m.Host,
		Port:               m.Port,
		Status:             m.Status,
		CreatedAt:          m.CreatedAt,
		UpdatedAt:          m.UpdatedAt,
		ExpiresAt:          m.ExpiresAt,
		FallbackMode:       m.FallbackMode,
		BackupProxyID:      m.BackupProxyID,
		PoolID:             m.PoolID,
		ExpiryWarnDays:     m.ExpiryWarnDays,
		TimezoneDetectedAt: m.TimezoneDetectedAt,
	}
	if m.Username != nil {
		out.Username = *m.Username
	}
	if m.Password != nil {
		out.Password = *m.Password
	}
	if m.DetectedTimezone != nil {
		out.DetectedTimezone = *m.DetectedTimezone
	}
	return out
}

func applyProxyEntityToService(dst *service.Proxy, src *dbent.Proxy) {
	if dst == nil || src == nil {
		return
	}
	dst.ID = src.ID
	dst.CreatedAt = src.CreatedAt
	dst.UpdatedAt = src.UpdatedAt
	dst.TimezoneDetectedAt = src.TimezoneDetectedAt
	dst.PoolID = src.PoolID
	if src.DetectedTimezone != nil {
		dst.DetectedTimezone = *src.DetectedTimezone
	} else {
		dst.DetectedTimezone = ""
	}
}

// ListAllForFallback 返回所有代理（含过期/非活跃），供改投逻辑使用。
func (r *proxyRepository) ListAllForFallback(ctx context.Context) ([]service.Proxy, error) {
	proxies, err := r.client.Proxy.Query().All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]service.Proxy, 0, len(proxies))
	for i := range proxies {
		out = append(out, *proxyEntityToService(proxies[i]))
	}
	return out, nil
}

// SweepExpiredProxies 扫描到期 active 代理，标记 expired 并按 fallback 策略改写绑定账号的 proxy_id，
// 最终触发 scheduler outbox 使 Redis 快照缓存失效。返回需要路由快照失效的账号行数；
// 其中包括安全策略要求继续绑定到已过期代理的 fixed-egress 账号。
// 原子性边界：每个过期代理的「确认仍到期 + 标记 expired + 改投账号 + enqueue」在各自子事务内
// 原子执行（见 sweepOneExpiredProxy）。全部代理处理完后再追加一个汇总事件以减少消费者重建次数；
// 汇总事件是 best-effort，单代理事务内的事件才是正确性保证。
func (r *proxyRepository) SweepExpiredProxies(ctx context.Context, now time.Time) (int64, error) {
	// 快照用于选择候选；事务内条件更新再次校验有效期、状态及回退配置。
	all, err := r.ListAllForFallback(ctx)
	if err != nil {
		return 0, err
	}
	byID := make(map[int64]service.Proxy, len(all))
	for _, p := range all {
		byID[p.ID] = p
	}

	var totalAffected int64
	allAffectedAccountIDs := make([]int64, 0)

	for _, p := range all {
		if p.Status != service.StatusActive || !p.IsExpired(now) {
			continue
		}

		target, change := service.ResolveProxyFallbackTarget(p, byID, now)
		if !change && p.FallbackMode == service.FallbackModeProxy {
			// 配置了 proxy 回退但链路无解（成环或全部已过期），记录告警日志
			logger.LegacyPrintf("repository.proxy", "[ProxyExpiry] proxy %d expired but fallback chain unresolved (cycle/all-expired); accounts kept", p.ID)
		}

		affectedAccountIDs, sweepErr := r.sweepOneExpiredProxy(ctx, p, now, target, change)
		if sweepErr != nil {
			return totalAffected, sweepErr
		}
		totalAffected += int64(len(affectedAccountIDs))
		allAffectedAccountIDs = append(allAffectedAccountIDs, affectedAccountIDs...)
	}

	affectedAccountIDs := sortedUniqueAccountIDs(allAffectedAccountIDs)
	if len(affectedAccountIDs) > 0 {
		// 各代理的原子事务已经提交；这里汇总需要失效的账号（包括保留绑定、
		// 但嵌入代理状态已改变的 fixed-egress 快照），避免全量重建。
		payload := map[string]any{"account_ids": affectedAccountIDs}
		if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountBulkChanged, nil, nil, payload); err != nil {
			logger.LegacyPrintf("repository.proxy", "[SchedulerOutbox] enqueue proxy expiry account changes failed: err=%v", err)
		}
	}
	return totalAffected, nil
}

func sortedUniqueAccountIDs(accountIDs []int64) []int64 {
	if len(accountIDs) < 2 {
		return accountIDs
	}
	sort.Slice(accountIDs, func(i, j int) bool { return accountIDs[i] < accountIDs[j] })
	write := 1
	for _, accountID := range accountIDs[1:] {
		if accountID == accountIDs[write-1] {
			continue
		}
		accountIDs[write] = accountID
		write++
	}
	return accountIDs[:write]
}

// sweepOneExpiredProxy 在单事务内原子执行：标记代理 expired + 改投绑定账号。
// 若 r.client 已绑定事务（测试注入场景），直接在 r.sql 上执行，由外层事务保证原子性。
func (r *proxyRepository) sweepOneExpiredProxy(ctx context.Context, snapshot service.Proxy, now time.Time, target *int64, change bool) ([]int64, error) {
	// 尝试开启子事务；若 r.client 已是事务 client，则返回 ErrTxStarted，退回使用 r.sql。
	tx, txErr := r.client.Tx(ctx)
	if txErr != nil {
		if txErr != dbent.ErrTxStarted {
			return nil, txErr
		}
		// 已在外层事务中（集成测试场景），直接用 r.sql 执行
		return r.sweepOneExpiredProxyOnExec(ctx, r.sql, snapshot, now, target, change)
	}

	// 使用新事务执行
	accountIDs, err := r.sweepOneExpiredProxyOnExec(ctx, tx, snapshot, now, target, change)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	fixedEgressAccounts, err := classifyFixedEgressSchedulerAccounts(ctx, tx, accountIDs)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return nil, commitErr
	}
	// The proxy status and every bound account snapshot changed atomically in
	// our transaction. Evict only after that commit; an outer transaction owns
	// its own post-commit boundary and must not expose uncommitted state through
	// Redis. The durable outbox remains the retry path when eviction fails.
	r.deleteSchedulerAccountSnapshots(baseContextWithoutCancel(ctx), accountIDs, fixedEgressAccounts)
	return accountIDs, nil
}

// sweepOneExpiredProxyOnExec 在给定的 sqlExecutor 上执行：标记 expired + 改投账号。
func (r *proxyRepository) sweepOneExpiredProxyOnExec(ctx context.Context, exec sqlExecutor, snapshot service.Proxy, now time.Time, target *int64, change bool) ([]int64, error) {
	proxyID := snapshot.ID
	// The UPDATE locks the row and rechecks its predicates after concurrent writes.
	// If an administrator renewed, disabled or reconfigured the proxy after the
	// snapshot, leave its accounts untouched and reconsider it on the next sweep.
	result, err := exec.ExecContext(ctx, `
		UPDATE proxies SET status=$1, updated_at=NOW()
		WHERE id=$2 AND deleted_at IS NULL AND status=$3
		  AND expires_at <= $4 AND expires_at = $5
		  AND fallback_mode=$6 AND backup_proxy_id IS NOT DISTINCT FROM $7`,
		service.StatusExpired, proxyID, service.StatusActive, now, snapshot.ExpiresAt,
		snapshot.FallbackMode, snapshot.BackupProxyID)
	if err != nil {
		return nil, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if changed == 0 {
		// The transaction-time state no longer matches the earlier sweep
		// snapshot (for example an operator extended or disabled the proxy).
		return nil, nil
	}

	// Lock and remember every live binding before applying ordinary fallback.
	// OpenAI Codex parents and shadows remain on the expired identity, but their
	// scheduler snapshots must still be invalidated so runtime fails closed.
	boundAccountIDs, err := lockAccountIDsByProxyID(ctx, exec, proxyID)
	if err != nil {
		return nil, err
	}
	if _, err := invalidateProxyProbeSnapshots(ctx, exec, proxyID); err != nil {
		return nil, err
	}
	if !change {
		if err := enqueueProxyProbeAccountChanges(ctx, exec, boundAccountIDs); err != nil {
			return nil, err
		}
		return boundAccountIDs, nil
	}
	var rows *sql.Rows
	// Match the current proxy even after an earlier fallback. Keep the first
	// origin so manual revert still restores the originally assigned proxy.
	if target == nil {
		rows, err = exec.QueryContext(ctx, `
			UPDATE accounts SET proxy_id=NULL, proxy_fallback_origin_id=COALESCE(proxy_fallback_origin_id,$1),
				extra=CASE
					WHEN type='apikey' AND extra ? 'upstream_billing_probe'
					THEN extra - 'upstream_billing_probe'
					ELSE extra
				END,
				updated_at=NOW()
			WHERE proxy_id=$1 AND deleted_at IS NULL
				AND NOT (platform = $2 AND type IN ($3, $4))
			RETURNING id`,
			proxyID, service.PlatformOpenAI, service.AccountTypeOAuth, service.AccountTypeSetupToken)
	} else {
		rows, err = exec.QueryContext(ctx, `
			UPDATE accounts SET proxy_id=$2, proxy_fallback_origin_id=COALESCE(proxy_fallback_origin_id,$1),
				extra=CASE
					WHEN type='apikey' AND extra ? 'upstream_billing_probe'
					THEN extra - 'upstream_billing_probe'
					ELSE extra
				END,
				updated_at=NOW()
			WHERE proxy_id=$1 AND deleted_at IS NULL
				AND NOT (platform = $3 AND type IN ($4, $5))
			RETURNING id`,
			proxyID, *target, service.PlatformOpenAI, service.AccountTypeOAuth, service.AccountTypeSetupToken)
	}
	if err != nil {
		return nil, err
	}

	// 必须在提交子事务前读完并关闭 RETURNING 结果集，否则连接仍可能处于 busy 状态。
	updatedAccountIDs := make([]int64, 0)
	for rows.Next() {
		var accountID int64
		if err := rows.Scan(&accountID); err != nil {
			_ = rows.Close()
			return nil, err
		}
		updatedAccountIDs = append(updatedAccountIDs, accountID)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	// Every updated row must have been present in the locked binding set. Keep
	// this invariant explicit so a future query change cannot silently omit an
	// invalidation event.
	boundSet := make(map[int64]struct{}, len(boundAccountIDs))
	for _, accountID := range boundAccountIDs {
		boundSet[accountID] = struct{}{}
	}
	for _, accountID := range updatedAccountIDs {
		if _, ok := boundSet[accountID]; !ok {
			return nil, fmt.Errorf("proxy expiry updated unlocked account %d", accountID)
		}
	}
	if err := enqueueProxyProbeAccountChanges(ctx, exec, boundAccountIDs); err != nil {
		return nil, err
	}
	return boundAccountIDs, nil
}

func lockAccountIDsByProxyID(ctx context.Context, exec sqlExecutor, proxyID int64) ([]int64, error) {
	rows, err := exec.QueryContext(ctx, `
		SELECT id
		FROM accounts
		WHERE proxy_id=$1 AND deleted_at IS NULL
		ORDER BY id
		FOR UPDATE`, proxyID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	accountIDs := make([]int64, 0)
	for rows.Next() {
		var accountID int64
		if err := rows.Scan(&accountID); err != nil {
			return nil, err
		}
		accountIDs = append(accountIDs, accountID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return accountIDs, nil
}

// CountExpired 返回已过期（status=expired）的代理数量。
func (r *proxyRepository) CountExpired(ctx context.Context) (int64, error) {
	var c int64
	err := scanSingleRow(ctx, r.sql, `SELECT COUNT(*) FROM proxies WHERE status=$1 AND deleted_at IS NULL`, []any{service.StatusExpired}, &c)
	return c, err
}

// CountExpiringSoon 返回即将到期（在 expiry_warn_days 天内）的活跃代理数量。
func (r *proxyRepository) CountExpiringSoon(ctx context.Context, now time.Time) (int64, error) {
	var c int64
	err := scanSingleRow(ctx, r.sql, `
		SELECT COUNT(*) FROM proxies
		WHERE deleted_at IS NULL AND status=$1 AND expires_at IS NOT NULL
		  AND expires_at > $2 AND expires_at <= $2 + (expiry_warn_days || ' days')::interval`,
		[]any{service.StatusActive, now}, &c)
	return c, err
}

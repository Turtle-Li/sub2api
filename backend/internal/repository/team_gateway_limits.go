package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
)

func (r *apiKeyRepository) ReadTeamBudgetCounters(ctx context.Context, teamID int64, dims []service.TeamBudgetDimension) ([]service.TeamBudgetCounter, error) {
	if r.sql == nil {
		return nil, fmt.Errorf("team budget database unavailable")
	}
	encoded, err := json.Marshal(dims)
	if err != nil {
		return nil, err
	}
	rows, err := r.sql.QueryContext(ctx, `SELECT (
			COALESCE(c.spent_amount, 0) + COALESCE((
				SELECT SUM(h.held_amount)
				FROM cli_team_budget_holds h
				WHERE h.team_id = $1 AND h.status = 'held'
				  AND ((d.value->>'Scope' = 'team' AND (d.value->>'ID')::bigint = $1)
				    OR (d.value->>'Scope' = 'member' AND h.member_user_id = (d.value->>'ID')::bigint))
				  AND ((d.value->>'Period' = 'daily' AND h.daily_key = d.value->>'Key')
				    OR (d.value->>'Period' = 'monthly' AND h.monthly_key = d.value->>'Key'))
			), 0)
		)::numeric(20,8)::text, COALESCE(c.request_count, 0)
		FROM jsonb_array_elements($2::jsonb) WITH ORDINALITY AS d(value, ord)
		LEFT JOIN team_budget_counters c ON c.team_id=$1 AND c.scope_type=d.value->>'Scope'
		  AND c.scope_id=(d.value->>'ID')::bigint AND c.period_type=d.value->>'Period' AND c.period_key=d.value->>'Key'
		ORDER BY d.ord`, teamID, string(encoded))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := make([]service.TeamBudgetCounter, 0, len(dims))
	for rows.Next() {
		var counter service.TeamBudgetCounter
		if err := rows.Scan(&counter.ExactSpent, &counter.Generation); err != nil {
			return nil, err
		}
		counter.Spent, err = strconv.ParseFloat(counter.ExactSpent, 64)
		if err != nil {
			return nil, err
		}
		result = append(result, counter)
	}
	return result, rows.Err()
}

func teamRuntimeKey(teamID int64, purpose, scope string, scopeID int64) string {
	// All scopes of one team share a Redis cluster hash tag.
	return fmt.Sprintf("team_gateway:{t%d}:%s:%s:%d", teamID, purpose, scope, scopeID)
}

// Budget keys are pairs (reservation ZSET with per-request expiries, committed
// PG snapshot). Cache replacement is fenced by the exact period's PG generation;
// an older reader can never overwrite a more recent settlement. All scopes are
// checked before writing any reservation, including when they use different caps.
var teamBudgetScript = redis.NewScript(`
local op, token = ARGV[1], ARGV[2]
-- Each component fits within Lua's exact integer range, including the full
-- NUMERIC(20,8) range; don't add currency as a binary floating point number.
local function money(value)
  local whole, frac = string.match(value, '^(%d+)%.(%d%d%d%d%d%d%d%d)$')
  return tonumber(whole), tonumber(frac)
end
local estimateWhole, estimateFraction = money(ARGV[3])
local time = redis.call('TIME')
local now = tonumber(time[1]) * 1000 + math.floor(tonumber(time[2]) / 1000)
local ttl = 900000
local n = #KEYS / 2
if op == 'renew' then
  for i=1,n do
    local deadline = redis.call('ZSCORE', KEYS[i], token)
    if not deadline or tonumber(deadline) <= now then return 0 end
  end
  for i=1,n do
    redis.call('ZADD', KEYS[i], 'XX', now+ttl, token)
    redis.call('PEXPIRE', KEYS[i], ttl)
  end
  return 1
end
local committed = {}
for i=1,n do
  local key = KEYS[i+n]
  local a = 3 + (i-1)*3
  local spent, generation = ARGV[a+2], ARGV[a+3]
  local old = redis.call('HMGET', key, 'generation', 'spent')
  if generation ~= '' and (not old[1] or #generation > #old[1] or (#generation == #old[1] and generation >= old[1])) then
    redis.call('HSET', key, 'generation', generation, 'spent', spent)
    redis.call('PEXPIRE', key, ttl)
    committed[i] = spent
  elseif old[2] then
    committed[i] = old[2]
  else
    return -1
  end
end
if op == 'release' then
  for i=1,n do redis.call('ZREM', KEYS[i], token) end
  return 0
end
for i=1,n do
  local capWhole, capFraction = money(ARGV[4+(i-1)*3])
  redis.call('ZREMRANGEBYSCORE', KEYS[i], '-inf', now)
  local usedWhole, usedFraction = money(committed[i])
  for _, lease in ipairs(redis.call('ZRANGE', KEYS[i], 0, -1)) do
    if lease ~= token then
      local whole, fraction = money(string.match(lease, ':([^:]+)$'))
      usedWhole = usedWhole + whole
      usedFraction = usedFraction + fraction
      if usedWhole > capWhole then return i end
    end
  end
  usedWhole = usedWhole + estimateWhole
  usedFraction = usedFraction + estimateFraction
  usedWhole = usedWhole + math.floor(usedFraction/100000000)
  usedFraction = usedFraction%100000000
  if usedWhole > capWhole or (usedWhole == capWhole and
     (usedFraction > capFraction or (usedFraction == capFraction and token == ''))) then return i end
end
if token ~= '' then
  for i=1,n do
    redis.call('ZADD', KEYS[i], now+ttl, token)
    redis.call('PEXPIRE', KEYS[i], ttl)
  end
end
return 0`)

func teamBudgetArgs(teamID int64, dims []service.TeamBudgetDimension, counters []service.TeamBudgetCounter, action, id string, estimate float64) ([]string, []any) {
	keys := make([]string, 2*len(dims))
	amount := decimal.NewFromFloat(estimate).RoundCeil(8).StringFixed(8)
	token := ""
	if id != "" {
		token = id + ":" + amount
	}
	args := []any{action, token, amount}
	for i, d := range dims {
		key := teamRuntimeKey(teamID, "budget_v1", d.Scope, d.ID) + ":" + d.Period + ":" + d.Key
		keys[i], keys[i+len(dims)] = key+":inflight", key+":spent"
		spent, generation := "", ""
		if len(counters) > i {
			spent, generation = counters[i].ExactSpent, strconv.FormatInt(counters[i].Generation, 10)
			if spent == "" {
				spent = decimal.NewFromFloat(counters[i].Spent).StringFixed(8)
			}
		}
		args = append(args, decimal.NewFromFloat(d.Cap).StringFixed(8), spent, generation)
	}
	return keys, args
}

func (c *billingCache) AdmitTeamBudget(ctx context.Context, teamID int64, dims []service.TeamBudgetDimension, counters []service.TeamBudgetCounter, id string, estimate float64) (int, error) {
	keys, args := teamBudgetArgs(teamID, dims, counters, "admit", id, estimate)
	return teamBudgetScript.Run(ctx, c.rdb, keys, args...).Int()
}

func (c *billingCache) RenewTeamBudget(ctx context.Context, teamID int64, dims []service.TeamBudgetDimension, id string, estimate float64) (bool, error) {
	keys, args := teamBudgetArgs(teamID, dims, nil, "renew", id, estimate)
	return teamBudgetScript.Run(ctx, c.rdb, keys, args...).Bool()
}

func (c *billingCache) ReleaseTeamBudget(ctx context.Context, teamID int64, dims []service.TeamBudgetDimension, counters []service.TeamBudgetCounter, id string, estimate float64) error {
	keys, args := teamBudgetArgs(teamID, dims, counters, "release", id, estimate)
	return teamBudgetScript.Run(ctx, c.rdb, keys, args...).Err()
}

var teamBudgetInflightReadScript = redis.NewScript(`
local time = redis.call('TIME')
local now = tonumber(time[1]) * 1000 + math.floor(tonumber(time[2]) / 1000)
local out = {}
for i, key in ipairs(KEYS) do
  redis.call('ZREMRANGEBYSCORE', key, '-inf', now)
  local whole, frac = 0, 0
  for _, lease in ipairs(redis.call('ZRANGE', key, 0, -1)) do
    local amt = string.match(lease, ':([^:]+)$')
    if amt then
      local w, f = string.match(amt, '^(%d+)%.(%d%d%d%d%d%d%d%d)$')
      if w and f then
        whole = whole + tonumber(w)
        frac = frac + tonumber(f)
      end
    end
  end
  whole = whole + math.floor(frac / 100000000)
  frac = frac % 100000000
  out[i] = string.format('%d.%08d', whole, frac)
end
return out`)

func (c *billingCache) ReadTeamBudgetInflight(ctx context.Context, teamID int64, dims []service.TeamBudgetDimension) ([]decimal.Decimal, error) {
	if len(dims) == 0 {
		return nil, nil
	}
	keys := make([]string, len(dims))
	for i, d := range dims {
		keys[i] = teamRuntimeKey(teamID, "budget_v1", d.Scope, d.ID) + ":" + d.Period + ":" + d.Key + ":inflight"
	}
	raw, err := teamBudgetInflightReadScript.Run(ctx, c.rdb, keys).StringSlice()
	if err != nil {
		return nil, err
	}
	if len(raw) != len(dims) {
		return nil, fmt.Errorf("redis team budget inflight length mismatch: got %d want %d", len(raw), len(dims))
	}
	out := make([]decimal.Decimal, len(dims))
	for i := range dims {
		if raw[i] == "" {
			return nil, fmt.Errorf("redis team budget inflight missing entry at index %d", i)
		}
		d, parseErr := decimal.NewFromString(raw[i])
		if parseErr != nil {
			return nil, parseErr
		}
		out[i] = d
	}
	return out, nil
}

var teamRPMScript = redis.NewScript(`
local minute = math.floor(tonumber(redis.call('TIME')[1])/60)
local counts = {}
for i,key in ipairs(KEYS) do
  local row = redis.call('HMGET', key, 'minute', 'count')
  counts[i] = tonumber(row[1]) == minute and tonumber(row[2]) or 0
  if counts[i] >= tonumber(ARGV[i]) then return 0 end
end
for i,key in ipairs(KEYS) do
  redis.call('HSET', key, 'minute', minute, 'count', counts[i]+1)
  redis.call('EXPIRE', key, 120)
end
return 1`)

var teamConcurrencyScript = redis.NewScript(`
local time = redis.call('TIME')
local now = tonumber(time[1])*1000 + math.floor(tonumber(time[2])/1000)
local ttl = 900000
local token, renew = ARGV[1], ARGV[2] == "renew"
for i,key in ipairs(KEYS) do
  redis.call('ZREMRANGEBYSCORE', key, '-inf', now)
  local present = redis.call('ZSCORE', key, token)
  local limit = tonumber(ARGV[i+2]) or 0
  if (renew and not present) or (not renew and not present and limit > 0 and redis.call('ZCARD', key) >= limit) then return 0 end
end
for _,key in ipairs(KEYS) do
  redis.call('ZADD', key, now+ttl, token)
  redis.call('PEXPIRE', key, ttl)
end
return 1`)

var releaseTeamConcurrencyScript = redis.NewScript(`
for _,key in ipairs(KEYS) do redis.call('ZREM', key, ARGV[1]) end
return 1`)

func teamRequestArgs(teamID int64, kind string, scopes []service.TeamRequestScope) ([]string, []any) {
	keys := make([]string, len(scopes))
	args := make([]any, len(scopes))
	for i, scope := range scopes {
		keys[i], args[i] = teamRuntimeKey(teamID, kind, scope.Scope, scope.ID), scope.Limit
	}
	return keys, args
}

func (c *billingCache) CheckTeamRPM(ctx context.Context, teamID int64, scopes []service.TeamRequestScope) (bool, error) {
	keys, args := teamRequestArgs(teamID, "rpm", scopes)
	return teamRPMScript.Run(ctx, c.rdb, keys, args...).Bool()
}

func (c *concurrencyCache) AcquireTeamSlots(ctx context.Context, teamID int64, scopes []service.TeamRequestScope, token string) (bool, error) {
	keys, args := teamRequestArgs(teamID, "concurrency", scopes)
	return teamConcurrencyScript.Run(ctx, c.rdb, keys, append([]any{token, "acquire"}, args...)...).Bool()
}

func (c *concurrencyCache) RenewTeamSlots(ctx context.Context, teamID int64, scopes []service.TeamRequestScope, token string) (bool, error) {
	keys, _ := teamRequestArgs(teamID, "concurrency", scopes)
	return teamConcurrencyScript.Run(ctx, c.rdb, keys, token, "renew").Bool()
}

func (c *concurrencyCache) ReleaseTeamSlots(ctx context.Context, teamID int64, scopes []service.TeamRequestScope, token string) error {
	keys, _ := teamRequestArgs(teamID, "concurrency", scopes)
	return releaseTeamConcurrencyScript.Run(ctx, c.rdb, keys, token).Err()
}

var teamMemberConcurrencyReadScript = redis.NewScript(`
local time = redis.call('TIME')
local now = tonumber(time[1])*1000 + math.floor(tonumber(time[2])/1000)
local out = {}
for i,key in ipairs(KEYS) do
  redis.call('ZREMRANGEBYSCORE', key, '-inf', now)
  out[i] = redis.call('ZCARD', key)
end
return out`)

func (c *concurrencyCache) GetTeamMemberConcurrencyBatch(ctx context.Context, members []service.TeamMemberConcurrencyKey) (map[int64]int, error) {
	result := make(map[int64]int, len(members))
	if len(members) == 0 || c == nil || c.rdb == nil {
		return result, nil
	}
	// Group by teamID so all keys in each Lua invocation share a Redis cluster hash tag.
	byTeam := make(map[int64][]int64)
	for _, m := range members {
		if m.TeamID <= 0 || m.UserID <= 0 {
			continue
		}
		byTeam[m.TeamID] = append(byTeam[m.TeamID], m.UserID)
	}
	for teamID, userIDs := range byTeam {
		keys := make([]string, len(userIDs))
		for i, uid := range userIDs {
			keys[i] = teamRuntimeKey(teamID, "concurrency", "member", uid)
		}
		counts, err := teamMemberConcurrencyReadScript.Run(ctx, c.rdb, keys).Int64Slice()
		if err != nil {
			return nil, err
		}
		for i, uid := range userIDs {
			if i < len(counts) {
				result[uid] = int(counts[i])
			}
		}
	}
	return result, nil
}

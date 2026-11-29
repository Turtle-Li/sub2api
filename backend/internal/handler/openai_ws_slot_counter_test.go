package handler

import (
	"context"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// wsSlotCounter is an in-memory service.ConcurrencyCache that tracks slot
// holders by request ID. Handler tests use it to observe acquire/release
// pairing without importing the repository layer; the Redis/Lua semantics are
// covered by the repository's own concurrency cache tests.
type wsSlotCounter struct {
	mu       sync.Mutex
	accounts map[int64]map[string]struct{}
	users    map[int64]map[string]struct{}
	apiKeys  map[int64]map[string]struct{}
}

var (
	_ service.ConcurrencyCache       = (*wsSlotCounter)(nil)
	_ service.APIKeyConcurrencyCache = (*wsSlotCounter)(nil)
)

func newWSSlotCounter() *wsSlotCounter {
	return &wsSlotCounter{
		accounts: map[int64]map[string]struct{}{},
		users:    map[int64]map[string]struct{}{},
		apiKeys:  map[int64]map[string]struct{}{},
	}
}

func (c *wsSlotCounter) acquire(slots map[int64]map[string]struct{}, id int64, limit int, request string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	holders := slots[id]
	if holders == nil {
		holders = map[string]struct{}{}
		slots[id] = holders
	}
	if _, held := holders[request]; held {
		return true
	}
	if limit > 0 && len(holders) >= limit {
		return false
	}
	holders[request] = struct{}{}
	return true
}

func (c *wsSlotCounter) release(slots map[int64]map[string]struct{}, id int64, request string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(slots[id], request)
}

func (c *wsSlotCounter) count(slots map[int64]map[string]struct{}, id int64) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(slots[id])
}

func (c *wsSlotCounter) AcquireAccountSlot(_ context.Context, id int64, limit int, request string) (bool, error) {
	return c.acquire(c.accounts, id, limit, request), nil
}

func (c *wsSlotCounter) ReleaseAccountSlot(_ context.Context, id int64, request string) error {
	c.release(c.accounts, id, request)
	return nil
}

func (c *wsSlotCounter) GetAccountConcurrency(_ context.Context, id int64) (int, error) {
	return c.count(c.accounts, id), nil
}

func (c *wsSlotCounter) GetAccountConcurrencyBatch(_ context.Context, ids []int64) (map[int64]int, error) {
	result := make(map[int64]int, len(ids))
	for _, id := range ids {
		result[id] = c.count(c.accounts, id)
	}
	return result, nil
}

func (c *wsSlotCounter) IncrementAccountWaitCount(context.Context, int64, int) (bool, error) {
	return true, nil
}
func (c *wsSlotCounter) DecrementAccountWaitCount(context.Context, int64) error { return nil }
func (c *wsSlotCounter) GetAccountWaitingCount(context.Context, int64) (int, error) {
	return 0, nil
}

func (c *wsSlotCounter) AcquireUserSlot(_ context.Context, id int64, limit int, request string) (bool, error) {
	return c.acquire(c.users, id, limit, request), nil
}

func (c *wsSlotCounter) ReleaseUserSlot(_ context.Context, id int64, request string) error {
	c.release(c.users, id, request)
	return nil
}

func (c *wsSlotCounter) GetUserConcurrency(_ context.Context, id int64) (int, error) {
	return c.count(c.users, id), nil
}

func (c *wsSlotCounter) IncrementWaitCount(context.Context, int64, int) (bool, error) {
	return true, nil
}
func (c *wsSlotCounter) DecrementWaitCount(context.Context, int64) error { return nil }

func (c *wsSlotCounter) GetAccountsLoadBatch(_ context.Context, accounts []service.AccountWithConcurrency) (map[int64]*service.AccountLoadInfo, error) {
	result := make(map[int64]*service.AccountLoadInfo, len(accounts))
	for _, account := range accounts {
		current := c.count(c.accounts, account.ID)
		load := 0
		if account.MaxConcurrency > 0 {
			load = current * 100 / account.MaxConcurrency
		}
		result[account.ID] = &service.AccountLoadInfo{AccountID: account.ID, CurrentConcurrency: current, LoadRate: load}
	}
	return result, nil
}

func (c *wsSlotCounter) GetUsersLoadBatch(_ context.Context, users []service.UserWithConcurrency) (map[int64]*service.UserLoadInfo, error) {
	result := make(map[int64]*service.UserLoadInfo, len(users))
	for _, user := range users {
		current := c.count(c.users, user.ID)
		load := 0
		if user.MaxConcurrency > 0 {
			load = current * 100 / user.MaxConcurrency
		}
		result[user.ID] = &service.UserLoadInfo{UserID: user.ID, CurrentConcurrency: current, LoadRate: load}
	}
	return result, nil
}

func (c *wsSlotCounter) CleanupExpiredAccountSlots(context.Context, int64) error { return nil }
func (c *wsSlotCounter) CleanupExpiredAccountSlotKeys(context.Context) error     { return nil }
func (c *wsSlotCounter) CleanupStaleProcessSlots(context.Context, string) error  { return nil }

func (c *wsSlotCounter) TrackAPIKeySlot(_ context.Context, id int64, request string) error {
	c.acquire(c.apiKeys, id, 0, request)
	return nil
}

func (c *wsSlotCounter) ReleaseAPIKeySlot(_ context.Context, id int64, request string) error {
	c.release(c.apiKeys, id, request)
	return nil
}

func (c *wsSlotCounter) GetAPIKeyConcurrencyBatch(_ context.Context, ids []int64) (map[int64]int, error) {
	result := make(map[int64]int, len(ids))
	for _, id := range ids {
		result[id] = c.count(c.apiKeys, id)
	}
	return result, nil
}

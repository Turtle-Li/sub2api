package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const PlaygroundEnsureKeyMaxBodyBytes = 4096

type playgroundKeySummary struct {
	ID               int64      `json:"id"`
	Name             string     `json:"name"`
	GroupID          *int64     `json:"group_id"`
	Status           string     `json:"status"`
	MaskedKey        string     `json:"masked_key"`
	Quota            float64    `json:"quota"`
	QuotaUsed        float64    `json:"quota_used"`
	ExpiresAt        *time.Time `json:"expires_at"`
	HasIPRestriction bool       `json:"has_ip_restriction"`
}

func summarizePlaygroundKey(key *service.APIKey) playgroundKeySummary {
	masked, name := "sk-****", key.Name
	if len(key.Key) >= 12 {
		masked += key.Key[len(key.Key)-4:]
	}
	if key.Key != "" {
		name = strings.ReplaceAll(name, key.Key, masked)
	}
	return playgroundKeySummary{
		ID: key.ID, Name: name, GroupID: key.GroupID, Status: key.Status, MaskedKey: masked,
		Quota: key.Quota, QuotaUsed: key.QuotaUsed, ExpiresAt: key.ExpiresAt,
		HasIPRestriction: len(key.IPWhitelist) > 0 || len(key.IPBlacklist) > 0,
	}
}

type playgroundEnsureKeyResult struct {
	playgroundKeySummary
	Created bool `json:"created"`
}

type playgroundKeyStore interface {
	PlaygroundBindableGroup(context.Context, int64, int64) (*service.Group, error)
	ListPlaygroundKeys(context.Context, int64, service.APIKeyListFilters) ([]service.APIKey, error)
	Create(context.Context, int64, service.CreateAPIKeyRequest) (*service.APIKey, error)
}

func (h *APIKeyHandler) PlaygroundEnsureKey(redisClient *redis.Client, cfg *config.Config) gin.HandlerFunc {
	return playgroundEnsureKey(h.apiKeyService, redisClient, cfg)
}

var playgroundUnlockEnsureKey = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end
return 0
`)

func playgroundEnsureKey(keys playgroundKeyStore, redisClient *redis.Client, cfg *config.Config) gin.HandlerFunc {
	var localLocks sync.Map
	return func(c *gin.Context) {
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			response.Unauthorized(c, "Login required")
			return
		}
		c.Request = httputil.WithDecompressedRequestLimit(c.Request, PlaygroundEnsureKeyMaxBodyBytes)
		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			if !middleware.RejectRequestBodyReadError(c, "handler.playground_keys", err) {
				middleware.AbortWithRequestBodyReadFailure(c, "handler.playground_keys", err)
			}
			return
		}
		var req struct {
			GroupID     int64  `json:"group_id"`
			Name        string `json:"name"`
			ForceCreate bool   `json:"force_create"`
		}
		if err := json.Unmarshal(body, &req); err != nil || req.GroupID <= 0 {
			response.BadRequest(c, "A positive group_id is required")
			return
		}
		ctx := c.Request.Context()
		group, err := keys.PlaygroundBindableGroup(ctx, subject.UserID, req.GroupID)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if service.IsPlaygroundGroupBlocked(cfg, group) {
			middleware.AbortWithError(c, http.StatusForbidden, "PLAYGROUND_GROUP_NOT_SUPPORTED", "Select a text group")
			return
		}
		reuse := func() bool {
			if req.ForceCreate {
				return false
			}
			items, err := keys.ListPlaygroundKeys(ctx, subject.UserID, service.APIKeyListFilters{GroupID: &req.GroupID, Status: service.StatusAPIKeyActive})
			if err != nil {
				response.ErrorFrom(c, err)
				return true
			}
			for i := range items {
				key := &items[i]
				if key.UserID == subject.UserID && key.GroupID != nil && *key.GroupID == req.GroupID && key.IsActive() &&
					!key.IsExpired() && !key.IsQuotaExhausted() && !service.IsStudioAgentLedgerKey(key.Key) &&
					len(key.IPWhitelist) == 0 && len(key.IPBlacklist) == 0 {
					response.Success(c, playgroundEnsureKeyResult{playgroundKeySummary: summarizePlaygroundKey(key)})
					return true
				}
			}
			return false
		}
		if reuse() {
			return
		}
		lockKey := fmt.Sprintf("playground:ensure-key:%d:%d", subject.UserID, req.GroupID)
		if _, busy := localLocks.LoadOrStore(lockKey, struct{}{}); busy {
			middleware.AbortWithError(c, http.StatusConflict, "PLAYGROUND_KEY_BUSY", "A key is already being prepared; retry shortly")
			return
		}
		defer localLocks.Delete(lockKey)
		if redisClient != nil {
			token := uuid.NewString()
			locked, err := redisClient.SetNX(ctx, lockKey, token, 10*time.Second).Result()
			if err != nil {
				middleware.AbortWithError(c, http.StatusServiceUnavailable, "PLAYGROUND_KEY_LOCK_UNAVAILABLE", "Could not safely create a key; retry shortly")
				return
			}
			if !locked {
				middleware.AbortWithError(c, http.StatusConflict, "PLAYGROUND_KEY_BUSY", "A key is already being prepared; retry shortly")
				return
			}
			defer func() {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				defer cancel()
				_ = playgroundUnlockEnsureKey.Run(cleanup, redisClient, []string{lockKey}, token).Err()
			}()
		}
		// A concurrent creation may have committed after our first check.
		if reuse() {
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = "Playground"
		}
		key, err := keys.Create(ctx, subject.UserID, service.CreateAPIKeyRequest{Name: name, GroupID: &req.GroupID})
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		response.Success(c, playgroundEnsureKeyResult{playgroundKeySummary: summarizePlaygroundKey(key), Created: true})
	}
}

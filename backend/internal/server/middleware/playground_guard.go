package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/tidwall/gjson"
)

func PlaygroundEnabledGuard(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		writer := &playgroundPrivateWriter{ResponseWriter: c.Writer}
		c.Writer = writer
		writer.private()
		if cfg == nil || !cfg.Gateway.PlaygroundEnabled {
			AbortWithError(c, http.StatusNotFound, "NOT_FOUND", "Not found")
			return
		}
		c.Next()
	}
}

// Gateway SSE implementations set their own no-cache header. Reapply the
// panel's stronger policy at the wire boundary without buffering any output.
type playgroundPrivateWriter struct{ gin.ResponseWriter }

func (w *playgroundPrivateWriter) private() {
	if !w.Written() {
		w.Header().Set("Cache-Control", "private, no-store")
	}
}

func (w *playgroundPrivateWriter) WriteHeaderNow() { w.private(); w.ResponseWriter.WriteHeaderNow() }
func (w *playgroundPrivateWriter) Flush()          { w.private(); w.ResponseWriter.Flush() }
func (w *playgroundPrivateWriter) Write(b []byte) (int, error) {
	w.private()
	return w.ResponseWriter.Write(b)
}
func (w *playgroundPrivateWriter) WriteString(s string) (int, error) {
	w.private()
	return w.ResponseWriter.WriteString(s)
}
func (w *playgroundPrivateWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func PlaygroundExposeHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		var headers []string
		seen := make(map[string]bool)
		for _, value := range append(c.Writer.Header().Values("Access-Control-Expose-Headers"), clientRequestIDHeader) {
			for _, name := range strings.Split(value, ",") {
				name = strings.TrimSpace(name)
				key := strings.ToLower(name)
				if name != "" && !seen[key] {
					seen[key] = true
					headers = append(headers, name)
				}
			}
		}
		c.Header("Access-Control-Expose-Headers", strings.Join(headers, ", "))
		c.Next()
	}
}

func PlaygroundRequestID() gin.HandlerFunc {
	next := ClientRequestID()
	return func(c *gin.Context) {
		// Neither client headers nor an earlier middleware may choose a billing
		// correlation ID on this route. ClientRequestID generates a fresh UUID.
		c.Request.Header.Del(clientRequestIDHeader)
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.ClientRequestID, ""))
		next(c)
	}
}

func PlaygroundBodyLimit(cfg *config.Config, budget *httputil.BodyMemoryBudget, gate *httputil.LargeRequestBodyGate) gin.HandlerFunc {
	limit := service.PlaygroundBodyBytes(cfg)
	bounded := GatewayRequestBodyLimit(limit, limit, budget, gate)
	return func(c *gin.Context) {
		if c.Request.ContentLength > limit {
			AbortWithError(c, http.StatusRequestEntityTooLarge, "REQUEST_BODY_TOO_LARGE", "Playground request body is too large")
			return
		}
		c.Request = httputil.WithDecompressedRequestLimit(c.Request, limit)
		bounded(c)
	}
}

func PlaygroundRateLimit(p *PanelRateLimiter, limit int, window time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			AbortWithError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Login required")
			return
		}
		if p != nil && p.limiter != nil {
			key := "panel:playground:user:" + strconv.FormatInt(subject.UserID, 10)
			result, err := p.limiter.Allow(c.Request.Context(), key, limit, window)
			if err != nil {
				slog.Warn("panel rate limit check failed, allowing request", "scope", "playground", "error", err)
			} else if !result.Allowed {
				abortPanelRateLimited(c, result.RetryAfter)
				return
			}
		}
		c.Next()
	}
}

var playgroundAcquireLease = redis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now)
if redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[1]) then return 0 end
local ttl = tonumber(ARGV[2])
redis.call('ZADD', KEYS[1], now + ttl, ARGV[3])
redis.call('PEXPIRE', KEYS[1], ttl)
return 1
`)

type playgroundLocalLeases struct {
	mu        sync.Mutex
	users     map[int64]map[string]time.Time
	nextSweep time.Time
}

func (l *playgroundLocalLeases) acquire(userID int64, token string, limit int, ttl time.Duration, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !now.Before(l.nextSweep) {
		for id := range l.users {
			l.prune(id, now)
		}
		l.nextSweep = now.Add(time.Minute)
	}
	l.prune(userID, now)
	leases := l.users[userID]
	if len(leases) >= limit {
		return false
	}
	if leases == nil {
		leases = make(map[string]time.Time, limit)
		l.users[userID] = leases
	}
	leases[token] = now.Add(ttl)
	return true
}

func (l *playgroundLocalLeases) prune(userID int64, now time.Time) {
	for token, expires := range l.users[userID] {
		if !expires.After(now) {
			delete(l.users[userID], token)
		}
	}
	if len(l.users[userID]) == 0 {
		delete(l.users, userID)
	}
}

func (l *playgroundLocalLeases) release(userID int64, token string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.users[userID], token)
	if len(l.users[userID]) == 0 {
		delete(l.users, userID)
	}
}

func PlaygroundConcurrencyGuard(redisClient *redis.Client, maxInFlight int, leaseTTL time.Duration) gin.HandlerFunc {
	local := playgroundLocalLeases{users: make(map[int64]map[string]time.Time)}
	return func(c *gin.Context) {
		subject, ok := GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			AbortWithError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Login required")
			return
		}
		token := uuid.NewString()
		limited := func() {
			AbortWithError(c, http.StatusTooManyRequests, "PLAYGROUND_CONCURRENCY_LIMIT", "Too many concurrent Playground runs")
		}
		// Track all local requests, including those with Redis leases, so a
		// Redis outage mid-flight doesn't make existing runs invisible here.
		if !local.acquire(subject.UserID, token, maxInFlight, leaseTTL, time.Now()) {
			limited()
			return
		}
		defer local.release(subject.UserID, token)
		if redisClient != nil {
			key := "playground:conc:user:" + strconv.FormatInt(subject.UserID, 10)
			ctx := c.Request.Context()
			admitted, err := playgroundAcquireLease.Run(ctx, redisClient, []string{key}, maxInFlight, leaseTTL.Milliseconds(), token).Int()
			if err == nil && admitted == 0 {
				limited()
				return
			}
			// On an uncertain Redis result a lease may have been written, so
			// still attempt release. Use a detached context after disconnect.
			defer func() {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				defer cancel()
				_ = redisClient.ZRem(cleanup, key, token).Err()
			}()
			if err != nil {
				if ctx.Err() != nil {
					c.Abort()
					return
				}
				slog.Warn("Playground concurrency using local leases", "error", err)
			}
		}
		c.Next()
	}
}

func PlaygroundSessionKeyAuth(keys studioAPIKeyReader, subscriptions *service.SubscriptionService, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		subject, ok := GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			AbortWithError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Login required")
			return
		}
		id, err := strconv.ParseInt(c.Param("key_id"), 10, 64)
		if err != nil || id <= 0 {
			AbortWithError(c, http.StatusBadRequest, "API_KEY_ID_REQUIRED", "Select an API key ID")
			return
		}
		key, err := keys.GetByID(c.Request.Context(), id)
		if err != nil && !errors.Is(err, service.ErrAPIKeyNotFound) {
			AbortWithError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load API key")
			return
		}
		if err != nil || key == nil || key.UserID != subject.UserID || key.User == nil || key.User.ID != subject.UserID {
			AbortWithError(c, http.StatusNotFound, "API_KEY_NOT_FOUND", "API key not found")
			return
		}
		if service.IsStudioAgentLedgerKey(key.Key) {
			AbortWithError(c, http.StatusForbidden, "STUDIO_AGENT_ONLY", "Media agent billing identities cannot run Playground requests")
			return
		}
		if key.GroupID == nil || service.IsPlaygroundGroupBlocked(cfg, key.Group) {
			AbortWithError(c, http.StatusForbidden, "PLAYGROUND_GROUP_NOT_SUPPORTED", "Select a key bound to a text group")
			return
		}
		// The session token authenticates only the panel. Remove it before
		// entering any gateway path, including passthrough and header overrides.
		for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie", "X-API-Key", "X-Goog-API-Key"} {
			c.Request.Header.Del(name)
		}
		if strings.HasPrefix(strings.ToLower(c.Request.UserAgent()), "claude-cli/") {
			c.Request.Header.Del("User-Agent")
		}
		admitLoadedAPIKey(c, key, keys, subscriptions, cfg)
	}
}

func PlaygroundGeminiActionAndAntigravityGuard() gin.HandlerFunc {
	force := ForcePlatform(service.PlatformAntigravity)
	return func(c *gin.Context) {
		path := strings.TrimPrefix(c.Param("modelAction"), "/")
		model, action, ok := strings.Cut(path, ":")
		if !ok || model == "" || strings.Contains(model, "/") || (action != "generateContent" && action != "streamGenerateContent") {
			AbortWithError(c, http.StatusBadRequest, "INVALID_ACTION", "Only generateContent and streamGenerateContent are supported")
			return
		}
		key, _ := GetAPIKeyFromContext(c)
		if key != nil && key.Group != nil && key.Group.Platform == service.PlatformAntigravity {
			force(c)
			return
		}
		c.Next()
	}
}

// PlaygroundTextModelGuard checks the client model after ambiguity validation,
// and can run again after a composite route has mapped it to an upstream model.
func PlaygroundTextModelGuard(resolve func(context.Context, *service.Group, string, string) service.PlazaModel) gin.HandlerFunc {
	return func(c *gin.Context) {
		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			const source = "middleware.playground"
			if !RejectRequestBodyReadError(c, source, err) {
				AbortWithRequestBodyReadFailure(c, source, err)
			}
			return
		}
		requestmodel.ResetRequestBody(c.Request, body)
		key, _ := GetAPIKeyFromContext(c)
		if key == nil || key.Group == nil {
			AbortWithError(c, http.StatusForbidden, "PLAYGROUND_GROUP_NOT_SUPPORTED", "Select a key bound to a text group")
			return
		}
		platform := key.Group.Platform
		if resolved, ok := service.ResolvedTargetPlatformFromContext(c.Request.Context()); ok {
			platform = resolved
		}
		models := requestmodel.FromBodyCandidates(c.FullPath(), c.GetHeader("Content-Type"), body)
		if pathModel := groupModelAllowlistModelFromParams(c); pathModel != "" {
			models = append(models, pathModel)
		}
		if mapped, ok := service.ResolvedUpstreamModelFromContext(c.Request.Context()); ok {
			models = append(models, mapped)
		}
		for _, name := range models {
			model := service.PlazaModel{Name: name, Platform: platform}
			if resolve != nil {
				model = resolve(c.Request.Context(), key.Group, platform, name)
			}
			if !service.IsPlaygroundTextModel(model) {
				AbortWithError(c, http.StatusForbidden, "PLAYGROUND_MODEL_NOT_SUPPORTED", "Only text models are supported")
				return
			}
		}
		// Some text models can initiate media generation using tools or output
		// modalities without changing the requested model name.
		if service.IsImageGenerationIntent(c.Request.URL.Path, "", body) || playgroundNonTextOutput(body) {
			AbortWithError(c, http.StatusForbidden, "PLAYGROUND_MODEL_NOT_SUPPORTED", "Only text output is supported")
			return
		}
		c.Next()
	}
}

func playgroundNonTextOutput(body []byte) bool {
	for _, path := range []string{"modalities", "generationConfig.responseModalities", "generation_config.response_modalities"} {
		for _, modality := range gjson.GetBytes(body, path).Array() {
			if kind := strings.ToLower(strings.TrimSpace(modality.String())); kind == "image" || kind == "audio" || kind == "video" {
				return true
			}
		}
	}
	return false
}

package middleware

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func playgroundSubject(c *gin.Context) {
	c.Set(string(ContextKeyUser), AuthSubject{UserID: 7, Concurrency: 5})
	c.Next()
}

func TestPlaygroundRequestIDAndExposedHeaders(t *testing.T) {
	g := gin.New()
	g.Use(func(c *gin.Context) {
		c.Writer.Header().Add("Access-Control-Expose-Headers", "Retry-After, x-client-request-id")
		c.Writer.Header().Add("Access-Control-Expose-Headers", "retry-after, X-Custom")
		c.Next()
	})
	g.POST("/", PlaygroundExposeHeaders(), PlaygroundRequestID(), func(c *gin.Context) {
		require.Empty(t, c.GetHeader(clientRequestIDHeader))
		require.Equal(t, c.Writer.Header().Get(clientRequestIDHeader), c.Request.Context().Value(ctxkey.ClientRequestID))
		c.Status(http.StatusNoContent)
	})
	spoof := uuid.NewString()
	var prior string
	for range 2 {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Header.Set(clientRequestIDHeader, spoof)
		r = r.WithContext(context.WithValue(r.Context(), ctxkey.ClientRequestID, spoof))
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		id := w.Header().Get(clientRequestIDHeader)
		require.NoError(t, uuid.Validate(id))
		require.NotEqual(t, spoof, id)
		require.NotEqual(t, prior, id)
		require.Equal(t, "retry-after, x-client-request-id, x-custom", strings.ToLower(w.Header().Get("Access-Control-Expose-Headers")))
		prior = id
	}
}

func TestPlaygroundBodyLimitsIncludingCompressedAndChunked(t *testing.T) {
	for _, tc := range []struct {
		name        string
		limit, size int64
		encoding    string
		chunked     bool
		budget      int64
		status      int
	}{
		{"exact limit", 0, 2 << 20, "", false, 32 << 20, 204},
		{"known oversized", 0, 2<<20 + 1, "", false, 32 << 20, 413},
		{"chunked oversized", 0, 2<<20 + 1, "", true, 32 << 20, 413},
		{"expanded oversized", 0, 2<<20 + 1, "gzip", false, 32 << 20, 413},
		{"global limit", 1024, 1025, "", true, 32 << 20, 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Gateway.MaxBodySize = tc.limit
			engine := gin.New()
			engine.POST("/", PlaygroundBodyLimit(cfg, httputil.NewBodyMemoryBudget(tc.budget), httputil.NewLargeRequestBodyGate(1024, 1, 0, 0)), func(c *gin.Context) {
				_, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
				if err != nil {
					if !RejectRequestBodyReadError(c, "playground-test", err) {
						AbortWithRequestBodyReadFailure(c, "playground-test", err)
					}
					return
				}
				c.Status(204)
			})
			body := bytes.Repeat([]byte{'x'}, int(tc.size))
			if tc.encoding == "gzip" {
				var zipped bytes.Buffer
				writer := gzip.NewWriter(&zipped)
				_, err := writer.Write(body)
				require.NoError(t, err)
				require.NoError(t, writer.Close())
				body = zipped.Bytes()
			}
			r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
			if tc.chunked {
				r.ContentLength = -1
			}
			r.Header.Set("Content-Encoding", tc.encoding)
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, r)
			require.Equal(t, tc.status, w.Code, w.Body.String())
		})
	}
}

func TestPlaygroundConcurrencyReleasesAndExpires(t *testing.T) {
	for _, useRedis := range []bool{false, true} {
		label := "local"
		if useRedis {
			label = "redis"
		}
		t.Run(label, func(t *testing.T) {
			var redisClient *redis.Client
			var mini *miniredis.Miniredis
			if useRedis {
				mini = miniredis.RunT(t)
				redisClient = redis.NewClient(&redis.Options{Addr: mini.Addr()})
				t.Cleanup(func() { _ = redisClient.Close() })
			}
			started, release, done := make(chan struct{}, 2), make(chan struct{}), make(chan int, 2)
			engine := func() *gin.Engine {
				g := gin.New()
				g.POST("/", playgroundSubject, PlaygroundConcurrencyGuard(redisClient, 2, 10*time.Minute), func(c *gin.Context) {
					if c.Query("hold") == "yes" {
						started <- struct{}{}
						<-release
					}
					c.Status(http.StatusNoContent)
				})
				return g
			}
			first, other := engine(), (*gin.Engine)(nil)
			if useRedis {
				other = engine() // Separate process-local lease table, same Redis.
			} else {
				other = first
			}
			makeRequest := func(g *gin.Engine, query string) int {
				w := httptest.NewRecorder()
				g.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/"+query, nil))
				return w.Code
			}
			for _, g := range []*gin.Engine{first, other} {
				go func() { done <- makeRequest(g, "?hold=yes") }()
			}
			for range 2 {
				select {
				case <-started:
				case <-time.After(2 * time.Second):
					close(release)
					t.Fatal("requests did not reach the handler")
				}
			}
			third := makeRequest(other, "")
			close(release)
			require.Equal(t, 429, third)
			for range 2 {
				require.Equal(t, 204, <-done)
			}
			require.Equal(t, 204, makeRequest(first, ""))
			if useRedis {
				const key = "playground:conc:user:7"
				ctx := context.Background()
				require.Zero(t, redisClient.ZCard(ctx, key).Val())
				require.NoError(t, redisClient.ZAdd(ctx, key, redis.Z{Member: "crashed-1", Score: 1}, redis.Z{Member: "crashed-2", Score: 2}).Err())
				require.Equal(t, 204, makeRequest(first, ""), "expired leases must not block acquisition")
				require.Zero(t, redisClient.ZCard(ctx, key).Val())
				mini.Close()
				require.Equal(t, 204, makeRequest(first, ""), "with Redis unavailable, fall back to local leases")
			}
		})
	}
	l := playgroundLocalLeases{users: make(map[int64]map[string]time.Time)}
	now := time.Now()
	require.True(t, l.acquire(1, "old", 1, time.Second, now))
	require.False(t, l.acquire(1, "new", 1, time.Second, now.Add(time.Millisecond)))
	require.True(t, l.acquire(1, "new", 1, time.Second, now.Add(time.Second)))
	l.release(1, "old")
	require.False(t, l.acquire(1, "newer", 1, time.Second, now.Add(time.Second)))
}

func TestPlaygroundRateLimitIndependentScope(t *testing.T) {
	mini := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	g := gin.New()
	g.POST("/", playgroundSubject, PlaygroundRateLimit(NewPanelRateLimiter(client, nil), 2, time.Minute), func(c *gin.Context) { c.Status(204) })
	for _, want := range []int{204, 204, 429} {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", nil))
		require.Equal(t, want, w.Code)
	}
	require.Contains(t, strings.Join(mini.Keys(), ","), "panel:playground:user:7")
	require.NotContains(t, strings.Join(mini.Keys(), ","), "panel:global:")
}

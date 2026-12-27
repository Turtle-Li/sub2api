package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestExtBridgePendingAndReadIsolation(t *testing.T) {
	const header = "X-Sub2-Ext-NonInfra-503"
	var writes atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(header) != "" {
			t.Error("trusted a client-supplied internal flag")
		}
		if r.Method == "GET" || r.Method == "HEAD" {
			w.WriteHeader(200)
			return
		}
		writes.Add(1)
		switch r.URL.Path {
		case "/pending":
			w.Header().Set(header, "1")
			w.Header().Set("Retry-After", "2")
		case "/truncated":
			w.Header().Set(header, "1")
			w.Header().Set("Content-Length", "1000")
		}
		w.WriteHeader(503)
		_, _ = io.WriteString(w, "pending")
	}))
	defer remote.Close()
	cfg := extBridgeTestConfig(remote.URL, "ext")
	cfg.Modules["rewards"] = cfg.Modules["echo"]
	proxy := NewExtBridgeProxy(cfg, nil, nil, nil)
	router := gin.New()
	router.Use(proxy.Middleware("rewards", false))
	request := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set(header, "1")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Empty(t, rec.Header().Get(header))
		return rec
	}
	for range 5 {
		w := request("POST", "/pending")
		require.Equal(t, 503, w.Code)
		require.Equal(t, "2", w.Header().Get("Retry-After"))
		require.Equal(t, "pending", w.Body.String())
	}
	require.Equal(t, "closed", proxy.Snapshot("rewards").CircuitState)
	request("POST", "/truncated")
	request("POST", "/unavailable")
	require.Equal(t, "open", proxy.Snapshot("rewards").CircuitState)
	require.Equal(t, 200, request("GET", "/overview").Code)
	require.Equal(t, 200, request("HEAD", "/overview").Code)
	require.Equal(t, 503, request("POST", "/pending").Code)
	require.EqualValues(t, 7, writes.Load())
	require.EqualValues(t, 2, proxy.Snapshot("rewards").RequestsTotal[200])
}

//go:build unit

package server

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newLargeBodyIngressServer() (*http.Server, func()) {
	cfg := &config.Config{
		Server:  config.ServerConfig{MaxRequestBodySize: 1 << 20, RequestBodyIdleTimeout: 10},
		Gateway: config.GatewayConfig{MaxBodySize: 1 << 20, RequestBodyReadTimeoutSeconds: 10, DownstreamWriteTimeoutSeconds: 10},
	}
	gate := httputil.NewLargeRequestBodyGate(32<<10, 1, 0, 0)
	limit := middleware.GatewayRequestBodyLimit(cfg.Gateway.MaxBodySize, cfg.Server.MaxRequestBodySize, httputil.NewBodyMemoryBudget(4<<20), gate)
	finish := make(chan struct{})
	router := gin.New()
	router.POST("/v1/responses", limit, func(c *gin.Context) {
		body, err := httputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			if !middleware.RejectRequestBodyReadError(c, "test.ingress", err) {
				middleware.AbortWithRequestBodyReadFailure(c, "test.ingress", err)
			}
			return
		}
		c.Header("X-Test-Peer", c.Request.RemoteAddr)
		if len(body) > 32<<10 {
			c.Header("Content-Type", "text/event-stream")
			_, _ = c.Writer.WriteString("data: start\n\n")
			c.Writer.Flush()
			select {
			case <-finish:
				_, _ = c.Writer.WriteString("data: finish\n\n")
			case <-c.Request.Context().Done():
			}
			return
		}
		c.String(http.StatusOK, "text passed")
	})
	return ProvideHTTPServer(cfg, router), sync.OnceFunc(func() { close(finish) })
}

func startLargeBodyIngressStream(t *testing.T, client *http.Client, url string) (*http.Response, *bufio.Reader) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(strings.Repeat("x", 64<<10)))
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	require.Equal(t, http.StatusOK, resp.StatusCode)
	reader := bufio.NewReader(resp.Body)
	first, err := reader.ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "data: start\n", first)
	return resp, reader
}

func TestLargeBodyIngressHTTP1RejectsBeforeReadingSlowUpload(t *testing.T) {
	server, finish := newLargeBodyIngressServer()
	addr, stop := serveIngressTestServer(t, server)
	defer stop()
	defer finish()
	client := &http.Client{Timeout: 5 * time.Second}
	stream, reader := startLargeBodyIngressStream(t, client, "http://"+addr+"/v1/responses")
	defer func() { _ = stream.Body.Close() }()

	for _, tc := range []struct {
		name, headers, prefix string
		status                int
	}{
		{name: "expect", headers: "Content-Length: 65536\r\nExpect: 100-continue\r\n", status: http.StatusServiceUnavailable},
		{name: "slow body without expect", headers: "Content-Length: 65536\r\n", prefix: "x", status: http.StatusServiceUnavailable},
		{name: "slow chunked", headers: "Transfer-Encoding: chunked\r\n", prefix: "8001\r\n" + strings.Repeat("x", (32<<10)+1) + "\r\n", status: http.StatusServiceUnavailable},
		{name: "size cap before busy", headers: "Content-Length: 1048577\r\nExpect: 100-continue\r\n", status: http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := net.DialTimeout("tcp", addr, time.Second)
			require.NoError(t, err)
			defer func() { _ = conn.Close() }()
			require.NoError(t, conn.SetDeadline(time.Now().Add(2*time.Second)))
			_, err = io.WriteString(conn, "POST /v1/responses HTTP/1.1\r\nHost: ingress\r\n"+tc.headers+"\r\n"+tc.prefix)
			require.NoError(t, err)
			// No more request bytes are sent. The first response must be final,
			// arrive promptly, and not wait for the body or send 100 Continue.
			resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			require.Equal(t, tc.status, resp.StatusCode)
			if tc.status == http.StatusServiceUnavailable {
				require.NotEmpty(t, resp.Header.Get("Retry-After"))
				require.True(t, resp.Close)
				body, err := io.ReadAll(resp.Body)
				require.NoError(t, err)
				require.Contains(t, string(body), "large_request_body_busy")
			}
		})
	}
	finish()
	rest, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Contains(t, string(rest), "data: finish")
}

func TestLargeBodyIngressCanceledUploadReleasesSlot(t *testing.T) {
	server, finish := newLargeBodyIngressServer()
	addr, stop := serveIngressTestServer(t, server)
	defer stop()
	defer finish()
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	require.NoError(t, conn.SetDeadline(time.Now().Add(4*time.Second)))
	_, err = io.WriteString(conn, "POST /v1/responses HTTP/1.1\r\nHost: ingress\r\nContent-Length: 65536\r\nExpect: 100-continue\r\n\r\n")
	require.NoError(t, err)
	ready, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	defer func() { _ = ready.Body.Close() }()
	// The server calls Read only after admission, so 100 means the slot is held.
	require.Equal(t, http.StatusContinue, ready.StatusCode)
	_, err = io.WriteString(conn, "partial upload")
	require.NoError(t, err)

	client := &http.Client{Timeout: 2 * time.Second}
	url := "http://" + addr + "/v1/responses"
	t.Cleanup(client.CloseIdleConnections)
	post := func(body string) (int, string, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(body))
		if err != nil {
			return 0, "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data), err
	}
	large := strings.Repeat("x", 64<<10)
	status, _, err := post(large)
	require.NoError(t, err)
	require.Equal(t, http.StatusServiceUnavailable, status)
	status, body, err := post("small")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "text passed", body)

	require.NoError(t, conn.Close())
	finish()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		status, body, err := post(large)
		require.NoError(c, err)
		require.Equal(c, http.StatusOK, status)
		require.Contains(c, body, "data: finish")
	}, 3*time.Second, 30*time.Millisecond)
}

func TestLargeBodyIngressHTTP2DoesNotCloseSiblingStreams(t *testing.T) {
	server, finish := newLargeBodyIngressServer()
	tlsServer := httptest.NewUnstartedServer(server.Handler)
	tlsServer.EnableHTTP2 = true
	tlsServer.StartTLS()
	defer tlsServer.Close()
	defer finish()
	client := tlsServer.Client()
	client.Timeout = 5 * time.Second
	url := tlsServer.URL + "/v1/responses"
	stream, reader := startLargeBodyIngressStream(t, client, url)
	defer func() { _ = stream.Body.Close() }()
	require.Equal(t, 2, stream.ProtoMajor)

	pipe, writer := io.Pipe()
	defer func() { _ = writer.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, pipe)
	require.NoError(t, err)
	req.ContentLength = 64 << 10
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, 2, resp.ProtoMajor)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	require.Empty(t, resp.Header.Get("Connection"))
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(data), "large_request_body_busy")
	// End the client's abandoned upload before making the next small request.
	require.NoError(t, writer.Close())

	small, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader("small text"))
	require.NoError(t, err)
	sibling, err := client.Do(small)
	require.NoError(t, err)
	defer func() { _ = sibling.Body.Close() }()
	require.Equal(t, http.StatusOK, sibling.StatusCode)
	require.Equal(t, stream.Header.Get("X-Test-Peer"), sibling.Header.Get("X-Test-Peer"))
	smallBody, err := io.ReadAll(sibling.Body)
	require.NoError(t, err)
	require.Equal(t, "text passed", string(smallBody))
	finish()
	rest, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Contains(t, string(rest), "data: finish")
}

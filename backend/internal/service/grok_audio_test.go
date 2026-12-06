package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

func TestBuildGrokVoiceURL_UsesAPIDefaultForCLIProxyBase(t *testing.T) {
	account := &Account{
		Platform: PlatformGrok,
		Type:     AccountTypeOAuth,
		Credentials: map[string]any{
			"base_url": xai.DefaultCLIBaseURL,
		},
	}
	url, err := buildGrokVoiceURL(account, nil, "tts")
	require.NoError(t, err)
	require.Equal(t, xai.DefaultBaseURL+"/tts", url)

	url, err = buildGrokVoiceURL(account, nil, "realtime")
	require.NoError(t, err)
	require.Equal(t, xai.DefaultBaseURL+"/realtime", url)
}

func TestBuildGrokVoiceURL_EmptyBaseFallsBackToAPI(t *testing.T) {
	account := &Account{
		Platform:    PlatformGrok,
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{},
	}
	url, err := buildGrokVoiceURL(account, nil, "stt")
	require.NoError(t, err)
	require.Equal(t, xai.DefaultBaseURL+"/stt", url)
}

func TestBuildGrokVoiceURL_RequiresEndpoint(t *testing.T) {
	account := &Account{Platform: PlatformGrok, Type: AccountTypeOAuth}
	_, err := buildGrokVoiceURL(account, nil, "  ")
	require.Error(t, err)
}

func TestBuildGrokVoiceURL_EncodesCustomVoicePathSegments(t *testing.T) {
	account := &Account{Platform: PlatformGrok, Type: AccountTypeOAuth}
	got, err := buildGrokVoiceURL(account, nil, "custom-voices/nlbqfwie/audio")
	require.NoError(t, err)
	require.Equal(t, xai.DefaultBaseURL+"/custom-voices/nlbqfwie/audio", got)

	_, err = buildGrokVoiceURL(account, nil, "custom-voices/../audio")
	require.Error(t, err)
}

func TestForwardGrokVoice_RejectsNonGrok(t *testing.T) {
	svc := &OpenAIGatewayService{}
	_, err := svc.ForwardGrokVoice(context.Background(), nil, &Account{Platform: PlatformOpenAI}, "tts", []byte(`{}`), "application/json")
	require.Error(t, err)
	require.Contains(t, err.Error(), "not supported")
}

func TestAwaitGrokRealtimeAudioObservedReadsFlagAfterRelayExits(t *testing.T) {
	errCh := make(chan error, 1)
	var observed atomic.Bool
	go func() {
		observed.Store(true)
		errCh <- io.EOF
	}()
	got, err := awaitGrokRealtimeAudioObserved(errCh, &observed)
	require.ErrorIs(t, err, io.EOF)
	require.True(t, got, "audioObserved must be read after the relay returns, not before <-errCh")
}

func TestGrokRealtimeEventHasAudio(t *testing.T) {
	require.False(t, grokRealtimeEventHasAudio([]byte(`{"type":"session.created"}`)))
	require.False(t, grokRealtimeEventHasAudio([]byte(`{"type":"response.audio_transcript.delta","delta":"hi"}`)))
	require.False(t, grokRealtimeEventHasAudio([]byte(`{"type":"response.audio.delta","delta":""}`)))
	require.True(t, grokRealtimeEventHasAudio([]byte(`{"type":"response.audio.delta","delta":"abc"}`)))
	require.True(t, grokRealtimeEventHasAudio([]byte(`{"type":"response.output_audio.delta","audio":"abc"}`)))
}

func TestForwardGrokVoice_RejectsUnknownEndpoint(t *testing.T) {
	svc := &OpenAIGatewayService{}
	_, err := svc.ForwardGrokVoice(context.Background(), nil, &Account{Platform: PlatformGrok}, "unknown", []byte(`{}`), "application/json")
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported")
}

type fakeGrokRealtimeConn struct {
	mu           sync.Mutex
	closed       bool
	closeCh      chan struct{}
	firstMsg     []byte
	firstSent    bool
	firstReadHit chan struct{}
	releaseRead  chan struct{}
	readErr      error
}

func (f *fakeGrokRealtimeConn) WriteJSON(context.Context, any) error { return nil }
func (f *fakeGrokRealtimeConn) Ping(context.Context) error           { return nil }
func (f *fakeGrokRealtimeConn) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.closeCh)
	}
	return nil
}
func (f *fakeGrokRealtimeConn) ReadMessage(ctx context.Context) ([]byte, error) {
	f.mu.Lock()
	if f.readErr != nil {
		err := f.readErr
		f.mu.Unlock()
		return nil, err
	}
	if !f.firstSent {
		f.firstSent = true
		msg := f.firstMsg
		f.mu.Unlock()
		if f.firstReadHit != nil {
			close(f.firstReadHit)
		}
		if f.releaseRead != nil {
			<-f.releaseRead
		}
		return msg, nil
	}
	f.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.closeCh:
		return nil, net.ErrClosed
	}
}

func TestProxyGrokRealtimeConn_WaitsForSiblingRelayBeforeSamplingFirstAudioOnShutdown(t *testing.T) {
	// Deterministic unit verification of awaitGrokRealtimeAudioObserved waiting for sibling relay.
	t.Run("await waits for sibling goroutine to mark audioObserved before returning", func(t *testing.T) {
		errCh := make(chan error, 2)
		var observed atomic.Bool
		var wg sync.WaitGroup
		wg.Add(1)
		siblingRelease := make(chan struct{})
		go func() {
			defer wg.Done()
			<-siblingRelease
			observed.Store(true)
		}()
		// First error arrives BEFORE sibling sets observed=true.
		errCh <- net.ErrClosed
		got, err := awaitGrokRealtimeAudioObserved(errCh, &observed, func() {
			close(siblingRelease)
		}, wg.Wait)
		require.ErrorIs(t, err, net.ErrClosed)
		require.True(t, got, "H-3: must wait for sibling goroutine exit before reading audioObserved")
	})

	// Real ProxyGrokRealtimeConnWithDuration interleaving: upstream delivers first audio packet right as
	// shutdown aborts the client WebSocket first, and teardown/sibling takes 120ms to exit.
	// ProxyGrokRealtimeConnWithDuration must:
	//   - H-3: still observe audio=true after waiting for sibling relay exit;
	//   - R5-M1: freeze billable serviceDuration at relay stop (excluding the 120ms close wait).
	t.Run("real ProxyGrokRealtimeConnWithDuration captures first audio and excludes teardown latency from billable duration", func(t *testing.T) {
		upstreamConn := &fakeGrokRealtimeConn{
			closeCh:      make(chan struct{}),
			firstMsg:     []byte(`{"type":"response.output_audio.delta","delta":"AAAA"}`),
			firstReadHit: make(chan struct{}),
			releaseRead:  make(chan struct{}),
		}
		type proxyRes struct {
			audio    bool
			duration time.Duration
			err      error
		}
		resCh := make(chan proxyRes, 1)
		serverReady := make(chan *coderws.Conn, 1)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			serverReady <- conn
			svc := &OpenAIGatewayService{}
			audio, dur, proxyErr := svc.ProxyGrokRealtimeConnWithDuration(r.Context(), nil, conn, &GrokRealtimeUpstream{conn: upstreamConn})
			resCh <- proxyRes{audio: audio, duration: dur, err: proxyErr}
		}))
		defer srv.Close()

		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
		client, _, err := coderws.Dial(context.Background(), wsURL, nil)
		require.NoError(t, err)
		defer func() { _ = client.CloseNow() }()

		serverConn := <-serverReady
		// Wait until upstream relay has started reading the first audio frame, then force-close
		// the client socket FIRST so client->upstream wins errCh; hold sibling teardown for 120ms.
		<-upstreamConn.firstReadHit
		_ = serverConn.CloseNow()
		time.Sleep(120 * time.Millisecond)
		close(upstreamConn.releaseRead)

		res := <-resCh
		require.Error(t, res.err)
		require.True(t, res.audio, "H-3: first audio packet read concurrently with shutdown must still be observed for billing")
		require.Less(t, res.duration, 90*time.Millisecond,
			"R5-M1: billable serviceDuration (%v) must freeze at relay stop and exclude 120ms teardown wait", res.duration)
	})

	// H-1: GrokRealtimeUpstream.CloseNow() over a real coderOpenAIWSClientConn against a silent
	// upstream server that never echoes a Close frame must return immediately (< 300ms, never 5s).
	t.Run("GrokRealtimeUpstream.CloseNow disconnects silent upstream immediately without 5s Close handshake", func(t *testing.T) {
		serverHold := make(chan struct{})
		defer close(serverHold)
		upstreamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := coderws.Accept(w, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = c.CloseNow() }()
			// Never read from c so coder/websocket never echoes Close frames.
			<-serverHold
		}))
		defer upstreamSrv.Close()

		rawConn, _, err := coderws.Dial(context.Background(), "ws"+strings.TrimPrefix(upstreamSrv.URL, "http"), nil)
		require.NoError(t, err)
		up := &GrokRealtimeUpstream{conn: &coderOpenAIWSClientConn{conn: rawConn}}

		start := time.Now()
		require.NoError(t, up.CloseNow())
		require.Less(t, time.Since(start), 300*time.Millisecond, "H-1: CloseNow must bypass 5s Close handshake on silent upstream")
	})

	// Low regression check: on a normal (non-shutdown) unexpected upstream error,
	// ProxyGrokRealtimeConnWithDuration still sends 1011 StatusInternalError to the client.
	t.Run("non-shutdown unexpected upstream error preserves 1011 StatusInternalError close frame to client", func(t *testing.T) {
		upstreamConn := &fakeGrokRealtimeConn{
			closeCh: make(chan struct{}),
			readErr: errors.New("unexpected upstream crash"),
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			svc := &OpenAIGatewayService{}
			_, _, _ = svc.ProxyGrokRealtimeConnWithDuration(r.Context(), nil, conn, &GrokRealtimeUpstream{conn: upstreamConn})
		}))
		defer srv.Close()

		client, _, err := coderws.Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		require.NoError(t, err)
		defer func() { _ = client.CloseNow() }()

		readCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _, readErr := client.Read(readCtx)
		require.Error(t, readErr)
		require.Equal(t, coderws.StatusInternalError, coderws.CloseStatus(readErr),
			"non-shutdown unexpected upstream error should deliver 1011 StatusInternalError close frame")
	})

	// R7-L1: explicit upstream 1011 CloseError during non-shutdown must also be forwarded
	// as 1011 StatusInternalError to the client instead of being swallowed by CloseNow().
	t.Run("non-shutdown explicit upstream 1011 CloseError forwards 1011 StatusInternalError to client", func(t *testing.T) {
		upstreamConn := &fakeGrokRealtimeConn{
			closeCh: make(chan struct{}),
			readErr: coderws.CloseError{Code: coderws.StatusInternalError, Reason: "upstream internal error"},
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			svc := &OpenAIGatewayService{}
			_, _, _ = svc.ProxyGrokRealtimeConnWithDuration(r.Context(), nil, conn, &GrokRealtimeUpstream{conn: upstreamConn})
		}))
		defer srv.Close()

		client, _, err := coderws.Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		require.NoError(t, err)
		defer func() { _ = client.CloseNow() }()

		readCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _, readErr := client.Read(readCtx)
		require.Error(t, readErr)
		require.Equal(t, coderws.StatusInternalError, coderws.CloseStatus(readErr),
			"R7-L1: explicit upstream 1011 CloseError must forward 1011 close frame to client")
	})
}

package service

import (
	"context"
	"errors"
	"time"

	coderws "github.com/coder/websocket"
)

type openAIWSClientReadResult struct {
	messageType coderws.MessageType
	payload     []byte
}

// ReadOpenAIWSClientMessage is the direct-caller compatibility entry point.
// Production ingress creates and owns the session immediately after Accept.
func ReadOpenAIWSClientMessage(
	controlCtx context.Context,
	conn *coderws.Conn,
	timeout time.Duration,
	timeoutStatus coderws.StatusCode,
	timeoutReason string,
) (coderws.MessageType, []byte, error) {
	if conn == nil {
		return 0, nil, errors.New("openai websocket client connection is nil")
	}
	return NewOpenAIWSClientSession(conn, nil, 0).ReadMessage(controlCtx, timeout, timeoutStatus, timeoutReason)
}

func (s *OpenAIWSClientSession) ReadMessage(ctx context.Context, timeout time.Duration, status coderws.StatusCode, reason string) (coderws.MessageType, []byte, error) {
	return s.readMessage(ctx, timeout, status, reason, nil, nil)
}

// readMessage's idle timeout can be armed by completion of a passthrough turn
// without interrupting the resident reader or losing its queued frames.
func (s *OpenAIWSClientSession) readMessage(
	controlCtx context.Context,
	timeout time.Duration,
	timeoutStatus coderws.StatusCode,
	timeoutReason string,
	timeoutStart <-chan struct{},
	timeoutActive func() bool,
) (coderws.MessageType, []byte, error) {
	if controlCtx == nil {
		controlCtx = context.Background()
	}
	mt, payload, err := s.nextWithTimeout(controlCtx, timeout, timeoutStart, timeoutActive)
	if err == nil {
		return mt, payload, nil
	}
	if cause := context.Cause(controlCtx); cause != nil {
		return 0, nil, s.CloseForControl(cause)
	}
	if errors.Is(err, context.DeadlineExceeded) && s.PeerErr() == nil {
		_ = s.Close(timeoutStatus, timeoutReason)
		return 0, nil, NewOpenAIWSClientCloseError(timeoutStatus, timeoutReason, err)
	}
	return 0, nil, err
}

func (s *OpenAIWSClientSession) nextWithTimeout(ctx context.Context, timeout time.Duration, timeoutStart <-chan struct{}, timeoutActive func() bool) (coderws.MessageType, []byte, error) {
	var timer *time.Timer
	startTimeout := func() <-chan time.Time {
		if timeout <= 0 || (timeoutActive != nil && !timeoutActive()) {
			return nil
		}
		if timer == nil {
			timer = time.NewTimer(timeout)
		} else {
			timer.Reset(timeout)
		}
		return timer.C
	}
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	return s.next(ctx, startTimeout(), timeoutStart, startTimeout)
}

// CloseForControl chooses the single bounded close for lease loss, session
// replacement, or shutdown after the forwarding owner has stopped upstream.
func (s *OpenAIWSClientSession) CloseForControl(cause error) error {
	status, reason := coderws.StatusGoingAway, "websocket request canceled"
	switch {
	case errors.Is(cause, ErrOpenAIWSServerShuttingDown):
		s.CloseAndJoin()
		return NewOpenAIWSClientCloseError(status, "server shutting down", cause)
	case errors.Is(cause, ErrOpenAIWSIngressLeaseLost):
		status, reason = coderws.StatusTryAgainLater, "websocket ingress capacity lease lost; please reconnect"
	case IsOpenAIWSSessionPreemptedError(cause):
		status, reason = coderws.StatusTryAgainLater, openAIWSSessionPreemptedCloseReason
	}
	_ = s.Close(status, reason)
	return NewOpenAIWSClientCloseError(status, reason, cause)
}

// ErrOpenAIWSServerShuttingDown bypasses the WebSocket close handshake.
var ErrOpenAIWSServerShuttingDown = errors.New("gateway server shutting down")

package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	coderws "github.com/coder/websocket"
	"github.com/google/uuid"
)

// ErrPaidFallbackSendBlocked marks local pre-send admission rejections (such as
// policy kill-switch or audit persistence failure) so transport error handlers
// do not penalize the reserve account as an upstream network failure.
var ErrPaidFallbackSendBlocked = errors.New("paid fallback send blocked")

type paidFallbackPublicModelKey struct{}
type paidFallbackModelSendKey struct{}
type paidFallbackUpstreamModelKey struct{}
type paidFallbackBridgeTurnKey struct{}

func WithPaidFallbackPublicModel(ctx context.Context, model string) context.Context {
	return context.WithValue(ctx, paidFallbackPublicModelKey{}, strings.TrimSpace(model))
}

func WithPaidFallbackModelSend(ctx context.Context) context.Context {
	return context.WithValue(ctx, paidFallbackModelSendKey{}, true)
}

func WithPaidFallbackBridgeTurn(ctx context.Context, model string, turn int) context.Context {
	return context.WithValue(WithPaidFallbackPublicModel(ctx, model), paidFallbackBridgeTurnKey{}, turn)
}

func BeginPaidFallbackHTTPAttempt(ctx context.Context, accountID int64) (func(int, error), error) {
	marked, _ := ctx.Value(paidFallbackModelSendKey{}).(bool)
	if !marked {
		if permit, _ := ctx.Value(paidFallbackPermitKey{}).(*paidFallbackPermit); permit != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if accountID != permit.accountID {
				return nil, fmt.Errorf("%w: paid fallback send account mismatch", ErrPaidFallbackSendBlocked)
			}
			if !permit.settings.paidFallbackAllowed(WithPaidFallbackAPIKey(ctx, permit.apiKeyID), &permit.groupID) {
				return nil, fmt.Errorf("%w: paid fallback admission revoked", ErrPaidFallbackSendBlocked)
			}
		}
		return func(int, error) {}, nil
	}
	transport, turn := "http", 0
	if value, ok := ctx.Value(paidFallbackBridgeTurnKey{}).(int); ok {
		transport, turn = "ws_http_bridge", value
	}
	model, _ := ctx.Value(paidFallbackPublicModelKey{}).(string)
	upstream, _ := ctx.Value(paidFallbackUpstreamModelKey{}).(string)
	return beginPaidFallbackSend(ctx, accountID, turn, model, upstream, transport)
}

func BeginPaidFallbackWSSend(ctx context.Context, accountID int64, turn int, publicModel, upstreamModel, transport string) (func(int, error), error) {
	return beginPaidFallbackSend(ctx, accountID, turn, publicModel, upstreamModel, transport)
}

// ErrPaidFallbackAbortedBeforeSend signals to the attempt finisher that an
// admitted paid-fallback attempt was cancelled before any upstream request was
// dispatched, so it must be audited as "not_sent" rather than "unknown".
var ErrPaidFallbackAbortedBeforeSend = errors.New("paid fallback attempt aborted before send")

func beginPaidFallbackSend(ctx context.Context, accountID int64, turn int, publicModel, upstreamModel, transport string) (func(int, error), error) {
	permit, _ := ctx.Value(paidFallbackPermitKey{}).(*paidFallbackPermit)
	if permit == nil {
		return func(int, error) {}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := NonStreamDisconnectBeforeAttemptErr(ctx); err != nil {
		return nil, err
	}
	if permit.accountID != accountID {
		return nil, fmt.Errorf("%w: paid fallback send account mismatch", ErrPaidFallbackSendBlocked)
	}
	if !permit.settings.paidFallbackAllowed(WithPaidFallbackAPIKey(ctx, permit.apiKeyID), &permit.groupID) {
		return nil, fmt.Errorf("%w: paid fallback admission revoked", ErrPaidFallbackSendBlocked)
	}
	store := permit.settings.paidFallbackOpsStore
	if store == nil {
		return nil, fmt.Errorf("%w: paid fallback audit store unavailable", ErrPaidFallbackSendBlocked)
	}
	publicModel = strings.TrimSpace(publicModel)
	if publicModel == "" {
		return nil, fmt.Errorf("%w: paid fallback public model missing", ErrPaidFallbackSendBlocked)
	}
	if !paidFallbackStillRequired(ctx, permit, turn, publicModel) {
		return nil, paidFallbackRestartError(transport)
	}
	inbound, _ := ctx.Value(ctxkey.ClientRequestID).(string)
	if inbound == "" {
		inbound = uuid.NewString()
	}
	id := uuid.NewString()
	forwardModel := permit.forwardModel()
	if transport != "http" {
		forwardModel = ""
	}
	writeCtx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	err := store.StartAttempt(writeCtx, PaidFallbackAttempt{ID: id, InboundRequestID: inbound, APIKeyID: permit.apiKeyID, AccountID: accountID, GroupID: permit.groupID, PublicModel: publicModel, ForwardModel: forwardModel, UpstreamModel: upstreamModel, Transport: transport, Turn: turn})
	cancel()
	if err != nil {
		finishUnsentPaidFallbackAttempt(store, id)
		return nil, fmt.Errorf("%w: paid fallback attempt could not be persisted", ErrPaidFallbackSendBlocked)
	}
	if err := ctx.Err(); err != nil {
		finishUnsentPaidFallbackAttempt(store, id)
		return nil, err
	}
	if err := NonStreamDisconnectBeforeAttemptErr(ctx); err != nil {
		finishUnsentPaidFallbackAttempt(store, id)
		return nil, err
	}
	if !permit.settings.paidFallbackAllowed(WithPaidFallbackAPIKey(ctx, permit.apiKeyID), &permit.groupID) {
		finishUnsentPaidFallbackAttempt(store, id)
		return nil, fmt.Errorf("%w: paid fallback admission revoked", ErrPaidFallbackSendBlocked)
	}
	// StartAttempt may have blocked behind a DB write. Never reuse the
	// pre-audit candidate set or authorize a send after ordinary recovery.
	if !paidFallbackStillRequired(ctx, permit, turn, publicModel) {
		finishUnsentPaidFallbackAttempt(store, id)
		return nil, paidFallbackRestartError(transport)
	}
	if err := NonStreamDisconnectBeforeAttemptErr(ctx); err != nil {
		finishUnsentPaidFallbackAttempt(store, id)
		return nil, err
	}
	slog.WarnContext(ctx, "paid_fallback_upstream_attempt", "group_id", permit.groupID, "api_key_id", permit.apiKeyID, "account_id", accountID, "attempt_id", id, "transport", transport, "cost_known", false)
	var once sync.Once
	return func(status int, sendErr error) {
		once.Do(func() {
			if errors.Is(sendErr, ErrPaidFallbackAbortedBeforeSend) {
				finishUnsentPaidFallbackAttempt(store, id)
				return
			}
			slog.WarnContext(ctx, "paid_fallback_upstream_result", "group_id", permit.groupID, "account_id", accountID, "attempt_id", id, "status", status, "transport_failed", sendErr != nil, "cost_known", false)
			outcome := "http_headers"
			if strings.HasPrefix(transport, "ws_") && transport != "ws_http_bridge" {
				outcome = "ws_frame_written"
			}
			if sendErr != nil {
				outcome = "unknown"
			}
			go func() {
				resultCtx, resultCancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer resultCancel()
				if err := store.FinishAttempt(resultCtx, id, outcome, status); err != nil {
					slog.Warn("paid_fallback_result_write_failed", "attempt_id", id)
				}
			}()
		})
	}, nil
}

func paidFallbackRestartError(transport string) error {
	if strings.HasPrefix(transport, "ws_") {
		return NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, "paid fallback is no longer eligible; reconnect with full conversation history", ErrPaidFallbackRestartRequired)
	}
	return ErrPaidFallbackRestartRequired
}

func paidFallbackStillRequired(ctx context.Context, permit *paidFallbackPermit, turn int, publicModel string) bool {
	if permit.claudeGateway != nil {
		return permit.claudeGateway.ordinaryClaudePoolUnavailableForPaidFallback(ctx, permit.claudeRequest)
	}
	if permit.gateway == nil {
		return false
	}
	req := permit.request
	if turn > 1 {
		req.ExcludedIDs = nil
		model := publicModel
		if resolved, ok := ResolvedUpstreamModelFromContext(ctx); ok {
			model = resolved
		}
		mapping, _ := permit.gateway.ResolveChannelMappingAndRestrict(ctx, req.GroupID, model)
		req.RequestedModel = mapping.MappedModel
	}
	return permit.gateway.ordinaryPoolUnavailableForPaidFallback(ctx, req)
}

func finishUnsentPaidFallbackAttempt(store PaidFallbackOpsStore, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()
	if err := store.FinishAttempt(ctx, id, "not_sent", 0); err != nil {
		slog.Warn("paid_fallback_unsent_write_failed", "attempt_id", id)
	}
}

func RecordPaidFallbackWSAdmission(ctx context.Context, accountID int64, turn int) {
	permit, _ := ctx.Value(paidFallbackPermitKey{}).(*paidFallbackPermit)
	if permit != nil && permit.accountID == accountID {
		slog.WarnContext(ctx, "paid_fallback_websocket_turn_admitted", "group_id", permit.groupID, "account_id", accountID, "turn", turn, "cost_known", false)
	}
}

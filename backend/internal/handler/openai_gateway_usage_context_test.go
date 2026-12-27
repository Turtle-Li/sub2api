package handler

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUsageRecordContextPreservesCLIBillingDecision(t *testing.T) {
	teamID := int64(23)
	decision := service.CLITeamBillingDecision{
		ActorUserID: 7, BillingUserID: 42, TeamID: &teamID, HoldRef: "hold-1", HoldAmount: 1.5,
	}
	parent, cancel := context.WithCancel(service.WithCLIBillingDecision(t.Context(), decision))
	cancel()
	detached := usageRecordContext(parent, nil)
	billCtx := usageRecordContext(detached, t.Context())
	require.NoError(t, billCtx.Err())
	got, ok := service.CLIBillingDecisionFromContext(billCtx)
	require.True(t, ok)
	require.Equal(t, decision, got)
	_, ok = service.CLIBillingDecisionFromContext(usageRecordContext(t.Context(), nil))
	require.False(t, ok)
}

func TestSubmitUsageRecordTaskCopiesRequestContext(t *testing.T) {
	parent := context.WithValue(context.Background(), ctxkey.ClientRequestID, "client-request-123")
	parent = context.WithValue(parent, ctxkey.RequestID, "request-456")

	var gotClientRequestID string
	var gotRequestID string
	h := &GatewayHandler{}
	h.submitUsageRecordTask(parent, func(ctx context.Context) {
		gotClientRequestID, _ = ctx.Value(ctxkey.ClientRequestID).(string)
		gotRequestID, _ = ctx.Value(ctxkey.RequestID).(string)
	})

	require.Equal(t, "client-request-123", gotClientRequestID)
	require.Equal(t, "request-456", gotRequestID)
}

func TestOpenAISubmitUsageRecordTaskCopiesRequestContext(t *testing.T) {
	parent := context.WithValue(context.Background(), ctxkey.ClientRequestID, "openai-client-request-123")
	parent = context.WithValue(parent, ctxkey.RequestID, "openai-request-456")

	var gotClientRequestID string
	var gotRequestID string
	h := &OpenAIGatewayHandler{}
	h.submitUsageRecordTask(parent, func(ctx context.Context) {
		gotClientRequestID, _ = ctx.Value(ctxkey.ClientRequestID).(string)
		gotRequestID, _ = ctx.Value(ctxkey.RequestID).(string)
	})

	require.Equal(t, "openai-client-request-123", gotClientRequestID)
	require.Equal(t, "openai-request-456", gotRequestID)
}

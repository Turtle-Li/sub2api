package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type paidCandidateTestReader struct {
	paidFallbackAccountRepo
	calls int
	err   error
}

func (r *paidCandidateTestReader) ListOrdinaryPaidFallbackCandidatesByGroup(_ context.Context, gid int64) ([]Account, error) {
	r.calls++
	if gid != 7 {
		return nil, errors.New("wrong group")
	}
	return r.accounts[:1], r.err
}

type paidCandidateAudit struct {
	PaidFallbackOpsStore
	repo    *paidCandidateTestReader
	outcome string
}

func (s *paidCandidateAudit) StartAttempt(context.Context, PaidFallbackAttempt) error {
	s.repo.accounts[0].Status = StatusActive
	s.repo.accounts[0].Schedulable = true
	return nil
}
func (s *paidCandidateAudit) FinishAttempt(_ context.Context, _, outcome string, _ int) error {
	s.outcome = outcome
	return nil
}

func TestPaidFallbackCandidateReaderRechecksAfterStartAttempt(t *testing.T) {
	svc, ctx, _ := newPaidFallbackScheduler(t, PlatformOpenAI, false)
	base := paidFallbackTestAccountRepo(t, svc)
	group := int64(7)
	req := OpenAIAccountScheduleRequest{Platform: PlatformOpenAI, GroupID: &group, RequestedModel: "gpt-5.4"}
	base.accounts[0].Status = StatusError
	base.accounts[0].Schedulable = false
	require.True(t, svc.ordinaryPoolUnavailableForPaidFallback(ctx, req), "legacy repository")
	reader := &paidCandidateTestReader{paidFallbackAccountRepo: base}
	reader.listErr = errors.New("must not hydrate all accounts")
	svc.accountRepo = reader
	audit := &paidCandidateAudit{repo: reader}
	svc.settingService.paidFallbackOpsStore = audit
	permit := &paidFallbackPermit{gateway: svc, settings: svc.settingService, groupID: group, apiKeyID: 11, accountID: 2, request: req}
	ctx = context.WithValue(ctx, paidFallbackPermitKey{}, permit)
	finish, err := beginPaidFallbackSend(ctx, 2, 1, "gpt-5.4", "gpt-5.4", "http")
	require.ErrorIs(t, err, ErrPaidFallbackRestartRequired)
	require.Nil(t, finish)
	require.Equal(t, "not_sent", audit.outcome)
	require.Equal(t, 2, reader.calls)
	reader.err = errors.New("database unavailable")
	require.False(t, svc.ordinaryPoolUnavailableForPaidFallback(ctx, req))
	reader.err = nil
	reader.accounts[0].Platform = PlatformAnthropic
	reader.accounts[0].Status = StatusError
	claude := &GatewayService{accountRepo: reader}
	require.True(t, claude.ordinaryClaudePoolUnavailableForPaidFallback(t.Context(), claudePaidFallbackRequest{GroupID: &group, Platform: PlatformAnthropic}))
	require.Equal(t, 4, reader.calls)
}

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const WebVoiceEnrollOperation = "web:voice:enroll"

type CLIPaidKey struct {
	UserID                                   int64
	GrantID, Operation, KeyHash, RequestHash string
}

func (k CLIPaidKey) OperationID() string {
	owner := k.GrantID
	if k.Operation == WebVoiceEnrollOperation {
		owner = strconv.FormatInt(k.UserID, 10)
	}
	digest := sha256.Sum256([]byte(owner + ":" + k.Operation + ":" + k.KeyHash))
	return hex.EncodeToString(digest[:])
}

type CLIPaidReceipt struct {
	RequestHash, State, Resource string
	Code                         int
	Body                         json.RawMessage
}
type CLIPaidStore interface {
	ClaimCLI(context.Context, CLIPaidKey, string) (CLIPaidReceipt, bool, error)
	FinishCLI(context.Context, CLIPaidKey, CLIPaidReceipt) error
	ReconcileCLI(context.Context, CLIPaidKey, CLIPaidReceipt) (bool, error)
	CanFundCLI(context.Context, int64, float64, bool) (bool, error)
}

// CLIResourceStatusReader is optional. Only read local, owner-bound evidence;
// never poll a provider, enqueue work or change the resource while replaying.
type CLIResourceStatusReader interface {
	CLIResourceStatus(context.Context, CLIPaidKey, string) (status string, billingReview bool, err error)
}

func (s *CLIOAuthService) PaidStore() CLIPaidStore {
	if s == nil {
		return nil
	}
	store, _ := s.repo.(CLIPaidStore)
	return store
}

// CanDelegateStudioGroup is applied before choosing a winning model and again
// when binding the actual wallet. Web sharing alone is not delegation consent.
func CanDelegateStudioGroup(cfg *config.Config, kind string, u *User, g *Group) bool {
	return u != nil && g != nil && u.CanBindGroup(g.ID, g.IsExclusive) && eligibleStudioAgentChannel(cfg, kind, g)
}

func (s *OpenAIGatewayService) CLIVideoDirectory(ctx context.Context, store VideoStudioStore, user *User) ([]VideoStudioModel, error) {
	return s.videoStudioDirectory(ctx, store, user.ID, nil, user)
}

// Quote uses only the read portion of Submit. In particular it must never
// call billing, provider.Submit, moderation, reference upload or the queue.
func (s *BatchImagePublicService) CLIImageQuote(ctx context.Context, owner BatchImageOwner, req BatchImageSubmitRequest) (*BatchImagePricingSnapshot, int, error) {
	if !s.enabled() {
		return nil, 0, ErrBatchImageDisabled
	}
	q, err := s.validateSubmitRequest(req)
	if err != nil {
		return nil, 0, err
	}
	if err = s.ensureBatchImageOwnerGroup(ctx, owner, q.Model); err != nil {
		return nil, 0, err
	}
	if q.ParentBatchID != "" {
		if _, err = s.Repo.GetBatchImageJobByBatchIDForOwner(ctx, owner.UserID, owner.APIKeyID, q.ParentBatchID); err != nil {
			return nil, 0, err
		}
	}
	p, a, err := s.selectProviderAndAccountForRequest(ctx, owner, q.Provider, q.Model, batchImageRequestHasReferences(q))
	if err != nil {
		return nil, 0, err
	}
	price, err := s.resolvePricingSnapshot(ctx, owner, q, p.Name(), a)
	return price, len(q.Items), err
}

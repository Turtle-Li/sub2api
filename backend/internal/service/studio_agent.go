package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	StudioAgentMaxChannels = 12
	// Not a wire credential, including on older servers: HTTP headers cannot contain LF.
	StudioAgentLedgerPrefix = "studio-ledger:\n"
	StudioAgentRetired      = "studio_retired"
)

var (
	ErrStudioAgentInvalid     = infraerrors.Unauthorized("STUDIO_AGENT_INVALID", "Invalid or revoked media key")
	ErrStudioAgentChannels    = infraerrors.BadRequest("STUDIO_AGENT_CHANNELS", "Select 1 to 12 distinct authorized media channels")
	ErrStudioAgentExists      = infraerrors.Conflict("STUDIO_AGENT_EXISTS", "An active key already exists for this media type")
	ErrStudioAgentUnavailable = infraerrors.ServiceUnavailable("STUDIO_AGENT_UNAVAILABLE", "Media key service unavailable")
)

type StudioAgentChannel struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Recommended bool   `json:"recommended,omitempty"`
}
type StudioAgentKey struct {
	ID       int64                `json:"id"`
	UserID   int64                `json:"-"`
	Channels []StudioAgentChannel `json:"channels"`
}

// StudioAgentCharge is a recorded ledger total, never a quote or wallet balance.
type StudioAgentCharge struct {
	Model         string  `json:"model"`
	Currency      string  `json:"currency"`
	Requests      int64   `json:"requests"`
	ChargedAmount float64 `json:"charged_amount"`
}
type StudioAgentStore interface {
	ActiveStudioAgentKey(context.Context, int64, string) (*StudioAgentKey, error)
	CreateStudioAgentKey(context.Context, int64, string, string, []StudioAgentChannel, int) (int64, error)
	RevokeStudioAgentKey(context.Context, int64, string, int64) error
	FindStudioAgentKey(context.Context, string, string) (*StudioAgentKey, error)
	StudioAgentBinding(context.Context, string, string, int64) (int64, int64, error)
	StudioAgentCharges(context.Context, int64, int64, int64) ([]StudioAgentCharge, error)
}

func (s *APIKeyService) StudioAgentCharges(ctx context.Context, key *APIKey) ([]StudioAgentCharge, error) {
	if key == nil || key.UserID <= 0 || key.ID <= 0 || key.GroupID == nil || *key.GroupID <= 0 {
		return nil, ErrStudioAgentInvalid
	}
	r, err := s.studioAgentStore()
	if err != nil {
		return nil, err
	}
	return r.StudioAgentCharges(ctx, key.UserID, key.ID, *key.GroupID)
}

func (s *APIKeyService) studioAgentStore() (StudioAgentStore, error) {
	if s != nil {
		if r, ok := s.apiKeyRepo.(StudioAgentStore); ok {
			return r, nil
		}
	}
	return nil, ErrStudioAgentUnavailable
}
func StudioAgentKind(kind string) bool       { return kind == "image" || kind == "video" }
func IsStudioAgentLedgerKey(key string) bool { return strings.HasPrefix(key, StudioAgentLedgerPrefix) }
func studioAgentDigest(kind, raw string) (string, error) {
	prefix := "stm1." + kind + "."
	if !StudioAgentKind(kind) || len(raw) != len(prefix)+64 || !strings.HasPrefix(raw, prefix) {
		return "", ErrStudioAgentInvalid
	}
	if _, err := hex.DecodeString(raw[len(prefix):]); err != nil {
		return "", ErrStudioAgentInvalid
	}
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:]), nil
}
func eligibleStudioAgentChannel(cfg *config.Config, kind string, g *Group) bool {
	if g == nil || g.ID <= 0 || !g.IsActive() || g.IsSubscriptionType() {
		return false
	}
	switch kind {
	case "image":
		return g.AllowBatchImageGeneration && (g.Platform == PlatformOpenAI || g.Platform == PlatformGemini)
	case "video":
		if cfg == nil || !cfg.Gateway.VideoStudioEnabled || !GroupAllowsImageGeneration(g) {
			return false
		}
		if isConfiguredUnifiedVideoGroup(cfg, g) || IsUnifiedVideoGroup(g) {
			return true
		}
		if g.IsMuseMediaOnly() && slices.Contains(g.ModelAllowlist.Models, MuseVideoModel) {
			pin := cfg.Gateway.VideoStudioMuseGroupID
			return pin == g.ID || (pin == 0 && g.IsExclusive)
		}
		if IsGoodPutWanVideoGroup(g) {
			return cfg.Gateway.GoodPutVideoWanEnabled && isConfiguredGoodPutWanVideoGroup(cfg, g)
		}
		if IsKlingVideoGroup(g) {
			return (&OpenAIGatewayService{cfg: cfg}).CanSubmitKlingVideo(g)
		}
		return IsGoodPutVideoGroup(g) && cfg.Gateway.GoodPutVideoPublicGroupID == g.ID && (cfg.Gateway.VideoStudioH3GroupID == 0 || cfg.Gateway.VideoStudioH3GroupID == g.ID)
	}
	return false
}
func (s *APIKeyService) StudioAgentChannels(ctx context.Context, user int64, kind string) ([]StudioAgentChannel, error) {
	if !StudioAgentKind(kind) {
		return nil, ErrStudioAgentChannels
	}
	groups, err := s.GetAvailableGroups(ctx, user)
	if err != nil {
		return nil, err
	}
	out := []StudioAgentChannel{}
	hasConfiguredUnifiedVideo := false
	if kind == "video" {
		for i := range groups {
			if isConfiguredUnifiedVideoGroup(s.cfg, &groups[i]) {
				hasConfiguredUnifiedVideo = true
				break
			}
		}
	}
	for i := range groups {
		g := &groups[i]
		if eligibleStudioAgentChannel(s.cfg, kind, g) {
			recommended := false
			if kind == "video" {
				if hasConfiguredUnifiedVideo {
					recommended = isConfiguredUnifiedVideoGroup(s.cfg, g)
				} else {
					recommended = IsUnifiedVideoGroup(g)
				}
			}
			out = append(out, StudioAgentChannel{ID: g.ID, Name: g.Name, Recommended: recommended})
		}
	}
	slices.SortStableFunc(out, func(a, b StudioAgentChannel) int {
		if a.Recommended == b.Recommended {
			return 0
		}
		if a.Recommended {
			return -1
		}
		return 1
	})
	return out, nil
}
func (s *APIKeyService) StudioAgentSettings(ctx context.Context, user int64, kind string) ([]StudioAgentChannel, *StudioAgentKey, error) {
	r, err := s.studioAgentStore()
	if err != nil {
		return nil, nil, err
	}
	channels, err := s.StudioAgentChannels(ctx, user, kind)
	if err != nil {
		return nil, nil, err
	}
	k, err := r.ActiveStudioAgentKey(ctx, user, kind)
	return channels, k, err
}
func (s *APIKeyService) IssueStudioAgentKey(ctx context.Context, user int64, kind string, ids []int64) (int64, string, error) {
	if len(ids) == 0 || len(ids) > StudioAgentMaxChannels {
		return 0, "", ErrStudioAgentChannels
	}
	r, err := s.studioAgentStore()
	if err != nil {
		return 0, "", err
	}
	available, err := s.StudioAgentChannels(ctx, user, kind)
	if err != nil {
		return 0, "", err
	}
	byID := map[int64]StudioAgentChannel{}
	for _, c := range available {
		byID[c.ID] = c
	}
	ordered := slices.Clone(ids)
	slices.Sort(ordered)
	chosen := make([]StudioAgentChannel, 0, len(ids))
	for _, id := range ordered {
		c, ok := byID[id]
		if !ok {
			return 0, "", ErrStudioAgentChannels
		}
		delete(byID, id)
		chosen = append(chosen, c)
	}
	if err := s.checkAPIKeyCreateLimits(ctx, user); err != nil {
		return 0, "", err
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, "", err
	}
	token := "stm1." + kind + "." + hex.EncodeToString(b[:])
	hash, _ := studioAgentDigest(kind, token)
	maxKeys := 0
	if s.cfg != nil {
		maxKeys = s.cfg.APIKeyCreate.MaxActivePerUser
	}
	id, err := r.CreateStudioAgentKey(ctx, user, kind, hash, chosen, maxKeys)
	if err != nil {
		return 0, "", err
	}
	return id, token, nil
}
func (s *APIKeyService) RevokeStudioAgentKey(ctx context.Context, user int64, kind string, id int64) error {
	r, e := s.studioAgentStore()
	if e != nil {
		return e
	}
	return r.RevokeStudioAgentKey(ctx, user, kind, id)
}

// No panel JWT, user-supplied key ID, workspace sharing grant or auth cache is used.
func (s *APIKeyService) StudioAgentDirectory(ctx context.Context, kind, raw string) ([]StudioAgentChannel, error) {
	h, e := studioAgentDigest(kind, raw)
	if e != nil {
		return nil, e
	}
	r, e := s.studioAgentStore()
	if e != nil {
		return nil, e
	}
	k, e := r.FindStudioAgentKey(ctx, kind, h)
	if e != nil {
		return nil, e
	}
	available, e := s.StudioAgentChannels(ctx, k.UserID, kind)
	if e != nil {
		return nil, e
	}
	out := []StudioAgentChannel{}
	for _, c := range available {
		if slices.ContainsFunc(k.Channels, func(b StudioAgentChannel) bool { return b.ID == c.ID }) {
			out = append(out, c)
		}
	}
	return out, nil
}
func (s *APIKeyService) ResolveStudioAgentBinding(ctx context.Context, kind, raw string, group int64) (*APIKey, error) {
	h, e := studioAgentDigest(kind, raw)
	if e != nil {
		return nil, e
	}
	r, e := s.studioAgentStore()
	if e != nil {
		return nil, e
	}
	user, id, e := r.StudioAgentBinding(ctx, kind, h, group)
	if e != nil {
		return nil, e
	}
	k, e := s.GetByID(ctx, id)
	if errors.Is(e, ErrAPIKeyNotFound) {
		return nil, ErrStudioAgentInvalid
	}
	if e != nil {
		return nil, e
	}
	if k == nil || !IsStudioAgentLedgerKey(k.Key) || k.ID != id || k.UserID != user || k.User == nil || k.User.ID != user || !k.User.IsActive() || k.GroupID == nil || *k.GroupID != group || k.Group == nil || k.Group.ID != group || !eligibleStudioAgentChannel(s.cfg, kind, k.Group) || !k.User.CanBindGroup(group, k.Group.IsExclusive) {
		return nil, ErrStudioAgentInvalid
	}
	return k, nil
}

// ResolvePlainStudioAgentKey resolves a regular user API key (e.g. sk-...) for
// direct /v1/media/{image|video}/* calls scoped strictly to the key's bound group.
func (s *APIKeyService) ResolvePlainStudioAgentKey(ctx context.Context, kind, raw string, requiredGroup int64) (*APIKey, error) {
	if !StudioAgentKind(kind) || raw == "" || len(raw) > MaxAPIKeyCredentialBytes || IsStudioAgentLedgerKey(raw) || strings.HasPrefix(raw, "stm1.") {
		return nil, ErrStudioAgentInvalid
	}
	k, err := s.GetByKey(ctx, raw)
	if errors.Is(err, ErrAPIKeyNotFound) {
		return nil, ErrStudioAgentInvalid
	}
	if err != nil {
		return nil, err
	}
	if k == nil || k.ID <= 0 || IsStudioAgentLedgerKey(k.Key) || k.User == nil || k.User.ID != k.UserID || !k.User.IsActive() || k.GroupID == nil || *k.GroupID <= 0 || k.Group == nil || k.Group.ID != *k.GroupID {
		return nil, ErrStudioAgentInvalid
	}
	if requiredGroup > 0 && *k.GroupID != requiredGroup {
		return nil, ErrStudioAgentInvalid
	}
	if !eligibleStudioAgentChannel(s.cfg, kind, k.Group) || !k.User.CanBindGroup(*k.GroupID, k.Group.IsExclusive) {
		return nil, ErrStudioAgentInvalid
	}
	return k, nil
}

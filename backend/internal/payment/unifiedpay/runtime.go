package unifiedpay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment"
)

type RuntimeState string

const (
	RuntimeStateDisabled                RuntimeState = "disabled"
	RuntimeStateReady                   RuntimeState = "ready"
	RuntimeStateUnavailableVault        RuntimeState = "unavailable_vault"
	RuntimeStateUnavailableConfig       RuntimeState = "unavailable_config"
	RuntimeStateBindingMetadataMismatch RuntimeState = "binding_metadata_mismatch"

	ReasonDeploymentConfigInvalid    = "deployment_config_invalid"
	ReasonPublicConfigInvalid        = "public_config_invalid"
	ReasonVaultAgentUnavailable      = "vault_agent_unavailable"
	ReasonVaultAgentNotLoaded        = "vault_agent_not_loaded"
	ReasonBindingUnreadable          = "binding_unreadable"
	ReasonBindingMetadataMismatch    = "binding_metadata_mismatch"
	ReasonPublicConfigUpdateRejected = "public_config_update_rejected"
	ReasonScopeMismatch              = "scope_mismatch"
)

type RuntimeOptions struct {
	Loader     func(context.Context) (ed25519.PrivateKey, error)
	Clock      func() time.Time
	HTTPClient *http.Client
	Backoff    func(int) time.Duration
	// A DB-backed runtime must not publish the environment before reading the binding.
	DeferPublicConfig bool
}

type RuntimeConfigMeta struct {
	Source   string
	Digest   string
	Revision uint64
}

type RuntimeStatus struct {
	State                                            RuntimeState
	Reason, ConfigReason                             string
	WebhookKeyIDs, PaymentMethods, AllowedReturnURLs []string
	AppliedDigest, Source                            string
	AppliedRevision                                  uint64
	AppliedAt                                        time.Time
	RequestClientReady                               bool
}

type publicSnapshot struct {
	verifier             *webhookVerifier
	supportedTypes       map[string]struct{}
	returnURL            string
	allowedReturnURLs    map[string]struct{}
	allowedReturnURLList []string
	source, digest       string
	revision             uint64
	appliedAt            time.Time
}

func deploymentConfig(raw config.UnifiedPaymentConfig) Config {
	return Config{
		Enabled: true, BaseURL: strings.TrimSpace(raw.BaseURL), Environment: Environment(strings.TrimSpace(raw.Environment)),
		OrganizationID: strings.TrimSpace(raw.OrganizationID), ProductID: strings.TrimSpace(raw.ProductID),
		AppID: strings.TrimSpace(raw.AppID), RequestKeyID: strings.TrimSpace(raw.RequestKeyID),
		ReturnURL: strings.TrimSpace(raw.ReturnURL),
	}
}

func publicConfig(raw config.UnifiedPaymentConfig) (Config, error) {
	cfg := deploymentConfig(raw)
	var err error
	if cfg.WebhookPublicKeys, err = decodePublicKeys(raw.WebhookPublicKeysJSON); err != nil {
		return Config{}, err
	}
	if cfg.SupportedMethods, err = parseSupportedMethods(raw.PaymentMethods); err != nil {
		return Config{}, err
	}
	cfg.AllowedReturnURLs, err = parseAllowedReturnURLs(raw.AllowedReturnURLs)
	return cfg, err
}

// NewRuntime performs no I/O. Only the deployment can enable routing or change
// the identity and destination used to sign outgoing requests.
func NewRuntime(app *config.Config, opts RuntimeOptions) *Gateway {
	if app == nil || !app.UnifiedPayment.Enabled {
		return &Gateway{}
	}
	raw := app.UnifiedPayment
	cfg := deploymentConfig(raw)
	cfg.Clock, cfg.HTTPClient = opts.Clock, opts.HTTPClient
	g := &Gateway{enabled: true, loader: opts.Loader, backoff: opts.Backoff, configState: RuntimeStateUnavailableConfig}
	if methods, err := parseSupportedMethods(raw.PaymentMethods); err == nil {
		for _, m := range methods {
			if m == PaymentMethodWechatPay {
				m = payment.TypeWxpay
			}
			g.deploymentTypes = append(g.deploymentTypes, m)
		}
	} else {
		g.deploymentTypes = []string{payment.TypeAlipay, payment.TypeWxpay}
	}
	c, err := newUnsignedClient(cfg)
	socket, ref := strings.TrimSpace(raw.VaultAgentSocket), strings.TrimSpace(raw.RequestPrivateKeyVaultRef)
	_, _, validRef := parseVaultReference(ref)
	if err != nil || !validVaultAgentSocket(socket) || !validRef {
		g.staticConfigErr = ErrInvalidConfiguration
		g.configReason = ReasonDeploymentConfigInvalid
		return g
	}
	g.client, g.clock = c, c.now
	if g.loader == nil {
		g.loader = func(ctx context.Context) (ed25519.PrivateKey, error) {
			return loadVaultEd25519PrivateKey(ctx, socket, ref, nil)
		}
	}
	if g.backoff == nil {
		g.backoff = func(n int) time.Duration { return min(5*time.Second<<min(n-1, 6), 5*time.Minute) }
	}
	if !opts.DeferPublicConfig {
		_ = g.ApplyPublicConfig(raw, RuntimeConfigMeta{Source: "manual"})
	}
	return g
}

func (g *Gateway) loadSnapshot() *publicSnapshot {
	if g == nil {
		return nil
	}
	return g.snapshot.Load()
}

func (g *Gateway) Configured() bool  { return g != nil && g.enabled }
func (g *Gateway) PublicReady() bool { return g.loadSnapshot() != nil }
func (g *Gateway) Enabled() bool     { return g.PublicReady() }

func (g *Gateway) OwnedPaymentTypes() []string {
	if !g.Configured() {
		return nil
	}
	if snap := g.loadSnapshot(); snap != nil {
		return snap.types()
	}
	return append([]string(nil), g.deploymentTypes...)
}

func (g *Gateway) publicError(snap *publicSnapshot) error {
	if !g.Configured() {
		return ErrDisabled
	}
	if snap == nil {
		return ErrUnavailable
	}
	return nil
}

func (g *Gateway) matchesScope(cfg Config) bool {
	c := g.client
	base, err := parseBaseURL(cfg.BaseURL, cfg.Environment)
	return c != nil && err == nil && base.String() == c.baseURL.String() && cfg.Environment == c.environment &&
		cfg.OrganizationID == c.organizationID && cfg.ProductID == c.productID && cfg.AppID == c.appID && cfg.RequestKeyID == c.keyID
}

func (g *Gateway) candidate(raw config.UnifiedPaymentConfig) (*publicSnapshot, string, error) {
	if !g.Configured() || g.staticConfigErr != nil {
		return nil, ReasonDeploymentConfigInvalid, ErrInvalidConfiguration
	}
	if !g.matchesScope(deploymentConfig(raw)) {
		return nil, ReasonScopeMismatch, ErrInvalidConfiguration
	}
	cfg, err := publicConfig(raw)
	if err != nil {
		return nil, ReasonPublicConfigInvalid, ErrInvalidConfiguration
	}
	cfg.Clock = g.clock
	snap, err := buildSnapshot(cfg)
	return snap, ReasonPublicConfigInvalid, err
}

func (g *Gateway) ValidatePublicConfig(raw config.UnifiedPaymentConfig) error {
	_, _, err := g.candidate(raw)
	return err
}

func (g *Gateway) ApplyPublicConfig(raw config.UnifiedPaymentConfig, meta RuntimeConfigMeta) error {
	if !g.Configured() {
		return ErrDisabled
	}
	next, reason, err := g.candidate(raw)
	g.mu.Lock()
	defer g.mu.Unlock()
	current := g.loadSnapshot()
	// The DB tombstone advances the same revision sequence as a binding.
	if err == nil && current != nil && (meta.Revision < current.revision ||
		(meta.Revision == current.revision && meta.Source != current.source && (current.revision != 0 || meta.Source == "manual"))) {
		err, reason = ErrInvalidConfiguration, ReasonPublicConfigUpdateRejected
	}
	if err != nil {
		if current != nil && reason == ReasonPublicConfigInvalid {
			reason = ReasonPublicConfigUpdateRejected
		}
		g.configState, g.configReason = RuntimeStateUnavailableConfig, reason
		return err
	}
	next.source, next.digest, next.revision, next.appliedAt = meta.Source, meta.Digest, meta.Revision, g.clock()
	g.snapshot.Store(next)
	g.configState, g.configReason = "", ""
	return nil
}

func (g *Gateway) MarkBindingReadFailure(reason string, state RuntimeState) {
	if !g.Configured() {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.configState, g.configReason = state, reason
}

func (g *Gateway) RuntimeStatus() RuntimeStatus {
	if !g.Configured() {
		return RuntimeStatus{State: RuntimeStateDisabled}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	status := RuntimeStatus{State: g.configState, Reason: g.configReason, ConfigReason: g.configReason}
	if snap := g.loadSnapshot(); snap != nil {
		status.AppliedDigest, status.AppliedRevision, status.Source, status.AppliedAt = snap.digest, snap.revision, snap.source, snap.appliedAt
		status.AllowedReturnURLs = append([]string(nil), snap.allowedReturnURLList...)
		status.PaymentMethods = snap.types()
		for id := range snap.verifier.publicKeys {
			status.WebhookKeyIDs = append(status.WebhookKeyIDs, id)
		}
		sort.Strings(status.WebhookKeyIDs)
		status.RequestClientReady = !g.closed && len(g.client.privateKey) != 0
		if status.ConfigReason == "" {
			switch {
			case status.RequestClientReady:
				status.State = RuntimeStateReady
			case g.failures != 0 || g.closed:
				status.State, status.Reason = RuntimeStateUnavailableVault, ReasonVaultAgentUnavailable
			default:
				status.State, status.Reason = RuntimeStateUnavailableVault, ReasonVaultAgentNotLoaded
			}
		}
	}
	return status
}

func (g *Gateway) RemoteReady(ctx context.Context) error { return g.EnsureReady(ctx) }

func (g *Gateway) EnsureReady(ctx context.Context) error {
	if err := g.publicError(g.loadSnapshot()); err != nil {
		return err
	}
	return g.signer(ctx)
}

// One bounded load can outlive the requesting checkout. Cancellation releases
// just that waiter, and a failure starts a shared exponential backoff.
func (g *Gateway) signer(ctx context.Context) error {
	if g == nil || g.client == nil || ctx == nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	g.mu.Lock()
	if g.closed || (g.failures > 0 && g.clock().Before(g.nextTry)) {
		g.mu.Unlock()
		return ErrUnavailable
	}
	if len(g.client.privateKey) != 0 {
		g.mu.Unlock()
		return nil
	}
	done := g.inFlight
	if done == nil {
		done = make(chan struct{})
		g.inFlight = done
		go g.loadSigner(context.WithoutCancel(ctx), done)
	}
	g.mu.Unlock()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ErrUnavailable
	case <-timer.C:
		return ErrUnavailable
	case <-done:
		g.mu.Lock()
		defer g.mu.Unlock()
		if !g.closed && len(g.client.privateKey) != 0 {
			return nil
		}
		return ErrUnavailable
	}
}

func (g *Gateway) loadSigner(parent context.Context, done chan struct{}) {
	ctx, cancel := context.WithTimeout(parent, defaultVaultAgentTimeout)
	defer cancel()
	raw, err := g.loader(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	defer close(done)
	defer clear(raw)
	g.inFlight = nil
	if g.closed {
		return
	}
	if err != nil || ctx.Err() != nil || len(raw) != ed25519.PrivateKeySize {
		g.failures++
		g.nextTry = g.clock().Add(g.backoff(g.failures))
		return
	}
	g.client.keyMu.Lock()
	g.client.privateKey = bytes.Clone(raw)
	g.client.keyMu.Unlock()
	g.failures = 0
	g.nextTry = time.Time{}
}

// Close is called after draining the process. An outstanding Vault load can
// finish but cannot reinstall key material.
func (g *Gateway) Close() {
	if g == nil || g.client == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = true
	g.client.keyMu.Lock()
	defer g.client.keyMu.Unlock()
	clear(g.client.privateKey)
	g.client.privateKey = nil
}

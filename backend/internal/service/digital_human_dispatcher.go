package service

import (
	"context"
	"errors"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

const dhEventCapacity = 64

type dhProviderState struct {
	OpsDispatchDigitalHumanProvider
	until time.Time
}

// DigitalHumanMonthlyLedgerSnapshot summarizes the persisted UTC-month spend
// and active unbilled in-flight/review jobs for a paid provider (e.g. Modal).
type DigitalHumanMonthlyLedgerSnapshot struct {
	SettledUSD float64
	InFlightA1 int
	InFlightB1 int
}

// One dispatcher per process. Reload swaps immutable routes, never accounting
// state. A dispatch pins its adapter configuration for the entire waterfall.
type DigitalHumanDispatcher struct {
	mu                sync.Mutex
	now               func() time.Time
	cfg               config.DigitalHumanConfig
	colabDefaults     config.ImageUpscaleConfig
	providers         map[string]DigitalHumanProvider
	states            map[string]*dhProviderState
	month             string
	spent             float64
	reserved          float64
	ledgerRequired    bool
	ledgerSyncFn      func(context.Context, time.Time) (DigitalHumanMonthlyLedgerSnapshot, error)
	ledgerSyncedMonth string
	ledgerHealthy     bool
	ledgerSyncedAt    time.Time
	ledgerInFlightUSD float64
	events            [dhEventCapacity]OpsDispatchDigitalHumanEvent
	next, count       int
}

func NewDigitalHumanDispatcher(c config.DigitalHumanConfig, up ...config.ImageUpscaleConfig) (*DigitalHumanDispatcher, error) {
	d := &DigitalHumanDispatcher{now: time.Now, states: make(map[string]*dhProviderState)}
	if err := d.ReloadConfig(c, up...); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *DigitalHumanDispatcher) Config() config.DigitalHumanConfig {
	if d == nil {
		return config.DigitalHumanConfig{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.cfg
	c.A1Providers = slices.Clone(c.A1Providers)
	c.B1Providers = slices.Clone(c.B1Providers)
	c.C1Providers = slices.Clone(c.C1Providers)
	c.D1Providers = slices.Clone(c.D1Providers)
	return c
}

func (d *DigitalHumanDispatcher) ReloadConfig(c config.DigitalHumanConfig, up ...config.ImageUpscaleConfig) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	defaults := d.colabDefaults
	if len(up) > 0 {
		defaults = config.ImageUpscaleConfig{ColabBaseURL: up[0].ColabBaseURL, ColabAgentSocket: up[0].ColabAgentSocket, ColabTokenVaultRef: up[0].ColabTokenVaultRef}
	}
	c = c.WithColabDefaults(defaults)
	if err := c.Validate(); err != nil {
		return err
	}
	c.A1Providers = slices.Clone(c.A1Providers)
	c.B1Providers = slices.Clone(c.B1Providers)
	c.C1Providers = slices.Clone(c.C1Providers)
	c.D1Providers = slices.Clone(c.D1Providers)
	providers := dhProviders(c)
	d.colabDefaults = defaults
	for name := range providers {
		if d.states[name] == nil {
			d.states[name] = &dhProviderState{}
		}
	}
	d.cfg, d.providers = c, providers
	return nil
}

func dhMediaURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func dhValidTargetSize(raw string) bool {
	if raw == "" {
		return true
	}
	parts := strings.Split(strings.ToLower(raw), "x")
	if len(parts) != 2 {
		return false
	}
	w, errW := strconv.Atoi(parts[0])
	h, errH := strconv.Atoi(parts[1])
	return errW == nil && errH == nil && w >= 256 && w <= 1280 && h >= 256 && h <= 1280 && w%16 == 0 && h%16 == 0
}

func (r *DigitalHumanRequest) prepare(c config.DigitalHumanConfig) ([]string, error) {
	chain, engine := c.A1Providers, DigitalHumanLatentSync
	switch r.Tier {
	case DigitalHumanTierA1:
	case DigitalHumanTierB1, DigitalHumanTierB1Fast:
		chain, engine = c.B1Providers, DigitalHumanInfiniteTalk
	case DigitalHumanTierD1:
		chain, engine = c.D1Providers, DigitalHumanHeyGenAvatar6
		if len(chain) == 0 {
			chain = []string{"heygen"}
		}
	case DigitalHumanTierC1:
		chain, engine = c.C1Providers, DigitalHumanViduS3
		if len(chain) == 0 {
			chain = []string{"vidu"}
		}
	default:
		return nil, &DigitalHumanError{Code: "INVALID_TIER"}
	}
	if r.Engine == "" {
		r.Engine = engine
	}
	if r.Engine != engine {
		return nil, &DigitalHumanError{Code: "INVALID_ENGINE"}
	}
	if r.ProviderOverride != "" {
		if !slices.Contains(chain, r.ProviderOverride) {
			return nil, &DigitalHumanError{Code: "INVALID_OVERRIDE"}
		}
		chain = []string{r.ProviderOverride}
	}
	if r.AudioGuideScale == 0 {
		if r.Tier == DigitalHumanTierA1 {
			r.AudioGuideScale = 1.5
		} else {
			r.AudioGuideScale = c.DefaultAudioGuideScale
		}
	}
	if r.InferenceSteps == 0 {
		switch r.Tier {
		case DigitalHumanTierA1:
			r.InferenceSteps = 20
		case DigitalHumanTierB1Fast:
			r.InferenceSteps = c.DefaultFastInferenceSteps
		default:
			r.InferenceSteps = c.DefaultInferenceSteps
		}
	}
	if r.FPS == 0 {
		r.FPS = c.DefaultFPS
	}
	r.InputKind = strings.ToLower(strings.TrimSpace(r.InputKind))
	if r.InputKind == "" {
		r.InputKind = DigitalHumanInputPlateVideo
	}
	if r.InputKind != DigitalHumanInputPlateVideo && r.InputKind != DigitalHumanInputPortraitImage {
		return nil, &DigitalHumanError{Code: "INVALID_INPUT"}
	}
	if r.Tier == DigitalHumanTierA1 && r.InputKind != DigitalHumanInputPlateVideo {
		return nil, &DigitalHumanError{Code: "INVALID_INPUT"}
	}
	r.CropMode = strings.ToLower(strings.TrimSpace(r.CropMode))
	r.TargetSize = strings.ToLower(strings.TrimSpace(r.TargetSize))
	if r.TargetSize == DigitalHumanSizeOriginal && r.Tier == DigitalHumanTierA1 {
		r.TargetSize = ""
	}
	if r.Tier == DigitalHumanTierB1Fast {
		if r.CropMode == "" {
			r.CropMode = "avatar_square"
		}
		if r.TargetSize == "" {
			r.TargetSize = "480x480"
		}
	}
	if r.CropMode == "avatar_square" && r.CropYRatio == 0 {
		r.CropYRatio = 0.16
	}
	if r.CropMode != "" && r.CropMode != "none" && r.CropMode != "avatar_square" {
		return nil, &DigitalHumanError{Code: "INVALID_INPUT"}
	}
	validSize := dhValidTargetSize(r.TargetSize)
	if r.Tier == DigitalHumanTierD1 || r.Tier == DigitalHumanTierC1 {
		model := DigitalHumanModelAria
		if r.Tier == DigitalHumanTierC1 {
			model = DigitalHumanModelNova
		}
		spec := digitalHumanModelSpecs[model]
		if !spec.SupportsPlateVideo && r.InputKind != DigitalHumanInputPortraitImage {
			return nil, digitalHumanPortraitRequired(spec)
		}
		if r.CropMode != "" && r.CropMode != DigitalHumanCropNone {
			return nil, &DigitalHumanError{Code: "INVALID_INPUT"}
		}
		validSize = r.TargetSize == "" || slices.Contains(spec.Sizes, r.TargetSize)
	}
	if math.IsNaN(r.CropYRatio) || r.CropYRatio < 0 || r.CropYRatio > 0.5 || !validSize {
		return nil, &DigitalHumanError{Code: "INVALID_INPUT"}
	}
	if !dhMediaURL(r.VideoURL) || !dhMediaURL(r.AudioURL) || (r.OutputPutURL != "" && !dhMediaURL(r.OutputPutURL)) || !(r.AudioGuideScale > 0 && r.AudioGuideScale <= 100) || r.InferenceSteps < 1 || r.InferenceSteps > 200 || r.FPS < 1 || r.FPS > 120 {
		return nil, &DigitalHumanError{Code: "INVALID_INPUT"}
	}
	return chain, nil
}

func (d *DigitalHumanDispatcher) rollMonth(now time.Time) {
	if m := now.UTC().Format("2006-01"); m != d.month {
		d.month, d.spent = m, 0
		d.ledgerHealthy = false
		d.ledgerInFlightUSD = 0
	}
}

// RequireModalLedger forces Modal admission to fail closed unless a current-month
// durable ledger snapshot has been synced cleanly.
func (d *DigitalHumanDispatcher) RequireModalLedger() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.ledgerRequired = true
	d.mu.Unlock()
}

// SetModalLedgerSync registers the durable monthly spend + in-flight ledger
// query used to enforce Modal's hard budget across restarts and blue-green
// handovers. Once registered, Modal admission fails closed on ledger errors.
func (d *DigitalHumanDispatcher) SetModalLedgerSync(fn func(context.Context, time.Time) (DigitalHumanMonthlyLedgerSnapshot, error)) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.ledgerRequired = true
	d.ledgerSyncFn = fn
	d.ledgerHealthy = false
	d.mu.Unlock()
}

// EnsureModalLedgerSync binds fn once if no ledger sync function is set yet.
func (d *DigitalHumanDispatcher) EnsureModalLedgerSync(fn func(context.Context, time.Time) (DigitalHumanMonthlyLedgerSnapshot, error)) {
	if d == nil || fn == nil {
		return
	}
	d.mu.Lock()
	d.ledgerRequired = true
	if d.ledgerSyncFn == nil {
		d.ledgerSyncFn = fn
		d.ledgerHealthy = false
	}
	d.mu.Unlock()
}

// MarkModalLedgerUnavailable marks the durable ledger unhealthy so subsequent
// Modal admissions fail closed until a fresh sync succeeds.
func (d *DigitalHumanDispatcher) MarkModalLedgerUnavailable() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.ledgerHealthy = false
	d.mu.Unlock()
}

// ApplyModalLedgerSnapshot reconciles the persisted UTC-month Modal spend and
// unbilled in-flight/review reservations into the dispatcher's hard budget gate.
func (d *DigitalHumanDispatcher) ApplyModalLedgerSnapshot(monthUTC string, snap DigitalHumanMonthlyLedgerSnapshot) bool {
	if d == nil || math.IsNaN(snap.SettledUSD) || math.IsInf(snap.SettledUSD, 0) || snap.SettledUSD < 0 {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.rollMonth(now)
	if monthUTC != "" && monthUTC != d.month {
		return false
	}
	if snap.SettledUSD > d.spent {
		d.spent = snap.SettledUSD
	}
	inFlightA1 := max(0, snap.InFlightA1)
	inFlightB1 := max(0, snap.InFlightB1)
	d.ledgerInFlightUSD = float64(inFlightA1)*dhModalReserveUSD(d.cfg, DigitalHumanLatentSync) +
		float64(inFlightB1)*dhModalReserveUSD(d.cfg, DigitalHumanInfiniteTalk)
	d.ledgerSyncedMonth = d.month
	d.ledgerHealthy = true
	d.ledgerSyncedAt = now
	return true
}

// SyncModalLedger queries the registered durable ledger outside d.mu and updates
// the hard budget gate. Any query failure marks the ledger unhealthy (fail-closed).
func (d *DigitalHumanDispatcher) SyncModalLedger(ctx context.Context) error {
	if d == nil {
		return errors.New("digital_human: dispatcher unavailable")
	}
	d.mu.Lock()
	fn := d.ledgerSyncFn
	now := d.now()
	d.rollMonth(now)
	month := d.month
	d.mu.Unlock()
	if fn == nil {
		d.MarkModalLedgerUnavailable()
		return errors.New("digital_human: modal budget ledger not configured")
	}
	utc := now.UTC()
	monthStart := time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC)
	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	snap, err := fn(qCtx, monthStart)
	if err != nil {
		d.MarkModalLedgerUnavailable()
		return err
	}
	if !d.ApplyModalLedgerSnapshot(month, snap) {
		d.MarkModalLedgerUnavailable()
		return errors.New("digital_human: invalid modal budget ledger snapshot")
	}
	return nil
}

func dhEngineForTier(tier DigitalHumanTier) DigitalHumanEngine {
	if tier == DigitalHumanTierD1 {
		return DigitalHumanHeyGenAvatar6
	}
	if tier == DigitalHumanTierC1 {
		return DigitalHumanViduS3
	}
	if tier == DigitalHumanTierA1 {
		return DigitalHumanLatentSync
	}
	return DigitalHumanInfiniteTalk
}

// dhEffectiveModalCostUSD enforces a conservative 70% engine-rate floor on
// reported Modal costs across both live dispatch and reconciler recovery so
// under-reported or zero worker estimates cannot bypass the hard monthly cap.
func dhEffectiveModalCostUSD(c config.DigitalHumanConfig, engine DigitalHumanEngine, billedSec, reportedUSD float64) float64 {
	expected := 0.0
	if billedSec > 0 && !math.IsNaN(billedSec) && !math.IsInf(billedSec, 0) {
		expected = billedSec * dhModalRateForEngine(c, engine)
	}
	if reportedUSD <= 0 || math.IsNaN(reportedUSD) || math.IsInf(reportedUSD, 0) || (expected > 0 && reportedUSD < expected*0.7) {
		return expected
	}
	return reportedUSD
}

func (d *DigitalHumanDispatcher) record(now time.Time, tier DigitalHumanTier, provider, code string, uncertain bool) {
	d.events[d.next] = OpsDispatchDigitalHumanEvent{At: now.UTC(), Tier: tier, Provider: provider, Code: code, UncertainPaidSubmission: uncertain}
	d.next = (d.next + 1) % dhEventCapacity
	d.count = min(d.count+1, dhEventCapacity)
}

const dhModalL4RateUSDPerSec = 0.000270

func dhModalRateForEngine(c config.DigitalHumanConfig, engine DigitalHumanEngine) float64 {
	rate := c.ModalRateUSDPerSec
	if engine == DigitalHumanLatentSync && (rate <= 0 || dhModalL4RateUSDPerSec < rate) {
		return dhModalL4RateUSDPerSec
	}
	return rate
}

func dhModalReserveUSD(c config.DigitalHumanConfig, engine DigitalHumanEngine) float64 {
	timeoutSec := min(c.ModalTimeoutSeconds, 2400)
	if timeoutSec <= 0 {
		timeoutSec = 2400
	}
	return float64(timeoutSec) * dhModalRateForEngine(c, engine)
}

func dhProviderUsesOutputPut(name string) bool {
	return name == "colab_l4" || name == "colab_big" || name == "modal" || name == "ppio"
}

func dhProviderIsPaid(name string) bool {
	return name != "colab_l4" && name != "colab_big"
}

func dhProviderMinRequiredWindow(c config.DigitalHumanConfig, name string) time.Duration {
	var provSec int
	switch name {
	case "modal":
		provSec = c.ModalTimeoutSeconds
	case "runninghub":
		provSec = c.RunningHubTimeoutSeconds
	case "ppio":
		provSec = c.PPIOTimeoutSeconds
	case "heygen":
		provSec = c.HeyGenTimeoutSeconds
	case "vidu":
		provSec = c.ViduTimeoutSeconds
	case "ai302":
		provSec = c.AI302TimeoutSeconds
	default:
		return 0
	}
	// Require the full configured provider timeout plus archive headroom before
	// starting paid compute so Core never abandons a live paid job mid-flight.
	minSec := provSec
	if minSec <= 0 {
		minSec = 300
	}
	return time.Duration(minSec)*time.Second + 2*time.Minute
}

func (d *DigitalHumanDispatcher) begin(ctx context.Context, p DigitalHumanProvider, r DigitalHumanRequest, c config.DigitalHumanConfig, hasNext bool) (float64, *DigitalHumanError) {
	name := p.Name()
	if name == "modal" && p.Enabled() {
		d.mu.Lock()
		now := d.now()
		d.rollMonth(now)
		needSync := d.ledgerRequired && (!d.ledgerHealthy || d.ledgerSyncedMonth != d.month || now.Sub(d.ledgerSyncedAt) > 5*time.Second)
		d.mu.Unlock()
		if needSync {
			_ = d.SyncModalLedger(ctx)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.rollMonth(now)
	state := d.states[name]
	code := ""
	var reserve float64
	if name == "modal" {
		reserve = dhModalReserveUSD(c, r.Engine)
	}
	if dhProviderIsPaid(name) {
		if dl, ok := ctx.Deadline(); ok {
			if time.Until(dl) < dhProviderMinRequiredWindow(c, name) {
				code = "DEADLINE_INSUFFICIENT"
			}
		}
	}
	committedModal := d.spent + math.Max(d.reserved, d.ledgerInFlightUSD)
	switch {
	case code != "":
	case !p.Enabled():
		code = "DISABLED"
	case now.Before(state.until):
		code = "COOLDOWN"
	case name == "modal" && d.ledgerRequired && (!d.ledgerHealthy || d.ledgerSyncedMonth != d.month):
		code = "BUDGET_LEDGER_UNSYNCED"
	case name == "modal" && (committedModal >= d.cfg.ModalMonthlyFreeBudgetUSD || committedModal+reserve > d.cfg.ModalMonthlyFreeBudgetUSD):
		code = "BUDGET_EXHAUSTED"
	}
	if code != "" {
		if hasNext {
			state.Fallbacks++
		}
		d.record(now, r.Tier, name, code, false)
		failure := &DigitalHumanError{Provider: name, Code: code, RetryableNextProvider: code != "DEADLINE_INSUFFICIENT", Stage: "dispatch"}
		failure.normalize()
		event := &d.events[(d.next+dhEventCapacity-1)%dhEventCapacity]
		event.Category, event.Stage = failure.Category, failure.Stage
		return 0, failure
	}
	state.InFlight++
	if name == "modal" {
		// Count outstanding work against admission, settle actual usage on response.
		d.reserved += reserve
	}
	return reserve, nil
}

func (d *DigitalHumanDispatcher) finish(name string, tier DigitalHumanTier, reserve float64, result *DigitalHumanResult, failure *DigitalHumanError, fallback bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.rollMonth(now)
	state := d.states[name]
	state.InFlight--
	if name == "modal" {
		d.reserved = math.Max(0, d.reserved-reserve)
		if state.InFlight == 0 {
			d.reserved = 0
		}
		if failure == nil {
			d.spent += result.EstimatedCostUSD
		} else if failure.UncertainPaidSubmission {
			d.ledgerSyncedAt = time.Time{}
			d.ledgerInFlightUSD += reserve
		} else if failure.RefundEligible {
			d.spent += failure.CostUSD
		}
	}
	if failure == nil {
		state.Completed++
		d.record(now, tier, name, "OK", false)
		return
	}
	if failure.Code != "UNSUPPORTED_INPUT" {
		state.Failed++
		state.LastErrorCode = failure.Code
	}
	if fallback {
		state.Fallbacks++
	}
	if until := now.Add(failure.CooldownHint); failure.CooldownHint > 0 && until.After(state.until) {
		state.until = until
	}
	d.record(now, tier, name, failure.Code, failure.UncertainPaidSubmission)
	event := &d.events[(d.next+dhEventCapacity-1)%dhEventCapacity]
	event.Category, event.Stage, event.UpstreamCode = failure.Category, failure.Stage, failure.UpstreamCode
}

func dhMayAdvance(e *DigitalHumanError) bool {
	if !e.RetryableNextProvider || e.UncertainPaidSubmission || e.ExternalJobID != "" {
		return false
	}
	switch e.Code {
	case "SUBMIT_REJECTED", "503", "BOOT_503", "429", "BUDGET_EXHAUSTED", "BUDGET_LEDGER_UNSYNCED", "COOLDOWN", "DISABLED", "UNREACHABLE", "UNSUPPORTED_INPUT", "PRESIGN_FAILED", "COLAB_FAILED":
		return true
	}
	return false
}

func (d *DigitalHumanDispatcher) Dispatch(ctx context.Context, r DigitalHumanRequest) (*DigitalHumanResult, error) {
	d.mu.Lock()
	c, providers := d.cfg, d.providers
	d.mu.Unlock()
	if !c.Enabled {
		return nil, &DigitalHumanError{Code: "DISABLED"}
	}
	chain, err := r.prepare(c)
	if err != nil {
		return nil, err
	}
	var trace []string
	for i, name := range chain {
		if ctx.Err() != nil {
			return nil, &DigitalHumanError{Code: "CANCELED"}
		}
		p := providers[name]
		if p == nil || !p.SupportsEngine(r.Engine) {
			return nil, &DigitalHumanError{Code: "INVALID_PROVIDER"}
		}
		hasNext := i+1 < len(chain)
		reserve, failure := d.begin(ctx, p, r, c, hasNext)
		var started time.Time
		emit := func(phase, code, id string, result *DigitalHumanResult) {
			if r.onAttempt == nil {
				return
			}
			at := time.Now().UTC()
			ev := DigitalHumanAttemptEvent{Phase: phase, Provider: name, Code: code, ExternalJobID: id, At: at}
			if !started.IsZero() {
				ev.DurationMs = at.Sub(started).Milliseconds()
				ev.GPUName = dhFixedGPU(name, r.Engine, c.RunningHubInstanceType, r.TargetSize)
			}
			if result != nil {
				ev.GPUName = firstNonEmpty(result.GPUName, ev.GPUName)
				ev.WorkerName = result.Worker
				ev.ColdStart = result.ColdStart
			}
			adapter := dhAdapter{cfg: &c}
			ev.Code = adapter.safeID(ev.Code)
			ev.ExternalJobID = adapter.safeID(ev.ExternalJobID)
			r.onAttempt(ev)
		}
		if failure == nil {
			attemptReq := r
			var attemptStageKey string
			if dhProviderUsesOutputPut(name) {
				if r.prepareOutputPut != nil {
					stageKey, putURL, putErr := r.prepareOutputPut(ctx, name, i+1)
					if putErr != nil || !dhMediaURL(putURL) {
						failure = &DigitalHumanError{Provider: name, Code: "PRESIGN_FAILED", RetryableNextProvider: true}
					} else {
						attemptStageKey = stageKey
						attemptReq.outputStageKey = stageKey
						attemptReq.OutputPutURL = putURL
						attemptReq.isolatedOutputAttempt = true
					}
				}
			} else {
				// Non-PUT providers (e.g. RunningHub, 302.ai) must never inherit a
				// sibling attempt's staging output key/URL.
				attemptReq.outputStageKey = ""
				attemptReq.OutputPutURL = ""
				attemptReq.isolatedOutputAttempt = false
			}

			var result *DigitalHumanResult
			if failure == nil {
				if r.prepareInputs != nil && r.prepareInputs(ctx, &attemptReq) != nil {
					failure = &DigitalHumanError{Provider: name, Code: "PRESIGN_FAILED", RetryableNextProvider: true}
				}
			}
			if failure == nil && r.beforeAttempt != nil && r.beforeAttempt(ctx, name, attemptStageKey) != nil {
				failure = &DigitalHumanError{Provider: name, Code: "OWNER_LOST"}
			}
			if failure == nil {
				if r.onAttempt != nil {
					attemptReq.onSubmission = func(provider, id, key string) error {
						if r.onSubmission != nil {
							if err := r.onSubmission(provider, id, key); err != nil {
								return err
							}
						}
						emit("submitted", "", id, nil)
						return nil
					}
				}
				started = time.Now().UTC()
				emit("start", "", "", nil)
				result, err = p.Execute(ctx, attemptReq)
				if err != nil && !errors.As(err, &failure) || err == nil && result == nil {
					failure = &DigitalHumanError{Code: "PROVIDER_ERROR", Provider: name, UncertainPaidSubmission: true}
				}
			}
			if failure == nil {
				result.Provider, result.Engine, result.FallbackTrace = name, r.Engine, trace
				if attemptStageKey != "" {
					result.OutputStageKey = attemptStageKey
				}
				if name == "modal" {
					result.EstimatedCostUSD = dhEffectiveModalCostUSD(c, r.Engine, result.BilledSec, result.EstimatedCostUSD)
				}
				d.finish(name, r.Tier, reserve, result, nil, false)
				emit("succeeded", "", result.ExternalJobID, result)
				return result, nil
			}
			failure.normalize()
			if name == "modal" && failure.RefundEligible {
				failure.CostUSD = reserve
				if failure.billedSec > 0 {
					failure.CostUSD = dhEffectiveModalCostUSD(c, r.Engine, failure.billedSec, 0)
				}
			}
			d.finish(name, r.Tier, reserve, nil, failure, hasNext && dhMayAdvance(failure))
		}
		if started.IsZero() {
			emit("skipped", failure.Code, "", nil)
		} else {
			emit("failed", failure.Code, failure.ExternalJobID, nil)
		}
		if !hasNext || !dhMayAdvance(failure) {
			return nil, failure
		}
		trace = append(trace, name+":"+failure.Code)
	}
	return nil, &DigitalHumanError{Code: "DISABLED"}
}

func (d *DigitalHumanDispatcher) Snapshot() OpsDispatchDigitalHumanSection {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.cfg.Enabled {
		return OpsDispatchDigitalHumanSection{}
	}
	now := d.now()
	d.rollMonth(now)
	s := OpsDispatchDigitalHumanSection{
		Enabled:               true,
		A1Providers:           slices.Clone(d.cfg.A1Providers),
		B1Providers:           slices.Clone(d.cfg.B1Providers),
		D1Providers:           slices.Clone(d.cfg.D1Providers),
		C1Providers:           slices.Clone(d.cfg.C1Providers),
		Providers:             make(map[string]OpsDispatchDigitalHumanProvider),
		ModalMonthUTC:         d.month,
		ModalBudgetUSD:        d.cfg.ModalMonthlyFreeBudgetUSD,
		ModalSpentUSD:         d.spent,
		ModalRemainingUSD:     math.Max(0, d.cfg.ModalMonthlyFreeBudgetUSD-d.spent),
		ModalBillingUncertain: d.ledgerInFlightUSD > 0 && d.ledgerSyncedAt.IsZero(),
		RecentEvents:          make([]OpsDispatchDigitalHumanEvent, d.count),
	}
	for name, state := range d.states {
		v := state.OpsDispatchDigitalHumanProvider
		v.Enabled = d.providers[name].Enabled()
		v.CooldownRemainingSec = max(0, int(math.Ceil(state.until.Sub(now).Seconds())))
		s.Providers[name] = v
	}
	for i := range s.RecentEvents {
		s.RecentEvents[i] = d.events[(d.next+dhEventCapacity-1-i)%dhEventCapacity]
	}
	return s
}

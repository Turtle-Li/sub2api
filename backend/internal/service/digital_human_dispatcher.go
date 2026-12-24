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

// One dispatcher per process. Reload swaps immutable routes, never accounting
// state. A dispatch pins its adapter configuration for the entire waterfall.
type DigitalHumanDispatcher struct {
	mu            sync.Mutex
	now           func() time.Time
	cfg           config.DigitalHumanConfig
	colabDefaults config.ImageUpscaleConfig
	providers     map[string]DigitalHumanProvider
	states        map[string]*dhProviderState
	month         string
	spent         float64
	reserved      float64
	uncertain     bool
	events        [dhEventCapacity]OpsDispatchDigitalHumanEvent
	next, count   int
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
	if math.IsNaN(r.CropYRatio) || r.CropYRatio < 0 || r.CropYRatio > 0.5 || !dhValidTargetSize(r.TargetSize) {
		return nil, &DigitalHumanError{Code: "INVALID_INPUT"}
	}
	if !dhMediaURL(r.VideoURL) || !dhMediaURL(r.AudioURL) || (r.OutputPutURL != "" && !dhMediaURL(r.OutputPutURL)) || !(r.AudioGuideScale > 0 && r.AudioGuideScale <= 100) || r.InferenceSteps < 1 || r.InferenceSteps > 200 || r.FPS < 1 || r.FPS > 120 {
		return nil, &DigitalHumanError{Code: "INVALID_INPUT"}
	}
	return chain, nil
}

func (d *DigitalHumanDispatcher) rollMonth(now time.Time) {
	if m := now.UTC().Format("2006-01"); m != d.month {
		d.month, d.spent, d.uncertain = m, 0, false
	}
}

func (d *DigitalHumanDispatcher) record(now time.Time, tier DigitalHumanTier, provider, code string, uncertain bool) {
	d.events[d.next] = OpsDispatchDigitalHumanEvent{At: now.UTC(), Tier: tier, Provider: provider, Code: code, UncertainPaidSubmission: uncertain}
	d.next = (d.next + 1) % dhEventCapacity
	d.count = min(d.count+1, dhEventCapacity)
}

func (d *DigitalHumanDispatcher) begin(p DigitalHumanProvider, r DigitalHumanRequest, c config.DigitalHumanConfig, hasNext bool) (float64, *DigitalHumanError) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.rollMonth(now)
	name := p.Name()
	state := d.states[name]
	code := ""
	switch {
	case !p.Enabled():
		code = "DISABLED"
	case now.Before(state.until):
		code = "COOLDOWN"
	case name == "modal" && (d.uncertain || d.spent+d.reserved >= d.cfg.ModalMonthlyFreeBudgetUSD):
		code = "BUDGET_EXHAUSTED"
	}
	if code != "" {
		if hasNext {
			state.Fallbacks++
		}
		d.record(now, r.Tier, name, code, false)
		return 0, &DigitalHumanError{Provider: name, Code: code, RetryableNextProvider: true}
	}
	state.InFlight++
	var reserve float64
	if name == "modal" {
		// Count outstanding work against admission, settle actual usage on response.
		reserve = float64(c.ModalTimeoutSeconds) * c.ModalRateUSDPerSec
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
			d.uncertain = true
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
}

func dhMayAdvance(e *DigitalHumanError) bool {
	if !e.RetryableNextProvider || e.UncertainPaidSubmission || e.ExternalJobID != "" {
		return false
	}
	switch e.Code {
	case "503", "BOOT_503", "429", "BUDGET_EXHAUSTED", "COOLDOWN", "DISABLED", "UNREACHABLE", "UNSUPPORTED_INPUT", "COLAB_FAILED":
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
		reserve, failure := d.begin(p, r, c, hasNext)
		if failure == nil {
			result, err := p.Execute(ctx, r)
			if err != nil && !errors.As(err, &failure) || err == nil && result == nil {
				failure = &DigitalHumanError{Code: "PROVIDER_ERROR", Provider: name, UncertainPaidSubmission: true}
			}
			if failure == nil {
				result.Provider, result.Engine, result.FallbackTrace = name, r.Engine, trace
				if name == "modal" {
					if result.EstimatedCostUSD <= 0 || math.IsNaN(result.EstimatedCostUSD) || math.IsInf(result.EstimatedCostUSD, 0) {
						result.EstimatedCostUSD = result.BilledSec * c.ModalRateUSDPerSec
					}
				}
				d.finish(name, r.Tier, reserve, result, nil, false)
				return result, nil
			}
			d.finish(name, r.Tier, reserve, nil, failure, hasNext && dhMayAdvance(failure))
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
		Providers:             make(map[string]OpsDispatchDigitalHumanProvider),
		ModalMonthUTC:         d.month,
		ModalBudgetUSD:        d.cfg.ModalMonthlyFreeBudgetUSD,
		ModalSpentUSD:         d.spent,
		ModalRemainingUSD:     math.Max(0, d.cfg.ModalMonthlyFreeBudgetUSD-d.spent),
		ModalBillingUncertain: d.uncertain,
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

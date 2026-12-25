package service

import (
	"context"
	"time"
)

type DigitalHumanTier string
type DigitalHumanEngine string

const (
	DigitalHumanTierD1        DigitalHumanTier   = "d1_heygen_avatar6"
	DigitalHumanHeyGenAvatar6 DigitalHumanEngine = "heygen_avatar6"
	DigitalHumanTierC1        DigitalHumanTier   = "c1_vidu_s3"
	DigitalHumanViduS3        DigitalHumanEngine = "vidu_s3"
	DigitalHumanTierA1        DigitalHumanTier   = "a1_latentsync"
	DigitalHumanTierB1Fast    DigitalHumanTier   = "b1_infinitetalk_fast"
	DigitalHumanTierB1        DigitalHumanTier   = "b1_infinitetalk_v2v"
	DigitalHumanLatentSync    DigitalHumanEngine = "latentsync16"
	DigitalHumanInfiniteTalk  DigitalHumanEngine = "infinitetalk14b"
)

// Internal inputs only: media URLs may include short-lived signatures. The
// caller owns authorization and media provenance; no public routing override.
type DigitalHumanRequest struct {
	onAttempt                     func(DigitalHumanAttemptEvent)
	prepareInputs                 func(context.Context, *DigitalHumanRequest) error
	beforeAttempt                 func(context.Context, string, string) error
	onSubmission                  func(provider, nativeID, stageKey string) error
	prepareOutputPut              func(ctx context.Context, provider string, attempt int) (stageKey string, putURL string, err error)
	outputStageKey                string
	isolatedOutputAttempt         bool
	audioStageKey, visualStageKey string
	AudioSeconds                  int    `json:"-"`
	RequestID                     string `json:"-"`
	Tier                          DigitalHumanTier
	Engine                        DigitalHumanEngine
	InputKind                     string // "", "plate_video" (default V2V), or "portrait_image" (single-portrait I2V)
	VideoURL                      string `json:"-"`
	AudioURL                      string `json:"-"`
	OutputPutURL                  string `json:"-"`
	Prompt                        string `json:"-"`
	AudioGuideScale               float64
	InferenceSteps                int
	FPS                           int
	LoopVideo                     bool
	CropMode                      string  // "", "none", or "avatar_square" (1:1 circular avatar framing)
	CropYRatio                    float64 // vertical anchor ratio for avatar_square (default 0.16)
	TargetSize                    string  // optional WxH override (multiples of 16 in [256,1280], e.g. "480x480")
	ProviderOverride              string  `json:"-"`
}

// RunningHubAccountStatus holds sanitized read-only account metrics returned by
// RunningHub /uc/openapi/accountStatus (zero compute cost).
type RunningHubAccountStatus struct {
	RemainCoins       string `json:"remain_coins"`
	CurrentTaskCounts string `json:"current_task_counts"`
	RemainMoney       string `json:"remain_money,omitempty"`
	Currency          string `json:"currency,omitempty"`
	APIType           string `json:"api_type,omitempty"`
	RemainPoint       string `json:"remain_point,omitempty"`
}

type DigitalHumanResult struct {
	localFilm        string
	Provider         string
	Engine           DigitalHumanEngine
	OutputURL        string `json:"-"`
	OutputStageKey   string `json:"-"`
	OutputBytes      int64
	OutputSHA256     string `json:"-"`
	ExternalJobID    string `json:"-"`
	DurationSec      float64
	InferMs          int64
	Chunks           int
	BilledSec        float64
	EstimatedCostUSD float64
	EstimatedCostCNY float64
	GPUName          string `json:"-"`
	Worker           string `json:"-"`
	ColdStart        bool
	FallbackTrace    []string
}

type DigitalHumanError struct {
	publicMessage                         string // Local validation text only; never copy upstream details here.
	RefundEligible                        bool
	Stage, UpstreamCode, Category, Detail string
	CostUSD                               float64
	billedSec                             float64
	Code                                  string
	Provider                              string
	RetryableNextProvider                 bool
	UncertainPaidSubmission               bool
	ExternalJobID                         string `json:"-"`
	CooldownHint                          time.Duration
}

func (e *DigitalHumanError) Error() string {
	if e.publicMessage != "" {
		return e.publicMessage
	}
	return "digital_human: " + e.Provider + " " + e.Code
}

type DigitalHumanProvider interface {
	Name() string
	Enabled() bool
	SupportsEngine(DigitalHumanEngine) bool
	Execute(context.Context, DigitalHumanRequest) (*DigitalHumanResult, error)
}

type OpsDispatchDigitalHumanProvider struct {
	Enabled              bool   `json:"enabled"`
	InFlight             int    `json:"in_flight"`
	Completed            int64  `json:"completed"`
	Failed               int64  `json:"failed"`
	Fallbacks            int64  `json:"fallbacks"`
	LastErrorCode        string `json:"last_error_code,omitempty"`
	CooldownRemainingSec int    `json:"cooldown_remaining_sec"`
}

type OpsDispatchDigitalHumanEvent struct {
	Category                string           `json:"failure_category,omitempty"`
	Stage                   string           `json:"failure_stage,omitempty"`
	UpstreamCode            string           `json:"upstream_error_code,omitempty"`
	At                      time.Time        `json:"at"`
	Tier                    DigitalHumanTier `json:"tier"`
	Provider                string           `json:"provider"`
	Code                    string           `json:"code"`
	UncertainPaidSubmission bool             `json:"uncertain_paid_submission,omitempty"`
}

type HeyGenAccountStatus struct {
	BillingType         string
	Currency            string
	RemainingBalanceUSD float64
	SubscriptionCredits float64
	AutoReloadEnabled   bool
}

type HeyGenPricingEstimate struct {
	EstimatedCost float64
	CostUnit      string
	NotEstimable  bool
}

type ViduAccountStatus struct {
	TotalRemainCredits float64 `json:"total_remain_credits"`
	TotalCreditAmount  float64 `json:"total_credit_amount"`
	MaxConcurrency     int     `json:"max_concurrency"`
	PackageCount       int     `json:"package_count"`
}

type OpsDispatchDigitalHumanSection struct {
	D1Providers           []string                                   `json:"d1_providers,omitempty"`
	C1Providers           []string                                   `json:"c1_providers,omitempty"`
	Enabled               bool                                       `json:"enabled"`
	A1Providers           []string                                   `json:"a1_providers"`
	B1Providers           []string                                   `json:"b1_providers"`
	Providers             map[string]OpsDispatchDigitalHumanProvider `json:"providers"`
	ModalMonthUTC         string                                     `json:"modal_month_utc"`
	ModalBudgetUSD        float64                                    `json:"modal_budget_usd"`
	ModalSpentUSD         float64                                    `json:"modal_spent_usd"`
	ModalRemainingUSD     float64                                    `json:"modal_remaining_usd"`
	ModalBillingUncertain bool                                       `json:"modal_billing_uncertain"`
	RecentEvents          []OpsDispatchDigitalHumanEvent             `json:"recent_events"`
}

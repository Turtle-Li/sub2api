package videocc

import (
	"context"
	"net/http"
	"regexp"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/mainclient"
	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

type Plugin struct {
	ArchiveRetentionDays int
	DelistNoticeDays     *int
	DelistConfirmWindow  time.Duration
	HTTP                 *http.Client
	Main                 *mainclient.Client
	AI                   Analyzer
	Rules                Rules
	Names                *regexp.Regexp
}

func (*Plugin) Domain() string { return "video.cc" }
func (v *Plugin) PolicyHash() string {
	return plugin.Hash(plugin.JSON([]any{"remediator-v2", v.Rules, v.ArchiveRetentionDays, v.DelistNoticeDays, v.AI.Model, v.AI.ReasoningEffort, v.AI.PricingAdvisorEnabled, v.Names}))
}
func (*Plugin) Classify(p plugin.Proposal) plugin.RiskLevel {
	if p.Action != "update_price" {
		return max(plugin.L2, p.Risk)
	}
	return max(plugin.L1, p.Risk)
}

func (*Plugin) PlanRequest(p plugin.Proposal, id string) (string, []byte, error) {
	return p.Request(id)
}

func (v *Plugin) Fetch(ctx context.Context, c plugin.MainCatalog) (plugin.UpstreamSnapshot, error) {
	const endpoint = origin + "/api/pricing"
	b, e := plugin.Fetch(ctx, v.HTTP, endpoint)
	return plugin.UpstreamSnapshot{Raw: b, Catalog: c, Evidence: []plugin.Evidence{{URL: endpoint, Domain: "meaicc.com", Hash: plugin.Hash(b), Summary: "CC public pricing"}}}, e
}

var Names = regexp.MustCompile(`^(?:w3-(?:p-)?c[0-9]+|(?:cc-)?wan3(?:\.0)?(?:-t)?-(?:480|720|1080)p?|(?:cc-(?:sd|kling-?)[0-9]+(?:\.[0-9]+)?(?:-[a-z0-9]+)*|(?:cc-)?happywan(?:-[0-9]+(?:\.[0-9]+)?)?(?:-(?:prime|fast|lite|pro|flash|nv|jm|ref))?(?:-t)?)-(480|720|1080|2160|4k)p?)$`)
var suffix = regexp.MustCompile(`-(480|720|1080|2160|4k)p?$`)

type detail struct {
	SKU          SKU
	Description  string
	Descriptions []string `json:",omitempty"`
	Family       string
}

type Card struct {
	CardRevision int64        `json:"card_revision"`
	Hash         string       `json:"card_hash"`
	Model        string       `json:"model_id"`
	Owner        string       `json:"managed_by"`
	Revision     int64        `json:"pricing_revision"`
	Lock         *time.Time   `json:"locked_until"`
	Tiers        map[string]N `json:"tiers"`
	Mode         string       `json:"pricing_mode"`
	Currency     string       `json:"currency"`
}

type Group struct {
	HybridVideoPrices map[string]map[string]N `json:"hybrid_video_prices,omitempty"`
	Enabled           *bool                   `json:"allowlist_enabled,omitempty"`
	Revision          int64                   `json:"pricing_revision"`
	ID                int64                   `json:"group_id"`
	Managed           bool                    `json:"dispatch_managed"`
	Canary            bool                    `json:"dispatch_canary"`
	Factor            N                       `json:"min_effective_factor"`
	Cards             []Card                  `json:"price_cards"`
	Allow             []string                `json:"allowlist_models"`
}

type Update struct {
	CardRevision *int64       `json:"expected_card_revision,omitempty"`
	CardHash     string       `json:"expected_card_hash,omitempty"`
	ID           int64        `json:"group_id"`
	Allow        string       `json:"allowlist_action"`
	Revision     int64        `json:"expected_pricing_revision"`
	Tiers        map[string]N `json:"tiers"`
	Owner        string       `json:"target_managed_by"`
}

type Payload struct {
	ReplacementModel string   `json:"replacement_model,omitempty"`
	PlazaNoticeDays  *int     `json:"plaza_notice_days,omitempty"`
	Model            Spec     `json:"model_spec"`
	SKUs             []SKU    `json:"skus"`
	Updates          []Update `json:"group_updates"`
	Dry              bool     `json:"dry_run_probe"`
}

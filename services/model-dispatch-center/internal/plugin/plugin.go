// Package plugin holds the wire-neutral part of the control plane.
package plugin

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"regexp"
	"time"
)

const (
	PlanPath    = "/api/v1/admin/dispatch/plan"
	ApprovalTTL = 4 * time.Hour
)

type DomainPlugin interface {
	Domain() string
	Normalize(raw UpstreamSnapshot) ([]Observation, error)
	Propose(ctx context.Context, obs []Observation, cur MainCatalog) ([]Proposal, error)
	Classify(p Proposal) RiskLevel
	PlanRequest(p Proposal, siteInstanceID string) (path string, body []byte, err error)
}

// Source and verification are domain-owned: the kernel compares only opaque identities and relative deltas.
type Source interface {
	DomainPlugin
	Fetch(context.Context, MainCatalog) (UpstreamSnapshot, error)
	Verify(Proposal, MainCatalog, map[string]int64) bool
	CheckPlan(Proposal, json.Number) error
}

// Remediator is optionally implemented by a Source to autonomously analyze a
// main-site plan blocker or policy conflict (e.g. via GPT-6.3) and produce a
// compliant L2 remediation proposal for human approval.
type Remediator interface {
	Remediate(ctx context.Context, obs []Observation, cur MainCatalog, prev Proposal, failure string) (Proposal, bool, error)
}

type RiskLevel int

const (
	L1 RiskLevel = iota + 1
	L2
	L3
)

type MainCatalog struct {
	CatalogState   string          `json:"catalog_state"`
	PolicyRevision json.RawMessage `json:"policy_revision"`
	// Local proof of the grants removed by a verified delisting. Never sent as wire fields.
	PriorDelist  json.RawMessage `json:"-"`
	Site         string          `json:"site_instance_id"`
	Revision     string          `json:"registry_revision_id"`
	Pointer      int64           `json:"pointer_version"`
	Changed      bool            `json:"changed"`
	Registry     json.RawMessage `json:"registry"`
	Groups       json.RawMessage `json:"video_groups"`
	Defaults     json.RawMessage `json:"llm_pricing_defaults"`
	USDToCNYRate json.Number     `json:"usd_to_cny_rate,omitempty"`
	MediaGroups  json.RawMessage `json:"media_groups,omitempty"`
}

type UpstreamSnapshot struct {
	Raw      json.RawMessage
	Catalog  MainCatalog
	Evidence []Evidence
}

type Evidence struct {
	URL, Domain, Hash, Summary string
	Official                   bool
}

const DailyPriceAuditPolicy = "daily_price_audit:"

type Observation struct {
	ReenableSKU, PriceSpike            bool     `json:",omitempty"`
	RestoreRes, CleanupKey, CleanupRes string   `json:",omitempty"`
	RetentionDays                      int      `json:",omitempty"`
	ArchiveSeen                        []string `json:",omitempty"`
	ShrinkRes                          string   `json:",omitempty"`
	SnapshotHash, Issue                string   `json:",omitempty"`
	ModelHasRawL3                      bool     `json:",omitempty"`
	ModelRawL3Issue                    string   `json:",omitempty"`
	Unavailable, NoVideo               []string `json:",omitempty"`
	Internal                           bool     `json:",omitempty"`
	Restore, Repair, Structural        bool     `json:",omitempty"`
	Policy, Capability, Presence       string   `json:",omitempty"`
	SKU, Model, Tier                   string
	NewModel                           bool
	Missing                            bool `json:",omitempty"`
	Costs, Previous                    []json.Number
	Detail                             json.RawMessage
	Risk                               RiskLevel
	Lower                              bool
}

func (o Observation) CapabilityFingerprint() string {
	if o.Capability != "" {
		return o.Capability
	}
	return Hash(o.Detail)
}

func (o Observation) EconomicFingerprint() string {
	var economic []string
	for _, costs := range [][]json.Number{o.Costs, o.Previous} {
		for _, n := range costs {
			economic = append(economic, Rat(n).RatString())
		}
		economic = append(economic, "|")
	}
	return Hash(JSON(economic))
}

type CardRow struct {
	Tier   string `json:"tier"`
	Before string `json:"before"`
	After  string `json:"after"`
	Cost   string `json:"cost"`
}

type CardView struct {
	GroupNote string    `json:"group_note,omitempty"`
	Rows      []CardRow `json:"rows,omitempty"`
	Notes     []string  `json:"notes,omitempty"`
	Attention []string  `json:"attention,omitempty"`
}

// CooldownFallback can remove optional discounts without recompilation or AI.
type CooldownFallback interface {
	StripOptionalDecreases(Proposal, MainCatalog) (Proposal, bool)
}

type Proposal struct {
	AIBlocked                          bool              `json:"-"` // transient scheduling hint, never an arbitration decision
	RepriceReasons                     map[string]string `json:",omitempty"`
	HoldUntilChange                    bool              `json:",omitempty"`
	QuarantinedSKUs, ApprovedSpikeSKUs []string          `json:",omitempty"`
	BatchID, Diff, Reason              string            `json:",omitempty"`
	RetailTiers                        []string          `json:",omitempty"`
	LadderTiers                        []string          `json:",omitempty"`
	RequiredLadderCuts                 []string          `json:",omitempty"` // model:tier#group, proven against a newly available higher tier
	PureArchive                        bool              `json:",omitempty"`
	Remediated                         bool              `json:",omitempty"`
	Deferred                           bool              `json:",omitempty"`
	Required                           int               `json:",omitempty"`
	IntentID                           int64             `json:",omitempty"`
	Kind, StructureHash, CostHash      string            `json:",omitempty"`
	Before                             json.RawMessage   `json:",omitempty"`
	View                               *CardView         `json:",omitempty"`
	ID, Domain, Action, Mode           string
	Observations                       []Observation
	Risk                               RiskLevel
	Summary                            string
	Video                              json.RawMessage `json:"video_payload,omitempty"`
	LLM                                json.RawMessage `json:"llm_payload,omitempty"`
	MediaPrice                         json.RawMessage `json:"media_price_payload,omitempty"`
}

func (p Proposal) Cleanup() bool {
	return p.Domain == "video.cc" && (p.Action == "cleanup_tiers" || p.Action == "archive_model")
}

func (p Proposal) Request(site string) (string, []byte, error) {
	m := map[string]any{"proposal_id": p.ID, "site_instance_id": site, "domain": p.Domain, "action": p.Action, "requested_mode": p.Mode, "required_capability": 1}
	switch p.Domain {
	case "video.cc":
		m["required_capability"] = max(1, p.Required)
		m["video_payload"] = p.Video
	case "llm":
		m["llm_payload"] = p.LLM
	case "media.price":
		m["media_price_payload"] = p.MediaPrice
	default:
		return "", nil, errors.New("unsupported domain")
	}
	b, e := json.Marshal(m)
	return PlanPath, b, e
}

type Plan struct {
	SpecHash   string          `json:"spec_hash"`
	Normalized json.RawMessage `json:"normalized_summary,omitempty"`
	ID         string          `json:"plan_id"`
	Site       string          `json:"site_instance_id"`
	Domain     string          `json:"domain"`
	Hash       string          `json:"plan_hash"`
	Expires    time.Time       `json:"expires_at"`
	Eligible   bool            `json:"l1_eligible"`
	Risk       string          `json:"effective_risk_level"`
	Gate       struct {
		OK bool `json:"ok"`
	} `json:"capability_gate"`
	Revisions json.RawMessage   `json:"revisions"`
	Factor    json.Number       `json:"min_effective_factor"`
	Dry       bool              `json:"dry_run_ok"`
	Blockers  []json.RawMessage `json:"blockers"`
	Errors    []json.RawMessage `json:"dry_run_errors"`
	Margin    json.RawMessage   `json:"margin_summary"`
}

type Approval struct {
	Channel string    `json:"channel"`
	Who     string    `json:"approver_id"`
	At      time.Time `json:"approved_at"`
	ID      string    `json:"card_action_id"`
}

func ID() string              { var b [16]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func Hash(data []byte) string { s := sha256.Sum256(data); return hex.EncodeToString(s[:]) }
func JSON(v any) json.RawMessage {
	b, e := json.Marshal(v)
	if e != nil {
		return nil
	}
	return b
}

func Strict(b []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e := d.Decode(out); e != nil {
		return e
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

var decimal = regexp.MustCompile(`^(0|[1-9][0-9]{0,11})(\.[0-9]{1,18})?$`)

// Invalid or negative inputs map to zero; monetary inputs must separately be positive.
func Rat(n json.Number) *big.Rat {
	if decimal.MatchString(string(n)) {
		r, ok := new(big.Rat).SetString(string(n))
		if ok {
			return r
		}
	}
	return new(big.Rat)
}

func Positive(n json.Number) bool { return Rat(n).Sign() > 0 }

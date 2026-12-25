package service

import (
	"cmp"
	"fmt"
	"math"
	"strings"
	"time"
)

func (e *MediaActivityEntry) NormalizeVideoOperation() {
	if (e.Operation != MediaActivityOpVideo && e.Operation != MediaActivityOpDigitalHuman) || !IsDigitalHumanVideoModel(e.Model) {
		return
	}
	e.Model = CanonicalDigitalHumanModel(e.Model)
	e.Operation = MediaActivityOpDigitalHuman
	e.OpLabel = MediaActivityOpName(e.Operation)
}

// These projections belong only to the admin activity read model, never to a
// studio job or the user-visible MediaActivityMeta persisted with every row.
type MediaActivityDigitalHumanDispatch struct {
	JobID                string                             `json:"-"`
	CreatedAt, UpdatedAt time.Time                          `json:"-"`
	JobPublicID          string                             `json:"job_public_id,omitempty"`
	Tier                 DigitalHumanTier                   `json:"tier,omitempty"`
	Model                string                             `json:"model,omitempty"`
	Seconds              int                                `json:"seconds,omitempty"`
	Resolution           string                             `json:"resolution,omitempty"`
	Size                 string                             `json:"size,omitempty"`
	InputKind            string                             `json:"input_kind,omitempty"`
	IsSegmented          bool                               `json:"is_segmented,omitempty"`
	State                string                             `json:"state,omitempty"`
	DispatchStage        string                             `json:"dispatch_stage,omitempty"`
	ActiveProvider       string                             `json:"active_provider,omitempty"`
	FinalProvider        string                             `json:"final_provider,omitempty"`
	ProviderLabel        string                             `json:"provider_label,omitempty"`
	ExternalJobID        string                             `json:"external_job_id,omitempty"`
	ReviewReason         string                             `json:"review_reason,omitempty"`
	FailureCode          string                             `json:"failure_code,omitempty"`
	GPUName              string                             `json:"gpu_name,omitempty"`
	GPUPoolHint          string                             `json:"gpu_pool_hint,omitempty"`
	GPUConfirmed         bool                               `json:"gpu_confirmed,omitempty"`
	WorkerName           string                             `json:"worker_name,omitempty"`
	ColdStart            bool                               `json:"cold_start,omitempty"`
	ColabLiveStage       string                             `json:"colab_live_stage,omitempty"`
	ProviderStartedAt    *time.Time                         `json:"provider_started_at,omitempty"`
	ElapsedSec           int                                `json:"elapsed_sec,omitempty"`
	TotalElapsedSec      int                                `json:"total_elapsed_sec,omitempty"`
	EstimatedSec         int                                `json:"estimated_sec,omitempty"`
	EstimatedMinSec      int                                `json:"estimated_min_sec,omitempty"`
	EstimatedMaxSec      int                                `json:"estimated_max_sec,omitempty"`
	RemainingMinSec      int                                `json:"remaining_min_sec,omitempty"`
	RemainingMaxSec      int                                `json:"remaining_max_sec,omitempty"`
	Overdue              bool                               `json:"overdue,omitempty"`
	EstimateBasis        string                             `json:"estimate_basis,omitempty"`
	FallbackTrace        []MediaActivityDigitalHumanAttempt `json:"fallback_trace,omitempty"`
	Segments             []MediaActivityDigitalHumanSegment `json:"segments,omitempty"`
}

type MediaActivityDigitalHumanAttempt struct {
	SegmentIndex  *int       `json:"segment_index,omitempty"`
	Provider      string     `json:"provider,omitempty"`
	Status        string     `json:"status,omitempty"`
	Code          string     `json:"code,omitempty"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	EndedAt       *time.Time `json:"ended_at,omitempty"`
	DurationMs    int64      `json:"duration_ms,omitempty"`
	GPUName       string     `json:"gpu_name,omitempty"`
	WorkerName    string     `json:"worker_name,omitempty"`
	ColdStart     bool       `json:"cold_start,omitempty"`
	ExternalJobID string     `json:"external_job_id,omitempty"`
}

type MediaActivityDigitalHumanSegment struct {
	Index    int    `json:"index"`
	State    string `json:"state,omitempty"`
	Provider string `json:"provider,omitempty"`
	GPUName  string `json:"gpu_name,omitempty"`
	StartMS  int    `json:"start_ms,omitempty"`
	EndMS    int    `json:"end_ms,omitempty"`
}

func (d MediaActivityDigitalHumanDispatch) InProgress() bool {
	return d.State == "pending" || d.State == "submitting"
}

func (d MediaActivityDigitalHumanDispatch) ActiveRequestID() string {
	if !d.IsSegmented {
		return d.JobID
	}
	for i := len(d.FallbackTrace) - 1; i >= 0; i-- {
		a := d.FallbackTrace[i]
		if a.Provider == d.ActiveProvider && a.SegmentIndex != nil && a.EndedAt == nil {
			return fmt.Sprintf("%s_s%02d", d.JobID, *a.SegmentIndex)
		}
	}
	return ""
}

// Apply a read-only probe to the active hop, not other parallel Colab workers.
func (d *MediaActivityDigitalHumanDispatch) ApplyLiveStatus(live *DigitalHumanColabLiveStatus, now time.Time) {
	d.GPUName = cmp.Or(live.GPUName, d.GPUName)
	d.WorkerName = cmp.Or(live.WorkerName, d.WorkerName)
	d.ColabLiveStage = live.Stage
	d.ColdStart = d.ColdStart || live.ColdStart
	if d.ProviderStartedAt == nil {
		d.ProviderStartedAt = live.StartedAt
	}
	for i := len(d.FallbackTrace) - 1; i >= 0; i-- {
		hop := &d.FallbackTrace[i]
		if hop.Provider != d.ActiveProvider || hop.EndedAt != nil {
			continue
		}
		hop.GPUName, hop.WorkerName, hop.ColdStart = d.GPUName, d.WorkerName, d.ColdStart
		if hop.SegmentIndex != nil {
			for j := range d.Segments {
				if d.Segments[j].Index == *hop.SegmentIndex {
					d.Segments[j].GPUName = d.GPUName
				}
			}
		}
		break
	}
	*d = EstimateDigitalHumanDuration(*d, now)
}

func dhFixedGPU(provider string, engine DigitalHumanEngine, configured, size string) string {
	switch provider {
	case "modal":
		if engine == DigitalHumanLatentSync {
			return "NVIDIA L4"
		}
		return "NVIDIA H100 80GB"
	case "runninghub":
		if resolveRunningHubInstanceType(configured, size) == "plus" {
			return "48GB GPU (plus)"
		}
		return "24GB GPU (default)"
	}
	return ""
}

// dhDurationRange returns nominal fast/slow estimates before the ±20% band.
func dhDurationRange(tier DigitalHumanTier, resolution, provider, gpu string, seconds float64) (float64, float64, string) {
	rate := func(setup, perSec float64) float64 { return setup + perSec*seconds }
	fixed := func(s float64) (float64, float64, string) { return s, s, gpu }
	if tier == DigitalHumanTierD1 {
		return rate(30, 1.5), rate(90, 3), "HeyGen Avatar 6 参考区间"
	}
	if tier == DigitalHumanTierC1 {
		return rate(45, 1.5), rate(90, 2.5), "Vidu S3 参考区间"
	}
	card := strings.ToUpper(gpu)
	if tier == DigitalHumanTierA1 {
		switch {
		case provider == "modal":
			// Modal's L4 image has preloaded weights, unlike a fresh Colab runtime.
			return fixed(rate(90, 55))
		case provider == "runninghub":
			return fixed(rate(60, 45))
		case strings.Contains(card, "H100"):
			return fixed(rate(240, 35))
		case strings.Contains(card, "A100"):
			return fixed(rate(240, 50))
		case strings.Contains(card, "G4"):
			return fixed(rate(240, 75))
		case strings.Contains(card, "L4"):
			return fixed(rate(240, 110))
		case provider == "colab_l4":
			return rate(240, 50), rate(240, 110), "Colab 通用池（A100 ~ L4 区间）"
		default:
			return rate(240, 35), rate(240, 110), "A1 参考区间 H100 ~ L4"
		}
	}
	if tier == DigitalHumanTierB1 {
		seconds *= 1.45
	}
	switch resolution {
	case "720p":
		seconds *= 1.65
	case "1080p":
		seconds *= 2.4
	}
	switch {
	case provider == "runninghub":
		if strings.Contains(card, "PLUS") || strings.Contains(card, "48GB") {
			return fixed(rate(40, 18*.85))
		}
		return fixed(rate(40, 18))
	case strings.Contains(card, "H100"):
		return fixed(rate(90, 30))
	case strings.Contains(card, "A100"):
		return fixed(rate(180, 55))
	case strings.Contains(card, "G4"):
		return fixed(rate(180, 85))
	case provider == "colab_big":
		return rate(90, 30), rate(180, 85), "Colab 大卡池（H100 ~ G4 区间）"
	default:
		return rate(90, 30), rate(180, 85), "B1 参考区间 H100 ~ G4"
	}
}

// EstimateDigitalHumanDuration is deterministic and only changes a copy of the
// read model. Neither billing nor dispatch timeouts depend on this estimate.
func EstimateDigitalHumanDuration(d MediaActivityDigitalHumanDispatch, now time.Time) MediaActivityDigitalHumanDispatch {
	if d.Tier == "" {
		spec, _ := DigitalHumanModelSpecFor(d.Model)
		d.Tier = spec.Tier
	}
	if !d.InProgress() {
		d.DispatchStage = d.State
		if !d.UpdatedAt.IsZero() {
			now = d.UpdatedAt
		}
	} else if d.DispatchStage == "" {
		d.DispatchStage = "preparing"
	}
	if d.FinalProvider == "segmented" {
		d.FinalProvider = ""
	}
	d.ActiveProvider = cmp.Or(d.ActiveProvider, d.FinalProvider)
	if d.InProgress() {
		d.FinalProvider = ""
	} else if d.State == "completed" && !d.IsSegmented {
		d.FinalProvider = cmp.Or(d.FinalProvider, d.ActiveProvider)
		d.ActiveProvider = d.FinalProvider
	}
	p := d.ActiveProvider
	d.ProviderLabel = map[string]string{
		"colab_l4": "Google Colab (通用池)", "colab_big": "Google Colab (大卡池)",
		"modal": "Modal", "runninghub": "RunningHub", "ppio": "PPIO", "ai302": "302.ai", "vidu": "Vidu Official (S3)", "heygen": "HeyGen Official (Avatar 6)",
	}[p]
	d.GPUName = cmp.Or(d.GPUName, dhFixedGPU(p, dhEngineForTier(d.Tier), "", d.Size))
	d.GPUConfirmed = d.GPUName != ""
	d.GPUPoolHint = ""
	if !d.GPUConfirmed {
		switch p {
		case "colab_l4":
			d.GPUPoolHint = "L4 / A100 / G4 / H100"
		case "colab_big":
			d.GPUPoolHint = "A100 / G4 / H100"
		}
	}
	if !d.CreatedAt.IsZero() {
		d.TotalElapsedSec = max(0, int(now.Sub(d.CreatedAt).Seconds()))
	}
	d.ElapsedSec = d.TotalElapsedSec
	if d.ProviderStartedAt != nil {
		d.ElapsedSec = max(0, int(now.Sub(*d.ProviderStartedAt).Seconds()))
	}
	lo, hi, basis := dhDurationRange(d.Tier, d.Resolution, p, d.GPUName, float64(d.Seconds))
	d.EstimateBasis = fmt.Sprintf("%s · %s · %ds · %s", basis, d.Tier, d.Seconds, d.Resolution)
	elapsed := d.ElapsedSec
	if d.IsSegmented || (!digitalHumanNativeLongClipModel(d.Model) && d.Seconds > 60) {
		// Use actual windows (including overlap) when available. Before planning,
		// approximate the stitcher's default 40s windows and two V2V slots.
		n := len(d.Segments)
		if n == 0 {
			n = max(1, (d.Seconds+39)/40)
		}
		slots := 2
		if d.InputKind == DigitalHumanInputPortraitImage {
			slots = 1
		}
		lo, hi = 45, 45
		for i := 0; i < n; i += slots {
			var batchLo, batchHi float64
			for j := i; j < min(i+slots, n); j++ {
				seconds := float64(d.Seconds) / float64(n)
				provider, gpu := p, d.GPUName
				if j < len(d.Segments) {
					seg := d.Segments[j]
					if seg.EndMS > seg.StartMS {
						seconds = float64(seg.EndMS-seg.StartMS) / 1000
					}
					if seg.Provider != "" && seg.Provider != p {
						provider, gpu = seg.Provider, dhFixedGPU(seg.Provider, dhEngineForTier(d.Tier), "", d.Size)
					}
					gpu = cmp.Or(seg.GPUName, gpu)
				}
				a, b, _ := dhDurationRange(d.Tier, d.Resolution, provider, gpu, seconds)
				batchLo, batchHi = math.Max(batchLo, a), math.Max(batchHi, b)
			}
			lo += batchLo
			hi += batchHi
		}
		elapsed = d.TotalElapsedSec
		d.EstimateBasis += fmt.Sprintf(" · %d 段 / %d 批（按并发 %d）+ 45s 拼接", n, (n+slots-1)/slots, slots)
	}
	d.EstimatedSec = int(math.Round((lo + hi) / 2))
	d.EstimatedMinSec = int(math.Round(lo * .8))
	d.EstimatedMaxSec = int(math.Round(hi * 1.2))
	d.RemainingMinSec, d.RemainingMaxSec, d.Overdue = 0, 0, false
	if d.InProgress() {
		d.RemainingMinSec = max(0, d.EstimatedMinSec-elapsed)
		d.RemainingMaxSec = max(0, d.EstimatedMaxSec-elapsed)
		d.Overdue = elapsed > d.EstimatedMaxSec
	}
	return d
}

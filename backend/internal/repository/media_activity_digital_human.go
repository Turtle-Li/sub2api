package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// One admin-only lookup per page. Scope every alias by owner, even for UUIDs.
func hydrateDigitalHumanActivity(ctx context.Context, tx *sql.Tx, items []service.MediaActivityEntry, detail bool) {
	type key struct {
		user     int64
		resource string
	}
	var ids []string
	targets := map[key][]int{}
	for i, e := range items {
		if e.Operation != service.MediaActivityOpDigitalHuman || e.ResourceID == "" {
			continue
		}
		k := key{e.UserID, e.ResourceID}
		ids = append(ids, e.ResourceID)
		targets[k] = append(targets[k], i)
	}
	if len(ids) == 0 {
		return
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text, public_id, COALESCE(studio_request_id::text,''), user_id,
  tier, model, seconds, resolution, size, input_kind, is_segmented, state, dispatch_stage,
  active_provider, provider, COALESCE(native_id,''), review_reason, failure_code, gpu_name, worker_name,
  cold_start, provider_started_at, created_at, updated_at, fallback_trace
  FROM digital_human_video_jobs WHERE studio_request_id::text = ANY($1) OR public_id = ANY($1) OR id::text = ANY($1)`, pq.Array(ids))
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()
	now := time.Now().UTC()
	for rows.Next() {
		var d service.MediaActivityDigitalHumanDispatch
		var studio string
		var uid int64
		var raw []byte
		if rows.Scan(&d.JobID, &d.JobPublicID, &studio, &uid, &d.Tier, &d.Model,
			&d.Seconds, &d.Resolution, &d.Size, &d.InputKind, &d.IsSegmented, &d.State,
			&d.DispatchStage, &d.ActiveProvider, &d.FinalProvider, &d.ExternalJobID,
			&d.ReviewReason, &d.FailureCode, &d.GPUName, &d.WorkerName, &d.ColdStart,
			&d.ProviderStartedAt, &d.CreatedAt, &d.UpdatedAt, &raw) != nil {
			continue
		}
		_ = json.Unmarshal(raw, &d.FallbackTrace)
		for _, alias := range []string{studio, d.JobPublicID, d.JobID} {
			for _, i := range targets[key{uid, alias}] {
				copied := d
				// ApplyLiveStatus also updates the active hop in place.
				copied.FallbackTrace = slices.Clone(d.FallbackTrace)
				items[i].DigitalHumanDispatch = &copied
			}
		}
	}
	_ = rows.Close()
	for i := range items {
		d := items[i].DigitalHumanDispatch
		if d == nil {
			continue
		}
		if detail && d.IsSegmented {
			d.Segments = activitySegments(ctx, tx, d.JobID)
		}
		*d = service.EstimateDigitalHumanDuration(*d, now)
	}
}

func activitySegments(ctx context.Context, tx *sql.Tx, id string) []service.MediaActivityDigitalHumanSegment {
	rows, err := tx.QueryContext(ctx, `SELECT seg_index,state,COALESCE(NULLIF(active_provider,''),provider),gpu_name,start_ms,end_ms
 FROM digital_human_video_segments WHERE parent_job_id=$1 ORDER BY seg_index`, id)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var result []service.MediaActivityDigitalHumanSegment
	for rows.Next() {
		var s service.MediaActivityDigitalHumanSegment
		if rows.Scan(&s.Index, &s.State, &s.Provider, &s.GPUName, &s.StartMS, &s.EndMS) != nil {
			return nil
		}
		result = append(result, s)
	}
	if rows.Err() != nil {
		return nil
	}
	return result
}

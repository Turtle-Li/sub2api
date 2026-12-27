package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	publicationPending        = "COMMITTED_VERIFYING"
	publicationVerified       = "VERIFIED"
	publicationRolledBack     = "ROLLED_BACK"
	publicationRollbackFailed = "ROLLBACK_FAILED"
)

// An internal proof travels atomically with the commit, not with the response.
// Hash only fields written by this publication (not group names or timestamps).
type publicationProof struct {
	MediaPrice *mediaPriceProof `json:"media_price,omitempty"`

	Reverted []string         `json:"reverted,omitempty"`
	Registry string           `json:"registry,omitempty"`
	Groups   map[int64]string `json:"groups,omitempty"`
	LLM      *dispatchLLM     `json:"llm,omitempty"`
	Pricing  string           `json:"pricing,omitempty"`
}

func groupProof(g dispatchGroup) string { return ccHash([]any{g.Revision, g.Allow, g.Cards}) }
func newPublicationProof(r *registrySnapshot, after map[int64]dispatchGroup, l *dispatchLLM, prices llmPublication) publicationProof {
	if l != nil {
		return publicationProof{LLM: l, Pricing: ccHash(prices)}
	}
	p := publicationProof{Registry: ccHash(r.payload), Groups: map[int64]string{}}
	for id, g := range after {
		p.Groups[id] = groupProof(g)
	}
	return p
}

func provePublication(ctx context.Context, q dispatchDB, site, key string, res dispatchResult) (bool, error) {
	var raw []byte
	var domain string
	if err := q.QueryRowContext(ctx, `SELECT verification,domain FROM dispatch_idempotency WHERE site_instance_id=$1 AND idempotency_key=$2`, site, key).Scan(&raw, &domain); err != nil {
		return false, err
	}
	var proof publicationProof
	if len(raw) > 0 && json.Unmarshal(raw, &proof) != nil {
		return false, revisionConflict()
	}
	if strings.HasPrefix(domain, "media.price:") {
		if proof.MediaPrice == nil {
			return false, nil
		}
		return proof.MediaPrice.verify(ctx, q, res, false)
	}
	if proof.LLM != nil {
		actual, err := readLLMPublication(ctx, q, proof.LLM, false)
		return err == nil && actual.matches(proof.LLM) && ccHash(actual) == proof.Pricing, err
	}
	i, err := identity(ctx, q)
	if err != nil || i.Site != site || i.Revision != res.New || i.Version != res.Version {
		return false, err
	}
	r, err := loadRegistry(ctx, q, res.New, res.Version)
	if err != nil {
		return false, err
	}
	if len(raw) == 0 && strings.HasPrefix(domain, "video.cc:") {
		// Legacy apply records have a digest-checked immutable revision and its
		// complete publication. Never infer an old rollback/LLM write from a pointer.
		var groups map[int64]dispatchGroup
		if err = q.QueryRowContext(ctx, `SELECT result_groups FROM dispatch_publications WHERE revision_id=$1`, res.New).Scan(&raw); err != nil {
			return false, err
		}
		if json.Unmarshal(raw, &groups) != nil || groups == nil {
			return false, nil
		}
		proof = newPublicationProof(r, groups, nil, llmPublication{})
	}
	if proof.Registry != ccHash(r.payload) || len(proof.Groups) != len(res.Groups) {
		return false, nil
	}
	if len(proof.Groups) == 0 {
		return true, nil
	}
	groups, err := dispatchGroups(ctx, q, false)
	if err != nil {
		return false, err
	}
	for id, hash := range proof.Groups {
		if g, ok := groups[id]; !ok || groupProof(g) != hash {
			return false, nil
		}
	}
	return true, nil
}

// Only legacy responses without an explicit status use snapshot proof.
// For current writes the verifier owns the terminal CAS, including rollback.
func (d *DispatchRuntime) publication(ctx context.Context, site, key string) (any, error) {
	if strings.TrimSpace(key) == "" || len(key) > 160 {
		return nil, invalidDispatch()
	}
	tx, err := d.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var raw []byte
	var at time.Time
	key = "write:" + key
	err = tx.QueryRowContext(ctx, `SELECT response_json,COALESCE(updated_at,created_at) FROM dispatch_idempotency WHERE site_instance_id=$1 AND idempotency_key=$2`, site, key).Scan(&raw, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return dispatchResult{Status: "NOT_FOUND", Groups: map[string]int64{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var res dispatchResult
	if json.Unmarshal(raw, &res) != nil || !res.Applied {
		return nil, revisionConflict()
	}
	res.Updated = &at
	if res.Status != "" {
		if res.Status != publicationVerified {
			res.Verified = false
		}
		return res, nil
	}
	if res.Verified {
		res.Status = publicationVerified
	} else {
		res.Status = publicationPending
		ok, e := provePublication(ctx, tx, site, key, res)
		if e != nil {
			return nil, e
		}
		if ok {
			res.Status, res.Verified = publicationVerified, true
		}
	}
	return res, nil
}

func savePublicationStatus(ctx context.Context, q registryReader, site, key, status string) error {
	var done bool
	err := q.QueryRowContext(ctx, `WITH done AS (
 UPDATE dispatch_idempotency SET updated_at=clock_timestamp(),response_json=response_json||jsonb_build_object('status',$3::text,'readback_verified',$3::text='VERIFIED') WHERE site_instance_id=$1 AND idempotency_key=$2 AND COALESCE(response_json->>'status','COMMITTED_VERIFYING')='COMMITTED_VERIFYING' RETURNING verification), reverted AS (
 UPDATE dispatch_idempotency SET updated_at=clock_timestamp(),response_json=response_json||'{"status":"ROLLED_BACK","readback_verified":false}'::jsonb
 WHERE site_instance_id=$1 AND domain LIKE 'video.cc:%' AND $3::text='VERIFIED' AND response_json->>'new_registry_revision_id' IN (SELECT jsonb_array_elements_text(verification->'reverted') FROM done)) SELECT EXISTS(SELECT 1 FROM done)`, site, key, status).Scan(&done)
	if err != nil {
		return err
	}
	if !done {
		return revisionConflict()
	}
	return nil
}

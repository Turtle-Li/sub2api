package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"entgo.io/ent/dialect"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const bundleProfileFields = `id,code,name,description,enabled,is_builtin,priority,match_rules,filter_policy,revision`

func scanBundleProfile(scanner interface{ Scan(...any) error }) (service.BundleClientProfile, error) {
	var p service.BundleClientProfile
	var match, filter []byte
	err := scanner.Scan(&p.ID, &p.Code, &p.Name, &p.Description, &p.Enabled, &p.Builtin, &p.Priority, &match, &filter, &p.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return p, service.ErrBundleProfileNotFound
	}
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(match, &p.Match); err != nil {
		return p, err
	}
	if err = json.Unmarshal(filter, &p.Filter); err != nil {
		return p, err
	}
	p.NormalizeArrays()
	return p, nil
}

func (r *apiKeyRepository) BundleProfiles(ctx context.Context) ([]service.BundleClientProfile, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT `+bundleProfileFields+` FROM bundle_client_model_profiles ORDER BY priority,id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := []service.BundleClientProfile{}
	for rows.Next() {
		p, err := scanBundleProfile(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

func (r *apiKeyRepository) SaveBundleProfile(ctx context.Context, id int64, p service.BundleClientProfile) (service.BundleClientProfile, error) {
	var result service.BundleClientProfile
	err := r.bundleTx(ctx, func(tx *sql.Tx) error {
		if id != 0 {
			original, err := scanBundleProfile(tx.QueryRowContext(ctx, `SELECT `+bundleProfileFields+` FROM bundle_client_model_profiles WHERE id=$1`, id))
			if err != nil {
				return err
			}
			if p.Revision != 0 && p.Revision != original.Revision {
				return service.ErrBundleConflict
			}
			if p.Code == "" {
				p.Code = original.Code
			}
			if original.Builtin && p.Code != original.Code {
				return service.ErrBundleProfile
			}
		}
		var err error
		result, err = saveBundleProfile(ctx, tx, id, p)
		return err
	})
	return result, err
}

func saveBundleProfile(ctx context.Context, tx *sql.Tx, id int64, p service.BundleClientProfile) (service.BundleClientProfile, error) {
	if err := p.Validate(); err != nil {
		return p, err
	}
	p.NormalizeArrays()
	match, _ := json.Marshal(p.Match)
	filter, _ := json.Marshal(p.Filter)
	common := []any{p.Code, p.Name, p.Description, p.Enabled, p.Priority, string(match), string(filter)}
	var row *sql.Row
	if id == 0 {
		row = tx.QueryRowContext(ctx, `INSERT INTO bundle_client_model_profiles(code,name,description,enabled,priority,match_rules,filter_policy)
			VALUES($1,$2,$3,$4,$5,$6::jsonb,$7::jsonb) RETURNING `+bundleProfileFields, common...)
	} else {
		row = tx.QueryRowContext(ctx, `UPDATE bundle_client_model_profiles SET code=$1,name=$2,description=$3,enabled=$4,priority=$5,match_rules=$6::jsonb,filter_policy=$7::jsonb,revision=revision+1,updated_at=clock_timestamp() WHERE id=$8 RETURNING `+bundleProfileFields, append(common, id)...)
	}
	result, err := scanBundleProfile(row)
	var constraint *pq.Error
	if errors.As(err, &constraint) && (constraint.Code == "23505" || constraint.Code == "22001") {
		return result, service.ErrBundleProfile
	}
	return result, err
}

func (r *apiKeyRepository) ResetBundleProfile(ctx context.Context, id int64) (service.BundleClientProfile, error) {
	var result service.BundleClientProfile
	err := r.bundleTx(ctx, func(tx *sql.Tx) error {
		current, err := scanBundleProfile(tx.QueryRowContext(ctx, `SELECT `+bundleProfileFields+` FROM bundle_client_model_profiles WHERE id=$1`, id))
		if err != nil {
			return err
		}
		preset, ok := service.DefaultBundleClientProfile(current.Code)
		if !current.Builtin || !ok {
			return service.ErrBundleProfile
		}
		result, err = saveBundleProfile(ctx, tx, id, preset)
		return err
	})
	return result, err
}

func (r *apiKeyRepository) DeleteBundleProfile(ctx context.Context, id int64) error {
	return r.bundleTx(ctx, func(tx *sql.Tx) error {
		p, err := scanBundleProfile(tx.QueryRowContext(ctx, `SELECT `+bundleProfileFields+` FROM bundle_client_model_profiles WHERE id=$1`, id))
		if err != nil {
			return err
		}
		if p.Builtin {
			return service.ErrBundleBuiltinProfileDelete
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM bundle_client_model_profiles WHERE id=$1`, id)
		return err
	})
}

func (r *apiKeyRepository) BundleKeyScopes(ctx context.Context, id int64) ([]string, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT allowed_capabilities FROM api_key_capability_scopes WHERE api_key_id=$1`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return []string{}, rows.Err()
	}
	var data []byte
	if err = rows.Scan(&data); err != nil {
		return nil, err
	}
	var scopes []string
	if err = json.Unmarshal(data, &scopes); err != nil {
		return nil, err
	}
	slices.Sort(scopes)
	return scopes, nil
}

type bundleScopeWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func writeBundleKeyScope(ctx context.Context, exec bundleScopeWriter, keyID int64, caps []string) error {
	if len(caps) > 6 {
		return service.ErrBundleCapabilityDenied
	}
	var err error
	if len(caps) == 0 {
		_, err = exec.ExecContext(ctx, `DELETE FROM api_key_capability_scopes WHERE api_key_id=$1`, keyID)
	} else {
		caps = slices.Clone(caps)
		slices.Sort(caps)
		caps = slices.Compact(caps)
		payload, _ := json.Marshal(caps)
		_, err = exec.ExecContext(ctx, `INSERT INTO api_key_capability_scopes(api_key_id,allowed_capabilities) VALUES($1,$2::jsonb)
			ON CONFLICT(api_key_id) DO UPDATE SET allowed_capabilities=EXCLUDED.allowed_capabilities,updated_at=clock_timestamp()`, keyID, string(payload))
	}
	if mapped := bundleBindingError(err); mapped != nil {
		return mapped
	}
	return err
}

func bundleBindingError(err error) error {
	var pg *pq.Error
	if errors.As(err, &pg) {
		switch pg.Constraint {
		case "virtual_bundle_key_binding":
			return service.ErrBundleDisabled
		case "virtual_bundle_key_scope":
			return service.ErrBundleCapabilityDenied
		case "virtual_bundle_no_subscription":
			return service.ErrBundleSubscription
		}
	}
	// Ent can flatten a CHECK violation to its ConstraintError message.
	if err != nil {
		switch {
		case strings.Contains(err.Error(), `"virtual_bundle_key_binding"`):
			return service.ErrBundleDisabled
		case strings.Contains(err.Error(), `"virtual_bundle_key_scope"`):
			return service.ErrBundleCapabilityDenied
		}
	}
	return nil
}

func (r *apiKeyRepository) attachBundleKeyScopes(ctx context.Context, keys []service.APIKey) error {
	if r.sql == nil || r.client.Driver().Dialect() != dialect.Postgres || len(keys) == 0 {
		return nil
	}
	ids := make([]int64, len(keys))
	for i := range keys {
		ids[i] = keys[i].ID
	}
	rows, err := r.sql.QueryContext(ctx, `SELECT api_key_id,allowed_capabilities FROM api_key_capability_scopes WHERE api_key_id=ANY($1)`, pq.Array(ids))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	read := make(map[int64][]string)
	for rows.Next() {
		var id int64
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		var scopes []string
		if err = json.Unmarshal(data, &scopes); err != nil {
			return err
		}
		read[id] = scopes
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range keys {
		keys[i].AllowedCapabilities = read[keys[i].ID]
	}
	return nil
}

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2api-model-dispatch-center/internal/plugin"
)

type spikeDecision struct {
	EC       string `json:"ec"`
	Cap      string `json:"cap,omitempty"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	At       int64  `json:"at"`
}

func spikeKey(source, key string) string { return "spike-decision:" + source + ":" + key }

// Match the approved observation, not the latest poll. Legacy decisions without
// a capability fingerprint retain their economic-only match.
func MatchSpikeDecision(tx *sql.Tx, source, key, ec, cap string, eligible bool) (bool, error) {
	var raw string
	err := tx.QueryRow(`SELECT value FROM meta WHERE key=?`, spikeKey(source, key)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var d spikeDecision
	if eligible && json.Unmarshal([]byte(raw), &d) == nil && d.Decision == "keep_quarantined" && d.EC == ec {
		if d.Cap == "" || d.Cap == cap {
			return true, nil
		}
		if !strings.HasPrefix(d.Cap, "cap2:") && strings.HasPrefix(cap, "cap2:") {
			d.Cap = cap
			err = one(tx.Exec(`UPDATE meta SET value=? WHERE key=?`, string(plugin.JSON(d)), spikeKey(source, key)))
			return err == nil, err
		}
	}
	_, err = tx.Exec(`DELETE FROM meta WHERE key=?`, spikeKey(source, key))
	return false, err
}

func recordSpikeQuarantines(tx *sql.Tx, source, model string, obs []plugin.Observation, skus []string, reason string, now time.Time) ([]string, error) {
	var fresh []string
	for _, o := range obs {
		if o.Model != model || !slices.Contains(skus, o.SKU) {
			continue
		}
		key := model + "|" + o.SKU
		d := spikeDecision{
			EC: o.EconomicFingerprint(), Cap: o.CapabilityFingerprint(),
			Decision: "keep_quarantined", Reason: reason, At: now.Unix(),
		}
		if _, err := tx.Exec(`UPDATE sku_stability_state SET quarantined=1 WHERE source=? AND sku=?`, source, key); err != nil {
			return nil, err
		}
		r, err := tx.Exec(`INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value
   WHERE json_extract(value,'$.ec') IS NOT ? OR coalesce(json_extract(value,'$.cap'),'') IS NOT ?
      OR json_extract(value,'$.decision') IS NOT 'keep_quarantined'`, spikeKey(source, key), string(plugin.JSON(d)), d.EC, d.Cap)
		if err != nil {
			return nil, err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n > 0 {
			fresh = append(fresh, o.SKU)
		}
	}
	return fresh, nil
}

func (s *Store) RecordSpikeQuarantines(source, model string, obs []plugin.Observation, skus []string, reason string, now time.Time) (newlyRecorded []string, err error) {
	err = s.Transaction(func(tx *sql.Tx) error {
		var e error
		newlyRecorded, e = recordSpikeQuarantines(tx, source, model, obs, skus, reason, now)
		return e
	})
	if err != nil {
		return nil, err
	}
	return newlyRecorded, nil
}

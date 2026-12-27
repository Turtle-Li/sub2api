package rewards

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestChallengeRejectReasons(t *testing.T) {
	const id = "d58e6101-7a3e-41b1-8351-0fc14895c230"
	now := time.Now().UTC()
	client := RewardClient{IP: "192.0.2.1", UASHA256: "private-ua-hash"}
	valid := rewardChallenge{ID: id, UserID: 42, Action: "checkin", IP: client.IP, UAHash: client.UASHA256, Created: now.Add(-time.Second)}
	var logs bytes.Buffer
	tx := &rewardTx{uid: 42, date: rewardCalendar{now: now}, service: &RewardsService{log: slog.New(slog.NewJSONHandler(&logs, nil))}}
	check := func(err error, reason string) map[string]any {
		t.Helper()
		if err != errRewardChallenge || *err.(*rewardError) != (rewardError{400, "INVALID_CHALLENGE", "Challenge is missing, expired or already used"}) {
			t.Fatalf("unexpected external error: %v", err)
		}
		var event map[string]any
		if json.Unmarshal(logs.Bytes(), &event) != nil || event["level"] != "WARN" || event["action"] != "checkin" || event["reason"] != reason {
			t.Fatalf("expected %s warning, got %s", reason, logs.String())
		}
		for _, secret := range []string{id, "invalid-id", client.UASHA256, "other-ua"} {
			if strings.Contains(logs.String(), secret) {
				t.Fatal("challenge identifier or UA leaked to log")
			}
		}
		logs.Reset()
		return event
	}
	check(tx.consumeProof(context.Background(), client, "checkin", RewardProof{ChallengeID: "invalid-id"}, true), "invalid_uuid")
	check(tx.validateChallenge(client, "checkin", id, nil, sql.ErrNoRows), "missing_or_expired")
	check(tx.validateChallenge(client, "checkin", id, []byte("{"), nil), "corrupt_payload")
	validate := func(ch rewardChallenge) error {
		raw, err := json.Marshal(ch)
		if err != nil {
			t.Fatal(err)
		}
		return tx.validateChallenge(client, "checkin", id, raw, nil)
	}
	ch := valid
	ch.UserID++
	ch.IP = "192.0.2.2"
	ch.UAHash = "other-ua"
	check(validate(ch), "identity_mismatch")
	ch.UserID = valid.UserID
	event := check(validate(ch), "ip_mismatch")
	if event["challenge_ip"] != ch.IP || event["request_ip"] != client.IP {
		t.Fatal("missing IP mismatch diagnostics")
	}
	ch.IP = valid.IP
	check(validate(ch), "ua_mismatch")
	for _, age := range []time.Duration{-time.Millisecond, rewardChallengeLife} {
		ch = valid
		ch.Created = now.Add(-age)
		if check(validate(ch), "age_out_of_range")["age_ms"] != float64(age.Milliseconds()) {
			t.Fatal("wrong challenge age")
		}
	}
	if err := validate(valid); err != nil {
		t.Fatal(err)
	}
	tx.config.AntiAbuse.MinChallengeDelayMS = 1500
	if err := validate(valid); err == nil || err.(*rewardError).Reason != "CHALLENGE_TOO_EARLY" {
		t.Fatalf("lost minimum delay check: %v", err)
	}
	if err := tx.validateChallenge(client, "checkin", id, nil, sql.ErrTxDone); err != sql.ErrTxDone || logs.Len() != 0 {
		t.Fatal("database failures, early and valid proofs must not log invalid challenge warnings")
	}
	if err := (*rewardTx)(nil).logChallengeReject("checkin", "invalid_uuid"); err != errRewardChallenge {
		t.Fatal("missing logger changed error")
	}
}

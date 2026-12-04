package middleware

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
)

const ExtAssertionHeader = "X-Sub2-Ext-Assertion"

type ExtAssertion struct {
	V                  int               `json:"v"`
	Authed             bool              `json:"authed"`
	UserID             int64             `json:"user_id"`
	Role               string            `json:"role"`
	RestrictedAdmin    bool              `json:"restricted_admin"`
	MembershipLevel    int               `json:"membership_level"`
	TotalRecharged     string            `json:"total_recharged"`
	MembershipTierName string            `json:"membership_tier_name"`
	AllowedGroupIDs    []int64           `json:"allowed_group_ids"`
	GroupRates         map[int64]float64 `json:"group_rates"`
	ClientIP           string            `json:"client_ip"`
	UASHA256           string            `json:"ua_sha256"`
}

func EncodeExtAssertion(a ExtAssertion) (headerVal string, onBehalfOf string, err error) {
	data, err := json.Marshal(a)
	if err != nil {
		return "", "", err
	}
	headerVal = base64.RawURLEncoding.EncodeToString(data)
	digest := sha256.Sum256([]byte(headerVal))
	return headerVal, "a1:" + base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

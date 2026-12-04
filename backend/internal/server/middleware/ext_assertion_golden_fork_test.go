package middleware

import (
	"encoding/base64"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
)

const (
	extGoldenJSON    = `{"v":1,"authed":true,"user_id":42,"role":"user","restricted_admin":false,"membership_level":3,"total_recharged":"1500.00","membership_tier_name":"黄金会员","allowed_group_ids":[1,5],"group_rates":{"1":0.85},"client_ip":"203.0.113.10","ua_sha256":"5d18b59b3917ef1fae0195c08b41015aeb887586478de6cbd99f0b3949f01496"}`
	extGoldenHeader  = `eyJ2IjoxLCJhdXRoZWQiOnRydWUsInVzZXJfaWQiOjQyLCJyb2xlIjoidXNlciIsInJlc3RyaWN0ZWRfYWRtaW4iOmZhbHNlLCJtZW1iZXJzaGlwX2xldmVsIjozLCJ0b3RhbF9yZWNoYXJnZWQiOiIxNTAwLjAwIiwibWVtYmVyc2hpcF90aWVyX25hbWUiOiLpu4Tph5HkvJrlkZgiLCJhbGxvd2VkX2dyb3VwX2lkcyI6WzEsNV0sImdyb3VwX3JhdGVzIjp7IjEiOjAuODV9LCJjbGllbnRfaXAiOiIyMDMuMC4xMTMuMTAiLCJ1YV9zaGEyNTYiOiI1ZDE4YjU5YjM5MTdlZjFmYWUwMTk1YzA4YjQxMDE1YWViODg3NTg2NDc4ZGU2Y2JkOTlmMGIzOTQ5ZjAxNDk2In0`
	extGoldenActor   = `a1:2poVsDacOyhvuOW2RVmmVQiMUdwI1037gZ0PFtjR3kU`
	extGoldenTime    = `1800000000`
	extGoldenNonce   = `echo_nonce_1234567890`
	extGoldenService = `core-bridge`
	extGoldenBody    = `{"message":"fixture"}`
	extGoldenKey     = `0123456789abcdef0123456789abcdef`
	extGoldenURI     = `/api/v1/ext-echo/user?raw=%2Ffoo%20bar&empty=`
	extGoldenSig     = `v1=9d318ce5942fb70d09f6c4b1c5f53e9018864aeb1d75dbd705e1bb2c397ed456`
)

func TestExtBridgeAssertionGolden(t *testing.T) {
	var a ExtAssertion
	require.NoError(t, json.Unmarshal([]byte(extGoldenJSON), &a))
	raw, actor, err := EncodeExtAssertion(a)
	require.NoError(t, err)
	require.Equal(t, extGoldenHeader, raw)
	require.Equal(t, extGoldenActor, actor)
	require.Len(t, actor, 46)
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	require.NoError(t, err)
	require.Equal(t, extGoldenJSON, string(decoded))
	require.Equal(t, extGoldenSig, signExtBridgeRequest("POST", extGoldenURI, internalAuthHeaders{timestamp: extGoldenTime, nonce: extGoldenNonce, service: extGoldenService, onBehalfOf: actor}, []byte(extGoldenBody), extGoldenKey))
}

package service

import "strings"

// Colon is not valid in any user-supplied key. This namespace is never a bearer.
const AudioLedgerPrefix = "audio-ledger:"

func IsAudioLedgerKey(key string) bool { return strings.HasPrefix(key, AudioLedgerPrefix) }

package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"sync/atomic"

	coderws "github.com/coder/websocket"
	"github.com/tidwall/gjson"
)

const (
	ResponsesWSBridgeHistoryLimit        = 64 << 20
	responsesWSBridgeProcessHistoryLimit = 512 << 20
	// Allow for a RawMessage slice entry, collection capacity and dedup bookkeeping.
	responsesWSBridgeHistoryItemOverhead = 64
)

var ErrResponsesWSBridgeHistoryLimit = errors.New("responses websocket bridge replay history unavailable")

func NewResponsesWSBridgeHistoryCloseError() error {
	return NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater,
		"bridge replay history unavailable; reconnect and send full input", ErrResponsesWSBridgeHistoryLimit)
}

type responsesWSBridgeProcessHistory struct {
	bytes     atomic.Int64
	overflows atomic.Uint64
}

var sharedResponsesWSBridgeHistory responsesWSBridgeProcessHistory

// ResponsesWSBridgeHistory accounts for replay history on one client connection.
// Callers on a connection must serialize access. Reservations on other
// connections may run concurrently.
type ResponsesWSBridgeHistory struct {
	bytes int
}

// TryReserve accounts for additional retained replay bytes before copying them.
func (h *ResponsesWSBridgeHistory) TryReserve(size int) bool {
	if size > ResponsesWSBridgeHistoryLimit-h.bytes {
		return false
	}
	for {
		current := sharedResponsesWSBridgeHistory.bytes.Load()
		if int64(size) > responsesWSBridgeProcessHistoryLimit-current {
			return false
		}
		if sharedResponsesWSBridgeHistory.bytes.CompareAndSwap(current, current+int64(size)) {
			h.bytes += size
			return true
		}
	}
}

// Release returns bytes previously reserved by the caller.
func (h *ResponsesWSBridgeHistory) Release(size int) {
	h.bytes -= size
	sharedResponsesWSBridgeHistory.bytes.Add(-int64(size))
}

func (h *ResponsesWSBridgeHistory) LogSize(path string) {
	logOpenAIWSModeDebug("bridge_history_bytes path=%s connection_bytes=%d process_bytes=%d",
		path, h.bytes, sharedResponsesWSBridgeHistory.bytes.Load())
}

// LogReservationFailure records an unsuccessful reservation after any eviction attempts.
func (h *ResponsesWSBridgeHistory) LogReservationFailure(path string, size int) {
	reason := "process"
	if size > ResponsesWSBridgeHistoryLimit-h.bytes {
		reason = "connection"
	}
	h.LogLimit(path, reason)
}

func (h *ResponsesWSBridgeHistory) LogLimit(path, reason string) {
	total := sharedResponsesWSBridgeHistory.overflows.Add(1)
	logOpenAIWSModeWarn("bridge_history_limit path=%s reason=%s connection_bytes=%d process_bytes=%d overflows_total=%d",
		path, reason, h.bytes, sharedResponsesWSBridgeHistory.bytes.Load(), total)
}

// ResponsesWSBridgeReplayInputFits cheaply bounds the size and number of items
// before allocating a replay slice. The normalized items are measured again
// after parsing, since string inputs can grow during conversion.
func ResponsesWSBridgeReplayInputFits(payload []byte, limit int) bool {
	input := gjson.Get(openAIWSPayloadStringView(payload), "input")
	if !input.IsArray() {
		return !input.Exists() || len(input.Raw)+responsesWSBridgeHistoryItemOverhead <= limit
	}
	remaining := limit - len(input.Raw)
	input.ForEach(func(_, _ gjson.Result) bool {
		remaining -= responsesWSBridgeHistoryItemOverhead
		return remaining >= 0
	})
	return remaining >= 0
}

func ResponsesWSBridgeReplayItemsBytes(items []json.RawMessage) int {
	size := len(items) * responsesWSBridgeHistoryItemOverhead
	for _, item := range items {
		size += len(item)
	}
	return size
}

// ResponsesWSBridgeReplayUnionBytes measures two replay sequences that may share
// item bodies. Identical sequences count once; otherwise each sequence pays for
// its own slice entries but a body referenced by both is counted once.
func ResponsesWSBridgeReplayUnionBytes(a, b []json.RawMessage) int {
	if len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0]) {
		return ResponsesWSBridgeReplayItemsBytes(a)
	}
	size := ResponsesWSBridgeReplayItemsBytes(a) + len(b)*responsesWSBridgeHistoryItemOverhead
	// The sequences usually share a leading run of bodies; walk it by index so
	// the lookup set only covers the diverging tail. A body shared outside the
	// tails is counted twice, which over-estimates and stays within budget.
	prefix := 0
	for prefix < len(a) && prefix < len(b) && sameResponsesWSBridgeReplayBody(a[prefix], b[prefix]) {
		prefix++
	}
	seen := make(map[*byte]int, len(a)-prefix)
	for _, item := range a[prefix:] {
		if len(item) > 0 {
			seen[&item[0]] = len(item)
		}
	}
	for _, item := range b[prefix:] {
		if len(item) == 0 {
			continue
		}
		if seenLen, shared := seen[&item[0]]; !shared || seenLen != len(item) {
			size += len(item)
		}
	}
	return size
}

// sameResponsesWSBridgeReplayBody reports whether two items are the same
// retained body, not merely equal bytes.
func sameResponsesWSBridgeReplayBody(a, b json.RawMessage) bool {
	if len(a) != len(b) {
		return false
	}
	return len(a) == 0 || &a[0] == &b[0]
}

// CloneResponsesWSBridgeReplayItems gives replay items their own backing bytes
// so retaining an item cannot keep an entire client frame alive.
func CloneResponsesWSBridgeReplayItems(items []json.RawMessage) []json.RawMessage {
	if len(items) == 0 {
		return nil
	}
	out := make([]json.RawMessage, len(items))
	for i, item := range items {
		out[i] = bytes.Clone(item)
	}
	return out
}

// A normalized compaction_trigger is a one-turn command, not conversation
// history. Consume it only after forwarding, never on the in-flight retry.
// Both replay paths must resume from the same compacted window, including
// any configuration updates that follow the encrypted compaction item.
func openAIWSBridgeNextHistory(platform string, input, failover []json.RawMessage, result *OpenAIForwardResult) ([]json.RawMessage, []json.RawMessage) {
	output := result.wsAccountFailoverReplayInput
	if n := len(input); platform == PlatformOpenAI && n > 0 && gjson.GetBytes(input[n-1], "type").Str == openAICompactionTriggerItemType {
		for i := len(output) - 1; i >= 0; i-- {
			item := gjson.Parse(openAIWSPayloadStringView(output[i]))
			if isResponsesCompactionItemType(item.Get("type").Str) && item.Get("encrypted_content").Str != "" {
				window := slices.Clone(output[i:])
				return window, window
			}
		}
		// A missing compacted result must not discard the original context.
		input = input[:n-1]
		if m := len(failover); m > 0 && gjson.GetBytes(failover[m-1], "type").Str == openAICompactionTriggerItemType {
			failover = failover[:m-1]
		}
	}
	return combineOpenAIWSReplayItems(input, result.wsReplayInput), combineOpenAIWSReplayItems(failover, output)
}

const openAIWSLegacyBridgeHistoryPath = "openai_grok"

type openAIWSLegacyBridgeHistory struct {
	budget *ResponsesWSBridgeHistory
	held   int
}

func (h *openAIWSLegacyBridgeHistory) reserve(size int) bool {
	if !h.budget.TryReserve(size) {
		h.budget.LogReservationFailure(openAIWSLegacyBridgeHistoryPath, size)
		return false
	}
	h.held += size
	return true
}

func (h *openAIWSLegacyBridgeHistory) resize(size int) bool {
	if size > h.held {
		return h.reserve(size - h.held)
	}
	h.budget.Release(h.held - size)
	h.held = size
	return true
}

func (h *openAIWSLegacyBridgeHistory) close() {
	h.resize(0)
	h.budget.LogSize(openAIWSLegacyBridgeHistoryPath)
}

const (
	openAIWSIngressFailoverHistoryPath         = "openai_ws_ingress_failover"
	openAIWSIngressFailoverHistoryConnLimit    = 8 << 20
	openAIWSIngressFailoverHistoryProcessLimit = 48 << 20
)

var sharedOpenAIWSIngressFailoverHistory responsesWSBridgeProcessHistory

// openAIWSIngressFailoverHistory bounds per-connection and process-wide memory
// retained by native WS ingress (ctx_pool/shared/dedicated) solely for
// cross-account turn>1 failover. Overflow gracefully degrades to 1013
// client-reconnect without aborting normal turns or bloating host memory.
type openAIWSIngressFailoverHistory struct {
	process      *responsesWSBridgeProcessHistory
	connLimit    int
	processLimit int64
	held         int
}

func newOpenAIWSIngressFailoverHistory() *openAIWSIngressFailoverHistory {
	return newOpenAIWSIngressFailoverHistoryWithLimits(
		&sharedOpenAIWSIngressFailoverHistory,
		openAIWSIngressFailoverHistoryConnLimit,
		openAIWSIngressFailoverHistoryProcessLimit,
	)
}

func newOpenAIWSIngressFailoverHistoryWithLimits(
	process *responsesWSBridgeProcessHistory,
	connLimit int,
	processLimit int64,
) *openAIWSIngressFailoverHistory {
	if process == nil {
		process = &sharedOpenAIWSIngressFailoverHistory
	}
	if connLimit <= 0 {
		connLimit = openAIWSIngressFailoverHistoryConnLimit
	}
	if processLimit <= 0 {
		processLimit = openAIWSIngressFailoverHistoryProcessLimit
	}
	return &openAIWSIngressFailoverHistory{
		process:      process,
		connLimit:    connLimit,
		processLimit: processLimit,
	}
}

func (h *openAIWSIngressFailoverHistory) maxConnBytes() int {
	if h == nil || h.connLimit <= 0 {
		return openAIWSIngressFailoverHistoryConnLimit
	}
	return h.connLimit
}

func (h *openAIWSIngressFailoverHistory) reserve(size int) bool {
	if h == nil || size <= 0 {
		return size == 0
	}
	if size > h.connLimit-h.held {
		total := h.process.overflows.Add(1)
		logOpenAIWSModeDebug("bridge_history_limit path=%s reason=connection connection_bytes=%d process_bytes=%d overflows=%d",
			openAIWSIngressFailoverHistoryPath, h.held, h.process.bytes.Load(), total)
		return false
	}
	for {
		current := h.process.bytes.Load()
		if int64(size) > h.processLimit-current {
			total := h.process.overflows.Add(1)
			logOpenAIWSModeDebug("bridge_history_limit path=%s reason=process connection_bytes=%d process_bytes=%d overflows=%d",
				openAIWSIngressFailoverHistoryPath, h.held, current, total)
			return false
		}
		if h.process.bytes.CompareAndSwap(current, current+int64(size)) {
			h.held += size
			return true
		}
	}
}

func (h *openAIWSIngressFailoverHistory) resize(size int) bool {
	if h == nil {
		return false
	}
	if size < 0 {
		size = 0
	}
	if size > h.held {
		return h.reserve(size - h.held)
	}
	if release := h.held - size; release > 0 {
		h.held = size
		h.process.bytes.Add(-int64(release))
	}
	return true
}

func (h *openAIWSIngressFailoverHistory) close() {
	if h == nil {
		return
	}
	h.resize(0)
	logOpenAIWSModeDebug("bridge_history_bytes path=%s connection_bytes=%d process_bytes=%d",
		openAIWSIngressFailoverHistoryPath, h.held, h.process.bytes.Load())
}

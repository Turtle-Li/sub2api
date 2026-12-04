// Ported from this fork’s Core monitor (b6d6426d01), derived from ranxi2001/Sub2API (LGPL-3.0).
package monitorv3

import "time"

func channelMonitorV3FactsSince(facts *ChannelMonitorV3Facts, first time.Time) *ChannelMonitorV3Facts {
	out := &ChannelMonitorV3Facts{}
	if facts == nil {
		return out
	}
	for _, fact := range facts.Metrics {
		if !fact.Slot.Before(first) {
			out.Metrics = append(out.Metrics, fact)
		}
	}
	for _, fact := range facts.Errors {
		if !fact.Slot.Before(first) {
			out.Errors = append(out.Errors, fact)
		}
	}
	for _, fact := range facts.Latency {
		if !fact.Slot.Before(first) {
			out.Latency = append(out.Latency, fact)
		}
	}
	return out
}

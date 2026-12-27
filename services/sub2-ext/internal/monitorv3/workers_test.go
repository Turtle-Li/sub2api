package monitorv3

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/stretchr/testify/require"
)

type snapshotRecorder struct {
	CoreMonitor
	sent [][]byte
}

func (r *snapshotRecorder) WriteMonitorStatusSnapshot(_ context.Context, snap coreclient.ExtMonitorStatusSnapshot) error {
	raw, err := json.Marshal(snap)
	r.sent = append(r.sent, raw)
	return err
}

func TestPublishStatusSnapshotCapacity(t *testing.T) {
	const limit = 512 << 10
	const warn = (limit*4 + 4) / 5
	for _, size := range []int{warn - 1, warn, limit - 1, limit, limit + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			var buf bytes.Buffer
			recorder := &snapshotRecorder{}
			e := &Extension{core: recorder, log: slog.New(slog.NewJSONHandler(&buf, nil))}
			status := &coreclient.ChannelMonitorV3GroupStatus{Status: "operational", Source: "none", DisplayName: "hidden", ProbeModel: "hidden", SharedProbeSourceName: "<&公开>"}
			snap := coreclient.ExtMonitorStatusSnapshot{GeneratedAt: time.Now().UTC(), ListedGroupIDs: []int64{1}, Groups: []coreclient.ExtMonitorStatusGroup{{GroupID: 1, DisplayName: "公开", ProbeModel: "model", Status: status}}}
			raw, err := json.Marshal(snap)
			require.NoError(t, err)
			require.NotContains(t, string(raw), "hidden")
			status.SharedProbeSourceName += strings.Repeat("x", size-len(raw))
			err = e.publishStatusSnapshot(t.Context(), snap)
			if size >= limit {
				require.ErrorContains(t, err, fmt.Sprintf("%d bytes for 1 groups", size))
				require.Empty(t, recorder.sent)
			} else {
				require.NoError(t, err)
				require.Len(t, recorder.sent, 1)
				require.Len(t, recorder.sent[0], size)
			}
			if size < warn {
				require.Empty(t, buf.String())
				return
			}
			var entry map[string]any
			require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
			require.Equal(t, float64(size), entry["payload_bytes"])
			require.Equal(t, float64(limit), entry["limit_bytes"])
			require.Equal(t, float64(1), entry["group_count"])
			require.Equal(t, float64(size)*100/limit, entry["utilization_pct"])
			if size >= limit {
				require.Equal(t, "ERROR", entry["level"])
			} else {
				require.Equal(t, "WARN", entry["level"])
			}
		})
	}
}

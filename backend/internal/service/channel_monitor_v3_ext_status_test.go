package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestChannelMonitorV3ExtStatusCapacity(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer rdb.Close()
	now := time.Now().UTC()
	s := &ChannelMonitorV3Service{ext: &ExtMonitorV3{redis: rdb, now: func() time.Time { return now }}}
	const warn = (ExtMonitorV3BodyLimit*4 + 4) / 5
	for i, size := range []int{warn - 1, warn, ExtMonitorV3BodyLimit - 1, ExtMonitorV3BodyLimit, ExtMonitorV3BodyLimit + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			var buf bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
			defer slog.SetDefault(old)
			status := &ChannelMonitorV3GroupStatus{Status: ChannelMonitorV3StatusOperational, Source: "none", SharedProbeSourceName: "公开"}
			snap := ExtMonitorStatusSnapshot{GeneratedAt: now.Add(time.Duration(i) * time.Second), ListedGroupIDs: []int64{1}, Groups: []ExtMonitorStatusGroup{{GroupID: 1, DisplayName: "组", ProbeModel: "model", Status: status}}}
			raw, err := json.Marshal(snap)
			require.NoError(t, err)
			status.SharedProbeSourceName += strings.Repeat("x", size-len(raw))
			prior := mr.HGet(extMonitorStatusKey, "payload")
			err = s.WriteExtStatusSnapshot(t.Context(), snap)
			if size >= ExtMonitorV3BodyLimit {
				require.Equal(t, 413, infraerrors.Code(err))
				require.Equal(t, "PAYLOAD_TOO_LARGE", infraerrors.Reason(err))
				require.ErrorContains(t, err, fmt.Sprintf("%d bytes for 1 groups", size))
				require.Equal(t, prior, mr.HGet(extMonitorStatusKey, "payload"))
			} else {
				require.NoError(t, err)
				require.Len(t, mr.HGet(extMonitorStatusKey, "payload"), size)
			}
			if size < warn {
				require.Empty(t, buf.String())
				return
			}
			var entry map[string]any
			require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
			require.Equal(t, float64(size), entry["payload_bytes"])
			require.Equal(t, float64(ExtMonitorV3BodyLimit), entry["limit_bytes"])
			require.Equal(t, float64(1), entry["group_count"])
			if size >= ExtMonitorV3BodyLimit {
				require.Equal(t, "ERROR", entry["level"])
			} else {
				require.Equal(t, "WARN", entry["level"])
			}
		})
	}
}

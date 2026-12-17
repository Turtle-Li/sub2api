package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type stubMediaActivityRepo struct {
	mu       sync.Mutex
	inserts  []MediaActivityEntry
	updates  []MediaActivityTerminalUpdate
	deltas   []MediaActivityHourlyDelta
	blockCh  chan struct{}
}

func (s *stubMediaActivityRepo) InsertBatch(_ context.Context, entries []MediaActivityEntry) error {
	if s.blockCh != nil {
		<-s.blockCh
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inserts = append(s.inserts, entries...)
	return nil
}

func (s *stubMediaActivityRepo) UpdateTerminalBatch(_ context.Context, updates []MediaActivityTerminalUpdate) ([]MediaActivityHourlyDelta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates = append(s.updates, updates...)
	return nil, nil
}

func (s *stubMediaActivityRepo) UpsertHourlyBatch(_ context.Context, deltas []MediaActivityHourlyDelta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deltas = append(s.deltas, deltas...)
	return nil
}

func (s *stubMediaActivityRepo) List(context.Context, MediaActivityListFilter) (*MediaActivityListResult, error) {
	return &MediaActivityListResult{}, nil
}

func (s *stubMediaActivityRepo) Stats(context.Context, MediaActivityListFilter) (*MediaActivityStats, error) {
	return &MediaActivityStats{}, nil
}

func (s *stubMediaActivityRepo) GetDetail(context.Context, time.Time, int64, *int64, bool) (*MediaActivityEntry, error) {
	return nil, nil
}

func (s *stubMediaActivityRepo) ReconcileOpenBatch(context.Context, time.Duration, int) (int, error) {
	return 0, nil
}

func (s *stubMediaActivityRepo) MaintainPartitions(context.Context, time.Time, int) error {
	return nil
}

func TestSanitizeMediaActivityErrorDetail(t *testing.T) {
	raw := "upstream https://cos.example.com/img.png?sign=secret123 failed with Bearer eyJhbGciOiJIUzI1NiJ9.abcdef123456 and s2cli_at_secretToken123"
	got := SanitizeMediaActivityErrorDetail(raw)
	require.NotContains(t, got, "secret123")
	require.NotContains(t, got, "eyJhbGciOiJIUzI1NiJ9")
	require.NotContains(t, got, "s2cli_at_secretToken123")
	require.Contains(t, got, "https://cos.example.com/img.png?<redacted>")
}

func TestMediaActivityCursorRoundTrip(t *testing.T) {
	ts := time.Date(2026, 12, 17, 11, 22, 33, 444555000, time.UTC)
	token := EncodeMediaActivityCursor(ts, 98765)
	decoded, err := DecodeMediaActivityCursor(token)
	require.NoError(t, err)
	require.NotNil(t, decoded)
	require.Equal(t, ts.UnixNano(), decoded.CreatedAt.UnixNano())
	require.Equal(t, int64(98765), decoded.ID)

	_, err = DecodeMediaActivityCursor("not-valid-base64!")
	require.Error(t, err)
}

func TestMediaActivityRecorder_DedupeAndGracefulFlush(t *testing.T) {
	repo := &stubMediaActivityRepo{}
	rec := NewMediaActivityRecorder(repo)
	t.Cleanup(func() { SetGlobalMediaActivityRecorder(nil) })

	now := time.Now().UTC()
	// 3 identical pre-claim failures within 60s should collapse into 1 row with repeat_count=3.
	for i := 0; i < 3; i++ {
		rec.Record(MediaActivityEntry{
			CreatedAt:   now.Add(time.Duration(i) * time.Second),
			UserID:      42,
			Source:      MediaActivitySourceCLI,
			Operation:   MediaActivityOpImage,
			Status:      MediaActivityStatusFailed,
			HTTPStatus:  402,
			ErrorCode:   "INSUFFICIENT_BALANCE",
			ErrorDetail: "not enough funds",
		})
	}
	// Normal submitted operation should not dedupe.
	rec.Record(MediaActivityEntry{
		CreatedAt:   now,
		UserID:      42,
		Source:      MediaActivitySourceCLI,
		Operation:   MediaActivityOpVideo,
		OperationID: "op-1",
		ResourceID:  "vid-1",
		Status:      MediaActivityStatusInProgress,
		HTTPStatus:  200,
	})
	rec.RecordTerminal(MediaActivityTerminalUpdate{
		OperationID: "op-1",
		ResourceID:  "vid-1",
		Operation:   MediaActivityOpVideo,
		Source:      MediaActivitySourceCLI,
		Status:      MediaActivityStatusSucceeded,
		FinishedAt:  now.Add(5 * time.Second),
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	require.NoError(t, rec.Stop(ctx))

	repo.mu.Lock()
	defer repo.mu.Unlock()
	require.Len(t, repo.inserts, 2)
	var foundFailed bool
	for _, row := range repo.inserts {
		if row.ErrorCode == "INSUFFICIENT_BALANCE" {
			foundFailed = true
			require.Equal(t, int32(3), row.RepeatCount)
		}
	}
	require.True(t, foundFailed)
	require.Len(t, repo.updates, 1)
	require.NotEmpty(t, repo.deltas)
}

func TestSanitizeUTF8Runes_RemovesNULAndPreservesMultibyte(t *testing.T) {
	raw := "中文模型名\x00测试" + string([]byte{0xff, 0xfe}) + "尾部"
	clean := sanitizeUTF8Runes(raw, 6)
	require.Equal(t, "中文模型名测", clean)
	require.NotContains(t, clean, "\x00")
}

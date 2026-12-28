package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/stretchr/testify/require"
)

func testVideoStat(b []byte, ct string, exists bool) (DeliveryObjectStat, error) {
	if !exists {
		return DeliveryObjectStat{}, ErrBatchImageDeliveryObjectMissing
	}
	return DeliveryObjectStat{Size: int64(len(b)), ContentType: ct, SHA256: fmt.Sprintf("%x", sha256.Sum256(b))}, nil
}

type archiveAttemptObjects struct {
	*fakeDHObjectStore
	fault         string
	heads         []string
	ack, relayKey string
	persistCheck  func(string)
}

func (s *archiveAttemptObjects) Stat(ctx context.Context, key string) (DeliveryObjectStat, error) {
	s.heads = append(s.heads, key)
	if s.persistCheck != nil {
		s.persistCheck(key)
	}
	stat, err := s.fakeDHObjectStore.Stat(ctx, key)
	if err != nil {
		return stat, err
	}
	switch s.fault {
	case "short":
		stat.Size = 11
	case "oversize":
		stat.Size = shanghaidelivery.MaxFetchObjectBytes + 1
	case "mime":
		stat.ContentType = "image/png"
	case "type mismatch":
		stat.ContentType = "video/webm"
	case "missing digest":
		stat.SHA256 = ""
	case "uppercase":
		stat.SHA256 = strings.Repeat("A", 64)
	case "not hex":
		stat.SHA256 = strings.Repeat("z", 64)
	case "403", "503", "timeout":
		return DeliveryObjectStat{}, ErrBatchImageDeliveryTransient
	}
	return stat, nil
}
func (s *archiveAttemptObjects) FetchAndPutCCVideoViaShanghai(ctx context.Context, key, _ string) (shanghaidelivery.FetchObjectReceipt, error) {
	s.relayKey = key
	if s.persistCheck != nil {
		s.persistCheck(key)
	}
	s.objects[key] = []byte("0000ftypisomarchive")
	return shanghaidelivery.FetchObjectReceipt{}, errors.New("lost relay response after COS commit")
}
func (s *archiveAttemptObjects) AckShanghaiFetchObject(_ context.Context, key string) error {
	s.ack = key
	return nil
}

func TestCCVideoAttemptHEADAdoption(t *testing.T) {
	for _, fault := range []string{"valid", "404", "short", "oversize", "mime", "type mismatch", "missing digest", "uppercase", "not hex", "magic", "outside", "403", "503", "timeout"} {
		t.Run(fault, func(t *testing.T) {
			store := &archiveAttemptObjects{fakeDHObjectStore: newFakeDHObjectStore(), fault: fault}
			gw := &OpenAIGatewayService{mediaCloud: NewMediaCloudService(&dhTestMediaCloudStore{}, store, nil, &config.Config{})}
			j := DurableVideoJob{ID: "job", UserID: 17, APIKeyID: 23}
			old := "cc-private/results/job-original"
			if fault == "outside" {
				old = "cc-private/results/other-original"
			}
			persisted := old
			if fault != "404" {
				store.objects[old] = []byte("0000ftypisomarchive")
			}
			if fault == "magic" {
				store.objects[old] = []byte("the wrong container")
			}
			store.persistCheck = func(key string) { require.Equal(t, persisted, key) }
			key, info, err := gw.prepareVideoAttempt(t.Context(), j, nil, func(previous, candidate string) (string, error) {
				if previous != "" {
					require.Equal(t, old, previous)
					persisted = candidate
				}
				return persisted, nil
			})
			require.Empty(t, store.deleted)
			switch fault {
			case "403", "503", "timeout":
				require.ErrorIs(t, err, ErrBatchImageDeliveryTransient)
				require.Equal(t, old, persisted)
			case "404":
				require.NoError(t, err)
				require.Nil(t, info)
				require.Equal(t, old, key)
			case "valid":
				require.NoError(t, err)
				require.NotNil(t, info)
				require.Equal(t, old, key)
				require.EqualValues(t, len(store.objects[old]), info.Size)
				require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(store.objects[old])), info.SHA256)
			default:
				require.NoError(t, err)
				require.Nil(t, info)
				require.NotEqual(t, old, key)
				require.Equal(t, persisted, key)
				require.Contains(t, store.objects, old)
				if fault == "outside" {
					require.NotContains(t, store.heads, old)
				}
			}
		})
	}
}

type attemptMetadata struct {
	dhTestMediaCloudStore
	saved  []VideoStudioArchiveMetadata
	reject bool
}

func (m *attemptMetadata) SaveVideoStudioArchive(_ context.Context, meta VideoStudioArchiveMetadata) (bool, error) {
	m.saved = append(m.saved, meta)
	return !m.reject, nil
}

func TestDigitalHumanShanghaiArchiveAttempt(t *testing.T) {
	for _, mode := range []string{"adopt", "lost receipt", "dirty", "transient", "tokyo", "lease lost"} {
		t.Run(mode, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.BatchImage.ShanghaiVideoFetchEnabled = mode != "tokyo"
			repo := newFakeDHJobRepo()
			store := &archiveAttemptObjects{fakeDHObjectStore: newFakeDHObjectStore()}
			db := &attemptMetadata{}
			gw := &OpenAIGatewayService{cfg: cfg, usageBillingRepo: repo, mediaCloud: NewMediaCloudService(db, store, nil, cfg)}
			job := DigitalHumanVideoJob{DurableVideoJob: DurableVideoJob{ID: "job", UserID: 9, APIKeyID: 5, StudioRequestID: "studio", PublicID: "dhv_job", State: "review"}, NextPollAt: time.Now().Add(time.Minute)}
			repo.jobs[job.ID] = &job
			key := "video-studio/u9/studio/video-original.mp4"
			repo.archiveKeys = map[string]string{job.ID: key}
			store.persistCheck = func(k string) { require.Equal(t, repo.archiveKeys[job.ID], k) }
			switch mode {
			case "adopt":
				store.objects[key] = []byte("0000ftypisomarchive")
			case "dirty":
				store.objects[key] = []byte("not a real video")
			case "transient":
				store.objects[key] = []byte("0000ftypisomarchive")
				store.fault = "503"
			case "lease lost":
				other := job
				other.NextPollAt = job.NextPollAt.Add(time.Minute)
				repo.jobs[job.ID] = &other
			}
			old := dhMediaFetch
			defer func() { dhMediaFetch = old }()
			gets := 0
			dhMediaFetch = func(*http.Request) (*http.Response, error) {
				gets++
				require.Equal(t, "tokyo", mode)
				require.Equal(t, []string{key}, store.heads)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("0000ftypisomarchive"))}, nil
			}
			got, err := gw.archiveDigitalHumanResult(t.Context(), job, &DigitalHumanResult{Provider: "runninghub", OutputURL: "https://media.example.org/out.mp4"}, "")
			require.Empty(t, store.deleted)
			if mode == "transient" || mode == "lease lost" {
				require.Error(t, err)
				require.Empty(t, db.saved)
				require.Empty(t, store.ack)
				require.Empty(t, store.relayKey)
				require.Equal(t, key, repo.archiveKeys[job.ID])
				return
			}
			require.NoError(t, err)
			require.Equal(t, repo.archiveKeys[job.ID], got)
			require.Len(t, db.saved, 1)
			require.Equal(t, got, db.saved[0].MediaObjectKey)
			require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(store.objects[got])), db.saved[0].MediaSHA256)
			if mode == "dirty" {
				require.NotEqual(t, key, got)
				require.Contains(t, store.objects, key)
			} else {
				require.Equal(t, key, got)
			}
			if mode == "adopt" {
				require.Empty(t, store.relayKey)
			}
			if mode == "tokyo" {
				require.Equal(t, 1, gets)
			} else {
				require.Zero(t, gets)
				require.Equal(t, got, store.ack)
			}
		})
	}
}

func TestMediaCloudSharedAttemptRace(t *testing.T) {
	db := &attemptMetadata{reject: true}
	store := newFakeDHObjectStore()
	svc := NewMediaCloudService(db, store, nil, &config.Config{})
	job := VideoStudioJob{ID: "job", UserID: 11, MediaObjectKey: "shared"}
	store.objects["shared"] = []byte("0000ftypisomarchive")
	meta, err := svc.recordVideoArchive(t.Context(), job, "shared", "video/mp4", 19, strings.Repeat("a", 64), nil, "", []string{"shared"})
	require.NoError(t, err)
	require.NotNil(t, meta)
	require.Equal(t, "shared", meta.MediaObjectKey)
	require.Empty(t, store.deleted)
	job.MediaObjectKey = ""
	gw := &OpenAIGatewayService{mediaCloud: svc}
	err = gw.recordVideoAttempt(t.Context(), &job, "shared", &DeliveryObjectStat{Size: 19, ContentType: "video/mp4", SHA256: strings.Repeat("a", 64)})
	require.Error(t, err)
	require.Empty(t, store.deleted)
}

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/Wei-Shaw/sub2api/internal/runtimegate"
	"github.com/google/uuid"
)

type ccShanghaiFetcher interface {
	FetchAndPutCCVideoViaShanghai(context.Context, string, string) (shanghaidelivery.FetchObjectReceipt, error)
	AckShanghaiFetchObject(context.Context, string) error
}

func (s *OpenAIGatewayService) ccShanghaiFetcher(userID int64) ccShanghaiFetcher {
	if s.cfg == nil || !s.MediaCloudArchiveEnabled() || !runtimegate.SharedWorkAllowed() {
		return nil
	}
	cfg := s.cfg.BatchImage
	if !cfg.ShanghaiVideoFetchEnabled && (userID <= 0 || cfg.ShanghaiVideoFetchCanaryUserID != userID) {
		return nil
	}
	relay, _ := s.mediaCloud.objectStore.(ccShanghaiFetcher)
	return relay
}

type ccArchiveAttemptLedger interface {
	PersistCCArchiveAttempt(context.Context, string, string, string, string) (string, error)
}

type digitalHumanArchiveAttemptLedger interface {
	PersistDigitalHumanArchiveAttempt(context.Context, string, time.Time, string, string) (string, error)
}

type videoAttemptStore interface {
	Stat(context.Context, string) (DeliveryObjectStat, error)
	PutIfAbsent(context.Context, string, string, io.Reader, int64) (bool, error)
}

var errDirtyVideoObject = errors.New("archive object failed integrity checks")

// A transport failure never proves the object is dirty. Only complete,
// inconsistent evidence can authorize rotating the durable key.
func (s *OpenAIGatewayService) verifyVideoHeader(ctx context.Context, key string, size int64, mime string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, n, ct, err := s.mediaCloud.OpenArchivedVideo(ctx, key)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	if size < 12 || size > shanghaidelivery.MaxFetchObjectBytes || n != size || ct == "" || mime != "" && ct != mime {
		return errDirtyVideoObject
	}
	var head [512]byte
	if _, err = io.ReadFull(body, head[:min(size, 512)]); err != nil {
		return err
	}
	if shanghaidelivery.VideoContainer([12]byte(head[:12])) != ct {
		return errDirtyVideoObject
	}
	return nil
}

func (s *OpenAIGatewayService) inspectVideoAttempt(ctx context.Context, key string) (*DeliveryObjectStat, error) {
	store, ok := s.mediaCloud.objectStore.(videoAttemptStore)
	if !ok {
		return nil, ErrMediaCloudUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	stat, err := store.Stat(ctx, key)
	if errors.Is(err, ErrBatchImageDeliveryObjectMissing) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if stat.Size < 12 || stat.Size > shanghaidelivery.MaxFetchObjectBytes ||
		(stat.ContentType != "video/mp4" && stat.ContentType != "video/quicktime" && stat.ContentType != "video/webm") ||
		len(stat.SHA256) != 64 || strings.Trim(stat.SHA256, "0123456789abcdef") != "" {
		return nil, errDirtyVideoObject
	}
	if err := s.verifyVideoHeader(ctx, key, stat.Size, stat.ContentType); err != nil {
		return nil, err
	}
	return &stat, nil
}

// Bind the key before talking to either transfer path. The returned database
// value, scoped to this job, is the only key eligible for a recovery HEAD.
func (s *OpenAIGatewayService) prepareVideoAttempt(ctx context.Context, j DurableVideoJob, row *VideoStudioJob, persist func(previous, candidate string) (string, error)) (string, *DeliveryObjectStat, error) {
	root := s.ccObjectPrefix()
	prefix := ccDeliveryKey(root, j.ID) + "-"
	suffix := ""
	if j.APIKeyID == 0 {
		if row == nil || row.ID == "" || row.UserID != j.UserID || j.UserID <= 0 || strings.Contains(row.ID, "/") {
			return "", nil, ErrMediaCloudUnavailable
		}
		root = s.mediaCloud.cosPrefix()
		prefix = path.Join(root, fmt.Sprintf("u%d", row.UserID), row.ID, "video-")
		suffix = ".mp4"
	}
	previous := ""
	for range 2 {
		candidate := prefix + uuid.NewString() + suffix
		key, err := persist(previous, candidate)
		if err != nil {
			return "", nil, err
		}
		if key == "" || previous != "" && key != candidate {
			return "", nil, ErrMediaCloudUnavailable
		}
		tail, scoped := strings.CutPrefix(key, prefix)
		if scoped && tail != "" && !strings.Contains(tail, "/") && shanghaidelivery.AllowedObjectKey(root, key) {
			info, err := s.inspectVideoAttempt(ctx, key)
			if !errors.Is(err, errDirtyVideoObject) {
				return key, info, err
			}
		}
		// Leave the untrusted object for delayed cleanup, never delete on a race.
		previous = key
	}
	return "", nil, errDirtyVideoObject
}

// A relay timeout may hide a successful COS PUT. Probe the same durable key
// again before permitting a Tokyo GET. A transient HEAD error blocks fallback.
func (s *OpenAIGatewayService) fetchCCArchive(ctx context.Context, relay ccShanghaiFetcher, key, target string) (*DeliveryObjectStat, error) {
	receipt, err := relay.FetchAndPutCCVideoViaShanghai(ctx, key, target)
	u, _ := url.Parse(target)
	if err != nil {
		var failure shanghaidelivery.FetchError
		if errors.As(err, &failure) {
			switch failure.Code {
			case "ssrf_blocked", "too_large", "not_video", "invalid_url":
				return nil, ccArchiveError{failure.Code, "video relay rejected unsafe media", true}
			case "host_not_allowed":
				host := failure.Host
				if host == "" && u != nil {
					host = strings.ToLower(u.Hostname())
				}
				if shanghaidelivery.ValidFetchHost(host) {
					s.noteCCHost(ctx, host, true)
				}
			}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return s.inspectVideoAttempt(ctx, key)
	}
	if !receipt.Published || !receipt.Valid() {
		return nil, errors.New("invalid video relay receipt")
	}
	info, err := s.inspectVideoAttempt(ctx, key)
	if err != nil {
		return nil, err
	}
	if info == nil || info.Size != receipt.Bytes || info.ContentType != receipt.ContentType || info.SHA256 != receipt.SHA256 {
		return nil, errDirtyVideoObject
	}
	if u != nil {
		s.noteCCHost(ctx, strings.ToLower(u.Hostname()), false)
	}
	return info, nil
}

func (s *OpenAIGatewayService) putVideoAttempt(ctx context.Context, key string, file *ccVideoFile) (*DeliveryObjectStat, error) {
	store, ok := s.mediaCloud.objectStore.(videoAttemptStore)
	if !ok {
		return nil, ErrMediaCloudUnavailable
	}
	if !runtimegate.SharedWorkAllowed() {
		return nil, ErrMediaCloudUnavailable
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	created, putErr := store.PutIfAbsent(ctx, key, file.contentType, file.File, file.size)
	info, err := s.inspectVideoAttempt(ctx, key)
	if err != nil {
		return nil, err
	}
	if info == nil {
		if putErr != nil {
			return nil, ccArchiveError{"cos_put_failed", "video object upload failed", false}
		}
		return nil, errors.New("archive write not confirmed")
	}
	if created && (info.Size != file.size || info.ContentType != file.contentType) {
		return nil, errDirtyVideoObject
	}
	return info, nil
}

func (s *OpenAIGatewayService) recordVideoAttempt(ctx context.Context, row *VideoStudioJob, key string, info *DeliveryObjectStat) error {
	// Durable keys are shared across leases and never belong to the disposable
	// set of unique per-request uploads.
	meta, err := s.mediaCloud.recordVideoArchive(ctx, *row, key, info.ContentType, info.Size, info.SHA256, nil, "", nil)
	if err != nil {
		return err
	}
	if meta == nil {
		return ErrMediaCloudUnavailable
	}
	row.MediaObjectKey = meta.MediaObjectKey
	row.MediaSizeBytes = meta.MediaSizeBytes
	row.MediaContentType = meta.MediaContentType
	row.MediaSHA256 = meta.MediaSHA256
	row.MediaArchivedAt = &meta.ArchivedAt
	row.MediaExpiresAt = &meta.ExpiresAt
	return nil
}

func (s *OpenAIGatewayService) ackVideoAttempt(ctx context.Context, key string) {
	if relay, ok := s.mediaCloud.objectStore.(ccShanghaiFetcher); ok && key != "" {
		ack, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer done()
		_ = relay.AckShanghaiFetchObject(ack, key)
	}
}

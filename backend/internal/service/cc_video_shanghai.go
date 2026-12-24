package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"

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

// An empty key and nil error is the only permission to use Tokyo's guarded GET.
func (s *OpenAIGatewayService) fetchCCArchive(ctx context.Context, relay ccShanghaiFetcher, j DurableVideoJob, row *VideoStudioJob, target string) (string, error) {
	key := ccDeliveryKey(s.ccObjectPrefix(), j.ID) + "-" + uuid.NewString()
	if j.APIKeyID == 0 {
		if row.ID == "" || row.UserID != j.UserID || j.UserID <= 0 {
			return "", ErrMediaCloudUnavailable
		}
		// The object ID is bound before sniffing. Actual MIME is authoritative.
		key = path.Join(s.mediaCloud.cosPrefix(), fmt.Sprintf("u%d", row.UserID), row.ID, "video-"+strings.ReplaceAll(uuid.NewString(), "-", "")[:12]+".mp4")
	}
	receipt, err := relay.FetchAndPutCCVideoViaShanghai(ctx, key, target)
	u, _ := url.Parse(target)
	if err != nil {
		var failure shanghaidelivery.FetchError
		if errors.As(err, &failure) {
			switch failure.Code {
			case "ssrf_blocked", "too_large", "not_video", "invalid_url":
				return "", ccArchiveError{failure.Code, "video relay rejected unsafe media", true}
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
		return "", ctx.Err()
	}
	if !receipt.Published || !receipt.Valid() {
		return "", errors.New("invalid video relay receipt")
	}
	if err = s.verifyCCObject(ctx, key, receipt.Bytes); err != nil {
		return "", err
	}
	if u != nil {
		s.noteCCHost(ctx, strings.ToLower(u.Hostname()), false)
	}
	if j.APIKeyID == 0 {
		meta, err := s.mediaCloud.recordVideoArchive(ctx, *row, key, receipt.ContentType, receipt.Bytes, NormalizeSHA256Hex(receipt.SHA256), nil, "", []string{key})
		if err != nil {
			return "", err
		}
		if meta == nil {
			return "", ErrMediaCloudUnavailable
		}
		key = meta.MediaObjectKey
		row.MediaObjectKey = key
		row.MediaSizeBytes = meta.MediaSizeBytes
		row.MediaContentType = meta.MediaContentType
		row.MediaSHA256 = meta.MediaSHA256
		row.MediaArchivedAt = &meta.ArchivedAt
		row.MediaExpiresAt = &meta.ExpiresAt
	}
	return key, nil
}

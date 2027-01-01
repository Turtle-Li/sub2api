package repository

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/middleware"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const (
	batchImageCOSDeleteChunkSize         = 1000
	batchImageCOSDeleteConcurrency       = 32
	batchImageCOSVaultAgentSocket        = "/run/sub2api-upscale-vault/public.sock"
	batchImageCOSVaultAgentTimeout       = 3 * time.Second
	batchImageCOSVaultAgentMaxBody       = 4 * 1024
	batchImageCOSStartupProbeTimeout     = 5 * time.Second
	batchImageCOSVaultAccessKeyField     = "access_key_id"
	batchImageCOSVaultSecretKeyField     = "secret_access_key"
	batchImageCOSMultipartPartSize       = 5 << 20
	batchImageCOSMultipartCOSPartSize    = 1536 << 10
	batchImageCOSMultipartConcurrency    = 6
	batchImageCOSMultipartPartTimeout    = 75 * time.Second
	batchImageCOSMultipartPartMaxRetries = 2
	batchImageCOSMultipartMaxParts       = 10000
	batchImageCOSShanghaiPresignTTL      = 300 * time.Second
	batchImageCOSShanghaiRelayTimeout    = 300 * time.Second
	batchImageCOSShanghaiNotFoundBackoff = 5 * time.Minute
)

type batchImageCOSForbidOverwriteMiddleware struct{}

func (batchImageCOSForbidOverwriteMiddleware) ID() string {
	return "BatchImageCOSForbidOverwrite"
}

func (batchImageCOSForbidOverwriteMiddleware) HandleBuild(
	ctx context.Context,
	in middleware.BuildInput,
	next middleware.BuildHandler,
) (middleware.BuildOutput, middleware.Metadata, error) {
	request, ok := in.Request.(*smithyhttp.Request)
	if !ok {
		return middleware.BuildOutput{}, middleware.Metadata{}, errors.New("unexpected COS request type")
	}
	request.Header.Set("x-cos-forbid-overwrite", "true")
	in.Request = request
	return next.HandleBuild(ctx, in)
}

type batchImageCOSDeliveryStore struct {
	client                        *s3.Client
	presign                       *s3.PresignClient
	cdnSigner                     *batchImageCDNSigner
	bucket                        string
	deliveryPrefix                string
	shanghaiRelayURL              string
	shanghaiHTTP                  *http.Client
	shanghaiUnsupportedUntil      atomic.Int64
	shanghaiFetchUnsupportedUntil atomic.Int64
	multipartPartSize             int64
	multipartDenied               atomic.Bool
	initErr                       error
}

func newShanghaiObjectRelayClient() *http.Client {
	transport := &http.Transport{
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        32,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	}
	transport.Proxy = nil
	transport.DialContext = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	transport.ResponseHeaderTimeout = 270 * time.Second
	return &http.Client{
		Transport: transport,
		Timeout:   batchImageCOSShanghaiRelayTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

var _ service.BatchImageDeliveryObjectStore = (*batchImageCOSDeliveryStore)(nil)
var _ service.BatchImageProviderObjectStore = (*batchImageCOSDeliveryStore)(nil)

// ProvideBatchImageDeliveryObjectStore builds the private COS control-plane
// client. A complete COS configuration remains active while batch processing
// is enabled so a feature rollback can still read and clean durable 2K/4K
// objects. Legacy deployments without COS credentials still receive nil.
func ProvideBatchImageDeliveryObjectStore(cfg *config.Config) (service.BatchImageDeliveryObjectStore, error) {
	return provideBatchImageDeliveryObjectStore(cfg, nil)
}

func provideBatchImageDeliveryObjectStore(cfg *config.Config, vaultClient *http.Client) (service.BatchImageDeliveryObjectStore, error) {
	if cfg == nil || (!cfg.BatchImage.DeliveryEnabled && (!cfg.BatchImage.Enabled || !batchImageCOSConfigured(cfg))) {
		return nil, nil
	}
	credentials, err := loadBatchImageCOSVaultCredentials(
		context.Background(),
		cfg.BatchImage.DeliveryCOSVaultAgentSocket,
		cfg.BatchImage.DeliveryCOSAccessKeyVaultRef,
		cfg.BatchImage.DeliveryCOSSecretAccessKeyVaultRef,
		vaultClient,
	)
	if err != nil {
		return nil, errors.New("initialize COS delivery credentials from Vault agent failed")
	}
	defer credentials.clear()
	client, err := newS3Client(context.Background(), s3ClientParams{
		Endpoint:        strings.TrimSpace(cfg.BatchImage.DeliveryCOSEndpoint),
		Region:          strings.TrimSpace(cfg.BatchImage.DeliveryCOSRegion),
		AccessKeyID:     string(credentials.accessKeyID),
		SecretAccessKey: string(credentials.secretAccessKey),
		ForcePathStyle:  cfg.BatchImage.DeliveryCOSForcePathStyle,
	})
	if err != nil {
		return nil, errors.New("initialize COS delivery client failed")
	}
	partSize := int64(batchImageCOSMultipartPartSize)
	if strings.Contains(strings.ToLower(strings.TrimSpace(cfg.BatchImage.DeliveryCOSEndpoint)), ".myqcloud.com") {
		partSize = batchImageCOSMultipartCOSPartSize
	}
	store := &batchImageCOSDeliveryStore{
		client:            client,
		bucket:            strings.TrimSpace(cfg.BatchImage.DeliveryCOSBucket),
		deliveryPrefix:    strings.Trim(strings.TrimSpace(cfg.BatchImage.DeliveryCOSPrefix), "/"),
		multipartPartSize: partSize,
	}
	if relayURL := strings.TrimRight(strings.TrimSpace(cfg.BatchImage.ShanghaiDeliveryURL), "/"); relayURL != "" && shanghaidelivery.ValidateControlURL(relayURL) == nil {
		store.shanghaiRelayURL = relayURL
		store.shanghaiHTTP = newShanghaiObjectRelayClient()
	}
	if client != nil {
		store.presign = s3.NewPresignClient(client)
	}
	if strings.TrimSpace(cfg.BatchImage.DeliveryCDNBaseURL) != "" || strings.TrimSpace(cfg.BatchImage.DeliveryCDNAuthKey) != "" {
		signer, signerErr := newBatchImageCDNSigner(
			cfg.BatchImage.DeliveryCDNBaseURL,
			cfg.BatchImage.DeliveryCDNAuthKey,
			cfg.BatchImage.DeliveryCDNExpireOffsetSeconds,
			cfg.BatchImage.DeliveryCOSPrefix,
		)
		if signerErr != nil {
			return nil, errors.New("initialize CDN delivery signer failed")
		}
		store.cdnSigner = signer
	}
	probeCtx, cancelProbe := context.WithTimeout(context.Background(), batchImageCOSStartupProbeTimeout)
	probeErr := store.requireNeverVersionedBucket(probeCtx)
	cancelProbe()
	if probeErr != nil {
		return nil, errors.New("COS delivery atomic-create prerequisite check failed")
	}
	return store, nil
}

func batchImageCOSConfigured(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	for _, value := range []string{
		cfg.BatchImage.DeliveryCOSEndpoint,
		cfg.BatchImage.DeliveryCOSRegion,
		cfg.BatchImage.DeliveryCOSBucket,
		cfg.BatchImage.DeliveryCOSAccessKeyVaultRef,
		cfg.BatchImage.DeliveryCOSSecretAccessKeyVaultRef,
		cfg.BatchImage.DeliveryCOSVaultAgentSocket,
	} {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}

type batchImageCOSVaultCredentials struct {
	accessKeyID     []byte
	secretAccessKey []byte
}

func (c *batchImageCOSVaultCredentials) clear() {
	if c == nil {
		return
	}
	clear(c.accessKeyID)
	clear(c.secretAccessKey)
}

func loadBatchImageCOSVaultCredentials(
	ctx context.Context,
	socketPath, accessKeyReference, secretKeyReference string,
	injected *http.Client,
) (*batchImageCOSVaultCredentials, error) {
	if ctx == nil || ctx.Err() != nil || socketPath != batchImageCOSVaultAgentSocket ||
		!filepath.IsAbs(socketPath) || filepath.Clean(socketPath) != socketPath {
		return nil, errors.New("invalid COS Vault agent configuration")
	}
	accessPath, accessField, accessOK := parseBatchImageCOSVaultReference(accessKeyReference)
	secretPath, secretField, secretOK := parseBatchImageCOSVaultReference(secretKeyReference)
	if !accessOK || !secretOK || accessPath != secretPath ||
		accessField != batchImageCOSVaultAccessKeyField || secretField != batchImageCOSVaultSecretKeyField {
		return nil, errors.New("invalid COS Vault references")
	}

	client := hardenedBatchImageCOSVaultClient(socketPath, injected)
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://vault/v1/"+accessPath, nil)
	if err != nil {
		return nil, errors.New("create COS Vault agent request failed")
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil || response == nil || response.Body == nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return nil, errors.New("COS Vault agent unavailable")
	}
	body, readErr := io.ReadAll(io.LimitReader(response.Body, batchImageCOSVaultAgentMaxBody+1))
	closeErr := response.Body.Close()
	if readErr != nil || closeErr != nil || response.StatusCode != http.StatusOK || len(body) > batchImageCOSVaultAgentMaxBody {
		clear(body)
		return nil, errors.New("COS Vault agent response invalid")
	}
	defer clear(body)
	var envelope struct {
		Data struct {
			Data map[string]json.RawMessage `json:"data"`
		} `json:"data"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("COS Vault agent payload invalid")
	}
	var accessKeyID, secretAccessKey string
	if json.Unmarshal(envelope.Data.Data[batchImageCOSVaultAccessKeyField], &accessKeyID) != nil ||
		json.Unmarshal(envelope.Data.Data[batchImageCOSVaultSecretKeyField], &secretAccessKey) != nil ||
		!validBatchImageCOSVaultValue(accessKeyID, 256) || !validBatchImageCOSVaultValue(secretAccessKey, 512) {
		return nil, errors.New("COS Vault agent fields invalid")
	}
	return &batchImageCOSVaultCredentials{
		accessKeyID:     []byte(accessKeyID),
		secretAccessKey: []byte(secretAccessKey),
	}, nil
}

func hardenedBatchImageCOSVaultClient(socketPath string, injected *http.Client) *http.Client {
	client := http.Client{Timeout: batchImageCOSVaultAgentTimeout}
	if injected != nil {
		client = *injected
		if client.Timeout <= 0 || client.Timeout > batchImageCOSVaultAgentTimeout {
			client.Timeout = batchImageCOSVaultAgentTimeout
		}
	} else {
		client.Transport = &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: batchImageCOSVaultAgentTimeout}).DialContext(ctx, "unix", socketPath)
			},
			DisableCompression: true,
		}
	}
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

func parseBatchImageCOSVaultReference(raw string) (string, string, bool) {
	if raw == "" || strings.TrimSpace(raw) != raw || !strings.HasPrefix(raw, "vault://") || strings.Count(raw, "#") != 1 {
		return "", "", false
	}
	parts := strings.SplitN(strings.TrimPrefix(raw, "vault://"), "#", 2)
	if parts[0] == "" || parts[1] == "" || strings.HasPrefix(parts[0], "/") || strings.HasSuffix(parts[0], "/") || strings.Contains(parts[0], "//") {
		return "", "", false
	}
	for _, token := range append(strings.Split(parts[0], "/"), parts[1]) {
		if token == "." || token == ".." || !validBatchImageCOSVaultToken(token) {
			return "", "", false
		}
	}
	return parts[0], parts[1], true
}

func validBatchImageCOSVaultToken(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for index := 0; index < len(value); index++ {
		character := value[index]
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || character == '_' || character == '-' || character == '.' {
			continue
		}
		return false
	}
	return true
}

func validBatchImageCOSVaultValue(value string, maximum int) bool {
	return value != "" && len(value) <= maximum && strings.TrimSpace(value) == value && !strings.ContainsAny(value, "\r\n\x00")
}

// Compute metadata before starting either kind of upload. Readers without
// random access are spooled once, never buffered without a size bound in RAM.
func deliveryUploadBody(body io.Reader, size int64) (io.ReaderAt, map[string]string, func(), error) {
	h := sha256.New()
	ra, ok := body.(io.ReaderAt)
	cleanup := func() {}
	if ok {
		body = io.NewSectionReader(ra, 0, size)
	} else {
		f, err := os.CreateTemp("", "cos-upload-*")
		if err != nil {
			return nil, nil, nil, err
		}
		cleanup = func() { _ = f.Close(); _ = os.Remove(f.Name()) }
		ra = f
		body = io.TeeReader(body, f)
	}
	if _, err := io.CopyN(h, body, size); err != nil {
		cleanup()
		return nil, nil, nil, errors.New("read COS delivery body failed")
	}
	return ra, map[string]string{"sub2-sha256": hex.EncodeToString(h.Sum(nil))}, cleanup, nil
}

func (s *batchImageCOSDeliveryStore) Put(ctx context.Context, key, contentType string, body io.Reader, size int64) error {
	if err := s.ready(); err != nil {
		return err
	}
	if strings.TrimSpace(key) == "" || body == nil || size <= 0 {
		return errors.New("invalid COS delivery object")
	}
	if ra, ok := body.(io.ReaderAt); ok {
		if normalizedCT, useRelay := s.shouldUseShanghaiRelay(key, contentType, size); useRelay {
			if err := s.putViaShanghaiRelay(ctx, key, normalizedCT, ra, size); err == nil {
				return nil
			} else if ctx.Err() != nil {
				return batchImageCOSOperationError("put COS delivery object", ctx.Err())
			}
			// Fall back cleanly to direct COS PUT using a fresh SectionReader from offset 0.
			body = io.NewSectionReader(ra, 0, size)
		}
	}
	ra, metadata, cleanup, err := deliveryUploadBody(body, size)
	if err != nil {
		return err
	}
	defer cleanup()
	partSize := s.multipartPartSize
	if partSize <= 0 {
		partSize = batchImageCOSMultipartPartSize
	}
	if size > partSize && !s.multipartDenied.Load() {
		fallback, err := s.putMultipart(ctx, key, contentType, ra, size, partSize, metadata)
		if err == nil {
			return nil
		}
		if !fallback {
			return err
		}
	}
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Metadata:      metadata,
		Bucket:        &s.bucket,
		Key:           &key,
		Body:          io.NewSectionReader(ra, 0, size),
		ContentLength: &size,
		ContentType:   &contentType,
	})
	if err != nil {
		return batchImageCOSOperationError("put COS delivery object", err)
	}
	return nil
}

func (s *batchImageCOSDeliveryStore) shouldUseShanghaiRelay(key, contentType string, size int64) (string, bool) {
	if s.shanghaiRelayURL == "" || s.shanghaiHTTP == nil || size <= 0 || size > shanghaidelivery.MaxObjectBytes {
		return "", false
	}
	if until := s.shanghaiUnsupportedUntil.Load(); until > 0 && time.Now().Unix() < until {
		return "", false
	}
	if !shanghaidelivery.AllowedObjectKey(s.deliveryPrefix, key) {
		return "", false
	}
	mimeType, ok := shanghaidelivery.AllowedObjectMIME(contentType)
	// Original-only batch outputs must also bypass the generic relay after
	// the indexer has skipped Shanghai raster staging.
	if strings.HasPrefix(key, s.deliveryPrefix+"/upscaled/") && (mimeType == "image/gif" || mimeType == "image/svg+xml") {
		return "", false
	}
	return mimeType, ok
}

func (s *batchImageCOSDeliveryStore) putViaShanghaiRelay(
	ctx context.Context,
	key, contentType string,
	ra io.ReaderAt,
	size int64,
) error {
	putURL, err := s.PresignPut(ctx, key, batchImageCOSShanghaiPresignTTL)
	if err != nil {
		return err
	}
	endpoint := s.shanghaiRelayURL + "/v1/objects/" + shanghaidelivery.ObjectID(key)
	digest := sha256.New()
	if _, err = io.CopyN(digest, io.NewSectionReader(ra, 0, size), size); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, io.NewSectionReader(ra, 0, size))
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Expect", "100-continue")
	req.Header.Set(shanghaidelivery.ObjectPutHeader, putURL)
	resp, err := s.shanghaiHTTP.Do(req)
	if err != nil {
		slog.Warn("shanghai media relay transport failed; falling back to direct COS", "size_bytes", size)
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode == http.StatusOK {
		var receipt shanghaidelivery.ObjectReceipt
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&receipt) != nil || receipt.Bytes != size || receipt.SHA256 != hex.EncodeToString(digest.Sum(nil)) {
			return errors.New("shanghai object receipt mismatch")
		}
		return nil
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		s.shanghaiUnsupportedUntil.Store(time.Now().Add(batchImageCOSShanghaiNotFoundBackoff).Unix())
		slog.Info("shanghai media relay endpoint not yet available; falling back to direct COS", "status", resp.StatusCode)
		return errors.New("shanghai media relay unsupported")
	}
	slog.Warn("shanghai media relay rejected upload; falling back to direct COS", "status", resp.StatusCode, "size_bytes", size)
	return fmt.Errorf("shanghai media relay status %d", resp.StatusCode)
}

func isBatchImageCOSAccessDenied(err error) bool {
	var respErr *smithyhttp.ResponseError
	if errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusForbidden {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && strings.EqualFold(strings.TrimSpace(apiErr.ErrorCode()), "AccessDenied") {
		return true
	}
	return false
}

func (s *batchImageCOSDeliveryStore) putMultipart(
	ctx context.Context,
	key, contentType string,
	ra io.ReaderAt,
	size, partSize int64,
	metadata map[string]string,
) (bool, error) {
	partCount := int((size + partSize - 1) / partSize)
	if partCount <= 1 || partCount > batchImageCOSMultipartMaxParts {
		return false, errors.New("invalid COS multipart upload size")
	}
	createOut, err := s.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Metadata:    metadata,
		Bucket:      &s.bucket,
		Key:         &key,
		ContentType: &contentType,
	})
	if err != nil {
		if isBatchImageCOSAccessDenied(err) {
			s.multipartDenied.Store(true)
			return true, err
		}
		return false, batchImageCOSOperationError("put COS delivery object", err)
	}
	if createOut == nil || createOut.UploadId == nil || strings.TrimSpace(*createOut.UploadId) == "" {
		return false, errors.New("put COS delivery object failed (category=missing_upload_id)")
	}
	uploadID := *createOut.UploadId
	completed := false
	defer func() {
		if completed {
			return
		}
		abortCtx, abortCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer abortCancel()
		_, _ = s.client.AbortMultipartUpload(abortCtx, &s3.AbortMultipartUploadInput{
			Bucket:   &s.bucket,
			Key:      &key,
			UploadId: &uploadID,
		})
	}()

	workers := batchImageCOSMultipartConcurrency
	if partCount < workers {
		workers = partCount
	}
	parts := make([]s3types.CompletedPart, partCount)
	uploadCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan int, partCount)
	for i := range partCount {
		jobs <- i
	}
	close(jobs)

	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if uploadCtx.Err() != nil {
					return
				}
				offset := int64(idx) * partSize
				partLen := size - offset
				if partLen > partSize {
					partLen = partSize
				}
				partNum := int32(idx + 1)
				var (
					etag    *string
					partErr error
				)
				for attempt := 0; attempt <= batchImageCOSMultipartPartMaxRetries; attempt++ {
					if uploadCtx.Err() != nil {
						partErr = uploadCtx.Err()
						break
					}
					partCtx, partCancel := context.WithTimeout(uploadCtx, batchImageCOSMultipartPartTimeout)
					section := io.NewSectionReader(ra, offset, partLen)
					out, err := s.client.UploadPart(partCtx, &s3.UploadPartInput{
						Bucket:        &s.bucket,
						Key:           &key,
						UploadId:      &uploadID,
						PartNumber:    &partNum,
						Body:          section,
						ContentLength: &partLen,
					})
					partCancel()
					if err == nil && out != nil && out.ETag != nil && strings.TrimSpace(*out.ETag) != "" {
						etag = out.ETag
						partErr = nil
						break
					}
					if err == nil {
						partErr = errors.New("missing multipart ETag")
					} else {
						partErr = err
					}
					// Do not retry non-transient 4xx service errors or parent cancellation.
					if ctx.Err() != nil {
						break
					}
					var respErr *smithyhttp.ResponseError
					if errors.As(partErr, &respErr) && respErr.HTTPStatusCode() >= 400 && respErr.HTTPStatusCode() < 500 && respErr.HTTPStatusCode() != http.StatusTooManyRequests && respErr.HTTPStatusCode() != http.StatusRequestTimeout {
						break
					}
				}
				if partErr != nil {
					errOnce.Do(func() {
						firstErr = partErr
						cancel()
					})
					return
				}
				parts[idx] = s3types.CompletedPart{
					ETag:       etag,
					PartNumber: &partNum,
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return false, batchImageCOSOperationError("put COS delivery object", firstErr)
	}
	if _, err := s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket:          &s.bucket,
		Key:             &key,
		UploadId:        &uploadID,
		MultipartUpload: &s3types.CompletedMultipartUpload{Parts: parts},
	}); err != nil {
		return false, batchImageCOSOperationError("put COS delivery object", err)
	}
	completed = true
	return false, nil
}

type batchImageCOSOperationFailure string

func (e batchImageCOSOperationFailure) Error() string { return string(e) }

func (e batchImageCOSOperationFailure) BatchImageStorageDiagnostic() string { return string(e) }

func batchImageCOSOperationError(operation string, err error) error {
	operation = strings.TrimSpace(operation)
	if operation == "" {
		operation = "COS operation"
	}
	details := make([]string, 0, 4)
	var responseErr *smithyhttp.ResponseError
	if errors.As(err, &responseErr) && responseErr.HTTPStatusCode() > 0 {
		details = append(details, fmt.Sprintf("status=%d", responseErr.HTTPStatusCode()))
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		if code := batchImageCOSDiagnosticToken(apiErr.ErrorCode(), 64); code != "" {
			details = append(details, "code="+code)
		}
	}
	var awsResponseErr *awshttp.ResponseError
	if errors.As(err, &awsResponseErr) {
		if requestID := batchImageCOSDiagnosticToken(awsResponseErr.ServiceRequestID(), 128); requestID != "" {
			details = append(details, "request_id="+requestID)
		}
	}
	details = append(details, "category="+batchImageCOSErrorCategory(err))
	return batchImageCOSOperationFailure(fmt.Sprintf("%s failed (%s)", operation, strings.Join(details, ",")))
}

func batchImageCOSDiagnosticToken(value string, maximum int) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maximum {
		return ""
	}
	for index := 0; index < len(value); index++ {
		character := value[index]
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || character == '_' || character == '-' || character == '.' {
			continue
		}
		return ""
	}
	return value
}

func batchImageCOSErrorCategory(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		return "network_timeout"
	}
	var responseErr *smithyhttp.ResponseError
	if errors.As(err, &responseErr) {
		return "service_api"
	}
	lower := strings.ToLower(err.Error())
	for _, candidate := range []struct {
		needle   string
		category string
	}{
		{needle: "seek", category: "body_seek"},
		{needle: "content length", category: "content_length"},
		{needle: "checksum", category: "checksum"},
		{needle: "signature", category: "signing"},
		{needle: "connection reset", category: "connection_reset"},
		{needle: "tls", category: "tls"},
	} {
		if strings.Contains(lower, candidate.needle) {
			return candidate.category
		}
	}
	return "sdk_transport"
}

func (s *batchImageCOSDeliveryStore) PutIfAbsent(ctx context.Context, key, contentType string, body io.Reader, size int64) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	if strings.TrimSpace(key) == "" || body == nil || size <= 0 {
		return false, errors.New("invalid COS delivery object")
	}
	if err := s.requireNeverVersionedBucket(ctx); err != nil {
		return false, err
	}
	ra, metadata, cleanup, err := deliveryUploadBody(body, size)
	if err != nil {
		return false, err
	}
	defer cleanup()
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Metadata:      metadata,
		Bucket:        &s.bucket,
		Key:           &key,
		Body:          io.NewSectionReader(ra, 0, size),
		ContentLength: &size,
		ContentType:   &contentType,
	}, s3.WithAPIOptions(func(stack *middleware.Stack) error {
		return stack.Build.Add(batchImageCOSForbidOverwriteMiddleware{}, middleware.After)
	}))
	if err == nil {
		return true, nil
	}
	var responseErr *smithyhttp.ResponseError
	var apiErr smithy.APIError
	if errors.As(err, &responseErr) && responseErr.HTTPStatusCode() == http.StatusConflict &&
		errors.As(err, &apiErr) && apiErr.ErrorCode() == "FileAlreadyExists" {
		return false, nil
	}
	// The caller must treat an error as an uncertain claim and must never issue
	// the upstream request from this attempt.
	return false, batchImageCOSOperationError("conditionally put COS delivery object", err)
}

func (s *batchImageCOSDeliveryStore) requireNeverVersionedBucket(ctx context.Context) error {
	result, err := s.client.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: &s.bucket})
	if err != nil || result == nil {
		return errors.New("verify COS bucket versioning failed")
	}
	// Tencent COS ignores x-cos-forbid-overwrite after versioning has been
	// enabled. Suspended buckets are rejected too: they still have versioning
	// history and must not be treated as a never-versioned atomic claim store.
	if strings.TrimSpace(string(result.Status)) != "" {
		return errors.New("COS bucket versioning is incompatible with atomic create")
	}
	return nil
}

func (s *batchImageCOSDeliveryStore) Open(ctx context.Context, key string) (io.ReadCloser, int64, string, error) {
	if err := s.ready(); err != nil {
		return nil, 0, "", err
	}
	result, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key})
	var apiError smithy.APIError
	if errors.As(err, &apiError) && (apiError.ErrorCode() == "NoSuchKey" || apiError.ErrorCode() == "NotFound") {
		return nil, 0, "", service.ErrStudioThumbnailObjectMissing
	}
	if err != nil || result == nil || result.Body == nil {
		return nil, 0, "", errors.New("open COS delivery object failed")
	}
	size := int64(0)
	if result.ContentLength != nil {
		size = *result.ContentLength
	}
	return result.Body, size, strings.TrimSpace(stringValue(result.ContentType)), nil
}

func (s *batchImageCOSDeliveryStore) ready() error {
	if s == nil {
		return errors.New("COS delivery store is disabled")
	}
	if s.initErr != nil {
		return errors.New("COS delivery store initialization failed")
	}
	if s.client == nil || s.presign == nil || s.bucket == "" {
		return errors.New("COS delivery store is not configured")
	}
	return nil
}

func (s *batchImageCOSDeliveryStore) PresignPut(ctx context.Context, key string, expires time.Duration) (string, error) {
	if err := s.ready(); err != nil {
		return "", err
	}
	result, err := s.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket,
		Key:    &key,
	}, s3.WithPresignExpires(expires))
	if err != nil {
		// SDK errors can include the full signed request. Never return them to a
		// caller that may log the error.
		return "", errors.New("presign COS upload failed")
	}
	return result.URL, nil
}

func (s *batchImageCOSDeliveryStore) PresignHead(ctx context.Context, key string, expires time.Duration) (string, error) {
	if err := s.ready(); err != nil {
		return "", err
	}
	result, err := s.presign.PresignHeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &key}, s3.WithPresignExpires(expires))
	if err != nil {
		return "", errors.New("presign COS head failed")
	}
	return result.URL, nil
}

func (s *batchImageCOSDeliveryStore) PresignGet(ctx context.Context, key, filename string, expires time.Duration) (string, error) {
	if err := s.ready(); err != nil {
		return "", err
	}
	if s.cdnSigner != nil {
		signed, err := s.cdnSigner.SignGet(key, expires)
		if err != nil {
			return "", errors.New("presign CDN download failed")
		}
		return signed, nil
	}
	disposition := service.BatchImageContentDispositionAttachment(filename)
	result, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket:                     &s.bucket,
		Key:                        &key,
		ResponseContentDisposition: &disposition,
	}, s3.WithPresignExpires(expires))
	if err != nil {
		return "", errors.New("presign COS download failed")
	}
	return result.URL, nil
}

// CopyObject uses the S3-compatible endpoint and signs the native x-amz-*
// headers. Only a validated key in the configured bucket can be the source.
func (s *batchImageCOSDeliveryStore) CopyObject(ctx context.Context, src, dst, ct string, metadata map[string]string) error {
	if err := s.ready(); err != nil {
		return err
	}
	if !service.ValidDigitalHumanCopy(s.deliveryPrefix, src, dst) || !shanghaidelivery.AllowedObjectKey(s.deliveryPrefix, src) || !shanghaidelivery.AllowedObjectKey(s.deliveryPrefix, dst) {
		return errors.New("invalid COS copy ownership")
	}
	if ct != "video/mp4" && ct != "video/quicktime" && ct != "video/webm" {
		return errors.New("invalid COS copy type")
	}
	digest := service.NormalizeSHA256Hex(metadata["sha256"])
	if digest == "" {
		return errors.New("invalid COS copy digest")
	}
	source, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &src})
	if err != nil && isS3ObjectNotFound(err) {
		return service.ErrBatchImageDeliveryObjectMissing
	}
	if err != nil || source.ContentLength == nil || *source.ContentLength <= 0 || *source.ContentLength > shanghaidelivery.MaxObjectBytes || fmt.Sprint(*source.ContentLength) != metadata["bytes"] {
		return errors.New("COS copy source size mismatch")
	}
	for _, key := range []string{"sha256", "sub2-sha256"} {
		if saved := source.Metadata[key]; saved != "" && !strings.EqualFold(saved, digest) {
			return errors.New("COS copy source digest mismatch")
		}
	}
	copySource := s.bucket + (&url.URL{Path: "/" + src}).EscapedPath()
	_, err = s.client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:            &s.bucket,
		Key:               &dst,
		ContentType:       &ct,
		CopySource:        &copySource,
		CopySourceIfMatch: source.ETag,
		MetadataDirective: s3types.MetadataDirectiveReplace,
		Metadata:          map[string]string{"sha256": digest},
	})
	if err != nil {
		return batchImageCOSOperationError("copy COS delivery object", err)
	}
	n, t, err := s.Head(ctx, dst)
	if err != nil || n != *source.ContentLength || t != ct {
		return errors.New("COS copy destination verification failed")
	}
	return nil
}

func (s *batchImageCOSDeliveryStore) Head(ctx context.Context, key string) (int64, string, error) {
	info, err := s.Stat(ctx, key)
	return info.Size, info.ContentType, err
}

func (s *batchImageCOSDeliveryStore) Stat(ctx context.Context, key string) (service.DeliveryObjectStat, error) {
	if err := s.ready(); err != nil {
		return service.DeliveryObjectStat{}, err
	}
	result, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: &s.bucket,
		Key:    &key,
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return service.DeliveryObjectStat{}, context.Canceled
		}
		if isS3ObjectNotFound(err) {
			return service.DeliveryObjectStat{}, service.ErrBatchImageDeliveryObjectMissing
		}
		return service.DeliveryObjectStat{}, fmt.Errorf("%w: %s", service.ErrBatchImageDeliveryTransient, batchImageCOSOperationError("head COS delivery object", err).Error())
	}
	size := int64(0)
	if result.ContentLength != nil {
		size = *result.ContentLength
	}
	digest := result.Metadata["sub2-sha256"]
	// The S3 decoder only maps x-amz-meta-*. Native COS may return x-cos-meta-*.
	if raw, ok := awsmiddleware.GetRawResponse(result.ResultMetadata).(*smithyhttp.Response); ok && raw != nil && raw.Response != nil {
		if raw.StatusCode != http.StatusOK {
			return service.DeliveryObjectStat{}, service.ErrBatchImageDeliveryTransient
		}
		if cos := raw.Header.Get("X-Cos-Meta-Sub2-Sha256"); cos != "" {
			digest = cos
		}
	}
	return service.DeliveryObjectStat{Size: size, ContentType: strings.TrimSpace(stringValue(result.ContentType)), SHA256: digest}, nil
}

func (s *batchImageCOSDeliveryStore) Exists(ctx context.Context, key string) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	_, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: &s.bucket,
		Key:    &key,
	})
	if err == nil {
		return true, nil
	}
	if isS3ObjectNotFound(err) {
		return false, nil
	}
	return false, errors.New("check COS delivery object failed")
}

func (s *batchImageCOSDeliveryStore) Delete(ctx context.Context, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	if err := s.ready(); err != nil {
		return err
	}
	for start := 0; start < len(keys); start += batchImageCOSDeleteChunkSize {
		end := start + batchImageCOSDeleteChunkSize
		if end > len(keys) {
			end = len(keys)
		}
		objects := make([]s3types.ObjectIdentifier, 0, end-start)
		objectKeys := make([]string, 0, end-start)
		for _, key := range keys[start:end] {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			objectKeys = append(objectKeys, key)
			objects = append(objects, s3types.ObjectIdentifier{Key: &key})
		}
		if len(objects) == 0 {
			continue
		}
		result, err := s.client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
			Bucket: &s.bucket,
			Delete: &s3types.Delete{
				Objects: objects,
				Quiet:   boolPointer(true),
			},
		})
		if err != nil {
			if batchImageCOSDeleteObjectsUnsupported(err) {
				if fallbackErr := s.deleteObjectsIndividually(ctx, objectKeys); fallbackErr != nil {
					return fallbackErr
				}
				continue
			}
			return batchImageCOSOperationError("delete COS delivery objects", err)
		}
		if len(result.Errors) > 0 {
			return fmt.Errorf("delete COS delivery objects returned %d object errors", len(result.Errors))
		}
	}
	return nil
}

func batchImageCOSDeleteObjectsUnsupported(err error) bool {
	var responseErr *smithyhttp.ResponseError
	var apiErr smithy.APIError
	return errors.As(err, &responseErr) && responseErr.HTTPStatusCode() == http.StatusBadRequest &&
		errors.As(err, &apiErr) && apiErr.ErrorCode() == "InvalidRequest"
}

func (s *batchImageCOSDeliveryStore) deleteObjectsIndividually(ctx context.Context, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	workerCount := batchImageCOSDeleteConcurrency
	if workerCount > len(keys) {
		workerCount = len(keys)
	}
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan string)
	var workers sync.WaitGroup
	var firstError error
	var firstErrorOnce sync.Once
	workers.Add(workerCount)
	for worker := 0; worker < workerCount; worker++ {
		go func() {
			defer workers.Done()
			for {
				select {
				case <-workerCtx.Done():
					return
				case key, ok := <-jobs:
					if !ok {
						return
					}
					if _, err := s.client.DeleteObject(workerCtx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key}); err != nil {
						firstErrorOnce.Do(func() {
							firstError = batchImageCOSOperationError("delete COS delivery object", err)
							cancel()
						})
						return
					}
				}
			}
		}()
	}
sendKeys:
	for _, key := range keys {
		select {
		case <-workerCtx.Done():
			break sendKeys
		case jobs <- key:
		}
	}
	close(jobs)
	workers.Wait()
	if firstError != nil {
		return firstError
	}
	if err := ctx.Err(); err != nil {
		return batchImageCOSOperationError("delete COS delivery object", err)
	}
	return nil
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func boolPointer(value bool) *bool {
	return &value
}

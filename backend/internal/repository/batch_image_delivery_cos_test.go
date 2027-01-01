//go:build unit

package repository

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/shanghaidelivery"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/require"
)

const testBatchImageCOSVaultPath = "secret/data/sub2api/test-batch-image-cos"

func testBatchImageCOSConfig(endpoint string) *config.Config {
	return &config.Config{BatchImage: config.BatchImageConfig{
		Enabled:                            true,
		DeliveryCOSEndpoint:                endpoint,
		DeliveryCOSRegion:                  "auto",
		DeliveryCOSBucket:                  "private-bucket",
		DeliveryCOSAccessKeyVaultRef:       "vault://" + testBatchImageCOSVaultPath + "#access_key_id",
		DeliveryCOSSecretAccessKeyVaultRef: "vault://" + testBatchImageCOSVaultPath + "#secret_access_key",
		DeliveryCOSVaultAgentSocket:        batchImageCOSVaultAgentSocket,
		DeliveryCOSForcePathStyle:          true,
	}}
}

func testBatchImageCOSVaultClient(t *testing.T) *http.Client {
	t.Helper()
	return &http.Client{Transport: newInProcessTransport(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/v1/"+testBatchImageCOSVaultPath, r.URL.Path)
		require.Equal(t, "application/json", r.Header.Get("Accept"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"data":{"access_key_id":"test-access","secret_access_key":"test-secret"}}}`)
	}), nil)}
}

func testBatchImageCOSStore(t *testing.T, endpoint string) *batchImageCOSDeliveryStore {
	t.Helper()
	client, err := newS3Client(context.Background(), s3ClientParams{
		Endpoint:        endpoint,
		Region:          "auto",
		AccessKeyID:     "test-access",
		SecretAccessKey: "test-secret",
		ForcePathStyle:  true,
	})
	require.NoError(t, err)
	return &batchImageCOSDeliveryStore{
		client:  client,
		presign: s3.NewPresignClient(client),
		bucket:  "private-bucket",
	}
}

func TestBatchImageCOSOpenDistinguishesMissingObjectFromAccessFailure(t *testing.T) {
	for _, tc := range []struct {
		code    string
		status  int
		missing bool
	}{{"NoSuchKey", http.StatusNotFound, true}, {"AccessDenied", http.StatusForbidden, false}} {
		t.Run(tc.code, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, "<Error><Code>"+tc.code+"</Code><Message>unavailable</Message></Error>")
			}))
			defer server.Close()
			_, _, _, err := testBatchImageCOSStore(t, server.URL).Open(t.Context(), "previews/one.jpg")
			require.Error(t, err)
			require.Equal(t, tc.missing, errors.Is(err, service.ErrStudioThumbnailObjectMissing))
			require.NotContains(t, err.Error(), "test-secret")
		})
	}
}

func TestBatchImageCOSPresignUsesPrivateBucketVirtualHost(t *testing.T) {
	client, err := newS3Client(context.Background(), s3ClientParams{
		Endpoint:        "https://cos.ap-shanghai.myqcloud.com",
		Region:          "ap-shanghai",
		AccessKeyID:     "test-access",
		SecretAccessKey: "test-secret-only",
	})
	require.NoError(t, err)
	store := &batchImageCOSDeliveryStore{client: client, presign: s3.NewPresignClient(client), bucket: "image-1309919944"}
	signed, err := store.PresignPut(
		context.Background(),
		"sub2-batch-image/prod/imgbatch_0123456789abcdef0123456789abcdef/hash/0",
		time.Hour,
	)
	require.NoError(t, err)
	parsed, err := url.Parse(signed)
	require.NoError(t, err)
	require.Equal(t, "https", parsed.Scheme)
	require.Equal(t, "image-1309919944.cos.ap-shanghai.myqcloud.com", parsed.Host)
	require.Contains(t, parsed.Path, "/sub2-batch-image/prod/")
	require.NotEmpty(t, parsed.Query().Get("X-Amz-Signature"))
	require.NotContains(t, signed, "test-secret-only")
}

func TestBatchImageCOSStoreRemainsAvailableWhenUpscaleIsDisabled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.True(t, r.URL.Query().Has("versioning"))
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"/>`)
	}))
	t.Cleanup(server.Close)
	cfg := testBatchImageCOSConfig(server.URL)
	cfg.BatchImage.DeliveryCOSRegion = "ap-shanghai"
	cfg.BatchImage.DeliveryCOSBucket = "image-1309919944"
	cfg.ImageUpscale = config.ImageUpscaleConfig{Enabled: false}

	store, err := provideBatchImageDeliveryObjectStore(cfg, testBatchImageCOSVaultClient(t))
	require.NoError(t, err)
	require.NotNil(t, store)
	cfg.BatchImage.DeliveryCOSSecretAccessKeyVaultRef = ""
	store, err = provideBatchImageDeliveryObjectStore(cfg, testBatchImageCOSVaultClient(t))
	require.NoError(t, err)
	require.Nil(t, store)
}

func TestBatchImageCOSPutIfAbsentUsesAtomicPrecondition(t *testing.T) {
	exists := false
	requestCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Query().Has("versioning") {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"/>`)
			return
		}
		requestCount++
		require.Equal(t, http.MethodPut, r.Method)
		require.Equal(t, "true", r.Header.Get("x-cos-forbid-overwrite"))
		require.Empty(t, r.Header.Get("If-None-Match"))
		_, err := io.Copy(io.Discard, r.Body)
		require.NoError(t, err)
		if exists {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `<Error><Code>FileAlreadyExists</Code><Message>already exists</Message></Error>`)
			return
		}
		exists = true
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	providerStore := testBatchImageCOSStore(t, server.URL)

	created, err := providerStore.PutIfAbsent(context.Background(), "provider/openai/attempt", "text/plain", bytes.NewReader([]byte("owner-a")), 7)
	require.NoError(t, err)
	require.True(t, created)
	created, err = providerStore.PutIfAbsent(context.Background(), "provider/openai/attempt", "text/plain", bytes.NewReader([]byte("owner-b")), 7)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, 2, requestCount)
}

func TestBatchImageCOSPutIfAbsentReportsSanitizedServiceDiagnostics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		if r.Method == http.MethodGet && r.URL.Query().Has("versioning") {
			_, _ = io.WriteString(w, `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"/>`)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `<Error><Code>InvalidRequest</Code><Message>private https://secret.example/token</Message></Error>`)
	}))
	t.Cleanup(server.Close)
	providerStore := testBatchImageCOSStore(t, server.URL)
	created, err := providerStore.PutIfAbsent(context.Background(), "provider/openai/result", "text/plain", bytes.NewReader([]byte("result")), 6)
	require.False(t, created)
	require.ErrorContains(t, err, "status=400")
	require.ErrorContains(t, err, "code=InvalidRequest")
	require.ErrorContains(t, err, "category=service_api")
	require.NotContains(t, err.Error(), "secret.example")
	require.NotContains(t, err.Error(), "private")
}

func TestBatchImageCOSPutReportsSanitizedServiceDiagnostics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPut, r.Method)
		w.Header().Set("Content-Type", "application/xml")
		w.Header().Set("x-amz-request-id", "request-safe-123")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>do not expose https://secret.example/path?signature=private-token</Message><RequestId>request-safe-123</RequestId></Error>`)
	}))
	t.Cleanup(server.Close)

	providerStore := testBatchImageCOSStore(t, server.URL)
	err := providerStore.Put(context.Background(), "provider/openai/output", "application/x-ndjson", bytes.NewReader([]byte("result\n")), 7)
	require.Error(t, err)
	var diagnostic interface{ BatchImageStorageDiagnostic() string }
	require.ErrorAs(t, err, &diagnostic)
	require.Equal(t, err.Error(), diagnostic.BatchImageStorageDiagnostic())
	require.Contains(t, err.Error(), "put COS delivery object failed")
	require.Contains(t, err.Error(), "status=403")
	require.Contains(t, err.Error(), "code=AccessDenied")
	require.Contains(t, err.Error(), "request_id=request-safe-123")
	require.Contains(t, err.Error(), "category=service_api")
	require.False(t, strings.Contains(err.Error(), "secret.example"))
	require.False(t, strings.Contains(err.Error(), "private-token"))
}

func TestBatchImageCOSDeleteReportsSanitizedServiceDiagnostics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.True(t, r.URL.Query().Has("delete"))
		w.Header().Set("Content-Type", "application/xml")
		w.Header().Set("x-amz-request-id", "delete-safe-456")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>do not expose https://secret.example/path?signature=private-token</Message><RequestId>delete-safe-456</RequestId></Error>`)
	}))
	t.Cleanup(server.Close)

	providerStore := testBatchImageCOSStore(t, server.URL)
	err := providerStore.Delete(context.Background(), []string{"provider/openai/input", "provider/openai/output"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "delete COS delivery objects failed")
	require.Contains(t, err.Error(), "status=403")
	require.Contains(t, err.Error(), "code=AccessDenied")
	require.Contains(t, err.Error(), "request_id=delete-safe-456")
	require.Contains(t, err.Error(), "category=service_api")
	require.False(t, strings.Contains(err.Error(), "secret.example"))
	require.False(t, strings.Contains(err.Error(), "private-token"))
}

func TestBatchImageCOSDeleteFallsBackToIndividualDeletesOnInvalidRequest(t *testing.T) {
	var lock sync.Mutex
	bulkCalls := 0
	deleted := make(map[string]int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Query().Has("delete"):
			lock.Lock()
			bulkCalls++
			lock.Unlock()
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `<Error><Code>InvalidRequest</Code><Message>batch checksum unsupported</Message></Error>`)
		case r.Method == http.MethodDelete:
			key := strings.TrimPrefix(r.URL.Path, "/private-bucket/")
			lock.Lock()
			deleted[key]++
			lock.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected COS request: %s %s", r.Method, r.URL.String())
		}
	}))
	t.Cleanup(server.Close)

	providerStore := testBatchImageCOSStore(t, server.URL)
	err := providerStore.Delete(context.Background(), []string{"provider/openai/input", "provider/openai/output"})
	require.NoError(t, err)
	lock.Lock()
	defer lock.Unlock()
	require.Equal(t, 1, bulkCalls)
	require.Equal(t, map[string]int{"provider/openai/input": 1, "provider/openai/output": 1}, deleted)
}

func TestBatchImageCOSOperationErrorClassifiesLocalFailuresWithoutEchoingCause(t *testing.T) {
	err := batchImageCOSOperationError("put COS delivery object", errors.New("failed to seek https://secret.example/private-token"))
	require.Equal(t, "put COS delivery object failed (category=body_seek)", err.Error())
}

func TestBatchImageCOSPutIfAbsentFailsClosedForVersionedBucket(t *testing.T) {
	for _, status := range []string{"Enabled", "Suspended"} {
		t.Run(status, func(t *testing.T) {
			putCount := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Query().Has("versioning") {
					w.Header().Set("Content-Type", "application/xml")
					_, _ = io.WriteString(w, `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>`+status+`</Status></VersioningConfiguration>`)
					return
				}
				putCount++
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(server.Close)

			providerStore := testBatchImageCOSStore(t, server.URL)

			created, err := providerStore.PutIfAbsent(context.Background(), "provider/openai/attempt", "text/plain", bytes.NewReader([]byte("owner-a")), 7)
			require.Error(t, err)
			require.False(t, created)
			require.Equal(t, 0, putCount)
		})
	}
}

func TestBatchImageCOSPutIfAbsentFailsClosedWhenVersioningStateCannotBeRead(t *testing.T) {
	putCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Query().Has("versioning") {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code></Error>`)
			return
		}
		putCount++
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	providerStore := testBatchImageCOSStore(t, server.URL)

	created, err := providerStore.PutIfAbsent(context.Background(), "provider/openai/attempt", "text/plain", bytes.NewReader([]byte("owner-a")), 7)
	require.Error(t, err)
	require.False(t, created)
	require.Equal(t, 0, putCount)
}

func TestBatchImageCOSProviderRejectsVersionedOrUnreadableBucketAtStartup(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
	}{
		{name: "enabled", status: http.StatusOK, body: `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Enabled</Status></VersioningConfiguration>`},
		{name: "suspended", status: http.StatusOK, body: `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Suspended</Status></VersioningConfiguration>`},
		{name: "forbidden", status: http.StatusForbidden, body: `<Error><Code>AccessDenied</Code></Error>`},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, http.MethodGet, r.Method)
				require.True(t, r.URL.Query().Has("versioning"))
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.body)
			}))
			t.Cleanup(server.Close)
			cfg := testBatchImageCOSConfig(server.URL)

			store, err := provideBatchImageDeliveryObjectStore(cfg, testBatchImageCOSVaultClient(t))
			require.Error(t, err)
			require.Nil(t, store)
		})
	}
}

func TestBatchImageCOSVaultCredentialsFailClosed(t *testing.T) {
	cfg := testBatchImageCOSConfig("https://cos.ap-shanghai.myqcloud.com")
	tests := map[string]func(*config.Config){
		"wrong access field": func(cfg *config.Config) {
			cfg.BatchImage.DeliveryCOSAccessKeyVaultRef = "vault://" + testBatchImageCOSVaultPath + "#wrong"
		},
		"different paths": func(cfg *config.Config) {
			cfg.BatchImage.DeliveryCOSSecretAccessKeyVaultRef = "vault://secret/data/sub2api/other#secret_access_key"
		},
		"wrong socket": func(cfg *config.Config) {
			cfg.BatchImage.DeliveryCOSVaultAgentSocket = "/tmp/public.sock"
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			candidate := *cfg
			candidate.BatchImage = cfg.BatchImage
			mutate(&candidate)
			store, err := provideBatchImageDeliveryObjectStore(&candidate, testBatchImageCOSVaultClient(t))
			require.Error(t, err)
			require.Nil(t, store)
		})
	}
}

func TestBatchImageCOSVaultCredentialsAllowMetadata(t *testing.T) {
	cfg := testBatchImageCOSConfig("https://cos.ap-beijing.myqcloud.com")
	for _, secret := range []string{`"test-secret"`, `""`, `null`, `123`, `" trailing "`} {
		client := &http.Client{Transport: newInProcessTransport(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"data":{"data":{"access_key_id":"test-access","secret_access_key":`+secret+`,"owner":"test","version":2}}}`)
		}), nil)}
		b := cfg.BatchImage
		store, err := loadBatchImageCOSVaultCredentials(t.Context(), b.DeliveryCOSVaultAgentSocket, b.DeliveryCOSAccessKeyVaultRef, b.DeliveryCOSSecretAccessKeyVaultRef, client)
		if secret == `"test-secret"` {
			require.NoError(t, err)
			require.NotNil(t, store)
			store.clear()
		} else {
			require.Error(t, err)
			require.Nil(t, store)
		}
	}
}

func TestBatchImageCOSVaultCredentialsRejectIncompletePayload(t *testing.T) {
	cfg := testBatchImageCOSConfig("https://cos.ap-shanghai.myqcloud.com")
	client := &http.Client{Transport: newInProcessTransport(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"data":{"access_key_id":"test-access"}}}`)
	}), nil)}

	store, err := provideBatchImageDeliveryObjectStore(cfg, client)
	require.Error(t, err)
	require.Nil(t, store)
}

func TestBatchImageCOSHeadClassifiesNotFoundTransientAndCanceled(t *testing.T) {
	t.Run("404 maps to object missing", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodHead, r.Method)
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(server.Close)

		_, _, err := testBatchImageCOSStore(t, server.URL).Head(t.Context(), "archives/missing.jsonl")
		require.ErrorIs(t, err, service.ErrBatchImageDeliveryObjectMissing)
		require.NotErrorIs(t, err, service.ErrBatchImageDeliveryTransient)
	})

	for _, tc := range []struct {
		name   string
		status int
	}{
		{name: "403 forbidden maps to transient", status: http.StatusForbidden},
		{name: "503 unavailable maps to transient", status: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, http.MethodHead, r.Method)
				w.Header().Set("x-amz-request-id", "head-req-789")
				w.WriteHeader(tc.status)
			}))
			t.Cleanup(server.Close)

			_, _, err := testBatchImageCOSStore(t, server.URL).Head(t.Context(), "archives/object.jsonl")
			require.ErrorIs(t, err, service.ErrBatchImageDeliveryTransient)
			require.NotErrorIs(t, err, service.ErrBatchImageDeliveryObjectMissing)
			require.NotContains(t, err.Error(), "test-secret")
		})
	}

	t.Run("timeout maps to transient", func(t *testing.T) {
		unblock := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-unblock:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(func() {
			close(unblock)
			server.Close()
		})

		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		_, _, err := testBatchImageCOSStore(t, server.URL).Head(ctx, "archives/slow.jsonl")
		require.ErrorIs(t, err, service.ErrBatchImageDeliveryTransient)
		require.NotErrorIs(t, err, service.ErrBatchImageDeliveryObjectMissing)
		require.NotErrorIs(t, err, context.Canceled)
	})

	t.Run("caller cancel propagates context.Canceled", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(server.Close)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, _, err := testBatchImageCOSStore(t, server.URL).Head(ctx, "archives/canceled.jsonl")
		require.ErrorIs(t, err, context.Canceled)
		require.NotErrorIs(t, err, service.ErrBatchImageDeliveryTransient)
		require.NotErrorIs(t, err, service.ErrBatchImageDeliveryObjectMissing)
	})
}

func TestBatchImageCOSPutUsesMultipartForLargeReaderAt(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 300) // 4800 bytes
	const partSize = 1024                                    // 5 parts (4*1024 + 704)
	var (
		mu             sync.Mutex
		parts          = make(map[int][]byte)
		part2Attempts  atomic.Int32
		completedBody  string
		abortedUploads atomic.Int32
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.Method == http.MethodPost && q.Has("uploads"):
			require.Equal(t, "video/mp4", r.Header.Get("Content-Type"))
			require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(payload)), r.Header.Get("X-Amz-Meta-Sub2-Sha256"))
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<InitiateMultipartUploadResult><Bucket>private-bucket</Bucket><Key>videos/test.mp4</Key><UploadId>up-123</UploadId></InitiateMultipartUploadResult>`)
		case r.Method == http.MethodPut && q.Get("uploadId") == "up-123":
			pn, err := strconv.Atoi(q.Get("partNumber"))
			require.NoError(t, err)
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			// Simulate one transient 503 on part 2 to prove per-part retry succeeds cleanly.
			if pn == 2 && part2Attempts.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, `<Error><Code>ServiceUnavailable</Code><Message>retry</Message></Error>`)
				return
			}
			mu.Lock()
			parts[pn] = body
			mu.Unlock()
			w.Header().Set("ETag", fmt.Sprintf(`"etag-%d"`, pn))
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && q.Get("uploadId") == "up-123":
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			mu.Lock()
			completedBody = string(body)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<CompleteMultipartUploadResult><Bucket>private-bucket</Bucket><Key>videos/test.mp4</Key><ETag>"final-etag"</ETag></CompleteMultipartUploadResult>`)
		case r.Method == http.MethodDelete && q.Get("uploadId") == "up-123":
			abortedUploads.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
		}
	}))
	t.Cleanup(server.Close)

	store := testBatchImageCOSStore(t, server.URL)
	store.multipartPartSize = partSize
	err := store.Put(t.Context(), "videos/test.mp4", "video/mp4", bytes.NewReader(payload), int64(len(payload)))
	require.NoError(t, err)
	require.Equal(t, int32(2), part2Attempts.Load())
	require.Zero(t, abortedUploads.Load())

	var reassembled bytes.Buffer
	for pn := 1; pn <= 5; pn++ {
		require.Contains(t, completedBody, fmt.Sprintf("<PartNumber>%d</PartNumber>", pn))
		require.Contains(t, completedBody, fmt.Sprintf("etag-%d", pn))
		reassembled.Write(parts[pn])
	}
	require.Equal(t, payload, reassembled.Bytes())
}

func TestBatchImageCOSPutMultipartAbortsOnPartFailure(t *testing.T) {
	payload := bytes.Repeat([]byte("abcd"), 600) // 2400 bytes -> 3 parts
	var aborted atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.Method == http.MethodPost && q.Has("uploads"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<InitiateMultipartUploadResult><Bucket>private-bucket</Bucket><Key>videos/fail.mp4</Key><UploadId>up-fail</UploadId></InitiateMultipartUploadResult>`)
		case r.Method == http.MethodPut && q.Get("uploadId") == "up-fail":
			_, _ = io.Copy(io.Discard, r.Body)
			if q.Get("partNumber") == "2" {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>denied</Message></Error>`)
				return
			}
			w.Header().Set("ETag", `"ok"`)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodDelete && q.Get("uploadId") == "up-fail":
			aborted.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
		}
	}))
	t.Cleanup(server.Close)

	store := testBatchImageCOSStore(t, server.URL)
	store.multipartPartSize = 1024
	err := store.Put(t.Context(), "videos/fail.mp4", "video/mp4", bytes.NewReader(payload), int64(len(payload)))
	require.Error(t, err)
	require.Contains(t, err.Error(), "put COS delivery object failed")
	require.Contains(t, err.Error(), "status=403")
	require.Equal(t, int32(1), aborted.Load())
}

func TestBatchImageCOSPutFallsBackToPutObjectWhenMultipartDenied(t *testing.T) {
	payload := bytes.Repeat([]byte("xyz1"), 600) // 2400 bytes > 1024 partSize
	var (
		initCalls atomic.Int32
		putCalls  atomic.Int32
		gotBody   []byte
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.Method == http.MethodPost && q.Has("uploads"):
			initCalls.Add(1)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>multipart not granted</Message></Error>`)
		case r.Method == http.MethodPut && !q.Has("uploadId"):
			putCalls.Add(1)
			b, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			gotBody = b
			w.WriteHeader(http.StatusOK)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.String())
		}
	}))
	t.Cleanup(server.Close)

	store := testBatchImageCOSStore(t, server.URL)
	store.multipartPartSize = 1024
	require.NoError(t, store.Put(t.Context(), "videos/fallback-1.mp4", "video/mp4", bytes.NewReader(payload), int64(len(payload))))
	require.Equal(t, int32(1), initCalls.Load())
	require.Equal(t, int32(1), putCalls.Load())
	require.Equal(t, payload, gotBody)

	// Second large upload skips CreateMultipartUpload once AccessDenied is cached.
	require.NoError(t, store.Put(t.Context(), "videos/fallback-2.mp4", "video/mp4", bytes.NewReader(payload), int64(len(payload))))
	require.Equal(t, int32(1), initCalls.Load())
	require.Equal(t, int32(2), putCalls.Load())
}

func TestBatchImageCOSPutUsesShanghaiRelayForVideoAndCCKeys(t *testing.T) {
	videoBody := []byte("fake-mp4-video-stream-payload")
	audioBody := []byte("fake-mp3-audio-ref-payload")
	otherBody := []byte("other-jsonl-payload")

	var (
		relayHits     atomic.Int32
		directHits    atomic.Int32
		lastPutHeader string
		lastRelayBody []byte
	)
	cosServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(cosServer.Close)

	relayServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		relayHits.Add(1)
		require.Equal(t, http.MethodPut, r.Method)
		lastPutHeader = r.Header.Get(shanghaidelivery.ObjectPutHeader)
		b, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		lastRelayBody = b
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{"bytes":%d,"sha256":"%x"}`, len(b), sha256.Sum256(b))
	}))
	t.Cleanup(relayServer.Close)

	store := testBatchImageCOSStore(t, cosServer.URL)
	store.deliveryPrefix = "sub2-batch-image/prod"
	store.shanghaiRelayURL = relayServer.URL
	store.shanghaiHTTP = relayServer.Client()

	videoKey := "sub2-batch-image/prod/video-studio/u1/job-1/video.mp4"
	require.NoError(t, store.Put(t.Context(), videoKey, "video/mp4", bytes.NewReader(videoBody), int64(len(videoBody))))
	require.Equal(t, int32(1), relayHits.Load())
	require.Equal(t, int32(0), directHits.Load())
	require.Equal(t, videoBody, lastRelayBody)
	require.Contains(t, lastPutHeader, "/"+videoKey)
	require.Contains(t, lastPutHeader, "X-Amz-Signature=")

	ccKey := "sub2-batch-image/prod/cc-private/inputs/job-2/0"
	require.NoError(t, store.Put(t.Context(), ccKey, "audio/mpeg", bytes.NewReader(audioBody), int64(len(audioBody))))
	require.Equal(t, int32(2), relayHits.Load())
	require.Equal(t, int32(0), directHits.Load())
	require.Equal(t, audioBody, lastRelayBody)

	for i, key := range []string{
		"sub2-batch-image/prod/canvas-audio/1/bgm-take.mp3",
		"sub2-batch-image/prod/canvas-bgm-spare/tech-launch/spare-take.mp3",
		"sub2-batch-image/prod/canvas-exports/1/final.mp4",
	} {
		ct := "audio/mpeg"
		if strings.HasSuffix(key, ".mp4") {
			ct = "video/mp4"
		}
		require.NoError(t, store.Put(t.Context(), key, ct, bytes.NewReader(audioBody), int64(len(audioBody))))
		require.Equal(t, int32(3+i), relayHits.Load())
		require.Equal(t, int32(0), directHits.Load())
	}

	imageKey := "sub2-batch-image/prod/upscaled/job-3/00.png"
	require.NoError(t, store.Put(t.Context(), imageKey, "image/png", bytes.NewReader(otherBody), int64(len(otherBody))))
	require.Equal(t, int32(6), relayHits.Load())
	require.Zero(t, directHits.Load())
	require.Contains(t, lastPutHeader, "/"+imageKey)
	require.Equal(t, otherBody, lastRelayBody)

	// Any new subprefix under deliveryPrefix (e.g. digital-human-staging) uses Shanghai relay automatically.
	dhKey := "sub2-batch-image/prod/digital-human-staging/u89/job-4/plate.mp4"
	require.NoError(t, store.Put(t.Context(), dhKey, "video/mp4", bytes.NewReader(otherBody), int64(len(otherBody))))
	require.Equal(t, int32(7), relayHits.Load())
	require.Equal(t, int32(0), directHits.Load())

	// Objects outside deliveryPrefix stay on direct COS path.
	outsideKey := "other-prefix/job-3/00.png"
	require.NoError(t, store.Put(t.Context(), outsideKey, "image/png", bytes.NewReader(otherBody), int64(len(otherBody))))
	require.Equal(t, int32(7), relayHits.Load())
	require.Equal(t, int32(1), directHits.Load())
}

func TestBatchImageCOSPutFallsBackWhenShanghaiRelayUnsupportedOrUnavailable(t *testing.T) {
	payload := []byte("fallback-video-bytes-0123456789")
	for _, tc := range []struct {
		name            string
		relayStatus     int
		wantSecondRelay int32
	}{
		{name: "404 backs off and falls back to direct COS", relayStatus: http.StatusNotFound, wantSecondRelay: 1},
		{name: "400 falls back to direct COS without backoff", relayStatus: http.StatusBadRequest, wantSecondRelay: 2},
		{name: "502 falls back to direct COS without backoff", relayStatus: http.StatusBadGateway, wantSecondRelay: 2},
		{name: "200 with mismatched SHA falls back to direct COS", relayStatus: http.StatusOK, wantSecondRelay: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				relayHits  atomic.Int32
				directHits atomic.Int32
				gotDirect  []byte
			)
			cosServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				directHits.Add(1)
				b, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				gotDirect = b
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(cosServer.Close)

			relayServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				relayHits.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				w.WriteHeader(tc.relayStatus)
				if tc.relayStatus == http.StatusOK {
					_, _ = fmt.Fprintf(w, `{"bytes":%d,"sha256":"%x"}`, len(payload), sha256.Sum256([]byte("other content")))
				}
			}))
			t.Cleanup(relayServer.Close)

			store := testBatchImageCOSStore(t, cosServer.URL)
			store.deliveryPrefix = "sub2-batch-image/prod"
			store.shanghaiRelayURL = relayServer.URL
			store.shanghaiHTTP = relayServer.Client()

			key := "sub2-batch-image/prod/video-studio/u1/job-fb/video.mp4"
			require.NoError(t, store.Put(t.Context(), key, "video/mp4", bytes.NewReader(payload), int64(len(payload))))
			require.Equal(t, int32(1), relayHits.Load())
			require.Equal(t, int32(1), directHits.Load())
			require.Equal(t, payload, gotDirect)

			require.NoError(t, store.Put(t.Context(), key, "video/mp4", bytes.NewReader(payload), int64(len(payload))))
			require.Equal(t, tc.wantSecondRelay, relayHits.Load())
			require.Equal(t, int32(2), directHits.Load())
		})
	}
}

func TestCCVideoLargeUploadFallsBackToMultipartOnOldShanghai(t *testing.T) {
	const size = int64(service.VideoArchiveMaxBytes + 1)
	require.LessOrEqual(t, size, int64(service.CCVideoArchiveMaxBytes))
	require.Equal(t, 300*time.Second, batchImageCOSShanghaiPresignTTL)
	f, err := os.CreateTemp(t.TempDir(), "movie")
	require.NoError(t, err)
	defer f.Close()
	require.NoError(t, f.Truncate(size))
	var bytesSent, parts, relayCalls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/xml")
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/objects/") && r.Method == "PUT":
			relayCalls.Add(1)
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		case q.Has("uploads") && r.Method == "POST":
			_, _ = io.WriteString(w, `<InitiateMultipartUploadResult><UploadId>cc-large</UploadId></InitiateMultipartUploadResult>`)
		case q.Get("uploadId") == "cc-large" && r.Method == "PUT":
			n, e := io.Copy(io.Discard, r.Body)
			if e != nil {
				t.Error(e)
			}
			bytesSent.Add(n)
			parts.Add(1)
			w.Header().Set("ETag", `"part"`)
		case q.Get("uploadId") == "cc-large" && r.Method == "POST":
			_, _ = io.WriteString(w, `<CompleteMultipartUploadResult><ETag>"ok"</ETag></CompleteMultipartUploadResult>`)
		default:
			t.Errorf("unexpected direct or relay request %s", r.Method)
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	store := testBatchImageCOSStore(t, server.URL)
	store.deliveryPrefix = "sub2-batch-image/prod"
	store.shanghaiRelayURL = server.URL
	store.shanghaiHTTP = server.Client()
	key := "sub2-batch-image/prod/video-studio/u1/job-1/video.mp4"
	_, relay := store.shouldUseShanghaiRelay(key, "video/mp4", size)
	require.True(t, relay)
	_, relay = store.shouldUseShanghaiRelay(key, "video/mp4", 300_000_001)
	require.False(t, relay)
	require.NoError(t, store.Put(t.Context(), key, "video/mp4", f, size))
	require.EqualValues(t, 1, relayCalls.Load())
	require.Greater(t, parts.Load(), int64(1))
	require.Equal(t, size, bytesSent.Load())
}

func TestShanghaiRelayAcceptsAnySubprefixAndValidMIMEUnderDeliveryPrefix(t *testing.T) {
	store := &batchImageCOSDeliveryStore{
		deliveryPrefix:   "sub2-batch-image/prod",
		shanghaiRelayURL: "http://100.70.222.94:18486",
		shanghaiHTTP:     &http.Client{},
	}
	for _, tc := range []struct {
		key  string
		mime string
		want bool
	}{
		{"sub2-batch-image/prod/digital-human-staging/u89/job-1/plate_video.mp4", "video/mp4", true},
		{"sub2-batch-image/prod/digital-human-staging/u89/job-1/audio.m4a", "audio/m4a", true},
		{"sub2-batch-image/prod/digital-assets/personal/u89/a1/main.mp4", "video/mp4", true},
		{"sub2-batch-image/prod/future-lane/doc.pdf", "application/pdf", true},
		{"sub2-batch-image/prod/upscaled/batch/a/00.gif", "image/gif", false},
		{"sub2-batch-image/prod/upscaled/batch/a/00.svg", "image/svg+xml; charset=utf-8", false},
		{"sub2-batch-image/prod/upscaled/batch/a/00.png", "image/png", true},
		{"sub2-batch-image/prod/future-lane/art.svg", "image/svg+xml", true},
		{"other-prefix/digital-human-staging/u89/job-1/plate_video.mp4", "video/mp4", false},
		{"sub2-batch-image/prod/../escape/file.mp4", "video/mp4", false},
		{"sub2-batch-image/prod/digital-human-staging/u89/job-1/plate_video.mp4", "not-a-mime", false},
	} {
		_, got := store.shouldUseShanghaiRelay(tc.key, tc.mime, 1024)
		require.Equal(t, tc.want, got, "key=%s mime=%s", tc.key, tc.mime)
	}
}

func TestBatchImageCOSShanghaiRelayTimeout(t *testing.T) {
	client := newShanghaiObjectRelayClient()
	require.Equal(t, 300*time.Second, client.Timeout)
	require.Equal(t, batchImageCOSShanghaiPresignTTL, client.Timeout)
	require.Greater(t, client.Timeout, client.Transport.(*http.Transport).ResponseHeaderTimeout)
}

func TestBatchImageCOSCopyDigitalHumanOwnedFilm(t *testing.T) {
	digest := strings.Repeat("a", 64)
	src := "media/digital-human-staging/u8/job/attempt_modal_a1_x.mp4"
	dst := "media/video-studio/u8/studio/video-copy.mp4"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.Method {
		case "HEAD":
			w.Header().Set("Content-Length", "123")
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("ETag", `"v1"`)
		case "PUT":
			for name, want := range map[string]string{
				"x-amz-copy-source":          "private-bucket/" + src,
				"x-amz-metadata-directive":   "REPLACE",
				"x-amz-meta-sha256":          digest,
				"x-amz-copy-source-if-match": `"v1"`,
				"x-cos-copy-source":          "",
			} {
				if got := r.Header.Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			_, _ = io.WriteString(w, `<CopyObjectResult><ETag>"v1"</ETag></CopyObjectResult>`)
		default:
			t.Error("unexpected media read")
		}
	}))
	defer server.Close()
	s := testBatchImageCOSStore(t, server.URL)
	s.deliveryPrefix = "media"
	metadata := map[string]string{"sha256": digest, "bytes": "123"}
	require.Error(t, s.CopyObject(t.Context(), src, strings.Replace(dst, "u8", "u9", 1), "video/mp4", metadata))
	require.Zero(t, calls.Load())
	require.NoError(t, s.CopyObject(t.Context(), src, dst, "video/mp4", metadata))
	require.EqualValues(t, 3, calls.Load())
}

func TestBatchImageCOSDigestAndStat(t *testing.T) {
	const data = "0000ftypisomtestvideo"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("versioning") {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<VersioningConfiguration/>`)
			return
		}
		switch r.Method {
		case http.MethodPut:
			if r.Header.Get("X-Amz-Meta-Sub2-Sha256") != digest {
				t.Error("missing digest")
			}
			if strings.HasSuffix(r.URL.Path, "stable") && r.Header.Get("X-Cos-Forbid-Overwrite") != "true" {
				t.Error("conditional create required")
			}
			b, err := io.ReadAll(r.Body)
			if err != nil || string(b) != data {
				t.Error("body changed")
			}
		case http.MethodHead:
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.Header().Set("Content-Type", "video/mp4")
			if strings.HasSuffix(r.URL.Path, "cos") {
				w.Header().Set("X-Cos-Meta-Sub2-Sha256", digest)
			} else {
				w.Header().Set("X-Amz-Meta-Sub2-Sha256", digest)
			}
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()
	store := testBatchImageCOSStore(t, server.URL)
	require.NoError(t, store.Put(t.Context(), "plain", "video/mp4", bytes.NewBufferString(data), int64(len(data))))
	ok, err := store.PutIfAbsent(t.Context(), "stable", "video/mp4", strings.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	require.True(t, ok)
	for _, key := range []string{"cos", "amz"} {
		info, err := store.Stat(t.Context(), key)
		require.NoError(t, err)
		require.EqualValues(t, len(data), info.Size)
		require.Equal(t, "video/mp4", info.ContentType)
		require.Equal(t, digest, info.SHA256)
	}
}

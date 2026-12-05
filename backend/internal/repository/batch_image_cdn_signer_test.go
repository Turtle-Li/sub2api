//go:build unit

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/require"
)

func TestBatchImageCDNSignerTypeASHA256(t *testing.T) {
	const secret = "Abc123XYZ789SecretKeyForUnitTest"
	signer, err := newBatchImageCDNSigner("https://img.totools.cn/", secret, 0, "sub2-batch-image/prod/")
	require.NoError(t, err)

	fixedNow := time.Unix(1796500000, 0).UTC()
	signer.now = func() time.Time { return fixedNow }
	signer.randHex = func() (string, error) { return "0123456789abcdef", nil }

	key := "sub2-batch-image/prod/upscaled/imgbatch_abc/hash01/00.png"
	signed, err := signer.SignGet(key, 2*time.Minute)
	require.NoError(t, err)
	require.NotContains(t, signed, secret)

	parsed, err := url.Parse(signed)
	require.NoError(t, err)
	require.Equal(t, "https", parsed.Scheme)
	require.Equal(t, "img.totools.cn", parsed.Host)
	require.Equal(t, "/"+key, parsed.Path)

	wantTS := fixedNow.Add(2 * time.Minute).Unix()
	wantHash := sha256.Sum256([]byte(fmt.Sprintf("/%s-%d-0123456789abcdef-0-%s", key, wantTS, secret)))
	wantSign := fmt.Sprintf("%d-0123456789abcdef-0-%s", wantTS, hex.EncodeToString(wantHash[:]))
	require.Equal(t, wantSign, parsed.Query().Get("sign"))
}

func TestBatchImageCDNSignerRespectsExpireOffset(t *testing.T) {
	signer, err := newBatchImageCDNSigner("https://img.totools.cn", "Key123456789", 60, "sub2-batch-image/prod")
	require.NoError(t, err)
	fixedNow := time.Unix(1796500000, 0).UTC()
	signer.now = func() time.Time { return fixedNow }
	signer.randHex = func() (string, error) { return "deadbeefcafebabe", nil }

	signed, err := signer.SignGet("sub2-batch-image/prod/raw/0000.jsonl", 90*time.Second)
	require.NoError(t, err)
	parsed, err := url.Parse(signed)
	require.NoError(t, err)
	signParam := parsed.Query().Get("sign")
	wantTS := fixedNow.Add(90*time.Second).Unix() - 60
	require.True(t, strings.HasPrefix(signParam, fmt.Sprintf("%d-deadbeefcafebabe-0-", wantTS)))
}

func TestBatchImageCDNSignerRejectsPrefixEscapeAndInvalidInputs(t *testing.T) {
	const secret = "SuperSecretKey9999"
	signer, err := newBatchImageCDNSigner("https://img.totools.cn", secret, 0, "sub2-batch-image/prod/")
	require.NoError(t, err)

	for _, badKey := range []string{
		"",
		"original/private.png",
		"preview/private.png",
		"sub2-batch-image/prod/../original/private.png",
		"sub2-batch-image/prod//double.png",
		"sub2-batch-image/prod/a.png?foo=bar",
		"sub2-batch-image/prod/a.png#frag",
		"sub2-batch-image/prod/a\\b.png",
	} {
		_, err := signer.SignGet(badKey, time.Minute)
		require.Error(t, err, "expected rejection for key %q", badKey)
		require.NotContains(t, err.Error(), secret)
	}

	_, err = signer.SignGet("sub2-batch-image/prod/a.png", 500*time.Millisecond)
	require.Error(t, err)
}

func TestBatchImageCOSStorePresignGetUsesCDNWhilePresignPutStaysOnCOS(t *testing.T) {
	client, err := newS3Client(context.Background(), s3ClientParams{
		Endpoint:        "https://cos.ap-shanghai.myqcloud.com",
		Region:          "ap-shanghai",
		AccessKeyID:     "test-access",
		SecretAccessKey: "test-secret-only",
	})
	require.NoError(t, err)
	signer, err := newBatchImageCDNSigner("https://img.totools.cn", "TestCdnKey123456", 0, "sub2-batch-image/prod/")
	require.NoError(t, err)
	store := &batchImageCOSDeliveryStore{
		client:    client,
		presign:   s3.NewPresignClient(client),
		cdnSigner: signer,
		bucket:    "image-1309919944",
	}

	key := "sub2-batch-image/prod/upscaled/imgbatch_1/hash/00.png"
	getURL, err := store.PresignGet(context.Background(), key, "shot-01.png", 2*time.Minute)
	require.NoError(t, err)
	parsedGet, err := url.Parse(getURL)
	require.NoError(t, err)
	require.Equal(t, "https", parsedGet.Scheme)
	require.Equal(t, "img.totools.cn", parsedGet.Host)
	require.Equal(t, "/"+key, parsedGet.Path)
	require.NotEmpty(t, parsedGet.Query().Get("sign"))
	require.NotContains(t, getURL, "TestCdnKey123456")

	putURL, err := store.PresignPut(context.Background(), key, time.Hour)
	require.NoError(t, err)
	parsedPut, err := url.Parse(putURL)
	require.NoError(t, err)
	require.Equal(t, "image-1309919944.cos.ap-shanghai.myqcloud.com", parsedPut.Host)
}

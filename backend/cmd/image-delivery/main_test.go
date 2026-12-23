package main

import "testing"

func TestValidCOSHost(t *testing.T) {
	for _, host := range []string{"bucket-123.cos.ap-beijing.myqcloud.com", "bucket.s3.us-west-2.amazonaws.com", "bucket.s3.amazonaws.com"} {
		if !validCOSHost(host) {
			t.Errorf("rejected %q", host)
		}
	}
	for _, host := range []string{
		"localhost", "127.0.0.1", "host.internal", "foo.cos-internal.ap-beijing.myqcloud.com",
		"foo.cos.ap-beijing-internal.myqcloud.com", "foo.cos.internal-beijing.myqcloud.com",
		"foo.s3.amazonaws.com:443", "user@foo.s3.amazonaws.com", "foo.s3.amazonaws.com.evil.org",
		"foo.s3.amazonaws.com/a", "https://foo.s3.amazonaws.com", "x..s3.amazonaws.com",
	} {
		if validCOSHost(host) {
			t.Errorf("accepted %q", host)
		}
	}
}

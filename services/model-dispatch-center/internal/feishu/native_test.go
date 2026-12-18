package feishu

import (
	"crypto/sha256"
	"testing"
)

func TestEncryptedV2(t *testing.T) {
	body := []byte(`{"encrypt":"P37w+VZImNgPEO1RBhJ6RtKl7n6zymIbEG1pReEzghk="}`)
	h := sha256.Sum256(append([]byte("123abc test key"), body...))
	data, e := native("123", "abc ", "test key", body, h[:])
	if e != nil || string(data) != "hello world" {
		t.Fatal(e, string(data))
	}
	if _, e = native("123", "abd ", "test key", body, h[:]); e == nil {
		t.Fatal("wrong nonce")
	}
}

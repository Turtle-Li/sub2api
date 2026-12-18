package feishu

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
)

func native(ts, nonce, secret string, body, sig []byte) ([]byte, error) {
	bad := errors.New("invalid native callback")
	h := sha256.New()
	h.Write([]byte(ts + nonce + secret))
	h.Write(body)
	if !hmac.Equal(sig, h.Sum(nil)) {
		return nil, bad
	}
	var env struct{ Encrypt string }
	if json.Unmarshal(body, &env) != nil {
		return nil, bad
	}
	b, e := base64.StdEncoding.DecodeString(env.Encrypt)
	if e != nil || len(b) < 2*aes.BlockSize || len(b)%aes.BlockSize != 0 {
		return nil, bad
	}
	key := sha256.Sum256([]byte(secret))
	block, e := aes.NewCipher(key[:])
	if e != nil {
		return nil, bad
	}
	iv, data := b[:aes.BlockSize], b[aes.BlockSize:]
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(data, data)
	pad := int(data[len(data)-1])
	if pad < 1 || pad > aes.BlockSize || !bytes.Equal(data[len(data)-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		return nil, bad
	}
	return data[:len(data)-pad], nil
}

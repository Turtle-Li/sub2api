package shop

import (
	"encoding/json"
	"fmt"
	infraerrors "github.com/Turtle-Li/sub2-ext/internal/shoperrors"
	"strings"
	"time"

	"unicode/utf8"
)

type shopSecretEnvelope struct {
	OrderID int64  `json:"order_id"`
	Purpose string `json:"purpose"`
	Version int    `json:"version"`
	Content string `json:"content"`
}

func (s *ShopService) encrypt(orderID int64, purpose string, version int, content string) (string, error) {
	if err := s.ready(); err != nil {
		return "", err
	}
	b, err := json.Marshal(shopSecretEnvelope{orderID, purpose, version, content})
	if err != nil {
		return "", fmt.Errorf("encode shop secret: %w", err)
	}
	value, err := s.encryptor.Encrypt(string(b))
	if err != nil {
		return "", infraerrors.ServiceUnavailable("SHOP_ENCRYPTION_FAILED", "资料加密失败，请稍后重试")
	}
	return value, nil
}

func (s *ShopService) decrypt(orderID int64, purpose string, version int, ciphertext string) (string, error) {
	if err := s.ready(); err != nil {
		return "", err
	}
	raw, err := s.encryptor.Decrypt(ciphertext)
	if err != nil {
		return "", infraerrors.ServiceUnavailable("SHOP_DECRYPTION_FAILED", "资料解密失败，请联系客服")
	}
	var env shopSecretEnvelope
	if json.Unmarshal([]byte(raw), &env) != nil || env.OrderID != orderID || env.Purpose != purpose || env.Version != version {
		return "", infraerrors.Conflict("SHOP_SECRET_INVALID", "订单资料校验失败，请联系客服")
	}
	return env.Content, nil
}

func validateShopInput(content, format string) (string, error) {
	if len(content) > 128*1024 || strings.TrimSpace(content) == "" || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return "", infraerrors.BadRequest("SHOP_INPUT_INVALID", "请粘贴完整资料，大小不能超过128KB")
	}
	if format == "text" {
		return "", nil
	}
	check, err := inspectShopSession(content, time.Now())
	if err != nil {
		return "", err
	}
	return check.Account, nil
}

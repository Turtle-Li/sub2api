package shop

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Turtle-Li/sub2-ext/internal/config"
	"github.com/Turtle-Li/sub2-ext/internal/coreclient"
	"github.com/Turtle-Li/sub2-ext/internal/metrics"
	"github.com/Turtle-Li/sub2-ext/internal/shopaction"
	infraerrors "github.com/Turtle-Li/sub2-ext/internal/shoperrors"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ShopService struct {
	db, locks  *pgxpool.Pool
	core       *coreclient.Client
	encryptor  *aesEncryptor
	cfg        config.ShopConfig
	daypassCfg config.ShopDaypassConfig
	actionsCfg config.ShopActionsConfig
	daypass    shopDaypassGateway
	webhook    func(shopaction.Integration) shopaction.Adapter
	paused     bool
	wake       chan int64
	meters     *metrics.Metrics
	log        *slog.Logger
}

func New(db, locks *pgxpool.Pool, core *coreclient.Client, cfg config.ShopConfig, paused bool, meters *metrics.Metrics, log *slog.Logger) (*ShopService, error) {
	key, err := cfg.EncryptionKey()
	if err != nil {
		return nil, err
	}
	defer clear(key)
	enc, err := newEncryptor(key)
	if err != nil {
		return nil, err
	}
	s := &ShopService{db: db, locks: locks, core: core, encryptor: enc, cfg: cfg, daypassCfg: cfg.Daypass, actionsCfg: cfg.Actions, paused: paused, wake: make(chan int64, 256), meters: meters, log: log}
	s.webhook = func(i shopaction.Integration) shopaction.Adapter {
		return shopaction.NewWebhook(i, s.loadActionSigningSecret)
	}
	for _, i := range cfg.Actions.Integrations {
		if i.Adapter == shopaction.Native && cfg.Daypass.ProductID > 0 {
			s.daypass = s.newShopDaypassGateway(i.Endpoint)
			break
		}
	}
	return s, nil
}
func (s *ShopService) ready() error {
	if s == nil || s.db == nil || s.encryptor == nil {
		return infraerrors.ServiceUnavailable("SHOP_ENCRYPTION_UNAVAILABLE", "商城需要配置持久加密密钥，请联系客服")
	}
	return nil
}
func shopConflict() error {
	return infraerrors.Conflict("SHOP_REVISION_CHANGED", "内容已更新，请刷新后重试")
}
func paymentUnavailable() error {
	return infraerrors.Conflict("SHOP_PAYMENT_NOT_ACTIONABLE", "订单当前不可履约")
}
func financeHeld() error {
	return infraerrors.Conflict("SHOP_FINANCIAL_REVIEW", "订单存在支付或退款复核，请先核对资金状态")
}
func orderNotFound() error {
	return infraerrors.NotFound("SHOP_ORDER_NOT_FOUND", "商城订单不存在")
}
func publicCoreError(err error) error {
	var remote *coreclient.HTTPError
	if errors.As(err, &remote) {
		switch remote.Code {
		case "NOT_FOUND":
			return orderNotFound()
		case "SHOP_FINANCIAL_REVIEW", "SHOP_PAYMENT_NOT_ACTIONABLE", "IDEMPOTENCY_KEY_CONFLICT":
			return &infraerrors.Error{Status: remote.Status, Code: remote.Code, Message: remote.Message}
		}
	}
	if err == nil {
		return nil
	}
	return infraerrors.ServiceUnavailable("SHOP_CORE_UNAVAILABLE", "暂时无法核对订单状态，请稍后重试")
}

type aesEncryptor struct{ cipher.AEAD }

func newEncryptor(key []byte) (*aesEncryptor, error) {
	if len(key) != 32 {
		return nil, errors.New("invalid AES-256 key length")
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(b)
	if err != nil {
		return nil, err
	}
	return &aesEncryptor{g}, nil
}
func (e *aesEncryptor) Encrypt(value string) (string, error) {
	n := make([]byte, e.NonceSize())
	if _, err := io.ReadFull(rand.Reader, n); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(e.Seal(n, n, []byte(value), nil)), nil
}
func (e *aesEncryptor) Decrypt(value string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(raw) < e.NonceSize()+e.Overhead() {
		return "", errors.New("invalid shop ciphertext")
	}
	plain, err := e.Open(nil, raw[:e.NonceSize()], raw[e.NonceSize():], nil)
	return string(plain), err
}

func vaultField(ctx context.Context, socket, path, field string) (string, error) {
	if socket == "" {
		return "", errors.New("shop credential source missing")
	}
	transport := &http.Transport{DisableCompression: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
	}}
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://vault"+path, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", errors.New("shop secret unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	defer clear(raw)
	if err != nil || len(raw) > 4096 {
		return "", errors.New("invalid shop secret response")
	}
	var e struct {
		Data struct {
			Data map[string]string `json:"data"`
		} `json:"data"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&e) != nil || d.Decode(new(any)) != io.EOF || len(e.Data.Data) != 1 || strings.TrimSpace(e.Data.Data[field]) == "" {
		return "", errors.New("invalid shop secret response")
	}
	return e.Data.Data[field], nil
}
func (s *ShopService) loadDaypassBearer(ctx context.Context) (string, error) {
	var v string
	var err error
	if s.daypassCfg.BearerFile != "" {
		v, err = config.ReadShopSecret(s.daypassCfg.BearerFile, 128, true)
	} else {
		v, err = vaultField(ctx, s.daypassCfg.VaultSocket, shopDaypassVaultPath, "bearer")
	}
	if err != nil || !validShopDaypassBearer(v) {
		return "", errShopDaypassUnavailable
	}
	return v, nil
}
func (s *ShopService) loadActionSigningSecret(ctx context.Context, alias string) ([]byte, error) {
	unable := &shopaction.Failure{Kind: "CREDENTIAL_UNAVAILABLE", Retryable: true}
	if !config.ShopCredentialAlias.MatchString(alias) {
		return nil, unable
	}
	var v string
	var err error
	if path := s.actionsCfg.SecretFiles[alias]; path != "" {
		v, err = config.ReadShopSecret(path, 512, true)
	} else {
		v, err = vaultField(ctx, s.actionsCfg.VaultSocket, "/v1/secret/data/ops/shop-actions/"+alias, "signing_secret")
	}
	if err != nil || len(v) > 256 || v == "" {
		return nil, unable
	}
	return []byte(v), nil
}

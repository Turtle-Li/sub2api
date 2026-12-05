package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const MaxRequestBody = (1 << 20) - 1
const OutboundService = "sub2-ext"
const BridgeService = "core-bridge"
const WebhookService = "core-webhook"

type Keys struct {
	Secret         string `json:"secret"`
	PreviousSecret string `json:"previous_secret"`
}

type Credential struct {
	Keys
	Scopes []string `json:"scopes"`
}

type Config struct {
	Shop               ShopConfig
	ListenAddress      string
	PGDSN              string
	MaxConns           int32
	MaintenancePaused  bool
	CoreBaseURL        string
	OutboundFile       string
	Outbound           Keys
	InboundFile        string
	InboundBridgeFile  string
	InboundWebhookFile string
	Inbound            map[string]Credential
	TimeWindow         time.Duration
	NonceTTL           time.Duration
}

func Defaults() Config {
	return Config{Shop: shopDefaults(), ListenAddress: "127.0.0.1:8090", MaxConns: 10, TimeWindow: 60 * time.Second, NonceTTL: 120 * time.Second}
}

func FromEnv() (Config, error) {
	c := Defaults()
	if raw, ok := os.LookupEnv("SUB2_EXT_MAINTENANCE_PAUSED"); ok {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, errors.New("SUB2_EXT_MAINTENANCE_PAUSED must be a boolean")
		}
		c.MaintenancePaused = value
	}
	for name, dst := range map[string]*string{
		"LISTEN_ADDRESS": &c.ListenAddress, "PG_DSN": &c.PGDSN, "CORE_BASE_URL": &c.CoreBaseURL,
		"OUTBOUND_FILE": &c.OutboundFile, "OUTBOUND_SECRET": &c.Outbound.Secret, "OUTBOUND_PREVIOUS_SECRET": &c.Outbound.PreviousSecret,
		"INBOUND_FILE": &c.InboundFile, "INBOUND_BRIDGE_FILE": &c.InboundBridgeFile, "INBOUND_WEBHOOK_FILE": &c.InboundWebhookFile,
	} {
		if value, ok := os.LookupEnv("SUB2_EXT_" + name); ok {
			*dst = value
		}
	}
	for name, set := range map[string]func(int32){"PG_MAX_CONNS": func(v int32) { c.MaxConns = v }, "TIME_WINDOW_SEC": func(v int32) { c.TimeWindow = time.Duration(v) * time.Second }, "NONCE_TTL_SEC": func(v int32) { c.NonceTTL = time.Duration(v) * time.Second }} {
		if value, ok := os.LookupEnv("SUB2_EXT_" + name); ok {
			n, err := strconv.ParseInt(value, 10, 32)
			if err != nil {
				return Config{}, fmt.Errorf("SUB2_EXT_%s must be an integer", name)
			}
			set(int32(n))
		}
	}
	if text, ok := os.LookupEnv("SUB2_EXT_INBOUND_JSON"); ok {
		if err := decodeDocument(strings.NewReader(text), &c.Inbound); err != nil {
			return Config{}, fmt.Errorf("SUB2_EXT_INBOUND_JSON: %w", err)
		}
		if c.Inbound == nil {
			return Config{}, errors.New("SUB2_EXT_INBOUND_JSON must be an object")
		}
	}
	if path := os.Getenv("SUB2_EXT_SHOP_CONFIG_FILE"); path != "" {
		f, err := os.Open(path)
		if err != nil {
			return Config{}, errors.New("shop configuration file unavailable")
		}
		defer f.Close()
		if err := decodeDocument(io.LimitReader(f, MaxRequestBody+1), &c.Shop); err != nil {
			return Config{}, fmt.Errorf("shop configuration: %w", err)
		}
	}
	return c, c.Validate()
}

func Origin(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(value, "#") {
		return nil, errors.New("Core URL must be an HTTP(S) origin without credentials, path, query or fragment")
	}
	return u, nil
}

func (c Config) Validate() error {
	if err := c.Shop.validate(); err != nil {
		return err
	}
	_, p, err := net.SplitHostPort(c.ListenAddress)
	port, pErr := strconv.ParseUint(p, 10, 16)
	if err != nil || pErr != nil || port == 0 {
		return errors.New("listen address must include a valid port")
	}
	if c.MaxConns < 1 || c.MaxConns > 100 {
		return errors.New("PG max connections must be in [1, 100]")
	}
	if strings.TrimSpace(c.PGDSN) == "" {
		return errors.New("PG DSN is required")
	}
	if _, err = pgxpool.ParseConfig(c.PGDSN); err != nil {
		return errors.New("invalid PG DSN")
	}
	if _, err = Origin(c.CoreBaseURL); err != nil {
		return err
	}
	if c.TimeWindow < time.Second || c.TimeWindow > 60*time.Second || c.TimeWindow%time.Second != 0 {
		return errors.New("timestamp window must be [1, 60] whole seconds")
	}
	if c.NonceTTL < 2*c.TimeWindow || c.NonceTTL%time.Second != 0 {
		return errors.New("nonce TTL must be whole seconds and at least twice the timestamp window")
	}
	out, err := c.ReadOutbound()
	if err != nil {
		return err
	}
	in, err := c.ReadInbound()
	if err != nil {
		return err
	}
	for _, cred := range in {
		if shareKey(out, cred.Keys) {
			return errors.New("inbound and outbound HMAC secrets must be independent")
		}
	}
	return nil
}

func shareKey(a, b Keys) bool {
	return a.Secret == b.Secret || a.Secret == b.PreviousSecret || a.PreviousSecret != "" && (a.PreviousSecret == b.Secret || a.PreviousSecret == b.PreviousSecret)
}

func (c Config) ReadOutbound() (Keys, error) {
	k := c.Outbound
	if c.OutboundFile != "" {
		if k != (Keys{}) {
			return Keys{}, errors.New("outbound file and inline keys are mutually exclusive")
		}
		if err := readFile(c.OutboundFile, &k); err != nil {
			return Keys{}, fmt.Errorf("outbound key file: %w", err)
		}
	}
	if err := validateKeys(k); err != nil {
		return Keys{}, err
	}
	return k, nil
}

var scopePattern = regexp.MustCompile(`^[a-z0-9_]+:[a-z0-9_]+$`)

func (c Config) ReadInbound() (map[string]Credential, error) {
	services := c.Inbound
	if c.InboundBridgeFile != "" || c.InboundWebhookFile != "" {
		if c.InboundFile != "" || c.Inbound != nil {
			return nil, errors.New("per-service credential files are mutually exclusive with an inbound table")
		}
		services = make(map[string]Credential, 2)
		paths := []struct{ service, path string }{{BridgeService, c.InboundBridgeFile}, {WebhookService, c.InboundWebhookFile}}
		for _, source := range paths {
			if source.path == "" {
				continue
			}
			var cred Credential
			if err := readFile(source.path, &cred); err != nil {
				return nil, fmt.Errorf("%s credential file: %w", source.service, err)
			}
			services[source.service] = cred
		}
	}
	if c.InboundFile != "" {
		if services != nil {
			return nil, errors.New("inbound file and inline credentials are mutually exclusive")
		}
		if err := readFile(c.InboundFile, &services); err != nil {
			return nil, fmt.Errorf("inbound credentials file: %w", err)
		}
	}
	if len(services) == 0 {
		return nil, errors.New("at least one inbound credential is required")
	}
	for name, cred := range services {
		if name != BridgeService && name != WebhookService {
			return nil, errors.New("invalid inbound service")
		}
		if err := validateKeys(cred.Keys); err != nil {
			return nil, err
		}
		if len(cred.Scopes) == 0 {
			return nil, errors.New("inbound service scopes are required")
		}
		for _, scope := range cred.Scopes {
			if !scopePattern.MatchString(scope) {
				return nil, errors.New("invalid inbound service scope")
			}
		}
	}
	if a, ok := services[BridgeService]; ok {
		if b, ok := services[WebhookService]; ok && shareKey(a.Keys, b.Keys) {
			return nil, errors.New("bridge and webhook secrets must be independent")
		}
	}
	return services, nil
}

func validateKeys(k Keys) error {
	valid := func(s string) bool { return len(s) >= 32 && strings.TrimSpace(s) != "" }
	if !valid(k.Secret) || (k.PreviousSecret != "" && !valid(k.PreviousSecret)) {
		return errors.New("HMAC keys must be nonblank and at least 32 bytes")
	}
	return nil
}

func readFile(path string, dst any) error {
	if !filepath.IsAbs(path) {
		return errors.New("path must be absolute")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("unreadable regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return errors.New("unreadable regular file")
	}
	defer func() { _ = f.Close() }()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return errors.New("invalid file size or type")
	}
	return decodeDocument(f, dst)
}

func decodeDocument(r io.Reader, dst any) error {
	limited := &io.LimitedReader{R: r, N: (64 << 10) + 1}
	d := json.NewDecoder(limited)
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || !errors.Is(d.Decode(new(any)), io.EOF) || limited.N == 0 {
		return errors.New("invalid JSON or exceeds 64 KiB")
	}
	return nil
}

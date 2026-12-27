package config

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/viper"
)

type VideoBreakdownConfig struct {
	Enabled              bool   `mapstructure:"enabled"`
	PreprocessURL        string `mapstructure:"preprocess_url" json:"-"`
	PreprocessAPIKey     string `mapstructure:"preprocess_api_key" json:"-"`
	PreprocessAPIKeyFile string `mapstructure:"preprocess_api_key_file" json:"-"`
	ProvidersJSON        string `mapstructure:"providers_json" json:"-"`
	ProvidersFile        string `mapstructure:"providers_file" json:"-"`
	MaxVideoBytes        int64  `mapstructure:"max_video_bytes"`
	MaxDurationSeconds   int    `mapstructure:"max_duration_seconds"`
	MaxConcurrent        int    `mapstructure:"max_concurrent"`
	MaxQueue             int    `mapstructure:"max_queue"`
	DailyLimit           int    `mapstructure:"daily_limit"`
	PerMinuteLimit       int    `mapstructure:"per_minute_limit"`
	JobTTLMinutes        int    `mapstructure:"job_ttl_minutes"`
	UseMediaToolsASR     bool   `mapstructure:"use_media_tools_asr"`
}

// Register nested keys for AutomaticEnv + Unmarshal, including zero values.
func setBreakdownDefaults(v *viper.Viper) {
	for key, value := range map[string]any{
		"enabled": false, "preprocess_url": "", "preprocess_api_key": "", "preprocess_api_key_file": "", "providers_json": "", "providers_file": "",
		"max_video_bytes": int64(100 << 20), "max_duration_seconds": 180, "max_concurrent": 2, "max_queue": 8, "daily_limit": 20, "per_minute_limit": 4, "job_ttl_minutes": 120, "use_media_tools_asr": true,
	} {
		v.SetDefault("video_breakdown."+key, value)
	}
}

type VideoBreakdownProviderConfig struct {
	ID                     string   `json:"id"`
	Label                  string   `json:"label"`
	Driver                 string   `json:"driver"`
	AdapterTier            string   `json:"adapter_tier"`
	AccountID              int64    `json:"account_id,omitempty"`
	BaseURL                string   `json:"base_url"`
	Model                  string   `json:"model"`
	APIKey                 string   `json:"-"`
	APIKeyFile             string   `json:"api_key_file"`
	APIKeyEnv              string   `json:"api_key_env"`
	AuthMode               string   `json:"auth_mode"`
	Priority               int      `json:"priority"`
	FallbackTo             []string `json:"fallback_to"`
	SupportsAudio          bool     `json:"supports_audio"`
	MediaResolution        string   `json:"media_resolution"`
	DisableThinking        bool     `json:"disable_thinking,omitempty"`
	MaxDurationSeconds     int      `json:"max_duration_seconds"`
	TimeoutSeconds         int      `json:"timeout_seconds"`
	EstimatedCreditsPerMin float64  `json:"estimated_credits_per_min"`
	Enabled                bool     `json:"enabled"`
	Tags                   []string `json:"tags"`
	Notes                  string   `json:"notes"`
}

var errInvalidBreakdownConfig = errors.New("invalid video breakdown configuration")
var breakdownID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)

func breakdownSecret(file, env, plain string) (string, error) {
	if file != "" {
		b, e := os.ReadFile(file)
		if e != nil {
			return "", errInvalidBreakdownConfig
		}
		plain = string(b)
	} else if env != "" {
		plain = os.Getenv(env)
	}
	plain = strings.TrimSpace(plain)
	if (plain == "" && (file != "" || env != "")) || strings.ContainsAny(plain, "\r\n") {
		return "", errInvalidBreakdownConfig
	}
	return plain, nil
}

func breakdownEndpoint(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.RawQuery == "" && u.Fragment == "" && u.User == nil
}

// Resolve only once, at construction. Never return parser/file errors with secret material.
func (c *VideoBreakdownConfig) Resolve() ([]VideoBreakdownProviderConfig, error) {
	if !c.Enabled {
		return nil, nil
	}
	c.PreprocessURL = strings.TrimRight(c.PreprocessURL, "/")
	if !breakdownEndpoint(c.PreprocessURL) || c.MaxVideoBytes <= 0 || c.MaxVideoBytes > 1<<30 || c.MaxDurationSeconds <= 0 || c.MaxConcurrent < 1 || c.MaxConcurrent > 1024 || c.MaxQueue < 0 || c.MaxQueue > 10000 || c.DailyLimit <= 0 || c.PerMinuteLimit <= 0 || c.JobTTLMinutes <= 0 || c.JobTTLMinutes > 525600 {
		return nil, errInvalidBreakdownConfig
	}
	var err error
	c.PreprocessAPIKey, err = breakdownSecret(c.PreprocessAPIKeyFile, "", c.PreprocessAPIKey)
	if err != nil {
		return nil, err
	}
	raw := []byte(c.ProvidersJSON)
	if c.ProvidersFile != "" {
		raw, err = os.ReadFile(c.ProvidersFile)
		if err != nil {
			return nil, errInvalidBreakdownConfig
		}
	}
	var rows []struct {
		VideoBreakdownProviderConfig
		Inline string `json:"api_key"`
	}
	if json.Unmarshal(raw, &rows) != nil || len(rows) == 0 {
		return nil, errInvalidBreakdownConfig
	}
	seen := map[string]bool{"auto": true}
	var out []VideoBreakdownProviderConfig
	for _, r := range rows {
		p := r.VideoBreakdownProviderConfig
		if seen[p.ID] || !breakdownID.MatchString(p.ID) {
			return nil, errInvalidBreakdownConfig
		}
		seen[p.ID] = true
		if !p.Enabled {
			continue
		}
		if p.Label == "" {
			p.Label = p.ID
		}
		if p.Model == "" {
			p.Model = p.ID
		}
		if p.MaxDurationSeconds == 0 || p.MaxDurationSeconds > c.MaxDurationSeconds {
			p.MaxDurationSeconds = c.MaxDurationSeconds
		}
		if p.TimeoutSeconds == 0 {
			p.TimeoutSeconds = 120
		}
		if p.AccountID < 0 {
			return nil, errInvalidBreakdownConfig
		}
		p.BaseURL = strings.TrimRight(p.BaseURL, "/")
		if p.Driver == "local_mlx" && p.BaseURL == "" {
			p.BaseURL = c.PreprocessURL
		}
		if p.BaseURL != "" && !breakdownEndpoint(p.BaseURL) {
			return nil, errInvalidBreakdownConfig
		}
		if p.BaseURL == "" && p.AccountID == 0 {
			return nil, errInvalidBreakdownConfig
		}
		if p.MaxDurationSeconds < 1 || p.TimeoutSeconds < 1 || p.TimeoutSeconds > 3600 || p.EstimatedCreditsPerMin < 0 {
			return nil, errInvalidBreakdownConfig
		}
		p.MediaResolution = strings.ToLower(strings.TrimSpace(p.MediaResolution))
		switch p.MediaResolution {
		case "", "low", "medium", "high":
		default:
			return nil, errInvalidBreakdownConfig
		}
		switch p.Driver {
		case "gemini_native", "local_mlx":
			if p.AdapterTier != "native_av" {
				return nil, errInvalidBreakdownConfig
			}
		case "openai_compat":
			if p.AdapterTier != "native_video_frames" && p.AdapterTier != "contact_sheet" {
				return nil, errInvalidBreakdownConfig
			}
		default:
			return nil, errInvalidBreakdownConfig
		}
		if p.AuthMode == "" && p.BaseURL != "" {
			p.AuthMode = "bearer"
			u, _ := url.Parse(p.BaseURL)
			if p.Driver == "gemini_native" && strings.EqualFold(u.Hostname(), "generativelanguage.googleapis.com") {
				p.AuthMode = "x-goog-api-key"
			}
		}
		if p.AuthMode != "" && p.AuthMode != "bearer" && p.AuthMode != "x-goog-api-key" {
			return nil, errInvalidBreakdownConfig
		}
		p.APIKey, err = breakdownSecret(p.APIKeyFile, p.APIKeyEnv, r.Inline)
		if err != nil {
			p.Enabled = false
		} else if p.APIKey == "" && p.Driver == "local_mlx" && p.BaseURL == c.PreprocessURL {
			p.APIKey = c.PreprocessAPIKey
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Priority < out[j].Priority })
	return out, nil
}

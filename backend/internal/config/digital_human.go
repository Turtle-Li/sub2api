package config

import (
	"errors"
	"math"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/viper"
)

// Credentials are process-only injections, never config-file or JSON fields.
type DigitalHumanConfig struct {
	Enabled                   bool     `mapstructure:"enabled"`
	A1Providers               []string `mapstructure:"a1_providers"`
	B1Providers               []string `mapstructure:"b1_providers"`
	DefaultAudioGuideScale    float64  `mapstructure:"default_audio_guide_scale"`
	DefaultInferenceSteps     int      `mapstructure:"default_inference_steps"`
	DefaultFastInferenceSteps int      `mapstructure:"default_fast_inference_steps"`
	DefaultFPS                int      `mapstructure:"default_fps"`

	ColabEnabled               bool   `mapstructure:"colab_enabled"`
	ColabBaseURL               string `mapstructure:"colab_base_url"`
	ColabToken                 string `mapstructure:"-" json:"-" yaml:"-"`
	ColabBigBootTimeoutSeconds int    `mapstructure:"colab_big_boot_timeout_seconds"`
	ColabBigCooldownSeconds    int    `mapstructure:"colab_big_cooldown_seconds"`
	ColabL4CooldownSeconds     int    `mapstructure:"colab_l4_cooldown_seconds"`
	ColabRequestTimeoutSeconds int    `mapstructure:"colab_request_timeout_seconds"`

	ModalEnabled              bool    `mapstructure:"modal_enabled"`
	ModalEndpointURL          string  `mapstructure:"modal_endpoint_url" json:"-"`
	ModalBillingEndpointURL   string  `mapstructure:"modal_billing_endpoint_url" json:"-"`
	ModalToken                string  `mapstructure:"-" json:"-" yaml:"-"`
	ModalMonthlyFreeBudgetUSD float64 `mapstructure:"modal_monthly_free_budget_usd"`
	ModalRateUSDPerSec        float64 `mapstructure:"modal_rate_usd_per_sec"`
	ModalTimeoutSeconds       int     `mapstructure:"modal_timeout_seconds"`
	ModalCooldownSeconds      int     `mapstructure:"modal_cooldown_seconds"`

	RunningHubEnabled               bool   `mapstructure:"runninghub_enabled"`
	RunningHubBaseURL               string `mapstructure:"runninghub_base_url"`
	RunningHubAPIKey                string `mapstructure:"-" json:"-" yaml:"-"`
	RunningHubAPIMode               string `mapstructure:"runninghub_api_mode"`
	RunningHubTargetType            string `mapstructure:"runninghub_target_type"`
	RunningHubUploadMedia           bool   `mapstructure:"runninghub_upload_media"`
	RunningHubWorkflowID            string `mapstructure:"runninghub_workflow_id"`
	RunningHubFastWorkflowID        string `mapstructure:"runninghub_fast_workflow_id"`
	RunningHubImageWorkflowID       string `mapstructure:"runninghub_image_workflow_id"`
	RunningHubFastImageWorkflowID   string `mapstructure:"runninghub_fast_image_workflow_id"`
	RunningHubA1WorkflowID          string `mapstructure:"runninghub_a1_workflow_id"`
	RunningHubInstanceType          string `mapstructure:"runninghub_instance_type"`
	RunningHubVideoNodeID           string `mapstructure:"runninghub_video_node_id"`
	RunningHubImageNodeID           string `mapstructure:"runninghub_image_node_id"`
	RunningHubAudioNodeID           string `mapstructure:"runninghub_audio_node_id"`
	RunningHubImageAudioNodeID      string `mapstructure:"runninghub_image_audio_node_id"`
	RunningHubPromptNodeID          string `mapstructure:"runninghub_prompt_node_id"`
	RunningHubImagePromptNodeID     string `mapstructure:"runninghub_image_prompt_node_id"`
	RunningHubWidthNodeID           string `mapstructure:"runninghub_width_node_id"`
	RunningHubHeightNodeID          string `mapstructure:"runninghub_height_node_id"`
	RunningHubImageWidthNodeID      string `mapstructure:"runninghub_image_width_node_id"`
	RunningHubImageHeightNodeID     string `mapstructure:"runninghub_image_height_node_id"`
	RunningHubStepsNodeID           string `mapstructure:"runninghub_steps_node_id"`
	RunningHubImageStepsNodeID      string `mapstructure:"runninghub_image_steps_node_id"`
	RunningHubCropModeNodeID        string `mapstructure:"runninghub_crop_mode_node_id"`
	RunningHubAudioScaleNodeID      string `mapstructure:"runninghub_audio_scale_node_id"`
	RunningHubImageAudioScaleNodeID string `mapstructure:"runninghub_image_audio_scale_node_id"`
	RunningHubFPSNodeID             string `mapstructure:"runninghub_fps_node_id"`
	RunningHubA1VideoNodeID         string `mapstructure:"runninghub_a1_video_node_id"`
	RunningHubA1AudioNodeID         string `mapstructure:"runninghub_a1_audio_node_id"`
	RunningHubPollIntervalMillis    int    `mapstructure:"runninghub_poll_interval_millis"`
	RunningHubTimeoutSeconds        int    `mapstructure:"runninghub_timeout_seconds"`
	RunningHubCooldownSeconds       int    `mapstructure:"runninghub_cooldown_seconds"`

	PPIOEnabled         bool   `mapstructure:"ppio_enabled"`
	PPIOEndpointURL     string `mapstructure:"ppio_endpoint_url" json:"-"`
	PPIOAPIKey          string `mapstructure:"-" json:"-" yaml:"-"`
	PPIOTimeoutSeconds  int    `mapstructure:"ppio_timeout_seconds"`
	PPIOCooldownSeconds int    `mapstructure:"ppio_cooldown_seconds"`

	AI302Enabled            bool   `mapstructure:"ai302_enabled"`
	AI302BaseURL            string `mapstructure:"ai302_base_url"`
	AI302APIKey             string `mapstructure:"-" json:"-" yaml:"-"`
	AI302Model              string `mapstructure:"ai302_model"`
	AI302Resolution         string `mapstructure:"ai302_resolution"`
	AI302PollIntervalMillis int    `mapstructure:"ai302_poll_interval_millis"`
	AI302TimeoutSeconds     int    `mapstructure:"ai302_timeout_seconds"`
}

func DefaultDigitalHumanConfig() DigitalHumanConfig {
	return DigitalHumanConfig{
		A1Providers: []string{"colab_l4", "modal", "runninghub"}, B1Providers: []string{"colab_big", "modal", "runninghub"},
		DefaultAudioGuideScale: 1.5, DefaultInferenceSteps: 6, DefaultFastInferenceSteps: 4, DefaultFPS: 25,
		ColabBigBootTimeoutSeconds: 45, ColabBigCooldownSeconds: 900, ColabL4CooldownSeconds: 120, ColabRequestTimeoutSeconds: 1800,
		ModalMonthlyFreeBudgetUSD: 28, ModalRateUSDPerSec: 0.001334, ModalTimeoutSeconds: 900, ModalCooldownSeconds: 120,
		RunningHubBaseURL: "https://www.runninghub.cn", RunningHubAPIMode: "v1", RunningHubTargetType: "workflow", RunningHubInstanceType: "default", RunningHubPollIntervalMillis: 3000, RunningHubTimeoutSeconds: 1800, RunningHubCooldownSeconds: 60,
		PPIOTimeoutSeconds: 1800, PPIOCooldownSeconds: 120,
		AI302BaseURL: "https://api.302.ai", AI302Model: "wavespeed-ai/infinitetalk-fast/video-to-video", AI302Resolution: "480p", AI302PollIntervalMillis: 3000, AI302TimeoutSeconds: 900,
	}
}

func setDigitalHumanDefaults() {
	c := DefaultDigitalHumanConfig()
	viper.SetDefault("digital_human.enabled", false)
	viper.SetDefault("digital_human.a1_providers", c.A1Providers)
	viper.SetDefault("digital_human.b1_providers", c.B1Providers)
	viper.SetDefault("digital_human.default_audio_guide_scale", c.DefaultAudioGuideScale)
	viper.SetDefault("digital_human.default_inference_steps", c.DefaultInferenceSteps)
	viper.SetDefault("digital_human.default_fast_inference_steps", c.DefaultFastInferenceSteps)
	viper.SetDefault("digital_human.default_fps", c.DefaultFPS)
	viper.SetDefault("digital_human.colab_enabled", false)
	viper.SetDefault("digital_human.colab_base_url", "")
	viper.SetDefault("digital_human.colab_big_boot_timeout_seconds", c.ColabBigBootTimeoutSeconds)
	viper.SetDefault("digital_human.colab_big_cooldown_seconds", c.ColabBigCooldownSeconds)
	viper.SetDefault("digital_human.colab_l4_cooldown_seconds", c.ColabL4CooldownSeconds)
	viper.SetDefault("digital_human.colab_request_timeout_seconds", c.ColabRequestTimeoutSeconds)
	viper.SetDefault("digital_human.modal_enabled", false)
	viper.SetDefault("digital_human.modal_endpoint_url", "")
	viper.SetDefault("digital_human.modal_billing_endpoint_url", "")
	viper.SetDefault("digital_human.modal_monthly_free_budget_usd", c.ModalMonthlyFreeBudgetUSD)
	viper.SetDefault("digital_human.modal_rate_usd_per_sec", c.ModalRateUSDPerSec)
	viper.SetDefault("digital_human.modal_timeout_seconds", c.ModalTimeoutSeconds)
	viper.SetDefault("digital_human.modal_cooldown_seconds", c.ModalCooldownSeconds)
	viper.SetDefault("digital_human.runninghub_enabled", false)
	viper.SetDefault("digital_human.runninghub_base_url", c.RunningHubBaseURL)
	viper.SetDefault("digital_human.runninghub_api_mode", c.RunningHubAPIMode)
	viper.SetDefault("digital_human.runninghub_target_type", c.RunningHubTargetType)
	viper.SetDefault("digital_human.runninghub_upload_media", false)
	viper.SetDefault("digital_human.runninghub_workflow_id", "")
	viper.SetDefault("digital_human.runninghub_fast_workflow_id", "")
	viper.SetDefault("digital_human.runninghub_image_workflow_id", "")
	viper.SetDefault("digital_human.runninghub_fast_image_workflow_id", "")
	viper.SetDefault("digital_human.runninghub_a1_workflow_id", "")
	viper.SetDefault("digital_human.runninghub_instance_type", c.RunningHubInstanceType)
	viper.SetDefault("digital_human.runninghub_video_node_id", "")
	viper.SetDefault("digital_human.runninghub_image_node_id", "")
	viper.SetDefault("digital_human.runninghub_audio_node_id", "")
	viper.SetDefault("digital_human.runninghub_image_audio_node_id", "")
	viper.SetDefault("digital_human.runninghub_prompt_node_id", "")
	viper.SetDefault("digital_human.runninghub_image_prompt_node_id", "")
	viper.SetDefault("digital_human.runninghub_width_node_id", "")
	viper.SetDefault("digital_human.runninghub_height_node_id", "")
	viper.SetDefault("digital_human.runninghub_image_width_node_id", "")
	viper.SetDefault("digital_human.runninghub_image_height_node_id", "")
	viper.SetDefault("digital_human.runninghub_steps_node_id", "")
	viper.SetDefault("digital_human.runninghub_image_steps_node_id", "")
	viper.SetDefault("digital_human.runninghub_crop_mode_node_id", "")
	viper.SetDefault("digital_human.runninghub_audio_scale_node_id", "")
	viper.SetDefault("digital_human.runninghub_image_audio_scale_node_id", "")
	viper.SetDefault("digital_human.runninghub_fps_node_id", "")
	viper.SetDefault("digital_human.runninghub_a1_video_node_id", "")
	viper.SetDefault("digital_human.runninghub_a1_audio_node_id", "")
	viper.SetDefault("digital_human.runninghub_poll_interval_millis", c.RunningHubPollIntervalMillis)
	viper.SetDefault("digital_human.runninghub_timeout_seconds", c.RunningHubTimeoutSeconds)
	viper.SetDefault("digital_human.runninghub_cooldown_seconds", c.RunningHubCooldownSeconds)
	viper.SetDefault("digital_human.ppio_enabled", false)
	viper.SetDefault("digital_human.ppio_endpoint_url", "")
	viper.SetDefault("digital_human.ppio_timeout_seconds", c.PPIOTimeoutSeconds)
	viper.SetDefault("digital_human.ppio_cooldown_seconds", c.PPIOCooldownSeconds)
	viper.SetDefault("digital_human.ai302_enabled", false)
	viper.SetDefault("digital_human.ai302_base_url", c.AI302BaseURL)
	viper.SetDefault("digital_human.ai302_model", c.AI302Model)
	viper.SetDefault("digital_human.ai302_resolution", c.AI302Resolution)
	viper.SetDefault("digital_human.ai302_poll_interval_millis", c.AI302PollIntervalMillis)
	viper.SetDefault("digital_human.ai302_timeout_seconds", c.AI302TimeoutSeconds)
}

func (c *DigitalHumanConfig) loadEnv() {
	for _, chain := range [][]string{c.A1Providers, c.B1Providers} {
		for i, s := range chain {
			chain[i] = strings.TrimSpace(s)
		}
	}
	if !c.Enabled {
		return
	}
	c.ColabToken = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_COLAB_TOKEN"))
	c.ModalToken = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_MODAL_TOKEN"))
	c.RunningHubAPIKey = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_RUNNINGHUB_API_KEY"))
	c.PPIOAPIKey = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_PPIO_API_KEY"))
	c.AI302APIKey = strings.TrimSpace(os.Getenv("DIGITAL_HUMAN_AI302_API_KEY"))
}

func validDHURL(raw string, origin bool) bool {
	if raw == "" {
		return true
	} // Missing endpoints are skipped, not activation errors.
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#\\") || strings.HasSuffix(u.Host, ":") || (origin && u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}

var dhModelPath = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*(/[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*)*$`)
var dhRunningHubID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
var dhRunningHubNodeSpec = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}(:[a-zA-Z0-9_.-]{1,64})?$`)

func (c DigitalHumanConfig) Validate() error {
	if !c.Enabled {
		return nil
	}
	for tier, chain := range [][]string{c.A1Providers, c.B1Providers} {
		if len(chain) == 0 {
			return errors.New("digital_human: empty provider chain")
		}
		seen := map[string]bool{}
		for _, name := range chain {
			ok := name == "modal" || name == "runninghub" || name == "ppio" || tier == 0 && name == "colab_l4" || tier == 1 && (name == "colab_big" || name == "ai302")
			if !ok || seen[name] {
				return errors.New("digital_human: unknown, incompatible or duplicate provider")
			}
			seen[name] = true
		}
	}
	if !validDHURL(c.ColabBaseURL, true) || !validDHURL(c.RunningHubBaseURL, true) || !validDHURL(c.AI302BaseURL, true) || !validDHURL(c.ModalEndpointURL, false) || !validDHURL(c.ModalBillingEndpointURL, false) || !validDHURL(c.PPIOEndpointURL, false) {
		return errors.New("digital_human: invalid HTTPS origin or endpoint")
	}
	apiMode := strings.ToLower(strings.TrimSpace(c.RunningHubAPIMode))
	if apiMode != "" && apiMode != "v1" && apiMode != "v2" {
		return errors.New("digital_human: invalid runninghub api mode")
	}
	targetType := strings.ToLower(strings.TrimSpace(c.RunningHubTargetType))
	if targetType != "" && targetType != "workflow" && targetType != "ai_app" {
		return errors.New("digital_human: invalid runninghub target type")
	}
	for _, id := range []string{
		c.RunningHubWorkflowID, c.RunningHubFastWorkflowID,
		c.RunningHubImageWorkflowID, c.RunningHubFastImageWorkflowID,
		c.RunningHubA1WorkflowID,
	} {
		if trimmed := strings.TrimSpace(id); trimmed != "" && !dhRunningHubID.MatchString(trimmed) {
			return errors.New("digital_human: invalid runninghub workflow or app id")
		}
	}
	for _, spec := range []string{
		c.RunningHubVideoNodeID, c.RunningHubImageNodeID, c.RunningHubAudioNodeID, c.RunningHubImageAudioNodeID,
		c.RunningHubPromptNodeID, c.RunningHubImagePromptNodeID,
		c.RunningHubWidthNodeID, c.RunningHubHeightNodeID, c.RunningHubImageWidthNodeID, c.RunningHubImageHeightNodeID,
		c.RunningHubStepsNodeID, c.RunningHubImageStepsNodeID, c.RunningHubCropModeNodeID,
		c.RunningHubAudioScaleNodeID, c.RunningHubImageAudioScaleNodeID,
		c.RunningHubFPSNodeID, c.RunningHubA1VideoNodeID, c.RunningHubA1AudioNodeID,
	} {
		if trimmed := strings.TrimSpace(spec); trimmed != "" && !dhRunningHubNodeSpec.MatchString(trimmed) {
			return errors.New("digital_human: invalid runninghub node mapping")
		}
	}
	for _, n := range []int{c.ColabBigBootTimeoutSeconds, c.ColabRequestTimeoutSeconds, c.ModalTimeoutSeconds, c.RunningHubTimeoutSeconds, c.PPIOTimeoutSeconds, c.AI302TimeoutSeconds} {
		if n < 1 || n > 7200 {
			return errors.New("digital_human: timeout out of range")
		}
	}
	for _, n := range []int{c.ColabBigCooldownSeconds, c.ColabL4CooldownSeconds, c.ModalCooldownSeconds, c.RunningHubCooldownSeconds, c.PPIOCooldownSeconds} {
		if n < 1 || n > 86400 {
			return errors.New("digital_human: cooldown out of range")
		}
	}
	for _, n := range []int{c.RunningHubPollIntervalMillis, c.AI302PollIntervalMillis} {
		if n < 1 || n > 60000 {
			return errors.New("digital_human: poll interval out of range")
		}
	}
	if !(c.ModalMonthlyFreeBudgetUSD >= 0 && c.ModalMonthlyFreeBudgetUSD <= 10000 && c.ModalRateUSDPerSec >= 0 && c.ModalRateUSDPerSec <= 100) {
		return errors.New("digital_human: invalid Modal budget or rate")
	}
	if math.IsNaN(c.DefaultAudioGuideScale) || c.DefaultAudioGuideScale <= 0 || c.DefaultAudioGuideScale > 100 || c.DefaultInferenceSteps < 1 || c.DefaultInferenceSteps > 200 || c.DefaultFastInferenceSteps < 1 || c.DefaultFastInferenceSteps > 200 || c.DefaultFPS < 1 || c.DefaultFPS > 120 {
		return errors.New("digital_human: invalid inference defaults")
	}
	if !dhModelPath.MatchString(c.AI302Model) || (c.AI302Resolution != "480p" && c.AI302Resolution != "720p") {
		return errors.New("digital_human: invalid ai302 model or resolution")
	}
	return nil
}

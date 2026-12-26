package lmdetector

import (
	"slices"
	"strings"
	"testing"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
)

func TestLoadBundledDetector(t *testing.T) {
	detector, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if detector == nil {
		t.Fatal("Load() returned nil detector")
	}

	challenges, err := lmfpd.GenerateChallenges(3)
	if err != nil {
		t.Fatalf("GenerateChallenges() failed: %v", err)
	}
	if len(challenges) != 3 {
		t.Fatalf("expected 3 challenges, got %d", len(challenges))
	}

	sample := strings.Repeat("17 42 89 133 211 305 ", 60)
	outputs := make([]lmfpd.Output, len(challenges))
	for i, ch := range challenges {
		outputs[i] = lmfpd.Output{Text: sample, ExpectedCount: ch.ExpectedCount}
	}
	analysis, err := detector.Analyze(outputs, false)
	if err != nil {
		t.Fatalf("Analyze() failed: %v", err)
	}
	if len(analysis.Results) != 89 {
		t.Fatalf("expected 89 ranked models in bundled fec1f13a bank, got %d", len(analysis.Results))
	}
	for _, want := range []string{
		"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6-astra",
		"claude-opus-5.6", "claude-sonnet-5.6", "gemini-helium",
		"deepseek-v4.1-flash-1214", "kimi-k3.2-flash", "mistral-5-flash", "mistral-5-nano",
		"gemini-4-neon", "minimax-m4", "qwen4-35b-a3b", "muse-ember-1.1",
	} {
		if !slices.ContainsFunc(analysis.Results, func(r lmfpd.AnalysisResult) bool { return r.Model == want }) {
			t.Errorf("expected bundled bank to contain model %q", want)
		}
		if !HasModel(want) {
			t.Errorf("expected HasModel(%q) to be true", want)
		}
	}
	for _, retired := range []string{"openpangu-2.0-pro", "openpangu-2.0-flash"} {
		if HasModel(retired) {
			t.Errorf("expected retired model %q to be absent from bundled bank", retired)
		}
	}
	if !HasModel("  GPT-6.3-ASTRA ") || !HasModel("  GPT-6.2-SOL ") {
		t.Errorf("expected HasModel to trim and normalize case")
	}
	if HasModel("unknown-fingerprint") || HasModel("") {
		t.Errorf("expected HasModel to reject unknown or empty IDs")
	}
}

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	studioAgentGuideImageSetting = "studio_agent_guide_image"
	studioAgentGuideVideoSetting = "studio_agent_guide_video"
	StudioAgentGuideMaxBytes     = 128 * 1024
)

type studioAgentGuideStored struct {
	Markdown string `json:"markdown"`
}

type StudioAgentGuideSnapshot struct {
	Kind       string `json:"kind"`
	Markdown   string `json:"markdown"`
	Customized bool   `json:"customized"`
	Revision   string `json:"revision"`
}

type StudioAgentGuideUpdate struct {
	Kind             string
	Markdown         string
	ExpectedRevision string
}

var (
	ErrStudioAgentGuideInvalid = infraerrors.BadRequest("STUDIO_AGENT_GUIDE_INVALID", "Invalid studio agent guide payload")
	ErrStudioAgentGuideChanged = infraerrors.Conflict("STUDIO_AGENT_GUIDE_CHANGED", "Studio agent guide has changed; reload before saving")
)

func studioAgentGuideSettingKey(kind string) (string, bool) {
	switch kind {
	case "image":
		return studioAgentGuideImageSetting, true
	case "video":
		return studioAgentGuideVideoSetting, true
	default:
		return "", false
	}
}

func studioAgentGuideRevision(raw string) string {
	digest := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(digest[:])
}

func decodeStudioAgentGuideSetting(raw string) string {
	if raw == "" {
		return ""
	}
	var stored studioAgentGuideStored
	if err := json.Unmarshal([]byte(raw), &stored); err == nil {
		return stored.Markdown
	}
	return raw
}

func encodeStudioAgentGuideSetting(markdown string) (string, error) {
	encoded, err := json.Marshal(studioAgentGuideStored{Markdown: markdown})
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func normalizeStudioAgentGuideMarkdown(markdown string) (string, bool) {
	if !utf8.ValidString(markdown) {
		return "", false
	}
	normalized := strings.ReplaceAll(markdown, "\r\n", "\n")
	if len(normalized) > StudioAgentGuideMaxBytes {
		return "", false
	}
	if strings.TrimSpace(normalized) == "" {
		return "", true
	}
	return normalized, true
}

func (s *SettingService) StudioAgentGuide(ctx context.Context, kind string) (StudioAgentGuideSnapshot, error) {
	key, ok := studioAgentGuideSettingKey(kind)
	if !ok {
		return StudioAgentGuideSnapshot{}, ErrStudioAgentGuideInvalid
	}
	if s == nil || s.settingRepo == nil {
		return StudioAgentGuideSnapshot{
			Kind:     kind,
			Revision: studioAgentGuideRevision(""),
		}, nil
	}
	raw, err := s.settingRepo.GetValue(ctx, key)
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return StudioAgentGuideSnapshot{}, fmt.Errorf("read studio agent guide (%s): %w", kind, err)
	}
	markdown := decodeStudioAgentGuideSetting(raw)
	return StudioAgentGuideSnapshot{
		Kind:       kind,
		Markdown:   markdown,
		Customized: strings.TrimSpace(markdown) != "",
		Revision:   studioAgentGuideRevision(raw),
	}, nil
}

func (s *SettingService) UpdateStudioAgentGuide(ctx context.Context, update StudioAgentGuideUpdate) (StudioAgentGuideSnapshot, error) {
	key, ok := studioAgentGuideSettingKey(update.Kind)
	if !ok {
		return StudioAgentGuideSnapshot{}, ErrStudioAgentGuideInvalid
	}
	if len(update.ExpectedRevision) != sha256.Size*2 {
		return StudioAgentGuideSnapshot{}, ErrStudioAgentGuideInvalid
	}
	if _, err := hex.DecodeString(update.ExpectedRevision); err != nil {
		return StudioAgentGuideSnapshot{}, ErrStudioAgentGuideInvalid
	}
	normalized, valid := normalizeStudioAgentGuideMarkdown(update.Markdown)
	if !valid {
		return StudioAgentGuideSnapshot{}, ErrStudioAgentGuideInvalid
	}
	if s == nil || s.settingRepo == nil {
		return StudioAgentGuideSnapshot{}, errors.New("studio agent guide updates unavailable")
	}
	before, err := s.settingRepo.GetValue(ctx, key)
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return StudioAgentGuideSnapshot{}, fmt.Errorf("read studio agent guide (%s): %w", update.Kind, err)
	}
	if studioAgentGuideRevision(before) != update.ExpectedRevision {
		return StudioAgentGuideSnapshot{}, ErrStudioAgentGuideChanged
	}
	if before == "" && normalized == "" {
		return StudioAgentGuideSnapshot{
			Kind:       update.Kind,
			Markdown:   "",
			Customized: false,
			Revision:   studioAgentGuideRevision(""),
		}, nil
	}
	encoded, err := encodeStudioAgentGuideSetting(normalized)
	if err != nil {
		return StudioAgentGuideSnapshot{}, fmt.Errorf("encode studio agent guide (%s): %w", update.Kind, err)
	}
	repo, ok := s.settingRepo.(interface {
		CompareAndSet(context.Context, string, string, string) (bool, error)
	})
	if !ok {
		return StudioAgentGuideSnapshot{}, errors.New("studio agent guide updates unavailable")
	}
	saved, err := repo.CompareAndSet(ctx, key, before, encoded)
	if err != nil {
		return StudioAgentGuideSnapshot{}, fmt.Errorf("save studio agent guide (%s): %w", update.Kind, err)
	}
	if !saved {
		return StudioAgentGuideSnapshot{}, ErrStudioAgentGuideChanged
	}
	return StudioAgentGuideSnapshot{
		Kind:       update.Kind,
		Markdown:   normalized,
		Customized: normalized != "",
		Revision:   studioAgentGuideRevision(encoded),
	}, nil
}

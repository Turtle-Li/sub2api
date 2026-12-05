//go:build unit

package service

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type studioAgentGuideMemory struct {
	SettingRepository
	values        map[string]string
	forceConflict bool
}

func (r *studioAgentGuideMemory) GetValue(_ context.Context, key string) (string, error) {
	if r.values == nil {
		return "", ErrSettingNotFound
	}
	v, ok := r.values[key]
	if !ok {
		return "", ErrSettingNotFound
	}
	return v, nil
}

func (r *studioAgentGuideMemory) CompareAndSet(_ context.Context, key, expected, value string) (bool, error) {
	if r.forceConflict {
		return false, nil
	}
	if r.values == nil {
		r.values = map[string]string{}
	}
	current, exists := r.values[key]
	if expected == "" {
		if exists {
			return false, nil
		}
		r.values[key] = value
		return true, nil
	}
	if !exists || current != expected {
		return false, nil
	}
	r.values[key] = value
	return true, nil
}

func TestStudioAgentGuideLifecycleAndResetReEdit(t *testing.T) {
	repo := &studioAgentGuideMemory{}
	settings := NewSettingService(repo, nil)
	ctx := t.Context()

	initial, err := settings.StudioAgentGuide(ctx, "image")
	require.NoError(t, err)
	require.Equal(t, "image", initial.Kind)
	require.Empty(t, initial.Markdown)
	require.False(t, initial.Customized)
	require.Len(t, initial.Revision, 64)

	// No-op reset while already using built-in default should not insert an empty row.
	noop, err := settings.UpdateStudioAgentGuide(ctx, StudioAgentGuideUpdate{
		Kind:             "image",
		Markdown:         "   \r\n  ",
		ExpectedRevision: initial.Revision,
	})
	require.NoError(t, err)
	require.False(t, noop.Customized)
	require.Empty(t, repo.values)

	// First custom save (CRLF normalized to LF).
	saved, err := settings.UpdateStudioAgentGuide(ctx, StudioAgentGuideUpdate{
		Kind:             "image",
		Markdown:         "# Custom Guide\r\nBase: {{GATEWAY_V1}}",
		ExpectedRevision: initial.Revision,
	})
	require.NoError(t, err)
	require.True(t, saved.Customized)
	require.Equal(t, "# Custom Guide\nBase: {{GATEWAY_V1}}", saved.Markdown)
	require.NotEqual(t, initial.Revision, saved.Revision)

	// Stale revision must conflict.
	_, err = settings.UpdateStudioAgentGuide(ctx, StudioAgentGuideUpdate{
		Kind:             "image",
		Markdown:         "# Stale",
		ExpectedRevision: initial.Revision,
	})
	require.ErrorIs(t, err, ErrStudioAgentGuideChanged)

	// Reset back to built-in default (stores non-empty JSON envelope).
	reset, err := settings.UpdateStudioAgentGuide(ctx, StudioAgentGuideUpdate{
		Kind:             "image",
		Markdown:         "",
		ExpectedRevision: saved.Revision,
	})
	require.NoError(t, err)
	require.False(t, reset.Customized)
	require.Empty(t, reset.Markdown)
	require.NotEmpty(t, repo.values[studioAgentGuideImageSetting])

	// Re-editing after a reset must succeed with CompareAndSet (regression guard for empty expectedValue).
	reEdited, err := settings.UpdateStudioAgentGuide(ctx, StudioAgentGuideUpdate{
		Kind:             "image",
		Markdown:         "# Second Edit",
		ExpectedRevision: reset.Revision,
	})
	require.NoError(t, err)
	require.True(t, reEdited.Customized)
	require.Equal(t, "# Second Edit", reEdited.Markdown)

	// Video guide remains independent.
	video, err := settings.StudioAgentGuide(ctx, "video")
	require.NoError(t, err)
	require.False(t, video.Customized)
	require.Empty(t, video.Markdown)
}

func TestStudioAgentGuideValidation(t *testing.T) {
	repo := &studioAgentGuideMemory{}
	settings := NewSettingService(repo, nil)
	ctx := t.Context()

	_, err := settings.StudioAgentGuide(ctx, "audio")
	require.ErrorIs(t, err, ErrStudioAgentGuideInvalid)

	initial, err := settings.StudioAgentGuide(ctx, "image")
	require.NoError(t, err)

	_, err = settings.UpdateStudioAgentGuide(ctx, StudioAgentGuideUpdate{
		Kind:             "image",
		Markdown:         strings.Repeat("a", StudioAgentGuideMaxBytes+1),
		ExpectedRevision: initial.Revision,
	})
	require.ErrorIs(t, err, ErrStudioAgentGuideInvalid)

	_, err = settings.UpdateStudioAgentGuide(ctx, StudioAgentGuideUpdate{
		Kind:             "image",
		Markdown:         string([]byte{0xff, 0xfe}),
		ExpectedRevision: initial.Revision,
	})
	require.ErrorIs(t, err, ErrStudioAgentGuideInvalid)

	_, err = settings.UpdateStudioAgentGuide(ctx, StudioAgentGuideUpdate{
		Kind:             "image",
		Markdown:         "# ok",
		ExpectedRevision: "not-a-sha256",
	})
	require.ErrorIs(t, err, ErrStudioAgentGuideInvalid)
}

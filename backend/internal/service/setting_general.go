package service

import (
	"context"
	"slices"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// The General editor never hydrates security, payment, or delivery records.
var generalSettingKeys = []string{
	SettingKeySiteName, SettingKeySiteSubtitle, SettingKeySiteLogo, SettingKeyAPIBaseURL,
	SettingKeyCCSwitchCodexModel, SettingKeyContactInfo, SettingKeyDocURL, SettingKeyHomeContent,
	SettingKeyCompactHomeEnabled, SettingKeyBackendModeEnabled, SettingKeyHideCcsImportButton,
	SettingKeyVirtualBundleEnabled, SettingKeyVirtualBundleMaxDepth,
	SettingKeyTableDefaultPageSize, SettingKeyTablePageSizeOptions, SettingKeyCustomMenuItems, SettingKeyCustomEndpoints,
}

func (s *SettingService) GetGeneralSettings(ctx context.Context) (*SystemSettings, error) {
	values, err := s.settingRepo.GetMultiple(ctx, generalSettingKeys)
	if err != nil {
		return nil, err
	}
	return s.generalSettingsFromMap(values), nil
}

// Values are already encoded by the admin validator. Never widen a patch to a full document.
func (s *SettingService) SaveGeneralSettings(ctx context.Context, values map[string]string) (*SystemSettings, error) {
	if len(values) == 0 {
		return nil, infraerrors.BadRequest("EMPTY_GENERAL_SETTINGS", "No general settings to save")
	}
	for k := range values {
		if !slices.Contains(generalSettingKeys, k) {
			return nil, infraerrors.BadRequest("UNKNOWN_GENERAL_SETTING", "Unknown general setting")
		}
	}
	if value, ok := values[SettingKeyCCSwitchCodexModel]; ok {
		normalized, err := normalizeCCSwitchCodexModel(value)
		if err != nil {
			return nil, err
		}
		values[SettingKeyCCSwitchCodexModel] = normalized
	}
	if err := s.settingRepo.SetMultiple(ctx, values); err != nil {
		return nil, err
	}
	if value, ok := values[SettingKeyBackendModeEnabled]; ok {
		cacheBackendMode(value == "true")
	}
	_, home := values[SettingKeyHomeContent]
	_, menu := values[SettingKeyCustomMenuItems]
	if (home || menu) && s.onUpdate != nil {
		s.onUpdate()
	} else {
		s.NotifyPublicDisplayChange()
	}
	return s.generalSettingsFromMap(values), nil
}

func cacheBackendMode(enabled bool) {
	backendModeSF.Forget("backend_mode")
	backendModeCache.Store(&cachedBackendMode{value: enabled, expiresAt: time.Now().Add(backendModeCacheTTL).UnixNano()})
}

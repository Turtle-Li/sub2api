package service

import (
	"context"
	"log/slog"
	"time"
)

type teamKeyModerationRepository interface {
	CountFlaggedByTeamKeySince(context.Context, int64, int64, time.Time, bool) (int, error)
	SuspendFlaggedTeamKey(context.Context, int64, int64) (bool, error)
}

func (s *ContentModerationService) applyTeamKeyModeration(ctx context.Context, cfg *ContentModerationConfig, log *ContentModerationLog) bool {
	log.ViolationCount = 0
	repo, ok := s.repo.(teamKeyModerationRepository)
	if !ok || log.APIKeyID == nil || *log.APIKeyID <= 0 {
		return false
	}
	count := 1
	if cfg.ViolationWindowHours > 0 {
		since := time.Now().Add(-time.Duration(cfg.ViolationWindowHours) * time.Hour)
		n, err := repo.CountFlaggedByTeamKeySince(ctx, *log.UserID, *log.APIKeyID, since, cfg.CyberPolicyExcludeFromBanCount)
		if err != nil {
			slog.Warn("team key moderation count failed", "api_key_id", *log.APIKeyID, "error", err)
			return false
		}
		count += n
	}
	log.ViolationCount = count
	if !cfg.AutoBanEnabled || cfg.BanThreshold <= 0 || count < cfg.BanThreshold {
		return false
	}
	suspended, err := repo.SuspendFlaggedTeamKey(ctx, *log.UserID, *log.APIKeyID)
	if err != nil {
		slog.Warn("team key moderation suspension failed", "api_key_id", *log.APIKeyID, "error", err)
		return false
	}
	log.AutoBanned = suspended
	// Team suspension never sends an account-disabled email or disables the principal.
	return false
}

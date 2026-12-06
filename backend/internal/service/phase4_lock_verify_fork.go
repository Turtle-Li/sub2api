package service

// HasStrictLeaderLock reports whether each WP4-1 migrated shared worker has a
// non-nil strict leader lock wired to an authoritative Redis or DB backend (M-3).

func (s *ConcurrencyService) HasStrictLeaderLock() bool {
	return s != nil && s.slotCleanupLock.isStrictConfigured()
}

func (s *UserMessageQueueService) HasStrictLeaderLock() bool {
	return s != nil && s.cleanupLock.isStrictConfigured()
}

func (s *AccountExpiryService) HasStrictLeaderLock() bool {
	return s != nil && s.leaderLock.isStrictConfigured()
}

func (s *IdempotencyCleanupService) HasStrictLeaderLock() bool {
	return s != nil && s.leaderLock.isStrictConfigured()
}

func (s *OpenAICodexVersionSyncService) HasStrictLeaderLock() bool {
	return s != nil && s.leaderLock.isStrictConfigured()
}

func (s *ClaudeCodeVersionSyncService) HasStrictLeaderLock() bool {
	return s != nil && s.leaderLock.isStrictConfigured()
}

func (s *ProxyExpiryService) HasStrictLeaderLock() bool {
	return s != nil && s.leaderLock.isStrictConfigured()
}

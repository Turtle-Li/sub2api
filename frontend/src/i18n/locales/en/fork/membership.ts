export default {
  // Shared
  center: 'Membership', adminTitle: 'Membership management', title: 'Membership level', openCenter: 'Membership', current: 'Current level', nextLevel: 'Next level',
  levels: { 0: 'Standard', 1: 'Silver', 2: 'Gold', 3: 'Platinum', 4: 'Diamond', 5: 'Star', 6: 'Supreme' },
  credits: '{amount} credits', all: 'All membership levels', retry: 'Reload',
  loadFailed: 'Could not load membership details.',

  // Member view
  historyTotal: 'Total recharged', actualConcurrency: 'Effective concurrency', referenceConcurrency: 'Tier concurrency',
  baseConcurrencyInline: 'account base {base}',
  effectiveConcurrencyTooltip: 'Effective concurrency {effective} (membership tier floor; account base {base})',
  editConcurrencyFloorHint: 'Current effective concurrency is {effective} via membership tier floor (account base {base}). Manual values higher than {effective} (or 0 for unlimited) take precedence.',
  cloudQuotaLabel: 'Media cloud storage', retentionDaysLabel: 'Media retention', retentionDaysValue: 'Up to {days} days',
  untilNext: '{amount} more credits to reach {title}', progress: 'Upgrade progress', toward: '{total} of {target}',
  manual: 'Set by admin', manualProgress: 'Your level was set by an administrator. Recharges do not change it.',
  highest: 'You are at the highest level.', topPublished: 'Higher levels are not open yet.', unpublished: 'Membership upgrades are not open yet.',
  tierDetails: 'Level details', upgradeAt: 'Reached at {amount} credits recharged', noDetails: 'No additional details',
  historyNote: 'Total recharged sums your balance credits, including recharge bonuses. Spending does not reduce it.',
  referenceNote: 'Tier concurrency acts as a floor: your effective concurrency is the higher of your account concurrency and your current tier concurrency (unlimited accounts stay unlimited).',
  cloudNote: 'Media cloud storage and retention apply across Image Studio and Video Studio. Items past retention or over quota are automatically cleaned oldest-first without blocking new creations.',

  // Member view: game layer
  badgeLabel: '{title} badge', questTitle: 'Road to the next level', percentDone: '{n}% complete', almost: 'Almost there', lockedTier: 'Locked',
  maxedTitle: 'Max level', topOpenTitle: 'Top open level', manualTitle: 'Assigned level',
  levelUpTitle: 'Level up', levelUpText: 'You are now {title}. Your new badge is lit.', dismiss: 'Got it',

  // Admin: test / assign
  selfTest: 'Admin test', selfTestIntro: 'Assign any level to your own account to check how the pages look. Balance, recharge history, plans and base account concurrency stay unchanged; higher tier concurrency applies as a floor.',
  selfTestReason: 'Admin self-test', manage: 'Adjust membership level',
  automaticTitle: 'Level from recharge history: {title}', modeAuto: 'Automatic (recharge history)', modeManual: 'Manually assigned',
  automaticLevel: 'Level from recharge history', levelSource: 'Level source', currentReason: 'Reason: {reason}',
  overrideNote: 'An assigned level no longer follows recharges and shows no upgrade target. Balance, recharge history, plans and base account concurrency stay unchanged; higher tier concurrency applies as a floor.',
  assignLevel: 'Assign level', reason: 'Reason (admin only)', reasonPlaceholder: 'e.g. support compensation', assign: 'Assign this level', restore: 'Return to automatic',
  saved: 'Level assigned.', restored: 'Returned to automatic level.', saveFailed: 'Change not confirmed. Refresh and check before trying again.',

  // Admin: catalog
  editorTitle: 'Level rules', editorIntro: 'Users only see their current level and the one right after it. The full list of levels, thresholds and notes is shown only here.',
  assignUser: 'Assign a user’s level', testMine: 'Test my level',
  tiers: 'Membership levels', level: 'Level', displayName: 'Name', threshold: 'Recharge threshold', benefitNote: 'Note shown to users',
  mediaStorageQuota: 'Cloud storage (MB)', mediaRetentionDays: 'Retention (days)', maxCustomVoices: 'Voice limit',
  registration: 'On sign-up', notOpen: 'Closed', notSet: 'Not set',
  ruleThreshold: 'Thresholds use total recharged and must increase level by level. Leave blank to keep a level closed. Existing users are re-levelled under new thresholds and may move up or down.',
  ruleConcurrency: 'Tier concurrency acts as a floor for all new and existing users: effective concurrency is the higher of account concurrency and tier concurrency (unlimited 0 stays unlimited, and higher manual values always win without overwriting account records).',
  ruleCloud: 'Cloud storage quota and retention apply across Image Studio and Video Studio. Items past retention or over quota are cleaned up oldest-first without blocking new creations.',
  ruleCustomVoices: 'Voice limit caps how many active personal custom voices each user can hold (0–20; blank uses defaults: Lv.0 = 0, Lv.1 = 1, Lv.2 = 2, Lv.3 = 3, Lv.4 = 4, Lv.5 = 5, Lv.6 = 6). Team shared voices are counted separately using the team limit (default 3) or team tier floor.',
  ruleNote: 'Describe only what you already provide. The note does not grant any access.',
  unsaved: 'Edited', draftCount: '{n} level(s) with unpublished changes', noChanges: 'No unpublished changes', published: 'Membership rules published.',
  review: 'Review and publish', publish: 'Publish rules', discardDraft: 'Undo changes',
  publishNotice: 'Publishing recalculates automatic levels under the new thresholds and applies tier concurrency floors to all users (higher manual concurrency and unlimited accounts stay intact).',
  reloadTitle: 'Reload level rules?', discard: 'Unpublished changes will be lost.',
  catalogLoadFailed: 'Could not load the level rules.', catalogSaveFailed: 'Publication was not confirmed. Reload and check before trying again.',
  conflict: 'Another administrator published a newer version. Your edits are kept here but cannot overwrite it. Review, then reload.',
  thresholdError: 'Lv.{level}: enter a positive threshold up to 1 billion, with at most two decimal places.', orderError: 'Lv.{level}: the threshold must exceed every open lower level.',
  concurrencyError: 'Lv.{level}: use a whole number from 1 to 10000, or leave blank.',
  storageQuotaError: 'Lv.{level}: use a whole number from 50 to 1048576 MB, or leave blank for default.',
  retentionDaysError: 'Lv.{level}: use a whole number from 1 to 3650 days, or leave blank for default.',
  customVoicesError: 'Lv.{level}: use a whole number from 0 to 20, or leave blank for default.',
  nameError: 'Lv.{level}: use at most 32 characters for the name.', noteError: 'Lv.{level}: use at most 160 characters for the note.',

  // User shell (header): own tier only
  shell: { currentLevel: 'Membership level: {title} ({level})' },
}

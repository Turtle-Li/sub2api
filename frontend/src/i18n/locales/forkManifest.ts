/**
 * Shared manifest of fork-owned leaf overrides and retired upstream keys.
 *
 * Keeping one manifest shared by both `en` and `zh` prevents drift between
 * locales and ensures `findForkLocaleConflicts` catches any accidental key
 * collision introduced during an upstream merge.
 */
export const forkAllowedOverrides: readonly string[] = [
  'admin.accounts.quotaLimitHint',
  'admin.affiliates.overview.availableQuota',
  'admin.affiliates.rebatesDescription',
  'admin.affiliates.records.balanceAfter',
  'admin.affiliates.records.frozenQuotaAfter',
  'admin.affiliates.records.historyQuotaAfter',
  'admin.affiliates.records.transferAmount',
  'admin.affiliates.records.transferredAt',
  'admin.affiliates.transfersDescription',
  'admin.dashboard.actualSpending',
  'admin.dashboard.batchImage',
  'admin.dashboard.batchImageDesc',
  'admin.groups.explicitPricing.description',
  'admin.groups.explicitPricing.searchPricePer1k',
  'admin.groups.imagePricing.description',
  'admin.groups.modelAllowlist.customPlaceholder',
  'admin.groups.modelAllowlist.hint',
  'admin.groups.videoPricing.description',
  'admin.groups.voicePricing.audioRealtimePerMin',
  'admin.groups.voicePricing.audioSttPerHour',
  'admin.groups.voicePricing.audioTtsPerMillionChars',
  'admin.groups.voicePricing.description',
  'admin.groups.webSearchPricing.pricePerCall',
  'admin.ops.alertEvents.description',
  'admin.ops.alertEvents.table.emailIgnored',
  'admin.ops.alertRules.description',
  'admin.promo.description',
  'admin.settings.features.affiliate.adminRechargeRebateHint',
  'admin.settings.features.affiliate.enabledHint',
  'admin.settings.features.affiliate.freezeHoursDesc',
  'admin.settings.tabs.backup',
  'affiliate.description',
  'affiliate.stats.rebateRateHint',
  'affiliate.tips.line2',
  'affiliate.tips.line3',
  'affiliate.tips.line4',
  'batchImage.create.imageSizeHint',
  'batchImage.create.noKeysHint',
  'batchImage.create.selectKeyPlaceholder',
  'batchImage.guide.step1',
  'batchImage.guide.step3',
  'batchImage.guide.step4',
  'batchImage.itemResult.emptyImageOutput',
  'batchImage.itemStatus.pending',
  'batchImage.messages.invalidItems',
  'batchImage.messages.noCompatibleAccount',
  'batchImage.messages.referenceImagesTooLarge',
  'batchImage.messages.selectApiKey',
  'batchImage.messages.tooManyOutputImages',
  'batchImage.messages.tooManyReferenceImages',
  'dashboard.batchImageAgent',
  'dashboard.batchImageAgentDesc',
  'keys.quotaAmount',
  'keys.quotaAmountPlaceholder',
  'keys.rateLimit1d',
  'keys.rateLimit5h',
  'keys.rateLimit7d',
  'nav.affiliateTransferRecords',
  'nav.channelStatus',
  'nav.paymentPlans',
  'onboarding.admin.accountPlatform.description',
  'payment.admin.tabs.plans',
  'payment.errors.INVALID_AMOUNT',
  'payment.errors.REFUND_AMOUNT_EXCEEDED',
] as const

/**
 * Upstream keys explicitly retired by the fork before overlaying forkAdditive.
 *
 * Notably `payment.rechargeBonus` is an object in upstream (`origin/main`) but
 * was replaced by a string leaf in the fork; retiring the upstream object path
 * here keeps `misc.ts` 0-diff against upstream while preserving strict
 * type-mismatch protection for every other path.
 */
export interface RetiredUpstreamKeyShape {
  kind: 'leaf' | 'object'
  leafKeys?: readonly string[]
}

/**
 * Frozen upstream shapes for every retired path in `forkRemovedKeys`.
 *
 * Tests assert exact upstream shape parity so any future upstream addition
 * under a retired object (such as `payment.rechargeBonus.*`) fails loudly
 * instead of being silently discarded.
 */
export const forkRemovedKeyShapes: Readonly<Record<string, RetiredUpstreamKeyShape>> = {
  'admin.groups.imagePricing.batchGeminiOnlyHint': { kind: 'leaf' },
  'admin.usage.cacheCreation1hTokens': { kind: 'leaf' },
  'admin.usage.cacheCreation5mTokens': { kind: 'leaf' },
  'payment.rechargeBonus': {
    kind: 'object',
    leafKeys: [
      'amountLabel',
      'amountLabelWithPercent',
      'creditedShort',
      'discountLabelWithPercent',
      'payShort',
    ],
  },
  'usage.cacheTtlOverridden1h': { kind: 'leaf' },
  'usage.cacheTtlOverridden5m': { kind: 'leaf' },
  'usage.cacheTtlOverriddenHint': { kind: 'leaf' },
  'usage.cacheTtlOverriddenLabel': { kind: 'leaf' },
}

export const forkRemovedKeys: readonly string[] = Object.keys(forkRemovedKeyShapes)

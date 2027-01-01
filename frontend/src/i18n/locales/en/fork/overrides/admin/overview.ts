export default {
  dashboard: {
    actualSpending: "Actual spending",
    batchImage: "Image Studio",
    batchImageDesc: "Create images, generate batches and continue editing",
  },
  groups: {
    imagePricing: {
      description: "Configure image generation access and USD source base prices. Leave empty to use default prices.",
      batchOpenAIHint: "OpenAI/Image batch generation is billed at the full per-image price and does not use the Gemini batch discount. This option only controls whether batch generation is allowed.",
      batchPlatformOnlyHint: "Batch image generation is currently available for Gemini and OpenAI/Image groups only.",
    },
    videoPricing: {
      description: "Configure USD source Grok video prices per second of output video. Leave empty to use the default per-second rates (grok-imagine-video: $0.05/s 480p, $0.07/s 720p; video-1.5: $0.08/s 480p, $0.14/s 720p, $0.25/s 1080p).",
    },
    explicitPricing: {
      description: "Optional USD source prices for web_search (per 1k calls) and Voice realtime / TTS / STT. Leave empty if unused.",
      searchPricePer1k: "Search price per 1k calls (USD source)",
    },
    voicePricing: {
      description: "Optional USD source prices for Voice realtime / TTS / STT. Leave empty to leave unpriced.",
      audioRealtimePerMin: "Realtime price per minute (USD source)",
      audioTtsPerMillionChars: "TTS price per million chars (USD source)",
      audioSttPerHour: "STT price per hour (USD source)",
    },
    webSearchPricing: {
      pricePerCall: "Price per search call (USD source)",
    },
    modelAllowlist: {
      hint: "Suggestions come from accounts bound to this group. When the allowlist is enabled, unlisted models are hidden and requests return 404. You can also enter model IDs or patterns containing *.",
      claudeHint: " Claude Code titles, summaries and count_tokens also use the allowlist. Keep the Haiku models you need.",
      emptyCreate: "This new group has no bound accounts yet. Add a model manually, or save and bind accounts first.",
      notInAccountCatalog: "Not listed by current accounts",
      selectAccountModels: "Select only account models",
      loadFailed: "Could not load account models. Configured entries are unchanged.",
      customPlaceholder: "Enter a model ID or wildcard pattern",
    },
  },
  affiliates: {
    rebatesDescription: "View every rebate accrual from web orders, team recharges, redeem codes, and admin top-ups",
    transfersDescription: "View automatic balance credits, refund clawbacks, and historical transfer or withdrawal entries",
    errors: {
      AFFILIATE_TRANSFER_DISABLED: "Rebates are automatically credited to your personal balance after the freeze period; manual transfers are disabled",
      AFFILIATE_WITHDRAW_DISABLED: "Affiliate rebates are auto-credited to balance only; offline withdrawals are disabled",
    },
    filters: {
      allSources: "All sources",
      allStatuses: "All statuses",
      allActions: "All entry types",
    },
    records: {
      source: "Source",
      settlementStatus: "Settlement",
      transferAmount: "Amount",
      balanceAfter: "Balance After",
      frozenQuotaAfter: "Frozen After",
      historyQuotaAfter: "Historical Rebate After",
      transferredAt: "Recorded At",
    },
    outflowTypes: {
      auto_credit: "Auto Credit",
      clawback: "Refund Clawback",
    },
    overview: {
      availableQuota: "Legacy Pending",
    },
  },
}

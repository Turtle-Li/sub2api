import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import {
  ensurePlaygroundKey,
  getPlaygroundCatalog,
  getPlaygroundUsage,
  getPlaygroundWalletCatalog,
  streamPlaygroundInvocation,
} from '@/api/playground'
import { getLocale } from '@/i18n'
import { normalizePlaygroundError } from './errors'
import { pickLatestModelForGroup, sortModelsLatestFirst } from './modelRanking'
import { estimateStreamingCost, mergeServerUsageIntoMetrics } from './pricing'
import { buildProtocolRequest, extractConversationTurns } from './protocols'
import {
  clearUserSessions,
  deleteUserSession,
  getClearOnLogoutPreference,
  listUserSessions,
  saveUserSession,
  setClearOnLogoutPreference,
  subscribePlaygroundSync,
} from './storage'
import {
  PLAYGROUND_DIRECT_OPENAI_ID,
  directChannelGroupId,
  isManagedWalletGroupId,
  type PlaygroundCatalogGroup,
  type PlaygroundCatalogModel,
  type PlaygroundCatalogResponse,
  type PlaygroundDirectChannel,
  type PlaygroundKeySummary,
  type PlaygroundManagedWalletCatalog,
  type PlaygroundMessage,
  type PlaygroundMessageMetrics,
  type PlaygroundMode,
  type PlaygroundNormalizedError,
  type PlaygroundParams,
  type PlaygroundPreset,
  type PlaygroundProtocol,
  type PlaygroundSession,
  type PlaygroundSlotConfig,
} from './types'

const USAGE_POLL_DELAYS_MS = [500, 1000, 2000, 4000, 8000, 15000, 30000]

function makeId(prefix: string): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `${prefix}_${crypto.randomUUID()}`
  }
  return `${prefix}_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 10)}`
}

export function createDefaultParams(defaultMaxTokens = 4096): PlaygroundParams {
  return {
    systemPrompt: '',
    temperature: 0.7,
    topP: null,
    maxTokens: defaultMaxTokens,
    thinkingEnabled: true,
    reasoningEffort: 'medium',
    thinkingBudget: 8192,
    promptCachingEnabled: true,
    cacheTTL: '5m',
  }
}

export function createEmptyMetrics(
  requestedGroupId: number | null,
  billingType: number
): PlaygroundMessageMetrics {
  return {
    requestedGroupId,
    settledGroupId: null,
    ttftMs: null,
    durationMs: null,
    thinkingDurationMs: null,
    tps: null,
    inputTokens: 0,
    outputTokens: 0,
    reasoningTokens: 0,
    cacheReadTokens: 0,
    cacheCreationTokens: 0,
    cacheCreation5mTokens: 0,
    cacheCreation1hTokens: 0,
    estimatedCost: null,
    estimatedCacheSavings: null,
    billingAligned: false,
    billingPending: false,
    billingType,
    actualCost: null,
    totalCost: null,
    rateMultiplier: null,
    cacheSavingsActual: null,
    cacheHitRatio: null,
    longContextApplied: false,
    cacheTtlOverridden: false,
  }
}

export const usePlaygroundStore = defineStore('playground', () => {
  const activeUserId = ref<number | null>(null)
  const catalog = ref<PlaygroundCatalogResponse | null>(null)
  const managedWallet = ref<PlaygroundManagedWalletCatalog | null>(null)
  const catalogLoading = ref(false)
  const catalogError = ref<PlaygroundNormalizedError | null>(null)

  const sessions = ref<PlaygroundSession[]>([])
  const activeSessionId = ref<string | null>(null)
  const storageQuotaWarned = ref(false)
  const clearOnLogout = ref<boolean>(getClearOnLogoutPreference())

  const runningA = ref(false)
  const runningB = ref(false)
  const batchRunning = ref(false)
  const ensuringKeySlot = ref<'A' | 'B' | null>(null)
  const pendingFollowUpPrompt = ref<string>('')
  const compareSerialNotice = ref(false)

  let sessionEpoch = 0
  let runEpoch = 0
  let batchCancelToken: { cancelled: boolean } | null = null
  let abortA: AbortController | null = null
  let abortB: AbortController | null = null
  const activePollTimers = new Set<ReturnType<typeof setTimeout>>()
  let unsubscribeSync: (() => void) | null = null

  function buildDirectPlatformGroup(ch: PlaygroundDirectChannel): PlaygroundCatalogGroup {
    const isEn = getLocale().toLowerCase().startsWith('en')
    const platformKey = (ch.platform || ch.channel_id || '').toLowerCase()
    const defaultName =
      ch.name ||
      (platformKey === 'gemini'
        ? 'Google Gemini'
        : platformKey === 'anthropic'
          ? 'Anthropic Claude'
          : 'OpenAI GPT')
    const localizedDesc =
      platformKey === 'gemini'
        ? isEn
          ? 'Gemini API Key web direct · Permanent balance only'
          : 'Gemini API Key 网页直连 · 仅扣永久余额'
        : platformKey === 'anthropic'
          ? isEn
            ? 'Claude Web chat-only · No tools/agents · Permanent balance only'
            : 'Claude 网页纯对话直连 · 禁工具防封 · 仅扣永久余额'
          : isEn
            ? 'OpenAI API Key web direct · Permanent balance only'
            : 'OpenAI API Key 网页直连 · 仅扣永久余额'
    return {
      id: directChannelGroupId(ch.channel_id || platformKey),
      channel_id: ch.channel_id || platformKey,
      name: defaultName,
      description: localizedDesc,
      platform: platformKey || 'openai',
      subscription_type: 'standard',
      rate_multiplier:
        typeof ch.rate_multiplier === 'number' && ch.rate_multiplier > 0 ? ch.rate_multiplier : 1,
      peak_rate_enabled: false,
      peak_start: '',
      peak_end: '',
      peak_rate_multiplier: 1,
      is_exclusive: false,
      long_context_pricing_enabled: false,
      display_currency: ch.display_currency,
      display_usd_rate: ch.display_usd_rate,
      has_active_subscription: false,
      models: sortModelsLatestFirst(ch.models ?? []),
      is_managed_wallet: true,
      funding_source: ch.funding_source || 'permanent_balance_only',
      bonus_balance_allowed: ch.bonus_balance_allowed ?? false,
      healthy_account_count: ch.healthy_account_count,
      default_model: ch.default_model,
    }
  }

  const directPlatformGroups = computed<PlaygroundCatalogGroup[]>(() => {
    const w = managedWallet.value
    if (!w) return []
    if (Array.isArray(w.channels) && w.channels.length > 0) {
      return w.channels
        .filter((ch) => Array.isArray(ch.models) && ch.models.length > 0)
        .map(buildDirectPlatformGroup)
    }
    if (!w.enabled || !w.models || w.models.length === 0) return []
    return [
      buildDirectPlatformGroup({
        channel_id: 'openai',
        platform: 'openai',
        name: 'OpenAI GPT',
        default_model: w.default_model,
        pricing_group_name: w.pricing_group_name,
        rate_multiplier: w.rate_multiplier,
        display_currency: w.display_currency,
        display_usd_rate: w.display_usd_rate,
        funding_source: w.funding_source,
        bonus_balance_allowed: w.bonus_balance_allowed,
        healthy_account_count: w.healthy_account_count,
        models: w.models,
      }),
    ]
  })

  const managedWalletGroup = computed<PlaygroundCatalogGroup | null>(
    () =>
      directPlatformGroups.value.find((g) => g.id === PLAYGROUND_DIRECT_OPENAI_ID) ??
      directPlatformGroups.value[0] ??
      null
  )

  const isPlatformDirectMode = computed(() => directPlatformGroups.value.length > 0)

  const groups = computed(() => {
    if (directPlatformGroups.value.length > 0) {
      return directPlatformGroups.value
    }
    return (catalog.value?.groups ?? []).map((g) => ({
      ...g,
      models: sortModelsLatestFirst(g.models),
    }))
  })
  const keys = computed(() => catalog.value?.keys ?? [])
  const userSummary = computed(
    () =>
      catalog.value?.user_summary ?? {
        balance: 0,
        concurrency: 2,
        is_simple_mode: false,
        has_any_key: false,
        active_subscription_group_ids: [],
      }
  )
  const limits = computed(
    () =>
      catalog.value?.limits ?? {
        max_request_body_bytes: 2 * 1024 * 1024,
        max_concurrent_runs: 2,
        rate_limit_per_minute: 30,
        default_max_tokens: 4096,
      }
  )

  const activeSession = computed<PlaygroundSession | null>(() => {
    if (!activeSessionId.value || !activeUserId.value) return null
    const found = sessions.value.find((s) => s.id === activeSessionId.value) ?? null
    if (!found || found.userId !== activeUserId.value) return null
    return found
  })

  const isRunning = computed(() => batchRunning.value || runningA.value || runningB.value)

  function findGroup(groupId: number | null): PlaygroundCatalogGroup | null {
    if (!groupId) return null
    return groups.value.find((g) => g.id === groupId) ?? null
  }

  function findModel(
    groupId: number | null,
    modelName: string
  ): PlaygroundCatalogModel | null {
    const group = findGroup(groupId)
    if (!group || !modelName) return null
    return group.models.find((m) => m.name === modelName) ?? null
  }

  function keysForGroup(groupId: number | null): PlaygroundKeySummary[] {
    if (!groupId) return []
    return keys.value.filter((k) => k.group_id === groupId)
  }

  function pickPreferredKeyId(groupId: number | null): number | null {
    const groupKeys = keysForGroup(groupId)
    const activeNoIP = groupKeys.find(
      (k) => k.status === 'active' && !k.has_ip_restriction
    )
    if (activeNoIP) return activeNoIP.id
    const anyActive = groupKeys.find((k) => k.status === 'active')
    return anyActive ? anyActive.id : null
  }

  function isGroupManagedWallet(groupId: number | null): boolean {
    if (isManagedWalletGroupId(groupId)) return true
    return Boolean(findGroup(groupId)?.is_managed_wallet)
  }

  function inferPlatformFromModelName(modelName?: string | null): string | null {
    const norm = (modelName || '').toLowerCase().trim()
    if (!norm) return null
    if (norm.includes('gemini')) return 'gemini'
    if (norm.includes('claude')) return 'anthropic'
    if (norm.startsWith('gpt-') || norm.startsWith('o1') || norm.startsWith('o3') || norm.startsWith('o4')) {
      return 'openai'
    }
    return null
  }

  function pickDefaultSlot(
    preferredGroupId?: number | null,
    preferredModelName?: string | null,
    fallbackIndex = 0,
    preferredPlatform?: string | null
  ): PlaygroundSlotConfig {
    const list = groups.value.filter((g) => g.models.length > 0)
    let group: PlaygroundCatalogGroup | undefined

    if (preferredGroupId !== null && preferredGroupId !== undefined) {
      group = list.find((g) => g.id === preferredGroupId)
    }
    if (!group && preferredModelName) {
      const targetLower = preferredModelName.toLowerCase()
      group = list.find((g) => g.models.some((m) => m.name.toLowerCase() === targetLower))
    }
    const resolvedPlatform = (preferredPlatform || inferPlatformFromModelName(preferredModelName) || '').toLowerCase()
    if (!group && resolvedPlatform) {
      group = list.find(
        (g) =>
          g.platform.toLowerCase() === resolvedPlatform ||
          (g.channel_id && g.channel_id.toLowerCase() === resolvedPlatform)
      )
    }
    if (!group && list.length > 0) {
      // Slot 0 prefers OpenAI GPT direct channel; Slot 1 prefers Google Gemini direct channel;
      // in legacy group mode prefer groups with an active key or managed wallet.
      const ready = list.filter((g) => g.is_managed_wallet || pickPreferredKeyId(g.id) !== null)
      if (ready.length > fallbackIndex) {
        group = ready[fallbackIndex]
      } else {
        group = list[Math.min(fallbackIndex, list.length - 1)]
      }
    }

    let model: PlaygroundCatalogModel | undefined
    if (group) {
      if (preferredModelName) {
        const targetLower = preferredModelName.toLowerCase()
        model = group.models.find((m) => m.name.toLowerCase() === targetLower)
      }
      if (!model) {
        model = pickLatestModelForGroup(group, 0)
      }
    }

    return {
      groupId: group?.id ?? null,
      modelName: model?.name ?? '',
      protocol: model?.default_protocol ?? 'openai_chat',
      apiKeyId: group && !group.is_managed_wallet ? pickPreferredKeyId(group.id) : null,
      params: createDefaultParams(limits.value.default_max_tokens),
    }
  }

  function createSessionObject(
    userId: number,
    options?: {
      mode?: PlaygroundMode
      groupId?: number | null
      platform?: string | null
      modelName?: string | null
      title?: string
    }
  ): PlaygroundSession {
    const now = Date.now()
    const slotA = pickDefaultSlot(options?.groupId, options?.modelName, 0, options?.platform)
    // Pick a distinct secondary platform/model for Compare slot B whenever available.
    const distinctGroup = groups.value.find(
      (g) => g.models.length > 0 && g.id !== slotA.groupId
    )
    let slotB = distinctGroup
      ? pickDefaultSlot(distinctGroup.id, null, 1)
      : pickDefaultSlot(null, null, 1)
    if (
      slotB.groupId === slotA.groupId &&
      slotB.modelName === slotA.modelName &&
      slotA.groupId !== null
    ) {
      const grp = findGroup(slotA.groupId)
      const altModel = grp?.models.find((m) => m.name !== slotA.modelName)
      if (altModel) {
        slotB = {
          ...slotB,
          groupId: slotA.groupId,
          modelName: altModel.name,
          protocol: altModel.default_protocol,
          apiKeyId: slotA.apiKeyId,
        }
      }
    }

    return {
      id: makeId('pg'),
      userId,
      title: options?.title || '',
      mode: options?.mode ?? 'single',
      createdAt: now,
      updatedAt: now,
      slotA,
      slotB,
      messagesA: [],
      messagesB: [],
    }
  }

  function reconcileSlotWithCatalog(
    slot: PlaygroundSlotConfig,
    fallbackIndex = 0
  ): PlaygroundSlotConfig {
    const group = findGroup(slot.groupId)
    if (!group) {
      const inferredPlatform =
        slot.protocol === 'gemini_native'
          ? 'gemini'
          : slot.protocol === 'anthropic_messages'
            ? 'anthropic'
            : inferPlatformFromModelName(slot.modelName)
      const migrated = pickDefaultSlot(null, slot.modelName || null, fallbackIndex, inferredPlatform)
      return {
        ...migrated,
        params: { ...slot.params },
      }
    }
    const model =
      group.models.find((m) => m.name === slot.modelName) ?? group.models[0] ?? null
    const protocol: PlaygroundProtocol =
      model && model.supported_protocols.includes(slot.protocol)
        ? slot.protocol
        : model?.default_protocol ?? 'openai_chat'
    const existingKeyValid =
      slot.apiKeyId !== null &&
      keys.value.some(
        (k) => k.id === slot.apiKeyId && k.group_id === group.id && k.status === 'active'
      )

    return {
      ...slot,
      groupId: group.id,
      modelName: model?.name ?? '',
      protocol,
      apiKeyId: group.is_managed_wallet
        ? null
        : existingKeyValid
          ? slot.apiKeyId
          : pickPreferredKeyId(group.id),
    }
  }

  async function persistActiveSession() {
    const s = activeSession.value
    if (!s || !activeUserId.value || s.userId !== activeUserId.value) return
    s.updatedAt = Date.now()
    const res = await saveUserSession(s)
    if (res.quotaExceeded) {
      storageQuotaWarned.value = true
    }
  }

  function cancelAllPolls() {
    for (const timer of activePollTimers) {
      clearTimeout(timer)
    }
    activePollTimers.clear()
  }

  function stopSlot(slot: 'A' | 'B') {
    if (slot === 'A' && abortA) {
      abortA.abort()
      abortA = null
    }
    if (slot === 'B' && abortB) {
      abortB.abort()
      abortB = null
    }
  }

  function stopAll() {
    if (batchCancelToken) {
      batchCancelToken.cancelled = true
    }
    stopSlot('A')
    stopSlot('B')
  }

  async function initializeForUser(
    userId: number,
    deepLink?: {
      groupId?: number | null
      platform?: string | null
      modelName?: string | null
      mode?: PlaygroundMode
    }
  ) {
    if (activeUserId.value !== userId) {
      sessionEpoch++
      stopAll()
      cancelAllPolls()
      sessions.value = []
      activeSessionId.value = null
      catalog.value = null
      managedWallet.value = null
      catalogError.value = null
      activeUserId.value = userId
    }
    const expectedEpoch = sessionEpoch

    if (unsubscribeSync) {
      unsubscribeSync()
      unsubscribeSync = null
    }
    unsubscribeSync = subscribePlaygroundSync(async (ev) => {
      if (ev.userId !== userId || sessionEpoch !== expectedEpoch || activeUserId.value !== userId) {
        return
      }
      const destructiveForActive =
        ev.type === 'sessions_cleared' ||
        (ev.type === 'session_deleted' &&
          (!ev.sessionId || ev.sessionId === activeSessionId.value))
      if (destructiveForActive) {
        // Invalidate any in-flight generation so its finally block cannot write cleared sessions back.
        runEpoch++
        stopAll()
        cancelAllPolls()
        if (ev.type === 'sessions_cleared') {
          sessions.value = []
          activeSessionId.value = null
          return
        }
      } else if (isRunning.value) {
        return
      }
      const refreshed = await listUserSessions(userId)
      // Re-verify owner and epoch AFTER awaiting async IndexedDB read to prevent cross-account bleed.
      if (
        sessionEpoch !== expectedEpoch ||
        activeUserId.value !== userId ||
        (!destructiveForActive && isRunning.value)
      ) {
        return
      }
      const owned = refreshed.filter((item) => item.userId === userId)
      sessions.value = owned
      if (
        activeSessionId.value &&
        !owned.some((item) => item.id === activeSessionId.value)
      ) {
        activeSessionId.value = owned[0]?.id ?? null
      }
    })

    catalogLoading.value = true
    catalogError.value = null
    try {
      const [loadedCatalog, loadedWallet, storedSessions] = await Promise.all([
        getPlaygroundCatalog({ sessionUserId: userId }),
        getPlaygroundWalletCatalog({ sessionUserId: userId }),
        listUserSessions(userId),
      ])
      if (sessionEpoch !== expectedEpoch || activeUserId.value !== userId) return
      const ownedSessions = storedSessions.filter((item) => item.userId === userId)
      catalog.value = loadedCatalog
      managedWallet.value = loadedWallet
      sessions.value = ownedSessions

      if (deepLink?.groupId || deepLink?.platform || deepLink?.modelName) {
        const fresh = createSessionObject(userId, {
          mode: deepLink.mode ?? 'single',
          groupId: deepLink.groupId ?? null,
          platform: deepLink.platform ?? null,
          modelName: deepLink.modelName ?? null,
        })
        if (sessionEpoch !== expectedEpoch || activeUserId.value !== userId) return
        sessions.value = [fresh, ...sessions.value]
        activeSessionId.value = fresh.id
        await saveUserSession(fresh)
      } else if (sessions.value.length > 0) {
        const first = sessions.value[0]
        first.slotA = reconcileSlotWithCatalog(first.slotA, 0)
        first.slotB = reconcileSlotWithCatalog(first.slotB, 1)
        activeSessionId.value = first.id
      } else {
        const fresh = createSessionObject(userId)
        if (sessionEpoch !== expectedEpoch || activeUserId.value !== userId) return
        sessions.value = [fresh]
        activeSessionId.value = fresh.id
        await saveUserSession(fresh)
      }
    } catch (err: unknown) {
      if (sessionEpoch !== expectedEpoch || activeUserId.value !== userId) return
      const e = err as { status?: number; message?: string; code?: string }
      catalogError.value = normalizePlaygroundError(e?.status ?? 0, err)
    } finally {
      if (sessionEpoch === expectedEpoch && activeUserId.value === userId) {
        catalogLoading.value = false
      }
    }
  }

  async function refreshCatalog() {
    if (!activeUserId.value) return
    const [loaded, loadedWallet] = await Promise.all([
      getPlaygroundCatalog({ sessionUserId: activeUserId.value }),
      getPlaygroundWalletCatalog({ sessionUserId: activeUserId.value }),
    ])
    catalog.value = loaded
    managedWallet.value = loadedWallet
    if (activeSession.value) {
      activeSession.value.slotA = reconcileSlotWithCatalog(activeSession.value.slotA, 0)
      activeSession.value.slotB = reconcileSlotWithCatalog(activeSession.value.slotB, 1)
    }
  }

  async function newSession(mode?: PlaygroundMode) {
    if (!activeUserId.value) return
    stopAll()
    pendingFollowUpPrompt.value = ''
    const currentMode = mode ?? activeSession.value?.mode ?? 'single'
    const fresh = createSessionObject(activeUserId.value, { mode: currentMode })
    // Preserve user's currently picked models for smooth workflow.
    if (activeSession.value) {
      fresh.slotA = {
        ...activeSession.value.slotA,
        params: { ...activeSession.value.slotA.params },
      }
      fresh.slotB = {
        ...activeSession.value.slotB,
        params: { ...activeSession.value.slotB.params },
      }
    }
    sessions.value = [fresh, ...sessions.value]
    activeSessionId.value = fresh.id
    await saveUserSession(fresh)
  }

  function selectSession(sessionId: string) {
    if (isRunning.value || !activeUserId.value) return
    const found = sessions.value.find(
      (s) => s.id === sessionId && s.userId === activeUserId.value
    )
    if (!found) return
    found.slotA = reconcileSlotWithCatalog(found.slotA, 0)
    found.slotB = reconcileSlotWithCatalog(found.slotB, 1)
    activeSessionId.value = found.id
    pendingFollowUpPrompt.value = ''
  }

  async function removeSession(sessionId: string) {
    if (!activeUserId.value) return
    if (activeSessionId.value === sessionId) {
      stopAll()
    }
    await deleteUserSession(activeUserId.value, sessionId)
    sessions.value = sessions.value.filter((s) => s.id !== sessionId)
    if (activeSessionId.value === sessionId) {
      if (sessions.value.length > 0) {
        activeSessionId.value = sessions.value[0].id
      } else {
        await newSession('single')
      }
    }
  }

  async function clearAllSessions() {
    if (!activeUserId.value) return
    stopAll()
    cancelAllPolls()
    await clearUserSessions(activeUserId.value)
    sessions.value = []
    await newSession('single')
  }

  function setMode(mode: PlaygroundMode) {
    if (!activeSession.value || isRunning.value) return
    activeSession.value.mode = mode
    compareSerialNotice.value =
      mode === 'compare' && userSummary.value.concurrency < 2
    void persistActiveSession()
  }

  function updateSlotGroup(slot: 'A' | 'B', groupId: number) {
    const s = activeSession.value
    if (!s) return
    const target = slot === 'A' ? s.slotA : s.slotB
    const group = findGroup(groupId)
    if (!group) return
    const firstModel = pickLatestModelForGroup(group, 0)
    target.groupId = group.id
    target.modelName = firstModel?.name ?? ''
    target.protocol = firstModel?.default_protocol ?? 'openai_chat'
    target.apiKeyId = group.is_managed_wallet ? null : pickPreferredKeyId(group.id)
    void persistActiveSession()
  }

  function updateSlotModel(slot: 'A' | 'B', modelName: string) {
    const s = activeSession.value
    if (!s) return
    const target = slot === 'A' ? s.slotA : s.slotB
    const model = findModel(target.groupId, modelName)
    if (!model) return
    target.modelName = model.name
    if (!model.supported_protocols.includes(target.protocol)) {
      target.protocol = model.default_protocol
    }
    if (!model.capabilities.supports_thinking) {
      target.params.thinkingEnabled = false
    }
    void persistActiveSession()
  }

  function updateSlotProtocol(slot: 'A' | 'B', protocol: PlaygroundProtocol) {
    const s = activeSession.value
    if (!s) return
    const target = slot === 'A' ? s.slotA : s.slotB
    target.protocol = protocol
    void persistActiveSession()
  }

  function updateSlotKey(slot: 'A' | 'B', apiKeyId: number | null) {
    const s = activeSession.value
    if (!s) return
    const target = slot === 'A' ? s.slotA : s.slotB
    target.apiKeyId = apiKeyId
    void persistActiveSession()
  }

  function updateSlotParams(slot: 'A' | 'B', patch: Partial<PlaygroundParams>) {
    const s = activeSession.value
    if (!s) return
    const target = slot === 'A' ? s.slotA : s.slotB
    Object.assign(target.params, patch)
    void persistActiveSession()
  }

  async function ensureKeyForSlot(
    slot: 'A' | 'B',
    forceCreate = false
  ): Promise<PlaygroundKeySummary | null> {
    const s = activeSession.value
    if (!s || !activeUserId.value) return null
    const target = slot === 'A' ? s.slotA : s.slotB
    if (!target.groupId || isGroupManagedWallet(target.groupId)) return null

    ensuringKeySlot.value = slot
    try {
      const group = findGroup(target.groupId)
      const createdOrExisting = await ensurePlaygroundKey(
        {
          group_id: target.groupId,
          name: group ? `Playground · ${group.name}`.slice(0, 64) : undefined,
          force_create: forceCreate,
        },
        { sessionUserId: activeUserId.value }
      )
      if (catalog.value) {
        const exists = catalog.value.keys.some((k) => k.id === createdOrExisting.id)
        if (!exists) {
          catalog.value.keys = [createdOrExisting, ...catalog.value.keys]
        }
        catalog.value.user_summary.has_any_key = true
      }
      target.apiKeyId = createdOrExisting.id
      // Also attach to the other slot if it uses the same group and lacks a key.
      const other = slot === 'A' ? s.slotB : s.slotA
      if (other.groupId === target.groupId && !other.apiKeyId) {
        other.apiKeyId = createdOrExisting.id
      }
      await persistActiveSession()
      return createdOrExisting
    } finally {
      ensuringKeySlot.value = null
    }
  }

  function scheduleBillingAlignment(
    sessionId: string,
    slot: 'A' | 'B',
    messageId: string,
    clientRequestId: string,
    responseId?: string
  ) {
    if (userSummary.value.is_simple_mode || !activeUserId.value) return
    const ownerUserId = activeUserId.value

    const findAssistantMessage = (): {
      msg: PlaygroundMessage
      session: PlaygroundSession
    } | null => {
      const session = sessions.value.find((item) => item.id === sessionId)
      if (!session || session.userId !== ownerUserId) return null
      const list = slot === 'A' ? session.messagesA : session.messagesB
      const msg = list.find((m) => m.id === messageId)
      return msg ? { msg, session } : null
    }

    const foundInit = findAssistantMessage()
    if (foundInit?.msg.metrics) {
      foundInit.msg.metrics.billingPending = true
    }

    const attempt = (idx: number) => {
      if (idx >= USAGE_POLL_DELAYS_MS.length) {
        const foundEnd = findAssistantMessage()
        if (foundEnd?.msg.metrics) {
          foundEnd.msg.metrics.billingPending = false
          void saveUserSession(foundEnd.session)
        }
        return
      }
      const timer = setTimeout(async () => {
        activePollTimers.delete(timer)
        if (activeUserId.value !== ownerUserId) return
        const current = findAssistantMessage()
        if (!current?.msg.metrics || current.msg.metrics.billingAligned) return
        try {
          const latestResponseId = current.msg.metrics.responseId || responseId
          const usage = await getPlaygroundUsage(clientRequestId, latestResponseId, {
            sessionUserId: ownerUserId,
          })
          if (usage && activeUserId.value === ownerUserId) {
            const refreshed = findAssistantMessage()
            if (refreshed?.msg.metrics) {
              const grp = findGroup(refreshed.msg.groupId ?? null)
              const mdl = findModel(
                refreshed.msg.groupId ?? null,
                refreshed.msg.modelName ?? ''
              )
              refreshed.msg.metrics = mergeServerUsageIntoMetrics(
                refreshed.msg.metrics,
                usage,
                grp,
                mdl
              )
              await saveUserSession(refreshed.session)
            }
            return
          }
        } catch {
          // Continue backoff quietly on transient network hiccups.
        }
        attempt(idx + 1)
      }, USAGE_POLL_DELAYS_MS[idx])
      activePollTimers.add(timer)
    }

    attempt(0)
  }

  async function runSingleSlot(
    slot: 'A' | 'B',
    userContent: string,
    appendUserMessage = true,
    turnId?: string
  ) {
    const s = activeSession.value
    const userId = activeUserId.value
    const expectedEpoch = sessionEpoch
    const expectedRunEpoch = runEpoch
    if (!s || !userId || s.userId !== userId) return

    const slotConfig = slot === 'A' ? s.slotA : s.slotB
    const messages = slot === 'A' ? s.messagesA : s.messagesB
    const group = findGroup(slotConfig.groupId)
    const model = findModel(slotConfig.groupId, slotConfig.modelName)
    const useManagedWallet = Boolean(group?.is_managed_wallet)

    if (!group || !model || (!useManagedWallet && !slotConfig.apiKeyId)) {
      return
    }

    const effectiveTurnId = turnId || makeId('turn')

    if (appendUserMessage) {
      messages.push({
        id: makeId('msg_u'),
        turnId: effectiveTurnId,
        role: 'user',
        content: userContent,
        createdAt: Date.now(),
      })
    }

    if (!s.title) {
      s.title = userContent.trim().replace(/\s+/g, ' ').slice(0, 42)
    }

    const turns = extractConversationTurns(messages)
    const billingType = group.subscription_type === 'subscription' ? 1 : 0
    const assistantMsg: PlaygroundMessage = {
      id: makeId('msg_a'),
      turnId: effectiveTurnId,
      role: 'assistant',
      content: '',
      thinking: '',
      createdAt: Date.now(),
      status: 'waiting_first_token',
      modelName: model.name,
      groupId: group.id,
      groupName: group.name,
      protocol: slotConfig.protocol,
      error: null,
      metrics: createEmptyMetrics(group.id, billingType),
    }
    messages.push(assistantMsg)

    const reactiveMsg = messages[messages.length - 1]
    const controller = new AbortController()
    if (slot === 'A') {
      runningA.value = true
      abortA = controller
    } else {
      runningB.value = true
      abortB = controller
    }

    const startedAt = performance.now()
    let firstTokenAt: number | null = null
    let thinkingStartAt: number | null = null
    let thinkingEndAt: number | null = null

    const effectiveProtocol: PlaygroundProtocol =
      model.supported_protocols.includes(slotConfig.protocol)
        ? slotConfig.protocol
        : model.default_protocol
    const built = buildProtocolRequest({
      keyId: slotConfig.apiKeyId ?? 0,
      model,
      protocol: effectiveProtocol,
      sessionId: s.id,
      turns,
      params: slotConfig.params,
      managedWallet: useManagedWallet,
    })

    // Client-side payload size guard matching backend 2 MiB hard ceiling.
    const bodyByteSize = new TextEncoder().encode(JSON.stringify(built.body)).byteLength
    if (bodyByteSize > limits.value.max_request_body_bytes) {
      reactiveMsg.status = 'error'
      reactiveMsg.error = normalizePlaygroundError(413, {
        code: 'REQUEST_TOO_LARGE',
        message: `请求内容超过上限（${Math.round(limits.value.max_request_body_bytes / 1024 / 1024)} MiB），请精简历史对话或新建会话。`,
      })
      await persistActiveSession()
      if (slot === 'A') {
        runningA.value = false
        abortA = null
      } else {
        runningB.value = false
        abortB = null
      }
      return
    }

    let capturedClientReqId: string | undefined
    let capturedResponseId: string | undefined
    let receivedTerminalSignal = false
    let receivedAnyPayload = false

    try {
      const result = await streamPlaygroundInvocation({
        path: built.path,
        protocol: effectiveProtocol,
        body: built.body,
        sessionUserId: userId,
        signal: controller.signal,
        onEvent: (ev) => {
          const metrics = reactiveMsg.metrics
          if (!metrics) return

          if (ev.type === 'meta') {
            if (ev.clientRequestId) {
              metrics.clientRequestId = ev.clientRequestId
              capturedClientReqId = ev.clientRequestId
            }
            if (ev.responseId) {
              metrics.responseId = ev.responseId
              capturedResponseId = ev.responseId
            }
            if (ev.responseModel) {
              metrics.responseModel = ev.responseModel
            }
            return
          }

          if (ev.type === 'thinking_delta') {
            receivedAnyPayload = true
            const now = performance.now()
            if (firstTokenAt === null) {
              firstTokenAt = now
              metrics.ttftMs = Math.round(now - startedAt)
            }
            if (thinkingStartAt === null) {
              thinkingStartAt = now
            }
            reactiveMsg.status = 'thinking'
            reactiveMsg.thinking = (reactiveMsg.thinking || '') + ev.text
            metrics.thinkingDurationMs = Math.round(now - thinkingStartAt)
            return
          }

          if (ev.type === 'text_delta') {
            receivedAnyPayload = true
            const now = performance.now()
            if (firstTokenAt === null) {
              firstTokenAt = now
              metrics.ttftMs = Math.round(now - startedAt)
            }
            if (thinkingStartAt !== null && thinkingEndAt === null) {
              thinkingEndAt = now
              metrics.thinkingDurationMs = Math.round(thinkingEndAt - thinkingStartAt)
            }
            reactiveMsg.status = 'streaming'
            reactiveMsg.content += ev.text
            return
          }

          if (ev.type === 'usage') {
            receivedAnyPayload = true
            const cacheRead = ev.cacheReadTokens ?? metrics.cacheReadTokens
            const cacheCreation = ev.cacheCreationTokens ?? metrics.cacheCreationTokens
            if (ev.cacheReadTokens !== undefined) metrics.cacheReadTokens = ev.cacheReadTokens
            if (ev.cacheCreationTokens !== undefined) {
              metrics.cacheCreationTokens = ev.cacheCreationTokens
            }
            if (ev.cacheCreation5mTokens !== undefined) {
              metrics.cacheCreation5mTokens = ev.cacheCreation5mTokens
            }
            if (ev.cacheCreation1hTokens !== undefined) {
              metrics.cacheCreation1hTokens = ev.cacheCreation1hTokens
            }
            if (ev.reasoningTokens !== undefined) {
              metrics.reasoningTokens = ev.reasoningTokens
            }
            if (ev.inputTokens !== undefined) {
              // Align with usage_logs semantics: subtract cached tokens for OpenAI / Gemini.
              metrics.inputTokens = ev.inputIncludesCache
                ? Math.max(0, ev.inputTokens - cacheRead)
                : ev.inputTokens
            }
            if (ev.outputTokens !== undefined) {
              metrics.outputTokens = ev.outputTokens
            }

            const elapsedGenSec =
              firstTokenAt !== null
                ? Math.max(0.05, (performance.now() - firstTokenAt) / 1000)
                : Math.max(0.05, (performance.now() - startedAt) / 1000)
            if (metrics.outputTokens > 0) {
              metrics.tps = metrics.outputTokens / elapsedGenSec
            }

            if (!userSummary.value.is_simple_mode) {
              const est = estimateStreamingCost(group, model, {
                inputTokens: metrics.inputTokens,
                outputTokens: metrics.outputTokens,
                cacheReadTokens: cacheRead,
                cacheCreationTokens: cacheCreation,
                cacheCreation5mTokens: metrics.cacheCreation5mTokens,
                cacheCreation1hTokens: metrics.cacheCreation1hTokens,
              })
              if (est) {
                metrics.estimatedCost = est.estimatedCost
                metrics.estimatedCacheSavings = est.estimatedCacheSavings
                metrics.cacheHitRatio = est.cacheHitRatio
              }
            }
            return
          }

          if (ev.type === 'done') {
            receivedTerminalSignal = true
            if (ev.finishReason) {
              metrics.finishReason = ev.finishReason
            }
            return
          }

          if (ev.type === 'error') {
            reactiveMsg.status = 'error'
            reactiveMsg.error = ev.error
          }
        },
      })

      if (result.clientRequestId && !capturedClientReqId) {
        capturedClientReqId = result.clientRequestId
        if (reactiveMsg.metrics) {
          reactiveMsg.metrics.clientRequestId = result.clientRequestId
        }
      }

      const endNow = performance.now()
      if (reactiveMsg.metrics) {
        reactiveMsg.metrics.durationMs = Math.round(endNow - startedAt)
        if (reactiveMsg.metrics.outputTokens > 0) {
          const genMs =
            firstTokenAt !== null ? Math.max(50, endNow - firstTokenAt) : Math.max(50, endNow - startedAt)
          reactiveMsg.metrics.tps = reactiveMsg.metrics.outputTokens / (genMs / 1000)
        }
      }

      if (reactiveMsg.status !== 'error') {
        if (!receivedAnyPayload) {
          // Even a bare [DONE] / message_stop with zero content, thinking, or usage is an empty stream.
          reactiveMsg.status = 'error'
          reactiveMsg.error = normalizePlaygroundError(502, {
            code: 'EMPTY_STREAM',
            message: '上游返回空流，未收到任何有效输出。',
          })
        } else if (!receivedTerminalSignal) {
          // Do not mark truncated streams as completed success.
          reactiveMsg.status = 'error'
          reactiveMsg.error = normalizePlaygroundError(502, {
            code: 'STREAM_TRUNCATED',
            message:
              '上游流式输出提前中断，未收到完整结束信号（如已产生用量，系统将继续对齐账单）。',
          })
        } else {
          reactiveMsg.status = 'done'
        }
      }
    } catch (err: unknown) {
      const endNow = performance.now()
      if (reactiveMsg.metrics) {
        reactiveMsg.metrics.durationMs = Math.round(endNow - startedAt)
      }
      if (
        controller.signal.aborted ||
        (err instanceof DOMException && err.name === 'AbortError')
      ) {
        reactiveMsg.status = 'aborted'
      } else {
        reactiveMsg.status = 'error'
        reactiveMsg.error =
          typeof err === 'object' && err !== null && 'isTokenExpired' in err
            ? (err as PlaygroundNormalizedError)
            : normalizePlaygroundError(0, err)
      }
    } finally {
      const stillValidRun =
        sessionEpoch === expectedEpoch &&
        runEpoch === expectedRunEpoch &&
        activeUserId.value === userId
      if (stillValidRun) {
        await persistActiveSession()
      }

      if (slot === 'A') {
        runningA.value = false
        abortA = null
      } else {
        runningB.value = false
        abortB = null
      }

      // Even after user abort, truncation, or mid-stream network error after receiving output,
      // upstream may settle usage — poll up to ~60s whenever we captured X-Client-Request-ID.
      const shouldReconcile =
        reactiveMsg.status === 'done' ||
        reactiveMsg.status === 'aborted' ||
        reactiveMsg.error?.code === 'STREAM_TRUNCATED' ||
        receivedAnyPayload
      if (capturedClientReqId && shouldReconcile && stillValidRun) {
        scheduleBillingAlignment(
          s.id,
          slot,
          reactiveMsg.id,
          capturedClientReqId,
          capturedResponseId
        )
      }
    }
  }

  async function sendPrompt(rawPrompt: string) {
    const content = rawPrompt.trim()
    const s = activeSession.value
    const userId = activeUserId.value
    if (!content || !s || !userId || s.userId !== userId || isRunning.value) return

    const expectedEpoch = sessionEpoch
    const expectedRunEpoch = runEpoch
    const turnId = makeId('turn')
    const token = { cancelled: false }
    batchCancelToken = token
    batchRunning.value = true

    try {
      if (s.mode === 'single') {
        await runSingleSlot('A', content, true, turnId)
        return
      }

      // Compare mode: degrade to sequential execution when user concurrency < 2.
      const mustSerialize = userSummary.value.concurrency < 2
      compareSerialNotice.value = mustSerialize

      if (mustSerialize) {
        await runSingleSlot('A', content, true, turnId)
        if (
          token.cancelled ||
          sessionEpoch !== expectedEpoch ||
          runEpoch !== expectedRunEpoch ||
          activeUserId.value !== userId ||
          activeSession.value?.id !== s.id ||
          activeSession.value?.userId !== userId
        ) {
          return
        }
        await runSingleSlot('B', content, true, turnId)
      } else {
        await Promise.all([
          runSingleSlot('A', content, true, turnId),
          runSingleSlot('B', content, true, turnId),
        ])
      }
    } finally {
      if (batchCancelToken === token) {
        batchCancelToken = null
      }
      batchRunning.value = false
    }
  }

  async function retryLastAssistant(slot: 'A' | 'B') {
    const s = activeSession.value
    const userId = activeUserId.value
    if (!s || !userId || s.userId !== userId || isRunning.value) return
    const list = slot === 'A' ? s.messagesA : s.messagesB
    if (list.length === 0) return

    let turnId: string | undefined
    if (list[list.length - 1].role === 'assistant') {
      turnId = list[list.length - 1].turnId
      list.pop()
    }
    const lastUser = [...list].reverse().find((m) => m.role === 'user')
    if (!lastUser) return
    await runSingleSlot(slot, lastUser.content, false, turnId || lastUser.turnId)
  }

  function keepSlotAsSingle(slot: 'A' | 'B') {
    const s = activeSession.value
    if (!s || isRunning.value) return
    if (slot === 'B') {
      s.slotA = { ...s.slotB, params: { ...s.slotB.params } }
      s.messagesA = JSON.parse(JSON.stringify(s.messagesB)) as PlaygroundMessage[]
    }
    s.mode = 'single'
    compareSerialNotice.value = false
    void persistActiveSession()
  }

  async function applyPreset(preset: PlaygroundPreset): Promise<string> {
    await newSession(preset.recommendedMode)
    const s = activeSession.value
    if (s) {
      s.slotA.params.systemPrompt = preset.systemPrompt
      s.slotB.params.systemPrompt = preset.systemPrompt
      if (preset.recommendedCache) {
        s.slotA.params.promptCachingEnabled = true
        s.slotB.params.promptCachingEnabled = true
      }
      await persistActiveSession()
    }
    pendingFollowUpPrompt.value = preset.followUpPrompt || ''
    return preset.prompt
  }

  function toggleClearOnLogout(enabled: boolean) {
    clearOnLogout.value = enabled
    setClearOnLogoutPreference(enabled)
  }

  function teardownForSessionChange(purgeIfConfigured = false) {
    const prevUserId = activeUserId.value
    sessionEpoch++
    stopAll()
    cancelAllPolls()
    if (unsubscribeSync) {
      unsubscribeSync()
      unsubscribeSync = null
    }
    if (purgeIfConfigured && prevUserId && clearOnLogout.value) {
      void clearUserSessions(prevUserId)
    }
    sessions.value = []
    activeSessionId.value = null
    catalog.value = null
    managedWallet.value = null
    activeUserId.value = null
  }

  return {
    activeUserId,
    catalog,
    managedWallet,
    directPlatformGroups,
    managedWalletGroup,
    isPlatformDirectMode,
    catalogLoading,
    catalogError,
    groups,
    keys,
    userSummary,
    limits,
    sessions,
    activeSessionId,
    activeSession,
    runningA,
    runningB,
    isRunning,
    ensuringKeySlot,
    pendingFollowUpPrompt,
    compareSerialNotice,
    storageQuotaWarned,
    clearOnLogout,
    findGroup,
    findModel,
    isGroupManagedWallet,
    keysForGroup,
    initializeForUser,
    refreshCatalog,
    newSession,
    selectSession,
    removeSession,
    clearAllSessions,
    setMode,
    updateSlotGroup,
    updateSlotModel,
    updateSlotProtocol,
    updateSlotKey,
    updateSlotParams,
    ensureKeyForSlot,
    sendPrompt,
    retryLastAssistant,
    keepSlotAsSingle,
    applyPreset,
    stopSlot,
    stopAll,
    toggleClearOnLogout,
    teardownForSessionChange,
  }
})

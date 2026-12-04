import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import type {
  PlaygroundCatalogResponse,
  PlaygroundSession,
  PlaygroundStreamEvent,
} from '../types'
import type { PlaygroundSyncEvent } from '../storage'

const apiMocks = vi.hoisted(() => ({
  getPlaygroundCatalog: vi.fn(),
  ensurePlaygroundKey: vi.fn(),
  getPlaygroundUsage: vi.fn(),
  streamPlaygroundInvocation: vi.fn(),
}))

const storageMocks = vi.hoisted(() => ({
  syncListeners: new Set<(ev: PlaygroundSyncEvent) => void>(),
  listUserSessions: vi.fn(),
  saveUserSession: vi.fn(),
  deleteUserSession: vi.fn(),
  clearUserSessions: vi.fn(),
  getClearOnLogoutPreference: vi.fn(),
  setClearOnLogoutPreference: vi.fn(),
}))

vi.mock('@/api/playground', () => ({
  getPlaygroundCatalog: apiMocks.getPlaygroundCatalog,
  ensurePlaygroundKey: apiMocks.ensurePlaygroundKey,
  getPlaygroundUsage: apiMocks.getPlaygroundUsage,
  streamPlaygroundInvocation: apiMocks.streamPlaygroundInvocation,
}))

vi.mock('../storage', () => ({
  listUserSessions: storageMocks.listUserSessions,
  saveUserSession: storageMocks.saveUserSession,
  deleteUserSession: storageMocks.deleteUserSession,
  clearUserSessions: storageMocks.clearUserSessions,
  getClearOnLogoutPreference: storageMocks.getClearOnLogoutPreference,
  setClearOnLogoutPreference: storageMocks.setClearOnLogoutPreference,
  subscribePlaygroundSync: (handler: (ev: PlaygroundSyncEvent) => void) => {
    storageMocks.syncListeners.add(handler)
    return () => {
      storageMocks.syncListeners.delete(handler)
    }
  },
}))

import { createDefaultParams, usePlaygroundStore } from '../usePlaygroundStore'

function makeCatalog(concurrency = 2): PlaygroundCatalogResponse {
  return {
    groups: [
      {
        id: 10,
        name: 'Claude Direct',
        description: '',
        platform: 'anthropic',
        subscription_type: 'standard',
        rate_multiplier: 1,
        peak_rate_enabled: false,
        peak_start: '',
        peak_end: '',
        peak_rate_multiplier: 1,
        is_exclusive: false,
        long_context_pricing_enabled: false,
        has_active_subscription: false,
        models: [
          {
            name: 'claude-sonnet-4-6',
            platform: 'anthropic',
            supported_protocols: ['anthropic_messages'],
            default_protocol: 'anthropic_messages',
            capabilities: {
              supports_thinking: true,
              thinking_mode: 'anthropic_adaptive',
              allows_temperature: true,
              allows_top_p: true,
              forbid_temp_and_top_p_together: true,
              forbid_sampling_when_thinking: true,
              supports_prompt_cache: true,
              prompt_cache_mode: 'anthropic_explicit',
              min_cache_tokens: 1024,
              is_coding_featured: true,
            },
            pricing: null,
            official_pricing: null,
          },
        ],
      },
    ],
    keys: [
      {
        id: 101,
        name: 'Default Key',
        masked_key: 'sk-****1111',
        group_id: 10,
        status: 'active',
        quota: 0,
        quota_used: 0,
        expires_at: null,
      },
    ],
    user_summary: {
      balance: 20,
      concurrency,
      is_simple_mode: false,
      has_any_key: true,
      active_subscription_group_ids: [],
    },
    limits: {
      max_request_body_bytes: 2 * 1024 * 1024,
      max_concurrent_runs: 2,
      rate_limit_per_minute: 30,
      default_max_tokens: 4096,
    },
  }
}

function makeSession(userId: number, id: string, title: string): PlaygroundSession {
  const slot = {
    groupId: 10,
    modelName: 'claude-sonnet-4-6',
    protocol: 'anthropic_messages' as const,
    apiKeyId: 101,
    params: createDefaultParams(),
  }
  return {
    id,
    userId,
    title,
    mode: 'single',
    createdAt: 1000,
    updatedAt: 1000,
    slotA: { ...slot, params: { ...slot.params } },
    slotB: { ...slot, params: { ...slot.params } },
    messagesA: [
      {
        id: `m_${id}`,
        turnId: 'turn_old',
        role: 'user',
        content: `Secret history of user ${userId}`,
        createdAt: 1000,
      },
    ],
    messagesB: [],
  }
}

describe('usePlaygroundStore regression guards', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    storageMocks.syncListeners.clear()
    storageMocks.saveUserSession.mockResolvedValue({ ok: true })
    storageMocks.getClearOnLogoutPreference.mockReturnValue(false)
    apiMocks.getPlaygroundUsage.mockResolvedValue(null)
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('P0-1: rejects late BroadcastChannel session refresh from previous user after account switch', async () => {
    const sessionA = makeSession(1, 'sess_a', 'User A Private')
    const sessionB = makeSession(2, 'sess_b', 'User B Private')

    let resolveLateARead!: (value: PlaygroundSession[]) => void
    const lateAReadPromise = new Promise<PlaygroundSession[]>((resolve) => {
      resolveLateARead = resolve
    })

    let userAReadCount = 0
    storageMocks.listUserSessions.mockImplementation((uid: number) => {
      if (uid === 1) {
        userAReadCount++
        if (userAReadCount === 1) return Promise.resolve([sessionA])
        return lateAReadPromise
      }
      return Promise.resolve([sessionB])
    })
    apiMocks.getPlaygroundCatalog.mockResolvedValue(makeCatalog(2))

    const store = usePlaygroundStore()
    await store.initializeForUser(1)
    expect(store.activeSession?.userId).toBe(1)

    // Fire BroadcastChannel sync for user 1; listUserSessions(1) stays suspended
    for (const listener of storageMocks.syncListeners) {
      listener({ type: 'sessions_updated', userId: 1, sessionId: 'sess_a' })
    }

    // Switch account to user 2 before user 1's async IDB read resolves
    await store.initializeForUser(2)
    expect(store.activeSession?.id).toBe('sess_b')
    expect(store.activeSession?.userId).toBe(2)

    // Now release the stale user 1 read
    resolveLateARead([sessionA])
    await Promise.resolve()
    await Promise.resolve()

    // State must remain strictly user 2's sessions
    expect(store.sessions.every((s) => s.userId === 2)).toBe(true)
    expect(store.activeSession?.userId).toBe(2)
    expect(store.activeSession?.id).toBe('sess_b')
  })

  it('P1-1: stopAll during serial A/B (concurrency=1) cancels slot B and holds isRunning through persist', async () => {
    const session = makeSession(7, 'sess_cmp', 'Compare')
    session.mode = 'compare'
    session.messagesA = []
    session.messagesB = []

    storageMocks.listUserSessions.mockResolvedValue([session])
    apiMocks.getPlaygroundCatalog.mockResolvedValue(makeCatalog(1))

    let resolvePersist!: () => void
    let persistRunningObserved: boolean | null = null
    const store = usePlaygroundStore()
    await store.initializeForUser(7)

    storageMocks.saveUserSession.mockImplementation(
      () =>
        new Promise<{ ok: boolean }>((resolve) => {
          persistRunningObserved = store.isRunning
          resolvePersist = () => resolve({ ok: true })
        })
    )

    apiMocks.streamPlaygroundInvocation.mockImplementation(
      ({ signal }: { signal: AbortSignal }) =>
        new Promise((_resolve, reject) => {
          signal.addEventListener('abort', () => {
            reject(new DOMException('Aborted', 'AbortError'))
          })
        })
    )

    const sendPromise = store.sendPrompt('Compare A and B')
    await Promise.resolve()
    await Promise.resolve()

    expect(apiMocks.streamPlaygroundInvocation).toHaveBeenCalledTimes(1)
    expect(store.isRunning).toBe(true)

    store.stopAll()
    await Promise.resolve()
    await Promise.resolve()

    // While persistActiveSession is still awaiting, isRunning must remain true
    expect(persistRunningObserved).toBe(true)
    expect(store.isRunning).toBe(true)

    resolvePersist()
    await sendPromise

    // Slot B must NEVER be started after stopAll()
    expect(apiMocks.streamPlaygroundInvocation).toHaveBeenCalledTimes(1)
    expect(store.isRunning).toBe(false)
    expect(store.activeSession?.messagesA.at(-1)?.status).toBe('aborted')
    expect(store.activeSession?.messagesB.length).toBe(0)
  })

  it('P1-2: marks truncated & empty streams as error instead of done, and still reconciles billing on truncation', async () => {
    vi.useFakeTimers()
    const session = makeSession(9, 'sess_stream', 'Stream Test')
    session.messagesA = []
    storageMocks.listUserSessions.mockResolvedValue([session])
    apiMocks.getPlaygroundCatalog.mockResolvedValue(makeCatalog(2))

    const store = usePlaygroundStore()
    await store.initializeForUser(9)

    // Case 1: Truncated stream (text_delta arrived, no done event)
    apiMocks.streamPlaygroundInvocation.mockImplementationOnce(
      async ({ onEvent }: { onEvent: (ev: PlaygroundStreamEvent) => void }) => {
        onEvent({ type: 'meta', clientRequestId: '550e8400-e29b-41d4-a716-446655440000' })
        onEvent({ type: 'text_delta', text: 'Halfway answer...' })
        return { clientRequestId: '550e8400-e29b-41d4-a716-446655440000' }
      }
    )

    await store.sendPrompt('First prompt')
    const truncatedMsg = store.activeSession?.messagesA.at(-1)
    expect(truncatedMsg?.status).toBe('error')
    expect(truncatedMsg?.error?.code).toBe('STREAM_TRUNCATED')

    // Billing alignment poll must still be scheduled for STREAM_TRUNCATED
    await vi.advanceTimersByTimeAsync(1600)
    expect(apiMocks.getPlaygroundUsage).toHaveBeenCalledWith(
      '550e8400-e29b-41d4-a716-446655440000',
      undefined,
      { sessionUserId: 9 }
    )

    // Case 2: Bare [DONE] with zero content/thinking/usage must still fail as EMPTY_STREAM
    apiMocks.streamPlaygroundInvocation.mockImplementationOnce(
      async ({ onEvent }: { onEvent: (ev: PlaygroundStreamEvent) => void }) => {
        onEvent({ type: 'done' })
        return {}
      }
    )
    await store.sendPrompt('Second prompt')
    const emptyMsg = store.activeSession?.messagesA.at(-1)
    expect(emptyMsg?.status).toBe('error')
    expect(emptyMsg?.error?.code).toBe('EMPTY_STREAM')

    // Case 3: Mid-stream network error after receiving X-Client-Request-ID and partial text must still reconcile billing
    apiMocks.getPlaygroundUsage.mockClear()
    apiMocks.streamPlaygroundInvocation.mockImplementationOnce(
      async ({ onEvent }: { onEvent: (ev: PlaygroundStreamEvent) => void }) => {
        onEvent({ type: 'meta', clientRequestId: '660e8400-e29b-41d4-a716-446655440000' })
        onEvent({ type: 'text_delta', text: 'Partial before network drop' })
        throw new TypeError('network connection lost')
      }
    )
    await store.sendPrompt('Third prompt')
    const netErrMsg = store.activeSession?.messagesA.at(-1)
    expect(netErrMsg?.status).toBe('error')
    expect(netErrMsg?.error?.code).toBe('NETWORK_ERROR')

    await vi.advanceTimersByTimeAsync(1600)
    expect(apiMocks.getPlaygroundUsage).toHaveBeenCalledWith(
      '660e8400-e29b-41d4-a716-446655440000',
      undefined,
      { sessionUserId: 9 }
    )
  })

  it('P2-4: cross-tab sessions_cleared aborts in-flight run and prevents finally from writing cleared session back', async () => {
    const session = makeSession(11, 'sess_live', 'Live Run')
    session.messagesA = []
    storageMocks.listUserSessions.mockResolvedValue([session])
    apiMocks.getPlaygroundCatalog.mockResolvedValue(makeCatalog(2))

    const store = usePlaygroundStore()
    await store.initializeForUser(11)
    storageMocks.saveUserSession.mockClear()

    let abortedBySync = false
    apiMocks.streamPlaygroundInvocation.mockImplementationOnce(
      ({ signal }: { signal: AbortSignal }) =>
        new Promise((_resolve, reject) => {
          signal.addEventListener('abort', () => {
            abortedBySync = true
            reject(new DOMException('Aborted', 'AbortError'))
          })
        })
    )

    const sendPromise = store.sendPrompt('In-flight message')
    await Promise.resolve()
    await Promise.resolve()

    // Another tab clears all sessions for user 11 while stream is in flight
    for (const listener of storageMocks.syncListeners) {
      listener({ type: 'sessions_cleared', userId: 11 })
    }

    await sendPromise

    expect(abortedBySync).toBe(true)
    expect(store.sessions).toEqual([])
    expect(store.activeSession).toBeNull()
    expect(storageMocks.saveUserSession).not.toHaveBeenCalled()
  })
})

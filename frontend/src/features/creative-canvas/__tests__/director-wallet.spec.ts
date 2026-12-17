import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useAuthStore } from '@/stores/auth'
import { useCanvasDirector } from '../useCanvasDirector'

const {
  mockGetDirectorCapabilities,
  mockGetDirectorCatalog,
  mockGetDirectorUsage,
  mockGetPlaygroundCatalog,
  mockEnsurePlaygroundKey,
  mockGetPlaygroundUsage,
  mockStreamPlaygroundInvocation,
} = vi.hoisted(() => ({
  mockGetDirectorCapabilities: vi.fn(),
  mockGetDirectorCatalog: vi.fn(),
  mockGetDirectorUsage: vi.fn(),
  mockGetPlaygroundCatalog: vi.fn(),
  mockEnsurePlaygroundKey: vi.fn(),
  mockGetPlaygroundUsage: vi.fn(),
  mockStreamPlaygroundInvocation: vi.fn(),
}))

vi.mock('../api', async importOriginal => {
  const actual = await importOriginal<typeof import('../api')>()
  return {
    ...actual,
    creativeCanvasApi: {
      ...actual.creativeCanvasApi,
      getDirectorCapabilities: mockGetDirectorCapabilities,
      getDirectorCatalog: mockGetDirectorCatalog,
      getDirectorUsage: mockGetDirectorUsage,
    },
  }
})

vi.mock('@/api/playground', () => ({
  getPlaygroundCatalog: mockGetPlaygroundCatalog,
  ensurePlaygroundKey: mockEnsurePlaygroundKey,
  getPlaygroundUsage: mockGetPlaygroundUsage,
  streamPlaygroundInvocation: mockStreamPlaygroundInvocation,
}))

describe('useCanvasDirector internal wallet mode', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.clearAllMocks()
    const auth = useAuthStore()
    auth.token = 'jwt-token'
    auth.user = {
      id: 42,
      email: 'creator@example.com',
      role: 'user',
      balance: 100,
      concurrency: 5,
      status: 'active',
    } as never
  })

  it('invokes /creative-canvases/director/invoke without API key or playground_enabled', async () => {
    mockGetDirectorCapabilities.mockResolvedValue({
      enabled: true,
      playground_enabled: false,
      wallet_enabled: true,
      funding_source: 'permanent_balance_only',
      bonus_balance_allowed: false,
      default_model: 'gpt-5.6',
      rate_multiplier: 0.3,
      currency: 'CNY',
      max_shots: 8,
      min_shots: 1,
      max_anchors: 6,
      max_nodes_per_board: 160,
      max_edges_per_board: 320,
      presets: [{ id: 'cinematic', label: '电影叙事', default_shots: 4 }],
    })
    mockGetDirectorCatalog.mockResolvedValue({
      mode: 'wallet',
      enabled: true,
      playground_enabled: false,
      default_model: 'gpt-5.6',
      rate_multiplier: 0.3,
      currency: 'CNY',
      funding_source: 'permanent_balance_only',
      bonus_balance_allowed: false,
      models: [
        { id: 'gpt-5.6', label: 'gpt-5.6', recommended: true, supports_thinking: true },
        { id: 'gpt-5.4-mini', label: 'gpt-5.4-mini', recommended: false, supports_thinking: true },
      ],
    })
    mockGetDirectorUsage.mockResolvedValue({
      input_tokens: 320,
      output_tokens: 480,
      actual_cost: 0.0123,
      currency: 'CNY',
      duration_ms: 1450,
    })
    mockStreamPlaygroundInvocation.mockImplementation(async opts => {
      opts.onEvent({ type: 'meta', clientRequestId: '11111111-1111-4111-8111-111111111111' })
      opts.onEvent({ type: 'text_delta', text: '建议第 2 镜改用缓慢跟拍。' })
      opts.onEvent({ type: 'done', usage: { inputTokens: 320, outputTokens: 480 } })
      return { clientRequestId: '11111111-1111-4111-8111-111111111111' }
    })

    const director = useCanvasDirector({
      getBoard: () => null,
      getNotes: () => [],
      applyStoryboard: vi.fn(),
    })

    const ready = await director.ensureReady()
    expect(ready).toBe(true)
    expect(director.isWalletMode.value).toBe(true)
    expect(director.directorEnabled.value).toBe(true)
    expect(director.selectedModel.value?.modelName).toBe('gpt-5.6')
    expect(director.modelOptions.value.map(o => o.modelName)).toEqual(['gpt-5.6', 'gpt-5.4-mini'])
    expect(mockGetPlaygroundCatalog).not.toHaveBeenCalled()

    // User stays free to switch to another available model
    director.selectModel('wallet::gpt-5.4-mini')
    expect(director.selectedModel.value?.modelName).toBe('gpt-5.4-mini')

    const ok = await director.askAssistant('请给第2镜运镜建议')
    expect(ok).toBe(true)
    expect(mockEnsurePlaygroundKey).not.toHaveBeenCalled()
    expect(mockStreamPlaygroundInvocation).toHaveBeenCalledWith(
      expect.objectContaining({
        path: '/creative-canvases/director/invoke',
        protocol: 'openai_responses',
        body: expect.objectContaining({ model: 'gpt-5.4-mini' }),
      }),
    )
    expect(director.assistantText.value).toContain('缓慢跟拍')
    expect(mockGetDirectorUsage).toHaveBeenCalled()
    expect(mockGetPlaygroundUsage).not.toHaveBeenCalled()
  })
})

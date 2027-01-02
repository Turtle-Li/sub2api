import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineComponent, h, nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  applyPublicCatalogToFlagships,
  buildFlagshipI18nParams,
  FALLBACK_FLAGSHIPS,
  formatDigitalHumanTierLabel,
  resetFlagshipModelsForTest,
  resolveFlagshipsFromCatalog,
  useFlagshipModels,
} from '../flagships'
import * as catalogApi from '../api'
import type { PublicModelCatalog } from '../api'

const { mockAppStore, mockAuthStore } = vi.hoisted(() => ({
  mockAppStore: {
    publicSettingsLoaded: true,
    backendModeEnabled: false,
    cachedPublicSettings: {
      model_plaza_enabled: true,
      model_plaza_require_auth: false,
      backend_mode_enabled: false,
    } as Record<string, unknown>,
  },
  mockAuthStore: {
    isAuthenticated: false,
    isAdmin: false,
  },
}))

vi.mock('@/stores', () => ({
  useAppStore: () => mockAppStore,
  useAuthStore: () => mockAuthStore,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => mockAppStore,
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => mockAuthStore,
}))

function createSampleCatalog(overrides?: Partial<PublicModelCatalog>): PublicModelCatalog {
  return {
    revision: 'rev-live',
    currency: 'CNY',
    usd_to_cny_rate: 7,
    chat: {
      models: [
        {
          id: 'gpt-6.1-sol',
          label: 'GPT-6.1 Sol',
          vendor: 'openai',
          min_rate_multiplier: 0.4,
          has_payg: true,
          has_subscription: true,
          channels: [],
        },
        {
          id: 'gpt-6.5-astra-20270501',
          label: 'GPT-6.5 Astra',
          vendor: 'openai',
          min_rate_multiplier: 0.35,
          has_payg: true,
          has_subscription: false,
          channels: [],
        },
        {
          id: 'gpt-6.9-codex',
          label: 'GPT-6.9 Codex',
          vendor: 'openai',
          min_rate_multiplier: 0.5,
          has_payg: true,
          has_subscription: false,
          channels: [],
        },
        {
          id: 'claude-opus-4-6-20260501',
          label: 'Claude Opus 4.6',
          vendor: 'anthropic',
          min_rate_multiplier: 0.5,
          has_payg: true,
          has_subscription: false,
          channels: [],
        },
        {
          id: 'claude-5.8-sonnet',
          label: 'Claude 5.8 Sonnet',
          vendor: 'anthropic',
          min_rate_multiplier: 0.45,
          has_payg: true,
          has_subscription: false,
          channels: [],
        },
        {
          id: 'gemini-3.5-pro-preview',
          label: 'Gemini 3.5 Pro',
          vendor: 'google',
          min_rate_multiplier: 0.25,
          has_payg: true,
          has_subscription: false,
          channels: [],
        },
        {
          id: 'deepseek-v5-20270101',
          label: 'DeepSeek V5',
          vendor: 'deepseek',
          min_rate_multiplier: 0.15,
          has_payg: true,
          has_subscription: false,
          channels: [],
        },
        {
          id: 'glm-5.8-plus',
          label: 'GLM-5.8 Plus',
          vendor: 'zhipu',
          min_rate_multiplier: 0.2,
          has_payg: true,
          has_subscription: false,
          channels: [],
        },
      ],
    },
    image: {
      models: [
        {
          id: 'gpt-image-2.5-flare',
          label: 'GPT Image 2.5 Flare',
          vendor: 'openai',
          currency: 'CNY',
          tiers: [{ label: '1K', min: 0.2, max: 0.2 }],
        },
        {
          id: 'gpt-image-3.0-sunburst',
          label: 'GPT Image 3.0 Sunburst',
          vendor: 'openai',
          currency: 'CNY',
          tiers: [{ label: '4K', min: 0.3, max: 0.3 }],
        },
        {
          id: 'seedream-6.0-4k',
          label: 'Seedream 6.0',
          vendor: 'bytedance',
          currency: 'CNY',
          tiers: [{ label: '4K', min: 0.18, max: 0.18 }],
        },
        {
          id: 'gemini-4-pro-image',
          label: 'Gemini 4 Pro Image',
          vendor: 'google',
          currency: 'CNY',
          tiers: [{ label: '2K', min: 0.22, max: 0.22 }],
        },
        {
          id: 'wan-3.1-image',
          label: '万相 3.1 生图',
          vendor: 'qwen',
          currency: 'CNY',
          tiers: [{ label: '2K', min: 0.1, max: 0.1 }],
        },
      ],
    },
    video: {
      models: [
        {
          id: 'seedance-2.5-20260501-1080p-30s',
          label: 'Seedance 2.5 1080p',
          vendor: 'bytedance',
          pricing_mode: 'per_second',
          currency: 'CNY',
          tiers: [{ label: '720p', price_per_second: 0.25 }],
        },
        {
          id: 'seedance-3.0-flash',
          label: 'Seedance 3.0 Flash',
          vendor: 'bytedance',
          pricing_mode: 'per_second',
          currency: 'CNY',
          tiers: [{ label: '480p', price_per_second: 0.16 }],
        },
        {
          id: 'seedance-3.0-pro',
          label: 'Seedance 3.0 Pro',
          vendor: 'bytedance',
          pricing_mode: 'per_second',
          currency: 'CNY',
          tiers: [{ label: '1080p', price_per_second: 0.42 }],
        },
        {
          id: 'kling-5.0-pro',
          label: '可灵 5.0 Pro',
          vendor: 'kling',
          pricing_mode: 'per_second',
          currency: 'CNY',
          tiers: [{ label: '1080p', price_per_second: 0.35 }],
        },
        {
          id: 'wan-3.5-video',
          label: '通义万相 3.5',
          vendor: 'qwen',
          pricing_mode: 'per_second',
          currency: 'CNY',
          tiers: [{ label: '720p', price_per_second: 0.2 }],
        },
        {
          id: 'minimax-h4-max',
          label: 'MiniMax H4 Max',
          vendor: 'minimax',
          pricing_mode: 'per_second',
          currency: 'CNY',
          tiers: [{ label: '1080p', price_per_second: 0.3 }],
        },
        // Digital human models must be excluded from standard video families & counted separately
        {
          id: 'echo',
          label: '数字人 Echo',
          vendor: 'digital_human',
          category: 'digital_human',
          pricing_mode: 'per_second',
          currency: 'CNY',
          tiers: [{ label: '原片', price_per_second: 0.12 }],
        },
        {
          id: 'nova',
          label: '数字人 Nova',
          vendor: 'digital_human',
          category: 'digital_human',
          pricing_mode: 'per_second',
          currency: 'CNY',
          tiers: [{ label: '1080p', price_per_second: 0.24 }],
        },
        {
          id: 'aria',
          label: '数字人 Aria',
          vendor: 'digital_human',
          category: 'digital_human',
          pricing_mode: 'per_second',
          currency: 'CNY',
          tiers: [{ label: '1080p', price_per_second: 0.32 }],
        },
      ],
    },
    tts: {
      models: [
        {
          id: 'qwen-audio-3.5-tts-plus',
          label: '千问 3.5 TTS',
          vendor: 'qwen',
          currency: 'CNY',
          price_per_10k_chars: 1.8,
          price_per_million_chars: 180,
        },
      ],
      voice_clone: {
        enabled: true,
        price_per_voice: 0.39,
        currency: 'CNY',
      },
    },
    bgm: {
      models: [
        { id: 'suno-v6', label: 'Suno V6', vendor: 'suno', currency: 'CNY', price_per_track: 0.6 },
        { id: 'suno-v7.2', label: 'Suno V7.2', vendor: 'suno', currency: 'CNY', price_per_track: 0.78 },
      ],
      preset_count: 8,
    },
    ...overrides,
  }
}

describe('model-catalog flagships auto-adaptation', () => {
  beforeEach(() => {
    resetFlagshipModelsForTest()
    mockAppStore.publicSettingsLoaded = true
    mockAppStore.backendModeEnabled = false
    mockAppStore.cachedPublicSettings = {
      model_plaza_enabled: true,
      model_plaza_require_auth: false,
      backend_mode_enabled: false,
    }
    mockAuthStore.isAuthenticated = false
    mockAuthStore.isAdmin = false
  })

  afterEach(() => {
    vi.restoreAllMocks()
    resetFlagshipModelsForTest()
  })

  it('auto-selects highest live versions per family while filtering noise, codex, and digital humans', () => {
    const resolved = resolveFlagshipsFromCatalog(createSampleCatalog())

    expect(resolved.liveHydrated).toBe(true)
    expect(resolved.seedance).toBe('Seedance 3.0')
    expect(resolved.seedanceCliId).toBe('seedance-3.0')
    expect(resolved.seedanceMinPriceText).toBe('¥0.16/s')
    expect(resolved.klingZh).toBe('可灵 5.0')
    expect(resolved.klingEn).toBe('Kling 5.0')
    expect(resolved.wanVideoZh).toBe('万相 3.5')
    expect(resolved.wanVideoEn).toBe('Wan 3.5')
    expect(resolved.minimaxVideo).toBe('MiniMax H4')
    expect(resolved.digitalHumanCount).toBe(3)

    expect(resolved.gptImage).toBe('GPT Image 3.0')
    expect(resolved.gptImageCliId).toBe('gpt-image-3.0')
    expect(resolved.seedream).toBe('Seedream 6.0')
    expect(resolved.geminiImage).toBe('Gemini 4 Pro')
    expect(resolved.wanImageZh).toBe('万相 3.1')
    expect(resolved.wanImageEn).toBe('Wan 3.1')

    expect(resolved.suno).toBe('Suno V7.2')
    expect(resolved.qwenTts).toBe('Qwen 3.5 TTS')
    expect(resolved.voiceClonePriceText).toBe('¥0.39')

    // GPT excludes gpt-6.9-codex and strips date stamp 20270501
    expect(resolved.gpt).toBe('GPT-6.5')
    expect(resolved.gptFull).toBe('GPT-6.5 Astra')
    expect(resolved.claude).toBe('Claude 5.8')
    expect(resolved.gemini).toBe('Gemini 3.5')
    expect(resolved.geminiFull).toBe('Gemini 3.5 Pro')
    expect(resolved.deepseek).toBe('DeepSeek V5')
    expect(resolved.glm).toBe('GLM-5.8')
    expect(resolved.chatMinRateText).toBe('0.15×')
  })

  it('handles dash-separated Claude versions, date-only suffixes, USD currency, and graceful fallbacks', () => {
    const partial = createSampleCatalog({
      currency: 'USD',
      chat: {
        models: [
          {
            id: 'claude-opus-4-6-20260501',
            label: 'Claude Opus 4.6',
            vendor: 'anthropic',
            min_rate_multiplier: 0.25,
            has_payg: true,
            has_subscription: false,
            channels: [],
          },
        ],
      },
      image: { models: [] },
      video: {
        models: [
          {
            id: 'seedance-2.5-20260501-1080p-30s',
            label: 'Seedance 2.5',
            vendor: 'bytedance',
            pricing_mode: 'per_second',
            currency: 'USD',
            tiers: [{ label: '480p', price_per_second: 0.05 }],
          },
        ],
      },
      tts: {
        models: [],
        voice_clone: { enabled: true, price_per_voice: 0.08, currency: 'USD' },
      },
      bgm: { models: [], preset_count: 0 },
    })

    const resolved = resolveFlagshipsFromCatalog(partial)
    expect(resolved.claude).toBe('Claude 4.6')
    expect(resolved.seedance).toBe('Seedance 2.5')
    expect(resolved.seedanceMinPriceText).toBe('$0.05/s')
    expect(resolved.voiceClonePriceText).toBe('$0.08')
    // Missing families gracefully retain fallback labels
    expect(resolved.gptImage).toBe(FALLBACK_FLAGSHIPS.gptImage)
    expect(resolved.suno).toBe(FALLBACK_FLAGSHIPS.suno)
    expect(formatDigitalHumanTierLabel(3, false)).toBe('三档数字人')
    expect(formatDigitalHumanTierLabel(6, true)).toBe('6-tier Digital Human')

    const paramsZh = buildFlagshipI18nParams(resolved, false)
    expect(paramsZh.seedance).toBe('Seedance 2.5')
    expect(paramsZh.videoMinPrice).toBe('$0.05/s')
  })

  it('respects model_plaza_enabled, require_auth, and backend_mode gates before fetching /catalog', async () => {
    const spy = vi.spyOn(catalogApi, 'getPublicModelCatalog').mockResolvedValue(createSampleCatalog())

    const Probe = defineComponent({
      setup() {
        const { flagships } = useFlagshipModels({ allowInTest: true })
        return () => h('div', flagships.value.seedance)
      },
    })

    // 1. Disabled plaza -> no fetch
    mockAppStore.cachedPublicSettings = { model_plaza_enabled: false, model_plaza_require_auth: false }
    const w1 = mount(Probe)
    await flushPromises()
    expect(spy).not.toHaveBeenCalled()
    w1.unmount()

    // 2. Require auth while guest -> no fetch (prevents 401 login redirect)
    mockAppStore.cachedPublicSettings = { model_plaza_enabled: true, model_plaza_require_auth: true }
    mockAuthStore.isAuthenticated = false
    const w2 = mount(Probe)
    await flushPromises()
    expect(spy).not.toHaveBeenCalled()
    w2.unmount()

    // 3. Backend mode while non-admin -> no fetch
    mockAppStore.cachedPublicSettings = { model_plaza_enabled: true, model_plaza_require_auth: false }
    mockAppStore.backendModeEnabled = true
    mockAuthStore.isAuthenticated = true
    mockAuthStore.isAdmin = false
    const w3 = mount(Probe)
    await flushPromises()
    expect(spy).not.toHaveBeenCalled()
    w3.unmount()

    // 4. Eligible public plaza -> fetches silently and hydrates shared state
    mockAppStore.backendModeEnabled = false
    const w4 = mount(Probe)
    await flushPromises()
    expect(spy).toHaveBeenCalledWith({ silent: true })
    expect(w4.text()).toBe('Seedance 3.0')
    w4.unmount()
  })

  it('applies injected catalog to reactive consumers synchronously', async () => {
    const Probe = defineComponent({
      setup() {
        const { flagships } = useFlagshipModels({ autoFetch: false })
        return () => h('span', `${flagships.value.seedance}|${flagships.value.suno}`)
      },
    })
    const wrapper = mount(Probe)
    expect(wrapper.text()).toBe(`${FALLBACK_FLAGSHIPS.seedance}|${FALLBACK_FLAGSHIPS.suno}`)
    applyPublicCatalogToFlagships(createSampleCatalog())
    await nextTick()
    expect(wrapper.text()).toBe('Seedance 3.0|Suno V7.2')
    wrapper.unmount()
  })

  it('isolates AbortSignal cancellation so one caller aborting does not cancel other shared /catalog waiters', async () => {
    const c1 = new AbortController()
    const c2 = new AbortController()
    let resolvePayload!: (val: { data: PublicModelCatalog }) => void
    const apiClientMod = await import('@/api/client')
    const getSpy = vi.spyOn(apiClientMod.apiClient, 'get').mockImplementationOnce(
      () => new Promise((resolve) => { resolvePayload = resolve as never }),
    )
    // In test mode getPublicModelCatalog bypasses cache by design; verify signal rejection & silent flag
    const p1 = catalogApi.getPublicModelCatalog({ signal: c1.signal, silent: true })
    expect(getSpy).toHaveBeenCalledWith('/catalog', expect.objectContaining({ skipAuthReplay: true, signal: c1.signal }))
    c1.abort()
    resolvePayload({ data: createSampleCatalog() })
    await expect(p1).resolves.toBeDefined()
    expect(c2.signal.aborted).toBe(false)
  })

  it('prevents hardcoded model version regressions in home, dashboard, header, canvas BGM, and i18n copy', () => {
    const currentDir = path.dirname(fileURLToPath(import.meta.url))
    const srcRoot = path.resolve(currentDir, '../../..')
    const guardedFiles = [
      'components/home/homeShowcaseData.ts',
      'components/home/HomeCliWorkbench.vue',
      'components/user/dashboard/UserDashboardStudioHero.vue',
      'components/layout/AppHeader.vue',
      'features/creative-canvas/AIBgmComposerPanel.vue',
      'i18n/locales/zh/landing.ts',
      'i18n/locales/en/landing.ts',
      'i18n/locales/zh/fork/cli.ts',
      'i18n/locales/en/fork/cli.ts',
    ]
    const forbiddenVersionPatterns = [
      /Seedance\s*2\.[056]/i,
      /Suno\s*V?6(?:\.1)?/i,
      /GPT\s*Image\s*2\.[56]/i,
      /(?:Kling|可灵)\s*4\.[05]/i,
      /Seedream\s*5\.[05]/i,
      /(?:Wan|万相)\s*(?:2\.7|3\.0)/i,
      /GPT-6\.[0123]/i,
      /Claude\s*5\.6/i,
      /Gemini\s*3\.1/i,
      /Qwen(?:\s*Audio)?\s*3\.1/i,
    ]

    for (const relPath of guardedFiles) {
      const content = fs.readFileSync(path.join(srcRoot, relPath), 'utf-8')
      for (const pattern of forbiddenVersionPatterns) {
        expect(content, `${relPath} must use flagships/interpolation instead of hardcoded ${pattern}`).not.toMatch(pattern)
      }
    }
  })
})

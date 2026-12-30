import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick, reactive } from 'vue'
import { clearStudioSession } from '@/features/studio-ui/sessionCache'
import { writeCachedVideoModels, clearCachedVideoModels } from '../catalogueCache'
import type { VideoModel } from '../api'
import { LIBRARY_HANDOFF_STORAGE_KEY } from '@/features/library/handoff'

const { auth, videoApi, routerPush } = vi.hoisted(() => ({
  auth: {
    user: { id: 77, username: 'qa', role: 'user', balance: 500, bonus_balance: 0 } as Record<string, unknown> | null,
    isAuthenticated: true,
    refreshUser: vi.fn().mockResolvedValue(undefined),
  },
  videoApi: {
    models: vi.fn(),
    list: vi.fn(),
    create: vi.fn(),
    get: vi.fn(),
    poster: vi.fn(),
    content: vi.fn(),
  },
  routerPush: vi.fn(),
}))

vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showSuccess: vi.fn(),
    showError: vi.fn(),
    cachedPublicSettings: { video_studio_enabled: true },
  }),
}))
vi.mock('vue-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-router')>()
  return {
    ...actual,
    useRoute: () => reactive({ path: '/video-studio', query: {}, params: {} }),
    useRouter: () => ({ push: routerPush, replace: vi.fn() }),
  }
})
vi.mock('@/features/video-studio/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/video-studio/api')>()
  return {
    ...actual,
    videoStudio: videoApi,
  }
})
vi.mock('@/api/studioPrompt', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/studioPrompt')>()
  return {
    ...actual,
    getStudioPromptCapabilities: vi.fn().mockResolvedValue({ enabled: false }),
  }
})
vi.mock('@/api/digitalAsset', () => ({
  digitalAssetAPI: {
    listCharacters: vi.fn().mockResolvedValue([]),
  },
}))
vi.mock('@/components/layout/AppLayout.vue', () => ({
  default: { template: '<div><slot /></div>' },
}))
vi.mock('@/features/studio-ui/StudioAgentGuide.vue', () => ({
  default: { template: '<div />', methods: { openDialog() {} } },
}))
vi.mock('@/features/studio-ui/StudioCloudBadge.vue', () => ({
  default: { template: '<div />' },
}))

import VideoStudioView from '@/views/user/VideoStudioView.vue'

function makeSeedance26(withQuotes: boolean): VideoModel {
  return {
    id: 'seedance-2.6',
    label: 'Seedance 2.6',
    family: 'seedance',
    provider: 'cc',
    duration_mode: 'selectable',
    min_seconds: 5,
    max_seconds: 25,
    default_seconds: 5,
    sizes: ['854x480', '1280x720'],
    supports_frames: true,
    supports_media: true,
    frame_ref_exclusive: true,
    supports_seed: false,
    max_references: 6,
    max_prompt_chars: 15000,
    billing_strategy: 'per_second',
    currency: 'USD',
    quote_id: withQuotes ? 'q_sd26_live_720p' : '',
    quotes: withQuotes ? { '21': 6.09 } : {},
    size_quotes: withQuotes ? { '1280x720': { '21': 6.09, '22': 6.38 } } : undefined,
  }
}

describe('VideoStudioView live QA regressions', () => {
  beforeEach(() => {
    clearStudioSession()
    setActivePinia(createPinia())
    localStorage.clear()
    sessionStorage.clear()
    localStorage.setItem('auth_token', 'tok_qa')
    localStorage.setItem('auth_user', JSON.stringify(auth.user))
    Object.defineProperty(window, 'matchMedia', {
      configurable: true,
      value: (media: string) => ({ media, matches: media.includes('821px'), addEventListener() {}, removeEventListener() {} }),
    })
    vi.stubGlobal('IntersectionObserver', class {
      observe() {}
      unobserve() {}
      disconnect() {}
    })
    Object.defineProperties(HTMLDialogElement.prototype, {
      showModal: { configurable: true, value(this: HTMLDialogElement) { this.setAttribute('open', '') } },
      close: { configurable: true, value(this: HTMLDialogElement) { this.removeAttribute('open') } },
    })
    clearCachedVideoModels(77)
    videoApi.list.mockResolvedValue({ items: [] })
  })

  afterEach(() => {
    document.body.innerHTML = ''
    vi.clearAllMocks()
    vi.unstubAllGlobals()
  })

  const mountOpts = () => ({
    attachTo: document.body,
    global: {
      stubs: {
        RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' },
      },
    },
  })

  it('heals CC size and seconds when live verified quotes replace a quote-less cached catalogue stub', async () => {
    // Seed sessionStorage cache exactly as a prior visit leaves it (quotes stripped by catalogueCache)
    writeCachedVideoModels(77, [makeSeedance26(true)])
    videoApi.models.mockResolvedValue({ enabled: true, items: [makeSeedance26(true)] })

    const wrapper = mount(VideoStudioView, mountOpts())
    await flushPromises()
    await nextTick()

    expect(wrapper.get('.mp-trigger-price-main').text()).toContain('0.29')
    expect(wrapper.get('.vs-price strong').text()).not.toContain('报价不可用')
    expect(wrapper.get('.vs-price strong').text()).toContain('6.09')
    const slider = wrapper.get('input[aria-label="请求时长"]').element as HTMLInputElement
    expect(slider.min).toBe('21')
    expect(slider.max).toBe('22')
    expect(wrapper.get('[data-test="vs-duration-narrowed-hint"]').text()).toContain('21–22 秒')
    wrapper.unmount()
  })

  it('renders inline timecode chips after gallery handoff, cascades popover edits, and never unmounts mid-typing', async () => {
    sessionStorage.setItem(
      LIBRARY_HANDOFF_STORAGE_KEY,
      JSON.stringify({
        ref_id: 't1_kling_beasts_20s',
        title: '裂空神域',
        tab: 'skills',
        source: 'gallery',
        prompt: '史诗动画。\n0到6秒：海面巨浪。\n6到13秒：天空巨龙。\n13到20秒：三道光柱。',
        reference_image_urls: [],
        created_at: new Date().toISOString(),
      }),
    )
    videoApi.models.mockResolvedValue({ enabled: true, items: [makeSeedance26(true)] })

    const wrapper = mount(VideoStudioView, mountOpts())
    await flushPromises()
    await nextTick()

    const editor = wrapper.get('[data-test="vs-inline-storyboard-editor"]')
    expect(editor.find('[data-test="vs-tc-chip-0"]').text()).toContain('0到6秒')
    expect(editor.find('[data-test="vs-tc-chip-1"]').text()).toContain('6到13秒')
    expect(editor.find('[data-test="vs-tc-chip-2"]').text()).toContain('13到20秒')

    // Click chip 0 -> open popover (teleported to body) -> step end +1s -> chips 1 & 2 cascade automatically
    await editor.get('[data-test="vs-tc-chip-0"]').trigger('click')
    await nextTick()
    const pop = document.body.querySelector<HTMLElement>('[data-test="vs-tc-popover"]')
    expect(pop).not.toBeNull()
    const plusEndBtn = pop!.querySelector<HTMLButtonElement>('button[aria-label="结束加1秒"]')
    expect(plusEndBtn).not.toBeNull()
    plusEndBtn!.click()
    await nextTick()
    expect(editor.find('[data-test="vs-tc-chip-0"]').text()).toContain('0到7秒')
    expect(editor.find('[data-test="vs-tc-chip-1"]').text()).toContain('7到14秒')
    expect(editor.find('[data-test="vs-tc-chip-2"]').text()).toContain('14到21秒')
    pop!.querySelector<HTMLButtonElement>('[data-test="vs-tc-done"]')!.click()
    await nextTick()
    expect(document.body.querySelector('[data-test="vs-tc-popover"]')).toBeNull()

    // Focus editor, simulate Cmd+A + typing 'h': editor MUST stay mounted until blur
    await editor.trigger('focus')
    ;(editor.element as HTMLElement).textContent = 'h'
    await editor.trigger('input')
    await nextTick()
    expect(wrapper.find('[data-test="vs-inline-storyboard-editor"]').exists()).toBe(true)

    // After blur with no timecodes remaining, cleanly transitions back to plain textarea with 'h' intact
    await editor.trigger('blur')
    await nextTick()
    expect(wrapper.find('[data-test="vs-inline-storyboard-editor"]').exists()).toBe(false)
    expect((wrapper.get('textarea#vs-prompt-textarea').element as HTMLTextAreaElement).value).toBe('h')

    wrapper.unmount()
  })
})

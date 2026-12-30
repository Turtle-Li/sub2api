import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { ref } from 'vue'

import HomeCaseLibrary from '../HomeCaseLibrary.vue'
import { HOME_CASE_LIBRARY_ITEMS } from '../homeCaseLibraryData'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) =>
      params?.count !== undefined ? `${key}:${params.count}` : key,
    locale: ref('zh'),
  }),
}))

function mountCaseLibrary(isAuthenticated = false) {
  return mount(HomeCaseLibrary, {
    props: { isAuthenticated },
    global: {
      stubs: {
        RouterLink: RouterLinkStub,
        Icon: { template: '<span data-testid="icon" />' },
        Teleport: true,
      },
    },
  })
}

describe('HomeCaseLibrary', () => {
  it('renders curated poster cards with zero <video> tags, hides small counts, and links to /gallery', () => {
    const wrapper = mountCaseLibrary()

    expect(wrapper.findAll('video')).toHaveLength(0)
    expect(wrapper.findAll('[data-test^="case-library-card-"]')).toHaveLength(8)
    expect(wrapper.find('[data-test="case-library-toggle-expand"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="case-library-tab-all"]').text()).toBe('home.ttai.caseLibrary.tabs.all')

    const galleryLink = wrapper.get('[data-test="case-library-open-gallery"]')
    expect(galleryLink.attributes('to') || wrapper.findComponent(RouterLinkStub).props('to')).toBe('/gallery')
  })

  it('filters cases accurately by grouped category tabs', async () => {
    const wrapper = mountCaseLibrary()

    await wrapper.get('[data-test="case-library-tab-story"]').trigger('click')
    expect(wrapper.findAll('[data-test^="case-library-card-"]')).toHaveLength(7)

    await wrapper.get('[data-test="case-library-tab-commerce"]').trigger('click')
    expect(wrapper.findAll('[data-test^="case-library-card-"]')).toHaveLength(4)

    await wrapper.get('[data-test="case-library-tab-social"]').trigger('click')
    expect(wrapper.findAll('[data-test^="case-library-card-"]')).toHaveLength(3)
  })

  it('lazy-mounts a single <video> only after clicking a poster card and unmounts it on close', async () => {
    const wrapper = mountCaseLibrary(false)
    const first = HOME_CASE_LIBRARY_ITEMS[0]

    await wrapper.get(`[data-test="case-library-card-${first.id}"]`).trigger('click')

    const modal = wrapper.get('[data-test="case-library-modal"]')
    const video = modal.get('[data-test="case-library-modal-video"]')
    expect(video.attributes('src')).toBe(first.videoUrl)
    expect(video.attributes('src')).toMatch(/^https:\/\/gallery-cdn\.ttapi\.cloud\/case-library\/videos\//)
    expect(video.attributes('poster')).toBeUndefined()
    expect(video.attributes('preload')).toBe('auto')

    // Guest CTA routes through login redirect
    const cta = modal.getComponent(RouterLinkStub)
    expect(cta.props('to')).toEqual({ path: '/login', query: { redirect: first.targetRoute } })

    // Graceful fallback when video stream fails to load
    await video.trigger('error')
    await flushPromises()
    expect(wrapper.find('[data-test="case-library-video-fallback"]').exists()).toBe(true)

    // Closing modal destroys the video element completely
    await wrapper.get('[data-test="case-library-modal-close"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="case-library-modal"]').exists()).toBe(false)
    expect(wrapper.findAll('video')).toHaveLength(0)
  })

  it('routes authenticated users directly to the target studio from the modal CTA', async () => {
    const wrapper = mountCaseLibrary(true)
    const second = HOME_CASE_LIBRARY_ITEMS[1]

    await wrapper.get(`[data-test="case-library-card-${second.id}"]`).trigger('click')
    const cta = wrapper.get('[data-test="case-library-modal"]').getComponent(RouterLinkStub)
    expect(cta.props('to')).toBe(second.targetRoute)
  })

  it('starts muted inline hover preview only after 1200ms dwell and stops it when opening modal', async () => {
    vi.useFakeTimers()
    const matchMediaSpy = vi.spyOn(window, 'matchMedia').mockImplementation((query: string) => ({
      matches: query.includes('hover: hover') || query.includes('pointer: fine'),
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }) as MediaQueryList)
    try {
      const wrapper = mountCaseLibrary(false)
      const first = HOME_CASE_LIBRARY_ITEMS[0]
      const card = wrapper.get(`[data-test="case-library-card-${first.id}"]`)

      await card.trigger('mouseenter')
      vi.advanceTimersByTime(900)
      await flushPromises()
      expect(wrapper.findAll('[data-test="gallery-hover-preview-video"]')).toHaveLength(0)

      vi.advanceTimersByTime(350)
      await flushPromises()
      expect(wrapper.findAll('[data-test="gallery-hover-preview-video"]')).toHaveLength(1)

      // Clicking card stops hover preview cleanly before opening full modal
      await card.trigger('click')
      await flushPromises()
      expect(wrapper.findAll('[data-test="gallery-hover-preview-video"]')).toHaveLength(0)
      expect(wrapper.find('[data-test="case-library-modal-video"]').exists()).toBe(true)
    } finally {
      matchMediaSpy.mockRestore()
      vi.useRealTimers()
    }
  })
})

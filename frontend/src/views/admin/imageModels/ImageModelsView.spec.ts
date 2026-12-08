import { ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { onBeforeRouteLeave } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useImageGroup } from './useImageGroup'
import en from '@/i18n/locales/en/fork/admin/imageModels'
import ImageModelsView from '../ImageModelsView.vue'
import ImageStudioWalletGroup from './ImageStudioWalletGroup.vue'

vi.mock('./useImageGroup', () => ({ useImageGroup: vi.fn() }))
vi.mock('vue-router', () => ({ onBeforeRouteLeave: vi.fn() }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('./ImageGroupSettings.vue', () => ({ default: { template: '<div />' } }))
vi.mock('./ImageGroupModels.vue', () => ({ default: { template: '<div />' } }))
vi.mock('./ImageGroupAccounts.vue', () => ({ default: { template: '<div />' } }))
vi.mock('./ImageModelDirectory.vue', () => ({ default: { template: '<div />' } }))
vi.mock('./ImageStudioWalletGroup.vue', () => ({ default: { emits: ['changed'], template: '<div />' } }))
const mediaDirectory = vi.hoisted(() => ({
  canLeave: vi.fn<(kind: string) => boolean>(),
  hasDraft: vi.fn<(kind: string) => boolean>(),
  reload: vi.fn<() => boolean>(),
}))
vi.mock('./MediaModelDirectory.vue', () => ({ default: {
  props: { kind: { type: String, default: 'video' }, refreshToken: Number },
  methods: {
    canLeave() { return mediaDirectory.canLeave(this.kind) },
    hasDraft() { return mediaDirectory.hasDraft(this.kind) },
    reload() { return mediaDirectory.reload() },
  },
  template: '<div :data-test="`media-directory-${kind}`" :data-refresh="refreshToken" />',
} }))
vi.mock('./DirectorModelDirectory.vue', () => ({ default: {
  methods: {
    canLeave() { return mediaDirectory.canLeave('director') },
    hasDraft() { return mediaDirectory.hasDraft('director') },
    reload() { return mediaDirectory.reload() },
  },
  template: '<div data-test="director-model-directory" />',
} }))

beforeEach(() => vi.restoreAllMocks())

describe('image management group selection', () => {
  it('restores the displayed selection when a dirty group switch is cancelled', async () => {
    const select = vi.fn()
    const state = {
      groups: ref([]), imageGroups: ref([
        { id: 40, name: 'Image', platform: 'openai', status: 'active', allow_image_generation: true },
        { id: 41, name: 'Gemini', platform: 'gemini', status: 'active', allow_image_generation: true },
      ]),
      group: ref({ id: 40, name: 'Image', platform: 'openai' }), draft: ref({}), catalogue: ref({ candidates: [], models: [] }), selectedId: ref(40),
      loading: ref(false), saving: ref(false), error: ref(''), saved: ref(false), dirty: ref(true),
      select, save: vi.fn(), loadGroups: vi.fn(), refreshCatalogue: vi.fn(),
    }
    // The route shell consumes only the listed group fields; full group contracts are tested by the composable.
    vi.mocked(useImageGroup).mockReturnValue(state as ReturnType<typeof useImageGroup>)
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    const wrapper = mount(ImageModelsView, { attachTo: document.body, global: {
      plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { admin: en, common: { refresh: 'Refresh' } } } })],
      stubs: { RouterLink: { template: '<a><slot /></a>' } },
    } })
    const selector = wrapper.get('select')
    expect(wrapper.findComponent(ImageStudioWalletGroup).exists()).toBe(false)
    const advanced = wrapper.findAll('details').filter(details => details.element.contains(selector.element))
    expect(advanced.length).toBeGreaterThan(0)
    expect(advanced.every(details => !details.element.open)).toBe(true)
    for (const details of advanced) {
      details.element.open = true
      await details.trigger('toggle')
    }
    expect(selector.isVisible()).toBe(true)
    const imageDirectory = wrapper.get('[data-test="media-directory-image"]')
    expect(imageDirectory.isVisible()).toBe(true)
    expect(imageDirectory.attributes('data-refresh')).toBe('0')
    wrapper.getComponent(ImageStudioWalletGroup).vm.$emit('changed', { group_id: 40, account_ids: [9] })
    await flushPromises()
    expect(imageDirectory.attributes('data-refresh')).toBe('1')
    expect(selector.element.value).toBe('40')
    await selector.setValue('41')
    await flushPromises()
    expect(confirm).toHaveBeenCalledOnce()
    expect(select).not.toHaveBeenCalled()
    expect(state.selectedId.value).toBe(40)
    expect(selector.element.value).toBe('40')

    const video = wrapper.findAll('button[aria-pressed]').find(button => button.text() === '视频')
    const image = wrapper.findAll('button[aria-pressed]').find(button => button.text() === '生图')
    if (!video || !image) throw new Error('media management tabs not found')
    expect(wrapper.find('[data-test="media-directory-video"]').exists()).toBe(false)
    await video.trigger('click')
    expect(video.attributes('aria-pressed')).toBe('true')
    const firstVideoDirectory = wrapper.get('[data-test="media-directory-video"]')
    expect(firstVideoDirectory.isVisible()).toBe(true)
    expect(selector.isVisible()).toBe(false)
    await image.trigger('click')
    expect(image.attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-test="media-directory-video"]').isVisible()).toBe(false)
    expect(wrapper.get('[data-test="media-directory-video"]').element).toBe(firstVideoDirectory.element)
    expect(selector.isVisible()).toBe(true)
    expect(selector.element.value).toBe('40')
    expect(state.dirty.value).toBe(true)
    expect(confirm).toHaveBeenCalledOnce()

    state.dirty.value = false
    mediaDirectory.canLeave.mockImplementation(kind => kind !== 'video')
    const routeGuard = vi.mocked(onBeforeRouteLeave).mock.lastCall?.[0]
    if (!routeGuard) throw new Error('missing media management route guard')
    expect(Reflect.apply(routeGuard, null, [])).toBe(false)
    expect(mediaDirectory.canLeave.mock.calls).toEqual([['image'], ['video']])
    mediaDirectory.canLeave.mockReturnValue(true)
    expect(Reflect.apply(routeGuard, null, [])).toBe(true)

    mediaDirectory.hasDraft.mockImplementation(kind => kind === 'video')
    const unload = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(unload)
    expect(unload.defaultPrevented).toBe(true)

    const directorTab = wrapper.findAll('button[aria-pressed]').find(button => button.text() === 'AI 导演')
    if (!directorTab) throw new Error('director tab not found')
    expect(wrapper.find('[data-test="director-model-directory"]').exists()).toBe(false)
    await directorTab.trigger('click')
    expect(directorTab.attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-test="director-model-directory"]').isVisible()).toBe(true)
    mediaDirectory.canLeave.mockImplementation(kind => kind !== 'director')
    expect(Reflect.apply(routeGuard, null, [])).toBe(false)
    mediaDirectory.canLeave.mockReturnValue(true)
    expect(Reflect.apply(routeGuard, null, [])).toBe(true)

    wrapper.unmount()
    const afterUnmount = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(afterUnmount)
    expect(afterUnmount.defaultPrevented).toBe(false)
  })
})

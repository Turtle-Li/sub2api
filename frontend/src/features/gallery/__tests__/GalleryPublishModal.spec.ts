import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import galleryZh from '@/i18n/locales/zh/fork/gallery'
import GalleryPublishModal from '../GalleryPublishModal.vue'
import { galleryAPI, type GalleryItem, type GalleryPublishSource } from '@/api/gallery'

const mockPush = vi.fn()

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: mockPush }),
}))

vi.mock('@/composables/useUserShellTheme', () => ({
  useUserShellTheme: () => ({ userTheme: 'dark' }),
}))

const i18n = createI18n({
  legacy: false,
  locale: 'zh',
  messages: { zh: { gallery: galleryZh } },
})

const sampleSource: GalleryPublishSource = {
  sourceType: 'video_job',
  sourceId: 'vid_abc123',
  mediaType: 'video',
  defaultTitle: '测试样片标题',
  defaultChannel: 'video',
  model: 'Seedance 2.6',
  ratio: '9:16',
  durationMs: 15_000,
  promptPreview: '雪夜紫禁红墙长廊镜头',
}

const samplePublished: GalleryItem = {
  public_id: 'gal_published_1',
  source_type: 'video_job',
  status: 'published',
  is_featured: false,
  title: '测试样片标题',
  subtitle: '',
  channel: 'video',
  tags: [],
  author_name: '创***',
  model: 'Seedance 2.6',
  ratio: '9:16',
  duration_ms: 15_000,
  prompt_public: true,
  prompt: '雪夜紫禁红墙长廊镜头',
  media_type: 'video',
  media_url: 'https://gallery-cdn.ttapi.cloud/community/public/videos/gal_published_1.mp4',
  poster_url: 'https://gallery-cdn.ttapi.cloud/community/public/posters/gal_published_1.webp',
  watermark_mode: 'dynamic_dual',
  like_count: 0,
  remix_count: 0,
  liked: false,
  is_owner: true,
  created_at: '2026-12-29T12:00:00Z',
}

describe('GalleryPublishModal', () => {
  beforeEach(() => {
    mockPush.mockReset()
    vi.restoreAllMocks()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('requires collapsed guidelines consent on first publish and omits local upload & CLI promo', async () => {
    vi.spyOn(galleryAPI, 'getMyStatus').mockResolvedValue({
      guideline_accepted: false,
      accepted_version: '',
      current_version: 'v1',
      banned: false,
      published_count: 0,
    })
    const publishSpy = vi.spyOn(galleryAPI, 'publish').mockResolvedValue(samplePublished)

    const wrapper = mount(GalleryPublishModal, {
      props: { open: true, source: sampleSource },
      global: { plugins: [i18n], stubs: { Teleport: true, Icon: true } },
    })
    await flushPromises()

    // No local file upload, no manual tag picker, no CLI promo, no R2 jargon
    expect(wrapper.find('input[type="file"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="gallery-auto-tags-notice"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="gallery-publish-channel-image"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="gallery-publish-channel-video"]').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('CLI')
    expect(wrapper.text()).not.toContain('R2')

    // Guidelines rules collapsed by default
    expect(wrapper.find('[data-test="gallery-guidelines-rules"]').exists()).toBe(false)
    await wrapper.get('[data-test="gallery-guidelines-toggle"]').trigger('click')
    expect(wrapper.find('[data-test="gallery-guidelines-rules"]').exists()).toBe(true)

    // Submit disabled until checkbox ticked
    expect((wrapper.get('[data-test="gallery-publish-submit"]').element as HTMLButtonElement).disabled).toBe(true)

    await wrapper.get('[data-test="gallery-guidelines-checkbox"]').setValue(true)
    expect((wrapper.get('[data-test="gallery-publish-submit"]').element as HTMLButtonElement).disabled).toBe(false)

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(publishSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        source_type: 'video_job',
        source_id: 'vid_abc123',
        title: '测试样片标题',
        channel: 'video',
        prompt_public: true,
        accept_guidelines: true,
      })
    )
    expect(wrapper.find('[data-test="gallery-publish-success"]').exists()).toBe(true)
  })

  it('skips mandatory checkbox for returning users who already accepted guidelines', async () => {
    vi.spyOn(galleryAPI, 'getMyStatus').mockResolvedValue({
      guideline_accepted: true,
      accepted_version: 'v1',
      current_version: 'v1',
      banned: false,
      published_count: 2,
    })
    const publishSpy = vi.spyOn(galleryAPI, 'publish').mockResolvedValue(samplePublished)

    const wrapper = mount(GalleryPublishModal, {
      props: { open: true, source: sampleSource },
      global: { plugins: [i18n], stubs: { Teleport: true, Icon: true } },
    })
    await flushPromises()

    expect(wrapper.find('[data-test="gallery-guidelines-checkbox"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="gallery-guidelines-already-accepted"]').exists()).toBe(true)

    const submitBtn = wrapper.get('[data-test="gallery-publish-submit"]')
    expect((submitBtn.element as HTMLButtonElement).disabled).toBe(false)

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(publishSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        accept_guidelines: false,
      })
    )
  })

  it('handles async queued processing response and routes user to My Works', async () => {
    vi.spyOn(galleryAPI, 'getMyStatus').mockResolvedValue({
      guideline_accepted: true,
      accepted_version: 'v1',
      current_version: 'v1',
      banned: false,
      published_count: 1,
    })
    vi.spyOn(galleryAPI, 'publish').mockResolvedValue({
      ...samplePublished,
      status: 'processing',
      media_url: '',
      poster_url: '',
    })

    const wrapper = mount(GalleryPublishModal, {
      props: { open: true, source: sampleSource },
      global: { plugins: [i18n], stubs: { Teleport: true, Icon: true } },
    })
    await flushPromises()

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[data-test="gallery-publish-success"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('后台自动完成')

    await wrapper.get('[data-test="gallery-publish-view-btn"]').trigger('click')
    expect(mockPush).toHaveBeenCalledWith({ path: '/gallery', query: { channel: 'mine' } })
  })

  it('blocks submission for banned accounts', async () => {
    vi.spyOn(galleryAPI, 'getMyStatus').mockResolvedValue({
      guideline_accepted: true,
      accepted_version: 'v1',
      current_version: 'v1',
      banned: true,
      published_count: 1,
    })

    const wrapper = mount(GalleryPublishModal, {
      props: { open: true, source: sampleSource },
      global: { plugins: [i18n], stubs: { Teleport: true, Icon: true } },
    })
    await flushPromises()

    expect(wrapper.find('[data-test="gallery-publish-banned"]').exists()).toBe(true)
    expect((wrapper.get('[data-test="gallery-publish-submit"]').element as HTMLButtonElement).disabled).toBe(true)
  })
})

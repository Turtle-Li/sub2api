import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive, nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { communityBadge, compareLocation, copyInstallCommand, libraryCommunityApi as api } from '@/api/libraryCommunity'
import { useLibraryFavorites } from '../favorites'
import Submit from '../LibraryCommunitySubmitModal.vue'
import Preview from '@/views/user/LibraryCommunityPreviewView.vue'

let auth: { user?: { id: number } }
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: {} }) }))
vi.mock('@/api/client', () => ({ apiClient: {}, boundedBlobConfig: vi.fn() }))
const prefix = 'ttapi:library:favorites:v1:'
const global = { stubs: { RouterLink: RouterLinkStub, BaseDialog: { template: '<div><slot /></div>' } } }

beforeEach(() => {
  setActivePinia(createPinia())
  auth = reactive({ user: { id: 7 } })
  localStorage.clear()
})
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('云端收藏', () => {
  it('合并本人和匿名的收藏，保留其他账号，云端确认前不删本地数据', async () => {
    localStorage.setItem(prefix + '7', '["skill:one","skill:one","skill:cloud"]')
    localStorage.setItem(prefix + 'anon', '["cskill:gh-abcdef"]')
    localStorage.setItem(prefix + '8', '["guide:private"]')
    vi.spyOn(api, 'favorites').mockResolvedValueOnce({ item_ids: ['skill:cloud'] })
      .mockResolvedValue({ item_ids: ['skill:one', 'cskill:gh-abcdef', 'skill:cloud'] })
    const save = vi.spyOn(api, 'importFavorites').mockRejectedValueOnce(new Error('offline')).mockResolvedValue(true)
    const f = useLibraryFavorites()
    await flushPromises()
    expect(f.cloudSynced.value).toBe(true)
    expect(f.pendingLocalMigrationCount.value).toBe(2)
    expect(await f.migrateLocalFavorites()).toBe(false)
    expect(localStorage.getItem(prefix + '7')).toContain('skill:one')
    expect(localStorage.getItem(prefix + 'anon')).toContain('cskill:')
    expect(save).toHaveBeenCalledTimes(1)
    vi.mocked(api.favorites).mockResolvedValueOnce({ item_ids: ['skill:cloud'] })
    await f.migrateLocalFavorites()
    expect(save).toHaveBeenCalledTimes(2)
    expect(save).toHaveBeenCalledWith(['skill:one', 'cskill:gh-abcdef'], 7)
    expect(f.favoriteCount.value).toBe(3)
    expect(localStorage.getItem(prefix + '7')).toBeNull()
    expect(localStorage.getItem(prefix + 'anon')).toBeNull()
    expect(localStorage.getItem(prefix + '8')).toContain('private')
  })

  it('同步乐观修改，失败后回滚，迟到的响应不能跨账号写入', async () => {
    vi.spyOn(api, 'favorites').mockImplementation(async uid => ({ item_ids: ['skill:user' + uid] }))
    const put = vi.spyOn(api, 'favorite').mockResolvedValueOnce(true).mockRejectedValueOnce(new Error('offline'))
    const f = useLibraryFavorites()
    await flushPromises()
    expect(f.toggleFavorite('ad:demo')).toBe(true)
    expect(useLibraryFavorites().isFavorite('ad:demo')).toBe(true)
    await flushPromises()
    expect(put).toHaveBeenCalledWith('ad:demo', true, 7)
    expect(f.toggleFavorite('ad:demo')).toBe(false)
    await flushPromises()
    expect(f.isFavorite('ad:demo')).toBe(true)
    expect(f.cloudSynced.value).toBe(false)
    let finish!: (value: boolean) => void
    put.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    f.toggleFavorite('guide:late')
    await flushPromises()
    auth.user = { id: 8 }
    finish(true)
    await flushPromises()
    expect(f.favoriteIds.value).toEqual(['skill:user8'])
  })

  it('访客只写匿名键，可保留旧版清空行为', () => {
    auth.user = undefined
    const f = useLibraryFavorites()
    f.toggleFavorite('skill:demo')
    expect(localStorage.getItem(prefix + 'anon')).toContain('skill:demo')
    f.clearFavorites()
    expect(f.favoriteCount.value).toBe(0)
  })
})

describe('社区 Skill', () => {
  it('显示两类配额，官方冲突提供入口并阻止送审', async () => {
    vi.useFakeTimers()
    vi.spyOn(api, 'mine').mockResolvedValue({ items: [], has_more: false, github_used: 3, original_used: 5 })
    vi.spyOn(api, 'check').mockResolvedValue({
      duplicate: true, canonical_repo: 'a/b', canonical_skill_key: '', install_cmd: 'npx skills add a/b',
      existing_id: 'skill:example', source: 'official', message: '官方实测库已收录该 Skill，请直接查看官方条目',
    })
    const view = mount(Submit, { props: { open: true }, global })
    await view.find('input').setValue('示例')
    await view.find('input[placeholder*="github.com"]').setValue('A/B')
    await vi.advanceTimersByTimeAsync(400)
    expect(view.text()).toContain('3/10')
    expect(view.text()).toContain('5/5')
    expect(view.text()).toContain('官方实测库已收录')
    expect(view.findComponent(RouterLinkStub).props('to').query.item).toBe('skill:example')
    expect(view.find('button.btn-primary:not([type])').attributes('disabled')).toBeDefined()
    await view.findAll('button')[1].trigger('click')
    expect(view.text()).toContain('名额已满')
    await view.find('textarea[required]').setValue('中')
    await nextTick()
    expect(view.text()).toContain('3 字节')
    view.unmount()
  })

  it('徽标区分来源，正文仅渲染文本，对比入口只含官方 Skill', () => {
    expect(communityBadge('github')).toBe('社区推荐 · GitHub · 非官方实测')
    expect(communityBadge('original')).toBe('用户原创 · TTAPI 托管')
    const view = mount(Preview, { global, props: { skill: {
      public_id: 'cskill:orig-abcdef', source_type: 'original', status: 'pending_review', title: '测试',
      skill_markdown: '<script>alert(1)</script>', description: '', total_attachment_bytes: 0, revision: 1,
      canonical_repo: '', canonical_skill_key: '', install_cmd: '',
    } } })
    expect(view.find('pre').text()).toContain('<script>')
    expect(view.find('script').exists()).toBe(false)
    expect(compareLocation(['skill:first', 'cskill:gh-abcdef', 'ad:1', 'skill:next'].map(item_id => ({ item_id, note: '' })))?.query.pick).toBe('skill:first,skill:next')
    view.unmount()
  })

  it('取消第三方安装风险提示时不写剪贴板', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(false)
    const writeText = vi.fn()
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    expect(await copyInstallCommand('npx skills add a/b')).toBe(false)
    expect(writeText).not.toHaveBeenCalled()
  })
})

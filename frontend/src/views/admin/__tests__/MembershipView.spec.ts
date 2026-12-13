import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { membershipLevels, type MembershipCatalog } from '@/types/membership'
import zh from '@/i18n/locales/zh/fork/membership'
import MembershipView from '../MembershipView.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: api }))
vi.mock('vue-router', () => ({ onBeforeRouteLeave: vi.fn() }))
const initial = (): MembershipCatalog => ({ revision: 4, tiers: membershipLevels.map(level => ({ level, display_name: '', benefit_note: '', required_recharge: null, reference_concurrency: null, media_storage_quota_mb: null, media_retention_days: null, max_custom_voices: null })) })
const mountPage = () => mount(MembershipView, { attachTo: document.body, global: {
  plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { membership: zh } } })],
  stubs: { AppLayout: { template: '<div><slot /></div>' }, RouterLink: { template: '<a><slot /></a>' }, ConfirmDialog: { props: ['show', 'message'], emits: ['confirm', 'cancel'], template: '<aside v-if="show">{{ message }}<slot/><button data-confirm @click="$emit(\'confirm\')">OK</button></aside>' } },
} })
const field = (name: string, level: number) => `[data-field="${name}-${level}"]`
const submit = () => document.querySelector<HTMLButtonElement>('button[type="submit"]')!

describe('membership rules editor', () => {
  beforeEach(() => { vi.resetAllMocks(); api.get.mockResolvedValue({ data: initial() }) })

  it('shows all seven levels at once and publishes them together, only after reviewing the impact', async () => {
    const page = mountPage(); await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/admin/membership/tiers')
    expect(page.findAll('[data-level]')).toHaveLength(7)
    expect(page.find(field('required_recharge', 0)).exists()).toBe(false)
    expect(page.get('[data-level="0"]').text()).toContain('注册即得')
    expect(submit().disabled).toBe(true)
    await page.get(field('required_recharge', 1)).setValue('45.25')
    await page.get(field('display_name', 4)).setValue(' 钻石卡 '); await page.get(field('reference_concurrency', 4)).setValue('16'); await page.get(field('benefit_note', 4)).setValue('测试说明')
    expect(page.get('[data-level="4"]').classes()).toContain('is-dirty')
    expect(page.get('[role="status"]').text()).toContain('2 个等级')
    await page.get('form').trigger('submit'); expect(api.put).not.toHaveBeenCalled()
    const dialog = page.get('aside').text()
    expect(dialog).toContain('账户并发与当前等级并发取较高值'); expect(dialog).toContain('45.25'); expect(dialog).toContain('钻石卡')
    const expected = initial(); expected.tiers[1].required_recharge = 45.25; Object.assign(expected.tiers[4], { display_name: '钻石卡', reference_concurrency: 16, benefit_note: '测试说明' })
    api.put.mockResolvedValue({ data: { ...expected, revision: 5 } }); await page.get('[data-confirm]').trigger('click'); await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/admin/membership/tiers', expected); expect(page.get('[role="status"]').text()).toContain('已发布'); expect(submit().disabled).toBe(true)
    page.unmount()
  })

  it('flags an out-of-order threshold and an invalid slot count instead of clearing them', async () => {
    const page = mountPage(); await flushPromises()
    await page.get(field('required_recharge', 3)).setValue('50'); await page.get(field('required_recharge', 1)).setValue('50'); await page.get('form').trigger('submit'); await flushPromises()
    expect(page.get('[role="alert"]').text()).toContain('Lv.3'); expect(page.get('[role="alert"]').text()).toContain('须高于')
    expect(page.get(field('required_recharge', 3)).attributes('aria-invalid')).toBe('true')
    expect(document.activeElement).toBe(page.get(field('required_recharge', 3)).element)
    await page.get(field('required_recharge', 3)).setValue(''); await page.get(field('reference_concurrency', 3)).setValue('1.5'); await page.get('form').trigger('submit')
    expect(page.get('[role="alert"]').text()).toContain('整数'); expect((page.get(field('reference_concurrency', 3)).element as HTMLInputElement).value).toBe('1.5'); expect(api.put).not.toHaveBeenCalled()
    await page.get(field('reference_concurrency', 3)).setValue(''); await page.get(field('max_custom_voices', 6)).setValue('21'); await page.get('form').trigger('submit')
    expect(page.get('[role="alert"]').text()).toContain('0 至 20'); expect(api.put).not.toHaveBeenCalled()
    page.unmount()
  })

  it('can undo all unpublished edits locally', async () => {
    const page = mountPage(); await flushPromises()
    await page.get(field('benefit_note', 2)).setValue('草稿')
    const undo = page.findAll('button').find(b => b.text() === '撤销修改')!
    await undo.trigger('click')
    expect((page.get(field('benefit_note', 2)).element as HTMLTextAreaElement).value).toBe('')
    expect(page.get('[role="status"]').text()).toContain('没有未发布的修改')
    page.unmount()
  })

  it('preserves a conflicting draft until the operator explicitly discards it', async () => {
    const page = mountPage(); await flushPromises(); await page.get(field('benefit_note', 0)).setValue('未保存'); api.put.mockRejectedValue({ status: 409 })
    await page.get('form').trigger('submit'); await page.get('[data-confirm]').trigger('click'); await flushPromises()
    expect(page.get('[role="alert"]').text()).toContain('不能覆盖'); expect((page.get(field('benefit_note', 0)).element as HTMLTextAreaElement).value).toBe('未保存'); expect(submit().disabled).toBe(true)
    const current = initial(); current.revision = 5; current.tiers[0].benefit_note = '已发布的新内容'; api.get.mockResolvedValue({ data: current })
    await page.get('[role="alert"] button').trigger('click'); expect(api.get).toHaveBeenCalledTimes(1); await page.get('[data-confirm]').trigger('click'); await flushPromises()
    expect((page.get(field('benefit_note', 0)).element as HTMLTextAreaElement).value).toBe('已发布的新内容'); expect(page.find('[role="alert"]').exists()).toBe(false)
    page.unmount()
  })
})

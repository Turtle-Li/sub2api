import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, disposePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import { createI18n } from 'vue-i18n'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { membershipLevels, type AdminMembership, type Membership, type MembershipLevel } from '@/types/membership'
import membership from '@/i18n/locales/zh/fork/membership'
import MembershipPanel from '../MembershipPanel.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), delete: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: api }))

const state = (level: MembershipLevel | null = null): AdminMembership => ({
  level: level ?? 0, automatic_level: 0, manual_level: level, total_recharged: 1500, account_concurrency: 2, next_upgrade: null,
  tiers: membershipLevels.map(id => ({ level: id, required_recharge: null, display_name: '', benefit_note: '', reference_concurrency: null })),
})
const roots: ReturnType<typeof createPinia>[] = []
enableAutoUnmount(afterEach)
afterEach(() => { roots.splice(0).forEach(disposePinia) })
const open = (canEdit: boolean, adminView = false, compact = false) => {
  const pinia = createPinia()
  roots.push(pinia)
  useAuthStore(pinia).$patch({ token: 'fixture', user: { id: 17 } })
  return mount(MembershipPanel, {
    props: { userId: 17, canEdit, adminView, compact },
    global: { stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } }, plugins: [pinia, createI18n({ legacy: false, locale: 'zh', messages: { zh: { membership, common: { loading: '加载中' } } } })] },
  })
}
const tierTitles = (wrapper: ReturnType<typeof open>) => wrapper.findAll('[data-tier] h4').map(el => el.text())
const pick = async (wrapper: ReturnType<typeof open>, level: MembershipLevel) => wrapper.get(`input[type="radio"][value="${level}"]`).setValue(true)

describe('membership center', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    api.get.mockResolvedValue({ data: state() })
  })

  it('shows only the current level when no upgrade is open, even with an older full response', async () => {
    const wrapper = open(false)
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/user/membership', { sessionUserId: 17 })
    expect(tierTitles(wrapper)).toEqual(['普通Lv.0'])
    expect(wrapper.get('[aria-current="step"]').text()).toContain('普通')
    expect(wrapper.text()).toContain('1,500 额度')
    expect(wrapper.text()).toContain('会员升级暂未开放')
    expect(wrapper.text()).not.toContain('还差')
    expect(wrapper.text()).not.toContain('等级并发')
    // Only the member's own original badge appears; no locked next badge without an open goal.
    expect([...new Set(wrapper.findAll('[data-badge]').map(el => el.attributes('data-badge')))]).toEqual(['0'])
    expect(wrapper.get('[data-test="membership-status"] [role="img"]').attributes('aria-label')).toBe('普通徽章')
    expect(wrapper.find('[data-test="level-up"]').exists()).toBe(false)
    expect(wrapper.find('form').exists()).toBe(false)
  })

  it('lets an admin test their own level, explicitly assign Standard, then return to automatic', async () => {
    const wrapper = open(true)
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/admin/users/17/membership')
    expect(wrapper.findAll('input[type="radio"]')).toHaveLength(7)
    expect(wrapper.get('[data-test="assign-form"]').text()).toContain('管理员测试')
    expect(wrapper.find('input[name="reason"]').exists()).toBe(false)
    for (const level of [6, 0] as const) {
      api.put.mockResolvedValueOnce({ data: state(level) })
      await pick(wrapper, level)
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(api.put).toHaveBeenLastCalledWith('/admin/users/17/membership', { level, reason: '管理员自测' })
      expect(wrapper.get('[data-test="current-title"]').text()).toBe(membership.levels[level])
      expect(wrapper.text()).toContain('管理员设定')
      expect(wrapper.text()).not.toContain('还差')
    }
    api.delete.mockResolvedValueOnce({ data: state() })
    await wrapper.get('[data-test="restore"]').trigger('click')
    await flushPromises()
    expect(api.delete).toHaveBeenCalledWith('/admin/users/17/membership')
    expect(wrapper.find('[data-test="restore"]').exists()).toBe(false)
    expect(wrapper.get('[role="status"]').text()).toContain('已恢复自动定级')
    expect(wrapper.emitted('changed')).toHaveLength(3)
  })

  it('targets the selected account in admin view and does not claim an unconfirmed change', async () => {
    api.get.mockResolvedValueOnce({ data: { ...state(4), automatic_level: 1, assignment_reason: '客服已核实' } })
    api.put.mockRejectedValueOnce(new Error('unavailable'))
    const wrapper = open(true, true)
    await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/admin/users/17/membership')
    const facts = wrapper.get('[data-test="admin-facts"]').text()
    expect(facts).toContain('客服已核实'); expect(facts).toContain('手动指定'); expect(facts).toContain('白银')
    expect(wrapper.find('[data-test="membership-status"]').exists()).toBe(false)
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
    await wrapper.get('input[name="reason"]').setValue(' 调整等级 ')
    await pick(wrapper, 1)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/admin/users/17/membership', { level: 1, reason: '调整等级' })
    expect(wrapper.get('[role="alert"]').text()).toContain('未能确认更改')
    expect(wrapper.get('[data-test="current-title"]').text()).toContain('钻石')
    expect(wrapper.emitted('changed')).toBeUndefined()
  })

  it('offers a retry rather than showing zero credits when history cannot be read', async () => {
    api.get.mockRejectedValueOnce(new Error('unavailable'))
    const wrapper = open(false)
    await flushPromises()
    expect(wrapper.find('dl').exists()).toBe(false)
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.find('dl').exists()).toBe(true)
  })

  it('shows a real gap to the next open tier, its notes, and displays effective concurrency floor', async () => {
    const data = state(); data.total_recharged = 99.9999; data.next_upgrade = { level: 2, target: 100, remaining: 0.0001 }
    Object.assign(data.tiers[2], { required_recharge: 100, reference_concurrency: 18, display_name: '金卡', benefit_note: '优先客服' })
    api.get.mockResolvedValue({ data }); const wrapper = open(false); await flushPromises()
    expect(wrapper.get('[data-test="goal"]').text()).toBe('距离金卡还差 0.0001 额度')
    expect(wrapper.get('[role="progressbar"]').attributes('aria-valuemax')).toBe('100')
    expect(wrapper.get('[data-test="membership-status"] dl').text()).toContain('生效并发2')
    expect(tierTitles(wrapper)).toEqual(['普通Lv.0', '金卡Lv.2'])
    const next = wrapper.get('[data-tier="2"]').text()
    expect(next).toContain('等级并发18'); expect(next).toContain('累计充值达到 100 额度'); expect(next).toContain('优先客服')
    expect(wrapper.text()).toContain('保底并发')
    const strip = open(false, false, true); await flushPromises()
    expect(strip.get('a').attributes('href')).toBe('/membership'); expect(strip.text()).toContain('还差 0.0001')
    expect(strip.find('[data-tier]').exists()).toBe(false)

    // When tier floor lifts effective concurrency above account base concurrency,
    // both member view and admin view show the effective value (admin view also shows account base).
    const boosted = { ...state(2), account_concurrency: 3, effective_concurrency: 10 }
    api.get.mockResolvedValueOnce({ data: boosted })
    const memberBoosted = open(false); await flushPromises()
    expect(memberBoosted.get('[data-test="membership-status"] dl').text()).toContain('生效并发10')

    api.get.mockResolvedValueOnce({ data: boosted })
    const adminBoosted = open(true, true); await flushPromises()
    const adminFacts = adminBoosted.get('[data-test="admin-facts"]').text()
    expect(adminFacts).toContain('10')
    expect(adminFacts).toContain('账户基础 3')
  })

  it('uses the member endpoint for compact summaries even for administrators', async () => {
    const wrapper = open(true, false, true); await flushPromises()
    expect(api.get).toHaveBeenCalledWith('/user/membership', { sessionUserId: 17 })
    expect(wrapper.find('form').exists()).toBe(false)
  })

  it('shows a silver member only the gold target, never later amounts, names or notes in either layout', async () => {
    const tiers = state().tiers
    Object.assign(tiers[3], { required_recharge: 2000, display_name: '不可见白金', benefit_note: '后续福利' })
    tiers[6].required_recharge = 50000
    const data: Membership = { level: 1, manual_level: null, total_recharged: 460, account_concurrency: 3,
      next_upgrade: { level: 2, target: 500, remaining: 40 }, tiers: tiers.slice(1, 3).map(t => ({ level: t.level, display_name: t.display_name, reference_concurrency: t.reference_concurrency, benefit_note: t.benefit_note })) }
    // The public response has no catalog prices. Older/wider responses must not turn the view into a full ladder either.
    for (const response of [data, { ...data, tiers }]) {
      for (const compact of [true, false]) {
        api.get.mockResolvedValueOnce({ data: response })
        const wrapper = open(false, false, compact); await flushPromises()
        expect(wrapper.text()).toContain('白银'); expect(wrapper.text()).toContain('距离黄金还差 40 额度')
        expect([...new Set(wrapper.findAll('[data-badge]').map(el => el.attributes('data-badge')))].sort()).toEqual(compact ? ['1'] : ['1', '2'])
        for (const hidden of ['不可见白金', '白金', '钻石', '至尊', '后续福利', '2,000', '50,000', 'Lv.3', 'Lv.6']) expect(wrapper.text()).not.toContain(hidden)
        if (!compact) {
          expect(wrapper.get('[role="progressbar"]').attributes('aria-valuemax')).toBe('500')
          expect(tierTitles(wrapper)).toEqual(['白银Lv.1', '黄金Lv.2'])
          expect(wrapper.get('[data-tier="2"]').text()).toContain('500 额度')
        }
        wrapper.unmount()
      }
    }
  })

  it('distinguishes top open tier, final tier and manual assignment without promising upgrades', async () => {
    for (const [level, manual, text] of [[2, null, '更高等级暂未开放'], [6, null, '已是最高等级'], [0, 0, '充值不会改变等级']] as const) {
      const data = state(manual); data.automatic_level = manual === null ? level : 2; data.level = level; data.tiers[2].required_recharge = 50; data.tiers[6].required_recharge = level === 6 ? 1000 : null
      // A manual response that still carries a goal must not show it.
      if (manual !== null) data.next_upgrade = { level: 3, target: 2000, remaining: 500 }
      api.get.mockResolvedValue({ data }); const wrapper = open(false); await flushPromises()
      expect(wrapper.get('[data-test="idle"]').text()).toContain(text); expect(wrapper.find('[role="progressbar"]').exists()).toBe(false); expect(wrapper.text()).not.toContain('还差')
      expect(wrapper.findAll('[data-tier]')).toHaveLength(1); expect(wrapper.text()).not.toContain('累计充值达到'); expect(wrapper.text()).not.toContain('按累计充值应为'); wrapper.unmount()
    }
  })

  it('celebrates a real automatic level rise once, never a manual assignment or the first visit', async () => {
    localStorage.clear()
    const data = (level: MembershipLevel, manual: MembershipLevel | null = null): Membership => ({ level, manual_level: manual, total_recharged: 600, account_concurrency: 3, next_upgrade: null, tiers: [{ level, display_name: '', reference_concurrency: null, benefit_note: '' }] })
    const visit = async (response: Membership) => { api.get.mockResolvedValueOnce({ data: response }); const w = open(false); await flushPromises(); return w }
    expect((await visit(data(1))).find('[data-test="level-up"]').exists()).toBe(false)
    const risen = await visit(data(2))
    expect(risen.get('[data-test="level-up"]').text()).toContain('恭喜晋升为黄金')
    await risen.get('[data-test="level-up"] button').trigger('click')
    expect(risen.find('[data-test="level-up"]').exists()).toBe(false)
    expect((await visit(data(2))).find('[data-test="level-up"]').exists()).toBe(false)
    expect((await visit(data(5, 5))).find('[data-test="level-up"]').exists()).toBe(false)
    expect((await visit(data(0, 0))).find('[data-test="level-up"]').exists()).toBe(false)
    expect((await visit(data(2))).find('[data-test="level-up"]').exists()).toBe(false)
    expect(localStorage.getItem('sub2.membership.seen.17')).toBe('2')
  })

  it('dismisses an open celebration on admin self-test, even when only the assignment mode changes', async () => {
    localStorage.setItem('sub2.membership.seen.17', '1')
    const automatic = { ...state(), level: 2, automatic_level: 2 }
    api.get.mockResolvedValueOnce({ data: automatic })
    const wrapper = open(true)
    await flushPromises()
    expect(wrapper.get('[data-test="level-up"]').text()).toContain('黄金')
    api.put.mockResolvedValueOnce({ data: { ...automatic, manual_level: 2 } })
    await pick(wrapper, 2)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('[data-test="level-up"]').exists()).toBe(false)
    api.delete.mockResolvedValueOnce({ data: automatic })
    await wrapper.get('[data-test="restore"]').trigger('click'); await flushPromises()
    expect(wrapper.find('[data-test="level-up"]').exists()).toBe(false)
    wrapper.unmount()
  })
})

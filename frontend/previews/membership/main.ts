import { createApp, defineComponent, h } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createWebHistory } from 'vue-router'
import { i18n, setLocale } from '@/i18n'
import { apiClient } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import MembershipPanel from '@/components/user/profile/MembershipPanel.vue'
import AdminMembershipView from '@/views/admin/MembershipView.vue'
import { membershipLevels, type AdminMembership, type MembershipCatalog, type MembershipLevel } from '@/types/membership'
import '@/style.css'

// Fixture catalog with the approved thresholds. Reference concurrency/notes are sample text only.
const catalog: MembershipCatalog = { revision: 7, tiers: membershipLevels.map(level => ({
  level, display_name: '',
  required_recharge: [null, 200, 500, 2000, 5000, 20000, 50000][level],
  reference_concurrency: [null, null, 8, null, null, null, null][level],
  benefit_note: ['', '', '可联系客服优先处理工单。', '', '', '', ''][level],
})) }
const params = new URLSearchParams(location.search)
const view = params.get('view') ?? 'member'
if (params.get('dark') === '1') document.documentElement.classList.add('dark')
// Level-up scenario: the member last saw Silver, now opens the centre as Gold.
localStorage.removeItem('sub2.membership.seen.1')
if (view === 'member-levelup') localStorage.setItem('sub2.membership.seen.1', '1')

const full = (level: MembershipLevel, total: number, manual: MembershipLevel | null = null, automatic = level): AdminMembership => {
  const next = manual === null ? catalog.tiers.find(t => t.level > level && t.required_recharge != null) : undefined
  return { level, manual_level: manual, automatic_level: automatic, total_recharged: total, account_concurrency: 3,
    next_upgrade: next ? { level: next.level, target: next.required_recharge!, remaining: next.required_recharge! - total } : null,
    tiers: catalog.tiers, assignment_reason: manual === null ? undefined : '客服补偿' }
}
// The member endpoint returns only the effective tier and the next open tier, without thresholds.
const mine = (m: AdminMembership) => ({ ...m, automatic_level: undefined, assignment_reason: undefined,
  tiers: m.tiers.filter(t => t.level === m.level || t.level === m.next_upgrade?.level).map(({ required_recharge: _, ...rest }) => rest) })

const scenario: Record<string, AdminMembership> = {
  member: full(1, 460), 'member-zero': full(0, 35.5), 'member-top': full(6, 61200), 'member-manual': full(4, 120, 4, 0),
  'member-gold': full(2, 1210), 'member-platinum': full(3, 2600), 'member-diamond': full(4, 17800), 'member-star': full(5, 31000),
  'member-levelup': full(2, 520),
  // Gold is the highest tier with a published threshold: no next goal.
  'member-topopen': { ...full(2, 900), next_upgrade: null },
  'admin-self': full(2, 0, 2, 0), 'user-dialog': full(5, 860, 5, 2), summary: full(1, 460),
}
let current = scenario[view] ?? scenario.member
const ok = (data: unknown) => Promise.resolve({ data })
Object.assign(apiClient, {
  get: (url: string) => url === '/admin/membership/tiers' ? ok(catalog) : url === '/user/membership' ? ok(mine(current)) : ok(current),
  put: (url: string, body: { level: MembershipLevel }) => url.includes('/membership/tiers') ? Promise.reject({ status: 503 }) : ok(current = full(body.level, current.total_recharged, body.level, current.automatic_level)),
  delete: () => ok(current = full(current.automatic_level, current.total_recharged)),
})

const Frame = defineComponent({ setup() {
  return () => {
    if (view === 'rules') return h(AdminMembershipView)
    if (view === 'summary') return h('div', { class: 'mx-auto max-w-[950px] space-y-6' }, [
      h('p', { class: 'text-xs text-gray-500' }, '个人资料 · 会员摘要'),
      h('div', { class: 'card px-6 py-5' }, [h(MembershipPanel, { userId: 1, canEdit: false, compact: true })]),
      h('p', { class: 'text-xs text-gray-500' }, '充值页 · 余额充值上方'),
      h('div', { class: 'card mb-4 p-4' }, [h(MembershipPanel, { userId: 1, canEdit: false, compact: true })]),
    ])
    if (view === 'user-dialog') return h('div', { class: 'mx-auto max-w-lg rounded-2xl bg-white p-6 shadow-xl dark:bg-dark-800' }, [
      h('h3', { class: 'mb-4 text-lg font-semibold' }, '会员等级 · user@example.test'),
      h(MembershipPanel, { userId: 42, canEdit: true, adminView: true }),
    ])
    return h('div', { class: 'mx-auto max-w-3xl space-y-4' }, [h(MembershipPanel, { userId: 1, canEdit: view === 'admin-self' })])
  }
} })

async function start() {
  const pinia = createPinia(); setActivePinia(pinia)
  useAuthStore(pinia).$patch({ token: 'fixture-only', user: { id: 1 } }) // In memory; never replaces browser credentials.
  await setLocale(params.get('lang') === 'en' ? 'en' : 'zh')
  const router = createRouter({ history: createWebHistory(), routes: [{ path: '/:p(.*)*', component: Frame }] })
  createApp({ render: () => h('div', { class: 'px-4 py-6 sm:px-8 sm:py-10' }, [h(Frame)]) }).use(pinia).use(i18n).use(router).mount('#preview')
}
void start()

import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { mount } from '@vue/test-utils'

const getSummaryMock = vi.hoisted(() => vi.fn())

vi.mock('@/api/reminders', () => ({
  remindersAPI: {
    getSummary: getSummaryMock,
  },
}))

import { useReminderStore } from '../reminders'
import ReminderBadge from '@/components/common/ReminderBadge.vue'

describe('useReminderStore & ReminderBadge', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('loads pending reminders, supports path/team lookups, throttles repeat fetches, and supports force refresh', async () => {
    getSummaryMock.mockResolvedValueOnce({
      total: 5,
      items: [
        {
          key: 'team_voice_quota_requests',
          scope: 'team',
          target_path: '/teams',
          target_tab: 'voices',
          team_id: 2,
          team_name: 'Core Team',
          count: 3,
        },
        {
          key: 'admin_invoice_requests',
          scope: 'admin',
          target_path: '/admin/orders/invoices',
          count: 2,
        },
      ],
      by_path: {
        '/teams': 3,
        '/admin/orders': 2,
        '/admin/orders/invoices': 2,
      },
      team: {
        total: 3,
        by_team_id: {
          '2': { total: 3, pending_voice_requests: 3 },
        },
      },
      admin: {
        total: 2,
        pending_invoice_requests: 2,
      },
    })

    const store = useReminderStore()
    await store.fetchSummary()

    expect(getSummaryMock).toHaveBeenCalledTimes(1)
    expect(store.totalCount).toBe(5)
    expect(store.getPathCount('/teams')).toBe(3)
    expect(store.getPathCount('/admin/orders')).toBe(2)
    expect(store.getPathCount('/admin/orders/invoices')).toBe(2)
    expect(store.getTeamVoicePendingCount(2)).toBe(3)
    expect(store.pendingInvoiceCount).toBe(2)

    // Throttled without force
    await store.fetchSummary()
    expect(getSummaryMock).toHaveBeenCalledTimes(1)

    // Forced refresh updates counts immediately
    getSummaryMock.mockResolvedValueOnce({
      total: 0,
      items: [],
      by_path: {},
      team: { total: 0, by_team_id: {} },
      admin: { total: 0, pending_invoice_requests: 0 },
    })
    await store.fetchSummary(true)
    expect(getSummaryMock).toHaveBeenCalledTimes(2)
    expect(store.totalCount).toBe(0)
    expect(store.getPathCount('/teams')).toBe(0)
  })

  it('ReminderBadge hides at 0, renders exact count up to 99, caps at 99+, and supports dot mode', () => {
    const empty = mount(ReminderBadge, { props: { count: 0 } })
    expect(empty.find('[data-reminder-badge="true"]').exists()).toBe(false)

    const three = mount(ReminderBadge, { props: { count: 3 } })
    expect(three.get('[data-reminder-badge="true"]').text()).toBe('3')

    const capped = mount(ReminderBadge, { props: { count: 145 } })
    expect(capped.get('[data-reminder-badge="true"]').text()).toBe('99+')

    const dot = mount(ReminderBadge, { props: { count: 4, dot: true } })
    expect(dot.get('[data-reminder-badge="true"]').text()).toBe('')

    const corner = mount(ReminderBadge, { props: { count: 2, corner: true } })
    const cornerEl = corner.get('[data-reminder-badge="true"]')
    expect(cornerEl.text()).toBe('2')
    expect(cornerEl.classes()).toContain('pointer-events-none')
  })
})

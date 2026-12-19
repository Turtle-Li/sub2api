import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import AnnouncementBell from '../AnnouncementBell.vue'
import { useAnnouncementStore } from '@/stores/announcements'
import { useReminderStore } from '@/stores/reminders'

const { markRead, showError, showSuccess, getSummary } = vi.hoisted(() => ({
  markRead: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
  getSummary: vi.fn(),
}))

vi.mock('@/api', () => ({ announcementsAPI: { markRead } }))
vi.mock('@/api/reminders', () => ({ remindersAPI: { getSummary } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess }) }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'zh' } }),
}))
vi.mock('@/utils/format', () => ({
  formatRelativeTime: () => 'now',
  formatRelativeWithDateTime: () => 'now',
}))

enableAutoUnmount(afterEach)

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  vi.spyOn(console, 'error').mockImplementation(() => {})
  markRead.mockResolvedValue(undefined)
  getSummary.mockResolvedValue({
    total: 0,
    items: [],
    by_path: {},
    team: { total: 0, by_team_id: {} },
    admin: { total: 0, pending_invoice_requests: 0, pending_support_kb_gaps: 0 },
  })
  useAnnouncementStore().announcements = [
    {
      id: 1,
      title: 'Team Workspace Launch',
      content: 'Collaborate with shared quota pools. [前往团队工作区](/teams)',
      notify_mode: 'silent',
      created_at: '2026-09-30',
      updated_at: '2026-09-30',
    },
  ]
})

afterEach(() => {
  vi.restoreAllMocks()
  document.body.style.overflow = ''
})

describe('AnnouncementBell / Message Center', () => {
  it('marks announcement as read automatically on open without rendering a legacy mark-read footer button', async () => {
    const push = vi.fn()
    const wrapper = mount(AnnouncementBell, {
      global: {
        mocks: { $router: { push } },
        stubs: { Teleport: true, Transition: true, Icon: true },
      },
    })

    await wrapper.get('[data-test="announcement-trigger"]').trigger('click')
    expect(wrapper.find('[data-test="announcement-popover"]').exists()).toBe(true)

    await wrapper.get('[data-test="announcement-item"]').trigger('click')
    await flushPromises()

    expect(markRead).toHaveBeenCalledTimes(1)
    expect(markRead).toHaveBeenCalledWith(1)
    expect(useAnnouncementStore().unreadCount).toBe(0)
    expect(wrapper.find('.markdown-body').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('announcements.markRead')

    // Direct jump CTA inside detail card routes immediately and closes the sheet
    await wrapper.get('[data-test="announcement-detail-action"]').trigger('click')
    expect(push).toHaveBeenCalledWith('/teams')
    expect(wrapper.find('.markdown-body').exists()).toBe(false)
  })

  it('supports Jimeng-style direct jump straight from the right-hand popover without opening a modal', async () => {
    const push = vi.fn()
    const wrapper = mount(AnnouncementBell, {
      props: { variant: 'studio' },
      global: {
        mocks: { $router: { push } },
        stubs: { Teleport: true, Transition: true, Icon: true },
      },
    })

    await wrapper.get('[data-test="announcement-trigger"]').trigger('click')
    await wrapper.get('[data-test="announcement-direct-jump"]').trigger('click')
    await flushPromises()

    expect(markRead).toHaveBeenCalledWith(1)
    expect(push).toHaveBeenCalledWith('/teams')
    expect(wrapper.find('[data-test="announcement-popover"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="announcement-detail-modal"]').exists()).toBe(false)
  })

  it('aggregates actionable reminders with unread announcements and navigates on click', async () => {
    const reminderStore = useReminderStore()
    reminderStore.summary = {
      total: 3,
      items: [
        {
          key: 'team_voice_quota_requests',
          scope: 'team',
          target_path: '/teams',
          target_tab: 'voices',
          team_id: 42,
          team_name: 'Core Studio',
          count: 2,
        },
        {
          key: 'admin_invoice_requests',
          scope: 'admin',
          target_path: '/admin/orders/invoices',
          count: 1,
        },
      ],
      by_path: { '/teams': 2, '/admin/orders/invoices': 1 },
      team: { total: 2, by_team_id: { '42': { total: 2, pending_voice_requests: 2 } } },
      admin: { total: 1, pending_invoice_requests: 1, pending_support_kb_gaps: 0 },
    }
    reminderStore.lastFetchedAt = Date.now()

    const push = vi.fn()
    const wrapper = mount(AnnouncementBell, {
      props: { variant: 'studio' },
      global: {
        mocks: { $router: { push } },
        stubs: { Teleport: true, Transition: true, Icon: true },
      },
    })

    // 1 unread announcement + 3 pending reminder items = 4 total
    expect(wrapper.get('[data-test="announcement-unread-badge"]').text()).toBe('4')
    expect(wrapper.html()).not.toContain('animate-ping')

    await wrapper.get('[data-test="announcement-trigger"]').trigger('click')
    expect(wrapper.find('[data-test="message-reminders-section"]').exists()).toBe(true)
    expect(wrapper.findAll('[data-test="message-reminder-item"]')).toHaveLength(2)

    await wrapper.get('[data-test="message-tab-notices"]').trigger('click')
    expect(wrapper.find('[data-test="message-reminders-section"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="message-notices-section"]').exists()).toBe(true)

    await wrapper.get('[data-test="message-tab-messages"]').trigger('click')
    expect(wrapper.find('[data-test="message-reminders-section"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="message-notices-section"]').exists()).toBe(false)

    await wrapper.findAll('[data-test="message-reminder-item"]')[0].trigger('click')
    expect(push).toHaveBeenCalledWith({
      path: '/teams',
      query: { tab: 'voices', team_id: '42' },
    })
    expect(wrapper.find('[data-test="announcement-popover"]').exists()).toBe(false)
  })
})

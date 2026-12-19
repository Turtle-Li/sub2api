import { mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import AccountCapacityCell from '../AccountCapacityCell.vue'
import CapacityBadge from '../CapacityBadge.vue'
import type { Account } from '@/types'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

it('keeps unknown capacity readings distinct from measured zero', async () => {
  const account = { platform: 'anthropic', type: 'oauth', concurrency: 2, window_cost_limit: 20, max_sessions: 3, base_rpm: 4 } as Account
  const wrapper = mount(AccountCapacityCell, { props: { account } })
  const readings = () => wrapper.findAllComponents(CapacityBadge).map(badge => badge.props('current'))
  expect(readings()).toEqual(['—', '—', '—', '—'])
  await wrapper.setProps({ account: { ...account, current_concurrency: 0, current_window_cost: 0, active_sessions: 0, current_rpm: 0 } })
  expect(readings()).toEqual([0, '$0.00', 0, 0])
  wrapper.unmount()
})

it('renders monthly quota badge with ¥ symbol for CNY accounts and $ for legacy USD accounts', () => {
  const cnyWrapper = mount(AccountCapacityCell, {
    props: {
      account: {
        platform: 'gemini',
        type: 'apikey',
        concurrency: 5,
        quota_currency: 'CNY',
        quota_monthly_limit: 700,
        quota_monthly_used: 12.5,
      } as Account,
    },
  })
  expect(cnyWrapper.text()).toContain('M')
  expect(cnyWrapper.text()).toContain('¥12.50')
  expect(cnyWrapper.text()).toContain('¥700.00')
  cnyWrapper.unmount()

  const usdWrapper = mount(AccountCapacityCell, {
    props: {
      account: {
        platform: 'gemini',
        type: 'apikey',
        concurrency: 5,
        quota_monthly_limit: 100,
        quota_monthly_used: 1.5,
      } as Account,
    },
  })
  expect(usdWrapper.text()).toContain('$1.50')
  expect(usdWrapper.text()).toContain('$100.00')
  usdWrapper.unmount()
})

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

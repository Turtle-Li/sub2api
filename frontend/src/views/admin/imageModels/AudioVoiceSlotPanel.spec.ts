import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AudioVoiceSlotPanel from './AudioVoiceSlotPanel.vue'
import type { AudioStudioWalletSnapshot } from '@/api/admin/audioStudio'

const { getWallet, updateWallet } = vi.hoisted(() => ({ getWallet: vi.fn(), updateWallet: vi.fn() }))

vi.mock('@/api/admin/audioStudio', () => ({
  audioStudioAdminAPI: { getWallet, updateWallet }
}))

const sampleSnapshot: AudioStudioWalletSnapshot = {
  config: {
    group_id: 9,
    account_ids: [101, 102],
    voice_enrollment_price: 0.5,
    voice_enrollment_currency: 'CNY',
    max_voices_per_user: 1,
    account_voice_soft_limit: 800
  },
  account_voice_counts: { '101': 240, '102': 860 },
  account_slots: [
    {
      account_id: 101,
      account_name: 'DashScope-BJ-01',
      platform: 'openai',
      status: 'active',
      schedulable: true,
      in_wallet_pool: true,
      used_slots: 240,
      soft_limit: 800,
      hard_limit: 1000,
      status_level: 'normal'
    },
    {
      account_id: 102,
      account_name: 'DashScope-BJ-02',
      platform: 'openai',
      status: 'active',
      schedulable: true,
      in_wallet_pool: true,
      used_slots: 860,
      soft_limit: 800,
      hard_limit: 1000,
      status_level: 'warning'
    }
  ],
  summary: {
    total_accounts: 2,
    total_used_slots: 1100,
    total_hard_limit: 2000,
    soft_limit: 800,
    warning_accounts: 1,
    full_accounts: 0
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  getWallet.mockResolvedValue(sampleSnapshot)
})

describe('AudioVoiceSlotPanel', () => {
  it('renders 1000-slot watermarks, summary stats, and refreshes on click', async () => {
    const wrapper = mount(AudioVoiceSlotPanel, {
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } }
    })
    await flushPromises()

    expect(getWallet).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="summary-accounts"]').text()).toContain('2')
    expect(wrapper.get('[data-testid="summary-usage"]').text()).toContain('1100')
    expect(wrapper.get('[data-testid="summary-price"]').text()).toContain('¥0.50')
    expect(wrapper.get('[data-account-slot-id="101"]').text()).toContain('DashScope-BJ-01')
    expect(wrapper.get('[data-account-slot-id="101"]').text()).toContain('健康')
    expect(wrapper.get('[data-account-slot-id="102"]').text()).toContain('水位预警')

    await wrapper.get('[data-testid="refresh-audio-slots"]').trigger('click')
    await flushPromises()
    expect(getWallet).toHaveBeenCalledTimes(2)
  })

  it('opens pricing modal and updates voice enrollment price via audioStudioAdminAPI.updateWallet', async () => {
    const updatedSnapshot: AudioStudioWalletSnapshot = {
      ...sampleSnapshot,
      config: {
        ...sampleSnapshot.config,
        voice_enrollment_price: 0.8,
        account_voice_soft_limit: 850
      },
      summary: {
        ...sampleSnapshot.summary,
        soft_limit: 850
      }
    }
    updateWallet.mockResolvedValue(updatedSnapshot)

    const wrapper = mount(AudioVoiceSlotPanel, {
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } }
    })
    await flushPromises()

    await wrapper.get('[data-testid="edit-voice-pricing-btn"]').trigger('click')
    await wrapper.get('[data-testid="input-voice-enrollment-price"]').setValue('0.8')
    await wrapper.get('[data-testid="input-voice-soft-limit"]').setValue('850')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(updateWallet).toHaveBeenCalledTimes(1)
    expect(updateWallet).toHaveBeenCalledWith(
      sampleSnapshot.config,
      expect.objectContaining({
        voice_enrollment_price: 0.8,
        voice_enrollment_currency: 'CNY',
        account_voice_soft_limit: 850
      })
    )
    expect(wrapper.get('[data-testid="summary-price"]').text()).toContain('¥0.80')
  })
})

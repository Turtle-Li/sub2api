import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { rewardsAPI } from '@/api/rewards'
import RewardCaptchaModal from '../RewardCaptchaModal.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('@/api/auth', () => ({
  getPublicSettings: async () => ({ turnstile_enabled: true, turnstile_site_key: 'site' }),
}))
vi.mock('@/api/rewards', () => ({ rewardsAPI: { createChallenge: vi.fn() } }))
vi.mock('@/components/CaptchaChallenge.vue', () => ({
  default: { name: 'CaptchaChallenge', template: '<div />', emits: ['verify'] },
}))

enableAutoUnmount(afterEach)
const create = vi.mocked(rewardsAPI.createChallenge)

async function openModal(initialError?: Error) {
  if (initialError) create.mockRejectedValueOnce(initialError)
  else create.mockResolvedValueOnce({ challenge_id: 'initial', expires_in_seconds: 60, min_delay_ms: 0 })
  const wrapper = mount(RewardCaptchaModal, {
    props: { open: true, action: 'checkin', captchaRequired: true },
    global: { stubs: { teleport: true } },
  })
  expect(create).toHaveBeenCalledWith('checkin')
  await flushPromises()
  wrapper.getComponent({ name: 'CaptchaChallenge' }).vm.$emit('verify', 'solved')
  await wrapper.vm.$nextTick()
  return wrapper
}

describe('RewardCaptchaModal', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.resetAllMocks()
  })

  it('initializes on an already-open mount and keeps a valid challenge', async () => {
    const wrapper = await openModal()
    await wrapper.get('button + button').trigger('click')
    await flushPromises()
    expect(create).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('confirmed')).toEqual([[{ challenge_id: 'initial', turnstile_token: 'solved' }]])
  })

  it('refreshes at the expiry margin without losing the captcha and waits for the new minimum delay', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
    const wrapper = await openModal()
    create.mockResolvedValueOnce({ challenge_id: 'fresh', expires_in_seconds: 60, min_delay_ms: 800 })
    vi.advanceTimersByTime(52000)
    await wrapper.get('button + button').trigger('click')
    await vi.advanceTimersByTimeAsync(849)
    expect(create).toHaveBeenCalledTimes(2)
    expect(wrapper.emitted('confirmed')).toBeUndefined()
    await vi.advanceTimersByTimeAsync(1)
    expect(wrapper.emitted('confirmed')).toEqual([[{ challenge_id: 'fresh', turnstile_token: 'solved' }]])
  })

  it('can obtain a missing challenge on submit after initial issuance failed', async () => {
    const wrapper = await openModal(new Error('unavailable'))
    create.mockResolvedValueOnce({ challenge_id: 'recovered', expires_in_seconds: 60, min_delay_ms: 0 })
    await wrapper.get('button + button').trigger('click')
    await flushPromises()
    expect(wrapper.emitted('confirmed')).toEqual([[{ challenge_id: 'recovered', turnstile_token: 'solved' }]])
  })

  it('shows refresh failures and re-enables submission without emitting stale proof', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    const wrapper = await openModal()
    create.mockRejectedValueOnce(new Error('refresh failed'))
    vi.setSystemTime(Date.now() + 61000)
    const button = wrapper.get('button + button')
    await button.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('refresh failed')
    expect(button.attributes('disabled')).toBeUndefined()
    expect(wrapper.emitted('confirmed')).toBeUndefined()
  })
})

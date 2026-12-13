import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import UserEditModal from '../UserEditModal.vue'

const { update, updateUserAttributeValues, showSuccess, showError, appStoreState } = vi.hoisted(() => ({
  update: vi.fn(),
  updateUserAttributeValues: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn(),
  appStoreState: {
    cachedPublicSettings: {
      team_seat_subscription_enabled: false
    }
  }
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    users: { update },
    userAttributes: { updateUserAttributeValues }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showSuccess,
    showError,
    get cachedPublicSettings() {
      return appStoreState.cachedPublicSettings
    }
  })
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard: vi.fn() })
}))

// useStepUp pulls in the API client, which needs the real i18n instance.
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) =>
      params ? `${key}:${JSON.stringify(params)}` : key
  })
}))

const mountModal = (concurrency: number, extra: Record<string, unknown> = {}) => mount(UserEditModal, {
  props: {
    show: true,
    user: { id: 7, email: 'user@example.test', username: 'user', notes: '', role: 'user', concurrency, rpm_limit: 0, ...extra } as never
  },
  global: {
    stubs: {
      BaseDialog: {
        props: ['show', 'title'],
        template: '<div v-if="show"><slot /><slot name="footer" /></div>'
      },
      Select: true,
      Icon: true,
      UserAttributeForm: true,
      TotpStepUpDialog: true
    }
  }
})

describe('UserEditModal concurrency', () => {
  beforeEach(() => {
    update.mockReset()
    updateUserAttributeValues.mockReset()
    showSuccess.mockReset()
    showError.mockReset()
    appStoreState.cachedPublicSettings.team_seat_subscription_enabled = false
    update.mockResolvedValue({})
  })

  // Regression coverage for issue #5977: the gateway treats concurrency <= 0 as
  // unlimited (AcquireUserSlot) and both the batch limits endpoint and the bulk
  // edit modal accept 0, so this dialog must not be the only place that rejects
  // it — doing so blocked every other edit on such a user.
  it('saves an unlimited (0) concurrency instead of blocking the whole form', async () => {
    const wrapper = mountModal(0)

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(showError).not.toHaveBeenCalled()
    expect(update).toHaveBeenCalledWith(7, expect.objectContaining({ concurrency: 0 }))
    expect(wrapper.emitted('success')).toBeTruthy()
  })

  it('still rejects a negative concurrency', async () => {
    const wrapper = mountModal(3)

    await wrapper.get('[data-test="concurrency-input"]').setValue('-1')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(showError).toHaveBeenCalledWith('admin.users.concurrencyNonNegative')
    expect(update).not.toHaveBeenCalled()
  })

  it('submits updated can_create_team permission when toggled by admin', async () => {
    const wrapper = mountModal(3)

    const checkbox = wrapper.get('[data-test="can-create-team-checkbox"]')
    expect((checkbox.element as HTMLInputElement).checked).toBe(false)
    await checkbox.setValue(true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(update).toHaveBeenCalledWith(7, expect.objectContaining({ can_create_team: true }))
  })

  it('allows selecting seat_subscription team creation billing mode when feature flag is enabled', async () => {
    appStoreState.cachedPublicSettings.team_seat_subscription_enabled = true
    const wrapper = mountModal(3)

    await wrapper.get('[data-test="can-create-team-checkbox"]').setValue(true)
    await wrapper.get('[data-test="edit-team-plan-seat"]').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(update).toHaveBeenCalledWith(
      7,
      expect.objectContaining({
        can_create_team: true,
        team_creation_billing_mode: 'seat_subscription'
      })
    )
  })

  it('keeps account base concurrency in the input and shows membership floor hint when tier floor is higher', async () => {
    const wrapper = mountModal(3, { effective_concurrency: 10 })

    expect((wrapper.get('[data-test="concurrency-input"]').element as HTMLInputElement).value).toBe('3')
    expect(wrapper.get('[data-test="membership-concurrency-floor-hint"]').text()).toContain('membership.editConcurrencyFloorHint')
    expect(wrapper.get('[data-test="membership-concurrency-floor-hint"]').text()).toContain('"effective":10')
    expect(wrapper.get('[data-test="membership-concurrency-floor-hint"]').text()).toContain('"base":3')

    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(update).toHaveBeenCalledWith(7, expect.objectContaining({ concurrency: 3 }))
  })
})

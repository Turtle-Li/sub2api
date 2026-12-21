import { describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { adminPaymentAPI } from '@/api/admin/payment'

import PlanEditDialog from '../PlanEditDialog.vue'
import PurchaseRulesEditor from '@/components/payment/PurchaseRulesEditor.vue'
import type { AdminGroup } from '@/types'
import type { SubscriptionPlan } from '@/types/payment'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => {
      if (key === 'payment.admin.subscriptionCnyPayPreview') return `preview ${params?.amount}`
      if (key === 'payment.admin.subscriptionCnyPayPreviewWithFee') return `fee ${params?.feeRate} ${params?.total}`
      return key
    },
  }),
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
  }),
}))

vi.mock('@/api/admin/payment', () => ({
  adminPaymentAPI: {
    createPlan: vi.fn(),
    updatePlan: vi.fn(),
  },
}))

const BaseDialogStub = defineComponent({
  name: 'BaseDialog',
  props: {
    show: Boolean,
    title: String,
    width: String,
  },
  template: '<div v-if="show"><slot /><slot name="footer" /></div>',
})

const SelectStub = defineComponent({
  name: 'SelectStub',
  props: {
    modelValue: [String, Number],
    options: {
      type: Array,
      default: () => [],
    },
    placeholder: String,
    disabled: Boolean,
  },
  emits: ['update:modelValue'],
  setup(_props, { emit }) {
    const onChange = (event: Event) => {
      const value = (event.target as HTMLSelectElement).value
      if (value === '') {
        emit('update:modelValue', null)
        return
      }
      // group_id is numeric; validity and reset-card units are strings.
      emit('update:modelValue', Number.isNaN(Number(value)) ? value : Number(value))
    }
    return { onChange }
  },
  template: `
    <select
      v-bind="$attrs"
      :value="modelValue ?? ''"
      :disabled="disabled"
      @change="onChange"
    >
      <option value="">{{ placeholder }}</option>
      <option
        v-for="option in options"
        :key="option.value"
        :value="option.value"
        :disabled="option.disabled"
        :data-platform="option.platform"
      >
        {{ option.label }}
      </option>
    </select>
  `,
})

const groupFixture = (overrides: Partial<AdminGroup>): AdminGroup => ({
  id: 1,
  name: 'OpenAI',
  description: null,
  platform: 'openai',
  rate_multiplier: 1,
  rpm_limit: 0,
  is_exclusive: false,
  status: 'active',
  subscription_type: 'subscription',
  daily_limit_usd: null,
  weekly_limit_usd: null,
  monthly_limit_usd: null,
  allow_image_generation: false,
  image_rate_independent: false,
  image_rate_multiplier: 1,
  image_price_1k: null,
  image_price_2k: null,
  image_price_4k: null,
  image_price_8k: null,
  peak_rate_enabled: false,
  peak_start: '',
  peak_end: '',
  peak_rate_multiplier: 1,
  claude_code_only: false,
  fallback_group_id: null,
  fallback_group_id_on_invalid_request: null,
  allow_messages_dispatch: false,
  require_oauth_only: false,
  require_privacy_set: false,
  created_at: '2026-07-01T00:00:00Z',
  updated_at: '2026-07-01T00:00:00Z',
  model_routing: null,
  model_routing_enabled: false,
  mcp_xml_inject: false,
  sort_order: 0,
  ...overrides,
})

function mountDialog({
  groups = [],
  paymentConfig = null,
}: {
  groups?: AdminGroup[]
  paymentConfig?: Record<string, unknown> | null
} = {}) {
  return mount(PlanEditDialog, {
    props: {
      show: true,
      plan: null,
      groups,
      paymentConfig,
    },
    global: {
      stubs: {
        BaseDialog: BaseDialogStub,
        Select: SelectStub,
        Icon: true,
        GroupBadge: true,
      },
    },
  })
}

describe('PlanEditDialog', () => {
  it('shows CNY channel charge using the configured subscription rate and fee', async () => {
    const wrapper = mountDialog({
      paymentConfig: {
        subscription_usd_to_cny_rate: 7.15,
        recharge_fee_rate: 2.5,
      },
    })

    await wrapper.find('input[type="number"]').setValue('9.99')

    expect(wrapper.text()).toContain('preview')
    expect(wrapper.text()).toContain('¥71.43')
    expect(wrapper.text()).toContain('fee 2.5')
    expect(wrapper.text()).toContain('¥73.22')
  })

  it('hides the preview when the subscription rate is not configured', async () => {
    const wrapper = mountDialog({
      paymentConfig: {
        subscription_usd_to_cny_rate: 0,
        recharge_fee_rate: 2.5,
      },
    })

    await wrapper.find('input[type="number"]').setValue('9.99')

    expect(wrapper.text()).not.toContain('preview')
    expect(wrapper.text()).not.toContain('¥71.43')
  })

  // Reset card validity is a count plus a unit, mirroring the plan's own
  // validity pair. The server bounds the resolved duration, so the input's
  // ceiling has to move with the unit or the form accepts values the API
  // rejects.
  it('sends the reset card validity unit and bounds the count by it', async () => {
    const wrapper = mountDialog({ groups: [groupFixture({ id: 1 })] })
    const numberInput = (label: string) =>
      wrapper.findAll('input[type="number"]').find(
        (node) => node.element.parentElement?.textContent?.includes(label),
      )

    await wrapper.get('[data-testid="reset-card-count"]').setValue('2')

    const expiry = numberInput('payment.admin.resetCardExpiryDays')!
    expect(expiry.attributes('max')).toBe('3650')

    const unitSelect = wrapper.get('[data-testid="reset-card-expiry-unit"]')
    await unitSelect.setValue('month')
    expect(numberInput('payment.admin.resetCardExpiryDays')!.attributes('max')).toBe('121')

    await unitSelect.setValue('week')
    expect(numberInput('payment.admin.resetCardExpiryDays')!.attributes('max')).toBe('521')
  })

  it('disables the reset card period until reset cards are granted', () => {
    const wrapper = mountDialog({ groups: [groupFixture({ id: 1 })] })
    const expiry = wrapper.findAll('input[type="number"]').find(
      (node) => node.element.parentElement?.textContent?.includes('payment.admin.resetCardExpiryDays'),
    )

    expect(expiry!.attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-testid="reset-card-delivery-mode"]').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('payment.admin.resetCardCountImmediate')
    expect(wrapper.text()).not.toContain('payment.admin.monthlyResetCardsEnableRequired')
  })

  it('offers monthly delivery directly for a calendar-month plan', async () => {
    const wrapper = mountDialog({ groups: [groupFixture({ id: 1 })] })
    await wrapper.get('[data-testid="plan-validity-days"]').setValue('1')
    await wrapper.get('[data-testid="plan-validity-unit"]').setValue('months')
    await wrapper.get('[data-testid="reset-card-count"]').setValue('2')
    const monthly = wrapper.get('[data-testid="reset-card-delivery-mode"] option[value="monthly"]')

    expect((monthly.element as HTMLOptionElement).disabled).toBe(false)
    expect(wrapper.text()).not.toContain('payment.admin.monthlyResetCardsEnableRequired')
  })

  it('derives the monthly issue count from a calendar term and sends the frozen commitment', async () => {
    vi.mocked(adminPaymentAPI.createPlan).mockClear()
    const wrapper = mountDialog({ groups: [groupFixture({ id: 1 })] })

    await wrapper.get('[data-testid="plan-group"]').setValue('1')
    await wrapper.get('[data-testid="plan-price"]').setValue('9.99')
    await wrapper.get('[data-testid="plan-validity-days"]').setValue('2')
    await wrapper.get('[data-testid="plan-validity-unit"]').setValue('quarters')
    await wrapper.get('[data-testid="reset-card-count"]').setValue('3')
    await wrapper.get('[data-testid="reset-card-delivery-mode"]').setValue('monthly')

    const periods = wrapper.get('[data-testid="reset-card-issue-count"]')
    expect((periods.element as HTMLInputElement).value).toBe('6')
    expect(periods.attributes('readonly')).toBeDefined()
    expect(wrapper.text()).toContain('payment.admin.resetCardCountPerPeriod')
    expect(wrapper.text()).toContain('payment.admin.monthlyResetCardValidityHint')

    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(adminPaymentAPI.createPlan).toHaveBeenLastCalledWith(expect.objectContaining({
      entitlements: expect.objectContaining({
        reset_card_count: 3,
        reset_card_delivery_mode: 'monthly',
      }),
    }))
    const payload = vi.mocked(adminPaymentAPI.createPlan).mock.calls.at(-1)![0]
    expect(payload.entitlements).not.toHaveProperty('reset_card_issue_count')
  })

  it('allows composite subscription groups for payment plans', () => {
    const wrapper = mountDialog({
      groups: [
        groupFixture({
          id: 10,
          name: 'OpenAI + Claude + Gemini + Grok',
          platform: 'composite',
          rate_multiplier: 1.2,
          subscription_type: 'subscription',
        }),
        groupFixture({
          id: 11,
          name: 'Standard OpenAI',
          platform: 'openai',
          subscription_type: 'standard',
        }),
      ],
    })

    const options = wrapper.findAll('option').map(option => option.text())

    expect(options).toContain('OpenAI + Claude + Gemini + Grok — composite (1.2x)')
    expect(options).not.toContain('Standard OpenAI — openai (1x)')
  })

  it('only offers active subscription groups for new plans', () => {
    const wrapper = mountDialog({
      groups: [
        groupFixture({ id: 20, name: 'Active subscription', status: 'active' }),
        groupFixture({ id: 21, name: 'Inactive subscription', status: 'inactive' }),
        groupFixture({ id: 22, name: 'Active standard', subscription_type: 'standard' }),
      ],
    })

    const options = wrapper.findAll('option').map(option => option.text())

    expect(options).toContain('Active subscription — openai (1x)')
    expect(options).not.toContain('Inactive subscription — openai (1x)')
    expect(options).not.toContain('Active standard — openai (1x)')
  })

  it('preserves, edits and clears the standalone reset-card price when saving a plan', async () => {
    const wrapper = mountDialog({ groups: [groupFixture({ id: 1 })] })
    await wrapper.setProps({ show: false, plan: {
      id: 9, group_id: 1, name: '5X Pro', description: 'Monthly', price: 550,
      currency: 'CNY', validity_days: 1, validity_unit: 'months', features: [],
      for_sale: true, sort_order: 0, entitlements: { reset_card_purchase_price: 180, concurrency: 5, purchase_rules: { visible_user_ids: [42], min_total_recharge: 1000 }, reset_card_title: 'GPT reset' },
    } as SubscriptionPlan })
    await wrapper.setProps({ show: true })
    const input = wrapper.findAll('input[type="number"]').find(node =>
      node.element.parentElement?.textContent?.includes('payment.admin.resetCardPurchasePrice'),
    )!
    expect((input.element as HTMLInputElement).value).toBe('180')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(adminPaymentAPI.updatePlan).toHaveBeenLastCalledWith(9, expect.objectContaining({
      entitlements: expect.objectContaining({ reset_card_purchase_price: 180, concurrency: 5 }),
    }))
    await input.setValue('175')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(adminPaymentAPI.updatePlan).toHaveBeenLastCalledWith(9, expect.objectContaining({
      entitlements: expect.objectContaining({ reset_card_purchase_price: 175 }),
    }))
    await input.setValue('')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    const payload = vi.mocked(adminPaymentAPI.updatePlan).mock.calls.at(-1)![1]
    expect(payload.entitlements).not.toHaveProperty('reset_card_purchase_price')
    expect(payload.entitlements?.concurrency).toBe(5)
    expect(payload.entitlements?.purchase_rules).toEqual({ visible_user_ids: [42], min_total_recharge: 1000 })
    expect(payload.entitlements?.reset_card_title).toBe('GPT reset')
    const saves = vi.mocked(adminPaymentAPI.updatePlan).mock.calls.length
    wrapper.findComponent(PurchaseRulesEditor).vm.$emit('validity', false)
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(vi.mocked(adminPaymentAPI.updatePlan).mock.calls.length).toBe(saves)
  })

  it('keeps an inactive subscription group visible while editing its existing plan', async () => {
    const wrapper = mount(PlanEditDialog, {
      props: {
        show: false,
        plan: {
          id: 99,
          group_id: 21,
          group_platform: 'openai',
          name: 'Legacy plan',
          description: 'Legacy',
          price: 10,
          features: [],
          validity_days: 30,
          validity_unit: 'days',
          for_sale: true,
          sort_order: 0,
        } as SubscriptionPlan,
        groups: [
          groupFixture({ id: 21, name: 'Inactive subscription', status: 'inactive' }),
        ],
      },
      global: {
        stubs: {
          BaseDialog: BaseDialogStub,
          Select: SelectStub,
          Icon: true,
          GroupBadge: true,
        },
      },
    })

    await wrapper.setProps({ show: true })
    await wrapper.vm.$nextTick()
    const options = wrapper.findAll('option').map(option => option.text())
    expect(options).toContain('Inactive subscription — openai (1x)')
  })
})

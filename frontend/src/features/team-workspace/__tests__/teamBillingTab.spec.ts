import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zhTeam from '@/i18n/locales/zh/fork/team'
import TeamBillingTab from '../components/TeamBillingTab.vue'
import type { Team, TeamMember, TeamWallet } from '@/types/team'

const {
  paymentAPIMock,
  teamAPIMock,
  appStoreMock,
  authStoreMock,
} = vi.hoisted(() => ({
  paymentAPIMock: {
    getCheckoutInfo: vi.fn(),
    resumeOrder: vi.fn(),
    verifyOrder: vi.fn(),
    createInvoiceRequest: vi.fn(),
  },
  teamAPIMock: {
    listRechargeOrders: vi.fn(),
    listWalletLedger: vi.fn(),
    createRechargeOrder: vi.fn(),
    transferIn: vi.fn(),
  },
  appStoreMock: {
    showError: vi.fn(),
    showSuccess: vi.fn(),
  },
  authStoreMock: {
    user: { id: 10, balance: 123.456 } as { id: number; balance: number },
    refreshUser: vi.fn(),
  },
}))

vi.mock('@/api/payment', () => ({
  paymentAPI: paymentAPIMock,
}))

vi.mock('@/api/team', () => ({
  teamAPI: teamAPIMock,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStoreMock,
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => authStoreMock,
}))

const sampleTeam: Team = {
  id: 7,
  slug: 'alpha',
  name: '星海研发',
  description: '',
  owner_user_id: 10,
  status: 'active',
  role: 'owner',
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
}

const sampleWallet: TeamWallet = {
  team_id: 7,
  principal_user_id: 99,
  balance: 200,
  frozen_balance: 0,
  wallet_available_paid: 180,
  wallet_frozen_paid: 0,
}

function createTestI18n() {
  return createI18n({
    legacy: false,
    locale: 'zh',
    messages: {
      zh: {
        team: zhTeam,
        payment: {
          paymentMethod: '支付方式',
          fee: '手续费',
          recommended: '推荐',
          creditedBalance: '到账额度',
          notAvailable: '暂未开启在线支付',
          methods: {
            alipay: '支付宝',
            wxpay: '微信支付',
            stripe: 'Stripe',
            airwallex: 'Airwallex',
          },
          status: {
            pending: '待支付',
            completed: '已完成',
          },
        },
      },
    },
  })
}

function mountBillingTab() {
  return mount(TeamBillingTab, {
    props: {
      team: sampleTeam,
      wallet: sampleWallet,
      writesEnabled: true,
    },
    global: {
      plugins: [createTestI18n()],
      stubs: {
        TeamSubscriptionSection: true,
        InvoiceRequestDialog: true,
        InvoiceStatusBadge: true,
        BaseDialog: {
          props: ['show', 'title'],
          template: '<div v-if="show" data-test="base-dialog"><h3>{{ title }}</h3><slot /><slot name="footer" /></div>',
        },
        PaymentStatusPanel: {
          props: ['orderId', 'qrCode', 'paymentType', 'outTradeNo'],
          emits: ['done', 'success', 'settled'],
          template:
            '<div data-test="stub-payment-status-panel" :data-order-id="orderId" :data-qr="qrCode" :data-method="paymentType">{{ outTradeNo }}</div>',
        },
      },
    },
  })
}

describe('TeamBillingTab unified recharge & personal balance transfer', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    authStoreMock.user = { id: 10, balance: 123.456 }
    authStoreMock.refreshUser.mockResolvedValue(undefined)
    teamAPIMock.listRechargeOrders.mockResolvedValue([])
    teamAPIMock.listWalletLedger.mockResolvedValue([])
    paymentAPIMock.getCheckoutInfo.mockResolvedValue({
      data: {
        methods: {
          alipay_direct: {
            currency: 'CNY',
            display_name: '支付宝',
            daily_limit: 0,
            daily_used: 0,
            daily_remaining: 0,
            single_min: 1,
            single_max: 5000,
            fee_rate: 0,
            available: true,
          },
          wxpay_direct: {
            currency: 'CNY',
            display_name: '微信支付',
            daily_limit: 0,
            daily_used: 0,
            daily_remaining: 0,
            single_min: 1,
            single_max: 5000,
            fee_rate: 0,
            available: true,
          },
        },
        global_min: 1,
        global_max: 5000,
        plans: [],
        balance_disabled: false,
        balance_recharge_multiplier: 1,
        subscription_usd_to_cny_rate: 0,
        recharge_fee_rate: 0,
        recharge_mode: 'fixed',
        recharge_options: [
          { amount: 100, label: '标准档', balance_bonus: 10, sort_order: 1, enabled: true, recommended: true },
          {
            amount: 50,
            label: '个人私享档',
            balance_bonus: 20,
            sort_order: 2,
            enabled: true,
            purchase_rules: { visible_user_ids: [10] },
          },
        ],
        help_text: '',
        help_image_url: '',
        stripe_publishable_key: '',
        alipay_force_qrcode: true,
      },
    })
  })

  it('shows ledger actors from the entry, member directory, user ID or no actor', async () => {
    teamAPIMock.listWalletLedger.mockResolvedValueOnce([
      { actor_user_id: 10, actor_username: '操作人', actor_email: 'actor@example.org' },
      { actor_user_id: 10, actor_username: '', actor_email: 'actor@example.org' },
      { actor_user_id: 10 },
      { actor_user_id: 11 },
      { actor_user_id: 12 },
      { actor_user_id: null },
    ].map((actor, id) => ({
      ...actor, id, entry_type: 'usage_debit', amount: -1, balance_before: 2, balance_after: 1,
      created_at: '2026-12-24T00:00:00Z', source: 'team_wallet_ledger',
    })))
    const wrapper = mountBillingTab()
    await wrapper.setProps({ members: [
      { user_id: 10, username: '当前成员', email: 'first@example.org' },
      { user_id: 11, username: '', email: 'second@example.org' },
    ] as TeamMember[] })
    await flushPromises()
    const table = wrapper.findAll('table').find(table => table.text().includes('成员 / 操作人'))!
    expect(table.findAll('tbody tr').map(row => row.findAll('td')[2].text())).toEqual([
      '操作人', 'actor@example.org', '当前成员', 'second@example.org', '#12', '—',
    ])
  })

  it('uses shared PaymentMethodSelector, filters private tiers, sends canonical /payment/result return_url, and opens PaymentStatusPanel', async () => {
    teamAPIMock.createRechargeOrder.mockResolvedValueOnce({
      order_id: 88,
      out_trade_no: 'SUB2-TEAM-88',
      amount: 110,
      pay_amount: 100,
      fee_rate: 0,
      payment_type: 'alipay',
      currency: 'CNY',
      qr_code: 'https://qr.alipay.com/bax123456',
      expires_at: new Date(Date.now() + 10 * 60 * 1000).toISOString(),
      status: 'PENDING',
    })

    const wrapper = mountBillingTab()
    await flushPromises()

    await wrapper.find('[data-test="team-open-recharge-btn"]').trigger('click')
    await flushPromises()

    // Uses PaymentMethodSelector grid instead of native <select>
    expect(wrapper.find('[data-testid="payment-method-grid"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="base-dialog"] select').exists()).toBe(false)

    // Private VisibleUserIDs tier (50) is excluded; public tier (100) is visible
    expect(wrapper.find('[data-test="team-recharge-tier-100"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="team-recharge-tier-50"]').exists()).toBe(false)

    // Submit order
    await wrapper.find('[data-test="team-recharge-submit-btn"]').trigger('click')
    await flushPromises()

    expect(teamAPIMock.createRechargeOrder).toHaveBeenCalledTimes(1)
    const [teamId, payload] = teamAPIMock.createRechargeOrder.mock.calls[0]
    expect(teamId).toBe(7)
    expect(payload).toMatchObject({
      amount: 100,
      payment_type: 'alipay',
      payment_source: 'hosted_redirect',
      return_url: `${window.location.origin}/payment/result`,
      is_mobile: false,
    })

    // Transitions directly to shared PaymentStatusPanel
    const panel = wrapper.find('[data-test="team-recharge-status-panel"]')
    expect(panel.exists()).toBe(true)
    expect(panel.attributes('data-order-id')).toBe('88')
    expect(panel.attributes('data-qr')).toBe('https://qr.alipay.com/bax123456')
  })

  it('recovers existing pending team order into PaymentStatusPanel on TOO_MANY_PENDING', async () => {
    teamAPIMock.createRechargeOrder.mockRejectedValueOnce({
      reason: 'TOO_MANY_PENDING',
      metadata: { order_id: '77' },
      message: 'pending order exists',
    })
    paymentAPIMock.resumeOrder.mockResolvedValueOnce({
      data: {
        order_id: 77,
        out_trade_no: 'SUB2-TEAM-77',
        amount: 110,
        pay_amount: 100,
        payment_type: 'alipay',
        currency: 'CNY',
        qr_code: 'https://qr.alipay.com/bax777',
        expires_at: new Date(Date.now() + 10 * 60 * 1000).toISOString(),
        status: 'PENDING',
      },
    })

    const wrapper = mountBillingTab()
    await flushPromises()

    await wrapper.find('[data-test="team-open-recharge-btn"]').trigger('click')
    await flushPromises()
    await wrapper.find('[data-test="team-recharge-submit-btn"]').trigger('click')
    await flushPromises()

    expect(paymentAPIMock.resumeOrder).toHaveBeenCalledWith(77)
    const panel = wrapper.find('[data-test="team-recharge-status-panel"]')
    expect(panel.exists()).toBe(true)
    expect(panel.attributes('data-order-id')).toBe('77')
    expect(wrapper.text()).toContain('检测到一笔未完成的团队直充订单')
  })

  it('shows current personal balance in transfer modal, supports transfer-all, and blocks over-balance transfers', async () => {
    teamAPIMock.transferIn.mockResolvedValueOnce({ id: 1, amount: 123.45 })

    const wrapper = mountBillingTab()
    await flushPromises()

    await wrapper.find('[data-test="team-open-transfer-btn"]').trigger('click')
    await flushPromises()

    expect(authStoreMock.refreshUser).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-test="transfer-personal-balance-value"]').text()).toContain('123.456')

    // Over-balance input shows warning and disables submit
    const amountInput = wrapper.find('[data-test="transfer-amount-input"]')
    await amountInput.setValue('200')
    expect(wrapper.find('[data-test="transfer-insufficient-hint"]').exists()).toBe(true)
    expect((wrapper.find('[data-test="transfer-submit-btn"]').element as HTMLButtonElement).disabled).toBe(true)

    // Transfer all fills safe floored 2-decimal balance
    await wrapper.find('[data-test="transfer-fill-all-btn"]').trigger('click')
    expect((amountInput.element as HTMLInputElement).value).toBe('123.45')
    expect(wrapper.find('[data-test="transfer-insufficient-hint"]').exists()).toBe(false)

    // Acknowledge and submit
    await wrapper.find('input[type="checkbox"]').setValue(true)
    await wrapper.find('#team-transfer-form').trigger('submit')
    await flushPromises()

    expect(teamAPIMock.transferIn).toHaveBeenCalledWith(
      7,
      { amount: 123.45, acknowledge_non_refundable: true },
      expect.stringMatching(/^team-transfer-/)
    )
    expect(authStoreMock.refreshUser).toHaveBeenCalledTimes(2)
  })
})

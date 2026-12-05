import { reactive } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import type { ShopDaypassCard, ShopOrderDetail, ShopProduct } from '@/types/shop'
import ShopView from '../ShopView.vue'
import ShopOrderView from '../ShopOrderView.vue'
import AdminShopOrderView from '../AdminShopOrderView.vue'
import ShopDelivery from '@/components/shop/ShopDelivery.vue'
import ShopMarkdown from '@/components/shop/ShopMarkdown.vue'
import ShopProductEditor from '@/components/shop/ShopProductEditor.vue'
import ShopProductView from '../ShopProductView.vue'
import ShopGuideContent from '@/components/shop/ShopGuideContent.vue'
import ShopOrderSummary from '@/components/shop/ShopOrderSummary.vue'
import { isManualShopPaymentConfirmed } from '@/components/payment/manualShopPayment'
const api = vi.hoisted(() => ({ products: vi.fn(), product: vi.fn(), daypassCards: vi.fn(), createOrder: vi.fn(), order: vi.fn(), checkInput: vi.fn(), submitInput: vi.fn(), adminOrder: vi.fn(), action: vi.fn(), revealInput: vi.fn(), retryNotification: vi.fn() }))
const checkoutAPI = vi.hoisted(() => ({ getCheckoutInfo: vi.fn() }))
const route = reactive({ params: { id: '42' }, query: {} as { card?: string }, path: '/shop/help/chatgpt-plus-account' })
vi.mock('@/api/shop', () => ({ shopAPI: api }))
vi.mock('@/api/payment', () => ({ paymentAPI: checkoutAPI }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ contactInfo: '测试客服入口' }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isAdmin: true }) }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn() }) }))
const stepUpRun = vi.hoisted(() => vi.fn((fn: () => Promise<unknown>) => fn()))
vi.mock('@/composables/useStepUp', () => ({ useStepUp: () => ({ run: stepUpRun, onCancel: vi.fn() }), isStepUpCancelled: () => false }))
const product: ShopProduct = { id: 1, name: '测试商品', category: 'Gemini', summary: '', description: '', price: 12, currency: 'CNY', duration_value: 1, duration_unit: 'month', fulfillment_mode: 'session_topup', input_format: 'session_json', input_url: '', input_instructions: '', guide_key: '', enabled: true, sort_order: 0, revision: 1, created_at: '', updated_at: '' }
const order = (): ShopOrderDetail => ({ order_id: 42, out_trade_no: 'shop-test-42', product, user_id: 8, pay_amount: 12, currency: 'CNY', payment_status: 'PAID', fulfillment_status: 'WAITING_INPUT', revision: 3, input_revision: 0, input_account: '', created_at: '2026-11-04T12:00:00Z', status_note: '', email_status: 'NOT_SENT', admin_notification_status: 'SENT', can_submit: true, can_start: false, can_complete: false, can_reveal_input: false })
const global = { stubs: { AppLayout: { template: '<main><slot /></main>' }, RouterLink: { template: '<a><slot /></a>' }, ShopOrderSummary: true, TotpStepUpDialog: true, BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } } }
enableAutoUnmount(afterEach)
beforeEach(() => { route.params.id = '42'; route.query = {}; vi.clearAllMocks(); localStorage.clear(); route.path = '/shop/help/chatgpt-plus-account'; checkoutAPI.getCheckoutInfo.mockResolvedValue({ data: { methods: {} } }); api.order.mockResolvedValue({ data: order() }); api.adminOrder.mockResolvedValue({ data: order() }); api.checkInput.mockResolvedValue({ data: { account: 'target@example.com', plan_type: 'free', expires_at: '2099-01-01T00:00:00Z', warnings: [] } }) })
describe('automatic day-pass surfaces', () => {
  const daypass = { ...product, name: 'DeepSeek API 不限量订阅卡', price: 6, duration_unit: 'day' as const, fulfillment_mode: 'account_delivery' as const, guide_key: 'deepseek-daypass' as const, automatic_fulfillment: true }
  const now = 1794652800
  const expiredCards: ShopDaypassCard[] = [
    { card_id: 19, key_suffix: '9B6d', last_duration_days: 7, expires_at: now - 3600, status: 'expired' },
    { card_id: 17, key_suffix: '3Jkp', last_duration_days: 1, expires_at: now - 86400, status: 'expired' }
  ]
  function multicardProduct() {
    api.product.mockResolvedValue({ data: { ...daypass, daypass_cards: true, concurrency_options: [{ concurrency: 2, price: 6, weekly_price: 30 }] } })
    checkoutAPI.getCheckoutInfo.mockResolvedValue({ data: { methods: { alipay: { currency: 'CNY', available: true } } } })
  }
  it('requires one explicit expired card, keeps the choice, and sends a different binding for an additional card', async () => {
    multicardProduct()
    api.daypassCards.mockResolvedValue({ data: { server_time: now, cards: expiredCards } })
    api.createOrder.mockRejectedValue(new Error('lost response'))
    const wrapper = mount(ShopProductView, { global })
    await flushPromises()
    const pay = () => wrapper.findAll('button').find(button => button.text() === '确认并付款')!
    expect(pay().attributes('disabled')).toBeDefined()
    expect(wrapper.findAll('input[name="daypass-card"]')).toHaveLength(2)
    expect(wrapper.text()).toContain('这些卡已过期')
    expect(wrapper.findAll('time')).toHaveLength(2)
    await wrapper.get('input[name="daypass-card"][value="17"]').setValue()
    await wrapper.get('input[name="duration-days"][value="7"]').setValue()
    await wrapper.get('input[name="daypass-mode"][value="new"]').setValue()
    expect(wrapper.find('input[name="daypass-card"]').exists()).toBe(false)
    await pay().trigger('click')
    await flushPromises()
    expect(api.createOrder.mock.calls[0][0]).toMatchObject({ duration_days: 7, daypass: { action: 'new' } })
    expect(api.createOrder.mock.calls[0][0].daypass).not.toHaveProperty('card_id')
    await wrapper.get('input[name="daypass-mode"][value="renew"]').setValue()
    expect((wrapper.get('input[name="daypass-card"][value="17"]').element as HTMLInputElement).checked).toBe(true)
    expect(wrapper.text()).toContain('卡 17 · 尾号 3Jkp')
    expect(wrapper.text()).toContain('付款后 7 天')
    await pay().trigger('click')
    await flushPromises()
    expect(api.createOrder.mock.calls[1][0]).toMatchObject({ duration_days: 7, daypass: { action: 'renew', card_id: 17 } })
    expect(api.createOrder.mock.calls[1][1]).not.toBe(api.createOrder.mock.calls[0][1])
    await wrapper.get('input[name="daypass-mode"][value="new"]').setValue()
    await pay().trigger('click')
    await flushPromises()
    expect(api.createOrder.mock.calls[2][1]).toBe(api.createOrder.mock.calls[0][1])
  })
  it('blocks checkout while inventory is unavailable and selects only the linked card after retry', async () => {
    multicardProduct()
    route.query = { card: '17' }
    api.daypassCards.mockRejectedValueOnce(new Error('unavailable')).mockResolvedValueOnce({ data: { server_time: now, cards: expiredCards } })
    const wrapper = mount(ShopProductView, { global })
    await flushPromises()
    const pay = () => wrapper.findAll('button').find(button => button.text() === '确认并付款')!
    expect(pay().attributes('disabled')).toBeDefined()
    await wrapper.findAll('button').find(button => button.text() === '重新读取')!.trigger('click')
    await flushPromises()
    expect((wrapper.get('input[name="daypass-card"][value="17"]').element as HTMLInputElement).checked).toBe(true)
    expect(pay().attributes('disabled')).toBeUndefined()
    api.daypassCards.mockResolvedValueOnce({ data: { server_time: now, cards: [expiredCards[0]] } })
    route.query = { card: '99' }
    await flushPromises()
    expect(pay().attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('这张卡已无法续费')
  })
  it('keeps the daypass card selector and order summary structure stable across loading, loaded, and mode switches', async () => {
    multicardProduct()
    let releaseCards!: (result: { data: { server_time: number; cards: ShopDaypassCard[] } }) => void
    api.daypassCards.mockImplementationOnce(() => new Promise(resolve => { releaseCards = resolve }))
    const wrapper = mount(ShopProductView, { global })
    await flushPromises()

    const selectorEl = wrapper.get('[data-testid="daypass-card-selector"]').element
    const slotEl = wrapper.get('[data-testid="daypass-card-slot"]').element
    const estimateEl = wrapper.get('[data-testid="daypass-order-estimate"]').element
    expect(slotEl.getAttribute('aria-busy')).toBe('true')
    expect(wrapper.findAll('.card-choice--skeleton')).toHaveLength(2)
    expect(wrapper.get('[role="status"]').text()).toContain('正在读取你的卡')
    expect(estimateEl.textContent).toContain('预计生效')
    expect(estimateEl.textContent).toContain('预计到期')
    const modeInputs = wrapper.findAll('input[name="daypass-mode"]').map(input => input.element as HTMLInputElement)
    expect(modeInputs).toHaveLength(2)
    expect(modeInputs.every(input => input.disabled && !input.checked)).toBe(true)

    releaseCards({ data: { server_time: now, cards: expiredCards } })
    await flushPromises()

    expect(wrapper.get('[data-testid="daypass-card-selector"]').element).toBe(selectorEl)
    expect(wrapper.get('[data-testid="daypass-card-slot"]').element).toBe(slotEl)
    expect(wrapper.get('[data-testid="daypass-order-estimate"]').element).toBe(estimateEl)
    expect(slotEl.getAttribute('aria-busy')).toBeNull()
    expect(wrapper.findAll('input[name="daypass-card"]')).toHaveLength(2)
    expect((wrapper.get('input[name="daypass-mode"][value="renew"]').element as HTMLInputElement).checked).toBe(true)
    expect(estimateEl.textContent).toContain('预计生效')
    expect(estimateEl.textContent).toContain('预计到期')

    await wrapper.get('input[name="daypass-mode"][value="new"]').setValue()
    expect(wrapper.get('[data-testid="daypass-card-slot"]').element).toBe(slotEl)
    expect(wrapper.find('input[name="daypass-card"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('本次将发放独立新 Key')

    await wrapper.get('input[name="daypass-mode"][value="renew"]').setValue()
    expect(wrapper.get('[data-testid="daypass-card-slot"]').element).toBe(slotEl)
    expect(wrapper.findAll('input[name="daypass-card"]')).toHaveLength(2)
  })
  it('keeps the same card slot structure for empty inventory, single card, and error retry', async () => {
    multicardProduct()
    api.daypassCards.mockResolvedValueOnce({ data: { server_time: now, cards: [] } })
    const wrapper = mount(ShopProductView, { global })
    await flushPromises()

    const slotEl = wrapper.get('[data-testid="daypass-card-slot"]').element
    expect((wrapper.get('input[name="daypass-mode"][value="renew"]').element as HTMLInputElement).disabled).toBe(true)
    expect((wrapper.get('input[name="daypass-mode"][value="new"]').element as HTMLInputElement).checked).toBe(true)
    expect(wrapper.text()).toContain('没有可续费的卡。另购会发放新 Key。')

    api.daypassCards.mockResolvedValueOnce({ data: { server_time: now, cards: [expiredCards[0]] } })
    route.params.id = '43'
    await flushPromises()
    expect(wrapper.find('[data-testid="daypass-card-slot"]').exists()).toBe(true)
    expect((wrapper.get('input[name="daypass-card"][value="19"]').element as HTMLInputElement).checked).toBe(true)
    expect(wrapper.text()).toContain('另购一张卡')

    api.daypassCards.mockRejectedValueOnce(new Error('network')).mockResolvedValueOnce({ data: { server_time: now, cards: expiredCards } })
    route.params.id = '44'
    await flushPromises()
    const retrySlotEl = wrapper.get('[data-testid="daypass-card-slot"]').element
    const retryBtn = wrapper.findAll('button').find(button => button.text() === '重新读取')!
    expect((retryBtn.element as HTMLButtonElement).disabled).toBe(false)
    expect(retryBtn.element.closest('fieldset')?.disabled).toBe(false)
    await retryBtn.trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="daypass-card-slot"]').element).toBe(retrySlotEl)
    expect(wrapper.findAll('input[name="daypass-card"]')).toHaveLength(2)
    expect(slotEl).not.toBeNull()
  })
  it('prices configured attributes and submits the SKU identity without client amounts', async () => {
    const skus = [
      { id: 'day-2', attributes: { 周期: '日卡', 并发: '2 路' }, price: 9.9, duration_value: 1, duration_unit: 'day' as const, concurrency: 2, enabled: true },
      { id: 'week-3', attributes: { 周期: '周卡', 并发: '3 路' }, price: 49.9, duration_value: 7, duration_unit: 'day' as const, concurrency: 3, enabled: true },
      { id: 'disabled', attributes: { 周期: '月卡', 并发: '3 路' }, price: 99, duration_value: 30, duration_unit: 'day' as const, concurrency: 3, enabled: false },
    ]
    api.product.mockResolvedValue({ data: { ...daypass, skus, default_sku_id: 'day-2' } })
    checkoutAPI.getCheckoutInfo.mockResolvedValue({ data: { methods: { alipay: { currency: 'CNY', available: true } } } })
    api.createOrder.mockRejectedValue(new Error('lost response'))
    const wrapper = mount(ShopProductView, { global })
    await flushPromises()
    expect(wrapper.get('[aria-live="polite"]').text()).toBe('¥9.90')
    expect(wrapper.find('input[value="月卡"]').exists()).toBe(false)
    await wrapper.get('input[name="sku-周期"][value="周卡"]').setValue()
    expect(wrapper.get('[aria-live="polite"]').text()).toBe('¥49.90')
    expect((wrapper.get('input[name="sku-并发"][value="3 路"]').element as HTMLInputElement).checked).toBe(true)
    await wrapper.findAll('button').find(button => button.text() === '购买')!.trigger('click')
    await flushPromises()
    expect(api.createOrder.mock.calls[0][0]).toEqual({ product_id: 1, product_revision: 1, payment_type: 'alipay', sku_id: 'week-3' })
  })
  it('rechecks payment method limits when the selected tier changes', async () => {
    api.product.mockResolvedValue({ data: { ...daypass, concurrency_options: [{ concurrency: 2, price: 6, weekly_price: 30 }, { concurrency: 3, price: 8, weekly_price: 40 }] } })
    checkoutAPI.getCheckoutInfo.mockResolvedValue({ data: { methods: { alipay: { currency: 'CNY', single_max: 6 }, wxpay: { currency: 'CNY', single_max: 10 } } } })
    const wrapper = mount(ShopProductView, { global })
    await flushPromises()
    expect(wrapper.find('input[name="payment-method"][value="alipay"]').exists()).toBe(true)
    await wrapper.get('input[name="concurrency"][value="3"]').setValue()
    expect(wrapper.find('input[name="payment-method"][value="alipay"]').exists()).toBe(false)
    expect((wrapper.get('input[name="payment-method"][value="wxpay"]').element as HTMLInputElement).checked).toBe(true)
    await wrapper.get('input[name="duration-days"][value="7"]').setValue()
    expect(wrapper.findAll('input[name="payment-method"]')).toHaveLength(0)
    expect(wrapper.text()).toContain('暂无可用支付方式')
  })
  it('selects server priced SKUs and keeps retries for different durations or tiers separate', async () => {
    checkoutAPI.getCheckoutInfo.mockResolvedValue({ data: { methods: { alipay: { currency: 'CNY', available: true } } } })
    api.product.mockResolvedValue({ data: { ...daypass, concurrency: 2, concurrency_options: [{ concurrency: 2, price: 6, weekly_price: 30 }, { concurrency: 3, price: 8, weekly_price: 40 }] } })
    api.createOrder.mockRejectedValue(new Error('lost response'))
    const wrapper = mount(ShopProductView, { global })
    await flushPromises()
    const price = () => wrapper.get('[aria-live="polite"]').text()
    expect(price()).toBe('¥6.00')
    expect(wrapper.findAll('input[name="concurrency"]')).toHaveLength(2)
    const buy = () => wrapper.findAll('button').find(button => button.text().includes('购买'))!
    await buy().trigger('click')
    await flushPromises()
    expect(api.createOrder.mock.calls[0][0]).toMatchObject({ concurrency: 2 })
    const firstKey = api.createOrder.mock.calls[0][1]
    await buy().trigger('click')
    await flushPromises()
    expect(api.createOrder.mock.calls[1][1]).toBe(firstKey)
    await wrapper.get('input[name="concurrency"][value="3"]').setValue()
    expect(price()).toBe('¥8.00')
    expect(wrapper.text()).toContain('所选 3 并发')
    await buy().trigger('click')
    await flushPromises()
    expect(api.createOrder.mock.calls[2][0]).toMatchObject({ concurrency: 3 })
    expect(api.createOrder.mock.calls[2][0]).not.toHaveProperty('price')
    expect(api.createOrder.mock.calls[2][1]).not.toBe(firstKey)
    await wrapper.get('input[name="duration-days"][value="7"]').setValue()
    expect(price()).toBe('¥40.00')
    expect(wrapper.text()).toContain('有效期 7 天')
    await buy().trigger('click')
    await flushPromises()
    expect(api.createOrder.mock.calls[3][0]).toMatchObject({ concurrency: 3, duration_days: 7 })
    expect(api.createOrder.mock.calls[3][1]).not.toBe(api.createOrder.mock.calls[2][1])
    await buy().trigger('click')
    await flushPromises()
    expect(api.createOrder.mock.calls[4][1]).toBe(api.createOrder.mock.calls[3][1])
    await wrapper.get('input[name="concurrency"][value="2"]').setValue()
    expect(price()).toBe('¥30.00')
  })
  it('shows the renewal terms and key restrictions without the manual delivery estimate', async () => {
    api.product.mockResolvedValue({ data: daypass })
    const wrapper = mount(ShopProductView, { global })
    await flushPromises()
    expect(wrapper.text()).toContain('续费沿用所选卡的 Key')
    expect(wrapper.text()).toContain('未到期时续购，接在已有套餐之后')
    expect(wrapper.text()).toContain('默认 2 并发')
    expect(wrapper.text()).toContain('停止调用 15 分钟')
    expect(wrapper.find('input[name="duration-days"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('5分钟')
    expect(wrapper.text()).not.toContain('2小时操作')
  })
  it('refreshes automatic delivery into a buyer-only masked key with the API guide', async () => {
    api.order.mockResolvedValueOnce({ data: { ...order(), product: daypass, fulfillment_status: 'QUEUED', can_submit: false } })
    const wrapper = mount(ShopOrderView, { global })
    await flushPromises()
    expect(wrapper.text()).toContain('正在开通 DeepSeek 套餐')
    expect(wrapper.text()).toContain('本单生效时间')
    expect(wrapper.find('textarea').exists()).toBe(false)
    api.order.mockResolvedValueOnce({ data: { ...order(), product: daypass, fulfillment_status: 'COMPLETED', payment_status: 'COMPLETED', can_submit: false, delivery_content: 'API Key: sk-fictional-daypass' } })
    await wrapper.findAll('button').find(button => button.text() === '刷新状态')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('#usage-guide').text()).toContain('https://ds.turtleligpt.com:24443/v1')
    expect(wrapper.find('a[to^="/shop/help/"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('sk-fictional-daypass')
    expect(wrapper.text()).toContain('API Key 已交付')
    expect(wrapper.text()).not.toContain('账号已交付')
    expect(wrapper.text()).not.toContain('成品号使用指南')
    expect(api.submitInput).not.toHaveBeenCalled()
  })
  it('keeps price, duration and manual delivery independent of the selected guide', async () => {
    const wrapper = mount(ShopProductEditor, { props: { product: null, busy: false } })
    await wrapper.get('#product-name').setValue('人工商品')
    await wrapper.get('#guide-key').setValue('deepseek-daypass')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('save')?.[0]?.[0]).toMatchObject({ price: 0, duration_value: 1, duration_unit: 'month', fulfillment_mode: 'session_topup', guide_key: 'deepseek-daypass', enabled: false, payment_actions: [] })
  })
  it('renders working API guide anchors and the formal endpoint without account login steps', () => {
    const wrapper = mount(ShopGuideContent, { props: { guideKey: 'deepseek-daypass' } })
    const article = wrapper.get('article')
    expect(article.text()).toContain('https://ds.turtleligpt.com:24443/v1')
    expect(article.text()).toContain('deepseek-v4.1-flash')
    expect(article.text()).toContain('deepseek-v4-pro')
    expect(article.text()).toContain('北京时间（UTC+8）')
    expect(article.text()).not.toContain('outlook')
    for (const link of wrapper.findAll('a[href^="#"]')) {
      expect(article.element.contains(wrapper.get(link.attributes('href')).element)).toBe(true)
    }
    expect(article.findAll('img')).toHaveLength(0)
  })
})
describe('manual shop surfaces', () => {
  it('offers configured payment methods without an available field and submits the selected method', async () => {
    const limit = { currency: 'CNY', fee_rate: 0, daily_limit: 0, single_min: 0.1, single_max: 0.1 }
    checkoutAPI.getCheckoutInfo.mockResolvedValue({ data: { methods: { alipay: limit, wxpay: limit } } })
    api.product.mockResolvedValue({ data: { ...product, price: 0.1 } })
    api.createOrder.mockResolvedValue({ data: { order_id: 42, amount: 0.1, pay_amount: 0.1, payment_type: 'wxpay', expires_at: '2099-01-01T00:00:00Z' } })
    const wrapper = mount(ShopProductView, { global: { stubs: { ...global.stubs, PaymentStatusPanel: true } } })
    await flushPromises()
    expect(wrapper.text()).not.toContain('暂无可用支付方式')
    expect(wrapper.text()).toContain('支付宝')
    expect(wrapper.text()).toContain('微信')
    const wxpay = wrapper.findAll('input[type="radio"]').find(input => input.attributes('value') === 'wxpay')
    expect(wxpay).toBeDefined()
    await wxpay!.setValue(true)
    const buy = wrapper.findAll('button').find(button => button.text() === '购买')!
    expect(buy.attributes('disabled')).toBeUndefined()
    await buy.trigger('click')
    await flushPromises()
    expect(api.createOrder).toHaveBeenCalledWith({ product_id: product.id, product_revision: product.revision, payment_type: 'wxpay' }, expect.any(String))
    expect(wrapper.findComponent({ name: 'PaymentStatusPanel' }).exists()).toBe(true)
  })
  it('shows an order creation failure beside the purchase action', async () => {
    checkoutAPI.getCheckoutInfo.mockResolvedValue({ data: { methods: { alipay: { currency: 'CNY' } } } })
    api.product.mockResolvedValue({ data: product })
    api.createOrder.mockRejectedValueOnce(new Error('synthetic provider outage'))
    const wrapper = mount(ShopProductView, { global: { stubs: { ...global.stubs, PaymentStatusPanel: true } } })
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === '购买')!.trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(1)
    expect(wrapper.get('aside [role="alert"]').text()).toContain('未能创建订单')
    expect(wrapper.findAll('button').find(button => button.text() === '购买')!.attributes('disabled')).toBeUndefined()
  })
  it.each([
    { methods: {}, label: 'unconfigured' },
    { methods: { alipay: { available: false } }, label: 'explicitly disabled' },
    { methods: { alipay: { single_min: 12.01 } }, label: 'below the method minimum' },
    { methods: { alipay: { single_max: 11.99 } }, label: 'above the method maximum' },
    { methods: { alipay: { currency: 'USD' } }, label: 'a non-CNY method' },
    { methods: { stripe: { available: true } }, label: 'an unsupported method' },
  ])('keeps checkout closed for $label methods', async ({ methods }) => {
    checkoutAPI.getCheckoutInfo.mockResolvedValue({ data: { methods } })
    api.product.mockResolvedValue({ data: product })
    const wrapper = mount(ShopProductView, { global: { stubs: { ...global.stubs, PaymentStatusPanel: true } } })
    await flushPromises()
    expect(wrapper.text()).toContain('暂无可用支付方式')
    expect(wrapper.findAll('input[type="radio"]')).toHaveLength(0)
    expect(wrapper.findAll('button').find(button => button.text() === '购买')!.attributes('disabled')).toBeDefined()
    expect(api.createOrder).not.toHaveBeenCalled()
  })
  it('shows an actionable empty catalog without inventing products or prices', async () => {
    api.products.mockResolvedValue({ data: [] })
    const wrapper = mount(ShopView, { global })
    await flushPromises()
    expect(wrapper.text()).toContain('暂无上架商品')
    expect(wrapper.text()).toContain('配置商品')
    expect(wrapper.text()).not.toContain('¥')
    expect(wrapper.text()).not.toContain('5分钟')
  })
  it.each(['', '服务说明：5分钟-2小时操作完成，着急可联系客服。'])('shows the delivery time once in product details, including configured copy: %s', async description => {
    api.product.mockResolvedValue({ data: { ...product, description } })
    const wrapper = mount(ShopProductView, { global: { stubs: { ...global.stubs, PaymentStatusPanel: true } } })
    await flushPromises()
    expect(wrapper.text().match(/5分钟/g)).toHaveLength(1)
    expect(wrapper.text().match(/测试客服入口/g)).toHaveLength(1)
  })
  it('puts the full guide below delivered credentials without a separate guide link', async () => {
    api.order.mockResolvedValue({ data: { ...order(), product: { ...product, fulfillment_mode: 'account_delivery', guide_key: 'chatgpt-plus-account' }, fulfillment_status: 'COMPLETED', payment_status: 'COMPLETED', can_submit: false, delivery_content: '账号：fictional@example.invalid' } })
    const wrapper = mount(ShopOrderView, { global: { stubs: { ...global.stubs, ShopOrderSummary: false, OrderStatusBadge: true } } })
    await flushPromises()
    expect(wrapper.get('#usage-guide').findAll('img')).toHaveLength(13)
    expect(wrapper.find('a[to^="/shop/help/"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('查看使用教程')
    expect(wrapper.text()).not.toContain('5分钟')
    expect(wrapper.text().indexOf('账号已交付')).toBeLessThan(wrapper.text().indexOf('使用指南'))
    expect(wrapper.findComponent(ShopOrderSummary).exists()).toBe(true)
  })
  it('renders the HTML guide with all local illustrations, working section targets and only operational external sites', () => {
    const wrapper = mount(ShopGuideContent, { props: { guideKey: 'chatgpt-plus-account' } })
    const article = wrapper.get('article')
    expect(article.findAll('img')).toHaveLength(13)
    expect(article.findAll('img').every(img => /^\/shop\/help\/image-\d{2}\.jpg$/.test(img.attributes('src')))).toBe(true)
    for (const link of wrapper.findAll('a[href^="#"]')) {
      const target = wrapper.get(link.attributes('href'))
      expect(target.element === article.element || article.element.contains(target.element)).toBe(true)
    }
    const allowedHosts = new Set(['www.microsoft.com', 'outlook.live.com', 'chatgpt.com', '2fa.cn'])
    for (const link of article.findAll('a[href^="https://"]')) {
      expect(allowedHosts.has(new URL(link.attributes('href')).hostname)).toBe(true)
      expect(link.attributes('rel')).toContain('noopener')
    }
    expect(article.findAll('.guide-faq details')).toHaveLength(7)
    expect(article.findAll('.guide-methods details')).toHaveLength(2)
    expect(wrapper.html()).not.toMatch(/gptibo|ovooo|\.md\?raw/i)
  })
  it('automatically previews pasted Session locally while retaining the server check', async () => {
    const payload = btoa(JSON.stringify({ exp: 4070908800, 'https://api.openai.com/auth': { chatgpt_plan_type: 'plus' } })).replace(/=+$/, '')
    const content = ` ${JSON.stringify({ user: { name: '本地测试用户', email: 'local@example.invalid' }, account: { planType: 'plus' }, accessToken: `eyJhbGciOiJSUzI1NiJ9.${payload}.c3ludGhldGlj`, expires: '2099-01-01T00:00:00Z' })}\n`
    const wrapper = mount(ShopOrderView, { global })
    await flushPromises()
    await wrapper.get('textarea').setValue(content)
    expect(wrapper.text()).not.toContain('本地初步识别')
    expect(wrapper.text()).toContain('本地测试用户')
    expect(wrapper.text()).toContain('local@example.invalid')
    expect(wrapper.text()).toContain('ChatGPT Plus')
    expect(api.checkInput).not.toHaveBeenCalled()
    expect(api.submitInput).not.toHaveBeenCalled()
    expect(JSON.stringify(localStorage)).not.toContain('local@example.invalid')
    await wrapper.get('textarea').setValue('')
    expect(wrapper.text()).not.toContain('target@example.com')
    expect(wrapper.text()).not.toContain('local@example.invalid')
    expect(wrapper.text()).not.toContain('本地测试用户')
  })
  it('refreshes the buyer order to show manual fulfillment progress without a page reload', async () => {
    api.order.mockResolvedValueOnce({ data: { ...order(), fulfillment_status: 'PROCESSING', can_submit: false } })
    const wrapper = mount(ShopOrderView, { global })
    await flushPromises()
    expect(wrapper.text()).toContain('订单正在人工处理')
    api.order.mockResolvedValueOnce({ data: { ...order(), fulfillment_status: 'COMPLETED', payment_status: 'COMPLETED', can_submit: false } })
    await wrapper.findAll('button').find(button => button.text() === '刷新状态')!.trigger('click')
    await flushPromises()
    expect(api.order).toHaveBeenLastCalledWith(42)
    expect(wrapper.text()).toContain('订单已完成')
    expect(wrapper.text()).not.toContain('订单正在人工处理')
    expect(api.submitInput).not.toHaveBeenCalled()
  })
  it('submits exact session bytes with the current revision then clears the editor', async () => {
    const content = ' {"accessToken":"fictional-session-canary"}\n'
    api.submitInput.mockResolvedValue({ data: { ...order(), fulfillment_status: 'QUEUED', revision: 4 } })
    const wrapper = mount(ShopOrderView, { global })
    await flushPromises()
    await wrapper.get('textarea').setValue(content)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.checkInput).toHaveBeenCalledWith(42, { content, revision: 3 })
    expect(api.submitInput).toHaveBeenCalledWith(42, { content, revision: 3 })
    expect(wrapper.get('textarea').element.value).toBe('')
    expect((wrapper.vm as unknown as { content: string }).content).toBe('')
    expect(JSON.stringify(localStorage)).not.toContain('fictional-session-canary')
  })
  it('replaces stale local hints on edits and never parses a plain-text product', async () => {
    const wrapper = mount(ShopOrderView, { global })
    await flushPromises()
    await wrapper.get('textarea').setValue(JSON.stringify({ user: { name: '上一个账号', email: 'old@example.invalid' }, account: { planType: 'free' } }))
    expect(wrapper.text()).toContain('old@example.invalid')
    await wrapper.get('textarea').setValue(JSON.stringify({ user: { name: '另一个账号', email: 'new@example.invalid' }, account: { planType: 'plus' } }))
    expect(wrapper.text()).toContain('new@example.invalid')
    expect(wrapper.text()).not.toContain('old@example.invalid')
    expect(wrapper.text()).not.toContain('上一个账号')
    await wrapper.get('textarea').setValue('{')
    expect(wrapper.text()).toContain('不是完整的 JSON')
    expect(wrapper.text()).not.toContain('new@example.invalid')
    expect(api.checkInput).not.toHaveBeenCalled()
    api.order.mockResolvedValueOnce({ data: { ...order(), product: { ...product, input_format: 'text' } } })
    const plain = mount(ShopOrderView, { global })
    await flushPromises()
    await plain.get('textarea').setValue('{plain-text-product')
    expect(plain.text()).not.toContain('本地初步识别')
    expect(plain.text()).not.toContain('不是完整的 JSON')
    api.submitInput.mockResolvedValueOnce({ data: order() })
    await plain.get('form').trigger('submit')
    await flushPromises()
    expect(api.submitInput).toHaveBeenCalledWith(42, { content: '{plain-text-product', revision: 3 })
    expect(api.checkInput).not.toHaveBeenCalled()
  })
  it.each([true, false])('keeps queued input updates behind the server permission: %s', async canSubmit => {
    api.order.mockResolvedValue({ data: { ...order(), fulfillment_status: 'QUEUED', can_submit: canSubmit, input_account: 'submitted@example.invalid', input_submitted_at: '2026-11-05T12:00:00Z' } })
    const wrapper = mount(ShopOrderView, { global })
    await flushPromises()
    expect(wrapper.text()).toContain('等待人工处理')
    expect(wrapper.get('dl').text()).toContain('submitted@example.invalid')
    expect(wrapper.get('dl').text()).toContain('2026-11-05T12:00:00Z')
    expect(wrapper.get('dl').element.closest('details')).toBeNull()
    expect(wrapper.find('textarea').exists()).toBe(canSubmit)
    if (canSubmit) {
      expect(wrapper.get('details summary').text()).toBe('更新充值资料')
      expect(wrapper.get('details').attributes('open')).toBeUndefined()
    }
  })
  it('invalidates the check when the pasted content changes', async () => {
    let release!: (result: unknown) => void
    api.checkInput.mockImplementationOnce(() => new Promise(resolve => { release = resolve }))
    const wrapper = mount(ShopOrderView, { global })
    await flushPromises()
    await wrapper.get('textarea').setValue('first-synthetic-content')
    await wrapper.get('form').trigger('submit')
    await wrapper.get('form').trigger('submit')
    expect(api.checkInput).toHaveBeenCalledTimes(1)
    const state = wrapper.vm as unknown as { content: string }
    state.content = 'changed-synthetic-content'
    state.content = 'first-synthetic-content'
    release({ data: { warnings: [] } })
    await flushPromises()
    expect(api.submitInput).not.toHaveBeenCalled()
  })
  it.each(['resolve', 'reject'])('ignores a stale server check after navigation (%s)', async outcome => {
    let release!: () => void
    api.checkInput.mockImplementationOnce(() => new Promise((resolve, reject) => {
      release = () => outcome === 'resolve' ? resolve({ data: { warnings: [] } }) : reject(new Error('obsolete'))
    }))
    const wrapper = mount(ShopOrderView, { global })
    await flushPromises()
    await wrapper.get('textarea').setValue('synthetic')
    await wrapper.get('form').trigger('submit')
    api.order.mockImplementationOnce(() => new Promise(() => {}))
    route.params.id = '43'
    await flushPromises()
    release()
    await flushPromises()
    expect(api.submitInput).not.toHaveBeenCalled()
    expect(wrapper.text()).not.toContain('obsolete')
    expect(wrapper.get('[aria-label="正在加载订单"]').exists()).toBe(true)
  })
  it('copies the revealed input verbatim and clears feedback for a newer revision or failed copy', async () => {
    const detail = { ...order(), can_reveal_input: true, input_revision: 2 }
    api.adminOrder.mockResolvedValue({ data: detail })
    const raw = '  synthetic raw content\n'
    api.revealInput.mockResolvedValue({ data: { content: raw, input_revision: 2 } })
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    const wrapper = mount(AdminShopOrderView, { global })
    await flushPromises()
    const button = wrapper.findAll('button').find(item => item.text() === '复制 Session')!
    await button.trigger('click')
    await flushPromises()
    expect(stepUpRun).toHaveBeenCalledTimes(1)
    expect(api.revealInput).toHaveBeenCalledWith(42, 3)
    expect(writeText).toHaveBeenCalledWith(raw)
    expect(button.text()).toBe('已复制')
    expect(wrapper.find('[role="status"]').exists()).toBe(false)
    api.adminOrder.mockResolvedValue({ data: { ...detail, revision: 4 } })
    await wrapper.findAll('button').find(item => item.text() === '刷新订单')!.trigger('click')
    await flushPromises()
    expect(button.text()).toBe('复制 Session')
    writeText.mockRejectedValueOnce(new Error('denied'))
    await button.trigger('click')
    await flushPromises()
    expect(button.text()).toBe('复制 Session')
    expect(wrapper.get('[role="alert"]').text()).toContain('剪贴板权限')
  })
  it('shows the actionable precheck error without submitting invalid input', async () => {
    api.checkInput.mockRejectedValueOnce({ message: 'Session 已过期，请重新登录后复制' })
    const wrapper = mount(ShopOrderView, { global })
    await flushPromises()
    await wrapper.get('textarea').setValue('expired-synthetic-content')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('已过期')
    expect(api.submitInput).not.toHaveBeenCalled()
  })
  it('does not offer credential submission on an unpaid order', async () => {
    api.order.mockResolvedValue({ data: { ...order(), payment_status: 'PENDING', fulfillment_status: 'WAITING_PAYMENT', can_submit: false } })
    const wrapper = mount(ShopOrderView, { global })
    await flushPromises()
    expect(wrapper.find('textarea').exists()).toBe(false)
    expect(wrapper.text()).toContain('继续付款')
  })
  it('previews and completes account delivery with a revision fence', async () => {
    const detail = { ...order(), product: { ...product, fulfillment_mode: 'account_delivery' }, fulfillment_status: 'QUEUED', can_submit: false, can_complete: true }
    api.adminOrder.mockResolvedValue({ data: detail })
    api.action.mockResolvedValue({ data: { ...detail, fulfillment_status: 'COMPLETED', can_complete: false, email_status: 'PENDING' } })
    const wrapper = mount(AdminShopOrderView, { global })
    await flushPromises()
    await wrapper.get('textarea').setValue('账号：test@example.invalid\n密码：fictional-password')
    const preview = wrapper.findAll('button').find(button => button.text() === '预览并确认发货')
    expect(preview).toBeDefined()
    await preview?.trigger('click')
    expect(api.action).not.toHaveBeenCalled()
    expect(wrapper.get('pre').text()).toContain('fictional-password')
    const confirm = wrapper.findAll('button').find(button => button.text() === '确认完成并通知用户')
    await confirm?.trigger('click')
    await flushPromises()
    expect(api.action).toHaveBeenCalledWith(42, { action: 'complete', revision: 3, input_revision: 0, delivery_content: '账号：test@example.invalid\n密码：fictional-password' })
    expect(wrapper.find('textarea').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('fictional-password')
  })
  it('previews delimited account fields while submitting the complete original delivery', async () => {
    const detail = { ...order(), product: { ...product, fulfillment_mode: 'account_delivery' }, fulfillment_status: 'QUEUED', can_submit: false, can_complete: true }
    const raw = 'test@example.invalid---- pass----word \n'
    api.adminOrder.mockResolvedValue({ data: detail })
    api.action.mockResolvedValue({ data: { ...detail, fulfillment_status: 'COMPLETED', can_complete: false } })
    const wrapper = mount(AdminShopOrderView, { global })
    await flushPromises()
    await wrapper.get('textarea').setValue(raw)
    expect(wrapper.get('[aria-label="账号密码预览"]').text()).toContain('test@example.invalid')
    await wrapper.findAll('button').find(button => button.text() === '预览并确认发货')!.trigger('click')
    expect(wrapper.get('[aria-label="确认账号密码"]').text()).toContain('pass----word')
    expect(api.action).not.toHaveBeenCalled()
    await wrapper.findAll('button').find(button => button.text() === '确认完成并通知用户')!.trigger('click')
    await flushPromises()
    expect(api.action).toHaveBeenCalledWith(42, { action: 'complete', revision: 3, input_revision: 0, delivery_content: raw })
  })
  it('masks delivered information until explicitly revealed', async () => {
    const wrapper = mount(ShopDelivery, { props: { content: '密码：fictional-password' } })
    expect(wrapper.text()).not.toContain('fictional-password')
    await wrapper.findAll('button')[0]?.trigger('click')
    expect(wrapper.text()).toContain('fictional-password')
  })
  it('removes executable markup from product details', () => {
    const wrapper = mount(ShopMarkdown, { props: { content: '<script>alert(1)</script><img src="/safe.png" onerror="alert(1)"><a href="javascript:alert(1)">bad</a>' } })
    expect(wrapper.find('script').exists()).toBe(false)
    expect(wrapper.html()).not.toContain('onerror')
    expect(wrapper.html()).not.toContain('javascript:')
  })
  it('defaults new drafts to one month without an invented price', async () => {
    const wrapper = mount(ShopProductEditor, { props: { product: null, busy: false } })
    await wrapper.get('#product-name').setValue('草稿商品')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('save')?.[0]?.[0]).toMatchObject({ duration_value: 1, duration_unit: 'month', price: 0, enabled: false })
  })
  it('never treats late cancelled money or ordinary balance PAID as a completed checkout', () => {
    expect(isManualShopPaymentConfirmed({ order_type: 'manual_shop', status: 'CANCELLED' })).toBe(false)
    expect(isManualShopPaymentConfirmed({ order_type: 'balance', status: 'PAID' })).toBe(false)
    expect(isManualShopPaymentConfirmed({ order_type: 'manual_shop', status: 'PAID' })).toBe(true)
  })
})

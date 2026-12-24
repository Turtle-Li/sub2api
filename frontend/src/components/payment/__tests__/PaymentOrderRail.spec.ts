import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import PaymentOrderRail from '../PaymentOrderRail.vue'

describe('PaymentOrderRail layering', () => {
  it('stays below the sticky AppHeader (z-30) and clears header height when sticky', () => {
    const wrapper = mount(PaymentOrderRail, {
      props: {
        productName: '余额充值',
        totalAmount: 50,
        actionLabel: '立即支付',
        formatPay: (value) => `¥${value}`,
      },
      global: {
        plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: {} } })],
      },
    })

    const aside = wrapper.get('aside')
    expect(aside.classes()).toContain('z-20')
    expect(aside.classes()).not.toContain('z-30')
    expect(aside.classes()).toContain('lg:top-20')
  })
})

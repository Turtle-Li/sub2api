import { defineComponent, nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { i18n } from '@/i18n'
import { useLocaleChange } from '../useLocaleChange'

describe('useLocaleChange', () => {
  const initialLocale = i18n.global.locale.value

  beforeEach(() => {
    i18n.global.locale.value = 'zh'
  })

  afterEach(() => {
    i18n.global.locale.value = initialLocale
  })

  it('fires callback when the active locale changes and stops after unmount', async () => {
    const onChange = vi.fn()
    const Host = defineComponent({
      setup() {
        useLocaleChange(onChange)
        return () => null
      },
    })

    const wrapper = mount(Host, {
      global: { plugins: [i18n] },
    })

    i18n.global.locale.value = 'en'
    await nextTick()
    expect(onChange).toHaveBeenCalledTimes(1)
    expect(onChange).toHaveBeenLastCalledWith('en', 'zh')

    // Setting the same locale does not re-trigger
    i18n.global.locale.value = 'en'
    await nextTick()
    expect(onChange).toHaveBeenCalledTimes(1)

    // Stops observing after unmount
    wrapper.unmount()
    i18n.global.locale.value = 'zh'
    await nextTick()
    expect(onChange).toHaveBeenCalledTimes(1)
  })
})

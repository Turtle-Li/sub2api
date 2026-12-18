import { defineComponent } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import DisplayModelsPickerDialog, { type DisplayPickerGroup } from '../DisplayModelsPickerDialog.vue'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) =>
      params ? `${key} ${JSON.stringify(params)}` : key,
  }),
}))

const BaseDialogStub = defineComponent({
  props: ['show', 'title'],
  emits: ['close'],
  template: '<section v-if="show" data-testid="dialog-shell"><h3>{{ title }}</h3><slot /><slot name="footer" /></section>',
})

function mountDialog(groups: DisplayPickerGroup[], initialSelection?: Record<string, string[]> | null) {
  return mount(DisplayModelsPickerDialog, {
    props: {
      show: true,
      platformLabel: 'OpenAI',
      groups,
      initialSelection: initialSelection ?? null,
    },
    global: {
      stubs: {
        BaseDialog: BaseDialogStub,
      },
    },
  })
}

describe('DisplayModelsPickerDialog', () => {
  const sampleGroups: DisplayPickerGroup[] = [
    {
      id: '6',
      name: '按量',
      previous: ['gpt-6.2-astra', 'gpt-6.2-sol'],
      discovered: ['gpt-3.5-turbo', 'gpt-4-0613', 'gpt-6.2-astra', 'gpt-6.2-sol', 'gpt-6.3-astra'],
    },
  ]

  it('starts with nothing checked by default and lets the user pick only desired models', async () => {
    const wrapper = mountDialog(sampleGroups)
    const checkboxes = wrapper.findAll<HTMLInputElement>('input[type="checkbox"]')
    expect(checkboxes.length).toBe(5)
    expect(checkboxes.every(box => !box.element.checked)).toBe(true)

    // Use quick action to check currently shown models, then add only gpt-6.3-astra
    await wrapper.get('[data-testid="picker-select-current"]').trigger('click')
    await wrapper.get('[data-testid="picker-item-gpt-6.3-astra"] input[type="checkbox"]').trigger('change')

    // Old legacy upstream models stay unchecked
    expect(wrapper.get<HTMLInputElement>('[data-testid="picker-item-gpt-3.5-turbo"] input[type="checkbox"]').element.checked).toBe(false)
    expect(wrapper.get<HTMLInputElement>('[data-testid="picker-item-gpt-4-0613"] input[type="checkbox"]').element.checked).toBe(false)

    await wrapper.get('[data-testid="picker-confirm"]').trigger('click')
    expect(wrapper.emitted('confirm')?.[0]).toEqual([
      { '6': ['gpt-6.2-astra', 'gpt-6.2-sol', 'gpt-6.3-astra'] },
    ])
    wrapper.unmount()
  })

  it('filters models by search query and supports select-visible and clear actions', async () => {
    const wrapper = mountDialog(sampleGroups)
    await wrapper.get('[data-testid="picker-search"]').setValue('6.3')
    expect(wrapper.findAll('input[type="checkbox"]')).toHaveLength(1)
    expect(wrapper.find('[data-testid="picker-item-gpt-6.3-astra"]').exists()).toBe(true)

    await wrapper.get('[data-testid="picker-select-visible"]').trigger('click')
    await wrapper.get('[data-testid="picker-confirm"]').trigger('click')
    expect(wrapper.emitted('confirm')?.[0]).toEqual([{ '6': ['gpt-6.3-astra'] }])

    await wrapper.get('[data-testid="picker-clear"]').trigger('click')
    await wrapper.get('[data-testid="picker-confirm"]').trigger('click')
    expect(wrapper.emitted('confirm')?.[1]).toEqual([{ '6': [] }])
    wrapper.unmount()
  })

  it('restores confirmed selection when initialSelection is explicitly passed on reopen', () => {
    const wrapper = mountDialog(sampleGroups, { '6': ['gpt-6.3-astra'] })
    expect(wrapper.get<HTMLInputElement>('[data-testid="picker-item-gpt-6.3-astra"] input[type="checkbox"]').element.checked).toBe(true)
    expect(wrapper.get<HTMLInputElement>('[data-testid="picker-item-gpt-6.2-astra"] input[type="checkbox"]').element.checked).toBe(false)
    wrapper.unmount()
  })

  it('emits close without confirm when cancelled', async () => {
    const wrapper = mountDialog(sampleGroups)
    await wrapper.get('[data-testid="picker-cancel"]').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
    expect(wrapper.emitted('confirm')).toBeUndefined()
    wrapper.unmount()
  })
})

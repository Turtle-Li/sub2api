import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import BundleKeySuitePicker from '../BundleKeySuitePicker.vue'
import zhBundles from '@/i18n/locales/zh/fork/admin/bundles'

const i18n = createI18n({
  legacy: false,
  locale: 'zh',
  messages: {
    zh: {
      admin: zhBundles,
    },
  },
})

const suites = [
  {
    id: 90,
    name: '视频剪辑全链路套装',
    description: 'Codex + Claude + 生图 + 生视频 + TTS',
    is_bundle: true,
    bundle_capabilities: ['chat', 'image', 'video', 'tts'],
  },
  {
    id: 12,
    name: '普通 OpenAI 分组',
    description: '单一分组',
    is_bundle: false,
  },
]

describe('BundleKeySuitePicker', () => {
  it('renders only bundle groups as recommended suite cards and emits selection', async () => {
    const wrapper = mount(BundleKeySuitePicker, {
      props: {
        groups: suites,
        selectedGroupId: null,
        modelValue: [],
      },
      global: { plugins: [i18n] },
    })

    expect(wrapper.text()).toContain('视频剪辑全链路套装')
    expect(wrapper.text()).not.toContain('普通 OpenAI 分组')

    const btn = wrapper.find('button')
    await btn.trigger('click')
    expect(wrapper.emitted('select-group')).toEqual([[90]])
  })

  it('emits restricted capability subset and shows team sync hint in team mode', async () => {
    const wrapper = mount(BundleKeySuitePicker, {
      props: {
        groups: suites,
        selectedGroupId: 90,
        modelValue: [],
        isTeam: true,
      },
      global: { plugins: [i18n] },
    })

    expect(wrapper.text()).toContain('团队 Key 当前支持套装内的同步能力')

    const radios = wrapper.findAll('input[type="radio"]')
    expect(radios.length).toBe(2)
    await radios[1].trigger('change')

    // Uncheck "video" (index 2) so subset becomes chat, image, tts
    const checkboxes = wrapper.findAll('input[type="checkbox"]')
    expect(checkboxes.length).toBe(4)
    await checkboxes[2].trigger('change')

    const emitted = wrapper.emitted('update:modelValue')
    expect(emitted).toBeTruthy()
    expect(emitted![emitted!.length - 1]).toEqual([['chat', 'image', 'tts']])
  })

  it('clears previous capability restriction when switching groups', async () => {
    const wrapper = mount(BundleKeySuitePicker, {
      props: {
        groups: suites,
        selectedGroupId: 90,
        modelValue: ['chat', 'image'],
      },
      global: { plugins: [i18n] },
    })

    await wrapper.setProps({ selectedGroupId: 12 })
    expect(wrapper.emitted('update:modelValue')).toContainEqual([[]])
  })

  it('restores restricted capability state when bundle groups arrive after initial mount', async () => {
    const wrapper = mount(BundleKeySuitePicker, {
      props: {
        groups: [],
        selectedGroupId: 90,
        modelValue: ['chat', 'image'],
      },
      global: { plugins: [i18n] },
    })

    await wrapper.setProps({ groups: suites })
    const radios = wrapper.findAll('input[type="radio"]')
    expect(radios.length).toBe(2)
    expect((radios[1].element as HTMLInputElement).checked).toBe(true)
    expect(wrapper.emitted('user-change')).toBeFalsy()
  })
})

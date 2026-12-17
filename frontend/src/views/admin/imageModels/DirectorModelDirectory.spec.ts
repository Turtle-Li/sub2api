import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as directorApi from '@/api/admin/directorModels'
import DirectorModelDirectory from './DirectorModelDirectory.vue'

vi.mock('@/api/admin/directorModels', () => ({
  getCanvasDirectorModels: vi.fn(),
  updateCanvasDirectorModels: vi.fn(),
  getAdminDirectorWallet: vi.fn(),
  updateAdminDirectorWallet: vi.fn(),
}))

const REV_1 = 'a'.repeat(64)
const REV_2 = 'b'.repeat(64)

function sampleResponse(restricted = false, groups: directorApi.CanvasDirectorGroupRule[] = []): directorApi.CanvasDirectorModelsResponse {
  return {
    revision: REV_1,
    policy: { restricted, groups },
    catalog: {
      creative_canvas_enabled: true,
      playground_enabled: true,
      groups: [
        {
          id: 17,
          name: 'DeepSeek',
          platform: 'deepseek',
          rate_multiplier: 0.2,
          is_exclusive: false,
          models: ['deepseek-v4-pro', 'deepseek-v4.1-flash'],
        },
        {
          id: 6,
          name: '按量',
          platform: 'openai',
          rate_multiplier: 0.3,
          is_exclusive: false,
          models: ['gpt-5.6-sol', 'gpt-6-astra'],
        },
      ],
    },
  }
}

describe('DirectorModelDirectory', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    vi.mocked(directorApi.getAdminDirectorWallet).mockResolvedValue({
      config: { enabled: false, pricing_group_id: 0, account_ids: [], default_model: '', models: [] },
      pricing_groups: [{ id: 6, name: '按量', platform: 'openai', rate_multiplier: 0.3, is_exclusive: false }],
      candidate_accounts: [
        {
          id: 267,
          name: '282189765@qq.com - API KEY',
          priority: 2,
          status: 'active',
          schedulable: true,
          group_ids: [],
          ungrouped: true,
          supported_models: ['gpt-5.4', 'gpt-5.4-mini'],
        },
      ],
      resolved_preview: { ready: false, models: [] },
    })
  })

  it('renders available pay-as-you-go groups hierarchically and saves custom selection', async () => {
    vi.mocked(directorApi.getCanvasDirectorModels).mockResolvedValue(sampleResponse())
    vi.mocked(directorApi.updateCanvasDirectorModels).mockResolvedValue({
      revision: REV_2,
      policy: {
        restricted: true,
        groups: [
          { group_id: 17, all_models: true },
          { group_id: 6, all_models: false, models: ['gpt-6-astra'] },
        ],
      },
    })

    const wrapper = mount(DirectorModelDirectory)
    await flushPromises()

    expect(wrapper.text()).toContain('DeepSeek')
    expect(wrapper.text()).toContain('deepseek-v4-pro')
    expect(wrapper.text()).toContain('已开放 2 个分组 · 4 个模型')
    expect(wrapper.vm.hasDraft()).toBe(false)

    // Switch to custom selection mode
    const customModeBtn = wrapper.findAll('button[role="radio"]').find(b => b.text().includes('自定义勾选开放'))
    expect(customModeBtn).toBeDefined()
    await customModeBtn!.trigger('click')
    expect(wrapper.vm.hasDraft()).toBe(true)

    // Uncheck gpt-5.6-sol so group 6 only keeps gpt-6-astra
    const gpt56Label = wrapper.findAll('label').find(l => l.text().includes('gpt-5.6-sol'))
    expect(gpt56Label).toBeDefined()
    await gpt56Label!.find('input[type="checkbox"]').trigger('change')

    expect(wrapper.text()).toContain('已开放 2 个分组 · 3 个模型')

    // Save
    const saveBtn = wrapper.findAll('button').find(b => b.text() === '保存配置')
    expect(saveBtn).toBeDefined()
    await saveBtn!.trigger('click')
    await flushPromises()

    expect(directorApi.updateCanvasDirectorModels).toHaveBeenCalledWith({
      expected_revision: REV_1,
      policy: {
        restricted: true,
        groups: [
          { group_id: 17, all_models: true },
          { group_id: 6, all_models: false, models: ['gpt-6-astra'] },
        ],
      },
    })
    expect(wrapper.vm.hasDraft()).toBe(false)
    expect(wrapper.text()).toContain('已保存并立即生效')
  })

  it('guards unsaved changes on canLeave and surfaces 409 conflicts', async () => {
    vi.mocked(directorApi.getCanvasDirectorModels).mockResolvedValue(sampleResponse())
    vi.mocked(directorApi.updateCanvasDirectorModels).mockRejectedValue({ status: 409, message: 'conflict' })
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)

    const wrapper = mount(DirectorModelDirectory)
    await flushPromises()

    const customModeBtn = wrapper.findAll('button[role="radio"]').find(b => b.text().includes('自定义勾选开放'))
    await customModeBtn!.trigger('click')
    expect(wrapper.vm.canLeave()).toBe(false)
    expect(confirmSpy).toHaveBeenCalledOnce()

    const saveBtn = wrapper.findAll('button').find(b => b.text() === '保存配置')
    await saveBtn!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('重新加载最新配置')
  })
})

import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import VirtualBundlesView from '@/views/admin/VirtualBundlesView.vue'
import zhBundles from '@/i18n/locales/zh/fork/admin/bundles'

const apiMocks = vi.hoisted(() => ({
  listBundles: vi.fn(),
  getTemplates: vi.fn(),
  listClientProfiles: vi.fn(),
  simulateClientProfile: vi.fn(),
  publishBundle: vi.fn(),
}))

const appStoreState = vi.hoisted(() => ({
  cachedPublicSettings: {
    virtual_bundle_groups_enabled: false,
    virtual_bundle_max_depth: 2,
  },
  showSuccess: vi.fn(),
  showError: vi.fn(),
}))

vi.mock('@/api/admin/virtualBundles', () => ({
  default: apiMocks,
  virtualBundlesAPI: apiMocks,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStoreState,
}))

const i18n = createI18n({
  legacy: false,
  locale: 'zh',
  messages: {
    zh: {
      common: { confirm: '确认', cancel: '取消' },
      admin: zhBundles,
    },
  },
})

describe('VirtualBundlesView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    apiMocks.listBundles.mockResolvedValue([
      {
        group_id: 90,
        name: '视频剪辑全链路套装',
        description: 'Codex + Claude + 生图 + 生视频 + TTS',
        is_exclusive: false,
        tier: 'scenario_l2',
        template_code: 'video_editing_suite',
        state: 'published',
        published_revision: 2,
        allow_team: true,
        capabilities: ['chat', 'image', 'video', 'tts'],
        draft_routes: [],
        published_routes: [],
        draft_route_count: 5,
        published_route_count: 5,
        has_unpublished_changes: false,
        active_key_count: 3,
        updated_at: '2026-12-08T12:00:00Z',
      },
    ])
    apiMocks.getTemplates.mockResolvedValue({
      templates: [
        {
          code: 'video_editing_suite',
          name: '视频剪辑全链路套装',
          description: '一站式套装',
          default_tier: 'scenario_l2',
          slots: [],
        },
      ],
      candidate_groups: [],
    })
    apiMocks.listClientProfiles.mockResolvedValue([
      {
        id: 1,
        code: 'codex',
        name: 'Codex CLI / IDE',
        description: 'Codex 过滤规则',
        enabled: true,
        is_builtin: true,
        priority: 10,
        match_rules: {
          paths: ['/backend-api/codex/models'],
          query_params: [],
          user_agent_prefixes: ['codex_cli_rs/'],
          originator_values: ['codex_cli_rs'],
          header_equals: [],
        },
        filter_policy: {
          allowed_capabilities: ['chat'],
          allowed_protocols: ['responses'],
          model_include_patterns: [],
          model_exclude_patterns: [],
          response_format: 'codex_manifest',
        },
        revision: 1,
      },
    ])
    apiMocks.simulateClientProfile.mockResolvedValue({
      matched_profile: null,
      matched_profile_code: 'codex',
      matched_profile_name: 'Codex CLI / IDE',
      reason: 'user_agent_prefix',
      response_format: 'codex_manifest',
      explicit_scope: '',
    })
  })

  it('renders rollout banner, bundle cards, and switches to client profile simulator', async () => {
    const wrapper = mount(VirtualBundlesView, {
      global: {
        plugins: [i18n],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          RouterLink: { template: '<a><slot /></a>' },
          BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
          ConfirmDialog: { template: '<div />' },
        },
      },
    })

    await flushPromises()

    expect(wrapper.text()).toContain('当前处于预配置 / 灰度关闭状态')
    expect(wrapper.text()).toContain('视频剪辑全链路套装')
    expect(wrapper.text()).toContain('v2')

    const tabButtons = wrapper.findAll('nav button')
    await tabButtons[1].trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('Codex CLI / IDE')
    const simButton = wrapper
      .findAll('button')
      .find((b) => b.text().includes('测试命中'))
    expect(simButton).toBeTruthy()
    await simButton!.trigger('click')
    await flushPromises()

    expect(apiMocks.simulateClientProfile).toHaveBeenCalledOnce()
    expect(wrapper.text()).toContain('user_agent_prefix')
  })
})

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { ref } from 'vue'
import UserUsageActivityFeed from '../UserUsageActivityFeed.vue'
import type { UsageLog } from '@/types'

const localeRef = ref('zh-CN')

const messages: Record<string, string> = {
  'dashboard.noUsageRecords': '暂无使用记录',
  'usage.apiKeyFilter': 'API 密钥',
  'admin.usage.group': '分组',
  'admin.usage.billingMode': '计费模式',
  'admin.usage.billingModeToken': '按 Token',
  'admin.usage.billingModePerRequest': '按次',
  'admin.usage.billingModeImage': '生图',
  'admin.usage.billingModeVideo': '视频',
  'usage.fastBadgeTooltip': '极速服务等级',
  'usage.serviceTierPriority': '极速',
  'usage.serviceTierStandard': '标准',
  'usage.serviceTierUltrafast': '超极速',
  'usage.serviceTierFlex': '弹性',
  'usage.imageSizeSourceOutput': '输出尺寸',
  'usage.ipGeo.fetch': '查询归属地',
}

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => messages[key] ?? key,
      locale: localeRef,
    }),
  }
})

function createLog(overrides: Partial<UsageLog> = {}): UsageLog {
  return {
    id: 101,
    user_id: 1,
    api_key_id: 10,
    account_id: 1,
    request_id: 'req-internal-101',
    model: 'claude-sonnet-4-6',
    response_model: 'claude-sonnet-4-6-20260514',
    service_tier: 'priority',
    reasoning_effort: 'high',
    inbound_endpoint: '/v1/messages',
    upstream_endpoint: null,
    group_id: 2,
    subscription_id: null,
    input_tokens: 4200,
    output_tokens: 850,
    cache_creation_tokens: 1200,
    cache_read_tokens: 18500,
    cache_creation_5m_tokens: 1200,
    cache_creation_1h_tokens: 0,
    input_cost: 0.0126,
    output_cost: 0.01275,
    cache_creation_cost: 0.0045,
    cache_read_cost: 0.00555,
    total_cost: 0.0354,
    actual_cost: 0.0283,
    rate_multiplier: 0.8,
    long_context_billing_applied: false,
    billing_type: 0,
    request_type: 'stream',
    stream: true,
    native_compaction_v2: false,
    duration_ms: 2340,
    first_token_ms: 420,
    image_count: 0,
    image_size: null,
    image_input_size: null,
    image_output_size: null,
    image_size_source: null,
    image_size_breakdown: null,
    image_input_tokens: 0,
    image_input_cost: 0,
    image_output_tokens: 0,
    image_output_cost: 0,
    user_agent: null,
    ip_address: '203.0.113.8',
    cache_ttl_overridden: false,
    billing_mode: 'token',
    created_at: '2026-12-17T10:20:30Z',
    api_key: { id: 10, name: 'prod-cli-key' } as any,
    group: { id: 2, name: 'Claude Max' } as any,
    ...overrides,
  }
}

describe('UserUsageActivityFeed', () => {
  beforeEach(() => {
    localeRef.value = 'zh-CN'
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('keeps outer row focused on essentials and puts secondary details strictly in inline expand strip', async () => {
    const first = createLog({ id: 101, model: 'claude-sonnet-4-6' })
    const second = createLog({ id: 102, model: 'gpt-5.4', actual_cost: 0.015, total_cost: 0.015, rate_multiplier: 1 })

    const wrapper = mount(UserUsageActivityFeed, {
      props: { logs: [first, second], loading: false },
      global: { stubs: { LoadingSpinner: true } },
    })

    expect(wrapper.find('aside').exists()).toBe(false)
    expect(wrapper.find('[data-testid="usage-feed-detail-101"]').exists()).toBe(false)

    // Outer row has essentials + feature badges — secondary fields live in the expand strip.
    const row1Btn = wrapper.get('[data-testid="usage-feed-row-101"] button')
    expect(row1Btn.text()).toContain('claude-sonnet-4-6')
    expect(row1Btn.text()).toContain('Claude Max')
    expect(row1Btn.text()).toContain('流式')
    expect(row1Btn.text()).toContain('5m')
    expect(row1Btn.text()).toContain('prod-cli-key')
    expect(row1Btn.text()).toContain('$0.0283')
    expect(row1Btn.text()).toContain('2.34s')
    expect(row1Btn.find('[data-testid="usage-fast-badge"]').exists()).toBe(true)
    expect(row1Btn.find('[data-testid="usage-latency-bar-101"]').exists()).toBe(true)
    expect(row1Btn.find('[data-testid="wallet-scope-badge-personal"]').exists()).toBe(true)
    expect(row1Btn.text()).not.toContain('/v1/messages')
    expect(row1Btn.text()).not.toContain('420ms')
    expect(row1Btn.text()).not.toContain('$0.0354')

    // Expanded strip shows non-redundant secondary details without repeating row essentials or leaking internal IDs.
    await row1Btn.trigger('click')
    expect(row1Btn.attributes('aria-expanded')).toBe('true')
    const detail1 = wrapper.get('[data-testid="usage-feed-detail-101"]')
    expect(detail1.text()).toContain('/v1/messages')
    expect(detail1.text()).toContain('420ms')
    expect(detail1.text()).toContain('363.2 tok/s')
    expect(detail1.text()).toContain('4,200')
    expect(detail1.text()).toContain('1,200')
    expect(detail1.text()).toContain('$0.0354')
    expect(detail1.text()).toContain('×0.8')
    expect(detail1.text()).toContain('$3.00/1M')
    expect(detail1.text()).toContain('$15.00/1M')
    expect(detail1.text()).toContain('$0.30/1M')
    expect(detail1.text()).toContain('$3.75/1M')
    expect(detail1.text()).toContain('$0.0126')
    expect(detail1.text()).toContain('$0.0056')
    expect(detail1.text()).toContain('折扣已省')
    expect(detail1.text()).toContain('203.0.113.8')
    // No duplicate model/key/actual_cost repetition and no internal ops IDs.
    expect(detail1.text()).not.toContain('prod-cli-key')
    expect(detail1.text()).not.toContain('$0.0283')
    expect(detail1.text()).not.toContain('req-internal-101')
    expect(detail1.text()).not.toContain('claude-sonnet-4-6-20260514')
    expect(detail1.text()).not.toContain('流式')

    // Clicking row 2 switches expansion cleanly; clicking again collapses.
    await wrapper.get('[data-testid="usage-feed-row-102"] button').trigger('click')
    expect(wrapper.find('[data-testid="usage-feed-detail-101"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="usage-feed-detail-102"]').exists()).toBe(true)

    await wrapper.get('[data-testid="usage-feed-row-102"] button').trigger('click')
    expect(wrapper.find('[data-testid="usage-feed-detail-102"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('renders pure image generation rows cleanly and clears expansion when logs change', async () => {
    const imgLog = createLog({
      id: 301,
      model: 'gpt-image-2',
      input_tokens: 0,
      output_tokens: 0,
      cache_read_tokens: 0,
      cache_creation_tokens: 0,
      image_count: 2,
      image_size: '1024x1024',
      billing_mode: 'image',
      actual_cost: 0.16,
      total_cost: 0.16,
    })

    const wrapper = mount(UserUsageActivityFeed, {
      props: { logs: [imgLog], loading: false },
      global: { stubs: { LoadingSpinner: true } },
    })

    expect(wrapper.text()).toContain('2 张图片')
    expect(wrapper.text()).toContain('1024x1024')

    await wrapper.get('[data-testid="usage-feed-row-301"] button').trigger('click')
    expect(wrapper.find('[data-testid="usage-feed-detail-301"]').exists()).toBe(true)

    await wrapper.setProps({ logs: [createLog({ id: 302, model: 'gemini-3-pro' })] })
    expect(wrapper.find('[data-testid="usage-feed-detail-301"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="usage-feed-detail-302"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('renders long-context, compaction, cache TTL override, multimodal image tokens, team wallet badge and sortable headers', async () => {
    const richLog = createLog({
      id: 401,
      model: 'claude-opus-4-6',
      team_id: 9,
      team_name: '研发核心组',
      wallet_scope: 'team',
      request_type: 'ws_v2',
      native_compaction_v2: true,
      long_context_billing_applied: true,
      cache_creation_1h_tokens: 3400,
      cache_creation_5m_tokens: 0,
      cache_creation_tokens: 3400,
      cache_ttl_overridden: true,
      image_input_tokens: 1500,
      image_output_tokens: 2400,
      user_agent: 'ClaudeCode/2.1.0 (Darwin)',
      duration_ms: 95000,
      first_token_ms: 12000,
    })

    const wrapper = mount(UserUsageActivityFeed, {
      props: { logs: [richLog], loading: false, sortBy: 'created_at', sortOrder: 'desc' },
      global: { stubs: { LoadingSpinner: true } },
    })

    const rowBtn = wrapper.get('[data-testid="usage-feed-row-401"] button')
    expect(rowBtn.find('[data-testid="usage-compaction-badge-401"]').text()).toContain('远程压缩')
    expect(rowBtn.find('[data-testid="usage-long-context-401"]').text()).toContain('长上下文')
    expect(rowBtn.find('[data-testid="usage-cache-ttl-401-1h"]').text()).toBe('1h')
    const teamBadge = rowBtn.get('[data-testid="wallet-scope-badge-team"]')
    expect(teamBadge.text().trim()).toBe('团')
    expect(teamBadge.attributes('title')).toContain('研发核心组')
    expect(rowBtn.text()).toContain('WS')
    expect(rowBtn.text()).toContain('图入')
    expect(rowBtn.text()).toContain('图出')

    await rowBtn.trigger('click')
    const detail = wrapper.get('[data-testid="usage-feed-detail-401"]')
    expect(detail.text()).toContain('ClaudeCode/2.1.0')
    expect(detail.text()).toContain('研发核心组')
    expect(detail.text()).toContain('缓写 3,400')
    expect(detail.text()).not.toContain('1h:3,400')
    expect(detail.text()).not.toContain('强制覆盖')

    // Click column sort triggers server-side sort emit
    await wrapper.get('[data-testid="usage-feed-sort-model"]').trigger('click')
    expect(wrapper.emitted('sort')?.[0]).toEqual(['model', 'desc'])
    await wrapper.get('[data-testid="usage-feed-sort-created_at"]').trigger('click')
    expect(wrapper.emitted('sort')?.[1]).toEqual(['created_at', 'asc'])
    wrapper.unmount()
  })

  it('renders empty state when logs list is empty', () => {
    const wrapper = mount(UserUsageActivityFeed, {
      props: { logs: [], loading: false },
      global: { stubs: { LoadingSpinner: true } },
    })
    expect(wrapper.text()).toContain('暂无使用记录')
    wrapper.unmount()
  })
})

import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/fork/channelMonitorV3'
import en from '@/i18n/locales/en/fork/channelMonitorV3'
import type { ModelStatusGroup } from '@/api/modelStatus'
import GroupStatusCard from '../GroupStatusCard.vue'

describe('check-cache translated window', () => {
  it.each([
    { locale: 'zh', window: '近 180 分钟', cache: '近 24h · 缓存能力验证' },
    { locale: 'en', window: 'Last 180 minutes', cache: 'Last 24h · capability check' },
  ])('renders both window parameters with the real $locale messages', ({ locale, window, cache }) => {
    const group: ModelStatusGroup = { id: 18, name: 'Kimi', platform: 'kimi', availability: {
      status: 'operational', source: 'probe', checked_at: null, probe_enabled: true,
      probe_metrics_version: 1, probe_success_rate: 100, probe_sample_state: 'ready',
      request_success_rate: null, cache_read_rate: null, ttft_p50_ms: null, request_sample_state: 'none',
      probe_cache_read_rate: 96.5, probe_cache_sample_state: 'ready', probe_cache_scope: 'group_probe',
      probe_cache_verification_version: 1, probe_cache_verification_window_hours: 24, probe_cache_verified_at: new Date().toISOString(),
      probe_cache_statistic: 'weighted_tokens', window_minutes: 180, min_requests: 20, cells: [],
    } }
    const i18n = createI18n({ legacy: false, locale, messages: { zh, en } })
    const wrapper = mount(GroupStatusCard, { props: { group }, global: { plugins: [i18n] } })
    expect(wrapper.text()).toContain(window)
    expect(wrapper.text()).toContain(cache)
    expect(wrapper.get('[data-metric="cache"]').text()).toBe(locale === 'zh' ? '缓存已验证' : 'Cache verified')
    wrapper.unmount()
  })

  it.each([
    { locale: 'zh', window: '近 24 小时 · 分组表现', steady: '服务运行平稳，持续监测中', forbidden: /样本不足|暂无近期数据|暂无真实请求/ },
    { locale: 'en', window: 'Last 24 hours · group performance', steady: 'Service operating steadily · continuous monitoring', forbidden: /Insufficient samples|No recent data|awaiting traffic/i },
  ])('renders 24h fallback window label and hides low-traffic wording in $locale', ({ locale, window, steady, forbidden }) => {
    const group24h: ModelStatusGroup = { id: 10, name: 'Claude MAX', platform: 'anthropic', availability: {
      status: 'operational', source: 'requests', checked_at: '2026-12-11T14:30:00Z', probe_enabled: false,
      probe_metrics_version: 1, probe_success_rate: null, probe_sample_state: 'disabled',
      request_success_rate: 99.2, cache_read_rate: null, ttft_p50_ms: 2000, request_sample_state: 'ready',
      window_minutes: 1440, min_requests: 20, cells: [{ start: '2026-12-11T14:30:00Z', status: 'operational', source: 'none' }],
    } }
    const i18n = createI18n({ legacy: false, locale, messages: { zh, en } })
    const wrapper24h = mount(GroupStatusCard, { props: { group: group24h }, global: { plugins: [i18n] } })
    expect(wrapper24h.text()).toContain(window)
    expect(wrapper24h.get('[data-metric="success"]').text()).toBe('99.2%')
    expect(wrapper24h.text()).not.toMatch(forbidden)
    wrapper24h.unmount()

    const quietGroup: ModelStatusGroup = { id: 10, name: 'Claude MAX', platform: 'anthropic', availability: {
      status: 'operational', source: 'none', checked_at: '2026-12-11T14:30:00Z', probe_enabled: false,
      probe_metrics_version: 1, probe_success_rate: null, probe_sample_state: 'disabled',
      request_success_rate: null, cache_read_rate: null, ttft_p50_ms: null, request_sample_state: 'insufficient',
      window_minutes: 180, min_requests: 20, cells: [{ start: '2026-12-11T14:30:00Z', status: 'operational', source: 'none' }],
    } }
    const wrapperQuiet = mount(GroupStatusCard, { props: { group: quietGroup }, global: { plugins: [i18n] } })
    expect(wrapperQuiet.text()).toContain(steady)
    expect(wrapperQuiet.text()).not.toMatch(forbidden)
    wrapperQuiet.unmount()
  })
})

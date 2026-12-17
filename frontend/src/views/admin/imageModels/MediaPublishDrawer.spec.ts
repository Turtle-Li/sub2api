import { describe, expect, it, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import MediaPublishDrawer from './MediaPublishDrawer.vue'
import MediaPublishReadiness from './MediaPublishReadiness.vue'
import type {
  MediaPublishApplyResponse,
  MediaPublishPlanResponse,
  MediaPublishReadinessItem,
} from '@/api/admin/mediaPublish'

const planMock = vi.fn()
const applyMock = vi.fn()

vi.mock('@/api/admin/mediaPublish', async () => {
  const actual = await vi.importActual<typeof import('@/api/admin/mediaPublish')>('@/api/admin/mediaPublish')
  return {
    ...actual,
    planMediaPublish: (...args: unknown[]) => planMock(...args),
    applyMediaPublish: (...args: unknown[]) => applyMock(...args),
  }
})

function sampleItem(overrides?: Partial<MediaPublishReadinessItem>): MediaPublishReadinessItem {
  return {
    model: 'kling-4.5',
    label: '可灵 4.5',
    kind: 'video',
    provider: 'cc',
    group_id: 50,
    group_name: '统一视频',
    revisions: {
      policy: 'pol-rev-1',
      group_updated_at: '2026-12-17T10:00:00Z',
      accounts: { '262': '2026-12-17T10:00:00Z' },
    },
    checks: {
      code: { status: 'ok', spec: true, catalogue: true, db_constraint: 'ok' },
      pricing: {
        status: 'ok',
        storage: 'model_pricing',
        currency: 'CNY',
        required_tiers: ['480p', '1080p'],
        present: ['480p', '1080p'],
        invalid: [],
        current_tiers: { '480p': 0.45, '1080p': 1.25 },
      },
      allowlist: {
        status: 'missing',
        in_allowlist: false,
        allowlist_enabled: true,
        group_shape_after: 'unified_video',
      },
      upstream: {
        status: 'partial',
        accounts: [
          {
            id: 262,
            name: 'cc-main',
            platform: 'openai',
            mode: 'explicit',
            schedulable: true,
            missing_skus: ['cc-kling-4.5-1080'],
            extra_skus: [],
            delisted_skus: [],
            current_skus: ['cc-kling-4.5-480'],
          },
        ],
      },
      policy: { status: 'ok', disabled: false, official_tiers: ['480p'] },
      margin: {
        status: 'warn',
        worst: { tier: '1080p', seconds: 45, rate: 0.8, user: 18, upstream_max: 20.7 },
      },
      surfaces: {
        api_gateway: false,
        web_studio: false,
        cli: false,
        model_plaza: false,
        bundles: [{ id: 52, name: '视频创作', slot: 'video_studio', reachable: false, reason: 'leaf_allowlist' }],
      },
    },
    blockers: ['ALLOWLIST_MISSING'],
    warnings: ['NEGATIVE_MARGIN'],
    ...overrides,
  }
}

function samplePlan(overrides?: Partial<MediaPublishPlanResponse>): MediaPublishPlanResponse {
  return {
    plan_id: 'plan-sha256-abcdef',
    write_enabled: true,
    phase: 'live',
    kind: 'video',
    model: 'kling-4.5',
    group_id: 50,
    revisions: sampleItem().revisions,
    diffs: [
      {
        entity: 'group',
        entity_id: '50',
        field: 'models_list_config',
        before: { enabled: true, models: ['seedance-2.5'] },
        after: { enabled: true, models: ['seedance-2.5', 'kling-4.5'] },
      },
    ],
    blockers: [],
    warnings: ['NEGATIVE_MARGIN'],
    margin: sampleItem().checks.margin,
    surfaces: {
      api_gateway: true,
      web_studio: true,
      cli: true,
      model_plaza: true,
      bundles: [{ id: 52, name: '视频创作', slot: 'video_studio', reachable: true }],
    },
    ...overrides,
  }
}

describe('MediaPublishReadiness & MediaPublishDrawer', () => {
  beforeEach(() => {
    planMock.mockReset()
    applyMock.mockReset()
  })

  it('renders 5 readiness lights, margin alert, and 5-surface chips without nested li tags', () => {
    const wrapper = mount(MediaPublishReadiness, {
      props: { item: sampleItem() },
    })

    expect(wrapper.findAll('li')).toHaveLength(0)
    expect(wrapper.find('[data-testid="readiness-light-code"]').text()).toContain('就绪')
    expect(wrapper.find('[data-testid="readiness-light-allowlist"]').text()).toContain('未入白名单')
    expect(wrapper.find('[data-testid="readiness-light-upstream"]').text()).toContain('缺 1 SKU')
    expect(wrapper.find('[data-testid="readiness-margin-warn"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="surface-bundle-52"]').exists()).toBe(true)
  })

  it('disables apply when write console is off or plan has blockers', async () => {
    planMock.mockResolvedValue(samplePlan({ write_enabled: false, blockers: ['GROUP_SHAPE_BROKEN'] }))

    const wrapper = mount(MediaPublishDrawer, {
      props: { item: sampleItem(), writeEnabled: false },
    })
    expect(wrapper.find('[data-testid="publish-readonly-banner"]').exists()).toBe(true)

    await wrapper.find('[data-testid="publish-plan-btn"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="plan-blockers"]').text()).toContain('GROUP_SHAPE_BROKEN')
    expect((wrapper.find('[data-testid="publish-apply-btn"]').element as HTMLButtonElement).disabled).toBe(true)
  })

  it('runs dry-run plan and atomic apply for live phase and handles 409 conflict cleanly', async () => {
    planMock.mockResolvedValue(samplePlan())
    const applyRes: MediaPublishApplyResponse = {
      applied: true,
      noop: false,
      plan_id: 'plan-sha256-abcdef',
      group_id: 50,
      model: 'kling-4.5',
      phase: 'live',
      invalidated_group_ids: [50, 52],
      surfaces: samplePlan().surfaces,
      warnings: [],
    }
    applyMock.mockResolvedValueOnce(applyRes).mockRejectedValueOnce({ status: 409, message: 'conflict' })

    const wrapper = mount(MediaPublishDrawer, {
      props: { item: sampleItem(), writeEnabled: true },
    })

    await wrapper.find('[data-testid="publish-quickfill-btn"]').trigger('click')
    await wrapper.find('[data-testid="publish-plan-btn"]').trigger('click')
    await flushPromises()

    expect(planMock).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="plan-diffs"]').exists()).toBe(true)

    await wrapper.find('[data-testid="publish-apply-btn"]').trigger('click')
    await flushPromises()

    expect(applyMock).toHaveBeenCalledWith(
      expect.objectContaining({
        plan_id: 'plan-sha256-abcdef',
        confirm: true,
        phase: 'live',
      })
    )
    expect(wrapper.emitted('applied')).toEqual([[applyRes]])

    // Simulate 409 drift on a second apply attempt.
    await wrapper.find('[data-testid="publish-plan-btn"]').trigger('click')
    await flushPromises()
    await wrapper.find('[data-testid="publish-apply-btn"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="publish-error"]').text()).toContain('409')
    expect(wrapper.find('[data-testid="publish-plan-result"]').exists()).toBe(false)
  })

  it('keeps auto_all and shared_groups accounts protected by defaulting upstream mode to keep (B1)', async () => {
    planMock.mockResolvedValue(samplePlan())
    const item = sampleItem({
      checks: {
        ...sampleItem().checks,
        upstream: {
          status: 'partial',
          accounts: [
            {
              id: 266,
              name: 'cc-empty-auto',
              platform: 'openai',
              mode: 'auto_all',
              schedulable: true,
              shared_groups: false,
              missing_skus: ['cc-kling-4.5-1080'],
              extra_skus: [],
              delisted_skus: [],
              current_skus: [],
            },
            {
              id: 267,
              name: 'cc-shared',
              platform: 'openai',
              mode: 'explicit',
              schedulable: true,
              shared_groups: true,
              missing_skus: ['cc-kling-4.5-1080'],
              extra_skus: [],
              delisted_skus: [],
              current_skus: ['cc-kling-4.5-480'],
            },
          ],
        },
      },
    })

    const wrapper = mount(MediaPublishDrawer, {
      props: { item, writeEnabled: true },
    })

    expect(wrapper.text()).toContain('多组共享（已保护）')
    const selectEl = wrapper.find('[data-testid="upstream-mode-select"]').element as HTMLSelectElement
    expect(selectEl.value).toBe('keep')

    await wrapper.find('[data-testid="publish-quickfill-btn"]').trigger('click')
    expect(selectEl.value).toBe('keep')

    await wrapper.find('[data-testid="publish-plan-btn"]').trigger('click')
    await flushPromises()
    expect(planMock).toHaveBeenCalledWith(
      expect.not.objectContaining({
        upstream: expect.anything(),
      })
    )
  })

  it('omits pricing when already valid and unedited, preserves USD when edited, and exposes convert_empty + empty-selection guard', async () => {
    planMock.mockResolvedValue(samplePlan({ kind: 'tts', model: 'tts-1', group_id: 51 }))
    const ttsItem = sampleItem({
      kind: 'tts',
      model: 'tts-1',
      label: 'tts-1',
      group_id: 51,
      group_name: '配音钱包',
      checks: {
        ...sampleItem().checks,
        pricing: {
          status: 'ok',
          storage: 'audio_tts_price_per_million_chars',
          currency: 'USD',
          required_tiers: ['default'],
          present: ['default'],
          invalid: [],
          current_tiers: { default: 15 },
        },
        upstream: {
          status: 'partial',
          accounts: [
            {
              id: 301,
              name: 'tts-empty',
              platform: 'openai',
              mode: 'auto_all',
              schedulable: true,
              shared_groups: false,
              missing_skus: ['tts-1'],
              extra_skus: [],
              delisted_skus: [],
              current_skus: [],
            },
          ],
        },
      },
    })

    const wrapper = mount(MediaPublishDrawer, {
      props: { item: ttsItem, writeEnabled: true },
    })

    // H-NEW-1: Without editing price, plan request omits pricing so USD shared fallback is never overwritten as CNY.
    await wrapper.find('[data-testid="publish-plan-btn"]').trigger('click')
    await flushPromises()
    expect(planMock).toHaveBeenLastCalledWith(
      expect.not.objectContaining({
        pricing: expect.anything(),
      })
    )

    // H-NEW-1: Editing the tier input submits pricing with the item's diagnosed USD currency.
    const tierInput = wrapper.find('[data-testid="tier-input-default"]')
    await tierInput.setValue('20')
    await wrapper.find('[data-testid="publish-plan-btn"]').trigger('click')
    await flushPromises()
    expect(planMock).toHaveBeenLastCalledWith(
      expect.objectContaining({
        pricing: { currency: 'USD', tiers: { default: 20 } },
      })
    )

    // Low #2: Switching to sync_explicit with 0 selected accounts disables plan button and shows hint.
    await wrapper.find('[data-testid="upstream-mode-select"]').setValue('sync_explicit')
    expect(wrapper.find('[data-testid="upstream-select-required-hint"]').exists()).toBe(true)
    expect((wrapper.find('[data-testid="publish-plan-btn"]').element as HTMLButtonElement).disabled).toBe(true)

    // Low #1: Selecting the single-group auto_all account reveals convert_empty_to_explicit checkbox.
    const accountCheckbox = wrapper.find('input[type="checkbox"][value="301"]')
    await accountCheckbox.setValue(true)
    const convertCb = wrapper.find('[data-testid="convert-empty-to-explicit-checkbox"]')
    expect(convertCb.exists()).toBe(true)
    await convertCb.setValue(true)

    await wrapper.find('[data-testid="publish-plan-btn"]').trigger('click')
    await flushPromises()
    expect(planMock).toHaveBeenLastCalledWith(
      expect.objectContaining({
        upstream: {
          account_ids: [301],
          mode: 'sync_explicit',
          convert_empty_to_explicit: true,
        },
      })
    )
  })
})

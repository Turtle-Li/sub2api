import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ModelTraceView from '../ModelTraceView.vue'

const mocks = vi.hoisted(() => ({
  listMonitors: vi.fn(), listExternalMonitors: vi.fn(), deleteExternalMonitor: vi.fn(),
  getGlobalConfig: vi.fn(), updateGlobalConfig: vi.fn(),
  updateAccountConfig: vi.fn(), removeAccountMonitor: vi.fn(), listAccounts: vi.fn(), probeModel: vi.fn(),
  showError: vi.fn(), showSuccess: vi.fn(),
}))
vi.mock('@/api/admin/modeltrace', () => ({ modelTraceAPI: mocks, default: mocks }))
vi.mock('@/api/admin/accounts', () => ({ list: mocks.listAccounts, default: { list: mocks.listAccounts } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key }),
}))
vi.mock('@/utils/format', () => ({ formatDateTime: (value: string) => value, formatRelativeTime: (value: string) => value }))

const Dialog = defineComponent({
  props: ['show', 'title'],
  template: '<section v-if="show"><h2>{{ title }}</h2><slot /><slot name="footer" /><button @click="$emit(\'close\')">close-dialog</button></section>',
})
const Toggle = defineComponent({
  props: ['modelValue', 'disabled'],
  template: '<input type="checkbox" :checked="modelValue" :disabled="disabled" @change="$emit(\'update:modelValue\', $event.target.checked)" />',
})
const Pagination = defineComponent({
  props: ['page', 'pageSize', 'total'],
  template: '<button @click="$emit(\'update:page\', page + 1)">next-page</button>',
})

function mountView() {
  return mount(ModelTraceView, { global: { stubs: {
    AppLayout: { template: '<main><slot /></main>' }, BaseDialog: Dialog,
    Toggle, Pagination, Icon: true, PlatformTypeBadge: true, RouterLink: { template: '<a><slot /></a>' },
    ConfirmDialog: { props: ['show'], template: '<button v-if="show" @click="$emit(\'confirm\')">confirm-remove</button>' },
  } } })
}
const globalConfig = {
  enabled: false, probe_count: 3, interval_seconds: 1, reasoning_effort: 'low', cron_expression: '*/30 * * * *',
  notify_on_mismatch: false, pause_on_mismatch: false, auto_recover_paused_account: false, auto_recovery_cooldown_hours: 24,
  notification_cooldown_minutes: 60,
  allowed_detections: { 'gpt-6.1-sol': ['gpt-6-astra'] },
}

describe('ModelTrace explicit monitoring setup', () => {
  it('pauses and resumes an account without removing models or history', async () => {
    const model = { latest: { detected_model: 'gpt-5.4', probability: 0.9, latency_ms: 20, tested_at: '2026-10-22T00:00:00Z' } }
    mocks.listMonitors.mockResolvedValue([{ account_id: 1, account_name: 'Cooling account', platform: 'openai', type: 'oauth', models: { 'gpt-5.4': model } }])
    const wrapper = mountView()
    await flushPromises()
    const toggle = wrapper.get('[aria-label="admin.modelTrace.accountMonitoring"]')
    await toggle.setValue(false)
    await flushPromises()
    expect(mocks.updateAccountConfig).toHaveBeenLastCalledWith(1, { enabled: false })
    expect(wrapper.text()).toContain('admin.modelTrace.monitoringPaused')
    const probe = wrapper.findAll('button').find(button => button.text().includes('admin.modelTrace.runProbe'))
    expect(probe?.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('gpt-5.4')
    expect(mocks.removeAccountMonitor).not.toHaveBeenCalled()
    await toggle.setValue(true)
    await flushPromises()
    expect(mocks.updateAccountConfig).toHaveBeenLastCalledWith(1, { enabled: true })
    expect(probe?.attributes('disabled')).toBeUndefined()
    wrapper.unmount()
  })

  it('keeps the account enabled if saving its switch fails', async () => {
    mocks.listMonitors.mockResolvedValue([{ account_id: 1, account_name: 'Account', platform: 'openai', type: 'oauth', models: {} }])
    mocks.updateAccountConfig.mockRejectedValueOnce(new Error('save failed'))
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[aria-label="admin.modelTrace.accountMonitoring"]').setValue(false)
    await flushPromises()
    expect(wrapper.text()).toContain('admin.modelTrace.monitoringActive')
    expect(mocks.showError).toHaveBeenCalled()
    wrapper.unmount()
  })

  beforeEach(() => {
    vi.clearAllMocks()
    mocks.listMonitors.mockResolvedValue([])
    mocks.listExternalMonitors.mockResolvedValue([])
    mocks.deleteExternalMonitor.mockResolvedValue(undefined)
    mocks.getGlobalConfig.mockResolvedValue({ ...globalConfig })
    mocks.updateGlobalConfig.mockResolvedValue({ success: true, config: { ...globalConfig } })
    mocks.updateAccountConfig.mockResolvedValue(undefined)
    mocks.removeAccountMonitor.mockResolvedValue(undefined)
    mocks.listAccounts.mockResolvedValue({ items: [{ id: 1002, name: 'Selected account', platform: 'openai', type: 'apikey' }], page: 1, total: 40 })
  })

  it('starts off, does not fetch the account pool, and avoids duplicating the layout heading', async () => {
    let resolveConfig!: (value: typeof globalConfig) => void
    mocks.getGlobalConfig.mockReturnValue(new Promise((resolve) => { resolveConfig = resolve }))
    const wrapper = mountView()
    const checkbox = wrapper.get('input[type="checkbox"]')
    expect((checkbox.element as HTMLInputElement).checked).toBe(false)
    expect(checkbox.attributes('disabled')).toBeDefined()
    resolveConfig(globalConfig)
    await flushPromises()
    expect(mocks.listAccounts).not.toHaveBeenCalled()
    expect(wrapper.find('h1').exists()).toBe(false)
    expect(wrapper.text()).toContain('admin.modelTrace.noAccounts')
    expect(mocks.updateGlobalConfig).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('selects an account, saves only its models, and leaves the global switch off', async () => {
    const wrapper = mountView()
    await flushPromises()
    await wrapper.findAll('button').find((button) => button.text().includes('admin.modelTrace.addAccount'))!.trigger('click')
    await flushPromises()
    expect(mocks.listAccounts).toHaveBeenCalledWith(1, 20, expect.objectContaining({ lite: '1' }))
    await wrapper.findAll('button').find((button) => button.text().includes('Selected account'))!.trigger('click')
    await wrapper.get('input[placeholder="admin.modelTrace.addModelPlaceholder"]').setValue('gpt-5.4')
    await wrapper.findAll('button').find((button) => button.text() === 'admin.modelTrace.add')!.trigger('click')
    await wrapper.findAll('button').find((button) => button.text() === 'admin.modelTrace.saveConfig')!.trigger('click')
    await flushPromises()
    expect(mocks.updateAccountConfig).toHaveBeenCalledWith(1002, { models: ['gpt-5.4'] })
    expect(mocks.updateGlobalConfig).not.toHaveBeenCalled()
    expect(wrapper.find('select').exists()).toBe(false)
    wrapper.unmount()
  })

  it('saves notification, pause and allowed matches through global settings', async () => {
    const wrapper = mountView()
    await flushPromises()
    const settings = wrapper.findAll('button').find(button => button.text() === 'admin.modelTrace.globalSettings')
    expect(settings).toBeDefined()
    await settings?.trigger('click')
    await wrapper.get('#modeltrace-reasoning-effort').setValue('xhigh')
    await wrapper.get('#modeltrace-notify').setValue(true)
    await wrapper.get('#modeltrace-pause').setValue(true)
    await wrapper.get('#modeltrace-auto-recover').setValue(true)
    await wrapper.get('#modeltrace-recovery-cooldown').setValue(36)
    await wrapper.get('#modeltrace-cooldown').setValue(15)
    await wrapper.get('#modeltrace-allowed').setValue('gpt-6.1-sol = gpt-6-astra\ngpt-6-sol = gpt-6-sol, gpt-6-astra')
    const save = wrapper.findAll('button').find(button => button.text() === 'common.save')
    expect(save).toBeDefined()
    await save?.trigger('click')
    await flushPromises()
    expect(mocks.updateGlobalConfig).toHaveBeenCalledWith(expect.objectContaining({
      enabled: false,
      reasoning_effort: 'xhigh',
      notify_on_mismatch: true,
      pause_on_mismatch: true,
      auto_recover_paused_account: true,
      auto_recovery_cooldown_hours: 36,
      notification_cooldown_minutes: 15,
      allowed_detections: { 'gpt-6.1-sol': ['gpt-6-astra'], 'gpt-6-sol': ['gpt-6-sol', 'gpt-6-astra'] },
    }))
    wrapper.unmount()
  })

  it('keeps invalid or duplicate allowed-match rules out of the save request', async () => {
    const wrapper = mountView()
    await flushPromises()
    const settings = wrapper.findAll('button').find(button => button.text() === 'admin.modelTrace.globalSettings')
    await settings?.trigger('click')
    await wrapper.get('#modeltrace-allowed').setValue('gpt-6.1-sol = gpt-6-astra\nGPT-6.1-SOL = gpt-6-sol')
    const save = wrapper.findAll('button').find(button => button.text() === 'common.save')
    await save?.trigger('click')
    expect(mocks.updateGlobalConfig).not.toHaveBeenCalled()
    expect(mocks.showError).toHaveBeenCalledWith('admin.modelTrace.allowedDetectionsInvalid')
    expect(wrapper.find('#modeltrace-allowed').exists()).toBe(true)
    wrapper.unmount()
  })

  it('shows mismatches, notification failures and paused calls without treating them as probe errors', async () => {
    mocks.listMonitors.mockResolvedValue([{
      account_id: 31, account_name: 'Paused account', platform: 'openai', type: 'oauth', schedulable: false,
      models: { 'gpt-6.1-sol': { latest: {
        detected_model: 'gpt-5.6-luna', expected_model: 'gpt-6.1-sol', probability: .95,
        tested_at: '2026-10-21T14:00:00Z', latency_ms: 123, match_status: 'mismatch',
        account_paused: true, notification_status: 'failed',
      } } },
    }])
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('gpt-5.6-luna')
    expect(wrapper.text()).toContain('admin.modelTrace.verdict.mismatch')
    expect(wrapper.text()).toContain('admin.modelTrace.notification.failed')
    expect(wrapper.text()).toContain('admin.modelTrace.callsPaused')
    expect(wrapper.text()).not.toContain('admin.modelTrace.probeErrorPrefix')
    wrapper.unmount()
  })

  it('shows auto-pause cooldown badge and severity verdicts on cards', async () => {
    mocks.getGlobalConfig.mockResolvedValue({ ...globalConfig, auto_recover_paused_account: true, auto_recovery_cooldown_hours: 36 })
    mocks.listMonitors.mockResolvedValue([{
      account_id: 241, account_name: 'lijy282189765@gmail.com', platform: 'openai', type: 'apikey', schedulable: false,
      auto_pause: {
        active: true,
        paused_at: '2026-12-18T09:30:00Z',
        next_probe_at: '2026-12-19T21:30:00Z',
        trigger_model: 'gpt-6.3-astra',
        expected_model: 'gpt-6.3-astra',
        detected_model: 'gpt-5.6-luna',
        severity: 'severe',
      },
      models: {
        'gpt-6.3-astra': {
          latest: {
            detected_model: 'gpt-5.6-luna', expected_model: 'gpt-6.3-astra', probability: .99,
            tested_at: '2026-12-18T09:30:00Z', latency_ms: 120, match_status: 'mismatch', mismatch_severity: 'severe',
            account_paused: true, notification_status: 'sent',
          },
        },
        'gpt-6.2-astra': {
          latest: {
            detected_model: 'gpt-6.3-astra', expected_model: 'gpt-6.2-astra', probability: .91,
            tested_at: '2026-12-18T09:30:00Z', latency_ms: 100, match_status: 'mismatch', mismatch_severity: 'minor',
            notification_status: 'sent',
          },
        },
      },
    }])
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('admin.modelTrace.autoPauseCooldownBadge')
    expect(wrapper.text()).toContain('admin.modelTrace.verdict.severeMismatch')
    expect(wrapper.text()).toContain('admin.modelTrace.verdict.minorMismatch')
    wrapper.unmount()
  })

  it('shows recovery confirmation progress badge during the 15-minute follow-up window', async () => {
    mocks.getGlobalConfig.mockResolvedValue({ ...globalConfig, auto_recover_paused_account: true, auto_recovery_cooldown_hours: 24 })
    mocks.listMonitors.mockResolvedValue([{
      account_id: 242, account_name: 'confirming@example.com', platform: 'openai', type: 'oauth', schedulable: false,
      auto_pause: {
        active: true,
        paused_at: '2026-12-21T09:30:00Z',
        next_probe_at: '2026-12-22T09:45:00Z',
        trigger_model: 'gpt-6.3-astra',
        expected_model: 'gpt-6.3-astra',
        detected_model: 'gpt-5.6-luna',
        severity: 'severe',
        recovery_confirmations: 1,
        recovery_confirm_target: 3,
        last_recovery_confirm_at: '2026-12-22T09:30:00Z',
      },
      models: {
        'gpt-6.3-astra': {
          latest: {
            detected_model: 'gpt-6.3-astra', expected_model: 'gpt-6.3-astra', probability: .98,
            tested_at: '2026-12-22T09:30:00Z', latency_ms: 110, match_status: 'match',
            recovery_confirmations: 1, recovery_confirm_target: 3,
          },
        },
      },
    }])
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('admin.modelTrace.autoPauseConfirmingBadge')
    expect(wrapper.text()).toContain('admin.modelTrace.recoveryConfirming')
    expect(wrapper.text()).not.toContain('admin.modelTrace.autoPauseCooldownBadge')
    expect(wrapper.text()).not.toContain('admin.modelTrace.callsResumed')
    wrapper.unmount()
  })

  it('searches and pages through candidates without adding them until configuration is saved', async () => {
    const wrapper = mountView()
    await flushPromises()
    await wrapper.findAll('button').find((button) => button.text().includes('admin.modelTrace.addAccount'))!.trigger('click')
    await flushPromises()
    await wrapper.get('input[type="search"]').setValue('needle')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.listAccounts).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ search: 'needle' }))
    await wrapper.findAll('button').find((button) => button.text() === 'next-page')!.trigger('click')
    await flushPromises()
    expect(mocks.listAccounts).toHaveBeenLastCalledWith(2, 20, expect.objectContaining({ search: 'needle' }))
    expect(mocks.updateAccountConfig).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('removes monitoring without deleting the upstream account', async () => {
    mocks.listMonitors.mockResolvedValue([{ account_id: 1002, account_name: 'Monitored', platform: 'openai', type: 'apikey', models: { 'gpt-5.4': {} } }])
    const wrapper = mountView()
    await flushPromises()
    await wrapper.findAll('button').find((button) => button.text() === 'admin.modelTrace.removeAccount')!.trigger('click')
    await wrapper.findAll('button').find((button) => button.text() === 'confirm-remove')!.trigger('click')
    await flushPromises()
    expect(mocks.removeAccountMonitor).toHaveBeenCalledWith(1002)
    expect(wrapper.text()).toContain('admin.modelTrace.noAccounts')
    wrapper.unmount()
  })

  it('submits a background task and displays its queue state without awaiting a result', async () => {
    mocks.listMonitors.mockResolvedValue([{ account_id: 31, account_name: 'Codex', platform: 'openai', type: 'oauth', models: { 'gpt-6-sol': {} } }])
    mocks.probeModel.mockResolvedValue({ id: 'task-1', status: 'queued', created_at: '', updated_at: '' })
    const wrapper = mountView()
    await flushPromises()
    await wrapper.findAll('button').find((button) => button.text() === 'admin.modelTrace.runProbe')!.trigger('click')
    await flushPromises()
    expect(mocks.probeModel).toHaveBeenCalledWith(31, 'gpt-6-sol')
    expect(mocks.showSuccess).toHaveBeenCalledWith('admin.modelTrace.taskSubmitted')
    const queued = wrapper.findAll('button').find((button) => button.text() === 'admin.modelTrace.queued')!
    expect(queued.attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('renders attribution and probe errors separately, then expands historical request details', async () => {
    mocks.listMonitors.mockResolvedValue([{
      account_id: 31,
      account_name: 'Codex',
      platform: 'openai',
      type: 'oauth',
      models: {
        'gpt-6-sol': {
          latest: {
            detected_model: 'gpt-6-astra',
            probability: 0.876,
            latency_ms: 321,
            tested_at: '2026-10-13T01:02:03Z',
          },
          task: {
            id: 'old-failed-task',
            status: 'failed',
            error: 'old request failed',
            created_at: '2026-10-12T01:02:03Z',
            updated_at: '2026-10-12T01:02:04Z',
          },
          history: [{
            detected_model: 'gpt-5.4',
            probability: 0.5,
            latency_ms: 210,
            tested_at: '2026-10-12T01:02:03Z',
            error: 'insufficient valid samples',
            requests: [
              {
                id: 'req-valid',
                started_at: '2026-10-12T01:02:04Z',
                endpoint: 'https://upstream.example/v1/responses',
                latency_ms: 210,
                first_token_ms: 17,
                input_tokens: 11,
                output_tokens: 22,
                usage_reported: true,
                valid_sample: true,
              },
              {
                id: 'req-failed',
                started_at: '2026-10-12T01:02:05Z',
                endpoint: 'https://upstream.example/v1/responses',
                latency_ms: 12,
                input_tokens: 0,
                output_tokens: 0,
                usage_reported: false,
                valid_sample: false,
                error: 'upstream 429',
              },
            ],
          }],
        },
        'gpt-5.4': {
          latest: {
            detected_model: 'Unknown',
            probability: 0,
            latency_ms: 0,
            tested_at: '2026-10-13T01:02:03Z',
            error: 'request deadline exceeded',
          },
        },
      },
    }])

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('gpt-6-astra')
    expect(wrapper.text()).not.toContain('old request failed')
    expect(wrapper.text()).toContain('87.6%')
    expect(wrapper.text()).toContain('321 ms')
    expect(wrapper.text()).toContain('admin.modelTrace.probeErrorPrefix')

    const historyButton = wrapper.findAll('button').find((button) => (
      button.text().includes('admin.modelTrace.history') && button.text().includes('(2)')
    ))
    expect(historyButton).toBeDefined()
    await historyButton!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('gpt-5.4')
    expect(wrapper.text()).toContain('insufficient valid samples')
    expect(wrapper.text()).toContain('admin.modelTrace.requestCount')

    const requestToggle = wrapper.findAll('button').find((button) => button.text().includes('admin.modelTrace.requestCount'))
    expect(requestToggle).toBeDefined()
    await requestToggle!.trigger('click')
    await flushPromises()

    expect(requestToggle!.attributes('aria-expanded')).toBe('true')
    expect(wrapper.text()).toContain('https://upstream.example/v1/responses')
    expect(wrapper.text()).toContain('req-valid')
    expect(wrapper.text()).toContain('11 / 22')
    expect(wrapper.text()).toContain('17 ms')
    expect(wrapper.text()).toContain('admin.modelTrace.validSample')
    expect(wrapper.text()).toContain('req-failed')
    expect(wrapper.text()).toContain('admin.modelTrace.requestError')
    expect(wrapper.text()).toContain('upstream 429')
    wrapper.unmount()
  })

  it('shows notification status alongside probe errors in history dialog', async () => {
    mocks.listMonitors.mockResolvedValue([{
      account_id: 241,
      account_name: 'Overloaded account',
      platform: 'openai',
      type: 'apikey',
      models: {
        'gpt-6.2-sol': {
          latest: {
            detected_model: 'Unknown',
            detector: 'lm-detector',
            probability: 0,
            probability_status: 'unavailable',
            latency_ms: 9166,
            tested_at: '2026-12-10T22:00:09Z',
            error: 'ModelTrace account request failed (server_is_overloaded)',
            match_status: 'inconclusive',
            notification_status: 'sent',
          },
        },
      },
    }])
    const wrapper = mountView()
    await flushPromises()
    const historyButton = wrapper.findAll('button').find((button) => button.text().includes('admin.modelTrace.history'))
    expect(historyButton).toBeDefined()
    await historyButton!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('ModelTrace account request failed (server_is_overloaded)')
    expect(wrapper.text()).toContain('admin.modelTrace.notification.sent')
    wrapper.unmount()
  })

  it('rolls back the periodic switch when saving the setting fails', async () => {
    mocks.updateGlobalConfig.mockRejectedValueOnce(new Error('network unavailable'))
    const wrapper = mountView()
    await flushPromises()

    const toggle = wrapper.get('input[type="checkbox"]')
    await toggle.setValue(true)
    await flushPromises()

    expect(mocks.updateGlobalConfig).toHaveBeenCalledWith(expect.objectContaining({
      enabled: true,
      probe_count: 3,
      interval_seconds: 1,
      reasoning_effort: 'low',
      cron_expression: '*/30 * * * *',
    }))
    expect((toggle.element as HTMLInputElement).checked).toBe(false)
    expect(mocks.showError).toHaveBeenCalled()
    wrapper.unmount()
  })

  it('stops periodic monitor polling after the view is unmounted', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const wrapper = mountView()
    try {
      await flushPromises()
      expect(mocks.listMonitors).toHaveBeenCalledTimes(1)

      await vi.advanceTimersByTimeAsync(5000)
      await flushPromises()
      expect(mocks.listMonitors).toHaveBeenCalledTimes(2)

      wrapper.unmount()
      await vi.advanceTimersByTimeAsync(10000)
      await flushPromises()
      expect(mocks.listMonitors).toHaveBeenCalledTimes(2)
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  it('renders local/external direct accounts with account names, history dialog, and record removal', async () => {
    mocks.listExternalMonitors.mockResolvedValue([{
      target_id: 'macbook-codex-main',
      account_label: '本地Mac-Codex直连号',
      source_host: 'MacBook-Pro.local',
      last_run_at: '2026-12-31T15:34:37Z',
      models: {
        'gpt-6.3-astra': {
          reasoning_effort: 'low',
          latest: {
            detected_model: 'gpt-6.3-astra',
            detector: 'lm-detector',
            expected_model: 'gpt-6.3-astra',
            probability: 0.998,
            probability_status: 'reference_calibrated',
            latency_ms: 61634,
            tested_at: '2026-12-31T15:34:37Z',
            match_status: 'match',
            requests: [
              {
                id: 'probe-1',
                started_at: '2026-12-31T15:33:26Z',
                latency_ms: 19891,
                input_tokens: 0,
                output_tokens: 0,
                usage_reported: false,
                valid_sample: true,
              },
            ],
          },
          history: [
            {
              detected_model: 'gpt-6-astra',
              detector: 'lm-detector',
              expected_model: 'gpt-6.3-astra',
              probability: 0.912,
              probability_status: 'reference_calibrated',
              latency_ms: 58000,
              tested_at: '2026-12-31T15:03:24Z',
              match_status: 'mismatch',
              mismatch_severity: 'minor',
              notification_status: 'sent',
            },
          ],
        },
      },
    }])

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('admin.modelTrace.externalTitle')
    expect(wrapper.text()).toContain('本地Mac-Codex直连号')
    expect(wrapper.text()).toContain('#macbook-codex-main')
    expect(wrapper.text()).toContain('gpt-6.3-astra')
    expect(wrapper.text()).toContain('99.8%')
    expect(wrapper.text()).toContain('61634 ms')
    expect(wrapper.text()).toContain('admin.modelTrace.externalAccountsSummary')

    const historyButton = wrapper.findAll('button').find((button) => (
      button.text().includes('admin.modelTrace.history') && button.text().includes('(2)')
    ))
    expect(historyButton).toBeDefined()
    await historyButton!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('gpt-6-astra')
    expect(wrapper.text()).toContain('admin.modelTrace.verdict.minorMismatch')
    expect(wrapper.text()).toContain('admin.modelTrace.notification.sent')

    const closeBtn = wrapper.findAll('button').find((button) => button.text() === 'close-dialog')
    await closeBtn!.trigger('click')
    await flushPromises()

    const removeBtn = wrapper.findAll('button').find((button) => button.text() === 'admin.modelTrace.externalRemove')
    expect(removeBtn).toBeDefined()
    await removeBtn!.trigger('click')
    await wrapper.findAll('button').find((button) => button.text() === 'confirm-remove')!.trigger('click')
    await flushPromises()

    expect(mocks.deleteExternalMonitor).toHaveBeenCalledWith('macbook-codex-main')
    expect(mocks.showSuccess).toHaveBeenCalledWith('admin.modelTrace.externalRemoved')
    expect(wrapper.text()).toContain('admin.modelTrace.externalEmpty')
    wrapper.unmount()
  })
})

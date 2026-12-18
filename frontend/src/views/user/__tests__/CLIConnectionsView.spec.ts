import { flushPromises, mount } from '@vue/test-utils'
import { ref } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import CLIConnectionsView from '../CLIConnectionsView.vue'
import zhCLI from '@/i18n/locales/zh/fork/cli'
import enCLI from '@/i18n/locales/en/fork/cli'
import type { CLIGrant } from '@/api/cli'

const { listGrants, revokeGrant, showSuccess, copyToClipboard, copiedRef } = vi.hoisted(() => ({
  listGrants: vi.fn(),
  revokeGrant: vi.fn(),
  showSuccess: vi.fn(),
  copyToClipboard: vi.fn(),
  copiedRef: { value: false }
}))

vi.mock('@/api/cli', () => ({ cliAPI: { listGrants, revokeGrant } }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess }) }))
vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard, copied: ref(copiedRef.value) })
}))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key, locale: ref('zh') })
}))
vi.mock('@/utils/format', () => ({ formatDate: (value: string) => value }))

const activeGrant: CLIGrant = {
  id: 'grant-1',
  client_id: 'sub2_cli',
  client_name: 'Sub2 Creative CLI',
  device_name: 'Studio MacBook',
  scopes: ['account:read', 'canvas:read'],
  created_at: '2026-12-09T10:00:00Z',
  expires_at: '2027-01-08T10:00:00Z',
  last_used_at: '2026-12-09T12:00:00Z',
  revoked_at: null,
  invalidated: false
}

beforeEach(() => {
  vi.clearAllMocks()
  copiedRef.value = false
  listGrants.mockResolvedValue([activeGrant])
  revokeGrant.mockResolvedValue({ revoked: true })
  copyToClipboard.mockResolvedValue(true)
})

describe('CLIConnectionsView', () => {
  it('renders a single copy-for-AI prompt linking to /cli/skill.md without manual login steps', async () => {
    const wrapper = mount(CLIConnectionsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          Icon: true,
          RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' },
          BaseDialog: {
            props: ['show'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>'
          }
        }
      }
    })
    await flushPromises()

    const expectedSkillUrl = `${window.location.origin}/cli/skill.md`
    const promptEl = wrapper.get('[data-testid="cli-handoff-prompt"]')
    expect(promptEl.text()).toContain(expectedSkillUrl)
    expect(promptEl.text()).toContain('TTAPI CLI')
    expect(promptEl.text().toLowerCase()).not.toContain('sub2')
    expect(wrapper.findAll('.cli-launch-card')).toHaveLength(1)
    expect(wrapper.findAll('[data-testid="copy-cli-handoff"]')).toHaveLength(1)
    expect(wrapper.find('[data-testid="copy-cli-studio-handoff"]').exists()).toBe(false)
    expect(wrapper.find('input#cli-login-command').exists()).toBe(false)
    expect(wrapper.find('ol').exists()).toBe(false)

    const previewLink = wrapper.get('[data-testid="preview-cli-skill"]')
    expect(previewLink.attributes('href')).toBe(expectedSkillUrl)

    await wrapper.get('[data-testid="copy-cli-handoff"]').trigger('click')
    await flushPromises()
    expect(copyToClipboard).toHaveBeenCalledWith(promptEl.text(), 'cli.copiedForAI')
  })

  it('lists authorized CLI devices without technical scope pills and revokes after confirmation', async () => {
    const revokedGrant: CLIGrant = {
      ...activeGrant,
      id: 'grant-old',
      device_name: 'Old MacBook',
      revoked_at: '2026-12-08T10:00:00Z'
    }
    listGrants.mockResolvedValue([activeGrant, revokedGrant])

    const wrapper = mount(CLIConnectionsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          Icon: true,
          RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' },
          BaseDialog: {
            props: ['show'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>'
          }
        }
      }
    })
    await flushPromises()

    expect(listGrants).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('Studio MacBook')
    expect(wrapper.text()).not.toContain('account:read')
    expect(wrapper.text()).not.toContain('canvas:read')
    expect(wrapper.find('[data-testid="cli-history-grants"]').exists()).toBe(true)

    await wrapper.get('[data-grant-id="grant-1"] button').trigger('click')
    await wrapper.get('[data-testid="confirm-revoke"]').trigger('click')
    await flushPromises()

    expect(revokeGrant).toHaveBeenCalledWith('grant-1')
    expect(showSuccess).toHaveBeenCalledWith('cli.revokeSuccess')
    expect(listGrants).toHaveBeenCalledTimes(2)
  })

  it('switches cinematic showcase scenes via tabs and carousel arrows and copies scene prompts', async () => {
    const wrapper = mount(CLIConnectionsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          Icon: true,
          RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' },
          BaseDialog: {
            props: ['show'],
            template: '<div v-if="show"><slot /><slot name="footer" /></div>'
          }
        }
      }
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="cli-scene-slide-video"]').classes()).toContain('is-active')
    expect(wrapper.get('[data-testid="cli-scene-slide-image"]').classes()).toContain('is-next')

    await wrapper.get('[data-testid="cli-carousel-next"]').trigger('click')
    expect(wrapper.get('[data-testid="cli-scene-slide-image"]').classes()).toContain('is-active')
    expect(wrapper.get('[data-testid="cli-scene-slide-video"]').classes()).toContain('is-prev')

    await wrapper.get('[data-testid="cli-scene-tab-canvas"]').trigger('click')
    expect(wrapper.get('[data-testid="cli-scene-slide-canvas"]').classes()).toContain('is-active')

    await wrapper.get('[data-testid="cli-scene-copy-canvas"]').trigger('click')
    expect(copyToClipboard).toHaveBeenCalledWith('cli.sceneCanvasPrompt', 'cli.showcaseCopiedPrompt')
  })

  it('avoids hardcoded static prices in showcase scene price labels', () => {
    const priceKeys = [
      'sceneVideoPrice',
      'sceneImagePrice',
      'sceneAudioPrice',
      'sceneCanvasPrice'
    ] as const
    for (const localeObj of [zhCLI, enCLI]) {
      for (const key of priceKeys) {
        expect(localeObj[key]).not.toMatch(/[¥$]\s*\d/)
      }
    }
  })
})

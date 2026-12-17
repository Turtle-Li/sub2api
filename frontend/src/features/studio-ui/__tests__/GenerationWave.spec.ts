import React, { act } from 'react'
import { createRoot } from 'react-dom/client'
import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import GenerationWaveVue from '../GenerationWave.vue'
import GenerationWaveReact from '../GenerationWave'
import {
  __getActiveGenerationWaveCountForTest,
  hashWaveSeed,
  mountGenerationWave,
  resolveWaveSurface,
} from '../generationWaveEngine'

vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)

function createMock2dContext() {
  return {
    globalAlpha: 1,
    fillStyle: '',
    save: vi.fn(),
    restore: vi.fn(),
    scale: vi.fn(),
    fillRect: vi.fn(),
    drawImage: vi.fn(),
    createLinearGradient: vi.fn(() => ({ addColorStop: vi.fn() })),
    createRadialGradient: vi.fn(() => ({ addColorStop: vi.fn() })),
  } as unknown as CanvasRenderingContext2D
}

let getContextSpy: ReturnType<typeof vi.spyOn> | null = null

beforeEach(() => {
  document.documentElement.classList.remove('dark')
  document.documentElement.removeAttribute('data-theme')
})

afterEach(() => {
  getContextSpy?.mockRestore()
  getContextSpy = null
  document.documentElement.classList.remove('dark')
  document.documentElement.removeAttribute('data-theme')
  document.body.replaceChildren()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
})

describe('generationWaveEngine & shared wrappers', () => {
  it('hashes task seeds deterministically with distinct phase offsets', () => {
    const a1 = hashWaveSeed('job-a/item-1')
    const a2 = hashWaveSeed('job-a/item-1')
    const b = hashWaveSeed('job-b/item-2')
    expect(a1).toBe(a2)
    expect(a1).not.toBe(b)
    expect(a1).toBeGreaterThanOrEqual(0)
    expect(a1).toBeLessThan(Math.PI * 2)
  })

  it('resolves auto surface from document dark mode while honoring explicit overrides', () => {
    expect(resolveWaveSurface('auto')).toBe('light')
    expect(resolveWaveSurface('dark')).toBe('dark')
    expect(resolveWaveSurface('light')).toBe('light')

    document.documentElement.classList.add('dark')
    expect(resolveWaveSurface('auto')).toBe('dark')
    expect(resolveWaveSurface('light')).toBe('light')
  })

  it('renders an initial frame, cleans up active scheduler instances on destroy, and honors reduced motion', () => {
    const mockCtx = createMock2dContext()
    getContextSpy = vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(mockCtx)
    const rafSpy = vi.spyOn(window, 'requestAnimationFrame').mockImplementation(() => 1)
    vi.spyOn(window, 'matchMedia').mockImplementation((query: string) => ({
      matches: query.includes('prefers-reduced-motion'),
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }))

    const canvas = document.createElement('canvas')
    const controller = mountGenerationWave(canvas, { mode: 'running', surface: 'auto', seed: 'task-1' })
    expect(__getActiveGenerationWaveCountForTest()).toBe(1)
    expect((mockCtx.fillRect as ReturnType<typeof vi.fn>).mock.calls.length).toBeGreaterThan(0)
    // Reduced motion renders a crisp static frame without starting an animation loop
    expect(rafSpy).not.toHaveBeenCalled()

    controller.update({ mode: 'queued', surface: 'dark' })
    controller.destroy()
    expect(__getActiveGenerationWaveCountForTest()).toBe(0)
  })

  it('mounts and unmounts the Vue wrapper cleanly with decorative aria attributes', () => {
    const mockCtx = createMock2dContext()
    getContextSpy = vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(mockCtx)
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation(() => 1)

    const wrapper = mount(GenerationWaveVue, {
      props: { mode: 'queued', surface: 'dark', density: 'compact', seed: 'vid-42' },
    })
    const root = wrapper.get('[data-generation-wave]')
    expect(root.attributes('aria-hidden')).toBe('true')
    expect(root.attributes('data-mode')).toBe('queued')
    expect(root.attributes('data-surface')).toBe('dark')
    expect(root.attributes('data-density')).toBe('compact')
    expect(__getActiveGenerationWaveCountForTest()).toBe(1)

    wrapper.unmount()
    expect(__getActiveGenerationWaveCountForTest()).toBe(0)
  })

  it('mounts and unmounts the React wrapper cleanly with prop updates', async () => {
    const mockCtx = createMock2dContext()
    getContextSpy = vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(mockCtx)
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation(() => 1)

    const host = document.createElement('div')
    document.body.append(host)
    const root = createRoot(host)

    await act(async () => {
      root.render(React.createElement(GenerationWaveReact, { mode: 'running', density: 'stage', seed: 'img-9' }))
    })
    const waveEl = host.querySelector<HTMLElement>('[data-generation-wave]')!
    expect(waveEl).not.toBeNull()
    expect(waveEl.getAttribute('aria-hidden')).toBe('true')
    expect(waveEl.dataset.mode).toBe('running')
    expect(waveEl.dataset.surface).toBe('auto')
    expect(waveEl.dataset.density).toBe('stage')
    expect(__getActiveGenerationWaveCountForTest()).toBe(1)

    await act(async () => {
      root.render(React.createElement(GenerationWaveReact, { mode: 'loading', density: 'normal', seed: 'img-9' }))
    })
    expect(waveEl.dataset.mode).toBe('loading')
    expect(waveEl.dataset.density).toBe('normal')

    await act(async () => {
      root.unmount()
    })
    expect(__getActiveGenerationWaveCountForTest()).toBe(0)
  })
})

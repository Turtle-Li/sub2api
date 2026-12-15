import fs from 'node:fs'
import path from 'node:path'
import React, { act } from 'react'
import { createRoot } from 'react-dom/client'
import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { BatchImageModel } from '@/api/batchImage'
import { ModelPicker } from '@/features/image-studio/ModelPicker'
import VideoModelPicker from '@/features/video-studio/VideoModelPicker.vue'
import type { VideoModel } from '@/features/video-studio/api'

vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)

const stylesDir = path.resolve(__dirname, '..')
const sharedPickerCss = fs.readFileSync(path.join(stylesDir, 'model-picker.css'), 'utf8')

const sampleImageModels: BatchImageModel[] = [
  { id: 'gpt-image-2.5', provider: 'openai_images', object: 'model', prices: { '1K': { min: 0.25, max: 0.25 } } },
  { id: 'gemini-3-pro-image', provider: 'vertex', object: 'model', prices: { '1K': { min: 0.12, max: 0.12 } } },
]

const sampleVideoModels: VideoModel[] = [
  {
    id: 'muse-video', label: 'Muse', provider: 'muse', duration_mode: 'automatic',
    min_seconds: 6, max_seconds: 6, default_seconds: 6, sizes: ['16:9'],
    supports_frames: false, supports_seed: false, max_references: 10,
    quotes: { 6: 1.5 }, currency: 'CNY', quote_id: 'c'.repeat(64),
  },
  {
    id: 'minimax/h3', label: 'H3', provider: 'h3',
    min_seconds: 4, max_seconds: 15, default_seconds: 5, sizes: ['1344x768', '768x1344'],
    supports_frames: true, supports_seed: false, max_references: 10,
    quotes: { 5: 1.25 }, currency: 'CNY', quote_id: 'a'.repeat(64),
  },
  {
    id: 'kling-video-v3', label: '可灵 3.0', provider: 'kling',
    min_seconds: 5, max_seconds: 15, default_seconds: 5, sizes: ['1280x720'],
    supports_frames: true, supports_seed: false, max_references: 0,
    quotes: { 5: 1.6 }, currency: 'CNY', quote_id: 'k'.repeat(64),
  },
]

let cleanup = () => {}
afterEach(() => {
  cleanup()
  cleanup = () => {}
  document.body.replaceChildren()
})

describe('shared Liquid Glass dropdown model picker contract (React + Vue)', () => {
  it('renders anchored Liquid Glass dropdown panels with compact 19px info icons and click-to-select across React and Vue', async () => {
    const imageHost = document.createElement('div')
    document.body.append(imageHost)
    const reactRoot = createRoot(imageHost)
    const onImageChange = vi.fn()
    const videoWrapper = mount(VideoModelPicker, {
      props: { models: sampleVideoModels, mobile: false },
      attachTo: document.body,
    })
    cleanup = () => {
      act(() => reactRoot.unmount())
      videoWrapper.unmount()
      imageHost.remove()
    }

    await act(async () => {
      reactRoot.render(
        React.createElement(ModelPicker, {
          models: sampleImageModels,
          value: 'vertex:gemini-3-pro-image',
          size: '1K',
          disabled: false,
          onChange: onImageChange,
        }),
      )
    })

    const imageTrigger = imageHost.querySelector<HTMLButtonElement>('button.mp-trigger')!
    expect(imageTrigger.getAttribute('data-model-theme')).toBe('gemini')
    expect(imageTrigger.querySelector('.mp-trigger-price')?.textContent).toContain('0.12')
    expect(imageHost.querySelector('.studio-model-current-price')).toBeNull()

    await act(async () => imageTrigger.click())
    const imageDropdown = document.body.querySelector('.mp-dropdown')!
    expect(imageDropdown).not.toBeNull()
    const imageOption = imageDropdown.querySelector<HTMLElement>('[role="option"]')!
    expect(imageOption.getAttribute('data-model-theme')).toBe('gemini')
    expect(imageOption.querySelector('.mp-info-btn')).not.toBeNull()

    const imageInfoBtn = imageDropdown.querySelector<HTMLButtonElement>('button.mp-info-btn')!
    await act(async () => imageInfoBtn.click())
    expect(document.body.querySelector('.mp-detail-popover')?.getAttribute('data-model-theme')).toBe('gemini')
    await act(async () => imageInfoBtn.click())
    expect(document.body.querySelector('.mp-detail-popover')).toBeNull()

    await act(async () => imageOption.click())
    expect(onImageChange).toHaveBeenCalledWith('vertex:gemini-3-pro-image')
    expect(document.body.querySelector('.mp-dropdown')).toBeNull()

    const opener = document.createElement('button')
    document.body.append(opener)
    await (videoWrapper.vm as InstanceType<typeof VideoModelPicker>).open(sampleVideoModels[0]!, opener)
    const videoDropdown = document.body.querySelector('.mp-dropdown')!
    expect(videoDropdown).not.toBeNull()
    expect(videoDropdown.classList.contains('is-single-col')).toBe(false)
    const videoBrands = Array.from(videoDropdown.querySelectorAll<HTMLButtonElement>('.mp-families .mp-family-btn'))
    expect(videoBrands.map(n => n.getAttribute('data-model-theme'))).toEqual(['muse', 'minimax', 'kling'])
    expect(videoBrands[0]!.getAttribute('aria-pressed')).toBe('true')
    const initialVideoOptions = Array.from(videoDropdown.querySelectorAll<HTMLElement>('[role="option"]'))
    expect(initialVideoOptions.map(n => n.getAttribute('data-model-theme'))).toEqual(['muse'])
    videoBrands[2]!.click()
    await videoWrapper.vm.$nextTick()
    const klingOptions = Array.from(videoDropdown.querySelectorAll<HTMLElement>('[role="option"]'))
    expect(klingOptions.map(n => n.getAttribute('data-model-theme'))).toEqual(['kling'])
    await klingOptions[0]!.click()
    expect(videoWrapper.emitted('choose')?.[0]?.[0]).toMatchObject({ id: 'kling-video-v3' })
  })

  it('defines Liquid Glass tokens, 16px inline info button sizing, and light/dark themes for all model families', () => {
    expect(sharedPickerCss).toContain('backdrop-filter: blur(28px) saturate(190%)')
    expect(sharedPickerCss).toMatch(/\.mp-info-btn\s*\{[^}]*width:\s*16px;[^}]*height:\s*16px;/s)
    expect(sharedPickerCss).toContain(':is(.image-studio, .video-studio) button.mp-trigger')
    for (const theme of ['gemini', 'openai', 'seedream', 'wan', 'muse', 'minimax', 'h3-fast', 'kling', 'hunyuan']) {
      expect(sharedPickerCss).toContain(`[data-model-theme="${theme}"]`)
      expect(sharedPickerCss).toContain(`.dark [data-model-theme="${theme}"]`)
    }
  })
})

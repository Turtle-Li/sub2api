import React, { act } from 'react'
import { createRoot } from 'react-dom/client'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { BatchImageModel } from '@/api/batchImage'
import { ModelPicker, modelBadge, modelPrice } from '../ModelPicker'

vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)

const first: BatchImageModel = { id: 'image-a', provider: 'openai_images', object: 'model', prices: { '1K': { min: 0.25, max: 0.25 }, '2K': { min: 0.5, max: 0.75 } } }
const second: BatchImageModel = { id: 'image-b', provider: 'openai_images', object: 'model' }
const third: BatchImageModel = { id: 'gemini-image', provider: 'vertex', object: 'model' }
let cleanup = () => {}
afterEach(() => { cleanup(); cleanup = () => {}; document.body.replaceChildren() })

describe('image model selection (Liquid Glass dropdown)', () => {
  it.each([true, false])('keeps model help and options in the correct interaction layer (modal: %s)', async modal => {
    const sheet = document.createElement('dialog')
    sheet.open = true
    if (modal) sheet.setAttribute('aria-modal', 'true')
    const host = document.createElement('div')
    sheet.append(host); document.body.append(sheet)
    const root = createRoot(host)
    cleanup = () => { act(() => root.unmount()); sheet.remove() }
    await act(async () => root.render(<ModelPicker models={[first]} value="openai_images:image-a" size="1K" disabled={false} onChange={vi.fn()} />))
    const layer = modal ? sheet : document.body
    await act(async () => host.querySelector<HTMLElement>('.mp-trigger-info-btn')!.click())
    expect(layer.querySelector(':scope > .mp-detail-popover')).not.toBeNull()
    await act(async () => layer.querySelector<HTMLButtonElement>('.mp-detail-close')!.click())
    await act(async () => host.querySelector<HTMLButtonElement>('.mp-trigger')!.click())
    expect(layer.querySelector(':scope > .mp-dropdown [role="option"]')).not.toBeNull()
  })

  it.each(['gemini-3-pro-image', 'gemini-3.1-flash-image'])('collapses legacy %s aliases with omitted capabilities and preserves a real capability difference', async id => {
    const stable: BatchImageModel = { id, provider: 'vertex', object: 'model', prices: { '1K': { min: .5692, max: .5692 } } }
    const preview = { ...stable, id: `${id}-preview` }
    const host = document.createElement('div'); document.body.append(host)
    const root = createRoot(host), change = vi.fn()
    cleanup = () => { act(() => root.unmount()); host.remove() }
    await act(async () => root.render(<ModelPicker models={[preview, stable]} value={`vertex:${preview.id}`} size="1K" disabled={false} onChange={change} />))
    await act(async () => host.querySelector<HTMLButtonElement>('button[aria-haspopup="dialog"]')?.click())
    expect(document.body.querySelectorAll('[role="option"]')).toHaveLength(1)
    expect(document.body.querySelector('[role="option"] strong')?.textContent).toBe(id)
    expect(change).not.toHaveBeenCalled()
    const capabilities = { image_sizes: ['1K'], aspect_ratios: ['1:1'], default_image_size: '1K', default_aspect_ratio: '1:1', max_reference_images: 4, response_mime_types: ['image/png'] }
    await act(async () => root.render(<ModelPicker models={[preview, { ...stable, capabilities }]} value={`vertex:${preview.id}`} size="1K" disabled={false} onChange={change} />))
    expect(document.body.querySelectorAll('[role="option"]')).toHaveLength(2)
  })

  it('shows one option for equivalent Gemini preview aliases but preserves price differences', async () => {
    const capabilities = { image_sizes: ['1K'], aspect_ratios: ['1:1'], default_image_size: '1K', default_aspect_ratio: '1:1', max_reference_images: 14, response_mime_types: ['image/png'] }
    const stable: BatchImageModel = { id: 'gemini-3-pro-image', provider: 'vertex', object: 'model', capabilities, prices: { '1K': { min: .1, max: .1 } } }
    const preview = { ...stable, id: `${stable.id}-preview` }
    const host = document.createElement('div'); document.body.append(host)
    const root = createRoot(host)
    cleanup = () => { act(() => root.unmount()); host.remove() }
    await act(async () => root.render(<ModelPicker models={[preview, stable]} value="vertex:gemini-3-pro-image" size="1K" disabled={false} onChange={vi.fn()} />))
    await act(async () => host.querySelector<HTMLButtonElement>('button[aria-haspopup="dialog"]')?.click())
    expect(document.body.querySelectorAll('[role="option"]')).toHaveLength(1)
    expect(document.body.querySelector('[role="option"] strong')?.textContent).toBe(stable.id)
    await act(async () => root.render(<ModelPicker models={[{ ...preview, prices: { '1K': { min: .2, max: .2 } } }, stable]} value="vertex:gemini-3-pro-image" size="1K" disabled={false} onChange={vi.fn()} />))
    expect(document.body.querySelectorAll('[role="option"]')).toHaveLength(2)
  })

  it('uses the selected resolution, shows account ranges and multiplies a batch estimate', () => {
    expect(modelPrice(first, '2K', 3)).toBe('1.5–2.25')
    expect(modelPrice(first, '1K')).toBe('0.25')
    expect(modelPrice(first, '4K')).toBe('价格待配置')
    expect(modelPrice({ ...first, prices: { '1K': { min: 0, max: 0 } } }, '1K')).toBe('0')
  })

  it('groups models by platform in anchored dropdown and selects immediately on click', async () => {
    const host = document.createElement('div'); document.body.append(host)
    const root = createRoot(host), change = vi.fn()
    cleanup = () => { act(() => root.unmount()); host.remove() }
    await act(async () => root.render(<ModelPicker models={[first, second, third]} value="openai_images:image-a" size="1K" disabled={false} onChange={change} />))
    const trigger = host.querySelector<HTMLButtonElement>('button[aria-haspopup="dialog"]')!
    expect(trigger.querySelector('.mp-trigger-price')?.textContent).toContain('0.25')
    await act(async () => trigger.click())

    const dropdown = document.body.querySelector('.mp-dropdown')!
    expect(Array.from(dropdown.querySelectorAll('.mp-family-count')).map(c => Number(c.textContent)).sort()).toEqual([0, 0, 1, 2])
    const options = dropdown.querySelectorAll<HTMLButtonElement>('[role="option"]')
    expect(options).toHaveLength(2)
    expect(options[0]?.textContent).toContain('点/张')
    expect(options[1]?.textContent).toContain('价格待配置')

    const infoButtons = dropdown.querySelectorAll<HTMLButtonElement>('button.mp-info-btn')
    expect(infoButtons).toHaveLength(2)
    await act(async () => infoButtons[1]?.click())
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).toContain('image-b')
    await act(async () => { window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })) })
    expect(document.body.querySelector('.mp-detail-popover')).toBeNull()
    expect(document.body.querySelector('.mp-dropdown')).not.toBeNull()

    await act(async () => options[1]?.click())
    expect(change).toHaveBeenCalledWith('openai_images:image-b')
    expect(document.body.querySelector('.mp-dropdown')).toBeNull()
  })

  it('keeps outer trigger price-only, displays original/discount/current price inside dropdown, and keeps official source inside info popover', async () => {
    const host = document.createElement('div'); document.body.append(host)
    const root = createRoot(host)
    cleanup = () => { act(() => root.unmount()); host.remove() }
    const reference = { amount: 1, currency: 'CNY', unit: 'image', source_name: '测试官方价表', source_url: 'https://example.test/pricing', verified_on: '2026-11-22' } as const
    const model = { ...first, official_prices: { '2K': reference } }
    await act(async () => root.render(<ModelPicker models={[model]} value="openai_images:image-a" size="2K" disabled={false} onChange={vi.fn()} />))

    // Outer trigger shows current price only — no discount badge or bulky external card, and hosts inline '?' detail trigger
    expect(host.querySelector('.studio-model-current-price')).toBeNull()
    expect(host.querySelector('.mp-trigger-price')?.textContent).toContain('0.5–0.75')
    expect(host.querySelector('.mp-trigger .mp-discount-pill')).toBeNull()
    const triggerInfoBtn = host.querySelector<HTMLElement>('.mp-trigger .mp-trigger-info-btn')
    expect(triggerInfoBtn).not.toBeNull()
    await act(async () => triggerInfoBtn?.click())
    expect(document.body.querySelector('.mp-dropdown')).toBeNull()
    expect(document.body.querySelector('.mp-detail-popover')?.textContent).toContain('¥1.00/张')
    await act(async () => triggerInfoBtn?.click())
    expect(document.body.querySelector('.mp-detail-popover')).toBeNull()

    // Dropdown card displays current price + strikethrough original price + discount pill
    await act(async () => host.querySelector<HTMLButtonElement>('button.mp-trigger')?.click())
    expect(document.body.querySelector('.mp-dropdown .mp-card-strike')?.textContent).toBe('¥1.00')
    expect(document.body.querySelector('.mp-dropdown .mp-discount-pill')?.textContent).toBe('5–7.5 折')
    await act(async () => document.body.querySelector<HTMLButtonElement>('button.mp-info-btn')?.click())
    const detail = document.body.querySelector('.mp-detail-popover')
    expect(detail?.textContent).toContain('¥1.00/张')
    expect(detail?.querySelector('a')?.getAttribute('href')).toBe(reference.source_url)
  })

  it('formats platform marks and concise model short names for gallery cards', () => {
    expect(modelBadge('vertex', 'gemini-3.1-pro-image')).toMatchObject({ key: 'gemini', mark: 'G', label: '3.1 Pro' })
    expect(modelBadge('gemini_api', 'gemini-3.1-flash-lite-image')).toMatchObject({ key: 'gemini', mark: 'G', label: '3.1 Lite' })
    expect(modelBadge('openai_images', 'gpt-image-2.5')).toMatchObject({ key: 'openai', mark: 'O', label: 'GPT 2.5' })
    expect(modelBadge('seedream_images', 'doubao-seedream-5-5')).toMatchObject({ key: 'seedream', mark: 'S', label: '5.5' })
    expect(modelBadge('seedream_images', 'doubao-seedream-5-0-pro-260628')).toMatchObject({ key: 'seedream', mark: 'S', label: '5.0 Pro' })
    expect(modelBadge('wan_images', 'wan2.7-image-pro')).toMatchObject({ key: 'wan', mark: 'W', label: '2.7 Pro' })
    expect(modelBadge('muse_images', 'muse-image')).toMatchObject({ key: 'muse', mark: 'M', label: 'Muse' })
    expect(modelBadge('workbuddy_images', 'cn:hunyuan-image-alpha-edit')).toMatchObject({ key: 'hunyuan', mark: 'H', label: 'Alpha Edit' })
  })

  it('keeps distinct provider:id entries separate and omits internal routing copy', async () => {
    const vertexModel: BatchImageModel = {
      id: 'gemini-3-pro-image', provider: 'vertex', object: 'model',
      capabilities: { image_sizes: ['1K', '2K', '4K'], aspect_ratios: ['1:1', '16:9'], default_image_size: '1K', default_aspect_ratio: '1:1', max_reference_images: 14, response_mime_types: ['image/png'] },
      prices: { '1K': { min: 0.12, max: 0.12 } },
    }
    const apiModel: BatchImageModel = {
      id: 'gemini-3-pro-image', provider: 'gemini_api', object: 'model',
      capabilities: { image_sizes: ['1K', '2K'], aspect_ratios: ['1:1'], default_image_size: '1K', default_aspect_ratio: '1:1', max_reference_images: 4, response_mime_types: ['image/png'] },
      prices: { '1K': { min: 0.28, max: 0.28 } },
    }
    const change = vi.fn()
    const host = document.createElement('div'); document.body.append(host)
    const root = createRoot(host)
    cleanup = () => { act(() => root.unmount()); host.remove() }
    await act(async () => root.render(<ModelPicker models={[vertexModel, apiModel]} value="vertex:gemini-3-pro-image" size="1K" disabled={false} onChange={change} />))
    await act(async () => host.querySelector<HTMLButtonElement>('button[aria-label="图片模型"]')?.click())
    const options = Array.from(document.body.querySelectorAll<HTMLButtonElement>('[role="option"]'))
    expect(options).toHaveLength(2)
    expect(document.body.textContent).not.toMatch(/Google Vertex|vertex|gemini_api|线路 1|线路 2|路由|API Key|分组|服务渠道/)
    await act(async () => options[1]?.click())
    expect(change).toHaveBeenCalledWith('gemini_api:gemini-3-pro-image')
  })

  it('shows missing native platforms without inventing selectable models', async () => {
    const host = document.createElement('div'); document.body.append(host)
    const root = createRoot(host), change = vi.fn()
    cleanup = () => { act(() => root.unmount()); host.remove() }
    await act(async () => root.render(<ModelPicker models={[]} value="" size="1K" disabled={false} onChange={change} />))
    await act(async () => host.querySelector<HTMLButtonElement>('button[aria-label="图片模型"]')?.click())
    const platforms = Array.from(document.body.querySelectorAll<HTMLButtonElement>('nav[aria-label="模型品牌"] button'))
    expect(platforms.map(b => b.textContent)).toEqual(expect.arrayContaining(['通义万相0', '豆包 Seedream0']))
    await act(async () => platforms.find(b => b.textContent?.includes('Seedream'))?.click())
    expect(document.body.textContent).toContain('确认工作台的模型和生图权限')
    expect(document.body.querySelector('[role="option"]')).toBeNull()
    expect(change).not.toHaveBeenCalled()
  })
})

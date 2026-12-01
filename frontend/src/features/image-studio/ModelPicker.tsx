import React, { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import type { BatchImageModel } from '@/api/batchImage'
import '@/styles/model-picker.css'
import { getModelThemeMeta, resolveImageModelTheme, type ModelThemeKey } from '@/features/studio-ui/modelThemes'
import { isOfficialMediaPrice, mediaDiscount, mediaPriceBasis, type OfficialMediaPrice } from '@/utils/mediaPrice'
import { modelIdentity } from './workspaceAPI'

const platforms: Readonly<Record<string, string>> = {
  gemini_api: 'Gemini', vertex: 'Gemini', openai_images: 'OpenAI',
  wan_images: '通义万相', seedream_images: '豆包 Seedream',
  muse_images: 'Muse', workbuddy_images: '腾讯混元',
}
export const modelPlatform = (provider: string) => platforms[provider] || provider
const nativePlatforms = ['wan_images', 'seedream_images'] as const

const tierWords: Readonly<Record<string, string>> = {
  pro: 'Pro', flash: 'Flash', lite: 'Lite', alpha: 'Alpha', edit: 'Edit', image: 'Image',
}

export function shortModelName(model: string, provider = ''): string {
  const raw = model.trim()
  if (!raw) return modelPlatform(provider) || 'AI'
  const cleaned = raw
    .replace(/^(?:cn|global):/i, '')
    .replace(/-image-preview$/i, '')
    .replace(/-preview$/i, '')
    .replace(/-\d{6,8}$/, '')
  if (/^gemini-/i.test(cleaned)) {
    const core = cleaned.replace(/^gemini-/i, '').replace(/-image$/i, '').replace(/flash-lite/i, 'lite')
    return core.split('-').filter(Boolean).map(p => tierWords[p.toLowerCase()] || p).join(' ')
  }
  if (/^gpt-image-/i.test(cleaned)) return `GPT ${cleaned.replace(/^gpt-image-/i, '')}`
  if (/^dall-e-/i.test(cleaned)) return `DALL·E ${cleaned.replace(/^dall-e-/i, '')}`
  if (/^(?:doubao-)?seedream-/i.test(cleaned)) {
    const core = cleaned.replace(/^(?:doubao-)?seedream-/i, '').replace(/^(\d+)-(\d+)(?=-|$)/, '$1.$2')
    return core.split('-').filter(Boolean).map(p => tierWords[p.toLowerCase()] || p).join(' ')
  }
  if (/^wan/i.test(cleaned)) {
    const core = cleaned.replace(/^wanx?-?/i, '').replace(/-image(?=-|$)/i, '')
    return core.split('-').filter(Boolean).map(p => tierWords[p.toLowerCase()] || p).join(' ')
  }
  if (/^muse(?:-image)?$/i.test(cleaned)) return 'Muse'
  if (/^(?:hunyuan-image-|hy-image-|hunyuan-)/i.test(cleaned)) {
    const core = cleaned.replace(/^(?:hunyuan-image-|hy-image-|hunyuan-)/i, '')
    return core.split('-').filter(Boolean).map(p => tierWords[p.toLowerCase()] || p).join(' ')
  }
  const fallback = cleaned.replace(/-image$/i, '') || cleaned
  return fallback.split('-').filter(Boolean).map(p => tierWords[p.toLowerCase()] || p).join(' ')
}

export function imageModelDisplayName(model: Pick<BatchImageModel, 'id' | 'provider'>): string {
  const raw = model.id.trim()
  return raw || modelPlatform(model.provider) || 'AI'
}

export function modelBadge(provider: string, model = ''): {
  readonly key: string; readonly mark: string; readonly label: string; readonly title: string
} {
  const platform = modelPlatform(provider)
  const lowerModel = model.trim().toLowerCase()
  const key = provider === 'gemini_api' || provider === 'vertex' || lowerModel.startsWith('gemini-')
    ? 'gemini'
    : provider === 'openai_images' || lowerModel.startsWith('gpt-image') || lowerModel.startsWith('dall-e')
      ? 'openai'
      : provider === 'seedream_images' || lowerModel.includes('seedream')
        ? 'seedream'
        : provider === 'wan_images' || lowerModel.startsWith('wan')
          ? 'wan'
          : provider === 'muse_images' || lowerModel.startsWith('muse')
            ? 'muse'
            : provider === 'workbuddy_images' || /(^|:)(hunyuan|hy-image)/.test(lowerModel)
              ? 'hunyuan'
              : 'generic'
  const marks: Readonly<Record<string, string>> = { gemini: 'G', openai: 'O', seedream: 'S', wan: 'W', muse: 'M', hunyuan: 'H' }
  const mark = marks[key] || (platform || model || 'AI').trim().slice(0, 1).toUpperCase()
  const label = shortModelName(model, provider)
  const title = model && platform ? `${platform} · ${model}` : model || platform || 'AI'
  return { key, mark, label, title }
}

const priceNumberFormat = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 4 })
const officialAmountFormat = new Intl.NumberFormat('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 4 })

function validOfficialImagePrice(value: unknown): value is OfficialMediaPrice {
  return isOfficialMediaPrice(value) && value.unit === 'image'
}

function canonicalOfficialPrices(model: BatchImageModel) {
  const entries = Object.entries(model.official_prices ?? {})
    .flatMap(([tier, ref]) => validOfficialImagePrice(ref)
      ? [[tier, { amount: ref.amount, currency: ref.currency, unit: ref.unit, source_name: ref.source_name, source_url: ref.source_url, verified_on: ref.verified_on }] as const]
      : [])
    .sort(([a], [b]) => a.localeCompare(b))
  return entries.length ? entries : null
}

function pickerModels(models: readonly BatchImageModel[]) {
  return models.filter(model => {
    if (!['gemini-3-pro-image-preview', 'gemini-3.1-flash-image-preview'].includes(model.id)) return true
    const stable = models.find(c => c.provider === model.provider && c.id === model.id.replace(/-preview$/, ''))
    return !stable?.prices
      || JSON.stringify(stable.capabilities ?? null) !== JSON.stringify(model.capabilities ?? null)
      || JSON.stringify(stable.prices) !== JSON.stringify(model.prices)
      || JSON.stringify(canonicalOfficialPrices(stable)) !== JSON.stringify(canonicalOfficialPrices(model))
  })
}

function resolvedPriceSize(model: BatchImageModel | undefined, size: string): string {
  return size || model?.capabilities?.default_image_size || '1K'
}

function modelPriceRange(model: BatchImageModel | undefined, size: string) {
  const price = model?.prices?.[resolvedPriceSize(model, size)]
  if (!price || !Number.isFinite(price.min) || !Number.isFinite(price.max) || price.min < 0 || price.max < price.min) return null
  return price
}

function officialComparison(model: BatchImageModel | undefined, size: string) {
  const quote = modelPriceRange(model, size)
  if (!quote) return null
  const reference = model?.official_prices?.[resolvedPriceSize(model, size)]
  if (!validOfficialImagePrice(reference)) return null
  return { reference, discount: mediaDiscount(reference.amount, quote.min, quote.max) }
}

export function modelPrice(model: BatchImageModel | undefined, size: string, count = 1): string {
  const price = modelPriceRange(model, size)
  if (!price) return '价格待配置'
  const fmt = (v: number) => priceNumberFormat.format(v * count)
  return price.min === price.max ? fmt(price.min) : `${fmt(price.min)}–${fmt(price.max)}`
}

function resolveOptionSize(model: BatchImageModel | undefined, size: string): string {
  if (!model) return size || '1K'
  return model.capabilities?.image_sizes.includes(size) ? size : model.capabilities?.default_image_size || size || '1K'
}

function imageCapabilitySummary(model: BatchImageModel, peers: readonly BatchImageModel[] = []): string {
  const caps = model.capabilities
  const parts: string[] = []
  if (caps?.image_sizes?.length) parts.push(caps.image_sizes.join('/'))
  if (caps?.max_reference_images !== undefined) {
    parts.push(caps.max_reference_images > 0 ? `最多 ${caps.max_reference_images} 张参考图` : '纯文字')
  }
  const peerAspectDiff = peers.length > 1 && new Set(peers.map(p => (p.capabilities?.aspect_ratios || []).join(','))).size > 1
  if ((!parts.length || peerAspectDiff) && caps?.aspect_ratios?.length) parts.push(`${caps.aspect_ratios.length} 种比例`)
  return parts.join(' · ') || '默认规格'
}

function brandTheme(brand: string, entries: readonly BatchImageModel[]): ModelThemeKey {
  if (entries[0]) return resolveImageModelTheme(entries[0].provider, entries[0].id)
  if (brand.includes('万相')) return 'wan'
  if (brand.includes('Seedream')) return 'seedream'
  return 'neutral'
}

function formatMimeTypes(types?: readonly string[]): string {
  return types?.length ? types.map(m => m.replace(/^image\//i, '').toUpperCase()).join(' · ') : ''
}

function ModelThemeGlyph({ theme }: { readonly theme: ModelThemeKey }) {
  const meta = getModelThemeMeta(theme)
  return <svg viewBox={meta.viewBox} fill="currentColor" aria-hidden="true" focusable="false">
    {meta.paths.map((d, i) => <path key={i} d={d} />)}
  </svg>
}

export function ModelPicker({ models, value, size, disabled, loading = false, onChange }: {
  readonly models: readonly BatchImageModel[]; readonly value: string; readonly size: string
  readonly disabled: boolean; readonly loading?: boolean; readonly onChange: (value: string) => void
}) {
  const triggerRef = useRef<HTMLButtonElement>(null)
  const triggerInfoRef = useRef<HTMLSpanElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const searchRef = useRef<HTMLInputElement>(null)
  const popoverRef = useRef<HTMLDivElement>(null)
  const infoTriggerRefs = useRef<Record<string, HTMLButtonElement | null>>({})
  const infoLeaveTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const menuId = useId()
  const popoverId = useId()
  const [open, setOpen] = useState(false)
  const [search, setSearch] = useState('')
  const [platform, setPlatform] = useState('')
  const [menuPos, setMenuPos] = useState({ top: 72, left: 16, maxHeight: 500 })
  const [infoId, setInfoId] = useState<string | null>(null)
  const [infoPinned, setInfoPinned] = useState(false)
  const [popoverPos, setPopoverPos] = useState({ top: 72, left: 16 })

  const clearInfoLeaveTimer = () => {
    if (infoLeaveTimer.current !== null) {
      clearTimeout(infoLeaveTimer.current)
      infoLeaveTimer.current = null
    }
  }

  const options = pickerModels(models)
  const original = models.find(m => modelIdentity(m) === value)
  const selected = original && !options.includes(original)
    ? options.find(m => m.provider === original.provider && m.id === original.id.replace(/-preview$/, '')) ?? original
    : original
  const selectedId = selected ? modelIdentity(selected) : ''
  const selectedTheme: ModelThemeKey = selected ? resolveImageModelTheme(selected.provider, selected.id) : 'neutral'
  const selectedDisplayName = selected ? imageModelDisplayName(selected) : ''
  const selectedBadge = selected ? modelBadge(selected.provider, selected.id) : null
  const currentSize = resolvedPriceSize(selected, size)
  const currentPrice = modelPrice(selected, size)

  const query = search.trim().toLowerCase()
  const groups = new Map<string, BatchImageModel[]>()
  for (const model of options) {
    const brand = modelPlatform(model.provider)
    const displayName = imageModelDisplayName(model)
    const capText = imageCapabilitySummary(model)
    if (query && !`${brand} ${displayName} ${capText}`.toLowerCase().includes(query)) continue
    const list = groups.get(brand) || []
    list.push(model)
    groups.set(brand, list)
  }
  if (!loading) for (const provider of nativePlatforms) {
    const brand = modelPlatform(provider)
    if (brand.toLowerCase().includes(query) && !options.some(m => m.provider === provider)) groups.set(brand, [])
  }
  const active = groups.has(platform) ? platform : groups.keys().next().value
  const visible = active ? groups.get(active) || [] : []
  const infoModel = infoId
    ? (open
      ? visible.find(m => modelIdentity(m) === infoId)
      : (options.find(m => modelIdentity(m) === infoId) ?? (selected && selectedId === infoId ? selected : null))) ?? null
    : null
  const infoIdentity = infoModel ? modelIdentity(infoModel) : ''
  const infoSize = resolveOptionSize(infoModel ?? undefined, size)
  const infoPrice = modelPrice(infoModel ?? undefined, infoSize)
  const infoComparison = officialComparison(infoModel ?? undefined, infoSize)
  const infoTheme: ModelThemeKey = infoModel ? resolveImageModelTheme(infoModel.provider, infoModel.id) : 'neutral'

  function computeMenuPos() {
    const el = triggerRef.current
    if (!el || typeof window === 'undefined') return { top: 72, left: 16, maxHeight: 500 }
    const rect = el.getBoundingClientRect()
    const margin = 12
    const gap = 8
    const menuW = Math.min(600, window.innerWidth - margin * 2)
    const left = Math.max(margin, Math.min(rect.left, window.innerWidth - menuW - margin))
    const spaceBelow = window.innerHeight - rect.bottom - gap - margin
    const spaceAbove = rect.top - gap - margin
    if (spaceBelow >= 260 || spaceBelow >= spaceAbove) {
      const top = Math.max(margin, rect.bottom + gap)
      const maxHeight = Math.max(220, Math.min(500, window.innerHeight - top - margin))
      return { top, left, maxHeight }
    }
    const maxHeight = Math.max(220, Math.min(500, spaceAbove))
    const top = Math.max(margin, rect.top - gap - maxHeight)
    return { top, left, maxHeight }
  }

  function computePopoverPos(anchor: HTMLElement | null) {
    if (!anchor || typeof window === 'undefined') return { top: 72, left: 16 }
    const rect = anchor.getBoundingClientRect()
    const margin = 12
    const popW = Math.min(328, window.innerWidth - margin * 2)
    const popH = 300
    const left = rect.right + 12 + popW <= window.innerWidth - margin
      ? rect.right + 12
      : Math.max(margin, Math.min(rect.left - popW - 12, window.innerWidth - popW - margin))
    const top = Math.max(margin, Math.min(rect.top - 10, window.innerHeight - popH - margin))
    return { top, left }
  }

  function closeInfo(restore = false) {
    clearInfoLeaveTimer()
    const prev = infoId
    setInfoId(null)
    setInfoPinned(false)
    if (restore && prev) {
      if (open) infoTriggerRefs.current[prev]?.focus()
      else triggerInfoRef.current?.focus()
    }
  }

  function closeMenu(restoreFocus = true) {
    closeInfo()
    setOpen(false)
    if (restoreFocus) triggerRef.current?.focus()
  }

  function openMenu() {
    closeInfo()
    setSearch('')
    setPlatform(selected ? modelPlatform(selected.provider) : '')
    setMenuPos(computeMenuPos())
    setOpen(true)
    requestAnimationFrame(() => searchRef.current?.focus())
  }

  function selectModel(model: BatchImageModel) {
    onChange(modelIdentity(model))
    closeMenu(true)
  }

  function handleInfoLeave(id: string, related: EventTarget | null) {
    if (infoPinned) return
    const next = related instanceof Node ? related : null
    if (next && (popoverRef.current?.contains(next) || infoTriggerRefs.current[id]?.contains(next) || triggerInfoRef.current?.contains(next))) return
    clearInfoLeaveTimer()
    infoLeaveTimer.current = setTimeout(() => {
      infoLeaveTimer.current = null
      setInfoId(curr => (curr === id ? null : curr))
    }, 140)
  }

  useEffect(() => () => clearInfoLeaveTimer(), [])

  useEffect(() => {
    if (!open && !infoId) return
    const onResize = () => {
      if (open) setMenuPos(computeMenuPos())
      if (infoId) {
        const anchor = open ? infoTriggerRefs.current[infoId] ?? null : triggerInfoRef.current
        if (anchor) setPopoverPos(computePopoverPos(anchor))
      }
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        if (infoId) { closeInfo(true); return }
        if (open) closeMenu(true)
      }
    }
    const onOutsidePointer = (e: MouseEvent) => {
      if (open || !infoId) return
      const target = e.target instanceof Node ? e.target : null
      if (target && (popoverRef.current?.contains(target) || triggerInfoRef.current?.contains(target))) return
      closeInfo()
    }
    window.addEventListener('resize', onResize)
    window.addEventListener('keydown', onKey)
    document.addEventListener('mousedown', onOutsidePointer)
    return () => {
      window.removeEventListener('resize', onResize)
      window.removeEventListener('keydown', onKey)
      document.removeEventListener('mousedown', onOutsidePointer)
    }
  }, [open, infoId])

  useEffect(() => {
    if (open && infoId && !visible.some(m => modelIdentity(m) === infoId)) {
      setInfoId(null); setInfoPinned(false)
    }
  }, [open, infoId, visible])

  const dropdownNode = (open || infoModel) && typeof document !== 'undefined' ? createPortal(
    <>
      {open && (
        <>
          <div className="mp-backdrop" onClick={() => closeMenu(true)} />
          <div
            ref={menuRef}
            id={menuId}
            role="dialog"
            aria-label="选择图片模型"
            className="mp-dropdown studio-model-dialog"
            style={{ top: `${menuPos.top}px`, left: `${menuPos.left}px`, maxHeight: `${menuPos.maxHeight}px` }}
            onClick={e => {
              const target = e.target instanceof Node ? e.target : null
              if (infoId && target && !popoverRef.current?.contains(target) && !(target instanceof Element && target.closest('.mp-info-wrap'))) {
                closeInfo()
              }
            }}
          >
        <div className="mp-search-bar">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" aria-hidden="true">
            <circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" />
          </svg>
          <input
            ref={searchRef}
            type="search"
            className="mp-search-input"
            aria-label="搜索生图模型"
            placeholder="搜索模型名称、品牌或规格…"
            value={search}
            onChange={e => setSearch(e.target.value)}
            onKeyDown={e => {
              if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && visible.length) {
                e.preventDefault()
                const items = Array.from(menuRef.current?.querySelectorAll<HTMLButtonElement>('[role="option"]') ?? [])
                items[e.key === 'ArrowDown' ? 0 : items.length - 1]?.focus()
              }
            }}
          />
        </div>

        <div className="mp-menu-body">
          <nav className="mp-families" aria-label="模型品牌">
            {[...groups].map(([name, entries]) => {
              const bTheme = brandTheme(name, entries)
              return (
                <button
                  key={name}
                  type="button"
                  className="mp-family-btn"
                  data-model-theme={bTheme}
                  aria-pressed={active === name}
                  onMouseEnter={() => { if (!infoPinned) setPlatform(name) }}
                  onClick={() => { closeInfo(); setPlatform(name) }}
                >
                  <span className="mp-family-mark" aria-hidden="true"><ModelThemeGlyph theme={bTheme} /></span>
                  <span className="mp-family-name">{name}</span>
                  <span className="mp-family-count">{entries.length}</span>
                </button>
              )
            })}
          </nav>

          {visible.length ? (
            <div
              className="mp-cards"
              role="listbox"
              aria-label="可用生图模型"
              onKeyDown={e => {
                if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return
                const items = Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>('[role="option"]'))
                const idx = items.findIndex(el => el === document.activeElement)
                if (idx < 0) return
                e.preventDefault()
                const next = e.key === 'Home' ? 0 : e.key === 'End' ? items.length - 1 : (idx + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length
                items[next]?.focus()
              }}
            >
              {visible.map(model => {
                const id = modelIdentity(model)
                const displayName = imageModelDisplayName(model)
                const optionSize = resolveOptionSize(model, size)
                const price = modelPrice(model, optionSize)
                const comp = officialComparison(model, optionSize)
                const cap = imageCapabilitySummary(model, visible.filter(c => imageModelDisplayName(c) === displayName))
                const isSelected = id === selectedId
                const isInfoOpen = infoId === id
                const optTheme = resolveImageModelTheme(model.provider, model.id)
                const ariaLabel = `${displayName}，${isSelected ? '当前模型，' : ''}${cap}，${price === '价格待配置' ? `${optionSize} 分辨率` : `${price} 点/张`}${comp?.discount ? `，${comp.discount}` : ''}`
                return (
                  <div key={id} className="mp-card-row" role="presentation" data-model-theme={optTheme}>
                    <div
                      role="option"
                      tabIndex={0}
                      aria-selected={isSelected}
                      aria-label={ariaLabel}
                      className="mp-card studio-model-option"
                      data-model-theme={optTheme}
                      title={displayName}
                      onClick={() => selectModel(model)}
                      onKeyDown={ev => {
                        if (ev.target !== ev.currentTarget) return
                        if (ev.key === 'Enter' || ev.key === ' ') {
                          ev.preventDefault()
                          selectModel(model)
                        }
                      }}
                    >
                      <span className="mp-radio" aria-hidden="true" />
                      <span className="mp-card-copy">
                        <span className="mp-card-title-row">
                          <span className="mp-card-mark" aria-hidden="true">
                            <ModelThemeGlyph theme={optTheme} />
                          </span>
                          <strong className="mp-card-name" title={displayName}>{displayName}</strong>
                          <span
                            className="mp-info-wrap"
                            onPointerEnter={ev => {
                              if (ev.pointerType === 'mouse' && (!infoPinned || infoId === id)) {
                                clearInfoLeaveTimer()
                                setPopoverPos(computePopoverPos(infoTriggerRefs.current[id] ?? null))
                                setInfoId(id)
                              }
                            }}
                            onPointerLeave={ev => { if (ev.pointerType === 'mouse') handleInfoLeave(id, ev.relatedTarget) }}
                          >
                            <button
                              ref={el => { infoTriggerRefs.current[id] = el }}
                              type="button"
                              className="mp-info-btn"
                              aria-label={`查看 ${displayName} 详情`}
                              aria-expanded={isInfoOpen}
                              aria-controls={isInfoOpen ? popoverId : undefined}
                              title={`查看 ${displayName} 详情`}
                              onClick={ev => {
                                ev.stopPropagation()
                                if (infoPinned && infoId === id) { closeInfo(); return }
                                setPopoverPos(computePopoverPos(ev.currentTarget))
                                setInfoId(id); setInfoPinned(true)
                              }}
                            >
                              <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.45" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                                <circle cx="8" cy="8" r="6.2" />
                                <path d="M6.4 6.2a1.7 1.7 0 0 1 3.3.55c0 1.1-1.7 1.35-1.7 2.35" />
                                <circle cx="8" cy="11.5" r="0.6" fill="currentColor" stroke="none" />
                              </svg>
                            </button>
                          </span>
                        </span>
                        <span className="mp-card-sub" title={cap}>{cap}</span>
                      </span>
                      <span className="mp-card-right">
                        <span className="mp-card-price" data-price-state={price === '价格待配置' ? 'unavailable' : 'ready'}>
                          <span className="mp-card-price-top">
                            <strong>{price}</strong>
                            {price !== '价格待配置' && <small>点/张</small>}
                          </span>
                          {comp && (
                            <span className="mp-card-price-sub">
                              <span className={comp.discount ? 'mp-card-strike' : 'mp-card-price-unit'}>
                                ¥{officialAmountFormat.format(comp.reference.amount)}
                              </span>
                              {comp.discount && <span className="mp-discount-pill">{comp.discount}</span>}
                            </span>
                          )}
                        </span>
                      </span>
                    </div>
                  </div>
                )
              })}
            </div>
          ) : (
            <div className="mp-empty studio-model-empty" role="status">
              {active
                ? <><strong>{active} 暂无可用模型</strong><p>请联系管理员确认工作台的模型和生图权限。</p></>
                : <><strong>{loading ? '正在读取可用模型…' : '没有匹配的生图模型'}</strong><p>{loading ? '请稍候…' : '尝试切换品牌或清空搜索关键词。'}</p></>}
            </div>
          )}
        </div>
      </div>
        </>
      )}

      {infoModel && (
        <div
          ref={popoverRef}
          id={popoverId}
          role="region"
          aria-label={`${imageModelDisplayName(infoModel)} 模型详情`}
          className="mp-detail-popover studio-model-detail"
          data-model-theme={infoTheme}
          style={{ top: `${popoverPos.top}px`, left: `${popoverPos.left}px` }}
          onPointerEnter={ev => {
            if (ev.pointerType === 'mouse') {
              clearInfoLeaveTimer()
              if (!infoPinned) setInfoId(infoIdentity)
            }
          }}
          onPointerLeave={ev => { if (ev.pointerType === 'mouse') handleInfoLeave(infoIdentity, ev.relatedTarget) }}
        >
          <div className="mp-detail-head">
            <div>
              <h3>{imageModelDisplayName(infoModel)}</h3>
              <p className="mp-detail-sub">{modelPlatform(infoModel.provider)} · {imageCapabilitySummary(infoModel)}</p>
            </div>
            <button type="button" className="mp-detail-close" aria-label="收起模型详情" onClick={() => closeInfo(true)}>
              <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="m6 6 12 12M6 18 18 6" /></svg>
            </button>
          </div>
          <dl className="mp-spec-list">
            <div className="mp-spec-row">
              <dt>本站报价</dt>
              <dd>{infoPrice === '价格待配置' ? `价格待配置（${infoSize}）` : `${infoPrice} 点/张（${infoSize}，以结算为准）`}</dd>
            </div>
            {infoComparison && (
              <div className="mp-spec-row">
                <dt>官网参考</dt>
                <dd className="mp-spec-compare">
                  <span className="mp-spec-compare-row">
                    <span className={infoComparison.discount ? 'mp-official-strike' : undefined}>¥{officialAmountFormat.format(infoComparison.reference.amount)}/张</span>
                    {infoComparison.discount && <span className="mp-discount-pill">{infoComparison.discount}</span>}
                  </span>
                  <span className="mp-spec-source">
                    来源：<a href={infoComparison.reference.source_url} target="_blank" rel="noopener noreferrer">{infoComparison.reference.source_name.trim()}</a>（{infoComparison.reference.verified_on}）· {mediaPriceBasis}
                  </span>
                </dd>
              </div>
            )}
            <div className="mp-spec-row">
              <dt>参考图</dt>
              <dd>{infoModel.capabilities?.max_reference_images !== undefined ? (infoModel.capabilities.max_reference_images > 0 ? `最多 ${infoModel.capabilities.max_reference_images} 张` : '纯文字生成') : '模型默认'}</dd>
            </div>
            <div className="mp-spec-row">
              <dt>分辨率</dt>
              <dd>{infoModel.capabilities?.image_sizes?.length ? infoModel.capabilities.image_sizes.join(' · ') : '模型默认'}</dd>
            </div>
            <div className="mp-spec-row">
              <dt>画幅比例</dt>
              <dd>{infoModel.capabilities?.aspect_ratios?.length ? infoModel.capabilities.aspect_ratios.join(' · ') : '模型默认'}</dd>
            </div>
            {infoModel.capabilities?.response_mime_types?.length ? (
              <div className="mp-spec-row"><dt>输出格式</dt><dd>{formatMimeTypes(infoModel.capabilities.response_mime_types)}</dd></div>
            ) : null}
          </dl>
        </div>
      )}
    </>,
    triggerRef.current?.closest('dialog[open][aria-modal="true"]') ?? document.body,
  ) : null

  return (
    <div className="studio-model-picker wb-field mp-picker-root">
      <span className="studio-field-label wb-label" id="studio-model-label">图片模型</span>
      <button
        ref={triggerRef}
        type="button"
        aria-label="图片模型"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        title={selected ? selectedDisplayName : undefined}
        className="studio-model-trigger mp-trigger"
        data-model-theme={selectedTheme}
        disabled={disabled || (loading && !models.length)}
        onClick={() => (open ? closeMenu(true) : openMenu())}
      >
        <span className="studio-model-mark mp-trigger-mark" data-platform={selectedBadge?.key || 'generic'} aria-hidden="true">
          <ModelThemeGlyph theme={selectedTheme} />
          <span className="mp-sr-only">{selectedBadge?.mark || 'AI'}</span>
        </span>
        <span className="studio-model-copy mp-trigger-copy">
          <span className="mp-trigger-title-row">
            <strong title={selected ? selectedDisplayName : undefined}>{selected ? selectedDisplayName : (loading ? '正在加载模型…' : '暂无可用模型')}</strong>
            {selected && (
              <span
                className="mp-info-wrap"
                onPointerEnter={ev => {
                  if (ev.pointerType === 'mouse' && !open && (!infoPinned || infoId === selectedId)) {
                    clearInfoLeaveTimer()
                    setPopoverPos(computePopoverPos(triggerInfoRef.current))
                    setInfoId(selectedId)
                  }
                }}
                onPointerLeave={ev => {
                  if (ev.pointerType === 'mouse' && !open) handleInfoLeave(selectedId, ev.relatedTarget)
                }}
              >
                <span
                  ref={triggerInfoRef}
                  role="button"
                  tabIndex={0}
                  className="mp-info-btn mp-trigger-info-btn"
                  aria-label={`查看 ${selectedDisplayName} 详情`}
                  aria-expanded={!open && infoId === selectedId}
                  aria-controls={!open && infoId === selectedId ? popoverId : undefined}
                  title={`查看 ${selectedDisplayName} 详情`}
                  onClick={ev => {
                    ev.preventDefault()
                    ev.stopPropagation()
                    clearInfoLeaveTimer()
                    if (!open && infoPinned && infoId === selectedId) { closeInfo(); return }
                    if (open) setOpen(false)
                    setPopoverPos(computePopoverPos(ev.currentTarget))
                    setInfoId(selectedId)
                    setInfoPinned(true)
                  }}
                  onKeyDown={ev => {
                    if (ev.key === 'Enter' || ev.key === ' ') {
                      ev.preventDefault()
                      ev.stopPropagation()
                      clearInfoLeaveTimer()
                      if (!open && infoPinned && infoId === selectedId) { closeInfo(); return }
                      if (open) setOpen(false)
                      setPopoverPos(computePopoverPos(ev.currentTarget))
                      setInfoId(selectedId)
                      setInfoPinned(true)
                    }
                  }}
                >
                  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.45" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                    <circle cx="8" cy="8" r="6.2" />
                    <path d="M6.4 6.2a1.7 1.7 0 0 1 3.3.55c0 1.1-1.7 1.35-1.7 2.35" />
                    <circle cx="8" cy="11.5" r="0.6" fill="currentColor" stroke="none" />
                  </svg>
                </span>
              </span>
            )}
          </span>
        </span>
        <span className="mp-trigger-price" aria-live="polite" title={`${currentSize} 分辨率单价`}>
          <span className="mp-trigger-price-main">
            <strong>{!selected && loading ? '…' : currentPrice}</strong>
            {currentPrice !== '价格待配置' && selected && <span className="mp-trigger-price-unit">点/张</span>}
          </span>
        </span>
        <svg className="mp-trigger-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true"><path d="m6 9 6 6 6-6" /></svg>
      </button>
      {dropdownNode}
    </div>
  )
}

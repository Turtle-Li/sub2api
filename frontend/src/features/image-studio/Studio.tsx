import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { BatchImageModel, BatchImageSubmitRequest } from '@/api/batchImage'
import { errorMessage, listKeys, outputErrorMessage, readImage, studioWalletRoute, taskDisplay, taskPending, taskRoot, type GalleryFilters, type StudioTask, type StudioKey, type StudioWalletMode } from './api'
import { modelIdentity, workspaceAPI, type StudioOriginal } from './workspaceAPI'
import { cachedStudioKeys, cachedStudioWalletMode, cacheStudioKeys } from './cache'
import TaskCard from './upstream/components/TaskCard'
import TaskGrid from './upstream/components/TaskGrid'
import InputBar, { ModelFieldsSkeleton, type BatchDraftItem } from './upstream/components/InputBar'
import { useGlobalClickSuppression } from './upstream/lib/clickSuppression'
import { dismissAllTooltips } from './upstream/lib/tooltipDismiss'
import { useEditContinuation } from './useEditContinuation'
import { useGalleryHistory } from './useGalleryHistory'
import ExpiredGallery from './ExpiredGallery'
import GalleryTail from './GalleryTail'
import { DetailModal, type ToolsTarget } from './DetailModal'
import { CloudStorageBadge } from './CloudStorageBadge'
import { LiquidSelect } from '@/features/studio-ui/LiquidSelect'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import {
  fetchCharacterMediaAsDataURL,
  mergeCharacterPrompt,
  type CharacterWorkbenchHandoff,
} from '@/features/character-cards/handoff'
import './studio.css'
import '@/styles/studio-workbench.css'

type OriginalAction = (original: StudioOriginal) => Promise<void>
type PublishGalleryAction = (original: StudioOriginal, meta?: { readonly prompt?: string; readonly model?: string }) => Promise<void>
interface StudioProps {
  readonly userId: number
  readonly initialPrompt?: { readonly text: string; readonly key: number; readonly force?: boolean }
  readonly characterHandoff?: CharacterWorkbenchHandoff | null
  readonly onOpenLibrary?: () => void
  readonly onManageCharacters?: () => void
  readonly onAiGuide?: () => void
  readonly onOpenMembership?: () => void
  readonly onVideo?: OriginalAction
  readonly onCanvas?: OriginalAction
  readonly onToolsTarget?: ToolsTarget
  readonly onSaveAsset?: OriginalAction
  readonly onPublishGallery?: PublishGalleryAction
}
const galleryFilters = [['all', '全部'], ['pending', '生成中'], ['completed', '可查看'], ['failed', '失败'], ['expired', '已过期']] as const
const starterImageRecipes = [
  { title: '电影级雨夜人物海报', sub: '35mm 柯达胶片 · 青琥珀霓虹布光', prompt: '电影级赛博雨夜街头人物海报，35mm 柯达胶片颗粒，米白色廓形风衣被青碧与暖琥珀霓虹勾勒边缘光，浅景深微雨氛围，杂志封面构图' },
  { title: '高定奢品玻璃棚拍', sub: '清晨柔光折射 · 极简杂志主视觉', prompt: '极简高定香水水晶瓶身商业棚拍特写，清晨金色柔光穿透玻璃与流动水波折射光影，纯净石材底座，超清广告级质感' },
  { title: '电商质感产品主图', sub: '商业暖光质地 · 高级微距细节', prompt: '北欧极简磨砂金属意式咖啡机电商主图，浓缩咖啡倾泻拉出绵密金黄油脂，清晨自然侧逆光与微距蒸汽细节，柔和暖色调' },
  { title: 'IP 角色定妆立绘', sub: '锁定面部与服装 · 适配三视图', prompt: '高精细度原创 IP 角色正面全身定妆立绘，轮廓清晰，服装材质纹理丰富，柔和中性棚拍布光，纯色微渐变背景便于后续三视图拆解' },
] as const
type GalleryFilter = (typeof galleryFilters)[number][0]
function defaultStudioModel(models: readonly BatchImageModel[]) {
  const preferred = models.find(model => modelIdentity(model) === 'openai_images:gpt-image-2.6-sunburst')
    ?? models.find(model => modelIdentity(model) === 'openai_images:gpt-image-2.6-flare')
    ?? models[0]
  return preferred ? modelIdentity(preferred) : ''
}
export function Studio(props: StudioProps) {
  return <StudioSession key={props.userId} {...props} />
}

function GallerySkeleton() {
  return <div className="studio-source-grid wb-skel-grid" aria-hidden="true">
    {Array.from({ length: 6 }, (_, index) => <div key={index} className="wb-skel-card">
      <span className="wb-skel wb-skel-cover" />
      <span className="wb-skel wb-skel-line" /><span className="wb-skel wb-skel-line" />
    </div>)}
  </div>
}

function WorkspaceSkeleton({ actions }: { actions: number }) {
  return <div className="studio-workspace studio-workspace-skel" role="status">
    <span className="sr-only">正在读取可用模型…</span>
    <header className="wb-studio-header" aria-hidden="true">
      <div className="wb-studio-brand">
        <span className="wb-skel studio-mark-skel" />
        <div className="wb-studio-title-block"><span className="wb-skel wb-skel-line" /><span className="wb-skel" /></div>
      </div>
      <div className="wb-studio-actions">
        <span className="wb-skel wb-skel-pill" />
        {Array.from({ length: actions }, (_, index) => <span key={index} className="wb-skel studio-action-skel" />)}
      </div>
    </header>
    <div className="wb-mode-tabs wb-mode-tabs-skel" aria-hidden="true">
      {[0, 1].map(idx => (
        <div key={idx} className="wb-mode-tab-skel">
          <span className="wb-skel wb-mode-tab-skel-icon" />
          <div className="wb-mode-tab-skel-copy">
            <span className="wb-skel wb-mode-tab-skel-title" />
            <span className="wb-skel wb-mode-tab-skel-sub" />
          </div>
        </div>
      ))}
    </div>
    <div className="studio-composer" aria-hidden="true">
      <div className="studio-composer-heading wb-rail-head"><span className="wb-skel wb-skel-line" /></div>
      <div className="studio-input">
        <div className="studio-input-fields wb-composer-body wb-field-stack">
          <ModelFieldsSkeleton />
          <span className="wb-skel wb-skel-line" /><span className="wb-skel wb-skel-canvas" />
          <span className="wb-skel" />
        </div>
        <div className="studio-submit-area wb-composer-foot"><span className="wb-skel" /></div>
      </div>
    </div>
    <div className="studio-gallery wb-gallery" aria-hidden="true">
      <div className="studio-toolbar wb-gallery-head"><span className="wb-skel wb-skel-pill" /><span className="wb-skel studio-action-skel" /></div>
      <GallerySkeleton />
    </div>
  </div>
}

function StudioSession({ userId, initialPrompt, characterHandoff, onOpenLibrary, onManageCharacters, onAiGuide, onOpenMembership, onVideo, onCanvas, onToolsTarget, onSaveAsset, onPublishGallery }: StudioProps) {
  useGlobalClickSuppression()
  const [directory, setDirectory] = useState<{ keys: StudioKey[] | null; wallet: StudioWalletMode; current: boolean }>(() => ({ keys: cachedStudioKeys(userId) ?? null, wallet: cachedStudioWalletMode(userId), current: false }))
  const [error, setError] = useState('')
  useEffect(() => {
    const controller = new AbortController()
    let wallet: StudioWalletMode = 'legacy'
    listKeys(controller.signal, mode => { wallet = mode }).then(items => {
      if (controller.signal.aborted) return
      const eligible = items.filter(item => item.status === 'active' && !item.expired && !item.quota_exhausted && (item.can_generate !== false || item.has_history !== false))
      cacheStudioKeys(userId, eligible, wallet); setDirectory({ keys: eligible, wallet, current: true })
    }).catch(error => { if (!controller.signal.aborted) setError(errorMessage(error)) })
    return () => controller.abort()
  }, [userId])
  const { keys, wallet, current } = directory
  return <div className="image-studio wb-root">
    {error && <p className="studio-error" role="alert">{error}</p>}
    {keys && (keys.length || wallet !== 'legacy')
      ? <Workspace key={`${userId}:${wallet}:${keys.map(key => `${key.id}:${key.group_id}:${key.can_generate}:${key.has_history}`).join(',')}`} keys={keys} wallet={wallet} directoryCurrent={current} userId={userId} initialPrompt={initialPrompt} characterHandoff={characterHandoff} onOpenLibrary={onOpenLibrary} onManageCharacters={onManageCharacters} onAiGuide={onAiGuide} onOpenMembership={onOpenMembership} onVideo={onVideo} onCanvas={onCanvas} onToolsTarget={onToolsTarget} onSaveAsset={onSaveAsset} onPublishGallery={onPublishGallery} />
      : keys === null && !error
        ? <WorkspaceSkeleton actions={[onOpenLibrary, onManageCharacters, onAiGuide].filter(Boolean).length} />
        : <div className="studio-empty" role="status"><p>暂无可用的生图权限，请联系管理员。</p></div>}
  </div>
}

function Workspace({ keys, wallet, directoryCurrent, userId, initialPrompt, characterHandoff, onOpenLibrary, onManageCharacters, onAiGuide, onOpenMembership, onVideo, onCanvas, onToolsTarget, onSaveAsset, onPublishGallery }: StudioProps & { readonly keys: readonly StudioKey[]; readonly wallet: StudioWalletMode; readonly directoryCurrent: boolean }) {
  const [api] = useState(() => {
    const controller = new AbortController()
    const walletRoutes = wallet === 'legacy' ? [] : [studioWalletRoute]
    const routes = wallet === 'on' ? walletRoutes : [...walletRoutes, ...keys.map(key => key.id)]
    const modelKeys = wallet === 'on' ? walletRoutes : keys.filter(key => key.can_generate !== false).map(key => key.id)
    const historyKeys = wallet === 'on' ? walletRoutes : [...walletRoutes, ...keys.filter(key => key.has_history !== false).map(key => key.id)]
    return { client: workspaceAPI(routes, controller.signal, { modelKeys, historyKeys, userId }), controller }
  })
  const composer = useRef<HTMLDialogElement>(null)
  const workspaceRef = useRef<HTMLDivElement>(null)
  const flipRectsRef = useRef<Map<string, DOMRect> | null>(null)
  const railAnimTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const [mobile, setMobile] = useState(() => Boolean(window.matchMedia?.('(max-width: 760px)').matches))
  const [railCollapsed, setRailCollapsed] = useState(() => {
    try { return localStorage.getItem('sub2:image-studio:rail-collapsed') === '1' } catch { return false }
  })
  const [railTransition, setRailTransition] = useState<'idle' | 'collapsing' | 'expanding'>('idle')
  const syncRailPocketTop = useCallback(() => {
    const root = workspaceRef.current
    if (!root || mobile) return
    const stageEl = root.querySelector<HTMLElement>('.studio-gallery')
    if (stageEl) {
      root.style.setProperty('--wb-pocket-top', `${Math.max(0, stageEl.offsetTop)}px`)
    }
  }, [mobile])
  useEffect(() => {
    syncRailPocketTop()
    const root = workspaceRef.current
    if (!root || mobile || typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(() => syncRailPocketTop())
    observer.observe(root)
    return () => observer.disconnect()
  }, [syncRailPocketTop, mobile, railCollapsed])
  useEffect(() => () => { if (railAnimTimer.current !== null) clearTimeout(railAnimTimer.current) }, [])
  const updateRailCollapsed = useCallback((next: boolean) => {
    if (next === railCollapsed) return
    if (!mobile && workspaceRef.current) {
      syncRailPocketTop()
      const snapshot = new Map<string, DOMRect>()
      workspaceRef.current.querySelectorAll<HTMLElement>('.studio-source-grid [data-task-id]').forEach(el => {
        const id = el.getAttribute('data-task-id')
        if (id) snapshot.set(id, el.getBoundingClientRect())
      })
      flipRectsRef.current = snapshot.size ? snapshot : null
      if (railAnimTimer.current !== null) clearTimeout(railAnimTimer.current)
      setRailTransition(next ? 'collapsing' : 'expanding')
      railAnimTimer.current = setTimeout(() => {
        railAnimTimer.current = null
        setRailTransition('idle')
      }, next ? 260 : 360)
    }
    setRailCollapsed(next)
    try {
      if (next) localStorage.setItem('sub2:image-studio:rail-collapsed', '1')
      else localStorage.removeItem('sub2:image-studio:rail-collapsed')
    } catch { /* ignore storage errors */ }
  }, [mobile, railCollapsed])
  const [batchMode, setBatchMode] = useState(false)
  const [filter, setFilter] = useState<GalleryFilter>('all')
  const [notice, setNotice] = useState('')
  const [pollError, setPollError] = useState('')
  const [syncDockDismissed, setSyncDockDismissed] = useState(false)
  useEffect(() => {
    if (!notice) return
    const timer = setTimeout(() => setNotice(''), 4500)
    return () => clearTimeout(timer)
  }, [notice])
  useEffect(() => {
    const query = window.matchMedia?.('(max-width: 760px)')
    if (!query) return
    const update = () => { composer.current?.close(); setMobile(query.matches) }
    query.addEventListener('change', update)
    return () => query.removeEventListener('change', update)
  }, [])
  const [models, setModels] = useState<BatchImageModel[]>(api.client.cachedModels)
  const [model, setModel] = useState(() => defaultStudioModel(api.client.cachedModels()))
  const manuallySelectedModel = useRef(false)
  const [modelsUpdating, setModelsUpdating] = useState(true)
  const [catalogueRefresh, setCatalogueRefresh] = useState(0)
  const lastCatalogueCheck = useRef(0)
  const [refs, setRefs] = useState<string[]>([])
  const [batchItems, setBatchItems] = useState<BatchDraftItem[]>(() => [
    { id: crypto.randomUUID(), prompt: '', refs: [] },
    { id: crypto.randomUUID(), prompt: '', refs: [] },
  ])
  const [imageSize, setImageSize] = useState('')
  const [aspectRatio, setAspectRatio] = useState('')
  const capabilities = models.find(item => modelIdentity(item) === model)?.capabilities
  const selectedSize = capabilities?.image_sizes.includes(imageSize) ? imageSize : capabilities?.image_sizes.includes(capabilities.default_image_size) ? capabilities.default_image_size : capabilities?.image_sizes[0]
  const selectedAspect = capabilities?.aspect_ratios.includes(aspectRatio) ? aspectRatio : capabilities?.aspect_ratios.includes(capabilities.default_aspect_ratio) ? capabilities.default_aspect_ratio : capabilities?.aspect_ratios[0]
  useEffect(() => { setImageSize(selectedSize || ''); setAspectRatio(selectedAspect || '') }, [selectedSize, selectedAspect])
  const [prompt, setPrompt] = useState('')
  const [activeCharacter, setActiveCharacter] = useState<CharacterCardBundle | null>(null)
  const [applyingCharacter, setApplyingCharacter] = useState(false)
  const appliedHandoffAtRef = useRef<number | null>(null)
  const appliedPromptKeyRef = useRef<number | null>(null)
  useEffect(() => {
    if (!initialPrompt?.text) return
    if (appliedPromptKeyRef.current === initialPrompt.key) return
    appliedPromptKeyRef.current = initialPrompt.key
    setPrompt(current => (initialPrompt.force || !current.trim() ? initialPrompt.text : current))
    if (!mobile && railCollapsed) updateRailCollapsed(false)
  }, [initialPrompt, mobile, railCollapsed, updateRailCollapsed])

  useEffect(() => {
    if (!characterHandoff || appliedHandoffAtRef.current === characterHandoff.created_at) return
    appliedHandoffAtRef.current = characterHandoff.created_at
    if (characterHandoff.prompt.trim()) {
      setPrompt(characterHandoff.prompt.trim())
    }
    if (!mobile && railCollapsed) updateRailCollapsed(false)
    const refLimit = capabilities?.max_reference_images
    const maxToLoad = refLimit === 0 ? 0 : Math.min(refLimit ?? 3, 3)
    const candidates = (characterHandoff.reference_images || []).slice(0, maxToLoad)
    if (candidates.length === 0) {
      setNotice(`已载入角色 ${characterHandoff.mention_token} 的外观提示词。`)
      return
    }
    let cancelled = false
    setApplyingCharacter(true)
    Promise.allSettled(candidates.map(media => fetchCharacterMediaAsDataURL(media)))
      .then(results => {
        if (cancelled) return
        const loaded = results
          .filter((r): r is PromiseFulfilledResult<string> => r.status === 'fulfilled' && Boolean(r.value))
          .map(r => r.value)
        if (loaded.length > 0) {
          setRefs(prev => Array.from(new Set([...loaded, ...prev])).slice(0, refLimit ?? 6))
          setNotice(`已带入角色 ${characterHandoff.mention_token}（含 ${loaded.length} 张定妆参考图与外观锚点）。`)
        } else {
          setNotice(`已带入角色 ${characterHandoff.mention_token} 的外观提示词。`)
        }
      })
      .finally(() => { if (!cancelled) setApplyingCharacter(false) })
    return () => { cancelled = true }
  }, [characterHandoff, capabilities?.max_reference_images, mobile, railCollapsed, updateRailCollapsed])

  const [parent, setParent] = useState<StudioTask | null>(null)
  const handleSelectCharacter = useCallback(async (bundle: CharacterCardBundle) => {
    setActiveCharacter(bundle)
    const inBatch = batchMode && !parent
    const negSuffix = bundle.negative_prompt?.trim()
      ? `\n避免：${bundle.negative_prompt.trim()}`
      : ''
    const injectIntoPrompt = (base: string) => {
      const merged = mergeCharacterPrompt(base, bundle)
      if (!negSuffix || merged.includes(bundle.negative_prompt!.trim())) return merged
      return `${merged}${negSuffix}`
    }
    if (inBatch) {
      setBatchItems(prev => prev.map(item => ({ ...item, prompt: injectIntoPrompt(item.prompt) })))
    } else {
      setPrompt(current => injectIntoPrompt(current))
    }
    const refLimit = capabilities?.max_reference_images
    if (refLimit === 0) {
      setNotice(`已注入角色 ${bundle.mention_token || `@${bundle.handle}`} 的外观锚点（当前模型不支持参考图）。`)
      return
    }
    const maxToLoad = Math.min(refLimit ?? 3, 3)
    const candidates = (bundle.reference_images || []).slice(0, maxToLoad)
    if (candidates.length === 0) {
      setNotice(`已注入角色 ${bundle.mention_token || `@${bundle.handle}`} 的外观锚点。`)
      return
    }
    setApplyingCharacter(true)
    try {
      const results = await Promise.allSettled(candidates.map(media => fetchCharacterMediaAsDataURL(media)))
      const loaded = results
        .filter((r): r is PromiseFulfilledResult<string> => r.status === 'fulfilled' && Boolean(r.value))
        .map(r => r.value)
      if (loaded.length > 0) {
        if (inBatch) {
          setBatchItems(prev =>
            prev.map(item => ({
              ...item,
              refs: Array.from(new Set([...item.refs, ...loaded])).slice(0, refLimit ?? 6),
            })),
          )
          setNotice(`已为整批任务锁定角色 ${bundle.mention_token || `@${bundle.handle}`}，并挂载 ${loaded.length} 张参考图。`)
        } else {
          setRefs(prev => Array.from(new Set([...prev, ...loaded])).slice(0, refLimit ?? 6))
          setNotice(`已召唤角色 ${bundle.mention_token || `@${bundle.handle}`}，并挂载 ${loaded.length} 张参考图。`)
        }
      }
    } finally {
      setApplyingCharacter(false)
    }
  }, [batchMode, capabilities?.max_reference_images, parent])
  const overLimitBatchIdx = batchMode && !parent && capabilities
    ? batchItems.findIndex(item => item.refs.length > capabilities.max_reference_images)
    : -1
  const referenceError = capabilities
    ? batchMode && !parent
      ? (overLimitBatchIdx >= 0 ? `第 ${overLimitBatchIdx + 1} 张任务的参考图超过上限（当前模型最多支持 ${capabilities.max_reference_images} 张），请移除多余图片后生成。` : '')
      : (refs.length > capabilities.max_reference_images ? `当前模型最多支持 ${capabilities.max_reference_images} 张参考图，请移除多余图片后生成。` : '')
    : ''
  const rootBatch = parent ? taskRoot(parent) : ''
  const [detail, setDetail] = useState<StudioTask | null>(null)
  const [search, setSearch] = useState('')
  const [query, setQuery] = useState('')
  const [searchOpen, setSearchOpen] = useState(false)
  const searchInput = useRef<HTMLInputElement>(null)
  useEffect(() => { if (searchOpen) searchInput.current?.focus() }, [searchOpen])
  useEffect(() => { const timer = setTimeout(() => setQuery(search), 250); return () => clearTimeout(timer) }, [search])
  const [error, setError] = useState('')
  const [refresh, setRefresh] = useState(0)
  const expiredHistory = filter === 'expired'
  const filterOptions = parent ? galleryFilters.filter(([value]) => value !== 'expired') : galleryFilters
  const filters = useMemo<GalleryFilters>(() => ({ status: filter === 'all' && !rootBatch ? 'current' : filter, search: query, root: rootBatch }), [filter, query, rootBatch])
  const onPollError = useCallback((error: unknown) => setPollError(errorMessage(error)), [])
  const onPollSuccess = useCallback(() => setPollError(''), [])
  const history = useGalleryHistory(api.client, api.controller.signal, filters, refresh, onPollError, onPollSuccess, userId)
  const { tasks } = history
  const pendingCount = useMemo(() => tasks.filter(taskPending).length, [tasks])
  useEffect(() => {
    if (pendingCount === 0) setSyncDockDismissed(false)
  }, [pendingCount])
  const [busy, setBusy] = useState(false)
  const attempt = useRef<{ body: string; key: string } | null>(null)
  const continuation = useEditContinuation({
    tasks, signal: api.controller.signal,
    load: async task => readImage(await api.client.image(task, 0)),
    onAdvance: (image, task) => { setRefs([image]); setParent(task) },
    onError: error => setError(`新图片已完成，但自动引用失败：${errorMessage(error)}。请从任务中重新选择参考图。`),
  })
  useEffect(() => {
    let active = true
    setModelsUpdating(true)
    lastCatalogueCheck.current = Date.now()
    api.client.refreshDirectory()
    const update = (catalog: BatchImageModel[]) => {
      if (!active) return
      setModels(previous => JSON.stringify(previous) === JSON.stringify(catalog) ? previous : catalog)
      setModel(previous => manuallySelectedModel.current && catalog.some(item => modelIdentity(item) === previous) ? previous : defaultStudioModel(catalog))
    }
    void api.client.models(update).then(catalog => {
      update(catalog)
      const warning = api.client.warnings().join(' ')
      if (active && warning) setError(warning)
    }).catch(error => { if (active) setError(errorMessage(error)) }).finally(() => { if (active) setModelsUpdating(false) })
    return () => { active = false }
  }, [api, refresh, catalogueRefresh])
  useEffect(() => {
    const revalidate = () => {
      if (document.visibilityState === 'visible' && Date.now() - lastCatalogueCheck.current >= 60000) {
        lastCatalogueCheck.current = Date.now(); setCatalogueRefresh(value => value + 1)
      }
    }
    window.addEventListener('focus', revalidate)
    document.addEventListener('visibilitychange', revalidate)
    return () => { window.removeEventListener('focus', revalidate); document.removeEventListener('visibilitychange', revalidate) }
  }, [])
  useEffect(() => () => api.controller.abort(), [api])
  const refreshGallery = () => { setError(''); setPollError(''); setRefresh(value => value + 1) }
  async function cancel(task: StudioTask) {
    const job = await api.client.cancel(task)
    if (api.controller.signal.aborted) return
    // The returned batch is authoritative; its items may intentionally remain pending.
    history.updateJob(job)
  }
  async function edit(task: StudioTask, index = 0, archiveImage?: Blob) {
    const display = taskDisplay(task)
    if (!display.canViewOutput && !(display.canOpenArchive && archiveImage)) return
    const selection = continuation.beginSelection()
    try {
      const data = await readImage(archiveImage ?? await api.client.image(task, index))
      const sourceModel = models.find(item => item.id === task.job.model && item.provider === task.job.provider)
      const linked = sourceModel ? await api.client.canContinue(task, sourceModel) : false
      if (!continuation.isCurrent(selection)) return
      setRefs([data]); setParent(linked ? task : null); setPrompt(''); setBatchMode(false); setDetail(null); setFilter('all'); setSearch('')
      if (sourceModel) { manuallySelectedModel.current = true; setModel(modelIdentity(sourceModel)) }
      setNotice(linked ? '' : '原模型暂不可用，已保留参考图，可选择模型创建新作品。')
      if (window.matchMedia?.('(max-width: 760px)').matches) composer.current?.showModal()
      else if (railCollapsed) updateRailCollapsed(false)
    } catch (error) { setError(outputErrorMessage(error)) }
  }
  async function changeModel(value: string) {
    const selection = continuation.beginSelection()
    const prevCaps = capabilities
    manuallySelectedModel.current = true
    setModel(value)
    const selected = models.find(item => modelIdentity(item) === value)
    const nextCaps = selected?.capabilities
    const adjustments: string[] = []
    if (aspectRatio && (!nextCaps?.aspect_ratios.length || !nextCaps.aspect_ratios.includes(aspectRatio))) {
      if (prevCaps?.aspect_ratios.length) {
        adjustments.push(nextCaps?.aspect_ratios.length ? '画面比例已按新模型能力重置' : '画面比例改为模型默认')
      }
    }
    if (imageSize && (!nextCaps?.image_sizes.length || !nextCaps.image_sizes.includes(imageSize))) {
      if (prevCaps?.image_sizes.length) {
        adjustments.push(nextCaps?.image_sizes.length ? '分辨率档位已按新模型能力重置' : '分辨率档位改为模型默认')
      }
    }
    if (parent && selected && !await api.client.canContinue(parent, selected) && continuation.isCurrent(selection)) {
      setParent(null)
      setNotice(`已切换模型并保留参考图。本次将创建新作品${adjustments.length ? `（${adjustments.join('，')}）` : ''}。`)
      return
    }
    if (adjustments.length && continuation.isCurrent(selection)) {
      setNotice(`已按新模型能力调整：${adjustments.join('；')}。已保留兼容的提示词与参考图。`)
    }
  }
  async function upload(files: FileList | null) {
    if (!files?.length) return
    if (capabilities && refs.length + files.length > capabilities.max_reference_images) { setError(`当前模型最多支持 ${capabilities.max_reference_images} 张参考图，请减少选择或先移除已有图片。`); return }
    const selection = continuation.beginSelection()
    try { const picked = Array.from(files); if (picked.some(file => !['image/png', 'image/jpeg', 'image/webp'].includes(file.type) || file.size > 8 * 1024 * 1024)) throw new Error('请选择 8 MB 以内的 PNG、JPEG 或 WebP 图片'); const images = await Promise.all(picked.map(file => readImage(file))); if (continuation.isCurrent(selection)) setRefs(previous => [...previous, ...images]) } catch (error) { setError(errorMessage(error)) }
  }
  function switchBatchMode(next: boolean) {
    if (next === batchMode) return
    if (next) {
      setBatchItems(prev => {
        const allEmpty = prev.every(item => !item.prompt.trim() && item.refs.length === 0)
        if (allEmpty && (prompt.trim() || refs.length > 0)) {
          return [
            { id: prev[0]?.id || crypto.randomUUID(), prompt, refs: [...refs] },
            { id: prev[1]?.id || crypto.randomUUID(), prompt: '', refs: [] },
          ]
        }
        return prev.length ? prev : [{ id: crypto.randomUUID(), prompt: '', refs: [] }, { id: crypto.randomUUID(), prompt: '', refs: [] }]
      })
    } else if (!prompt.trim() && refs.length === 0 && batchItems[0] && (batchItems[0].prompt.trim() || batchItems[0].refs.length > 0)) {
      setPrompt(batchItems[0].prompt)
      setRefs([...batchItems[0].refs])
    }
    setBatchMode(next)
  }
  function addBatchItem() {
    setBatchItems(prev => prev.length >= 20 ? prev : [...prev, { id: crypto.randomUUID(), prompt: '', refs: [] }])
  }
  function duplicateBatchItem(id: string) {
    setBatchItems(prev => {
      if (prev.length >= 20) return prev
      const idx = prev.findIndex(item => item.id === id)
      if (idx < 0) return prev
      const copy: BatchDraftItem = { id: crypto.randomUUID(), prompt: prev[idx].prompt, refs: [...prev[idx].refs] }
      const next = [...prev]
      next.splice(idx + 1, 0, copy)
      return next
    })
  }
  function removeBatchItem(id: string) {
    setBatchItems(prev => prev.length <= 1 ? prev : prev.filter(item => item.id !== id))
  }
  function updateBatchPrompt(id: string, text: string) {
    setBatchItems(prev => prev.map(item => item.id === id ? { ...item, prompt: text } : item))
  }
  async function uploadBatchRefs(id: string, files: FileList | null) {
    if (!files?.length) return
    const target = batchItems.find(item => item.id === id)
    if (!target) return
    if (capabilities && target.refs.length + files.length > capabilities.max_reference_images) {
      setError(`当前模型每张任务最多支持 ${capabilities.max_reference_images} 张参考图，请减少选择或先移除已有图片。`)
      return
    }
    try {
      const picked = Array.from(files)
      if (picked.some(file => !['image/png', 'image/jpeg', 'image/webp'].includes(file.type) || file.size > 8 * 1024 * 1024)) {
        throw new Error('请选择 8 MB 以内的 PNG、JPEG 或 WebP 图片')
      }
      const images = await Promise.all(picked.map(file => readImage(file)))
      setBatchItems(prev => prev.map(item => item.id === id ? { ...item, refs: [...item.refs, ...images] } : item))
    } catch (error) { setError(errorMessage(error)) }
  }
  function removeBatchRef(id: string, index: number) {
    setBatchItems(prev => prev.map(item => item.id === id ? { ...item, refs: item.refs.filter((_, i) => i !== index) } : item))
  }
  async function submit() {
    const selected = models.find(item => modelIdentity(item) === model)
    const isBatch = batchMode && !parent
    const preparedItems = isBatch
      ? batchItems
        .filter(item => item.prompt.trim().length > 0)
        .map((item, i) => ({
          custom_id: `image-${i + 1}`,
          prompt: item.prompt.trim(),
          output_count: 1,
          reference_images: item.refs.map(data => ({ mime_type: data.slice(5, data.indexOf(';')), data: data.slice(data.indexOf(',') + 1) })),
        }))
      : prompt.trim()
        ? [{
          custom_id: 'image-1',
          prompt: prompt.trim(),
          output_count: 1,
          reference_images: refs.map(data => ({ mime_type: data.slice(5, data.indexOf(';')), data: data.slice(data.indexOf(',') + 1) })),
        }]
        : []
    if (!directoryCurrent || !selected || !preparedItems.length || busy || referenceError) return
    const body: BatchImageSubmitRequest = {
      model: selected.id,
      ...(selectedSize ? { image_size: selectedSize } : {}),
      ...(selectedAspect ? { aspect_ratio: selectedAspect } : {}),
      ...(capabilities?.response_mime_types[0] ? { response_mime_type: capabilities.response_mime_types[0] } : {}),
      provider: selected.provider,
      parent_batch_id: parent ? taskRoot(parent) : undefined,
      items: preparedItems,
      metadata: parent ? { source_batch_id: parent.job.id, source_item_id: parent.item.custom_id } : {},
    }
    const serialized = JSON.stringify(body)
    if (attempt.current?.body !== serialized) attempt.current = { body: serialized, key: crypto.randomUUID() }
    const selection = continuation.beginSelection()
    setBusy(true); setError('')
    try {
      const submitted = await api.client.submit(body, attempt.current.key)
      if (api.controller.signal.aborted) return
      if (parent) continuation.expectOutput(submitted.id, selection)
      attempt.current = null
      if (isBatch) {
        setBatchItems([
          { id: crypto.randomUUID(), prompt: '', refs: [] },
          { id: crypto.randomUUID(), prompt: '', refs: [] },
        ])
      } else {
        setPrompt(current => current === prompt ? '' : current)
      }
      if (mobile) composer.current?.close()
      setSyncDockDismissed(false)
      setNotice(`已提交 ${submitted.item_count || preparedItems.length} 张图片任务，生成结果会自动更新。`)
      setRefresh(value => value + 1)
    }
    catch (error) { if (!api.controller.signal.aborted) setError(`${errorMessage(error)}。请求结果未确认时，保持内容重试会复用同一提交编号。`) }
    finally { if (!api.controller.signal.aborted) setBusy(false) }
  }
  const currentDetail = detail && tasks.find(task => task.id === detail.id)
  const selectedDetail = currentDetail || detail
  const visible = useMemo(() => tasks.filter(task => {
    if (parent && taskRoot(task) !== taskRoot(parent)) return false
    const display = taskDisplay(task)
    return (filter === 'all' || filter === 'expired' || filter === 'pending' && taskPending(task) || filter === 'completed' && (display.canViewOutput || display.canOpenArchive) || filter === 'failed' && display.status === 'failed') && `${task.item.prompt_preview} ${task.job.model}`.toLowerCase().includes(search.toLowerCase())
  }), [tasks, filter, parent, search])
  const searching = search !== query
  const showInitialLoading = !searching && history.phase === 'reading' && tasks.length === 0
  const nextPageKey = history.pageKey
  const galleryReadError = searching ? '' : history.failure === 'append' ? '下一页暂时无法加载' : history.failure === 'read' ? '作品暂时无法读取' : ''
  const galleryCards = visible.length ? parent
    ? <div className="studio-thread">{[...visible].sort((a, b) => a.job.created_at - b.job.created_at).map(task => <div key={task.id}><p className="studio-message">{task.item.prompt_preview}</p><TaskCard record={task} previews={api.client.previews} measureMissingPreview onOpen={() => setDetail(task)} onEditOutputs={() => void edit(task)} /></div>)}</div>
    : expiredHistory ? <ExpiredGallery tasks={visible} open={setDetail} />
      : <TaskGrid tasks={visible} previews={api.client.previews} layoutKey={railCollapsed} flipRectsRef={flipRectsRef} open={task => { dismissAllTooltips(); setDetail(task) }} edit={task => void edit(task)} />
    : null
  return <div ref={workspaceRef} className={`studio-workspace${!mobile && railCollapsed ? ' is-rail-collapsed' : ''}`}>
    {/* Frameless Studio V2 Topbar (Aligned with Audio Studio & Video Breakdown) */}
    <header className="wb-studio-header">
      <div className="wb-studio-brand">
        <span className="wb-brand-mark is-img" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <rect x="3" y="3" width="18" height="18" rx="3" />
            <circle cx="8.5" cy="8.5" r="1.6" />
            <path d="m21 15-5-5L5 21" />
          </svg>
        </span>
        <div className="wb-studio-title-block">
          <h1 className="wb-studio-title">{parent ? '连续改图工坊' : '生图工坊'}</h1>
          <p className="wb-studio-sub">多模型高清出图 · 连续改图 · IP 角色锁定 · 20 张批量矩阵</p>
        </div>
      </div>

      <div className="wb-studio-actions">
        <CloudStorageBadge userId={userId} refreshKey={refresh} onOpenMembership={onOpenMembership} />
        {onOpenLibrary && (
          <button
            type="button"
            className="wb-header-pill studio-ai-guide-btn"
            data-test="studio-open-library-btn"
            title="打开灵感与实测库挑选视觉风格与提示词配方"
            onClick={onOpenLibrary}
          >
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M12 3l1.9 5.3L19.2 10.2l-5.3 1.9L12 17.4l-1.9-5.3-5.3-1.9 5.3-1.9L12 3z" />
            </svg>
            <span>找灵感</span>
          </button>
        )}
        {onManageCharacters && (
          <button type="button" className="wb-header-pill" onClick={onManageCharacters}>
            <span>角色卡</span>
          </button>
        )}
        {onAiGuide && (
          <button
            type="button"
            className="wb-header-pill studio-ai-guide-btn"
            aria-haspopup="dialog"
            title="查看 API 接入指南，让你的 AI 直接调用生图"
            onClick={onAiGuide}
          >
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20" />
              <path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z" />
            </svg>
            <span>接入 AI</span>
          </button>
        )}
      </div>
    </header>

    {/* Top Wide Studio Mode Switcher (Single vs Batch Creation) */}
    {!parent && (
      <nav className="wb-mode-tabs" aria-label="创作模式">
        <button
          type="button"
          className={`wb-mode-tab${!batchMode ? ' is-active' : ''}`}
          disabled={busy}
          aria-pressed={!batchMode}
          onClick={() => switchBatchMode(false)}
        >
          <span className="wb-mode-tab-icon is-teal" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <rect x="3" y="3" width="18" height="18" rx="3" />
              <circle cx="8.5" cy="8.5" r="1.6" />
              <path d="m21 15-5-5L5 21" />
            </svg>
          </span>
          <span className="wb-mode-tab-text">
            <strong>单张精创与改图</strong>
            <span>精细构图、多参考垫图与多轮连续精修</span>
          </span>
        </button>

        <button
          type="button"
          className={`wb-mode-tab${batchMode ? ' is-active' : ''}`}
          disabled={busy}
          aria-pressed={batchMode}
          onClick={() => switchBatchMode(true)}
        >
          <span className="wb-mode-tab-icon is-amber" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
              <rect x="3" y="3" width="7" height="7" rx="1.5" />
              <rect x="14" y="3" width="7" height="7" rx="1.5" />
              <rect x="3" y="14" width="7" height="7" rx="1.5" />
              <rect x="14" y="14" width="7" height="7" rx="1.5" />
            </svg>
          </span>
          <span className="wb-mode-tab-text">
            <strong>批量矩阵创作</strong>
            <span>一次并发提交最多 20 张分镜或电商 SKU</span>
          </span>
        </button>
      </nav>
    )}

    {!mobile && (
      <div className="wb-rail-pocket-anchor">
        <button
          type="button"
          className={`wb-rail-pocket${railCollapsed ? ' is-visible' : ''}`}
          aria-label="展开创作栏"
          aria-expanded={!railCollapsed}
          aria-hidden={!railCollapsed}
          tabIndex={railCollapsed ? 0 : -1}
          title="展开创作栏"
          onClick={() => updateRailCollapsed(false)}
        >
          <svg className="wb-rail-pocket-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="m9 6 6 6-6 6" />
          </svg>
          <span className="wb-rail-pocket-label">展开创作</span>
        </button>
      </div>
    )}
    <dialog ref={composer} open={!mobile} className={`studio-composer${railTransition !== 'idle' ? ` is-${railTransition}` : ''}`} aria-label="创作设置" aria-modal={mobile || undefined} aria-hidden={!mobile && railCollapsed ? true : undefined} onClick={event => { if (mobile && event.target === event.currentTarget) composer.current?.close() }}>
      <div className="studio-composer-heading wb-rail-head">
        <h2 className="wb-rail-eyebrow">
          <span className="wb-live-dot" aria-hidden="true" />
          <span>{parent ? '继续改图' : '生图创作舱'}</span>
        </h2>
        {!mobile && (
          <button
            type="button"
            className="wb-rail-collapse-btn"
            aria-label="收起创作栏"
            title="收起创作栏"
            onClick={() => updateRailCollapsed(true)}
          >
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="m15 6-6 6 6 6" />
            </svg>
            <span>收起</span>
          </button>
        )}
        <button className="studio-mobile-only" aria-label="关闭创作设置" onClick={() => composer.current?.close()}>关闭</button>
      </div>
      {parent && <p className="studio-edit-source studio-muted">基于当前参考图续改 · {parent.job.model}</p>}
      {mobile && error && <p className="studio-error" role="alert">{error}</p>}
      <InputBar
        capabilities={capabilities}
        imageSize={selectedSize || ''}
        aspectRatio={selectedAspect || ''}
        setImageSize={setImageSize}
        setAspectRatio={setAspectRatio}
        referenceError={referenceError}
        refs={refs}
        removeRef={index => { continuation.beginSelection(); setRefs(refs.filter((_, i) => i !== index)) }}
        prompt={prompt}
        setPrompt={setPrompt}
        editing={Boolean(parent)}
        externalModeTabs={!parent}
        upload={files => void upload(files)}
        models={models}
        modelLoading={modelsUpdating}
        model={model}
        setModel={value => void changeModel(value)}
        busy={busy}
        submitDisabled={!directoryCurrent}
        submit={() => void submit()}
        batchMode={batchMode}
        setBatchMode={switchBatchMode}
        batchItems={batchItems}
        onAddBatchItem={addBatchItem}
        onDuplicateBatchItem={duplicateBatchItem}
        onRemoveBatchItem={removeBatchItem}
        onUpdateBatchPrompt={updateBatchPrompt}
        onUploadBatchRefs={(id, files) => void uploadBatchRefs(id, files)}
        onRemoveBatchRef={removeBatchRef}
        activeCharacter={activeCharacter}
        applyingCharacter={applyingCharacter}
        onSelectCharacter={bundle => void handleSelectCharacter(bundle)}
        onClearCharacter={() => setActiveCharacter(null)}
        onManageCharacters={onManageCharacters}
      />
    </dialog>
    <section className="studio-gallery wb-gallery" aria-label="图片画廊"><div className="studio-toolbar wb-gallery-head"><div className="studio-gallery-heading wb-gallery-title"><h2>{parent ? '连续改图' : '我的作品'}</h2></div>
      <div className="studio-tabs studio-gallery-tabs wb-filter-strip" aria-label="筛选任务">{filterOptions.map(([value, label]) => <button key={value} aria-pressed={filter === value} onClick={() => setFilter(value)}>{label}</button>)}</div>
      <LiquidSelect
        className="studio-gallery-status"
        compact
        ariaLabel="筛选作品"
        value={filter}
        minMenuWidth={132}
        options={filterOptions.map(([value, label]) => ({ value, label: value === 'all' ? '全部作品' : label }))}
        onChange={nextValue => {
          const next = filterOptions.find(([value]) => value === nextValue)
          if (next) setFilter(next[0])
        }}
      />
      <div className="studio-toolbar-actions">{parent && <button onClick={() => { continuation.beginSelection(); setParent(null) }}>返回画廊</button>}
        <button className="studio-search-toggle" aria-label="搜索作品" aria-expanded={searchOpen} aria-pressed={searchOpen || Boolean(search)} onClick={() => setSearchOpen(value => !value)}><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true"><circle cx="10.5" cy="10.5" r="6.5" /><path d="m16 16 4 4" /></svg></button>
        <button className="studio-refresh" aria-label="刷新作品" disabled={history.phase === 'reading'} onClick={refreshGallery}><svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true"><path d="M20 7v5h-5M4 17v-5h5M6.1 7a7 7 0 0 1 11.5-2L20 8M4 16l2.4 3A7 7 0 0 0 18 17" /></svg></button>
      </div>
      <input ref={searchInput} className={`studio-gallery-search${searchOpen ? ' is-open' : ''}`} type="search" aria-label="搜索图片任务" placeholder="搜索提示词或模型" value={search} onChange={event => setSearch(event.target.value)} onKeyDown={event => { if (event.key === 'Escape' && !search) { setSearchOpen(false); event.currentTarget.closest('.studio-toolbar')?.querySelector<HTMLButtonElement>('.studio-search-toggle')?.focus() } }} />
    </div>
    {showInitialLoading ? <div className="studio-gallery-start-loading" role="status"><span className="sr-only">正在读取作品…</span><GallerySkeleton /></div> : galleryCards || (searching
      ? <div className="studio-empty" role="status">正在搜索作品…</div>
      : galleryReadError || nextPageKey ? null
      : expiredHistory ? <div className="studio-expired-empty" role="status"><h3>{search ? '没有匹配的过期作品' : '暂无过期作品'}</h3><p className="studio-muted">{search ? '试试其他关键词。' : '图片到期或清理后，任务记录会出现在这里。'}</p></div>
      : <div className="studio-empty">
        <span className="studio-empty-orb" aria-hidden="true">
          <svg width="26" height="26" fill="none" stroke="currentColor" viewBox="0 0 24 24"><rect x="3" y="3" width="18" height="18" rx="4" strokeWidth="1.7" /><path strokeWidth="1.7" d="m3 17 6-6 4 4 3-3 5 5M15 7h.01" /></svg>
        </span>
        <h2>{search || filter !== 'all' ? '没有匹配的任务' : '从一个视觉灵感开始'}</h2>
        {filter === 'completed' ? <p>{parent ? '目前没有匹配的可查看作品。' : '目前没有匹配的可查看作品。过期记录可在「已过期」中查看。'}</p> : (search || filter !== 'all') ? <p>试试其他筛选条件。</p> : <>
          <p>在左侧写下画面描述，或点击下方精选配方一键填入开拍</p>
          <div className="studio-empty-recipes" role="group" aria-label="快速灵感配方">
            {starterImageRecipes.map(recipe => (
              <button
                key={recipe.title}
                type="button"
                className="studio-recipe-chip"
                onClick={() => {
                  setBatchMode(false)
                  setPrompt(recipe.prompt)
                  if (mobile) composer.current?.showModal()
                  else if (railCollapsed) updateRailCollapsed(false)
                }}
              >
                <strong>{recipe.title}</strong>
                <span>{recipe.sub}</span>
              </button>
            ))}
          </div>
        </>}
      </div>)}
    {!showInitialLoading && !searching && (visible.length > 0 || nextPageKey || galleryReadError) && <GalleryTail
      pageKey={nextPageKey}
      loading={history.phase !== 'idle'}
      error={galleryReadError}
      onLoadMore={history.loadMore}
      onRetry={history.failure === 'append' ? history.retryMore : refreshGallery}
    />}
    </section>
    <button className="studio-mobile-create" onClick={() => { composer.current?.showModal(); composer.current?.querySelector<HTMLTextAreaElement>('textarea')?.focus() }}><span>{parent ? '继续修改这张图' : '描述想要的画面…'}</span><strong>展开 ↑</strong></button>
    {(notice || error || pollError || (pendingCount > 0 && !syncDockDismissed)) && (
      <div className="studio-toast-stack" aria-live="polite">
        {(error || pollError) && (
          <div className="studio-error studio-toast-item" role="alert">
            <span className="studio-toast-dot is-error" aria-hidden="true" />
            <div className="studio-toast-copy">{error || `${pollError} · 系统将自动重试`}</div>
            <button type="button" className="studio-toast-close" aria-label="关闭提示" onClick={() => { setError(''); setPollError('') }}>×</button>
          </div>
        )}
        {notice && (
          <div className="studio-notice studio-toast-item" role="status">
            <span className="studio-toast-dot" aria-hidden="true" />
            <div className="studio-toast-copy">{notice}</div>
            <button type="button" className="studio-toast-close" aria-label="关闭提示" onClick={() => setNotice('')}>×</button>
          </div>
        )}
        {pendingCount > 0 && !syncDockDismissed && (
          <div className="studio-sync-dock studio-toast-item" role="status">
            <span className="studio-toast-dot is-live" aria-hidden="true" />
            <div className="studio-toast-copy">
              <strong>{pendingCount} 张图片生成中</strong>
              <span> · 自动同步中，无需手动刷新</span>
            </div>
            <button type="button" className="studio-toast-close" aria-label="隐藏进度提示" onClick={() => setSyncDockDismissed(true)}>×</button>
          </div>
        )}
      </div>
    )}
    {selectedDetail && <DetailModal key={selectedDetail.id} task={selectedDetail} api={api.client} onVideo={directoryCurrent && currentDetail ? onVideo : undefined} onCanvas={directoryCurrent && currentDetail ? onCanvas : undefined} onToolsTarget={directoryCurrent && currentDetail ? onToolsTarget : undefined} onSaveAsset={directoryCurrent && currentDetail ? onSaveAsset : undefined} onPublishGallery={directoryCurrent && currentDetail ? onPublishGallery : undefined} cancel={cancel} close={() => setDetail(null)} edit={(index, image) => void edit(selectedDetail, index, image)} />}
  </div>
}

import { computed, onScopeDispose, ref, shallowRef, watch } from 'vue'
import type { BatchImageModel, BatchImageReferenceImage, BatchImageSubmitItem } from '@/api/batchImage'
import { digitalAssetAPI } from '@/api/digitalAsset'
import { errorMessage, listKeys, readImage, studioAPI, studioWalletRoute, taskDisplay, taskId, type StudioTask } from '@/features/image-studio/api'
import { modelIdentity } from '@/features/image-studio/workspaceAPI'
import {
  canRemoveNodes, createCanvasUuid, findIncomingMediaEdges, getNodeDimensions,
  MAX_CANVAS_EDGES, MAX_CANVAS_NODES, sanitizeImageLocator,
} from './document'
import type { CanvasDocument, CanvasNodeDoc, CreativeCanvas } from './types'
import type { useCanvasEditor } from './useCanvasEditor'

export type KeyframeEditor = Pick<ReturnType<typeof useCanvasEditor>,
  'board' | 'doc' | 'boardSessionEpoch' | 'conflict' | 'save' | 'connect' | 'removeEdge' | 'addImageNode'>

type Choice = { model: BatchImageModel; route: number }
type Progress = { label: string; warning?: string; retry?: boolean; finished?: boolean }
const numberFormat = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 6 })

export function firstFrameImage(doc: CanvasDocument, board: CreativeCanvas, id: string) {
  const source = findIncomingMediaEdges(doc, id).find(input => input.role === 'first_frame')?.sourceNode
  return source?.kind === 'image' && sanitizeImageLocator(source.image) && board.assets[source.id]?.available === true
    ? source : undefined
}

function shotInfo(doc: CanvasDocument, board: CreativeCanvas, shot: CanvasNodeDoc) {
  const inputs = findIncomingMediaEdges(doc, shot.id)
  const source = inputs.find(i => i.role === 'first_frame')?.sourceNode
  const prompt = shot.keyframe_prompt?.trim() || shot.prompt?.trim()
  const blocked = board.attempts.some(a => a.node_id === shot.id) ? '已有生成记录，输入已锁定，请复制分镜'
    : board.attempts.length && !canRemoveNodes(doc, [shot.id], board.attempts).ok ? '下游成片依赖此镜，输入已锁定'
    : inputs.some(i => i.role === 'reference') ? '参考图与首帧不可混用，请先调整连线'
      : !prompt ? '请先填写提示词' : ''
  const notes = doc.edges.filter(e => e.target === shot.id)
    .map(e => doc.nodes.find(n => n.id === e.source && n.kind === 'note'))
    .map(n => n?.prompt?.trim() || n?.title?.trim()).filter(Boolean)
  const size = shot.shot_size?.trim()
  const text = [prompt, size && !prompt?.includes(size) ? `构图景别：${size}` : '', ...notes].filter(Boolean).join('\n')
  return { shot, source, frame: firstFrameImage(doc, board, shot.id), blocked, text }
}
type ShotInfo = ReturnType<typeof shotInfo>

function sameShot(live: ShotInfo, original: ShotInfo) {
  return live.shot.id === original.shot.id && !live.blocked && live.text === original.text &&
    live.source?.id === original.source?.id && JSON.stringify(live.shot.characters) === JSON.stringify(original.shot.characters)
}

async function prepareItem(row: ShotInfo, model: BatchImageModel, progress: Progress, signal: AbortSignal,
  budget: { remaining: number; cache: Map<string, BatchImageReferenceImage> }): Promise<BatchImageSubmitItem> {
  const item: BatchImageSubmitItem = { custom_id: createCanvasUuid(), output_count: 1, prompt: row.text }
  const characters = row.shot.characters?.map(c => c.character_id) ?? []
  const limit = model.capabilities?.max_reference_images ?? 0
  if (characters.length) {
    const { merged, characters: resolved } = await digitalAssetAPI.resolveCharacters({
      characters, target: 'image', model: model.id, max_references: limit,
      ...(!limit && { character_mode: 'prompt' }),
    })
    signal.throwIfAborted()
    const negative = merged.negative_prompt?.trim()
    item.prompt = [merged.prompt_prefix?.trim(), row.text, negative && `避免：${negative}`].filter(Boolean).join('\n')
    const refs = (merged.references ?? []).filter(r => !r.media_kind || r.media_kind === 'image')
    const images: BatchImageReferenceImage[] = []
    // Merged references carry the prompt order. Only allotted_refs contains the authorized content coordinates.
    for (const entry of refs.slice(0, limit)) {
      const ref = resolved?.find(c => c.asset_id === entry.character_id)?.allotted_refs?.find(r =>
        r.uri === entry.uri && r.image_index === entry.image_index) ?? entry
      if (!ref.source_asset_id || !/^[\w-]+$/.test(ref.source_asset_id) || !Number.isSafeInteger(ref.item_id) || !ref.item_id || ref.item_id < 1) continue
      const path = `/api/v1/assets/${ref.source_asset_id}/items/${ref.item_id}/content`
      let image = budget.cache.get(path)
      if (!image) {
        const blob = await digitalAssetAPI.fetchContentBlob(path)
        signal.throwIfAborted()
        const mime = blob.type || ref.mime_type
        if (!mime || !['image/jpeg', 'image/png', 'image/webp'].includes(mime) || !blob.size || blob.size > 8 * 1024 ** 2) continue
        if (blob.size > budget.remaining) continue
        image = { mime_type: mime, data: (await readImage(blob, signal)).split(',')[1] }
        budget.cache.set(path, image)
      }
      if (!image.data) continue
      const bytes = image.data.length / 4 * 3 - (image.data.endsWith('==') ? 2 : image.data.endsWith('=') ? 1 : 0)
      if (bytes > budget.remaining) continue
      budget.remaining -= bytes
      images.push(image)
    }
    if (images.length) item.reference_images = images
    if (images.length < refs.length || merged.dropped?.length || merged.prompt_truncated) {
      progress.warning = `已按模型、格式与大小限制精简角色资料，采用 ${images.length} 张参考图`
    }
  }
  if (model.provider === 'workbuddy_images' && (item.reference_images?.length ?? 0) !== limit) {
    throw new Error(`此模型需要恰好 ${limit} 张参考图，请更换模型`)
  }
  if (Array.from(item.prompt).length > 6000) {
    item.prompt = Array.from(item.prompt).slice(0, 6000).join('')
    progress.warning = [progress.warning, '提示词已截至 6000 字'].filter(Boolean).join(' · ')
  }
  return item
}

export function useCanvasBatchKeyframes(editor: KeyframeEditor, getOwnerId: () => number | undefined,
  focusIds: readonly string[] | undefined, close: () => void) {
  const boardId = editor.board.value?.id
  const owner = getOwnerId()
  const epoch = editor.boardSessionEpoch.value
  const controller = new AbortController()
  const signal = controller.signal
  const current = () => !signal.aborted && editor.board.value?.id === boardId &&
    editor.boardSessionEpoch.value === epoch && getOwnerId() === owner
  let timer: ReturnType<typeof setTimeout> | undefined
  function stop() {
    controller.abort()
    clearTimeout(timer)
  }
  watch([() => editor.board.value?.id, getOwnerId, editor.boardSessionEpoch], () => {
    if (!current()) { stop(); close() }
  }, { flush: 'sync' })
  onScopeDispose(stop)

  const rows = computed(() => {
    const board = editor.board.value
    const doc = editor.doc.value
    if (!board || !current()) return []
    const nodes = focusIds ? [...new Set(focusIds)].map(id => doc.nodes.find(n => n.id === id)) : doc.nodes
    return nodes.filter((n): n is CanvasNodeDoc => n?.kind === 'video-draft').map(n => shotInfo(doc, board, n))
  })
  const selected = ref(rows.value.filter(r => !r.blocked && (!r.source || focusIds?.length === 1)).map(r => r.shot.id))
  const chosen = computed(() => rows.value.filter(r => !r.blocked && selected.value.includes(r.shot.id)))
  const count = computed(() => chosen.value.length)
  const progress = ref<Record<string, Progress>>({})
  const videoIds = computed(() => rows.value.filter(r => r.frame || (!r.blocked && selected.value.includes(r.shot.id) && !progress.value[r.shot.id]?.retry))
    .map(r => r.shot.id))
  const choices = shallowRef<Choice[]>([])
  const index = ref(0)
  const model = computed(() => choices.value[index.value]?.model)
  const size = ref('')
  const aspect = ref('')
  const loading = ref(true)
  const busy = ref(false)
  const error = ref('')
  watch(model, m => {
    const caps = m?.capabilities
    const preferred = editor.doc.value.assembly?.aspect_ratio || editor.doc.value.extensions?.assembly?.aspect_ratio || '9:16'
    const ratios = caps?.aspect_ratios ?? []
    const sizes = caps?.image_sizes ?? []
    aspect.value = [preferred, caps?.default_aspect_ratio].find(a => a && ratios.includes(a)) || ratios[0] || ''
    size.value = [caps?.default_image_size, '1K'].find(s => s && sizes.includes(s)) || sizes[0] || '1K'
  }, { flush: 'sync' })

  async function load() {
    try {
      if (!owner || !boardId) throw new Error('请先登录并打开画布')
      let wallet = false
      const keys = await listKeys(signal, mode => { wallet = mode === 'on' })
      const routes = wallet ? [studioWalletRoute] : keys.filter(k => k.id > 0 && !k.expired && !k.quota_exhausted &&
        k.can_generate !== false && (!k.status || k.status === 'active')).map(k => k.id)
      const found = new Map<string, Choice>()
      for (const route of routes) {
        if (!current()) return
        const models = await studioAPI(route, signal).models().catch(() => [])
        for (const m of models) if (!found.has(modelIdentity(m))) found.set(modelIdentity(m), { model: m, route })
      }
      if (!current()) return
      choices.value = [...found.values()]
      if (!found.size) error.value = '暂无可用的生图通道或模型，请检查生图权限'
    } catch (e) { if (current()) error.value = errorMessage(e) }
    finally { loading.value = false }
  }
  void load()
  const quote = computed(() => {
    const price = model.value?.prices?.[size.value]
    if (!price || !Number.isFinite(price.min) || !Number.isFinite(price.max) || price.min < 0 || price.max < price.min) return ''
    const amount = (n: number) => numberFormat.format(n * count.value)
    return (price.min === price.max ? amount(price.min) : `${amount(price.min)}–${amount(price.max)}`) + ' 点'
  })
  const official = computed(() => {
    const price = model.value?.official_prices?.[size.value]
    return price?.currency === 'CNY' && price.unit === 'image' && price.amount > 0 ? '¥' + numberFormat.format(price.amount * count.value) : ''
  })
  const blocked = computed(() => {
    if (editor.conflict.value) return '请先解决画布版本冲突'
    if (!model.value) return ''
    if (!quote.value) return '暂无可用报价，请更换模型或清晰度'
    const max = size.value === '4K' ? 10 : size.value === '2K' ? 15 : 50
    if (count.value > max) return `当前清晰度每批最多 ${max} 张，请减少勾选`
    if (editor.doc.value.nodes.length + count.value > MAX_CANVAS_NODES ||
      editor.doc.value.edges.length + chosen.value.filter(r => !r.source).length > MAX_CANVAS_EDGES) return '画布剩余容量不足，请减少勾选'
    return ''
  })
  const canSubmit = computed(() => current() && !busy.value && !!model.value && count.value > 0 && !blocked.value)
  function retry(id: string) {
    if (busy.value || !progress.value[id]?.retry) return
    selected.value = [id]
    error.value = '仅重试此镜。请先在生图工作台核对原任务，重新确认会发起新的付费请求。'
  }

  async function attach(task: StudioTask, row: ShotInfo, route: number, state: Progress) {
    const id = row.shot.id
    const live = () => rows.value.find(r => r.shot.id === id)
    const unchanged = () => {
      const target = live()
      return current() && !editor.conflict.value && target && sameShot(target, row)
    }
    state.label = '已出图，正在保存'
    try {
      if (!unchanged()) throw new Error('分镜已变更')
      const shot = live()!.shot
      const imageId = editor.addImageNode({ route, batchId: task.job.id, itemId: task.item.custom_id, index: 0 },
        `${shot.title || '分镜'} · 首帧`, { x: shot.x - getNodeDimensions({ kind: 'image' }).width - 64, y: shot.y })
      // connect() requires server-confirmed ownership. Keep the old edge until the save returns.
      if (!imageId || !await editor.save()) throw new Error('原图未能保存到画布')
      if (!unchanged() || !editor.board.value?.assets[imageId]?.available) throw new Error('分镜已变更或新图不可用')
      if (row.source && !editor.removeEdge(row.source.id, id).ok) throw new Error('原首帧已锁定')
      editor.connect(imageId, id, 'first_frame')
      if (live()?.frame?.id !== imageId) {
        if (row.source) editor.connect(row.source.id, id, 'first_frame')
        throw new Error('首帧连线失败')
      }
      if (!await editor.save()) throw new Error('首帧连线未保存，请检查画布')
      state.label = '已定帧'
    } catch (e) {
      state.label = `已出图，${errorMessage(e)}。请到生图工作台查看，勿重复生成`
    }
    state.finished = true
  }

  async function confirm() {
    const choice = choices.value[index.value]
    if (!canSubmit.value || !choice || !owner) return
    const targets = [...chosen.value]
    busy.value = true
    error.value = ''
    const client = studioAPI(choice.route, signal)
    let dispatched = false
    const pending = new Map<string, ShotInfo>()
    const items: BatchImageSubmitItem[] = []
    // Match the server's decoded inline byte budget, including repeated images across shots.
    const budget = { remaining: 128 * 1024 ** 2, cache: new Map<string, BatchImageReferenceImage>() }
    try {
      for (const row of targets) {
        if (!current()) return
        const id = row.shot.id
        progress.value[id] = { label: '准备中' }
        try {
          const item = await prepareItem(row, choice.model, progress.value[id], signal, budget)
          items.push(item)
          pending.set(item.custom_id, row)
        } catch (e) {
          progress.value[id] = { label: `未提交：${errorMessage(e)}`, retry: true }
        }
      }
      if (!current() || !items.length) return
      const m = choice.model
      const latest = (await client.models()).find(candidate => modelIdentity(candidate) === modelIdentity(m))
      if (!current()) return
      if (!latest || JSON.stringify(latest.prices?.[size.value]) !== JSON.stringify(m.prices?.[size.value]) ||
          JSON.stringify(latest.capabilities) !== JSON.stringify(m.capabilities)) {
        choices.value = []
        throw new Error('模型或实时报价已变化，未提交。请关闭并重新打开定帧窗口核对。')
      }
      if (blocked.value || targets.some(r => !rows.value.some(live => sameShot(live, r)))) {
        throw new Error('分镜已变更，请重新核对')
      }
      const mime = m.capabilities?.response_mime_types?.[0]
      dispatched = true
      const job = await client.submit({ model: m.id, provider: m.provider, image_size: size.value,
        ...(aspect.value && { aspect_ratio: aspect.value }), ...(mime && { response_mime_type: mime }), items }, createCanvasUuid(), owner)
      if (!current()) return
      for (const r of pending.values()) progress.value[r.shot.id].label = '排队中'
      let tasks: StudioTask[] = items.map(i => {
        const item = { custom_id: i.custom_id, status: 'queued', image_count: 0, mime_type: null, file_extension: null }
        return { job, item, id: taskId(job, item) }
      })
      const terminal = ['completed', 'failed', 'cancelled', 'output_deleted'].includes(job.status)
      while (current() && pending.size) {
        tasks = terminal
          ? (await client.items(job)).tasks : await client.refreshPending(tasks)
        if (!current()) return
        for (const task of tasks) {
          if (!current()) return
          const row = pending.get(task.item.custom_id)
          if (!row || task.job.id !== job.id) continue
          const state = progress.value[row.shot.id]
          const display = taskDisplay(task)
          if (display.canViewOutput) {
            await attach(task, row, choice.route, state)
          } else if (['failed', 'cancelled', 'output_deleted'].includes(display.status) || task.job.status === 'completed') {
            state.label = display.message || (display.status === 'failed' ? '生成失败' : '没有可用的首帧图')
            state.retry = true
          } else {
            state.label = ['pending', 'queued'].includes(display.status) ? '排队中' : '生成中'
            continue
          }
          pending.delete(task.item.custom_id)
        }
        if (pending.size && (terminal || tasks.some(t => t.job.status === 'completed'))) {
          throw new Error('任务已结束，但缺少部分分镜回执')
        }
        if (pending.size && current()) {
          await new Promise<void>(resolve => {
            timer = setTimeout(resolve, 3000)
            signal.onabort = () => resolve()
          })
        }
      }
    } catch (e) {
      if (!current()) return
      if (!dispatched) error.value = errorMessage(e)
      for (const row of pending.values()) {
        progress.value[row.shot.id] = dispatched
          ? { label: `状态不明，请核对生图工作台：${errorMessage(e)}`, retry: true }
          : { label: '未提交' }
      }
    } finally {
      selected.value = []
      busy.value = false
    }
  }
  return { rows, selected, count, choices, index, model, size, aspect, quote, official, loading, busy, blocked,
    canSubmit, error, progress, confirm, retry, videoIds, stop }
}

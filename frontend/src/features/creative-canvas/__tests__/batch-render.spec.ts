import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { VideoModel, VideoSubmission } from '@/features/video-studio/api'
import BatchRenderQueueModal from '../BatchRenderQueueModal.vue'
import type { CanvasDocument, CreativeCanvas } from '../types'
import {
  buildBatchTopologyPlan,
  computeBatchQuoteSummary,
  useCanvasBatchRender,
} from '../useCanvasBatchRender'

const BOARD_ID = '11111111-1111-4111-8111-111111111111'
const SHOT1_ID = '22222222-2222-4222-8222-222222222222'
const SHOT2_ID = '33333333-3333-4333-8333-333333333333'
const SHOT3_ID = '44444444-4444-4444-8444-444444444444'
const IMG_ID = '55555555-5555-4555-8555-555555555555'
const VALID_PNG_DATA_URL =
  'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII='

function makeModel(overrides: Partial<VideoModel> = {}): VideoModel {
  return {
    id: 'kling-video-v3',
    label: '可灵 3.0',
    provider: 'kling',
    duration_mode: 'selectable',
    min_seconds: 5,
    max_seconds: 10,
    default_seconds: 5,
    sizes: ['1280x720', '720x1280'],
    supports_frames: true,
    supports_seed: false,
    supports_audio: true,
    max_references: 0,
    quotes: { '5': 2.5, '10': 5.0 },
    currency: 'CNY',
    quote_id: 'q-kling-v3',
    ...overrides,
  }
}

function makeDoc(): CanvasDocument {
  return {
    viewport: { x: 0, y: 0, zoom: 1 },
    nodes: [
      { id: SHOT1_ID, kind: 'video-draft', x: 0, y: 0, title: '镜 1 · 远景', prompt: '暴雨霓虹夜巷缓慢推进' },
      { id: SHOT2_ID, kind: 'video-draft', x: 360, y: 0, title: '镜 2 · 特写', prompt: '衔接上镜拉近怀表特写' },
      { id: SHOT3_ID, kind: 'video-draft', x: 0, y: 240, title: '镜 3 · 独立镜头', prompt: '屋顶俯拍雨夜城市' },
    ],
    edges: [{ source: SHOT1_ID, target: SHOT2_ID, role: 'first_frame' }],
  }
}

function makeBoard(doc: CanvasDocument, rev = 3): CreativeCanvas {
  return {
    id: BOARD_ID,
    title: '暴雨短片',
    revision: rev,
    updated_at: '2026-12-09T12:00:00Z',
    document: doc,
    assets: {},
    attempts: [],
  }
}

describe('buildBatchTopologyPlan & computeBatchQuoteSummary', () => {
  it('orders chained continuation after upstream shot and calculates total quote', () => {
    const doc = makeDoc()
    const board = makeBoard(doc)
    // Pass shot2 before shot1 to verify topological ordering
    const plan = buildBatchTopologyPlan(doc, board, [SHOT2_ID, SHOT1_ID, SHOT3_ID])

    expect(plan.map(p => p.nodeId)).toEqual([SHOT1_ID, SHOT2_ID, SHOT3_ID])
    expect(plan[0].inputMode).toBe('text')
    expect(plan[1].inputMode).toBe('pending-upstream-tail')
    expect(plan[1].upstreamDraftId).toBe(SHOT1_ID)
    expect(plan[2].inputMode).toBe('text')

    const quote = computeBatchQuoteSummary(plan, {
      model: makeModel(),
      size: '1280x720',
      seconds: 5,
    })
    expect(quote.valid).toBe(true)
    expect(quote.unitAmount).toBe(2.5)
    expect(quote.totalAmount).toBe(7.5)
    expect(quote.eligibleCount).toBe(3)
  })

  it('rejects incompatible model/material combinations (text-only model vs chained/image shot, i2v vs text, H3 4s 1344x768)', () => {
    const doc = makeDoc()
    const board = makeBoard(doc)
    const plan = buildBatchTopologyPlan(doc, board, [SHOT1_ID, SHOT2_ID])

    const textOnlyModel = makeModel({ id: 'wan/wan2.7-t2v', label: '万相 2.7 文生', supports_frames: false, max_references: 0 })
    const q1 = computeBatchQuoteSummary(plan, { model: textOnlyModel, size: '1280x720', seconds: 5 })
    expect(q1.valid).toBe(false)
    expect(q1.modelBlockedReasons[SHOT2_ID]).toContain('纯文生')

    const i2vModel = makeModel({ id: 'wan/wan2.7-i2v', label: '万相 2.7 图生', supports_frames: true })
    const q2 = computeBatchQuoteSummary(plan, { model: i2vModel, size: '1280x720', seconds: 5 })
    expect(q2.valid).toBe(false)
    expect(q2.modelBlockedReasons[SHOT1_ID]).toContain('必须提供首帧图')

    const h3Model = makeModel({ id: 'minimax/h3', label: 'H3', sizes: ['1344x768'], quotes: { '4': 1.5 } })
    const q3 = computeBatchQuoteSummary([plan[0]], { model: h3Model, size: '1344x768', seconds: 4 })
    expect(q3.valid).toBe(false)
    expect(q3.modelBlockedReasons[SHOT1_ID]).toContain('4 秒 + 1344×768')
  })

  it('blocks a Seedance shot with both frame and reference edges before batch submission', () => {
    const original = makeDoc()
    const doc: CanvasDocument = {
      ...original,
      nodes: [...original.nodes, { id: IMG_ID, kind: 'image', x: 0, y: 0, title: '参考图', image: { route: 0, batchId: 'b1', itemId: 'i1', index: 0 } }],
      edges: [...original.edges, { source: IMG_ID, target: SHOT2_ID, role: 'reference' }],
    }
    const plan = buildBatchTopologyPlan(doc, makeBoard(doc), [SHOT2_ID])
    const model = makeModel({ id: 'seedance-2.5', provider: 'cc', supports_frames: true, max_references: 50, supports_combined_frames_and_references: false })
    expect(plan[0].blockedReason).toContain('参考图')
    expect(computeBatchQuoteSummary(plan, { model, size: '1280x720', seconds: 5 }).valid).toBe(false)
  })

  it('resolves direct image source when asset is available', () => {
    const doc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        { id: IMG_ID, kind: 'image', x: 0, y: 0, title: '原图', image: { route: 0, batchId: 'b1', itemId: 'i1', index: 0 } },
        { id: SHOT1_ID, kind: 'video-draft', x: 300, y: 0, title: '镜 1', prompt: '缓推镜头' },
      ],
      edges: [{ source: IMG_ID, target: SHOT1_ID, role: 'first_frame' }],
    }
    const board: CreativeCanvas = {
      ...makeBoard(doc),
      assets: { [IMG_ID]: { available: true } },
    }
    const plan = buildBatchTopologyPlan(doc, board, [SHOT1_ID])
    expect(plan).toHaveLength(1)
    expect(plan[0].inputMode).toBe('image')
    expect(plan[0].imageLocator).toEqual({ route: 0, batchId: 'b1', itemId: 'i1', index: 0 })
  })
})

describe('useCanvasBatchRender pipeline', () => {
  it('blocks start when real-time quote changed before any bind or submit', async () => {
    const doc = makeDoc()
    const board = makeBoard(doc)
    const bindSpy = vi.fn()
    const submitSpy = vi.fn()

    const runner = useCanvasBatchRender({
      getBoard: () => board,
      getDoc: () => doc,
      getUserId: () => 42,
      hasConflict: () => false,
      hasPendingSave: () => false,
      saveBoard: async () => true,
      refreshBoardSilently: async () => {},
      pinEdgeTakeId: () => true,
      fetchModels: async () => ({
        enabled: true,
        items: [makeModel({ quotes: { '5': 3.5 } })],
      }),
      bindAttempt: bindSpy,
      submitVideo: submitSpy,
    })

    const res = await runner.start({
      shotIds: [SHOT1_ID],
      modelId: 'kling-video-v3',
      size: '1280x720',
      seconds: 5,
      expectedUnitAmount: 2.5,
      expectedCurrency: 'CNY',
    })

    expect(res.ok).toBe(false)
    if (!res.ok) expect(res.quoteChanged).toBe(true)
    expect(bindSpy).not.toHaveBeenCalled()
    expect(submitSpy).not.toHaveBeenCalled()
  })

  it('chains continuation shot automatically: binds & generates shot1, pins take_id, extracts tail frame, then submits shot2', async () => {
    let doc = makeDoc()
    let board = makeBoard(doc, 3)

    const boundCalls: Array<{ nodeId: string; requestId: string; revision: number }> = []
    const submittedBodies: VideoSubmission[] = []
    const pinnedEdges: Array<{ source: string; target: string; takeId: string }> = []
    const extractedVideos: string[] = []

    const runner = useCanvasBatchRender({
      getBoard: () => board,
      getDoc: () => doc,
      getUserId: () => 42,
      hasConflict: () => false,
      hasPendingSave: () => false,
      saveBoard: async () => {
        board = { ...board, revision: board.revision + 1, document: doc }
        return true
      },
      refreshBoardSilently: async () => {},
      pinEdgeTakeId: (source, target, takeId) => {
        pinnedEdges.push({ source, target, takeId })
        doc = {
          ...doc,
          edges: doc.edges.map(e => (e.source === source && e.target === target ? { ...e, take_id: takeId } : e)),
        }
        return true
      },
      fetchModels: async () => ({ enabled: true, items: [makeModel()] }),
      extractTailFrame: async videoId => {
        extractedVideos.push(videoId)
        return VALID_PNG_DATA_URL
      },
      bindAttempt: async (_cid, nodeId, requestId, revision) => {
        boundCalls.push({ nodeId, requestId, revision })
      },
      submitVideo: async body => {
        submittedBodies.push(body)
        return {
          id: body.request_id,
          model: body.model,
          status: 'running',
          seconds: body.seconds || 5,
          size: body.size || '1280x720',
          created_at: '2026-12-09T12:00:00Z',
        }
      },
      pollVideoJob: async id => ({
        id,
        model: 'kling-video-v3',
        status: 'completed',
        seconds: 5,
        size: '1280x720',
        created_at: '2026-12-09T12:00:00Z',
      }),
      pollIntervalMs: 200,
    })

    const res = await runner.start({
      shotIds: [SHOT1_ID, SHOT2_ID],
      modelId: 'kling-video-v3',
      size: '1280x720',
      seconds: 5,
      audio: true,
      expectedUnitAmount: 2.5,
      expectedCurrency: 'CNY',
    })
    expect(res).toEqual({ ok: true, startedCount: 2 })

    // Wait for both chained shots to finish
    await vi.waitFor(() => {
      expect(runner.summary.value.completed).toBe(2)
      expect(runner.running.value).toBe(false)
    }, { timeout: 3000 })

    expect(boundCalls).toHaveLength(2)
    expect(boundCalls[0].nodeId).toBe(SHOT1_ID)
    expect(boundCalls[0].revision).toBe(3)
    expect(pinnedEdges).toEqual([{ source: SHOT1_ID, target: SHOT2_ID, takeId: boundCalls[0].requestId }])
    expect(extractedVideos).toEqual([boundCalls[0].requestId])
    expect(boundCalls[1].nodeId).toBe(SHOT2_ID)
    expect(boundCalls[1].revision).toBe(4)

    expect(submittedBodies).toHaveLength(2)
    expect(submittedBodies[0].first_frame).toBeUndefined()
    expect(submittedBodies[0].audio).toBe(true)
    expect(submittedBodies[1].first_frame).toBe(VALID_PNG_DATA_URL)
  })

  it('marks shot uncertain on 5xx/network failure after submit and refuses retry; skips downstream continuation', async () => {
    const doc = makeDoc()
    const board = makeBoard(doc)

    const runner = useCanvasBatchRender({
      getBoard: () => board,
      getDoc: () => doc,
      getUserId: () => 42,
      hasConflict: () => false,
      hasPendingSave: () => false,
      saveBoard: async () => true,
      refreshBoardSilently: async () => {},
      pinEdgeTakeId: () => true,
      fetchModels: async () => ({ enabled: true, items: [makeModel()] }),
      bindAttempt: async () => {},
      submitVideo: async () => {
        throw { status: 504, message: 'Gateway Timeout' }
      },
      pollIntervalMs: 200,
    })

    const res = await runner.start({
      shotIds: [SHOT1_ID, SHOT2_ID],
      modelId: 'kling-video-v3',
      size: '1280x720',
      seconds: 5,
      expectedUnitAmount: 2.5,
      expectedCurrency: 'CNY',
    })
    expect(res.ok).toBe(true)

    await vi.waitFor(() => {
      expect(runner.running.value).toBe(false)
    }, { timeout: 2000 })

    const s1 = runner.items.value.find(i => i.nodeId === SHOT1_ID)!
    const s2 = runner.items.value.find(i => i.nodeId === SHOT2_ID)!
    expect(s1.status).toBe('uncertain')
    expect(s1.retryable).toBe(false)
    expect(s2.status).toBe('skipped')
    // Uncertain submissions must NEVER be replayed
    expect(runner.retryItem(SHOT1_ID)).toBe(false)
  })

  it('uses no-video quote_id and 30-minute default poll timeout for CC Seedance 2.5 jobs', async () => {
    vi.useFakeTimers()
    try {
      const doc: CanvasDocument = {
        viewport: { x: 0, y: 0, zoom: 1 },
        nodes: [
          { id: SHOT1_ID, kind: 'video-draft', x: 0, y: 0, title: '镜 1', prompt: '古镇清晨航拍' },
        ],
        edges: [],
      }
      const board = makeBoard(doc)
      const ccModel = makeModel({
        id: 'seedance-2.5',
        label: 'Seedance 2.5 满血',
        provider: 'cc',
        billing_strategy: 'auto_optimal',
        min_seconds: 5,
        max_seconds: 30,
        default_seconds: 5,
        sizes: ['832x480', '1280x720', '1920x1080'],
        supports_audio: false,
        quote_id: 'q-cc-no-video',
        reference_video_quote_id: 'q-cc-with-video',
        quotes: { '5': 3.5, '20': 8.8 },
        size_quotes: { '1280x720': { '5': 3.5, '20': 8.8 } },
        reference_video_size_quotes: { '1280x720': { '5': 5.0, '20': 8.8 } },
      })

      const submitted: VideoSubmission[] = []
      let pollCount = 0
      const runner = useCanvasBatchRender({
        getBoard: () => board,
        getDoc: () => doc,
        getUserId: () => 42,
        hasConflict: () => false,
        hasPendingSave: () => false,
        saveBoard: async () => true,
        refreshBoardSilently: async () => {},
        pinEdgeTakeId: () => true,
        fetchModels: async () => ({ enabled: true, items: [ccModel] }),
        bindAttempt: async () => {},
        submitVideo: async (body) => {
          submitted.push(body)
          return {
            id: body.request_id,
            model: body.model,
            status: 'processing',
            seconds: body.seconds ?? 20,
            size: body.size ?? '1280x720',
            created_at: '2026-12-13T00:00:00Z',
          }
        },
        pollIntervalMs: 60_000,
        // Intentionally omit maxPollMs to verify CC default 30-minute window (> 15 min standard default)
        pollVideoJob: async (id) => {
          pollCount += 1
          return {
            id,
            model: 'seedance-2.5',
            status: pollCount >= 17 ? 'completed' : 'processing',
            seconds: 20,
            size: '1280x720',
            created_at: '2026-12-13T00:00:00Z',
          }
        },
      })

      const res = await runner.start({
        shotIds: [SHOT1_ID],
        modelId: 'seedance-2.5',
        size: '1280x720',
        seconds: 20,
        expectedUnitAmount: 8.8,
        expectedCurrency: 'CNY',
      })
      expect(res.ok).toBe(true)

      await vi.advanceTimersByTimeAsync(17 * 60_000 + 1_000)
      await flushPromises()

      expect(submitted).toHaveLength(1)
      expect(submitted[0].quote_id).toBe('q-cc-no-video')
      expect(submitted[0].seconds).toBe(20)
      expect(pollCount).toBe(17)
      expect(runner.items.value[0]?.status).toBe('completed')
      expect(runner.running.value).toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('BatchRenderQueueModal', () => {
  it('loads real-time models, shows total quote & chain badge, and emits startBatchRender on confirm', async () => {
    const doc = makeDoc()
    const board = makeBoard(doc)
    const wrapper = mount(BatchRenderQueueModal, {
      attachTo: document.body,
      props: {
        open: true,
        doc,
        board,
        shots: doc.nodes,
        completedMap: {},
        fetchModels: async () => ({ enabled: true, items: [makeModel()] }),
      },
    })

    await flushPromises()

    const modal = document.body.querySelector('.cc-batch-modal')
    expect(modal).not.toBeNull()
    expect(modal!.textContent).toContain('可灵 3.0')
    expect(modal!.textContent).toContain('续接「镜 1 · 远景」')
    expect(modal!.textContent).toContain('¥7.5')

    const confirmBtn = Array.from(modal!.querySelectorAll<HTMLButtonElement>('button')).find(b =>
      b.textContent?.includes('确认并一键全部生成'),
    )
    expect(confirmBtn).toBeDefined()
    expect(confirmBtn!.disabled).toBe(false)
    confirmBtn!.click()

    const emitted = wrapper.emitted('startBatchRender')
    expect(emitted).toHaveLength(1)
    expect(emitted![0][0]).toEqual({
      shotIds: [SHOT1_ID, SHOT2_ID, SHOT3_ID],
      modelId: 'kling-video-v3',
      size: '1280x720',
      seconds: 5,
      audio: false,
      expectedUnitAmount: 2.5,
      expectedCurrency: 'CNY',
    })

    // Manual fallback button still works
    const manualBtn = Array.from(modal!.querySelectorAll<HTMLButtonElement>('button')).find(b =>
      b.textContent?.includes('改为逐镜去工作台'),
    )
    expect(manualBtn).toBeDefined()
    manualBtn!.click()
    expect(wrapper.emitted('startQueue')?.[0]).toEqual([[SHOT1_ID, SHOT2_ID, SHOT3_ID]])

    wrapper.unmount()
  })

  it('defaults CC Seedance 2.5 to 1280x720 and surfaces auto-optimal billing copy', async () => {
    const doc = makeDoc()
    const board = makeBoard(doc)
    const ccModel = makeModel({
      id: 'seedance-2.5',
      label: 'Seedance 2.5 满血',
      provider: 'cc',
      billing_strategy: 'auto_optimal',
      min_seconds: 5,
      max_seconds: 30,
      default_seconds: 5,
      sizes: ['832x480', '1280x720', '1920x1080'],
      supports_audio: false,
      quote_id: 'q-cc-1',
      quotes: { '5': 3.5, '20': 8.8 },
      size_quotes: {
        '832x480': { '5': 1.75, '20': 4.5 },
        '1280x720': { '5': 3.5, '20': 8.8 },
        '1920x1080': { '5': 7.0, '20': 15.0 },
      },
    })
    const wrapper = mount(BatchRenderQueueModal, {
      attachTo: document.body,
      props: {
        open: true,
        doc,
        board,
        shots: doc.nodes,
        completedMap: {},
        fetchModels: async () => ({ enabled: true, items: [ccModel] }),
      },
    })

    await flushPromises()
    const modal = document.body.querySelector('.cc-batch-modal')!
    const sizeSelect = modal.querySelector<HTMLSelectElement>('select[aria-label="选择批量视频尺寸"]')!
    expect(sizeSelect.value).toBe('1280x720')
    expect(modal.textContent).toContain('自动择优计费')
    expect(modal.textContent).toContain('¥10.5')

    wrapper.unmount()
  })
})

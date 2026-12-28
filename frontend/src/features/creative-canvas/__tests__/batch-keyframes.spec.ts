import { flushPromises, mount } from '@vue/test-utils'
import { ref, shallowRef } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { BatchImageSubmitRequest } from '@/api/batchImage'
import BatchKeyframeModal from '../BatchKeyframeModal.vue'
import { useCanvasDocOps } from '../useCanvasDocOps'
import type { CanvasDocument, CreativeCanvas } from '../types'
import { createCanvasImageThumbCache } from '../imageThumbCache'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('@/api/client', () => ({ default: api, apiClient: api }))
const uid = (n: number) => `a0000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const model = {
  id: 'image-model', provider: 'provider', prices: { '1K': { min: 1, max: 2 } },
  official_prices: { '1K': { amount: 3, currency: 'CNY', unit: 'image' } },
  capabilities: { image_sizes: ['1K'], aspect_ratios: ['1:1', '9:16'], max_reference_images: 1, response_mime_types: ['image/png'] },
}
let wallet = 'on'
let status = 'succeeded'
let keys: number[]
const submissions = () => api.post.mock.calls.filter(([url]) => url.endsWith('/batches'))
const shot = { id: uid(1), kind: 'video-draft' as const, x: 520, y: 20, title: '雨夜', prompt: '推镜', keyframe_prompt: '夜雨', shot_size: '近景' }
const image = { id: uid(2), kind: 'image' as const, x: 10, y: 20, image: { route: 0, batchId: 'old', itemId: 'old', index: 0 } }

beforeEach(() => {
  wallet = 'on'
  status = 'succeeded'
  keys = [7]
  api.get.mockImplementation(async (url: string) => {
    if (url.endsWith('/keys')) return { headers: { 'x-image-studio-wallet': wallet }, data: {
      items: [{ id: 3, can_generate: false }, ...keys.map(id => ({ id, status: 'active' }))], pages: 1,
    } }
    if (url.endsWith('/models')) return { data: { data: [model] } }
    if (url.endsWith('/items')) return { data: { data: (submissions().at(-1)![1] as BatchImageSubmitRequest).items.map(i => ({
      custom_id: i.custom_id, status, image_count: status === 'succeeded' ? 1 : 0,
      error: status === 'failed' ? { message: '生成失败' } : undefined,
    })) } }
    if (url.endsWith('/content')) return { data: new Blob(['abc'], { type: 'image/png' }) }
    if (url.endsWith('/thumbnail')) return { data: null }
    return { data: { id: 'job', status: 'completed' } }
  })
  api.post.mockImplementation(async (url: string) => {
    if (url.endsWith('/resolve')) {
      const references = [1, 2].map(image_index => ({ character_id: 'da_cc_hero', image_index, uri: 'asset://da_cc_hero#v' + image_index, media_kind: 'image' }))
      return { data: {
        characters: [{ asset_id: 'da_cc_hero', allotted_refs: references.map(r => ({ ...r, source_asset_id: 'da_img_1', item_id: r.image_index })) }],
        merged: { prompt_prefix: '红衣', negative_prompt: '蓝衣', references },
      } }
    }
    return { data: { id: 'job', status: 'queued' } }
  })
})
afterEach(() => { vi.resetAllMocks() })

async function setup(existing = false, focusIds?: string[]) {
  const doc = shallowRef<CanvasDocument>({ viewport: { x: 0, y: 0, zoom: 1 }, nodes: [
    { ...shot, characters: [{ character_id: 'da_cc_hero' }] }, image,
    { id: uid(3), kind: 'note', x: 0, y: 600, prompt: '老街路灯' },
    { ...shot, id: uid(4), title: '空镜', prompt: '', keyframe_prompt: '' },
  ], edges: [
    { source: uid(3), target: shot.id },
    ...(existing ? [{ source: image.id, target: shot.id, role: 'first_frame' as const }] : []),
  ] })
  const board = shallowRef<CreativeCanvas | null>({ id: uid(5), revision: 1, title: '画布', updated_at: '', attempts: [],
    document: doc.value, assets: { [image.id]: { available: true } } })
  const ops = useCanvasDocOps(board, doc, vi.fn())
  const save = vi.fn(async () => {
    board.value = { ...board.value!, document: doc.value,
      assets: Object.fromEntries(doc.value.nodes.filter(n => n.image).map(n => [n.id, { available: true }])) }
    return true
  })
  const owner = ref(11)
  const editor = { ...ops, addImageNode: vi.fn(ops.addImageNode), doc, board, save, conflict: ref(false), boardSessionEpoch: ref(0) }
  const modal = mount(BatchKeyframeModal, { props: { editor, getOwnerId: () => owner.value, focusIds, thumbCache: createCanvasImageThumbCache() },
    global: { stubs: { teleport: true } } })
  await flushPromises()
  async function confirm() {
    await modal.get('[data-confirm]').trigger('click')
    await flushPromises()
  }
  return { modal, editor, confirm, owner }
}

describe('批量定帧', () => {
  it('模型与首帧都在加载时保留三个配置槽和本地镜头，禁止提交', async () => {
    api.get.mockImplementation(() => new Promise(() => {}))
    const { modal } = await setup(true)
    expect(modal.get('.kf-config [role="status"]').text()).toContain('正在读取可用生图模型')
    expect(modal.findAll('.kf-config .cc-config-placeholder')).toHaveLength(3)
    expect(modal.findAll('.kf-preview .cc-shimmer')).toHaveLength(1)
    expect(modal.get('.kf-list').text()).toContain('雨夜')
    expect(modal.get('[data-confirm]').attributes('disabled')).toBeDefined()
    modal.unmount()
  })

  it('先看钱包报价，明确确认后再合并角色与场景，按回执替换首帧并转入视频', async () => {
    const { modal, editor, confirm } = await setup(true, [shot.id])
    expect(modal.text()).toContain('确认生成 1 张首帧图')
    expect(modal.text()).toContain('1–2 点')
    expect(modal.text()).toContain('¥3')
    expect(api.post).not.toHaveBeenCalled()
    await confirm()
    await vi.waitFor(() => expect(editor.addImageNode).toHaveBeenCalledOnce())
    expect(api.post).toHaveBeenCalledWith('/assets/characters/resolve', {
      characters: ['da_cc_hero'], target: 'image', model: model.id, max_references: 1,
    })
    const [url, body, config] = submissions()[0]
    expect(url).toBe('/image-studio/wallet/batches')
    expect(config.headers['Idempotency-Key']).toMatch(/^[a-f0-9-]{36}$/)
    expect(config.skipAuthReplay).toBe(true)
    expect(body).toMatchObject({ model: model.id, provider: 'provider', aspect_ratio: '9:16', image_size: '1K' })
    const item = body.items[0]
    for (const token of ['红衣', '蓝衣', '夜雨', '近景', '老街路灯']) expect(item.prompt).toContain(token)
    expect(item.prompt).not.toContain('推镜')
    expect(api.get).toHaveBeenCalledWith('/assets/da_img_1/items/1/content', { responseType: 'blob' })
    expect(item.reference_images).toEqual([{ mime_type: 'image/png', data: 'YWJj' }])
    expect(editor.addImageNode).toHaveBeenCalledWith({ route: 0, batchId: 'job', itemId: item.custom_id, index: 0 }, '雨夜 · 首帧', expect.any(Object))
    const newId = editor.addImageNode.mock.results[0].value
    expect(editor.doc.value.edges).toEqual([{ source: uid(3), target: shot.id }, { source: newId, target: shot.id, role: 'first_frame' }])
    expect(editor.save).toHaveBeenCalledTimes(2)
    expect(modal.text()).toContain('已定帧')
    await modal.get('[data-video]').trigger('click')
    expect(modal.emitted('openBatchQueue')).toEqual([[[shot.id]]])
    expect(modal.emitted('close')).toHaveLength(1)
    modal.unmount()
  })

  it('默认排除已有首帧和空提示词，无路由时禁用', async () => {
    wallet = 'off'
    keys = []
    const { modal } = await setup(true)
    expect(modal.findAll('input:checked')).toHaveLength(0)
    expect(modal.text()).toContain('暂无可用')
    expect(modal.get('[data-confirm]').attributes('disabled')).toBeDefined()
    modal.unmount()
  })

  it('仅选择可用 Key，失败后重试要单独确认并换幂等键', async () => {
    wallet = 'off'
    status = 'failed'
    const { modal, confirm } = await setup()
    await confirm()
    await vi.waitFor(() => expect(modal.text()).toContain('生成失败'))
    expect(submissions()[0][2].headers['X-API-Key-ID']).toBe('7')
    await modal.get('[data-retry]').trigger('click')
    expect(submissions()).toHaveLength(1)
    await confirm()
    await vi.waitFor(() => expect(submissions()).toHaveLength(2))
    expect(submissions()[0][2].headers['Idempotency-Key']).not.toBe(submissions()[1][2].headers['Idempotency-Key'])
    modal.unmount()
  })

  it('轮询中不重复提交，按 custom_id 将乱序结果写回对应分镜', async () => {
    const { modal, editor, confirm } = await setup()
    editor.doc.value = { ...editor.doc.value, nodes: [shot, { ...shot, id: uid(7), title: '清晨', x: 1250 }], edges: [] }
    await flushPromises()
    await modal.findAll('input[type="checkbox"]')[1].setValue(true)
    expect(modal.text()).toContain('确认生成 2 张首帧图')
    expect(modal.text()).toContain('2–4 点')
    const items = () => (submissions()[0][1] as BatchImageSubmitRequest).items
    api.get.mockResolvedValueOnce({ data: { data: [model] } })
      .mockResolvedValueOnce({ data: { id: 'job', status: 'running' } })
      .mockImplementationOnce(async () => ({ data: { data: items().map(i => ({ ...i, status: 'running', image_count: 0 })) } }))
      .mockResolvedValueOnce({ data: { id: 'job', status: 'completed' } })
      .mockImplementationOnce(async () => ({ data: { data: [...items()].reverse().map(i => ({ ...i, status: 'success', image_count: 1 })) } }))
    vi.useFakeTimers()
    try {
      await confirm()
      expect(modal.text()).toContain('生成中')
      expect(editor.addImageNode).not.toHaveBeenCalled()
      await vi.advanceTimersByTimeAsync(3000)
      await flushPromises()
      expect(submissions()).toHaveLength(1)
      expect(editor.addImageNode).toHaveBeenCalledTimes(2)
      for (const [i, target] of [shot.id, uid(7)].entries()) {
        const edge = editor.doc.value.edges.find(e => e.target === target)
        expect(editor.doc.value.nodes.find(n => n.id === edge?.source)?.image?.itemId).toBe(items()[i].custom_id)
      }
    } finally {
      modal.unmount()
      vi.useRealTimers()
    }
  })

  it('保留尾帧，拒绝混用参考图或改动有回执的分镜', async () => {
    const { modal, editor, confirm } = await setup()
    editor.doc.value = { ...editor.doc.value, edges: [{ source: image.id, target: shot.id, role: 'reference' }] }
    await flushPromises()
    expect(modal.text()).toContain('参考图与首帧不可混用')
    expect(modal.get('[data-confirm]').attributes('disabled')).toBeDefined()
    editor.doc.value = { ...editor.doc.value, edges: [{ source: image.id, target: shot.id, role: 'last_frame' }] }
    editor.board.value = { ...editor.board.value!, attempts: [{ node_id: shot.id, request_id: uid(8), created_at: '' }] }
    await flushPromises()
    expect(modal.text()).toContain('输入已锁定')
    editor.board.value = { ...editor.board.value!, attempts: [] }
    await flushPromises()
    await confirm()
    await vi.waitFor(() => expect(modal.text()).toContain('已定帧'))
    expect(editor.doc.value.edges.map(e => e.role)).toEqual(['last_frame', 'first_frame'])
    modal.unmount()
  })

  it('已出图但原图未通过授权时保留旧首帧，不能直接重试扣费', async () => {
    const { modal, editor, confirm } = await setup(true, [shot.id])
    editor.save.mockResolvedValueOnce(true)
    await confirm()
    await vi.waitFor(() => expect(modal.text()).toContain('已出图'))
    expect(editor.doc.value.edges.at(-1)?.source).toBe(image.id)
    expect(modal.find('[data-retry]').exists()).toBe(false)
    modal.unmount()
  })

  it('提交超时后不重放，也不自动把失败镜头传给视频队列', async () => {
    const { modal, editor, confirm } = await setup()
    editor.doc.value = { ...editor.doc.value, nodes: [shot], edges: [] }
    api.post.mockRejectedValueOnce(new Error('网络超时'))
    await confirm()
    await vi.waitFor(() => expect(modal.text()).toContain('状态不明'))
    expect(submissions()).toHaveLength(1)
    expect(modal.find('[data-video]').exists()).toBe(false)
    expect(modal.get('[data-confirm]').attributes('disabled')).toBeDefined()
    modal.unmount()
  })

  it('提交前复核模型报价，变化时不提交', async () => {
    const { modal, editor, confirm } = await setup()
    editor.doc.value = { ...editor.doc.value, nodes: [shot], edges: [] }
    api.get.mockResolvedValueOnce({ data: { data: [{ ...model, prices: { '1K': { min: 9, max: 9 } } }] } })
    await confirm()
    expect(modal.text()).toContain('实时报价已变化')
    expect(submissions()).toHaveLength(0)
    modal.unmount()
  })

  it.each(['board', 'owner', 'close'])('隔离迟到轮询 %s', async change => {
    const { modal, editor, confirm, owner } = await setup()
    let finish!: (res: unknown) => void
    api.get.mockImplementationOnce(async () => ({ data: new Blob(['abc'], { type: 'image/png' }) }))
      .mockResolvedValueOnce({ data: { data: [model] } })
      .mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await confirm()
    await vi.waitFor(() => expect(finish).toBeTypeOf('function'))
    if (change === 'board') editor.board.value = { ...editor.board.value!, id: uid(99) }
    if (change === 'owner') owner.value++
    if (change === 'close') modal.unmount()
    finish({ data: { id: 'job', status: 'completed' } })
    await flushPromises()
    expect(editor.addImageNode).not.toHaveBeenCalled()
    expect(editor.save).not.toHaveBeenCalled()
    if (change !== 'close') modal.unmount()
  })
})

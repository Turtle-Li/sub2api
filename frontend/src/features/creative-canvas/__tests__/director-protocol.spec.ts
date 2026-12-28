import { describe, expect, it } from 'vitest'
import { cloneCanvasDocument, sanitizeNode } from '../document'
import {
  DEFAULT_DIRECTOR_PRESETS,
  buildAssistantSystemPrompt,
  buildStoryboardDirectorSystemPrompt,
  formatStoryboardPromptsForCopy,
  parseStoryboardBlueprint,
  toStoryboardApplyRequest,
} from '../directorProtocol'
import type { CanvasNodeDoc } from '../types'

describe('creative canvas AI director protocol', () => {
  it('round trips drama shot fields through the blueprint and document whitelist', () => {
    const fields = { shot_size: '特写', camera_move: '横摇', keyframe_prompt: '雨夜\n\t路灯', speaker: '@Lin' }
    const node = { id: '11111111-1111-4111-8111-111111111111', kind: 'video-draft' as const, x: 0, y: 0, ...fields }
    const dirty = { ...node, speaker: ' @Li\u0000n ', keyframe_prompt: ' 雨夜\r\n\t路\u0085灯 ' }
    const doc = cloneCanvasDocument({ viewport: { x: 0, y: 0, zoom: 1 }, nodes: [dirty], edges: [] })
    expect(doc.nodes[0]).toMatchObject(fields)
    expect(sanitizeNode({ ...dirty, kind: 'note' })).not.toHaveProperty('speaker')
    for (const [key, limit] of Object.entries({ shot_size: 32, camera_move: 64, speaker: 64, keyframe_prompt: 4000 })) {
      expect(sanitizeNode({ ...node, kind: 'video', [key]: '🦊'.repeat(limit + 1) })).toMatchObject({ [key]: '🦊'.repeat(limit) })
    }
    const blueprint = parseStoryboardBlueprint(JSON.stringify({ shots: [{ title: '第一镜', prompt: '雨夜', ...dirty }] }))!
    expect(toStoryboardApplyRequest(blueprint, { revision: 1 }).shots[0]).toMatchObject(fields)
    for (const id of ['comic_drama', 'short_drama']) {
      expect(DEFAULT_DIRECTOR_PRESETS.find(p => p.id === id)).toMatchObject({ defaultShots: 6, hint: expect.stringContaining('9:16') })
    }
  })

  it('parses fenced JSON storyboard blueprints and sanitizes colors, continuity and anchor refs', () => {
    const raw = [
      '好的，这是为您规划的分镜方案：',
      '```json',
      JSON.stringify({
        title: '霓虹雨夜追逐\u0007',
        group_color: 'invalid_color',
        anchors: [
          {
            key: 'char_1',
            title: '主角 · 林默',
            content: '黑风衣青年，左颊细疤，青橙霓虹反光',
            color: 'amber',
          },
          {
            key: 'char_1',
            title: '世界观基调',
            content: '暴雨湿滑沥青路面，高反差赛博霓虹',
            color: 'blue',
          },
        ],
        shots: [
          {
            title: '镜 1 · 霓虹雨巷',
            prompt: '广角低机位推进，暴雨倾盆的赛博霓虹窄巷',
            continuity: 'continue_prev',
            anchor_keys: ['char_1', 'missing_key', 'char_1'],
          },
          {
            title: '镜 2 · 回眸特写',
            prompt: '中近景跟拍，主角拉高风衣领口回头警觉凝视',
            continuity: 'continue_prev',
            anchor_keys: ['char_1'],
          },
        ],
      }),
      '```',
    ].join('\n')

    const parsed = parseStoryboardBlueprint(raw)
    expect(parsed).not.toBeNull()
    expect(parsed?.complete).toBe(true)
    expect(parsed?.title).toBe('霓虹雨夜追逐')
    expect(parsed?.group_color).toBe('teal')
    expect(parsed?.anchors).toHaveLength(2)
    expect(parsed?.anchors[1].key).toBe('char_1_2')
    expect(parsed?.shots).toHaveLength(2)
    // First shot is always normalized to root
    expect(parsed?.shots[0].continuity).toBe('root')
    expect(parsed?.shots[0].anchor_keys).toEqual(['char_1'])
    expect(parsed?.shots[1].continuity).toBe('continue_prev')
  })

  it('guarantees globally unique anchor keys even when colliding with suffixed keys (cast_3 / cast / cast)', () => {
    const parsed = parseStoryboardBlueprint(
      JSON.stringify({
        title: '锚点去重测试',
        anchors: [
          { key: 'cast_2', title: '配角', content: '配角设定' },
          { key: 'cast', title: '主角', content: '主角设定' },
          { key: 'cast', title: '分身', content: '分身设定' },
        ],
        shots: [
          { title: '镜 1', prompt: '画面', continuity: 'root', anchor_keys: ['cast_2', 'cast'] },
        ],
      }),
    )
    expect(parsed).not.toBeNull()
    const keys = parsed!.anchors.map(a => a.key)
    expect(new Set(keys).size).toBe(3)
    expect(keys).toEqual(['cast_2', 'cast', 'cast_3'])
    expect(parsed!.shots[0].anchor_keys).toEqual(['cast_2', 'cast'])
  })

  it('keeps distinct shot references when two long anchor keys share the same 64-char prefix', () => {
    const prefix = 'a'.repeat(64)
    const key1 = `${prefix}_hero`
    const key2 = `${prefix}_villain`
    const parsed = parseStoryboardBlueprint(
      JSON.stringify({
        title: '长键前缀碰撞',
        anchors: [
          { key: key1, title: '主角', content: '主角描述' },
          { key: key2, title: '反派', content: '反派描述' },
        ],
        shots: [
          { title: '镜 1', prompt: '画面 1', continuity: 'root', anchor_keys: [key1] },
          { title: '镜 2', prompt: '画面 2', continuity: 'continue_prev', anchor_keys: [key2] },
        ],
      }),
    )
    expect(parsed).not.toBeNull()
    const [a1, a2] = parsed!.anchors
    expect(a1.key).not.toBe(a2.key)
    expect(a1.key.length).toBeLessThanOrEqual(64)
    expect(a2.key.length).toBeLessThanOrEqual(64)
    expect(parsed!.shots[0].anchor_keys).toEqual([a1.key])
    expect(parsed!.shots[1].anchor_keys).toEqual([a2.key])
  })

  it('slices titles by Unicode code points without producing lone UTF-16 surrogates', () => {
    const titleWithEmoji = `${'x'.repeat(119)}🎬tail`
    const clean = sanitizeNode({
      id: '11111111-1111-4111-8111-111111111111',
      kind: 'note',
      x: 0,
      y: 0,
      title: titleWithEmoji,
    })
    expect(clean?.title).toBe(`${'x'.repeat(119)}🎬`)
    expect(Array.from(clean?.title ?? '')).toHaveLength(120)
  })

  it('extracts partial shots safely while streaming incomplete JSON', () => {
    const partial = [
      '```json',
      '{',
      '  "title": "清晨手冲咖啡",',
      '  "group_color": "amber",',
      '  "anchors": [{"key": "style", "title": "晨光色调", "content": "暖金柔光，浅景深", "color": "amber"}],',
      '  "shots": [',
      '    {"title": "镜 1 · 磨豆特写", "prompt": "微距俯拍，深烘咖啡豆落入磨豆机", "continuity": "root", "anchor_keys": ["style"]},',
      '    {"title": "镜 2 · 注水焖蒸", "prompt": "缓慢推近，细水流画圈注入',
    ].join('\n')

    const parsed = parseStoryboardBlueprint(partial)
    expect(parsed).not.toBeNull()
    expect(parsed?.complete).toBe(false)
    expect(parsed?.title).toBe('清晨手冲咖啡')
    expect(parsed?.anchors).toHaveLength(1)
    expect(parsed?.shots).toHaveLength(1)
    expect(parsed?.shots[0].title).toBe('镜 1 · 磨豆特写')
  })

  it('builds contract-compliant apply request payload with optional media source attachment', () => {
    const bp = parseStoryboardBlueprint(
      JSON.stringify({
        title: '旧书店星海',
        group_color: 'violet',
        anchors: [{ key: 'hero', title: '少女', content: '米白针织衫、齐肩黑发', color: 'rose' }],
        shots: [
          { title: '镜 1 · 推门', prompt: '中景缓推，木门吱呀打开', continuity: 'root', anchor_keys: ['hero'] },
          { title: '镜 2 · 萤火升起', prompt: '跟拍抬头仰望金色光点', continuity: 'continue_prev', anchor_keys: ['hero'] },
        ],
      }),
    )!

    const req = toStoryboardApplyRequest(bp, {
      revision: 5,
      sourceNodeId: '11111111-1111-4111-8111-111111111111',
      sourceEdgeRole: 'first_frame',
    })

    expect(req.revision).toBe(5)
    expect(req.graph_version).toBe(3)
    expect(req.source_node_id).toBe('11111111-1111-4111-8111-111111111111')
    expect(req.source_edge_role).toBe('first_frame')
    expect(req.anchors).toHaveLength(1)
    expect(req.shots).toHaveLength(2)
    expect(req.shots[0].continuity).toBe('root')
    expect(req.shots[1].continuity).toBe('continue_prev')
  })

  it('injects selected node context and existing notes into system prompts', () => {
    const sourceNode: CanvasNodeDoc = {
      id: '22222222-2222-4222-8222-222222222222',
      kind: 'image',
      x: 0,
      y: 0,
      title: '主角定妆照',
    }
    const noteNode: CanvasNodeDoc = {
      id: '33333333-3333-4333-8333-333333333333',
      kind: 'note',
      x: 100,
      y: 0,
      title: '色彩圣经',
      prompt: '冷青背景配暖琥珀主光',
    }
    const directorPrompt = buildStoryboardDirectorSystemPrompt({
      shotCount: 6,
      presetId: 'anime',
      sourceNode,
      sourceEdgeRole: 'reference',
      existingNotes: [noteNode],
    })
    expect(directorPrompt).toContain('6 个分镜')
    expect(directorPrompt).toContain('主角定妆照')
    expect(directorPrompt).toContain('全局视觉参考图')
    expect(directorPrompt).toContain('色彩圣经')

    const assistantPrompt = buildAssistantSystemPrompt({
      targetNode: {
        id: '44444444-4444-4444-8444-444444444444',
        kind: 'video-draft',
        x: 0,
        y: 0,
        title: '镜 1',
        prompt: '雨夜奔跑',
      },
      relatedNotes: [noteNode],
      action: 'camera',
    })
    expect(assistantPrompt).toContain('雨夜奔跑')
    expect(assistantPrompt).toContain('只输出修改后的最终提示词正文')
    expect(assistantPrompt).toContain('冷青背景配暖琥珀主光')
  })

  it('formats storyboard prompts cleanly for clipboard copy', () => {
    const text = formatStoryboardPromptsForCopy([
      { id: 'a', kind: 'video-draft', x: 0, y: 0, title: '镜 1', prompt: '广角推进' },
      { id: 'b', kind: 'video-draft', x: 0, y: 0, title: '镜 2', prompt: '特写回眸' },
    ])
    expect(text).toBe('1. 【镜 1】\n广角推进\n\n2. 【镜 2】\n特写回眸')
  })
})

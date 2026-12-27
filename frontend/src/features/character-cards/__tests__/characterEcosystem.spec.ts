import { describe, expect, it } from 'vitest'
import {
  isDigitalAssetURI,
  validateVideoImage,
  validateVideoReference,
  videoReferenceKind,
} from '@/features/video-studio/api'
import {
  documentUsesCanvasCharacters,
  sanitizeDocument,
  sanitizeNode,
} from '@/features/creative-canvas/document'
import {
  CANVAS_CHARACTER_GRAPH_VERSION,
  CANVAS_GRAPH_VERSION,
  requiredCanvasGraphVersion,
} from '@/features/creative-canvas/api'
import {
  buildStoryboardDirectorSystemPrompt,
  enforceCanonicalCastOnBlueprint,
  toStoryboardApplyRequest,
  type DirectorCastCharacter,
  type StoryboardBlueprint,
} from '@/features/creative-canvas/directorProtocol'
import { buildBatchTopologyPlan } from '@/features/creative-canvas/useCanvasBatchRender'
import { buildCharacterPromptInjection, pickCharacterImageMediaRefs } from '@/features/character-cards/handoff'
import type { CharacterCardBundle } from '@/types/digitalAsset'

const sampleCast: DirectorCastCharacter[] = [
  {
    asset_id: 'da_cc_xiaoya01',
    handle: 'xiaoya',
    mention_token: '@xiaoya',
    name: '林小雅',
    short_anchor: '24岁东亚女性，齐肩深棕微卷发，暖杏色羊绒开衫',
    full_anchor: '24岁东亚女性，齐肩深棕微卷发，暖杏色羊绒开衫，柔和自然光',
    voice_id: 'cv_xiaoya_01',
    voice_accessible: true,
  },
  {
    asset_id: 'da_cc_chenmo02',
    handle: 'chenmo',
    mention_token: '@chenmo',
    name: '陈默',
    short_anchor: '28岁东亚男性，黑色短发，深灰风衣',
    full_anchor: '28岁东亚男性，黑色短发，深灰风衣，微冷电影色调',
    voice_id: 'cv_chenmo_02',
    voice_accessible: false,
  },
]

describe('Phase 2 Character Card full-ecosystem frontend contracts', () => {
  it('validates asset:// URIs for zero-upload video and image references', () => {
    expect(isDigitalAssetURI('asset://da_cc_xiaoya01#portrait')).toBe(true)
    expect(isDigitalAssetURI('asset://da_cc_xiaoya01#plate_video')).toBe(true)
    expect(isDigitalAssetURI('https://example.com/a.png')).toBe(false)
    expect(isDigitalAssetURI('asset://../escape')).toBe(false)

    expect(videoReferenceKind('asset://da_cc_xiaoya01#portrait')).toBe('image')
    expect(videoReferenceKind('asset://da_cc_xiaoya01#plate_video')).toBe('video')
    expect(videoReferenceKind('asset://da_cc_xiaoya01', 'video/mp4')).toBe('video')
    expect(videoReferenceKind('asset://da_cc_xiaoya01', 'image/webp')).toBe('image')

    expect(() => validateVideoImage('asset://da_cc_xiaoya01#portrait')).not.toThrow()
    expect(() => validateVideoReference('asset://da_cc_xiaoya01#plate_video', 'video/mp4')).not.toThrow()
    expect(() => validateVideoReference('https://evil.example/video.mp4')).toThrow()
  })

  it('sanitizes Canvas v5 character_ref and node characters while preserving v4 compatibility', () => {
    const v4Doc = sanitizeDocument({
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        { id: '11111111-1111-4111-8111-111111111111', kind: 'video-draft', x: 0, y: 0, prompt: '纯文字分镜' },
      ],
      edges: [],
    })
    expect(documentUsesCanvasCharacters(v4Doc)).toBe(false)
    expect(requiredCanvasGraphVersion(v4Doc)).toBe(CANVAS_GRAPH_VERSION)

    // Invalid character_ref on video-draft is stripped; valid da_cc_ on note is preserved
    const noteNode = sanitizeNode({
      id: '22222222-2222-4222-8222-222222222222',
      kind: 'note',
      x: 10,
      y: 20,
      title: '角色 · 林小雅',
      prompt: '24岁东亚女性',
      color: 'violet',
      character_ref: 'da_cc_xiaoya01',
    })
    expect(noteNode?.character_ref).toBe('da_cc_xiaoya01')

    const draftNode = sanitizeNode({
      id: '33333333-3333-4333-8333-333333333333',
      kind: 'video-draft',
      x: 360,
      y: 20,
      prompt: '镜头缓缓推进',
      character_ref: 'da_cc_xiaoya01', // should be ignored on non-note
      characters: [
        { character_id: 'da_cc_xiaoya01', handle: 'xiaoya', name: '林小雅', voice_id: 'cv_xiaoya_01' },
        { character_id: 'invalid_id', handle: 'bad' },
      ],
    })
    expect(draftNode?.character_ref).toBeUndefined()
    expect(draftNode?.characters).toHaveLength(1)
    expect(draftNode?.characters?.[0]?.character_id).toBe('da_cc_xiaoya01')

    const v5Doc = sanitizeDocument({
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [noteNode!, draftNode!],
      edges: [{ source: noteNode!.id, target: draftNode!.id }],
    })
    expect(documentUsesCanvasCharacters(v5Doc)).toBe(true)
    expect(requiredCanvasGraphVersion(v5Doc)).toBe(CANVAS_CHARACTER_GRAPH_VERSION)
  })

  it('enforces canonical cast anchors in AI Director and preserves continue_prev + batch render compatibility', () => {
    const sysPrompt = buildStoryboardDirectorSystemPrompt({
      shotCount: 2,
      presetId: 'cinematic',
      cast: sampleCast,
    })
    expect(sysPrompt).toContain('cast_xiaoya')
    expect(sysPrompt).toContain('cast_chenmo')
    expect(sysPrompt).toContain('严禁篡改外貌与服饰特征')

    // Simulate LLM drifting appearance text & omitting second cast anchor
    const driftedBlueprint: StoryboardBlueprint = {
      title: '雨夜重逢',
      group_color: 'violet',
      anchors: [
        { key: 'cast_xiaoya', title: '小雅', content: '被模型擅自改写的错误外貌', color: 'amber' },
        { key: 'style_1', title: '影调', content: '青橙赛博雨夜胶片感', color: 'teal' },
      ],
      shots: [
        {
          title: '镜 1 · 窗边',
          prompt: '@xiaoya 站在霓虹雨窗前望向街角',
          narration: '雨下了一整夜。',
          continuity: 'root',
          anchor_keys: ['cast_xiaoya', 'style_1'],
        },
        {
          title: '镜 2 · 汇合',
          prompt: '陈默撑伞走近并递出怀表',
          narration: '你终于来了。',
          continuity: 'continue_prev',
          anchor_keys: ['style_1'],
        },
      ],
      complete: true,
    }

    const canonical = enforceCanonicalCastOnBlueprint(driftedBlueprint, sampleCast)
    const xiaoyaAnchor = canonical.anchors.find(a => a.key === 'cast_xiaoya')
    expect(xiaoyaAnchor?.character_id).toBe('da_cc_xiaoya01')
    expect(xiaoyaAnchor?.content).toBe(sampleCast[0].full_anchor)
    expect(canonical.shots[0]?.characters?.[0]?.voice_id).toBe('cv_xiaoya_01')
    // Chenmo's voice is inaccessible -> must NOT leak voice_id into shot ref
    expect(canonical.shots[1]?.characters?.[0]?.character_id).toBe('da_cc_chenmo02')
    expect(canonical.shots[1]?.characters?.[0]?.voice_id).toBeUndefined()

    const req = toStoryboardApplyRequest(canonical, { revision: 3 })
    expect(req.graph_version).toBe(5)
    expect(req.shots[1]?.continuity).toBe('continue_prev')
    expect(req.anchors?.[0]?.character_id).toBe('da_cc_xiaoya01')

    // Verify note -> draft annotation edge does NOT break continue_prev chain or batch render!
    const noteId = '22222222-2222-4222-8222-222222222222'
    const shot1Id = '33333333-3333-4333-8333-333333333333'
    const shot2Id = '44444444-4444-4444-8444-444444444444'
    const doc = sanitizeDocument({
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: [
        { id: noteId, kind: 'note', x: 0, y: 0, title: '角色 · 林小雅', prompt: sampleCast[0].full_anchor, character_ref: 'da_cc_xiaoya01' },
        { id: shot1Id, kind: 'video-draft', x: 320, y: 0, title: '镜 1', prompt: '开场镜头', characters: [{ character_id: 'da_cc_xiaoya01' }] },
        { id: shot2Id, kind: 'video-draft', x: 680, y: 0, title: '镜 2', prompt: '续拍镜头', characters: [{ character_id: 'da_cc_xiaoya01' }] },
      ],
      edges: [
        { source: noteId, target: shot1Id },
        { source: noteId, target: shot2Id },
        { source: shot1Id, target: shot2Id },
      ],
    })
    const plan = buildBatchTopologyPlan(doc, null, [shot1Id, shot2Id])
    expect(plan).toHaveLength(2)
    expect(plan[0]?.blockedReason).toBeUndefined()
    expect(plan[1]?.blockedReason).toBeUndefined()
    expect(plan[1]?.inputMode).toBe('pending-upstream-tail')
    expect(plan[1]?.upstreamDraftId).toBe(shot1Id)
  })

  it('omits card name from prompt injection and prioritizes turnaround image slots', () => {
    const bundle = {
      asset: { id: 'da_cc_test01', name: '绝不印在图上的卡片名' },
      handle: 'xiaoya',
      mention_token: '@xiaoya',
      appearance_prompt: '齐肩黑发，米色风衣，清冷电影光',
      style_tags: ['胶片感'],
      reference_images: [
        { slot: 'back', asset_uri: 'asset://da_cc_test01#back', mime_type: 'image/png', content_path: '/a' },
        { slot: 'front', asset_uri: 'asset://da_cc_test01#front', mime_type: 'image/png', content_path: '/b' },
        { slot: 'portrait', asset_uri: 'asset://da_cc_test01#portrait', mime_type: 'image/png', content_path: '/c' },
        { slot: 'side', asset_uri: 'asset://da_cc_test01#side', mime_type: 'image/png', content_path: '/d' },
      ],
    } as unknown as CharacterCardBundle

    const injected = buildCharacterPromptInjection(bundle)
    expect(injected).not.toContain('绝不印在图上的卡片名')
    expect(injected).toContain('[@xiaoya]')
    expect(injected).toContain('胶片感')

    const picked = pickCharacterImageMediaRefs(bundle, 3)
    expect(picked.map(item => item.slot)).toEqual(['portrait', 'front', 'side'])
  })
})

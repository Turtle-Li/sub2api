import { describe, expect, it } from 'vitest'
import { compileCanvasToTTCutProject, compileSubtitlesToSrt } from '../ttcutExport'
import type { CanvasAssemblySpec } from '../exportApi'
import type { CanvasDocument } from '../types'

const doc: CanvasDocument = {
  viewport: { x: 0, y: 0, zoom: 1 },
  nodes: [
    { id: 'n2', kind: 'video', video_id: 'v2', narration: '第二句', x: 0, y: 0 },
    { id: 'n1', kind: 'video', video_id: 'v1', narration: '第一句', voiceover_audio_id: 'vo', x: 200, y: 0 },
  ],
  edges: [{ source: 'n1', target: 'n2' }],
}
const assembly: CanvasAssemblySpec = {
  clips: [
    { node_id: 'n1', enabled: true, trim_start_ms: 500, trim_end_ms: 2500, video_volume: 0, voiceover_volume: 0.5 },
    { node_id: 'n2', enabled: true, trim_end_ms: 3000, video_volume: 5, transition: 'fade', transition_ms: 400 },
  ],
  bgm: { audio_id: 'music', volume: 0.0001, loop: true, ducking: true, start_offset_ms: 500, fade_in_ms: 200, fade_out_ms: 300 },
}
const authored = { ...doc, extensions: { assembly } }
const options = { boardId: 'canvas', durationsMs: { music: 2000, vo: 1200 } }
const allowed = new Set('id type asset_id track_id placement source_in_ticks duration_ticks rate muted audio_linked audio_gain_db fade_in_ticks fade_out_ticks fit_mode opacity scale position_x position_y rotation_deg freeze_tail_ticks text style_ref label'.split(' '))

describe('TT Cut 1.0 linked export', () => {
  it('matches strict Rust item and mode-tagged placement records with exact tick units', () => {
    const { project, shotCount, subtitleCount } = compileCanvasToTTCutProject(authored, options)
    expect([shotCount, subtitleCount]).toEqual([2, 2])
    expect(project).toMatchObject({ schema_version: '1.0', revision: 1, carry_mode: 'linked', active_sequence_id: 'seq_main', checkpoints: [], idempotency_log: {} })
    const seq = project.sequences.seq_main
    expect(seq.ticks_per_second).toBe(240000)
    expect(seq.tracks.map(t => t.id)).toEqual(['v_main', 'a_voice', 's_main', 'a_bgm'])
    expect(seq.transitions[0]).toEqual({ id: 'tr_c02', from: 'c01', to: 'c02', effect_id: 'tt.transition.cross_dissolve', version: 1, timing_mode: 'overlap', duration_ticks: 96000, alignment: 'center', on_insufficient_handles: 'shorten' })
    for (const item of Object.values(seq.items)) {
      expect(Object.keys(item).filter(k => !allowed.has(k))).toEqual([])
      const keys = { spine: ['mode'], item_edge: ['edge', 'mode', 'offset_ticks', 'target_id'], absolute: ['mode', 'start_ticks'] }
      expect(Object.keys(item.placement).sort()).toEqual(keys[item.placement.mode])
    }
    expect(seq.items.c01).toMatchObject({ source_in_ticks: 120000, muted: true, audio_gain_db: 0 })
    expect(seq.items.c02?.audio_gain_db).toBe(12)
    expect(seq.items.vo_c01?.audio_gain_db).toBeCloseTo(-6.0206)
    expect(seq.items.vo_c01?.duration_ticks).toBe(1200 * 240)
    expect(seq.items.music?.audio_gain_db).toBe(-60)
    const music = Object.values(seq.items).filter(i => i.track_id === 'a_bgm')
    expect(music.map(i => [i.placement, i.source_in_ticks, i.duration_ticks])).toEqual([
      [{ mode: 'absolute', start_ticks: 0 }, 120000, 360000],
      [{ mode: 'absolute', start_ticks: 360000 }, 0, 480000],
      [{ mode: 'absolute', start_ticks: 840000 }, 0, 264000],
    ])
    expect(music.map(i => [i.fade_in_ticks, i.fade_out_ticks])).toEqual([[48000, 0], [0, 0], [0, 72000]])
    expect(project.assets.video_v1?.locations).toEqual([{ kind: 'cloud', fetch_path: '/api/v1/cli/v1/video/jobs/v1/content' }])
    expect(project.assets.video_v1).not.toHaveProperty('type')
  })

  it('uses topology when no authored clips exist and shares transition-adjusted caption timing', () => {
    expect(compileSubtitlesToSrt(doc)).toContain('1\n00:00:00,000 --> 00:00:05,000\n第一句')
    expect(compileSubtitlesToSrt(authored, options)).toBe('1\n00:00:00,000 --> 00:00:01,600\n第一句\n\n2\n00:00:01,600 --> 00:00:04,600\n第二句\n')
    expect(compileCanvasToTTCutProject(authored, options).project.sequences.seq_main.items.cap_c01?.duration_ticks).toBe(1600 * 240)
    const cues = [{ start_ms: 3600123, end_ms: 3601234, text: '人工字幕' }]
    const edited = { ...doc, assembly: { ...assembly, subtitles: { enabled: true, cues } } }
    expect(compileSubtitlesToSrt(edited)).toBe('1\n01:00:00,123 --> 01:00:01,234\n人工字幕\n')
    expect(compileCanvasToTTCutProject(edited).project.sequences.seq_main.items.sub_1?.placement).toEqual({ mode: 'absolute', start_ticks: 3600123 * 240 })
  })

  it('selects completed pinned jobs, ignores failed takes and never treats a request ID as media', () => {
    const draft = { ...doc, nodes: [{ id: 'draft', kind: 'video-draft' as const, pinned_id: 'pin', x: 0, y: 0 }] }
    const attempts = ['pin', 'newer', 'failed'].map((request_id, i) => ({
      node_id: 'draft', request_id, created_at: '2026-12-2' + i,
      job: { id: 'media_' + i, status: i === 2 ? 'failed' : 'completed', seconds: 3 },
    })) as unknown as import('../types').CanvasAttempt[]
    const { project, subtitleCount } = compileCanvasToTTCutProject(draft, { attempts })
    expect(project.sequences.seq_main.items.c01?.asset_id).toBe('video_media_0')
    expect(subtitleCount).toBe(0)
    expect(compileSubtitlesToSrt(draft, { attempts })).toBe('')
    expect(() => compileCanvasToTTCutProject(draft)).toThrow('已完成')
  })

  it('never copies bearer credentials, signed URLs or arbitrary locations to JSON or SRT', () => {
    const signed = 'https://example.test/clip?X-Amz-Signature=SECRET&Expires=9&token=SECRET&api_key=SECRET'
    const unsafe = { ...doc, nodes: doc.nodes.map(n => ({ ...n, url: signed, narration: 'Authorization: Bearer SECRET' })),
      assembly: { ...assembly, bgm: { ...assembly.bgm!, audio_id: signed } } }
    const result = compileCanvasToTTCutProject(unsafe, { title: signed, boardId: 'token=SECRET' })
    expect(result.warnings.length).toBeGreaterThan(0)
    expect(JSON.stringify(result) + compileSubtitlesToSrt(unsafe)).not.toMatch(/SECRET|Signature|Expires|api_key|Authorization|Bearer|token=|example\.test/i)
  })

  it('does not emit false sensitive-link warnings for normal preview URLs inside board metadata', () => {
    const withNormalPreview = {
      ...authored,
      nodes: authored.nodes.map(n => ({ ...n, ref_uri: 'asset://char_01#portrait' })),
    } as CanvasDocument
    const assets = {
      n1: { available: true, job: { id: 'v1', status: 'completed', video_url: 'https://cdn.example.test/v1.mp4', actual_duration_ms: 3000 } },
      n2: { available: true, job: { id: 'v2', status: 'completed', video_url: 'https://cdn.example.test/v2.mp4', actual_duration_ms: 3000 } },
    } as unknown as import('../types').CreativeCanvas['assets']
    const result = compileCanvasToTTCutProject(withNormalPreview, { ...options, assets })
    expect(result.warnings).toEqual([])
    expect(JSON.stringify(result.project)).not.toContain('cdn.example.test')
  })
})

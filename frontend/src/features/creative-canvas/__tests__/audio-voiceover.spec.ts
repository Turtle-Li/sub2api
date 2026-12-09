import { describe, expect, it } from 'vitest'
import {
  countTTSBillableChars,
  estimateTTSCost,
  formatAudioCost,
  formatAudioDuration,
  type AudioStudioModel,
} from '../audioApi'
import {
  buildStoryboardDirectorSystemPrompt,
  parseStoryboardBlueprint,
  toStoryboardApplyRequest,
} from '../directorProtocol'
import { createCanvasUuid, sanitizeNode } from '../document'

describe('Audio Studio TTS billing helpers', () => {
  it('counts Han characters as 2 chars and strips SSML for Qwen TTS', () => {
    expect(countTTSBillableChars('<speak>你好AB</speak>', 'qwen_han2')).toBe(6)
    expect(countTTSBillableChars('你好AB', 'unicode_rune')).toBe(4)
  })

  it('estimates cost accurately for per-1M-char and per-request models', () => {
    const qwenModel: AudioStudioModel = {
      id: 'qwen-audio-3.1-tts-plus',
      name: 'qwen-audio-3.1-tts-plus',
      provider: 'qwen',
      price_per_1m_chars: 100,
      currency: 'CNY',
      supports_speed: true,
      supports_custom_voice: true,
      char_weight_mode: 'qwen_han2',
    }
    const est = estimateTTSCost(qwenModel, '雨夜霓虹')
    expect(est.chars).toBe(8)
    expect(est.cost).toBeCloseTo(0.0008, 6)
    expect(formatAudioCost(est.cost, 'CNY')).toBe('¥0.0008')

    const perReqModel: AudioStudioModel = {
      id: 'grok-tts',
      name: 'grok-tts',
      provider: 'grok',
      price_per_request: 0.05,
      currency: 'USD',
      supports_speed: true,
      supports_custom_voice: true,
    }
    const estReq = estimateTTSCost(perReqModel, 'Hello')
    expect(estReq.cost).toBe(0.05)
    expect(formatAudioCost(estReq.cost, 'USD')).toBe('$0.050')
  })

  it('formats audio durations cleanly', () => {
    expect(formatAudioDuration(4200)).toBe('4.2s')
    expect(formatAudioDuration(65000)).toBe('1:05')
    expect(formatAudioDuration(0)).toBe('')
  })
})

describe('Canvas V4 narration protocol & director integration', () => {
  it('includes narration schema in director prompt by default and parses blueprint narration', () => {
    const promptWithNarration = buildStoryboardDirectorSystemPrompt({
      shotCount: 3,
      presetId: 'cinematic',
      includeNarration: true,
    })
    expect(promptWithNarration).toContain('"narration"')

    const promptWithoutNarration = buildStoryboardDirectorSystemPrompt({
      shotCount: 3,
      presetId: 'cinematic',
      includeNarration: false,
    })
    expect(promptWithoutNarration).not.toContain('"narration"')

    const parsed = parseStoryboardBlueprint(
      JSON.stringify({
        title: '霓虹雨夜',
        group_color: 'teal',
        shots: [
          {
            title: '镜 1 · 入巷',
            prompt: '暴雨夜巷中黑风衣侦探缓缓前行',
            narration: '这座城市从不在雨夜里入睡。',
            continuity: 'root',
          },
        ],
      }),
    )
    expect(parsed).not.toBeNull()
    expect(parsed!.shots[0]?.narration).toBe('这座城市从不在雨夜里入睡。')

    const req = toStoryboardApplyRequest(parsed!, { revision: 2 })
    expect(req.graph_version).toBe(4)
    expect(req.shots[0]?.narration).toBe('这座城市从不在雨夜里入睡。')
  })

  it('preserves narration and voiceover_audio_id only on video-draft and video nodes', () => {
    const audioId = createCanvasUuid()
    const draft = sanitizeNode({
      id: createCanvasUuid(),
      kind: 'video-draft',
      x: 10,
      y: 20,
      narration: '第一镜旁白',
      voiceover_audio_id: audioId,
    })
    expect(draft?.narration).toBe('第一镜旁白')
    expect(draft?.voiceover_audio_id).toBe(audioId)

    const note = sanitizeNode({
      id: createCanvasUuid(),
      kind: 'note',
      x: 10,
      y: 20,
      narration: '不应保留在便签节点',
      voiceover_audio_id: audioId,
    })
    expect(note?.narration).toBeUndefined()
    expect(note?.voiceover_audio_id).toBeUndefined()

    const badAudio = sanitizeNode({
      id: createCanvasUuid(),
      kind: 'video-draft',
      x: 0,
      y: 0,
      voiceover_audio_id: 'https://evil.example/a.mp3',
    })
    expect(badAudio?.voiceover_audio_id).toBeUndefined()
  })
})

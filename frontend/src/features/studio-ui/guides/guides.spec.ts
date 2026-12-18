import { describe, expect, it } from 'vitest'
import { defaultStudioGuideTemplate, studioGuide } from './index'

describe.each(['image', 'video'] as const)('%s agent handout', kind => {
  const origin = 'https://panel.example'

  it('uses Turtle branding with zero sub2 leakage, standard endpoints, and cloud/list isolation', () => {
    const doc = studioGuide(kind, 'https://gateway.example/api/v1/', origin)
    expect(doc).toContain("TURTLE_API_BASE='https://gateway.example/v1'")
    expect(doc).toContain('https://api-proxy.turtleligpt.com/v1')
    expect(doc).toContain(kind === 'image' ? '$TURTLE_IMAGE_API_KEY' : '$TURTLE_VIDEO_API_KEY')
    expect(doc).toContain('API 密钥')
    expect(doc).toContain('Turtle')
    expect(doc).toContain('聚合分组')
    expect(doc).toContain('云盘')
    // Must not contain any sub/sub2 branding or legacy media-agent endpoints
    expect(doc).not.toMatch(/sub2|subapi|SUB2_/i)
    expect(doc).not.toMatch(/管理生图 Key|管理生视频 Key|\/channels\/\$CHANNEL|\/v1\/media\/(?:image|video)/)
    expect(doc).not.toMatch(/\{\{GATEWAY_V1\}\}|\/api\/v1\/(?:image|video)-studio|\bsk-[\w-]{20,}/)
    // Must not lecture users to avoid pasting keys or force CLI .env setup
    expect(doc).not.toContain('切勿把明文 Key 直接粘贴到聊天框')
    expect(doc).not.toContain('切勿直接粘贴到 AI 聊天框')

    if (kind === 'image') {
      expect(doc).toContain('方式 A（推荐）：全平台通用 / 批量异步生图接口')
      expect(doc).toContain('方式 B：单次实时生图 / 改图')
      expect(doc).toContain('"$TURTLE_API_BASE/images/batches/models"')
      expect(doc).toContain('"$TURTLE_API_BASE/images/batches"')
      expect(doc).toContain('"$TURTLE_API_BASE/images/batches/$JOB_ID"')
      expect(doc).toContain('"$TURTLE_API_BASE/images/batches/$JOB_ID/items"')
      expect(doc).toContain('"$TURTLE_API_BASE/images/batches/$JOB_ID/items/shot-01/direct"')
      expect(doc).toContain('"$TURTLE_API_BASE/images/batches/$JOB_ID/result-files"')
      expect(doc).toContain('succeeded')
      expect(doc).not.toMatch(/\/items\/(?:shot-01|\{custom_id\})\/(?:content|download-url)\b/)
      expect(doc).toContain('"$TURTLE_API_BASE/images/generations"')
      expect(doc).toContain('"$TURTLE_API_BASE/images/edits"')
      expect(doc).toContain('gpt-image-2.6-sunburst')
      expect(doc).toContain('gemini-3-pro-image')
      expect(doc).toContain('wan2.7-image-pro')
      expect(doc).toContain('doubao-seedream-5-0-pro-260628')
      expect(doc).toContain('cn:hunyuan-image-alpha')
      expect(doc).toContain('超分')
      expect(doc).toContain('API key group platform is not gemini')
      expect(doc).toContain('BATCH_IMAGE_ARCHIVE_CLIENT_REQUIRED')
      expect(doc).toContain('result_available')
      expect(doc).toContain('inlineData')
    } else {
      expect(doc).toContain('"$TURTLE_API_BASE/models"')
      expect(doc).toContain('"$TURTLE_API_BASE/videos"')
      expect(doc).toContain('"$TURTLE_API_BASE/videos/$JOB"')
      expect(doc).toContain('"$TURTLE_API_BASE/videos/$JOB/content"')
      expect(doc).toContain('wan/wan3.0-video-prime')
      expect(doc).toContain('wan/wan2.7-t2v')
      expect(doc).toContain('wan/wan2.7-i2v')
      expect(doc).toContain('wan/wan2.7-r2v')
      expect(doc).toContain('seedance-2.5')
      expect(doc).toContain('seedance-2.5-portrait')
      expect(doc).toContain('首尾帧与参考素材互斥')
      expect(doc).toContain('图1作为开场画面')
      expect(doc).not.toMatch(/seedance-2\.[05].*同传/i)
    }
    expect(doc).not.toContain(kind === 'image' ? '$TURTLE_VIDEO_API_KEY' : '$TURTLE_IMAGE_API_KEY')
  })

  it('works on same-origin installations and local development', () => {
    expect(studioGuide(kind, '', origin)).toContain("TURTLE_API_BASE='https://panel.example/v1'")
    expect(studioGuide(kind, 'http://[::1]:9090/', origin)).toContain("TURTLE_API_BASE='http://[::1]:9090/v1'")
  })

  it.each([
    'http://gateway.example',
    'https://user:secret@gateway.example',
    'https://gateway.example/v1?k=secret',
    "https://bad'name.example",
    "https://gateway.example/path'name",
    '/not-an-absolute-url',
  ])('does not emit unsafe shell or credential destinations: %s', value => {
    expect(studioGuide(kind, value, origin)).toContain("TURTLE_API_BASE='https://replace-with-your-gateway.invalid/v1'")
  })

  it('prefers custom markdown override while still resolving {{GATEWAY_V1}} and falling back on blank override', () => {
    const custom = '# Custom\nURL={{GATEWAY_V1}}'
    expect(studioGuide(kind, 'https://api.example/v1', origin, custom)).toBe('# Custom\nURL=https://api.example/v1')
    expect(studioGuide(kind, 'https://api.example/v1', origin, '   \n\t  ')).toBe(
      studioGuide(kind, 'https://api.example/v1', origin),
    )
    expect(defaultStudioGuideTemplate(kind)).toContain('{{GATEWAY_V1}}')
  })
})

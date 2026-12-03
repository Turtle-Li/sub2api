import { describe, expect, it } from 'vitest'
import { studioGuide } from './index'

describe.each(['image', 'video'] as const)('%s agent handout', kind => {
  const origin = 'https://panel.example'
  it('uses standard gateway API endpoints and regular API key env var, and clarifies cloud/list isolation', () => {
    const doc = studioGuide(kind, 'https://gateway.example/sub/api/v1/', origin)
    expect(doc).toContain("API='https://gateway.example/sub/v1'")
    expect(doc).toContain(kind === 'image' ? '$SUB2_IMAGE_API_KEY' : '$SUB2_VIDEO_API_KEY')
    expect(doc).toContain('.env')
    expect(doc).toContain('API 密钥')
    expect(doc).toContain(kind === 'image' ? '生图聚合分组' : '生视频聚合分组')
    expect(doc).toContain('不')
    expect(doc).toContain('云盘')
    expect(doc).not.toMatch(/管理生图 Key|管理生视频 Key|\/channels\/\$CHANNEL|\/v1\/media\/(?:image|video)/)
    expect(doc).not.toMatch(/\{\{GATEWAY_V1\}\}|\/api\/v1\/(?:image|video)-studio|\bsk-[\w-]{20,}/)
    expect(doc).toContain('"$API/models"')
    if (kind === 'image') {
      expect(doc).toContain('"$API/images/generations"')
      expect(doc).toContain('"$API/images/edits"')
      expect(doc).toContain('"$API/images/batches/models"')
      expect(doc).toContain('"$API/images/batches"')
      expect(doc).toContain('"$API/images/batches/$JOB"')
      expect(doc).toContain('"$API/images/batches/$JOB/items"')
      expect(doc).toContain('超分')
    } else {
      expect(doc).toContain('"$API/videos"')
      expect(doc).toContain('"$API/videos/$JOB"')
      expect(doc).toContain('"$API/videos/$JOB/content"')
    }
    expect(doc).not.toContain(kind === 'image' ? '$SUB2_VIDEO_API_KEY' : '$SUB2_IMAGE_API_KEY')
  })
  it('works on same-origin installations and local development', () => {
    expect(studioGuide(kind, '', origin)).toContain("API='https://panel.example/v1'")
    expect(studioGuide(kind, 'http://[::1]:9090/', origin)).toContain("API='http://[::1]:9090/v1'")
  })
  it.each(['http://gateway.example','https://user:secret@gateway.example','https://gateway.example/v1?k=secret',
    'https://bad\'name.example','https://gateway.example/path\'name','/not-an-absolute-url'])('does not emit unsafe shell or credential destinations: %s', value => {
    expect(studioGuide(kind, value, origin)).toContain("API='https://replace-with-your-gateway.invalid/v1'")
  })
})

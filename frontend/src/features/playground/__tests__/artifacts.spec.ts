import { describe, expect, it } from 'vitest'
import {
  ARTIFACT_SANDBOX_CSP,
  buildSafeSandboxHtml,
  extractArtifactsFromMarkdown,
  extractTemplateVariables,
  interpolateTemplate,
  parseJsonArtifact,
  suggestArtifactFilename,
} from '../artifacts'

describe('playground artifacts engine', () => {
  it('extracts HTML, SVG, JSON, and streaming unclosed code blocks', () => {
    const md = [
      'Here is your landing page:',
      '```html',
      '<!doctype html><html><head><title>Nebula Demo</title></head><body><h1>Hi</h1></body></html>',
      '```',
      'And an SVG icon:',
      '```svg',
      '<svg viewBox="0 0 24 24"><title>Prism</title><circle cx="12" cy="12" r="8"/></svg>',
      '```',
      'And a streaming JSON draft:',
      '```json',
      '{"scene": 1, "shot": "wide"}',
    ].join('\n')

    const list = extractArtifactsFromMarkdown(md, 'msg_1')
    expect(list).toHaveLength(3)

    expect(list[0].kind).toBe('html')
    expect(list[0].title).toBe('Nebula Demo')
    expect(list[0].complete).toBe(true)

    expect(list[1].kind).toBe('svg')
    expect(list[1].title).toBe('Prism')
    expect(list[1].complete).toBe(true)

    expect(list[2].kind).toBe('json')
    expect(list[2].complete).toBe(false)
  })

  it('injects zero-egress CSP and strips meta refresh / csp override / base tags in sandbox HTML', () => {
    const [artifact] = extractArtifactsFromMarkdown(
      [
        '```html',
        '<!doctype html><html><head>',
        '<meta http-equiv="Content-Security-Policy" content="default-src *">',
        '<meta http-equiv="refresh" content="0;url=https://evil.test">',
        '<base href="https://evil.test/">',
        '<title>Safe</title>',
        '</head><body><button>OK</button></body></html>',
        '```',
      ].join('\n'),
      'msg_sec'
    )

    const srcdoc = buildSafeSandboxHtml(artifact, 'dark')
    expect(srcdoc).toContain(ARTIFACT_SANDBOX_CSP)
    expect(srcdoc).not.toContain('default-src *')
    expect(srcdoc).not.toContain('evil.test')
    expect(srcdoc).not.toContain('<base')
    expect(srcdoc).toContain('<button>OK</button>')
  })

  it('validates and formats JSON artifacts and suggests safe filenames', () => {
    const ok = parseJsonArtifact('{"a":1,"b":[2,3]}')
    expect(ok.valid).toBe(true)
    expect(ok.topLevelType).toBe('object')
    expect(ok.entryCount).toBe(2)
    expect(ok.formatted).toContain('\n')

    const bad = parseJsonArtifact('{"a": ')
    expect(bad.valid).toBe(false)
    expect(bad.error).toBeTruthy()

    const [svgArt] = extractArtifactsFromMarkdown(
      '```svg\n<svg><title>Router Flow</title></svg>\n```',
      'msg_2'
    )
    expect(suggestArtifactFilename(svgArt)).toBe('router-flow.svg')
  })

  it('extracts and interpolates Chinese and English {{variables}} cleanly', () => {
    const template = '为「{{产品名称}}」设计 {{视觉风格}} 页面，重复引用 {{产品名称}} 和 {{model_id}}'
    expect(extractTemplateVariables(template)).toEqual(['产品名称', '视觉风格', 'model_id'])

    const rendered = interpolateTemplate(template, {
      产品名称: 'TTAPI Studio',
      视觉风格: '暗夜玻璃',
    })
    expect(rendered).toBe('为「TTAPI Studio」设计 暗夜玻璃 页面，重复引用 TTAPI Studio 和 {{model_id}}')
  })
})

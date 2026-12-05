import image from './image.md?raw'
import video from './video.md?raw'

export type StudioGuideKind = 'image' | 'video'
const guides = { image, video } satisfies Record<StudioGuideKind, string>

// This value is pasted into a shell literal. Never copy query strings, credentials,
// custom shell syntax, or a panel JWT endpoint into a bearer-authenticated example.
function publicGateway(setting: string, origin: string): string {
  const invalid = 'https://replace-with-your-gateway.invalid/v1'
  try {
    const url = new URL(setting.trim() || origin)
    const loopback = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)
    if ((url.protocol !== 'https:' && !(loopback && url.protocol === 'http:')) ||
      !/^(?:[a-z0-9.-]+|\[[a-f0-9:]+\])$/i.test(url.hostname) ||
      url.username || url.password || url.search || url.hash ||
      !/^[\w./~-]*$/.test(url.pathname)) return invalid
    const path = url.pathname.replace(/\/+$/, '').replace(/\/(?:api\/)?v1$/, '')
    return `${url.origin}${path}/v1`
  } catch { return invalid }
}

export function defaultStudioGuideTemplate(kind: StudioGuideKind): string {
  return guides[kind]
}

export function studioGuide(
  kind: StudioGuideKind,
  setting: string,
  origin: string,
  customTemplate?: string,
): string {
  const template = typeof customTemplate === 'string' && customTemplate.trim()
    ? customTemplate
    : guides[kind]
  return template.replace(/\{\{GATEWAY_V1\}\}/g, publicGateway(setting, origin))
}

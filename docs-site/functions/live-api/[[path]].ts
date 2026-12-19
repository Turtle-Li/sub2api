/**
 * Cloudflare Pages Function: 同源只读边缘代理
 *
 * 将 docs.ttapi.cloud/live-api/* 安全白名单转发至 ttapi.cloud 公开只读接口，
 * 避免修改东京 Core 后端 CORS 白名单，并通过边缘缓存降低主站压力。
 */

interface Env {
  TTAPI_ORIGIN?: string
}

const ALLOWED_UPSTREAMS: Record<string, { path: string; cacheSeconds: number }> = {
  catalog: { path: '/api/v1/catalog', cacheSeconds: 60 },
  'model-status': { path: '/api/v1/model-status', cacheSeconds: 30 },
  'cli-manifest': { path: '/cli/manifest.json', cacheSeconds: 120 },
}

export const onRequestGet = async (context: {
  params: { path?: string[] | string }
  env: Env
}): Promise<Response> => {
  const segments = Array.isArray(context.params.path)
    ? context.params.path
    : context.params.path
      ? [context.params.path]
      : []

  const key = segments.join('/')
  const target = ALLOWED_UPSTREAMS[key]
  if (!target) {
    return new Response(JSON.stringify({ error: 'unsupported_endpoint' }), {
      status: 404,
      headers: { 'content-type': 'application/json; charset=utf-8' },
    })
  }

  const origin = (context.env?.TTAPI_ORIGIN || 'https://ttapi.cloud').replace(/\/+$/, '')
  const upstreamUrl = `${origin}${target.path}`

  try {
    const resp = await fetch(upstreamUrl, {
      method: 'GET',
      headers: {
        accept: 'application/json',
        'user-agent': 'ttapi-docs-edge-proxy/1.0',
      },
      cf: {
        cacheEverything: true,
        cacheTtl: target.cacheSeconds,
      },
    } as RequestInit)

    const body = await resp.text()
    return new Response(body, {
      status: resp.status,
      headers: {
        'content-type': resp.headers.get('content-type') || 'application/json; charset=utf-8',
        'cache-control': `public, max-age=30, s-maxage=${target.cacheSeconds}, stale-while-revalidate=300`,
        'x-ttapi-docs-proxy': 'edge',
      },
    })
  } catch {
    return new Response(JSON.stringify({ error: 'upstream_unavailable' }), {
      status: 502,
      headers: { 'content-type': 'application/json; charset=utf-8' },
    })
  }
}

#!/usr/bin/env node
/**
 * TTAPI Docs & AI Support 轻量生产运行时（Node 22+ 原生零外部依赖）
 *
 * - 静态托管 VitePress 生产构建产物（docs/.vitepress/dist）并输出合理 CDN 缓存头；
 * - 直接复用 Cloudflare Pages Functions 逻辑（/api/support/{session,chat,search,feedback}、/live-api/*）；
 * - 提供文件持久化 KVLikeStore（/data/guard-kv.json），跨重启保留防反代封禁冷却与单 IP 每日配额；
 * - 支持 Web ReadableStream 实时 SSE 流式透传。
 */

import fs from 'node:fs'
import http from 'node:http'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { onRequestPost as onSessionPost } from './functions/api/support/session.ts'
import { onRequestPost as onChatPost } from './functions/api/support/chat.ts'
import { onRequestPost as onFeedbackPost } from './functions/api/support/feedback.ts'
import { onRequestGet as onSearchGet } from './functions/api/support/search.ts'
import { onRequestGet as onLiveApiGet } from './functions/live-api/[[path]].ts'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const DIST_DIR = path.resolve(process.env.DOCS_DIST_DIR || path.join(__dirname, 'docs', '.vitepress', 'dist'))
const DATA_DIR = path.resolve(process.env.DOCS_DATA_DIR || path.join(__dirname, '.runtime-data'))
const GUARD_FILE = path.join(DATA_DIR, 'guard-kv.json')
const HOST = process.env.HOST || '0.0.0.0'
const PORT = Number(process.env.PORT || 18082) || 18082
const MAX_BODY_BYTES = 256 * 1024

const MIME_TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.mjs': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.txt': 'text/plain; charset=utf-8',
  '.xml': 'application/xml; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.webp': 'image/webp',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.ico': 'image/x-icon',
  '.woff2': 'font/woff2',
  '.woff': 'font/woff',
}

class FileBackedKVStore {
  constructor(filePath) {
    this.filePath = filePath
    this.data = new Map()
    this.flushTimer = null
    this.load()
  }

  load() {
    try {
      if (!fs.existsSync(this.filePath)) return
      const parsed = JSON.parse(fs.readFileSync(this.filePath, 'utf8'))
      const now = Date.now()
      for (const [k, item] of Object.entries(parsed || {})) {
        if (item && typeof item.value === 'string' && Number(item.expiresAt) > now) {
          this.data.set(k, { value: item.value, expiresAt: Number(item.expiresAt) })
        }
      }
    } catch {
      // ignore corrupted cache file on boot
    }
  }

  scheduleFlush() {
    if (this.flushTimer) return
    this.flushTimer = setTimeout(() => {
      this.flushTimer = null
      try {
        fs.mkdirSync(path.dirname(this.filePath), { recursive: true, mode: 0o700 })
        const now = Date.now()
        const out = {}
        for (const [k, item] of this.data.entries()) {
          if (item.expiresAt > now) out[k] = item
        }
        const tmp = `${this.filePath}.tmp`
        fs.writeFileSync(tmp, JSON.stringify(out), { mode: 0o600 })
        fs.renameSync(tmp, this.filePath)
      } catch {
        // non-fatal persistence error
      }
    }, 500)
  }

  async get(key) {
    const item = this.data.get(key)
    if (!item) return null
    if (Date.now() >= item.expiresAt) {
      this.data.delete(key)
      return null
    }
    return item.value
  }

  async put(key, value, options) {
    if (this.data.size > 5000) {
      const now = Date.now()
      for (const [k, v] of this.data.entries()) {
        if (now >= v.expiresAt) this.data.delete(k)
      }
    }
    const ttlMs = Math.max(60, options?.expirationTtl || 86400) * 1000
    this.data.set(key, { value, expiresAt: Date.now() + ttlMs })
    this.scheduleFlush()
  }
}

const guardStore = new FileBackedKVStore(GUARD_FILE)

function buildFunctionEnv() {
  return {
    ...process.env,
    SUPPORT_GUARD_KV: guardStore,
  }
}

async function readBodyBuffer(req) {
  const chunks = []
  let total = 0
  for await (const chunk of req) {
    total += chunk.length
    if (total > MAX_BODY_BYTES) {
      throw new Error('payload_too_large')
    }
    chunks.push(chunk)
  }
  return Buffer.concat(chunks)
}

function toWebRequest(req, bodyBuffer) {
  const proto = String(req.headers['x-forwarded-proto'] || 'https').split(',')[0].trim()
  const host = String(req.headers['x-forwarded-host'] || req.headers.host || 'docs.ttapi.cloud').split(',')[0].trim()
  const url = `${proto}://${host}${req.url || '/'}`
  const headers = new Headers()
  for (const [k, v] of Object.entries(req.headers)) {
    if (v === undefined) continue
    headers.set(k, Array.isArray(v) ? v.join(', ') : v)
  }
  if (!headers.has('x-forwarded-for') && req.socket?.remoteAddress) {
    headers.set('x-forwarded-for', req.socket.remoteAddress)
  }
  const init = { method: req.method || 'GET', headers }
  if (bodyBuffer && bodyBuffer.length > 0 && req.method !== 'GET' && req.method !== 'HEAD') {
    init.body = bodyBuffer
  }
  return new Request(url, init)
}

async function writeWebResponse(webResp, res) {
  const outHeaders = {}
  webResp.headers.forEach((val, key) => {
    outHeaders[key] = val
  })
  const isSse = (webResp.headers.get('content-type') || '').includes('text/event-stream')
  if (isSse) {
    outHeaders['x-accel-buffering'] = 'no'
    outHeaders['cache-control'] = 'no-cache, no-store, no-transform'
  }
  res.writeHead(webResp.status, outHeaders)
  if (isSse && typeof res.flushHeaders === 'function') {
    res.flushHeaders()
  }
  if (!webResp.body) {
    res.end()
    return
  }
  const reader = webResp.body.getReader()
  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) break
      if (value && value.byteLength > 0) {
        res.write(Buffer.from(value))
      }
    }
  } finally {
    res.end()
  }
}

function resolveStaticFile(urlPathname) {
  let decoded
  try {
    decoded = decodeURIComponent(urlPathname)
  } catch {
    return null
  }
  const cleanRel = decoded.replace(/^\/+/, '')
  const candidates = []
  if (!cleanRel || cleanRel.endsWith('/')) {
    candidates.push(path.join(cleanRel, 'index.html'))
  } else {
    candidates.push(cleanRel)
    if (!path.extname(cleanRel)) {
      candidates.push(`${cleanRel}.html`)
      candidates.push(path.join(cleanRel, 'index.html'))
    }
  }

  for (const rel of candidates) {
    const abs = path.resolve(DIST_DIR, rel)
    if (!abs.startsWith(DIST_DIR + path.sep) && abs !== DIST_DIR) continue
    try {
      const st = fs.statSync(abs)
      if (st.isFile()) return abs
    } catch {
      // continue trying next candidate
    }
  }
  return null
}

function cacheHeaderForStatic(pathname, ext) {
  if (pathname.startsWith('/assets/')) return 'public, max-age=31536000, immutable'
  if (pathname.startsWith('/docs-art/') || pathname.startsWith('/media/')) return 'public, max-age=86400'
  if (ext === '.html') return 'public, max-age=300, s-maxage=600, stale-while-revalidate=3600'
  return 'public, max-age=3600'
}

const server = http.createServer(async (req, res) => {
  try {
    const method = (req.method || 'GET').toUpperCase()
    const parsedUrl = new URL(req.url || '/', 'http://localhost')
    const pathname = parsedUrl.pathname

    if (pathname === '/health' && (method === 'GET' || method === 'HEAD')) {
      const payload = JSON.stringify({
        status: 'ok',
        service: 'ttapi-docs-site',
        weknora_configured: Boolean(process.env.WEKNORA_BASE_URL && process.env.WEKNORA_API_KEY && process.env.WEKNORA_KB_ID),
        llm_configured: Boolean(process.env.TTAPI_SUPPORT_API_KEY),
        session_guard_enabled: Boolean(process.env.TTAPI_SUPPORT_SESSION_SECRET),
      })
      res.writeHead(200, { 'content-type': 'application/json; charset=utf-8', 'cache-control': 'no-store' })
      res.end(method === 'HEAD' ? undefined : payload)
      return
    }

    if (pathname === '/api/support/session' && method === 'POST') {
      const body = await readBodyBuffer(req)
      const webResp = await onSessionPost({ request: toWebRequest(req, body), env: buildFunctionEnv() })
      await writeWebResponse(webResp, res)
      return
    }

    if (pathname === '/api/support/chat' && method === 'POST') {
      const body = await readBodyBuffer(req)
      const webResp = await onChatPost({ request: toWebRequest(req, body), env: buildFunctionEnv() })
      await writeWebResponse(webResp, res)
      return
    }

    if (pathname === '/api/support/feedback' && method === 'POST') {
      const body = await readBodyBuffer(req)
      const webResp = await onFeedbackPost({ request: toWebRequest(req, body), env: buildFunctionEnv() })
      await writeWebResponse(webResp, res)
      return
    }

    if (pathname === '/api/support/search' && method === 'GET') {
      const webResp = await onSearchGet({ request: toWebRequest(req), env: buildFunctionEnv() })
      await writeWebResponse(webResp, res)
      return
    }

    if (pathname.startsWith('/live-api/') && method === 'GET') {
      const segs = pathname.slice('/live-api/'.length).split('/').filter(Boolean)
      const webResp = await onLiveApiGet({ params: { path: segs }, env: buildFunctionEnv() })
      await writeWebResponse(webResp, res)
      return
    }

    // Redirect legacy /guide/getting-started -> /guide/quickstart
    if (pathname === '/guide/getting-started' || pathname === '/guide/getting-started/') {
      res.writeHead(301, { location: '/guide/quickstart' })
      res.end()
      return
    }

    if (method !== 'GET' && method !== 'HEAD') {
      res.writeHead(405, { 'content-type': 'application/json; charset=utf-8' })
      res.end(JSON.stringify({ error: 'method_not_allowed' }))
      return
    }

    const staticFile = resolveStaticFile(pathname)
    if (staticFile) {
      const ext = path.extname(staticFile).toLowerCase()
      const stat = fs.statSync(staticFile)
      res.writeHead(200, {
        'content-type': MIME_TYPES[ext] || 'application/octet-stream',
        'content-length': stat.size,
        'cache-control': cacheHeaderForStatic(pathname, ext),
        'x-content-type-options': 'nosniff',
        'referrer-policy': 'strict-origin-when-cross-origin',
      })
      if (method === 'HEAD') {
        res.end()
      } else {
        fs.createReadStream(staticFile).pipe(res)
      }
      return
    }

    const notFoundHtml = path.join(DIST_DIR, '404.html')
    if (fs.existsSync(notFoundHtml)) {
      const buf = fs.readFileSync(notFoundHtml)
      res.writeHead(404, { 'content-type': 'text/html; charset=utf-8', 'content-length': buf.length })
      res.end(method === 'HEAD' ? undefined : buf)
      return
    }

    res.writeHead(404, { 'content-type': 'text/plain; charset=utf-8' })
    res.end('Not Found')
  } catch (err) {
    const isTooLarge = err?.message === 'payload_too_large'
    if (!res.headersSent) {
      res.writeHead(isTooLarge ? 413 : 500, { 'content-type': 'application/json; charset=utf-8' })
      res.end(JSON.stringify({ error: isTooLarge ? 'payload_too_large' : 'internal_error' }))
    } else {
      res.end()
    }
  }
})

server.listen(PORT, HOST, () => {
  console.log(`[ttapi-docs-site] listening on http://${HOST}:${PORT} (dist=${DIST_DIR})`)
})

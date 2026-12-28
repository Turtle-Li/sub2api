import http from 'node:http'
import { readFileSync } from 'node:fs'
import { pathToFileURL } from 'node:url'
import { ApiError, check, loadConfig, validateKbId, normalizeWikiRelPath } from './config.mjs'
import { authenticated, setCookie, validToken } from './auth.mjs'
import { WikiStore, defaultSchema } from './store.mjs'
import { Compiler } from './compiler.mjs'
import { listWeKnoraKbs } from './weknora-client.mjs'

async function readBody(req, max) {
  const chunks = []
  let size = 0
  for await (const chunk of req.iterator({ destroyOnReturn: false })) {
    size += chunk.length
    check(size <= max, '请求体过大', 413)
    chunks.push(chunk)
  }
  if (!size) return {}
  let data
  try {
    data = JSON.parse(Buffer.concat(chunks).toString('utf8'))
  } catch {
    throw new ApiError('请求体不是有效 JSON')
  }
  check(data && typeof data === 'object' && !Array.isArray(data), '请提供 JSON 对象')
  for (const k of ['dryRun', 'force', 'syncWeKnora', 'generateFixProposal']) {
    check(!Object.hasOwn(data, k) || typeof data[k] === 'boolean', `${k} 必须是布尔值`)
  }
  return data
}

export function createServer(config = loadConfig()) {
  const store = new WikiStore(config),
    compiler = new Compiler(store)
  const html = readFileSync(new URL('./ui/index.html', import.meta.url))
  const auth_enabled = !!config.adminToken
  async function dispatch(req, res) {
    const url = new URL(req.url, 'http://localhost'),
      route = `${req.method} ${url.pathname}`
    if (route === 'GET /') return html
    if (route === 'GET /health') return { status: 'ok', auth_enabled }
    const authorized = authenticated(req, config.adminToken)
    if (route === 'GET /api/auth/status') return { auth_enabled, authenticated: authorized }
    const login = route === 'POST /api/auth/login',
      logout = route === 'POST /api/auth/logout'
    check(authorized || login || logout, '请先登录', 401)
    if (req.headers.origin) {
      check(
        URL.canParse(req.headers.origin) && new URL(req.headers.origin).host === req.headers.host,
        '不允许跨域访问',
        403,
      )
    }
    check(req.headers['sec-fetch-site'] !== 'cross-site', '不允许跨站请求', 403)
    const body = req.method === 'GET' ? {} : await readBody(req, config.maxBodyBytes)
    if (login || logout) {
      check(logout || validToken(body.token, config.adminToken), '令牌无效', 401)
      setCookie(res, logout ? '' : config.adminToken)
      return { auth_enabled, authenticated: !auth_enabled || login }
    }
    if (route === 'GET /api/weknora/kbs') return listWeKnoraKbs(config.weknora)
    if (route === 'GET /api/kbs') return { kbs: store.listKbs(), defaultSchema }
    if (route === 'POST /api/kbs') return store.withKbLock(body.kb_id, () => store.createKb(body))
    const match = /^\/api\/kbs\/([^/]+)(?:\/(.+))?$/.exec(url.pathname)
    check(match, '接口不存在', 404)
    const id = validateKbId(match[1]),
      resource = match[2] || '',
      method = req.method
    const kb = store.getKb(id),
      query = url.searchParams
    const item = /^(proposals|lint)\/([a-f0-9-]{36})(?:\/(approve|reject))?$/.exec(resource)
    if (item) {
      const [, kind, key, action] = item
      if (!action && method === 'GET') return kind === 'lint' ? store.getLint(id, key) : store.getProposal(id, key)
      if (kind === 'proposals' && method === 'POST' && action === 'approve')
        return compiler.approveProposal(id, key, body)
      if (kind === 'proposals' && method === 'POST' && action === 'reject')
        return compiler.rejectProposal(id, key, body.reason)
    }
    switch (`${method} ${resource}`) {
      case 'GET ': {
        const state = Object.values(store.syncState(id))
        return {
          ...kb,
          sync_state: {
            tracked: state.filter((s) => s.weknora_id).length,
            unconfirmed: state.filter((s) => s.unconfirmed).length,
            last_sync:
              state
                .map((s) => s.synced_at)
                .filter(Boolean)
                .sort()
                .at(-1) || null,
          },
        }
      }
      case 'PATCH ':
        return store.withKbLock(id, () => store.updateKb(id, body))
      case 'DELETE ':
        return store.withKbLock(id, () => store.deleteKb(id, body.confirm ?? query.get('confirm') === 'true'))
      case 'GET pages':
        return store.listPages(id)
      case 'GET page': {
        const rel = normalizeWikiRelPath(query.get('path'))
        return { ...store.listPages(id).find((p) => p.path === rel), content: store.readPage(id, rel) }
      }
      case 'PUT page':
        return compiler.saveManualPage(id, body.path ?? query.get('path'), body, false)
      case 'DELETE page':
        return compiler.deleteManualPage(id, query.get('path'), body)
      case 'GET schema':
        return { content: store.readSchema(id) }
      case 'PUT schema':
        return compiler.saveManualPage(id, 'SCHEMA.md', body, true)
      case 'GET index':
        return { content: store.readIndex(id) }
      case 'GET log':
        return { content: store.readLog(id) }
      case 'GET raw':
        return query.has('name') ? { content: store.readRaw(id, query.get('name')) } : store.listRaw(id)
      case 'POST ingest':
        return compiler.runIngest(id, body)
      case 'GET proposals':
        return store.listProposals(id)
      case 'POST lint':
        return compiler.runLint(id, body)
      case 'GET lint':
        return store.listLint(id)
      case 'POST sync':
        return compiler.sync(id, body)
      case 'GET history':
        return store.getGitHistory(id, Number(query.get('limit') || 50))
      case 'POST rollback':
        return compiler.runRollback(id, body.targetSha ?? body.sha, body)
      default:
        throw new ApiError('接口不存在', 404)
    }
  }
  return http.createServer(async (req, res) => {
    res.setHeader('X-Content-Type-Options', 'nosniff')
    res.setHeader('X-Frame-Options', 'DENY')
    res.setHeader('Cache-Control', 'no-store')
    res.setHeader(
      'Content-Security-Policy',
      "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
    )
    res.setHeader('Content-Type', 'application/json; charset=utf-8')
    try {
      const result = await dispatch(req, res)
      if (result === html) {
        res.setHeader('Content-Type', 'text/html; charset=utf-8')
        res.end(html)
      } else res.end(JSON.stringify(result))
    } catch (error) {
      req.resume()
      const known = error instanceof ApiError
      res.statusCode = known ? error.status : 500
      res.end(
        JSON.stringify({
          error: known ? error.message : '操作失败，请检查存储权限和 Git 状态',
          usage: error.usage,
        }),
      )
    }
  })
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const config = loadConfig()
  const server = createServer(config)
  server.listen(config.port, config.host, () =>
    console.log(`Wiki Maintainer listening on port ${server.address().port}`),
  )
}

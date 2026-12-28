import { createHash } from 'node:crypto'
import { ApiError, check, normalizeWikiRelPath } from './config.mjs'

async function request(config, route, method = 'GET', body) {
  check(config.apiKey, '缺少 WeKnora 密钥', 503)
  try {
    const res = await fetch(`${config.baseUrl.replace(/\/+$/, '')}/api/v1/${route}`, {
      method,
      redirect: 'error',
      signal: AbortSignal.timeout(config.timeoutMs || 15000),
      headers: { 'X-API-Key': config.apiKey, 'Content-Type': 'application/json', Accept: 'application/json' },
      body: body && JSON.stringify(body),
    })
    if (method === 'DELETE' && (res.ok || res.status === 404)) {
      await res.body?.cancel()
      return
    }
    check(res.ok, `WeKnora HTTP ${res.status}`, 502)
    return await res.json()
  } catch (error) {
    if (error instanceof ApiError) throw error
    throw new ApiError('WeKnora 连接失败或响应无效', 502)
  }
}

export async function listWeKnoraKbs(config) {
  try {
    const data = await request(config, 'knowledge-bases')
    const rows = [data.data, data.data?.items, data.items, data].find(Array.isArray)
    check(rows, '无法解析 WeKnora 列表', 502)
    return { kbs: rows.filter((k) => k?.id).map((k) => ({ id: String(k.id), name: String(k.name || k.id) })) }
  } catch (error) {
    return { kbs: [], warning: error.message }
  }
}

export async function searchRelatedPages(config, id, queryText, matchCount = 12) {
  const data = await request(
    { timeoutMs: 6000, ...config },
    `knowledge-bases/${encodeURIComponent(id)}/hybrid-search`,
    'POST',
    {
      query_text: queryText,
      match_count: matchCount,
      knowledge_base_ids: [id],
    },
  )
  const hits = [data.data, data.data?.results, data.results, data.chunks].find(Array.isArray) || []
  const paths = new Set()
  for (const hit of hits) {
    const text = hit?.content || ''
    let rel = /^WIKI_PATH:[ \t]*(.+)$/im.exec(text)?.[1]?.trim() || hit?.metadata?.wiki_path
    const source = /^SOURCE_URL:[ \t]*(.+)$/im.exec(text)?.[1]?.trim() || hit?.metadata?.source_url
    try {
      if (!rel && source) {
        const origin = config.docsOrigin?.replace(/\/+$/, '')
        rel = decodeURIComponent(
          origin && source.startsWith(origin + '/')
            ? source.slice(origin.length + 1)
            : new URL(source).pathname.slice(1),
        )
      }
      paths.add(normalizeWikiRelPath(rel))
    } catch {
      continue
    }
    if (paths.size >= matchCount) break
  }
  return [...paths]
}

function document(store, kb, page) {
  const url = `${kb.docs_origin || 'wiki://' + kb.kb_id}/${page.path}`
  const date = page.updated_at.slice(0, 10)
  const content = `SOURCE_URL: ${url}\nWIKI_PATH: ${page.path}\nCATEGORY: ${page.category}\nUPDATED_AT: ${date}\n\n${store.readPage(kb.kb_id, page.path)}`
  const hash = createHash('sha256')
    .update(page.title + '\n' + content)
    .digest('hex')
  return { title: page.title, content, hash, url, updated_at: date }
}

export async function reconcileWikiToWeKnora(store, kb, config, { dryRun = false, force = false } = {}) {
  const id = kb.kb_id,
    target = kb.weknora_kb_id
  check(target, '此库未绑定 WeKnora')
  check(dryRun || config.apiKey, '缺少 WeKnora 密钥', 503)
  const state = store.syncState(id),
    pages = store.listPages(id)
  const active = new Set(pages.map((p) => p.path))
  const result = { dryRun, created: 0, replaced: 0, deleted: 0, skipped: 0, failed: 0, errors: [] }
  const plan = []
  for (const rel of Object.keys(state)) if (!active.has(rel)) plan.push(['deleted', rel])
  const creates = []
  for (const page of pages) {
    const prev = state[page.path]
    if (!prev) creates.push(['created', page.path, page])
    else if (!force && prev.hash === document(store, kb, page).hash && prev.weknora_id) result.skipped++
    else plan.push(['replaced', page.path, page])
  }
  for (const [action, rel, page] of [...plan, ...creates]) {
    try {
      const prev = state[rel]
      check(!prev?.unconfirmed, '创建回执不确定，请人工核对远端 ID', 409)
      if (!dryRun) {
        const doc = page && document(store, kb, page)
        if (prev) {
          check(prev.weknora_id, '缺失旧文档 ID，已停止替换', 409)
          await request(config, `knowledge/${encodeURIComponent(prev.weknora_id)}`, 'DELETE')
          delete state[rel]
          store.saveSyncState(id, state)
        }
        if (doc) {
          const { hash, url, updated_at, title, content } = doc
          // Do not blindly replay an accepted POST after a lost receipt or process crash.
          state[rel] = { hash, url, updated_at, unconfirmed: true }
          store.saveSyncState(id, state)
          let response
          try {
            response = await request(
              config,
              `knowledge-bases/${encodeURIComponent(target)}/knowledge/manual`,
              'POST',
              { title, content, status: 'publish' },
            )
          } catch (error) {
            if (/HTTP 4\d\d$/.test(error.message)) {
              delete state[rel]
              store.saveSyncState(id, state)
            }
            throw error
          }
          const weknora_id = response?.data?.id || response?.id
          check(typeof weknora_id === 'string' && /^[\w-]+$/.test(weknora_id), '创建缺少有效 ID，请人工核对', 502)
          state[rel] = { hash, url, updated_at, weknora_id, synced_at: new Date().toISOString() }
          store.saveSyncState(id, state)
        }
      }
      result[action]++
    } catch (error) {
      if (!(error instanceof ApiError)) throw error
      result.failed++
      if (result.errors.length < 30) result.errors.push({ path: rel, message: error.message })
    }
  }
  return result
}

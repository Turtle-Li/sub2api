import test from 'node:test'
import assert from 'node:assert/strict'
import http from 'node:http'
import { once } from 'node:events'
import { execFileSync } from 'node:child_process'
import { randomUUID, createHash } from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import { createServer } from '../src/server.mjs'
import { loadConfig, normalizeWikiRelPath, resolveSafePath, resolveWeKnoraApiKey } from '../src/config.mjs'
import { WikiStore } from '../src/store.mjs'
import { Compiler } from '../src/compiler.mjs'
import { buildUnifiedDiff } from '../src/diff.mjs'

function temporary(t) {
  const dir = fs.mkdtempSync(path.resolve('.test-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }))
  return dir
}

async function serve(t, server) {
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => {
    server.closeAllConnections()
    server.close()
  })
  return `http://127.0.0.1:${server.address().port}`
}

async function mock(t, handler) {
  return serve(
    t,
    http.createServer(async (req, res) => {
      let body = ''
      for await (const chunk of req) body += chunk
      const result = handler(
        { route: `${req.method} ${req.url}`, headers: req.headers, body: body && JSON.parse(body) },
        res,
      )
      res.setHeader('Content-Type', 'application/json')
      res.end(JSON.stringify(result))
    }),
  )
}

const base = '/api/kbs/ops'
const upsert = (path, content) => ({ op: 'upsert', path, content })
const remove = (path) => ({ op: 'delete', path })
const ingest = { sourceTitle: '新条款', sourceContent: '  # 原始文本\r\n\n持久化，不要改写。\n' }
const createRoute = 'POST /api/v1/knowledge-bases/remote/knowledge/manual'
const searchRoute = 'POST /api/v1/knowledge-bases/remote/hybrid-search'
const delRoute = (id) => `DELETE /api/v1/knowledge/${id}`

async function fixture(t, overrides = {}) {
  const tmp = temporary(t),
    token = randomUUID(),
    key = randomUUID(),
    llmKey = randomUUID()
  const state = { calls: [], llm: [], hits: [], docs: new Map(), seq: 0, reply: {} }
  const weknora = await mock(t, (call, res) => {
    state.calls.push(call)
    if (state.fail?.route === call.route) {
      res.statusCode = state.fail.status
      return { error: key }
    }
    if (call.route === 'GET /api/v1/knowledge-bases')
      return { data: { items: [{ id: 'remote', name: '远端', secret: key }] } }
    if (call.route === searchRoute) return { data: { results: state.hits } }
    if (call.route === createRoute) {
      const id = 'doc-' + ++state.seq
      state.docs.set(id, call.body)
      return state.noReceipt ? {} : { data: { id } }
    }
    if (!state.docs.delete(call.route.split('/').at(-1))) res.statusCode = 404
    return {}
  })
  const llm = await mock(t, (call) => {
    state.llm.push(call)
    const text = JSON.stringify(state.reply)
    const content = state.invalid ? 'not json' : state.llm.length % 2 ? '草案：\n```json\n' + text + '\n```' : text
    return { choices: [{ message: { content } }], usage: { total_tokens: 112 } }
  })
  const config = loadConfig({
    WIKI_DATA_DIR: tmp,
    WIKI_ADMIN_TOKEN: token,
    WEKNORA_INGEST_API_KEY: key,
    WEKNORA_BASE_URL: weknora,
    WIKI_LLM_BASE_URL: llm + '/v1',
    WIKI_LLM_API_KEY: llmKey,
    ...overrides,
  })
  const url = await serve(t, createServer(config))
  async function api(route = '', method = 'GET', data, expected = 200) {
    const res = await fetch(url + (route.startsWith('/api/') ? route : base + route), {
      method,
      headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json' },
      body: JSON.stringify(data),
    })
    const text = await res.text()
    for (const value of [token, key, llmKey]) assert.ok(!text.includes(value), 'secret in API response')
    assert.equal(res.status, expected, method + ' ' + route + ': ' + text.slice(0, 240))
    return JSON.parse(text)
  }
  const create = (opts = {}) =>
    api('/api/kbs', 'POST', { kb_id: 'ops', name: '运维', weknora_kb_id: 'remote', ...opts })
  const dir = path.join(tmp, 'wikis', 'ops')
  const git = (...args) => execFileSync('git', args, { cwd: dir, encoding: 'utf8' }).trim()
  return { state, token, key, llmKey, dir, git, api, create, url, config }
}

test('health, offline UI, authentication, cookie logout and size limit', async (t) => {
  const { url, token } = await fixture(t, { WIKI_MAX_BODY_BYTES: '100' })
  const get = (route, headers) => fetch(url + route, { headers })
  const post = (route, body) => fetch(url + route, { method: 'POST', body })
  assert.deepEqual(await (await get('/health')).json(), { status: 'ok', auth_enabled: true })
  const ui = await get('/')
  assert.equal(ui.headers.get('X-Frame-Options'), 'DENY')
  assert.equal(ui.headers.get('X-Content-Type-Options'), 'nosniff')
  assert.match(await ui.text(), /知识库维护台/)
  assert.equal((await get('/api/kbs')).status, 401)
  assert.equal((await get('/api/kbs', { 'X-Wiki-Token': token })).status, 200)
  assert.equal((await get('/api/kbs', { Authorization: 'Bearer ' + token })).status, 200)
  assert.equal((await post('/api/auth/login', '{}')).status, 401)
  assert.equal((await post('/api/auth/login', '{')).status, 400)
  assert.equal((await post('/api/auth/login', 'x'.repeat(101))).status, 413)
  const login = await post('/api/auth/login', JSON.stringify({ token }))
  const cookie = login.headers.get('set-cookie')
  assert.match(cookie, /HttpOnly; SameSite=Strict/)
  const headers = { cookie: cookie.split(';')[0] }
  assert.equal((await get('/api/kbs', headers)).status, 200)
  assert.equal((await get('/api/kbs', { ...headers, origin: 'https://not-local.invalid' })).status, 403)
  assert.equal((await (await get('/api/auth/status', headers)).json()).authenticated, true)
  assert.match((await post('/api/auth/logout', '')).headers.get('set-cookie'), /Max-Age=0/)
})

test('local mode, safe registration, explicit archive and isolated Git', async (t) => {
  const { api, create, dir, git, key, url, state } = await fixture(t, { WIKI_ADMIN_TOKEN: '' })
  assert.equal((await (await fetch(url + '/health')).json()).auth_enabled, false)
  assert.deepEqual(await (await fetch(url + '/api/auth/status')).json(), {
    auth_enabled: false,
    authenticated: true,
  })
  for (const kb_id of ['x', '../ops', '.git', 'CAPS', 'x'.repeat(50)])
    await api('/api/kbs', 'POST', { kb_id }, 400)
  await create({ weknora_api_key: key, WIKI_LLM_API_KEY: key })
  assert.ok(!fs.readFileSync(path.join(dir, 'kb.json'), 'utf8').includes(key))
  assert.equal(git('rev-list', '--count', 'HEAD'), '1')
  assert.equal(git('status', '--porcelain'), '')
  assert.equal((await api()).max_context_pages, 12)
  assert.equal((await api('/api/kbs')).kbs.length, 1)
  assert.equal((await api('/api/weknora/kbs')).kbs[0].name, '远端')
  state.fail = { route: 'GET /api/v1/knowledge-bases', status: 403 }
  assert.match((await api('/api/weknora/kbs')).warning, /403/)
  await api('/api/kbs', 'POST', { kb_id: 'other', weknora_kb_id: 'remote' }, 409)
  await api('', 'DELETE', {}, 400)
  await api('', 'DELETE', { confirm: true })
  assert.equal((await api('/api/kbs')).kbs.length, 0)
  assert.equal(state.calls.length, 2)
  assert.equal(fs.readdirSync(path.resolve(dir, '../../archive')).length, 1)
})

test('paths, links, env precedence and bounded line diff', async (t) => {
  for (const rel of [
    '../foo.md',
    '/etc/a.md',
    'dir/.env.md',
    '.git/foo.md',
    'a\\b.md',
    'a\0.md',
    'a/b.txt',
    'a/../x.md',
    'a//b.md',
    'C:/test.md',
  ]) {
    assert.throws(() => normalizeWikiRelPath(rel))
  }
  const root = temporary(t)
  fs.symlinkSync(root, path.join(root, 'sym'))
  assert.throws(() => resolveSafePath(root, 'sym/doc.md'))
  const config = { kb_id: 'aa', weknora_kb_id: 'bb', weknora_api_key_env: 'KB_CUSTOM' }
  const env = { KB_CUSTOM: 'a', WEKNORA_KB_KEYS_JSON: '{"aa":"b","bb":"c"}', WEKNORA_INGEST_API_KEY: 'd' }
  assert.equal(resolveWeKnoraApiKey(config, env), 'a')
  delete env.KB_CUSTOM
  assert.equal(resolveWeKnoraApiKey(config, env), 'b')
  env.WEKNORA_KB_KEYS_JSON = '{"bb":"c"}'
  assert.equal(resolveWeKnoraApiKey(config, env), 'c')
  delete env.WEKNORA_KB_KEYS_JSON
  assert.equal(resolveWeKnoraApiKey(config, env), 'd')
  const d = buildUnifiedDiff('a\nb\nc\n', 'a\nx\nc\n', 'guide.md')
  assert.match(d.diff, /@@ -1,3 \+1,3 @@\n a\n-b\n\+x\n c/)
  assert.deepEqual([d.additions, d.deletions], [1, 1])
  assert.equal(buildUnifiedDiff('x\n'.repeat(100000), 'new', 'big.md').truncated, true)
})

test('hybrid retrieval, review, publish, incremental sync, force, tombstone and 404', async (t) => {
  const { api, create, state, key, llmKey, git } = await fixture(t)
  await create({ max_context_pages: 1, docs_origin: 'https://docs.example.invalid/help' })
  await api('/page', 'PUT', { path: 'first.md', content: '# 新条款', syncWeKnora: false })
  await api('/page', 'PUT', { path: 'guide/ref.md', content: '# 依据\n之前的事实', syncWeKnora: false })
  state.hits = [{ content: 'WIKI_PATH: guide/ref.md\nCATEGORY: guide' }]
  state.reply = {
    summary: '更新准则',
    rationale: '来自原文',
    operations: [upsert('guide/ref.md', '# 依据\n新事实')],
  }
  const p = await api('/ingest', 'POST', ingest)
  assert.equal(p.status, 'pending')
  assert.equal(p.usage.total_tokens, 112)
  assert.deepEqual(p.context_paths, ['guide/ref.md'])
  assert.equal(state.calls[0].route, searchRoute)
  assert.equal(state.calls[0].headers['x-api-key'], key)
  assert.deepEqual(state.calls[0].body.knowledge_base_ids, ['remote'])
  assert.equal(state.llm[0].route, 'POST /v1/chat/completions')
  assert.equal(state.llm[0].headers.authorization, 'Bearer ' + llmKey)
  assert.match(state.llm[0].body.messages[1].content, /之前的事实/)
  assert.match(p.diffs[0].diff, /-之前的事实[\s\S]*\+新事实/)
  assert.deepEqual(
    p.diffs.map((d) => d.path),
    ['wiki/guide/ref.md', 'index.md', 'log.md'],
  )
  const route = `/proposals/${p.proposal_id}/approve`
  const published = await api(route, 'POST')
  assert.equal(published.status, 'approved')
  assert.equal(published.commit_sha, git('rev-parse', 'HEAD'))
  assert.equal(published.sync.created, 2)
  assert.match((await api('/index')).content, /guide\/ref.md/)
  assert.ok((await api('/log')).content.includes(published.content_sha))
  await api(route, 'POST', {}, 409)
  assert.equal(state.docs.size, 2)
  const doc = state.docs.get('doc-2')
  assert.equal(doc.status, 'publish')
  assert.match(
    doc.content,
    /^SOURCE_URL: https:\/\/docs.example.invalid\/help\/guide\/ref.md\nWIKI_PATH: guide\/ref.md\nCATEGORY: guide\nUPDATED_AT: \d{4}-\d\d-\d\d\n\n# 依据/,
  )
  const saved = JSON.parse(fs.readFileSync(path.join(git('rev-parse', '--show-toplevel'), '.sync-state.json')))
  assert.equal(
    saved['guide/ref.md'].hash,
    createHash('sha256')
      .update(doc.title + '\n' + doc.content)
      .digest('hex'),
  )
  state.calls = []
  await api('/page', 'PUT', { path: 'guide/ref.md', content: '# 再改' })
  assert.deepEqual(
    state.calls.map((c) => c.route),
    [delRoute('doc-2'), createRoute],
  )
  assert.equal((await api('/sync', 'POST')).skipped, 2)
  assert.equal((await api('/sync', 'POST', { dryRun: true, force: true })).replaced, 2)
  assert.equal(state.calls.length, 2)
  await api('/sync', 'POST', { force: true })
  assert.equal(state.calls.length, 6)
  state.docs.delete('doc-5')
  const deletion = await api('/page?path=guide/ref.md', 'DELETE')
  assert.equal(deletion.sync.deleted, 1)
  assert.equal(state.calls.at(-1).route, delRoute('doc-5'))
  assert.equal((await api()).sync_state.tracked, 1)
  assert.equal(git('status', '--porcelain'), '')
})

test('reject, failed model, traversal and stale approval preserve immutable originals', async (t) => {
  const { api, create, state } = await fixture(t)
  await create({ weknora_kb_id: '' })
  state.reply = { operations: [upsert('start.md', '# 开始')] }
  const p = await api('/ingest', 'POST', ingest)
  const r = await api(`/proposals/${p.proposal_id}/reject`, 'POST', { reason: '待查' })
  assert.equal(r.status, 'rejected')
  assert.deepEqual(await api('/pages'), [])
  assert.equal((await api('/raw?name=' + encodeURIComponent(p.raw))).content, ingest.sourceContent)
  await api('/page?path=..%2FSCHEMA.md', 'GET', undefined, 400)
  await api('/page', 'PUT', { path: '../x.md', content: 'X' }, 400)
  const next = await api('/ingest', 'POST', ingest)
  await api('/page', 'PUT', { path: 'start.md', content: '# 人工保留' })
  await api(`/proposals/${next.proposal_id}/approve`, 'POST', {}, 409)
  state.reply = { operations: [upsert('../oops.md', 'bad')] }
  await api('/ingest', 'POST', ingest, 400)
  state.invalid = true
  const err = await api('/ingest', 'POST', ingest, 502)
  assert.equal(err.usage.total_tokens, 112)
  assert.equal((await api('/raw')).length, 4)
  assert.equal((await api('/page?path=start.md')).content, '# 人工保留')
})

test('auto publishing, dry run, percentage and absolute deletion holds', async (t) => {
  const { api, create, state } = await fixture(t, { WIKI_MAX_DELETE_AUTO_MERGE: '1' })
  await create({ publish_mode: 'auto', weknora_kb_id: '' })
  state.reply = { operations: Array.from({ length: 10 }, (_, i) => upsert(`p${i}.md`, '# 内容' + i)) }
  assert.equal((await api('/ingest', 'POST', { ...ingest, dryRun: true })).status, 'pending')
  assert.deepEqual(await api('/pages'), [])
  assert.equal((await api('/ingest', 'POST', ingest)).status, 'approved')
  state.reply = { operations: [remove('p0.md'), remove('p1.md')] }
  const hold = await api('/ingest', 'POST', ingest)
  assert.match(hold.safety_hold_reason, /删除保护/)
  assert.equal(hold.status, 'pending')
  assert.equal((await api('/pages')).length, 10)
  await api(`/proposals/${hold.proposal_id}/approve`, 'POST')
  assert.equal((await api('/pages')).length, 8)
  const other = await fixture(t)
  await other.create({ publish_mode: 'auto', weknora_kb_id: '' })
  await other.api('/page', 'PUT', { path: 'alone.md', content: '# 唯一' })
  other.state.reply = { operations: [remove('alone.md')] }
  assert.match((await other.api('/ingest', 'POST', ingest)).safety_hold_reason, /30%/)
})

test('lint combines local graph, AI conflicts and a review-only fix, even in auto mode', async (t) => {
  const { api, create, state } = await fixture(t)
  await create({ publish_mode: 'auto', weknora_kb_id: '' })
  await api('/page', 'PUT', { path: 'a.md', content: '# A\n[坏链接](missing.md)' })
  await api('/page', 'PUT', { path: 'b.md', content: '# A' })
  state.reply = {
    issues: [{ path: 'a.md', type: 'contradiction', message: '条款冲突', severity: 'high' }],
    operations: [upsert('a.md', '# 修复\n[条款](b.md)')],
  }
  const r = await api('/lint', 'POST', { generateFixProposal: true })
  for (const type of [
    'broken_link',
    'orphan',
    'duplicate_title',
    'contradiction',
    'too_short',
    'missing_frontmatter',
  ])
    assert.ok(r.issues.some((i) => i.type === type))
  assert.equal((await api('/lint'))[0].report_id, r.report_id)
  assert.equal((await api('/proposals/' + r.proposal_id)).status, 'pending')
  await api(`/proposals/${r.proposal_id}/approve`, 'POST')
  assert.match((await api('/page?path=a.md')).content, /修复/)
})

test('rollback restores wiki, index and rules as a descendant and reconciles only tracked remote documents', async (t) => {
  const { api, create, git, state } = await fixture(t)
  await create()
  const { commit_sha } = await api('/page', 'PUT', { path: 'a.md', content: '# 初版' })
  const oldIndex = await api('/index'),
    oldSchema = await api('/schema')
  await api('/schema', 'PUT', { content: '新规范' })
  await api('/page', 'PUT', { path: 'a.md', content: '# 二版' })
  await api('/page', 'PUT', { path: 'b.md', content: '# 新建' })
  state.hits = [{ content: 'SOURCE_URL: wiki://ops/a.md' }]
  state.reply = { operations: [upsert('a.md', '# 三版')] }
  assert.equal((await api('/ingest', 'POST', ingest)).context_paths[0], 'a.md')
  const head = git('rev-parse', 'HEAD')
  state.calls = []
  await api('/rollback', 'POST', { targetSha: '--help' }, 400)
  const r = await api('/rollback', 'POST', { targetSha: commit_sha })
  assert.notEqual(r.commit_sha, head)
  assert.equal(git('merge-base', head, r.commit_sha), head)
  assert.deepEqual(await api('/index'), oldIndex)
  assert.deepEqual(await api('/schema'), oldSchema)
  assert.equal((await api('/history'))[0].sha, r.commit_sha)
  assert.equal((await api('/raw')).length, 1)
  assert.deepEqual(
    state.calls.map((c) => c.route),
    [delRoute('doc-3'), delRoute('doc-2'), createRoute],
  )
  assert.equal(state.docs.size, 1)
  assert.match(state.docs.get('doc-4').content, /# 初版/)
})

test('failed DELETE never creates; partial sync retries; ambiguous receipt blocks replay', async (t) => {
  const { api, create, state } = await fixture(t)
  await create()
  await api('/page', 'PUT', { path: 'a.md', content: '# A' })
  state.fail = { route: delRoute('doc-1'), status: 503 }
  assert.equal((await api('/page', 'PUT', { path: 'a.md', content: '# B' })).sync.failed, 1)
  assert.equal(state.seq, 1)
  await api('/page', 'PUT', { path: 'b.md', content: '# C' })
  state.fail = null
  const result = await api('/sync', 'POST')
  assert.deepEqual([result.replaced, result.skipped], [1, 1])
  state.noReceipt = true
  assert.equal((await api('/page', 'PUT', { path: 'c.md', content: '# D' })).sync.failed, 1)
  const length = state.calls.length
  assert.equal((await api('/sync', 'POST')).failed, 1)
  assert.equal(state.calls.length, length)
})

test('per-KB mutex serializes writes and a failed multi-page commit restores a clean tree', async (t) => {
  const store = new WikiStore(loadConfig({ WIKI_DATA_DIR: temporary(t) })),
    c = new Compiler(store)
  store.createKb({ kb_id: 'ops' })
  const order = []
  await Promise.all([
    store.withKbLock('ops', async () => {
      order.push(1)
      await new Promise((resolve) => setImmediate(resolve))
      order.push(2)
    }),
    store.withKbLock('ops', () => order.push(3)),
  ])
  assert.deepEqual(order, [1, 2, 3])
  await c.saveManualPage('ops', 'one.md', { content: '# 旧' })
  const write = store.writePage.bind(store)
  store.writePage = (id, rel, content) => {
    write(id, rel, content)
    if (rel === 'two.md') throw Error('disk fault')
  }
  assert.throws(
    () =>
      c.apply(
        'ops',
        [upsert('one.md', '# 新'), upsert('two.md', '# 二')],
        '测试',
        '测试',
        new Date().toISOString(),
      ),
    /disk fault/,
  )
  assert.equal(store.readPage('ops', 'one.md'), '# 旧')
  assert.equal(store.listPages('ops').length, 1)
  assert.equal(execFileSync('git', ['status', '--porcelain'], { cwd: store.dir('ops'), encoding: 'utf8' }), '')
})

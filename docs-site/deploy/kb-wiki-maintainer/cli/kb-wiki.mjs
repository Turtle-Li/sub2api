#!/usr/bin/env node
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { pathToFileURL } from 'node:url'

const DEFAULT_ENV_FILE = path.join(os.homedir(), '.config', 'kb-wiki-maintainer', '.env')
const DEFAULT_BASE_URL = 'http://100.70.222.94:18083'

export function parseEnvFile(content) {
  const out = {}
  for (const rawLine of content.split(/\r?\n/)) {
    const line = rawLine.trim()
    if (!line || line.startsWith('#')) continue
    const idx = line.indexOf('=')
    if (idx <= 0) continue
    const key = line.slice(0, idx).trim()
    let val = line.slice(idx + 1).trim()
    if ((val.startsWith('"') && val.endsWith('"')) || (val.startsWith("'") && val.endsWith("'"))) {
      val = val.slice(1, -1)
    }
    if (/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) out[key] = val
  }
  return out
}

export function loadCliConfig(env = process.env, envFileOverride) {
  const envFile = envFileOverride || env.KB_WIKI_ENV_FILE || DEFAULT_ENV_FILE
  let fileVars = {}
  if (envFile && fs.existsSync(envFile)) {
    fileVars = parseEnvFile(fs.readFileSync(envFile, 'utf8'))
  }
  const baseUrl = (env.KB_WIKI_BASE_URL || fileVars.KB_WIKI_BASE_URL || DEFAULT_BASE_URL).replace(/\/+$/, '')
  const token = (env.KB_WIKI_ADMIN_TOKEN || env.WIKI_ADMIN_TOKEN || fileVars.KB_WIKI_ADMIN_TOKEN || fileVars.WIKI_ADMIN_TOKEN || '').trim()
  const timeoutMs = Number(env.KB_WIKI_TIMEOUT_MS || fileVars.KB_WIKI_TIMEOUT_MS || 120000) || 120000
  return { baseUrl, token, timeoutMs, envFile }
}

export function parseArgs(argv) {
  const positionals = []
  const flags = {}
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    if (arg === '--') {
      positionals.push(...argv.slice(i + 1))
      break
    }
    if (arg.startsWith('--')) {
      const eq = arg.indexOf('=')
      if (eq > 2) {
        flags[arg.slice(2, eq)] = arg.slice(eq + 1)
      } else {
        const key = arg.slice(2)
        const next = argv[i + 1]
        if (next !== undefined && !next.startsWith('--')) {
          flags[key] = next
          i++
        } else {
          flags[key] = true
        }
      }
    } else if (arg === '-h') {
      flags.help = true
    } else {
      positionals.push(arg)
    }
  }
  return { command: positionals[0] || 'help', positionals: positionals.slice(1), flags }
}

function boolFlag(value, fallback) {
  if (value === undefined) return fallback
  if (typeof value === 'boolean') return value
  if (value === 'true' || value === '1') return true
  if (value === 'false' || value === '0') return false
  throw new Error(`布尔参数无效：${value}`)
}

function readContentOption(flags, directKey = 'content', fileKey = 'file') {
  if (flags[fileKey]) {
    return fs.readFileSync(path.resolve(String(flags[fileKey])), 'utf8')
  }
  if (typeof flags[directKey] === 'string') return flags[directKey]
  return null
}

async function apiRequest(cfg, method, route, body) {
  const headers = { Accept: 'application/json' }
  if (cfg.token) headers.Authorization = `Bearer ${cfg.token}`
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  let res
  try {
    res = await fetch(`${cfg.baseUrl}${route}`, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
      signal: AbortSignal.timeout(cfg.timeoutMs),
    })
  } catch (err) {
    throw new Error(
      `无法连接 ${cfg.baseUrl}（${err?.message || 'network_error'}）。若未开启 Tailscale，可用 infra-tailnet-lease run -- kb-wiki ...`,
    )
  }
  const text = await res.text()
  let data = null
  try {
    data = text ? JSON.parse(text) : {}
  } catch {
    data = { raw: text }
  }
  if (!res.ok) {
    throw new Error(`HTTP ${res.status}: ${data?.error || text.slice(0, 240) || '请求失败'}`)
  }
  return data
}

function requireArg(val, name) {
  if (!val || typeof val !== 'string') throw new Error(`缺少必需参数：${name}`)
  return val
}

function usage() {
  return `kb-wiki — 4C8G 大型知识库 LLM Wiki 维护台 CLI（零第三方依赖）

用法：kb-wiki <命令> [参数...] [--json] [--env-file <path>]

基础与发现：
  health                                  检查维护台健康状态与鉴权开关
  weknora-kbs                             列出同机 WeKnora 已有知识库（用于选库绑定）
  kbs                                     列出已接入维护台的大型知识库
  kb <kb_id>                              查看单个知识库配置与同步摘要

接入与配置：
  add-kb <kb_id> --name <名称>            接入新的大型知识库
         [--weknora-kb-id <id>] [--weknora-key-env <ENV_NAME>]
         [--docs-origin <url>] [--publish-mode manual|auto]
         [--auto-sync true|false] [--model <model>] [--max-pages <n>]
         [--description <desc>] [--schema-file <path>]
  update-kb <kb_id> [...]                 修改已有知识库配置（参数同 add-kb）
  archive-kb <kb_id> --confirm            归档移除知识库（不删远端 WeKnora 数据）

素材投喂与审校（Ingest / Proposals）：
  ingest <kb_id> --title <标题> (--file <path> | --content <文本>)
         [--note <备注>] [--dry-run]      投喂原始素材并由 AI 生成变更草案
  proposals <kb_id>                       列出变更草案列表
  proposal <kb_id> <proposal_id>          查看草案详情、AI 理由、熔断预警与红绿 Diff
  approve <kb_id> <proposal_id> [--no-sync] 审校通过、提交 Git 并同步 WeKnora
  reject <kb_id> <proposal_id> [--reason <原因>] 拒绝草案（保留原始素材）

页面、规范与日志：
  pages <kb_id>                           列出 wiki/ 全部页面
  read-page <kb_id> <rel_path>            读取页面正文
  put-page <kb_id> <rel_path> (--file <path> | --content <文本>)
           [--title <标题>] [--category <分类>] [--summary <摘要>]
           [--message <说明>] [--no-sync] 手动写入页面并提交 Git
  delete-page <kb_id> <rel_path> [--no-sync] 删除页面并同步清理 WeKnora
  schema <kb_id>                          查看 SCHEMA.md 编辑规范
  set-schema <kb_id> (--file <path> | --content <文本>) [--message <说明>] [--no-sync]
  index <kb_id>                           查看 index.md 目录
  log <kb_id>                             查看 log.md 变更日志
  raw <kb_id> [raw_name]                  列出或读取不可变 raw/ 原始素材

健康巡检、同步与回滚：
  lint <kb_id> [--scope a.md,b.md] [--fix] 执行结构+AI 矛盾巡检（--fix 生成待审修复草案）
  lint-list <kb_id>                       查看历史巡检报告列表
  lint-show <kb_id> <report_id>           查看指定巡检报告明细
  sync <kb_id> [--dry-run] [--force]      预览或执行 WeKnora SHA-256 删旧建新对账同步
  history <kb_id> [--limit 20]            查看 Git 提交历史
  rollback <kb_id> <target_sha> [--no-sync] 非破坏性回滚并自动重新同步 WeKnora

默认读取 ~/.config/kb-wiki-maintainer/.env（权限 0600），支持环境变量覆盖：
  KB_WIKI_BASE_URL / KB_WIKI_ADMIN_TOKEN / KB_WIKI_ENV_FILE
`
}

function formatSummary(command, data) {
  if (command === 'health') {
    return `状态: ${data.status} | 鉴权: ${data.auth_enabled ? '已启用' : '未启用'}`
  }
  if (command === 'weknora-kbs') {
    const lines = (data.kbs || []).map((k) => `- ${k.name}  (id=${k.id})`)
    if (data.warning) lines.push(`警告: ${data.warning}`)
    return lines.length ? lines.join('\n') : '（WeKnora 中暂无可见知识库）'
  }
  if (command === 'kbs') {
    const list = data.kbs || []
    if (!list.length) return '（当前未接入任何大型知识库；使用 kb-wiki add-kb 按需接入）'
    return list
      .map(
        (k) =>
          `- [${k.kb_id}] ${k.name} | 模式=${k.publish_mode} | 自动同步=${k.auto_sync_weknora} | WeKnora=${k.weknora_kb_id || '未绑定'} | 模型=${k.llm_model}`,
      )
      .join('\n')
  }
  if (command === 'proposals') {
    if (!data.length) return '（暂无变更草案）'
    return data
      .map(
        (p) =>
          `- ${p.proposal_id} | ${p.status} | ${p.action} | ${p.summary}${p.safety_hold_reason ? ` | [熔断预警: ${p.safety_hold_reason}]` : ''}`,
      )
      .join('\n')
  }
  if (command === 'proposal') {
    const out = [
      `草案 ID: ${data.proposal_id}`,
      `状态: ${data.status} | 动作: ${data.action} | 摘要: ${data.summary}`,
    ]
    if (data.rationale) out.push(`依据与风险: ${data.rationale}`)
    if (data.safety_hold_reason) out.push(`⚠ 安全熔断预警: ${data.safety_hold_reason}`)
    if (data.commit_sha) out.push(`Commit: ${data.commit_sha}`)
    if (data.sync) out.push(`WeKnora 同步: ${JSON.stringify(data.sync)}`)
    for (const d of data.diffs || []) {
      out.push(`\n=== ${d.path} (+${d.additions}/-${d.deletions}) ===`)
      out.push(d.diff || '（无文本差异）')
    }
    return out.join('\n')
  }
  if (command === 'pages') {
    if (!data.length) return '（wiki/ 当前暂无页面）'
    return data.map((p) => `- ${p.path} | ${p.title} [${p.category}] — ${p.summary}`).join('\n')
  }
  if (command === 'history') {
    return (data || []).map((c) => `${c.sha.slice(0, 10)}  ${c.date}  ${c.message}`).join('\n')
  }
  if (command === 'read-page' || command === 'schema' || command === 'index' || command === 'log') {
    return data.content ?? ''
  }
  if (command === 'raw' && typeof data.content === 'string') {
    return data.content
  }
  return JSON.stringify(data, null, 2)
}

export async function runCli(argv, io = { stdout: (s) => process.stdout.write(s + '\n'), stderr: (s) => process.stderr.write(s + '\n'), env: process.env }) {
  const { command, positionals, flags } = parseArgs(argv)
  if (flags.help || command === 'help') {
    io.stdout(usage())
    return 0
  }

  const cfg = loadCliConfig(io.env, typeof flags['env-file'] === 'string' ? flags['env-file'] : undefined)
  const asJson = Boolean(flags.json)
  const emit = (data) => io.stdout(asJson ? JSON.stringify(data, null, 2) : formatSummary(command, data))

  const kbPayloadFromFlags = (isCreate) => {
    const body = {}
    if (flags.name !== undefined) body.name = String(flags.name)
    if (flags.description !== undefined) body.description = String(flags.description)
    if (flags['weknora-kb-id'] !== undefined) body.weknora_kb_id = String(flags['weknora-kb-id'])
    if (flags['weknora-key-env'] !== undefined) body.weknora_api_key_env = String(flags['weknora-key-env'])
    if (flags['docs-origin'] !== undefined) body.docs_origin = String(flags['docs-origin'])
    if (flags['publish-mode'] !== undefined) body.publish_mode = String(flags['publish-mode'])
    if (flags['auto-sync'] !== undefined) body.auto_sync_weknora = boolFlag(flags['auto-sync'])
    if (flags.model !== undefined) body.llm_model = String(flags.model)
    if (flags['max-pages'] !== undefined) body.max_context_pages = Number(flags['max-pages'])
    if (isCreate && flags['schema-file']) {
      body.schema = fs.readFileSync(path.resolve(String(flags['schema-file'])), 'utf8')
    }
    return body
  }

  let data
  switch (command) {
    case 'health':
      data = await apiRequest(cfg, 'GET', '/health')
      break
    case 'weknora-kbs':
      data = await apiRequest(cfg, 'GET', '/api/weknora/kbs')
      break
    case 'kbs':
      data = await apiRequest(cfg, 'GET', '/api/kbs')
      break
    case 'kb': {
      const id = requireArg(positionals[0], 'kb_id')
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}`)
      break
    }
    case 'add-kb': {
      const id = requireArg(positionals[0], 'kb_id')
      const body = { kb_id: id, ...kbPayloadFromFlags(true) }
      if (!body.name) body.name = id
      data = await apiRequest(cfg, 'POST', '/api/kbs', body)
      break
    }
    case 'update-kb': {
      const id = requireArg(positionals[0], 'kb_id')
      data = await apiRequest(cfg, 'PATCH', `/api/kbs/${encodeURIComponent(id)}`, kbPayloadFromFlags(false))
      break
    }
    case 'archive-kb': {
      const id = requireArg(positionals[0], 'kb_id')
      data = await apiRequest(cfg, 'DELETE', `/api/kbs/${encodeURIComponent(id)}`, {
        confirm: boolFlag(flags.confirm, false),
      })
      break
    }
    case 'pages': {
      const id = requireArg(positionals[0], 'kb_id')
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}/pages`)
      break
    }
    case 'read-page': {
      const id = requireArg(positionals[0], 'kb_id')
      const rel = requireArg(positionals[1], 'rel_path')
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}/page?path=${encodeURIComponent(rel)}`)
      break
    }
    case 'put-page': {
      const id = requireArg(positionals[0], 'kb_id')
      const rel = requireArg(positionals[1], 'rel_path')
      const content = readContentOption(flags)
      if (content === null) throw new Error('请通过 --file 或 --content 提供页面正文')
      const body = { path: rel, content }
      if (flags.title) body.title = String(flags.title)
      if (flags.category) body.category = String(flags.category)
      if (flags.summary) body.summary = String(flags.summary)
      if (flags.message) body.commitMessage = String(flags.message)
      if (flags['no-sync']) body.syncWeKnora = false
      data = await apiRequest(cfg, 'PUT', `/api/kbs/${encodeURIComponent(id)}/page`, body)
      break
    }
    case 'delete-page': {
      const id = requireArg(positionals[0], 'kb_id')
      const rel = requireArg(positionals[1], 'rel_path')
      const body = flags['no-sync'] ? { syncWeKnora: false } : {}
      data = await apiRequest(
        cfg,
        'DELETE',
        `/api/kbs/${encodeURIComponent(id)}/page?path=${encodeURIComponent(rel)}`,
        body,
      )
      break
    }
    case 'schema': {
      const id = requireArg(positionals[0], 'kb_id')
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}/schema`)
      break
    }
    case 'set-schema': {
      const id = requireArg(positionals[0], 'kb_id')
      const content = readContentOption(flags)
      if (content === null) throw new Error('请通过 --file 或 --content 提供规范正文')
      const body = { content }
      if (flags.message) body.commitMessage = String(flags.message)
      if (flags['no-sync']) body.syncWeKnora = false
      data = await apiRequest(cfg, 'PUT', `/api/kbs/${encodeURIComponent(id)}/schema`, body)
      break
    }
    case 'index': {
      const id = requireArg(positionals[0], 'kb_id')
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}/index`)
      break
    }
    case 'log': {
      const id = requireArg(positionals[0], 'kb_id')
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}/log`)
      break
    }
    case 'raw': {
      const id = requireArg(positionals[0], 'kb_id')
      const name = positionals[1]
      const q = name ? `?name=${encodeURIComponent(name)}` : ''
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}/raw${q}`)
      break
    }
    case 'ingest': {
      const id = requireArg(positionals[0], 'kb_id')
      const sourceContent = readContentOption(flags)
      if (sourceContent === null) throw new Error('请通过 --file 或 --content 提供素材正文')
      const sourceTitle =
        typeof flags.title === 'string' && flags.title.trim()
          ? flags.title.trim()
          : flags.file
            ? path.basename(String(flags.file), path.extname(String(flags.file)))
            : ''
      if (!sourceTitle) throw new Error('请通过 --title 提供素材标题')
      const body = {
        sourceTitle,
        sourceContent,
        sourceMeta: flags.file ? { filename: path.basename(String(flags.file)) } : {},
        note: typeof flags.note === 'string' ? flags.note : '',
        dryRun: boolFlag(flags['dry-run'], false),
      }
      data = await apiRequest(cfg, 'POST', `/api/kbs/${encodeURIComponent(id)}/ingest`, body)
      break
    }
    case 'proposals': {
      const id = requireArg(positionals[0], 'kb_id')
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}/proposals`)
      break
    }
    case 'proposal': {
      const id = requireArg(positionals[0], 'kb_id')
      const pid = requireArg(positionals[1], 'proposal_id')
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}/proposals/${encodeURIComponent(pid)}`)
      break
    }
    case 'approve': {
      const id = requireArg(positionals[0], 'kb_id')
      const pid = requireArg(positionals[1], 'proposal_id')
      const body = flags['no-sync'] ? { syncWeKnora: false } : {}
      data = await apiRequest(
        cfg,
        'POST',
        `/api/kbs/${encodeURIComponent(id)}/proposals/${encodeURIComponent(pid)}/approve`,
        body,
      )
      break
    }
    case 'reject': {
      const id = requireArg(positionals[0], 'kb_id')
      const pid = requireArg(positionals[1], 'proposal_id')
      data = await apiRequest(
        cfg,
        'POST',
        `/api/kbs/${encodeURIComponent(id)}/proposals/${encodeURIComponent(pid)}/reject`,
        { reason: typeof flags.reason === 'string' ? flags.reason : '' },
      )
      break
    }
    case 'lint': {
      const id = requireArg(positionals[0], 'kb_id')
      const body = { generateFixProposal: boolFlag(flags.fix, false) }
      if (typeof flags.scope === 'string' && flags.scope.trim()) {
        body.scopePaths = flags.scope
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean)
      }
      data = await apiRequest(cfg, 'POST', `/api/kbs/${encodeURIComponent(id)}/lint`, body)
      break
    }
    case 'lint-list': {
      const id = requireArg(positionals[0], 'kb_id')
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}/lint`)
      break
    }
    case 'lint-show': {
      const id = requireArg(positionals[0], 'kb_id')
      const rid = requireArg(positionals[1], 'report_id')
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}/lint/${encodeURIComponent(rid)}`)
      break
    }
    case 'sync': {
      const id = requireArg(positionals[0], 'kb_id')
      data = await apiRequest(cfg, 'POST', `/api/kbs/${encodeURIComponent(id)}/sync`, {
        dryRun: boolFlag(flags['dry-run'], false),
        force: boolFlag(flags.force, false),
      })
      break
    }
    case 'history': {
      const id = requireArg(positionals[0], 'kb_id')
      const limit = Number(flags.limit || 20) || 20
      data = await apiRequest(cfg, 'GET', `/api/kbs/${encodeURIComponent(id)}/history?limit=${limit}`)
      break
    }
    case 'rollback': {
      const id = requireArg(positionals[0], 'kb_id')
      const sha = requireArg(positionals[1], 'target_sha')
      const body = { targetSha: sha }
      if (flags['no-sync']) body.syncWeKnora = false
      data = await apiRequest(cfg, 'POST', `/api/kbs/${encodeURIComponent(id)}/rollback`, body)
      break
    }
    default:
      throw new Error(`未知命令：${command}（运行 kb-wiki --help 查看全部命令）`)
  }
  emit(data)
  return 0
}

if (process.argv[1] && import.meta.url === pathToFileURL(fs.realpathSync(process.argv[1])).href) {
  runCli(process.argv.slice(2)).catch((err) => {
    process.stderr.write(`[kb-wiki] 错误：${err?.message || String(err)}\n`)
    process.exit(1)
  })
}

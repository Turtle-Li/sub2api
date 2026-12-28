import path from 'node:path'
import fs from 'node:fs'

export class ApiError extends Error {
  constructor(message, status = 400) {
    super(message)
    this.status = status
  }
}

export function check(ok, message, status) {
  if (!ok) throw new ApiError(message, status)
}

export function validateKbId(id) {
  check(typeof id === 'string' && /^[a-z0-9][a-z0-9_-]{1,48}$/.test(id), '无效的 kb_id')
  return id
}

export function normalizeWikiRelPath(rel) {
  check(
    typeof rel === 'string' &&
      rel.length <= 512 &&
      rel.endsWith('.md') &&
      !rel.includes('..') &&
      !/[\\:\x00-\x1f\x7f|?#]/.test(rel) &&
      rel.split('/').length <= 24 &&
      rel
        .split('/')
        .every(
          (s, i, parts) =>
            s &&
            !s.startsWith('.') &&
            s === s.trim() &&
            Buffer.byteLength(s) <= 240 &&
            (i === parts.length - 1 || !s.toLowerCase().endsWith('.md')),
        ),
    '仅允许 wiki 内的相对 Markdown 路径',
  )
  return path.posix.normalize(rel)
}

export function resolveSafePath(rootDir, relPath) {
  const root = path.resolve(rootDir)
  const rel = normalizeWikiRelPath(relPath)
  const resolved = path.resolve(root, rel)
  check(resolved.startsWith(root + path.sep), '路径越界')
  let current = root
  for (const part of ['', ...rel.split('/')]) {
    current = path.join(current, part)
    const entry = fs.lstatSync(current, { throwIfNoEntry: false })
    check(!entry?.isSymbolicLink(), '禁止符号链接')
    check(!entry || (current === resolved ? entry.isFile() : entry.isDirectory()), '文件路径冲突', 409)
  }
  return resolved
}

export function resolveWeKnoraApiKey(kb, env = process.env) {
  const name = kb.weknora_api_key_env
  if (name) {
    check(
      /^[A-Z_][A-Z0-9_]{0,99}$/.test(name) && !name.startsWith('WIKI_') && name !== 'WEKNORA_KB_KEYS_JSON',
      '无效的密钥变量名',
    )
    if (Object.hasOwn(env, name) && env[name]?.trim()) return env[name].trim()
  }
  let map
  try {
    map = JSON.parse(env.WEKNORA_KB_KEYS_JSON || '{}')
  } catch {
    throw new ApiError('密钥映射不是有效 JSON', 500)
  }
  check(map && typeof map === 'object' && !Array.isArray(map), '无效的密钥映射', 500)
  for (const id of [kb.kb_id, kb.weknora_kb_id]) {
    if (id && Object.hasOwn(map, id) && typeof map[id] === 'string' && map[id].trim()) return map[id].trim()
  }
  return env.WEKNORA_INGEST_API_KEY?.trim() || ''
}

export function loadConfig(env = process.env) {
  function number(name, fallback, min, max) {
    const n = Number(env[name] || fallback)
    check(Number.isSafeInteger(n) && n >= min && n <= max, `无效的 ${name}`)
    return n
  }
  return {
    env,
    host: env.WIKI_HOST || env.WIKI_BIND_IP || '127.0.0.1',
    port: number('WIKI_PORT', 18083, 0, 65535),
    dataDir: path.resolve(env.WIKI_DATA_DIR || './data'),
    adminToken: env.WIKI_ADMIN_TOKEN?.trim() || '',
    maxBodyBytes: number('WIKI_MAX_BODY_BYTES', 4194304, 1, 16777216),
    maxDeletes: number('WIKI_MAX_DELETE_AUTO_MERGE', 3, 0, 1000),
    weknora: {
      baseUrl: env.WEKNORA_BASE_URL || 'http://weknora-app:8080',
      apiKey: env.WEKNORA_INGEST_API_KEY?.trim(),
    },
    llm: {
      baseUrl: env.WIKI_LLM_BASE_URL || 'https://ds.turtleligpt.com/v1',
      apiKey: env.WIKI_LLM_API_KEY?.trim(),
      model: env.WIKI_LLM_MODEL || 'deepseek-v4.1-flash',
      timeoutMs: number('WIKI_LLM_TIMEOUT_MS', 90000, 100, 600000),
    },
  }
}

import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import http from 'node:http'
import { createServer } from '../src/server.mjs'
import { loadConfig } from '../src/config.mjs'
import { runCli } from '../cli/kb-wiki.mjs'

function listen(server) {
  return new Promise((resolve) => server.listen(0, '127.0.0.1', () => resolve(server.address().port)))
}

async function execCli(argv, env) {
  const out = []
  const err = []
  const code = await runCli(argv, {
    stdout: (s) => out.push(s),
    stderr: (s) => err.push(s),
    env,
  })
  return { code, stdout: out.join('\n'), stderr: err.join('\n') }
}

test('kb-wiki CLI authenticates via 0600 env file and drives full add -> ingest -> diff -> approve -> rollback lifecycle', async (t) => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'kb-wiki-cli-'))
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }))

  const llmServer = http.createServer(async (req, res) => {
    let body = ''
    for await (const c of req) body += c
    res.setHeader('Content-Type', 'application/json')
    res.end(
      JSON.stringify({
        choices: [
          {
            message: {
              content: JSON.stringify({
                summary: '新增退款政策条目',
                rationale: '根据客户投喂的制度更新创建主页面',
                operations: [
                  {
                    op: 'upsert',
                    path: 'policy/refund.md',
                    title: '退款规则',
                    category: 'policy',
                    summary: '7 天无理由与失败自动退款说明',
                    content: '# 退款规则\n\n任务失败后自动退还已扣除余额，人工核查请提供订单号。\n',
                  },
                ],
              }),
            },
          },
        ],
        usage: { prompt_tokens: 100, completion_tokens: 80, total_tokens: 180 },
      }),
    )
  })
  const llmPort = await listen(llmServer)
  t.after(() => llmServer.close())

  const token = 'test-cli-admin-token-0123456789abcdef'
  const appServer = createServer(
    loadConfig({
      WIKI_DATA_DIR: path.join(tmp, 'data'),
      WIKI_ADMIN_TOKEN: token,
      WIKI_LLM_BASE_URL: `http://127.0.0.1:${llmPort}/v1`,
      WIKI_LLM_API_KEY: 'mock-llm-key',
      WIKI_LLM_MODEL: 'mock-model',
    }),
  )
  const appPort = await listen(appServer)
  t.after(() => appServer.close())

  const envFile = path.join(tmp, 'client.env')
  fs.writeFileSync(
    envFile,
    `KB_WIKI_BASE_URL=http://127.0.0.1:${appPort}\nKB_WIKI_ADMIN_TOKEN=${token}\n`,
    { mode: 0o600 },
  )
  const env = { KB_WIKI_ENV_FILE: envFile }

  const health = await execCli(['health', '--json'], env)
  assert.equal(JSON.parse(health.stdout).auth_enabled, true)

  const added = await execCli(['add-kb', 'large-ops', '--name', '大型运维知识库', '--json'], env)
  assert.equal(JSON.parse(added.stdout).kb_id, 'large-ops')

  const srcFile = path.join(tmp, 'refund-update.md')
  fs.writeFileSync(srcFile, '最新退款规则：任务失败自动退回余额。')
  const ingested = await execCli(
    ['ingest', 'large-ops', '--title', '2026 退款规则', '--file', srcFile, '--json'],
    env,
  )
  const proposal = JSON.parse(ingested.stdout)
  assert.equal(proposal.status, 'pending')

  const detail = await execCli(['proposal', 'large-ops', proposal.proposal_id], env)
  assert.match(detail.stdout, /新增退款政策条目/)
  assert.match(detail.stdout, /\+.*任务失败后自动退还已扣除余额/)

  const approved = await execCli(['approve', 'large-ops', proposal.proposal_id, '--no-sync', '--json'], env)
  const approvedObj = JSON.parse(approved.stdout)
  assert.equal(approvedObj.status, 'approved')
  assert.ok(approvedObj.commit_sha)

  const page = await execCli(['read-page', 'large-ops', 'policy/refund.md'], env)
  assert.match(page.stdout, /退款规则/)

  const history = JSON.parse((await execCli(['history', 'large-ops', '--json'], env)).stdout)
  assert.ok(history.length >= 2)
  const initialSha = history.at(-1).sha

  const rolled = JSON.parse((await execCli(['rollback', 'large-ops', initialSha, '--no-sync', '--json'], env)).stdout)
  assert.ok(rolled.commit_sha)

  const pagesAfter = JSON.parse((await execCli(['pages', 'large-ops', '--json'], env)).stdout)
  assert.equal(pagesAfter.length, 0)
})

import type { PlaygroundParams, PlaygroundProtocol } from '@/features/playground/types'

export const PLAYGROUND_API_KEY_PLACEHOLDER = '<YOUR_SUB2API_KEY>'

export type CodeExportTab = 'curl' | 'python' | 'node' | 'claude_code' | 'codex_cli'

export interface ExportSnippetFile {
  label: string
  path?: string
  language: string
  content: string
}

export interface CodeExportInput {
  baseUrl: string
  modelName: string
  protocol: PlaygroundProtocol
  groupPlatform?: string
  params: PlaygroundParams
  userPrompt: string
}

function normalizeBaseUrl(raw: string): string {
  const cleaned = (raw || '').trim().replace(/\/+$/, '')
  if (cleaned) return cleaned
  if (typeof window !== 'undefined' && window.location?.origin) {
    return window.location.origin
  }
  return 'https://api.example.com'
}

function escapeSingleQuotedShell(value: string): string {
  return value.replace(/'/g, "'\\''")
}

function escapeTomlString(value: string): string {
  return value.replace(/\\/g, '\\\\').replace(/"/g, '\\"')
}

function buildSamplePrompt(userPrompt: string): string {
  const trimmed = userPrompt.trim()
  return trimmed || 'Write a concise TypeScript function that debounces async calls safely.'
}

/**
 * Shared Claude Code environment & settings.json builder aligned with UseKeyModal.vue.
 */
export function buildClaudeCodeSnippets(
  baseUrl: string,
  modelName: string,
  apiKey: string = PLAYGROUND_API_KEY_PLACEHOLDER
): ExportSnippetFile[] {
  const root = normalizeBaseUrl(baseUrl)
  const envVars: Record<string, string> = {
    ANTHROPIC_BASE_URL: root,
    ANTHROPIC_AUTH_TOKEN: apiKey,
    ANTHROPIC_MODEL: modelName,
    CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: '1',
  }

  const terminal = Object.entries(envVars)
    .map(([k, v]) => `export ${k}="${v}"`)
    .join('\n')

  const settingsJson = JSON.stringify(
    {
      $schema: 'https://json.schemastore.org/claude-code-settings.json',
      env: envVars,
    },
    null,
    2
  )

  return [
    { label: 'Terminal (macOS / Linux)', path: 'shell', language: 'bash', content: terminal },
    { label: '~/.claude/settings.json', path: '~/.claude/settings.json', language: 'json', content: settingsJson },
  ]
}

/**
 * Shared Codex CLI config.toml & auth.json builder aligned with UseKeyModal.vue.
 */
export function buildCodexCliSnippets(
  baseUrl: string,
  modelName: string,
  reasoningEffort: string = 'high',
  apiKey: string = PLAYGROUND_API_KEY_PLACEHOLDER
): ExportSnippetFile[] {
  const root = normalizeBaseUrl(baseUrl)
  const v1Base = root.endsWith('/v1') ? root : `${root}/v1`
  const configToml = [
    'model_provider = "OpenAI"',
    `model = "${escapeTomlString(modelName)}"`,
    `review_model = "${escapeTomlString(modelName)}"`,
    `model_reasoning_effort = "${escapeTomlString(reasoningEffort)}"`,
    'web_search = "live"',
    '',
    '[sandbox_workspace_write]',
    'network_access = true',
    '',
    '[model_providers.OpenAI]',
    'name = "OpenAI"',
    `base_url = "${escapeTomlString(v1Base)}"`,
    'wire_api = "responses"',
    'requires_openai_auth = true',
    '',
    '[features]',
    'goals = true',
  ].join('\n')

  const authJson = JSON.stringify({ OPENAI_API_KEY: apiKey }, null, 2)

  return [
    { label: '~/.codex/config.toml', path: '~/.codex/config.toml', language: 'toml', content: configToml },
    { label: '~/.codex/auth.json', path: '~/.codex/auth.json', language: 'json', content: authJson },
  ]
}

export function buildPlaygroundCodeSnippets(
  tab: CodeExportTab,
  input: CodeExportInput
): ExportSnippetFile[] {
  const root = normalizeBaseUrl(input.baseUrl)
  const v1Base = root.endsWith('/v1') ? root : `${root}/v1`
  const geminiBase =
    input.groupPlatform?.trim().toLowerCase() === 'antigravity' ? `${root}/antigravity` : root
  const apiKey = PLAYGROUND_API_KEY_PLACEHOLDER
  const prompt = buildSamplePrompt(input.userPrompt)
  const system = input.params.systemPrompt.trim()
  const maxTokens = Math.max(64, Math.floor(input.params.maxTokens || 4096))

  if (tab === 'claude_code') {
    return buildClaudeCodeSnippets(root, input.modelName, apiKey)
  }

  if (tab === 'codex_cli') {
    return buildCodexCliSnippets(root, input.modelName, input.params.reasoningEffort, apiKey)
  }

  if (tab === 'curl') {
    if (input.protocol === 'anthropic_messages') {
      const payload: Record<string, unknown> = {
        model: input.modelName,
        max_tokens: maxTokens,
        stream: true,
        ...(system ? { system } : {}),
        messages: [{ role: 'user', content: prompt }],
      }
      return [
        {
          label: 'cURL · Anthropic Messages',
          language: 'bash',
          content: [
            `curl -N "${v1Base}/messages" \\`,
            `  -H "Content-Type: application/json" \\`,
            `  -H "x-api-key: ${apiKey}" \\`,
            `  -H "anthropic-version: 2023-06-01" \\`,
            `  -d '${escapeSingleQuotedShell(JSON.stringify(payload, null, 2))}'`,
          ].join('\n'),
        },
      ]
    }

    if (input.protocol === 'openai_responses') {
      const payload: Record<string, unknown> = {
        model: input.modelName,
        stream: true,
        max_output_tokens: maxTokens,
        ...(system ? { instructions: system } : {}),
        input: [{ role: 'user', content: prompt }],
      }
      return [
        {
          label: 'cURL · OpenAI Responses',
          language: 'bash',
          content: [
            `curl -N "${v1Base}/responses" \\`,
            `  -H "Content-Type: application/json" \\`,
            `  -H "Authorization: Bearer ${apiKey}" \\`,
            `  -d '${escapeSingleQuotedShell(JSON.stringify(payload, null, 2))}'`,
          ].join('\n'),
        },
      ]
    }

    if (input.protocol === 'gemini_native') {
      const payload: Record<string, unknown> = {
        ...(system ? { systemInstruction: { parts: [{ text: system }] } } : {}),
        contents: [{ role: 'user', parts: [{ text: prompt }] }],
        generationConfig: { maxOutputTokens: maxTokens },
      }
      return [
        {
          label: 'cURL · Gemini Native SSE',
          language: 'bash',
          content: [
            `curl -N "${geminiBase}/v1beta/models/${encodeURIComponent(input.modelName)}:streamGenerateContent?alt=sse" \\`,
            `  -H "Content-Type: application/json" \\`,
            `  -H "x-goog-api-key: ${apiKey}" \\`,
            `  -d '${escapeSingleQuotedShell(JSON.stringify(payload, null, 2))}'`,
          ].join('\n'),
        },
      ]
    }

    const messages = [
      ...(system ? [{ role: 'system', content: system }] : []),
      { role: 'user', content: prompt },
    ]
    const payload = {
      model: input.modelName,
      stream: true,
      stream_options: { include_usage: true },
      max_tokens: maxTokens,
      messages,
    }
    return [
      {
        label: 'cURL · OpenAI Chat Completions',
        language: 'bash',
        content: [
          `curl -N "${v1Base}/chat/completions" \\`,
          `  -H "Content-Type: application/json" \\`,
          `  -H "Authorization: Bearer ${apiKey}" \\`,
          `  -d '${escapeSingleQuotedShell(JSON.stringify(payload, null, 2))}'`,
        ].join('\n'),
      },
    ]
  }

  if (tab === 'python') {
    if (input.protocol === 'anthropic_messages') {
      return [
        {
          label: 'Python · anthropic SDK',
          language: 'python',
          content: [
            'from anthropic import Anthropic',
            '',
            'client = Anthropic(',
            `    base_url=${JSON.stringify(root)},`,
            `    api_key=${JSON.stringify(apiKey)},`,
            ')',
            '',
            'with client.messages.stream(',
            `    model=${JSON.stringify(input.modelName)},`,
            `    max_tokens=${maxTokens},`,
            ...(system ? [`    system=${JSON.stringify(system)},`] : []),
            `    messages=[{"role": "user", "content": ${JSON.stringify(prompt)}}],`,
            ') as stream:',
            '    for text in stream.text_stream:',
            '        print(text, end="", flush=True)',
          ].join('\n'),
        },
      ]
    }

    if (input.protocol === 'openai_responses') {
      return [
        {
          label: 'Python · openai Responses SDK',
          language: 'python',
          content: [
            'from openai import OpenAI',
            '',
            'client = OpenAI(',
            `    base_url=${JSON.stringify(v1Base)},`,
            `    api_key=${JSON.stringify(apiKey)},`,
            ')',
            '',
            'stream = client.responses.create(',
            `    model=${JSON.stringify(input.modelName)},`,
            ...(system ? [`    instructions=${JSON.stringify(system)},`] : []),
            `    input=${JSON.stringify(prompt)},`,
            `    max_output_tokens=${maxTokens},`,
            '    stream=True,',
            ')',
            '',
            'for event in stream:',
            '    if event.type == "response.output_text.delta":',
            '        print(event.delta, end="", flush=True)',
          ].join('\n'),
        },
      ]
    }

    if (input.protocol === 'gemini_native') {
      return [
        {
          label: 'Python · google-genai SDK',
          language: 'python',
          content: [
            'from google import genai',
            'from google.genai import types',
            '',
            'client = genai.Client(',
            `    api_key=${JSON.stringify(apiKey)},`,
            `    http_options=types.HttpOptions(base_url=${JSON.stringify(geminiBase)}),`,
            ')',
            '',
            'for chunk in client.models.generate_content_stream(',
            `    model=${JSON.stringify(input.modelName)},`,
            `    contents=${JSON.stringify(prompt)},`,
            '    config=types.GenerateContentConfig(',
            ...(system ? [`        system_instruction=${JSON.stringify(system)},`] : []),
            `        max_output_tokens=${maxTokens},`,
            '    ),',
            '):',
            '    if chunk.text:',
            '        print(chunk.text, end="", flush=True)',
          ].join('\n'),
        },
      ]
    }

    return [
      {
        label: 'Python · openai Chat SDK',
        language: 'python',
        content: [
          'from openai import OpenAI',
          '',
          'client = OpenAI(',
          `    base_url=${JSON.stringify(v1Base)},`,
          `    api_key=${JSON.stringify(apiKey)},`,
          ')',
          '',
          'stream = client.chat.completions.create(',
          `    model=${JSON.stringify(input.modelName)},`,
          '    messages=[',
          ...(system ? [`        {"role": "system", "content": ${JSON.stringify(system)}},`] : []),
          `        {"role": "user", "content": ${JSON.stringify(prompt)}},`,
          '    ],',
          `    max_tokens=${maxTokens},`,
          '    stream=True,',
          '    stream_options={"include_usage": True},',
          ')',
          '',
          'for chunk in stream:',
          '    delta = chunk.choices[0].delta.content if chunk.choices else None',
          '    if delta:',
          '        print(delta, end="", flush=True)',
        ].join('\n'),
      },
    ]
  }

  // Node.js / TypeScript
  if (input.protocol === 'anthropic_messages') {
    return [
      {
        label: 'Node.js / TS · @anthropic-ai/sdk',
        language: 'typescript',
        content: [
          "import Anthropic from '@anthropic-ai/sdk'",
          '',
          'const client = new Anthropic({',
          `  baseURL: ${JSON.stringify(root)},`,
          `  apiKey: ${JSON.stringify(apiKey)},`,
          '})',
          '',
          'const stream = client.messages.stream({',
          `  model: ${JSON.stringify(input.modelName)},`,
          `  max_tokens: ${maxTokens},`,
          ...(system ? [`  system: ${JSON.stringify(system)},`] : []),
          `  messages: [{ role: 'user', content: ${JSON.stringify(prompt)} }],`,
          '})',
          '',
          "stream.on('text', (delta) => process.stdout.write(delta))",
          'await stream.finalMessage()',
        ].join('\n'),
      },
    ]
  }

  if (input.protocol === 'openai_responses') {
    return [
      {
        label: 'Node.js / TS · openai Responses SDK',
        language: 'typescript',
        content: [
          "import OpenAI from 'openai'",
          '',
          'const client = new OpenAI({',
          `  baseURL: ${JSON.stringify(v1Base)},`,
          `  apiKey: ${JSON.stringify(apiKey)},`,
          '})',
          '',
          'const stream = await client.responses.create({',
          `  model: ${JSON.stringify(input.modelName)},`,
          ...(system ? [`  instructions: ${JSON.stringify(system)},`] : []),
          `  input: ${JSON.stringify(prompt)},`,
          `  max_output_tokens: ${maxTokens},`,
          '  stream: true,',
          '})',
          '',
          'for await (const event of stream) {',
          "  if (event.type === 'response.output_text.delta') {",
          '    process.stdout.write(event.delta)',
          '  }',
          '}',
        ].join('\n'),
      },
    ]
  }

  if (input.protocol === 'gemini_native') {
    return [
      {
        label: 'Node.js / TS · @google/genai',
        language: 'typescript',
        content: [
          "import { GoogleGenAI } from '@google/genai'",
          '',
          'const ai = new GoogleGenAI({',
          `  apiKey: ${JSON.stringify(apiKey)},`,
          `  httpOptions: { baseUrl: ${JSON.stringify(geminiBase)} },`,
          '})',
          '',
          'const stream = await ai.models.generateContentStream({',
          `  model: ${JSON.stringify(input.modelName)},`,
          `  contents: ${JSON.stringify(prompt)},`,
          '  config: {',
          ...(system ? [`    systemInstruction: ${JSON.stringify(system)},`] : []),
          `    maxOutputTokens: ${maxTokens},`,
          '  },',
          '})',
          '',
          'for await (const chunk of stream) {',
          '  if (chunk.text) process.stdout.write(chunk.text)',
          '}',
        ].join('\n'),
      },
    ]
  }

  return [
    {
      label: 'Node.js / TS · openai Chat SDK',
      language: 'typescript',
      content: [
        "import OpenAI from 'openai'",
        '',
        'const client = new OpenAI({',
        `  baseURL: ${JSON.stringify(v1Base)},`,
        `  apiKey: ${JSON.stringify(apiKey)},`,
        '})',
        '',
        'const stream = await client.chat.completions.create({',
        `  model: ${JSON.stringify(input.modelName)},`,
        '  messages: [',
        ...(system ? [`    { role: 'system', content: ${JSON.stringify(system)} },`] : []),
        `    { role: 'user', content: ${JSON.stringify(prompt)} },`,
        '  ],',
        `  max_tokens: ${maxTokens},`,
        '  stream: true,',
        '  stream_options: { include_usage: true },',
        '})',
        '',
        'for await (const chunk of stream) {',
        '  const delta = chunk.choices[0]?.delta?.content',
        '  if (delta) process.stdout.write(delta)',
        '}',
      ].join('\n'),
    },
  ]
}

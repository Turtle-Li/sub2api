import { describe, expect, it } from 'vitest'
import {
  CC_SWITCH_USAGE_SCRIPT,
  DEFAULT_CC_SWITCH_PROVIDER_NAME,
  GROK_CC_SWITCH_MODEL,
  OPENAI_CC_SWITCH_CODEX_MODEL,
  buildCcSwitchImportDeeplink,
  buildCcSwitchUsageScript,
  resolveCcSwitchProviderName
} from '@/utils/ccswitchImport'
import type { GroupPlatform } from '@/types'

function paramsFromDeeplink(deeplink: string): URLSearchParams {
  const query = deeplink.split('?')[1] || ''
  return new URLSearchParams(query)
}

function decodeBase64Utf8(value: string): string {
  const binary = atob(value)
  const bytes = Uint8Array.from(binary, character => character.charCodeAt(0))
  return new TextDecoder().decode(bytes)
}

describe('ccswitchImport utils', () => {
  it('defaults OpenAI CC Switch imports to the current Codex model', () => {
    expect(OPENAI_CC_SWITCH_CODEX_MODEL).toBe('gpt-6.2-sol')
  })

  it('defaults Grok Build imports to the current Grok model', () => {
    expect(GROK_CC_SWITCH_MODEL).toBe('grok-4.5')
  })

  it('normalizes legacy and blank site names to TTAPI for CC Switch imports', () => {
    expect(DEFAULT_CC_SWITCH_PROVIDER_NAME).toBe('TTAPI')
    expect(resolveCcSwitchProviderName(undefined)).toBe('TTAPI')
    expect(resolveCcSwitchProviderName('   ')).toBe('TTAPI')
    expect(resolveCcSwitchProviderName('sub2api')).toBe('TTAPI')
    expect(resolveCcSwitchProviderName('Sub2API')).toBe('TTAPI')
    expect(resolveCcSwitchProviderName('TTAI')).toBe('TTAPI')
    expect(resolveCcSwitchProviderName('ttai')).toBe('TTAPI')
    expect(resolveCcSwitchProviderName('TTAPI')).toBe('TTAPI')
    expect(resolveCcSwitchProviderName('My Custom Studio')).toBe('My Custom Studio')

    const params = paramsFromDeeplink(buildCcSwitchImportDeeplink({
      ...baseInput,
      providerName: '  ',
      platform: 'openai',
      clientType: 'codex-http'
    }))
    expect(params.get('name')).toBe('TTAPI')
    const payload = JSON.parse(decodeBase64Utf8(params.get('config') || ''))
    expect(payload.config).toContain('name = "TTAPI"')
  })

  const baseInput = {
    baseUrl: 'https://api.example.com',
    providerName: 'Sub2API',
    apiKey: 'sk-test',
    usageScript: 'return true'
  }

  it('puts the configured Codex model in the URL and TOML without changing the endpoint', () => {
    const params = paramsFromDeeplink(buildCcSwitchImportDeeplink({
      ...baseInput, platform: 'openai', clientType: 'claude', codexModel: ' gpt-6.1-sol '
    }))
    expect(params.get('model')).toBe('gpt-6.1-sol')
    expect(params.get('endpoint')).toBe(baseInput.baseUrl)
    const settings = JSON.parse(decodeBase64Utf8(params.get('config') || ''))
    expect(settings.config).toContain('model = "gpt-6.1-sol"')
    expect(settings.config).toContain(`base_url = "${baseInput.baseUrl}/v1"`)
    expect(settings.config).toContain('supports_websockets = true')
  })

  it('uses Sol for a blank override and does not apply Codex settings to Grok', () => {
    const blank = paramsFromDeeplink(buildCcSwitchImportDeeplink({
      ...baseInput, platform: 'openai', clientType: 'claude', codexModel: ' '
    }))
    expect(blank.get('model')).toBe('gpt-6.2-sol')
    const grok = paramsFromDeeplink(buildCcSwitchImportDeeplink({
      ...baseInput, platform: 'grok', clientType: 'claude', codexModel: 'gpt-6.1-sol'
    }))
    expect(grok.get('model')).toBe('grok-4.5')
  })

  it('adds the Codex model parameter for OpenAI imports', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        platform: 'openai',
        clientType: 'claude'
      })
    )

    expect(params.get('resource')).toBe('provider')
    expect(params.get('app')).toBe('codex')
    expect(params.get('endpoint')).toBe(baseInput.baseUrl)
    expect(params.get('model')).toBe(OPENAI_CC_SWITCH_CODEX_MODEL)
    expect(atob(params.get('usageScript') || '')).toBe(baseInput.usageScript)

    const importedSettings = JSON.parse(decodeBase64Utf8(params.get('config') || ''))
    expect(params.get('configFormat')).toBe('json')
    expect(importedSettings.auth.OPENAI_API_KEY).toBe(baseInput.apiKey)
    expect(importedSettings.config).toContain('model_provider = "custom"')
    expect(importedSettings.config).toContain(`model = "${OPENAI_CC_SWITCH_CODEX_MODEL}"`)
    expect(importedSettings.config).toContain(`base_url = "${baseInput.baseUrl}/v1"`)
    expect(importedSettings.config).toContain('wire_api = "responses"')
    expect(importedSettings.config).toContain('supports_websockets = true')
    expect(importedSettings.config).toContain('[features]\nresponses_websockets_v2 = true')
  })

  it('UTF-8 encodes provider names in the Codex settings payload', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        providerName: '乌龟李 Sub2',
        platform: 'openai',
        clientType: 'claude'
      })
    )

    const importedSettings = JSON.parse(decodeBase64Utf8(params.get('config') || ''))
    expect(importedSettings.config).toContain('name = "乌龟李 Sub2"')
  })

  it.each([['codex-http', false], ['codex-websocket', true]] as const)(
    'only sets provider transport for %s', (clientType, supportsWebSockets) => {
      const params = paramsFromDeeplink(buildCcSwitchImportDeeplink({
        ...baseInput, platform: 'openai', clientType, codexModel: 'gpt-6.1-sol'
      }))
      const payload = JSON.parse(decodeBase64Utf8(params.get('config') || ''))
      expect(payload.config).toContain(`base_url = "${baseInput.baseUrl}/v1"`)
      expect(payload.config).toContain('model = "gpt-6.1-sol"')
      expect(payload.config).toContain('web_search = "live"')
      expect(payload.config).toContain('requires_openai_auth = false')
      expect(payload.config).toContain('experimental_bearer_token = "sk-test"')
      expect(payload.config).toContain('"x-openai-actor-authorization" = "local-image-extension"')
      expect(payload.config).toContain(`supports_websockets = ${supportsWebSockets}`)
      expect(payload.config).not.toContain('[features]')
    }
  )
  it.each([
    ['https://api.example.com', 'https://api.example.com'],
    ['https://api.example.com/', 'https://api.example.com'],
    ['https://api.example.com/v1', 'https://api.example.com/v1'],
    ['https://api.example.com/v1/', 'https://api.example.com/v1']
  ])('keeps Codex imports on the configured endpoint for base URL %s', (baseUrl, endpoint) => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        baseUrl,
        platform: 'openai',
        clientType: 'claude'
      })
    )

    expect(params.get('resource')).toBe('provider')
    expect(params.get('app')).toBe('codex')
    expect(params.get('endpoint')).toBe(endpoint)
    expect(params.get('model')).toBe(OPENAI_CC_SWITCH_CODEX_MODEL)
    expect(atob(params.get('usageScript') || '')).toBe(baseInput.usageScript)
    const payload = JSON.parse(decodeBase64Utf8(params.get('config') || ''))
    expect(params.get('configFormat')).toBe('json')
    const configEndpoint = endpoint.endsWith('/v1') ? endpoint : `${endpoint}/v1`
    expect(payload.config).toContain(`base_url = "${configEndpoint}"`)
    expect(payload.config).toContain(`model = "${OPENAI_CC_SWITCH_CODEX_MODEL}"`)
    expect(payload.auth.OPENAI_API_KEY).toBe(baseInput.apiKey)
    expect(payload.config).toContain('supports_websockets = true')
    expect(payload.config).toContain('[features]\nresponses_websockets_v2 = true')
  })

  it('preserves UTF-8 endpoints and escaped API keys in the embedded settings', () => {
    const apiKey = 'sk-"test\\key'
    const params = paramsFromDeeplink(buildCcSwitchImportDeeplink({
      ...baseInput,
      apiKey,
      baseUrl: 'https://example.com/网关',
      platform: 'openai',
      clientType: 'claude'
    }))
    const payload = JSON.parse(decodeBase64Utf8(params.get('config') || ''))
    expect(payload.config).toContain('base_url = "https://example.com/网关/v1"')
    expect(payload.auth.OPENAI_API_KEY).toBe(apiKey)
    expect(params.get('apiKey')).toBe(apiKey)
  })

  it.each([
    'https://api.example.com',
    'https://api.example.com/',
    'https://api.example.com/v1',
    'https://api.example.com/v1/'
  ])('imports Grok Build with one /v1 suffix for base URL %s', (baseUrl) => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        baseUrl,
        platform: 'grok',
        clientType: 'claude'
      })
    )

    expect(params.get('app')).toBe('grokbuild')
    expect(params.get('endpoint')).toBe('https://api.example.com/v1')
    expect(params.get('model')).toBe(GROK_CC_SWITCH_MODEL)
    expect(params.has('config')).toBe(false)
  })

  it.each([
    { platform: 'anthropic' as GroupPlatform, clientType: 'claude' as const, app: 'claude' },
    { platform: 'gemini' as GroupPlatform, clientType: 'gemini' as const, app: 'gemini' }
  ])('does not add a model parameter for $platform imports', ({ platform, clientType, app }) => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        platform,
        clientType
      })
    )

    expect(params.get('app')).toBe(app)
    expect(params.get('endpoint')).toBe(baseInput.baseUrl)
    expect(params.has('model')).toBe(false)
    expect(params.has('config')).toBe(false)
  })

  it('keeps Antigravity imports on the selected client endpoint without a model parameter', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        platform: 'antigravity',
        clientType: 'gemini'
      })
    )

    expect(params.get('app')).toBe('gemini')
    expect(params.get('endpoint')).toBe(`${baseInput.baseUrl}/antigravity`)
    expect(params.has('model')).toBe(false)
    expect(params.has('config')).toBe(false)
  })

  it('imports composite keys as Claude Code when Claude Code is chosen', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        platform: 'composite',
        clientType: 'claude'
      })
    )

    expect(params.get('app')).toBe('claude')
    expect(params.get('endpoint')).toBe(baseInput.baseUrl)
    expect(params.has('model')).toBe(false)
    expect(params.has('config')).toBe(false)
  })

  it('imports composite keys as Gemini CLI when Gemini CLI is chosen', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        platform: 'composite',
        clientType: 'gemini'
      })
    )

    expect(params.get('app')).toBe('gemini')
    expect(params.get('endpoint')).toBe(baseInput.baseUrl)
    expect(params.has('config')).toBe(false)
  })

  it('imports composite keys as Codex over HTTP when Codex is chosen', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        baseUrl: 'https://api.example.com/',
        platform: 'composite',
        clientType: 'codex-http'
      })
    )

    expect(params.get('app')).toBe('codex')
    expect(params.get('endpoint')).toBe('https://api.example.com')
    expect(params.get('model')).toBe(OPENAI_CC_SWITCH_CODEX_MODEL)
    const payload = JSON.parse(atob(params.get('config') || '')) as { config: string }
    expect(payload.config).toContain('base_url = "https://api.example.com/v1"')
    expect(payload.config).toContain(`model = "${OPENAI_CC_SWITCH_CODEX_MODEL}"`)
    expect(payload.config).toContain('wire_api = "responses"')
    expect(payload.config).toContain('\nsupports_websockets = false\n')
    expect(payload.config).toContain('experimental_bearer_token = "sk-test"')
  })
})

describe('CC Switch usage script', () => {
  // Mirrors CC Switch: substitute the template vars as text, evaluate, read request.url.
  function usageUrlFor(baseUrl: string): string {
    const script = CC_SWITCH_USAGE_SCRIPT.split('{{baseUrl}}').join(baseUrl).split('{{apiKey}}').join('sk-test')
    // eslint-disable-next-line no-new-func
    const config = new Function(`return ${script}`)() as { request: { url: string } }
    return config.request.url
  }

  it.each([
    'https://api.example.com',
    'https://api.example.com/',
    'https://api.example.com/v1',
    'https://api.example.com/v1/'
  ])('queries exactly one /v1/usage for base URL %s', (baseUrl) => {
    expect(usageUrlFor(baseUrl)).toBe('https://api.example.com/v1/usage')
  })

  it('works against the endpoint every platform import stores', () => {
    for (const platform of ['anthropic', 'openai', 'grok', 'gemini'] as GroupPlatform[]) {
      const endpoint = paramsFromDeeplink(
        buildCcSwitchImportDeeplink({
          baseUrl: 'https://api.example.com',
          platform,
          clientType: platform === 'gemini' ? 'gemini' : 'claude',
          providerName: 'Sub2API',
          apiKey: 'sk-test',
          usageScript: CC_SWITCH_USAGE_SCRIPT
        })
      ).get('endpoint') as string
      expect(usageUrlFor(endpoint)).toBe('https://api.example.com/v1/usage')
    }
  })

  it('uses the key pricing currency when the usage response omits its unit', () => {
    const script = buildCcSwitchUsageScript('CNY')
    // eslint-disable-next-line no-new-func
    const config = new Function(`return ${script}`)() as {
      extractor: (response: Record<string, unknown>) => { unit: string }
    }
    expect(config.extractor({}).unit).toBe('CNY')
  })
})

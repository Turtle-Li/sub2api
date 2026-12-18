import type { GroupPlatform } from '@/types'
import { buildCodexApiKeyAuthConfig } from '@/utils/codexAuthConfig'

export const OPENAI_CC_SWITCH_CODEX_MODEL = 'gpt-6.2-sol'
export const GROK_CC_SWITCH_MODEL = 'grok-4.5'
export const DEFAULT_CC_SWITCH_PROVIDER_NAME = 'TTAPI'

const LEGACY_CC_SWITCH_PROVIDER_NAMES = new Set(['sub2api', 'ttai'])

export function resolveCcSwitchProviderName(siteName?: string | null): string {
  const normalized = (siteName || '').trim()
  if (!normalized || LEGACY_CC_SWITCH_PROVIDER_NAMES.has(normalized.toLowerCase())) {
    return DEFAULT_CC_SWITCH_PROVIDER_NAME
  }
  return normalized
}

export type CcSwitchClientType = 'claude' | 'gemini' | 'codex-http' | 'codex-websocket'

export interface CcSwitchImportConfig {
  app: string
  endpoint: string
  model?: string
}

export interface CcSwitchImportDeeplinkInput {
  baseUrl: string
  platform?: GroupPlatform | null
  clientType: CcSwitchClientType
  providerName: string
  apiKey: string
  usageScript: string
  codexModel?: string
}

interface CcSwitchCodexSettings {
  auth: {
    OPENAI_API_KEY: string
  }
  config: string
}

function encodeBase64Utf8(value: string): string {
  const bytes = new TextEncoder().encode(value)
  let binary = ''

  for (const byte of bytes) {
    binary += String.fromCharCode(byte)
  }

  return btoa(binary)
}

function buildCodexWebSocketSettings(
  providerName: string,
  endpoint: string,
  apiKey: string,
  model: string
): CcSwitchCodexSettings {
  const tomlString = (value: string) => JSON.stringify(value)

  return {
    auth: {
      OPENAI_API_KEY: apiKey
    },
    config: `model_provider = "custom"
model = ${tomlString(model)}
model_reasoning_effort = "high"
disable_response_storage = true

[model_providers.custom]
name = ${tomlString(providerName)}
base_url = ${tomlString(endpoint)}
wire_api = "responses"
requires_openai_auth = true
supports_websockets = true

[features]
responses_websockets_v2 = true`
  }
}

/**
 * Balance query CC Switch runs against the imported provider. CC Switch fills
 * `{{baseUrl}}` with the provider's base URL as stored — Codex and Grok imports
 * carry a trailing `/v1` (see `withV1Endpoint`), Claude ones do not, and users
 * may edit it either way afterwards — then evaluates the script, so the URL
 * strips an existing `/v1` instead of blindly appending one (`/v1/v1/usage`
 * is a 404 and CC Switch shows "query failed").
 */
export function buildCcSwitchUsageScript(defaultUnit = 'USD'): string {
  const serializedDefaultUnit = JSON.stringify(defaultUnit)
  return `({
    request: {
      url: "{{baseUrl}}".replace(/\\/+$/, "").replace(/\\/v1$/, "") + "/v1/usage",
      method: "GET",
      headers: { "Authorization": "Bearer {{apiKey}}" }
    },
    extractor: function(response) {
      const remaining = response?.remaining ?? response?.quota?.remaining ?? response?.balance;
      const unit = response?.unit ?? response?.quota?.unit ?? ${serializedDefaultUnit};
      return {
        isValid: response?.is_active ?? response?.isValid ?? true,
        remaining,
        unit
      };
    }
  })`
}

export const CC_SWITCH_USAGE_SCRIPT = buildCcSwitchUsageScript()

function withV1Endpoint(baseUrl: string): string {
  const normalizedBaseUrl = baseUrl.replace(/\/+$/, '')
  return normalizedBaseUrl.endsWith('/v1') ? normalizedBaseUrl : `${normalizedBaseUrl}/v1`
}

function withoutTrailingSlashes(baseUrl: string): string {
  return baseUrl.replace(/\/+$/, '')
}

export function resolveCcSwitchImportConfig(
  platform: GroupPlatform | undefined | null,
  clientType: CcSwitchClientType,
  baseUrl: string
): CcSwitchImportConfig {
  switch (platform || 'anthropic') {
    case 'antigravity':
      return {
        app: clientType === 'gemini' ? 'gemini' : 'claude',
        endpoint: `${baseUrl.replace(/\/+$/, '')}/antigravity`
      }
    case 'openai':
      return {
        app: 'codex',
        // CC Switch's Codex provider appends the OpenAI-compatible path itself.
        // Passing /v1 here can make the client request /v1/v1/....
        endpoint: withoutTrailingSlashes(baseUrl),
        model: OPENAI_CC_SWITCH_CODEX_MODEL
      }
    case 'composite':
      // Composite keys serve /v1/messages, /v1/responses and /v1beta, so the
      // client chosen in the import dialog decides the CC Switch app.
      if (clientType === 'gemini') {
        return {
          app: 'gemini',
          endpoint: baseUrl
        }
      }
      if (clientType === 'codex-http' || clientType === 'codex-websocket') {
        return {
          app: 'codex',
          endpoint: withoutTrailingSlashes(baseUrl),
          model: OPENAI_CC_SWITCH_CODEX_MODEL
        }
      }
      return {
        app: 'claude',
        endpoint: baseUrl
      }
    case 'gemini':
      return {
        app: 'gemini',
        endpoint: baseUrl
      }
    case 'grok':
      return {
        app: 'grokbuild',
        endpoint: withV1Endpoint(baseUrl),
        model: GROK_CC_SWITCH_MODEL
      }
    default:
      return {
        app: 'claude',
        endpoint: baseUrl
      }
  }
}

export function buildCcSwitchImportDeeplink(input: CcSwitchImportDeeplinkInput): string {
  const config = resolveCcSwitchImportConfig(input.platform, input.clientType, input.baseUrl)
  const model = config.app === 'codex' ? input.codexModel?.trim() || config.model : config.model
  const providerName = input.providerName.trim() || DEFAULT_CC_SWITCH_PROVIDER_NAME
  const entries: [string, string][] = [
    ['resource', 'provider'],
    ['app', config.app],
    ['name', providerName],
    ['homepage', input.baseUrl],
    ['endpoint', config.endpoint],
    ['apiKey', input.apiKey],
    ['configFormat', 'json'],
    ['usageEnabled', 'true'],
    ['usageScript', btoa(input.usageScript)],
    ['usageAutoInterval', '30']
  ]

  if (model) {
    entries.splice(2, 0, ['model', model])
  }

  if (config.app === 'codex' && model) {
    const endpoint = withV1Endpoint(config.endpoint)
    const legacy = buildCodexWebSocketSettings(providerName, endpoint, input.apiKey, model)
    if (input.clientType === 'codex-http' || input.clientType === 'codex-websocket') {
      // The explicit choice sets this provider's transport only, not global feature flags.
      const settings = {
        config: `model_provider = "custom"
model = ${JSON.stringify(model)}
web_search = "live"

[model_providers.custom]
name = ${JSON.stringify(providerName)}
base_url = ${JSON.stringify(endpoint)}
wire_api = "responses"
supports_websockets = ${input.clientType === 'codex-websocket'}
${buildCodexApiKeyAuthConfig(input.apiKey)}`
      }
      entries.push(['config', encodeBase64Utf8(JSON.stringify(settings))])
    } else {
      entries.push(['config', encodeBase64Utf8(JSON.stringify(legacy))])
    }
  }

  return `ccswitch://v1/import?${new URLSearchParams(entries).toString()}`
}

export interface OAuthCallbackOriginMismatch {
  callbackOrigin: string
  panelOrigin: string
}

function normalizeBaseUrl(raw: string | undefined): string {
  return (raw || '').trim().replace(/\/+$/, '')
}

/**
 * Build a browser OAuth backend callback URL.
 *
 * Always prefers the active web panel origin over `api_base_url`: OAuth start
 * sets host-only state cookies on the panel origin, whereas `api_base_url` is
 * often a separate API gateway subdomain (e.g. `api.example.com`) that cannot
 * read cookies set on `www.example.com`, causing `invalid_state` on callback.
 */
export function buildOAuthCallbackUrl(
  path: string,
  panelOrigin?: string,
  fallbackApiBaseUrl?: string
): string {
  const base = normalizeBaseUrl(panelOrigin) || normalizeBaseUrl(fallbackApiBaseUrl)
  if (!base) return ''
  const apiRoot = base.endsWith('/api/v1') ? base : `${base}/api/v1`
  const normalizedPath = path.startsWith('/') ? path : `/${path}`
  return `${apiRoot}${normalizedPath}`
}

/**
 * Detect when a configured absolute OAuth callback URL points to a different
 * origin than the active panel origin (e.g. an old domain or separate `api.*`
 * subdomain), which would drop host-bound OAuth state cookies on callback.
 */
export function getOAuthCallbackOriginMismatch(
  callbackUrl: string | undefined,
  panelOrigin: string | undefined
): OAuthCallbackOriginMismatch | null {
  const trimmedCallback = (callbackUrl || '').trim()
  const trimmedPanel = (panelOrigin || '').trim()
  if (!trimmedCallback || !trimmedPanel) return null

  try {
    const parsedCallback = new URL(trimmedCallback)
    const parsedPanel = new URL(trimmedPanel)
    if (
      (parsedCallback.protocol !== 'http:' && parsedCallback.protocol !== 'https:') ||
      (parsedPanel.protocol !== 'http:' && parsedPanel.protocol !== 'https:')
    ) {
      return null
    }
    const callbackOrigin = parsedCallback.origin.toLowerCase()
    const normalizedPanelOrigin = parsedPanel.origin.toLowerCase()
    if (callbackOrigin === normalizedPanelOrigin) {
      return null
    }
    return {
      callbackOrigin: parsedCallback.origin,
      panelOrigin: parsedPanel.origin
    }
  } catch {
    return null
  }
}

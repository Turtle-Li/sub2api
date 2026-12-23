import { describe, expect, it } from 'vitest'
import {
  buildOAuthCallbackUrl,
  getOAuthCallbackOriginMismatch
} from '@/utils/oauthCallbackUrl'

describe('buildOAuthCallbackUrl', () => {
  it('prefers the active panel origin over api_base_url so OAuth state cookies stay same-origin', () => {
    expect(
      buildOAuthCallbackUrl(
        '/auth/oauth/google/callback',
        'https://www.ttapi.cloud',
        'https://api.ttapi.cloud'
      )
    ).toBe('https://www.ttapi.cloud/api/v1/auth/oauth/google/callback')
  })

  it('falls back to api_base_url when panel origin is unavailable', () => {
    expect(
      buildOAuthCallbackUrl('/auth/oauth/github/callback', '', 'https://api.ttapi.cloud/')
    ).toBe('https://api.ttapi.cloud/api/v1/auth/oauth/github/callback')
  })

  it('does not duplicate /api/v1 when base already ends with /api/v1', () => {
    expect(
      buildOAuthCallbackUrl('auth/oauth/github/callback', 'https://www.ttapi.cloud/api/v1')
    ).toBe('https://www.ttapi.cloud/api/v1/auth/oauth/github/callback')
  })
})

describe('getOAuthCallbackOriginMismatch', () => {
  it('returns null when callback URL matches panel origin', () => {
    expect(
      getOAuthCallbackOriginMismatch(
        'https://www.ttapi.cloud/api/v1/auth/oauth/google/callback',
        'https://www.ttapi.cloud'
      )
    ).toBeNull()
  })

  it('detects subdomain or domain mismatch that would drop host-only state cookies', () => {
    expect(
      getOAuthCallbackOriginMismatch(
        'https://api.ttapi.cloud/api/v1/auth/oauth/google/callback',
        'https://www.ttapi.cloud'
      )
    ).toEqual({
      callbackOrigin: 'https://api.ttapi.cloud',
      panelOrigin: 'https://www.ttapi.cloud'
    })
  })

  it('ignores empty or malformed URLs', () => {
    expect(getOAuthCallbackOriginMismatch('', 'https://www.ttapi.cloud')).toBeNull()
    expect(getOAuthCallbackOriginMismatch('not-a-url', 'https://www.ttapi.cloud')).toBeNull()
  })
})

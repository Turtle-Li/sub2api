import { describe, expect, it } from 'vitest'
import { shouldUsePersistentAppShell, shellRouteKey } from '../useAppShellHost'

describe('persistent shell eligibility', () => {
  const protectedRoute = { path: '/dashboard', meta: { requiresAuth: true }, query: {} }

  it('requires authentication and explicit protected route metadata', () => {
    expect(shouldUsePersistentAppShell(protectedRoute, true)).toBe(true)
    expect(shouldUsePersistentAppShell(protectedRoute, false)).toBe(false)
    expect(shouldUsePersistentAppShell({ ...protectedRoute, path: '/admin/users' }, true)).toBe(true)
    expect(shouldUsePersistentAppShell({ ...protectedRoute, path: '/missing', meta: {} }, true)).toBe(false)
    expect(shouldUsePersistentAppShell({ ...protectedRoute, meta: { requiresAuth: true, desktopConsole: true } }, true)).toBe(false)
  })

  it.each([
    '/home', '/login', '/register', '/setup', '/status', '/key-usage', '/legal/privacy',
    '/auth/callback', '/oauth/cli/device', '/OAuth/cli/device/', '/teams/join/', '/forgot-password', '/reset-password', '/email-verify',
    '/payment/result', '/payment/airwallex', '/payment/stripe', '/payment/qrcode', '/teams/join',
  ])('leaves %s to its own layout even when authenticated', (path) => {
    expect(shouldUsePersistentAppShell({ ...protectedRoute, path }, true)).toBe(false)
  })

  it('only hosts the signed-in embedded catalog', () => {
    const plaza = { path: '/model-plaza', meta: { requiresAuth: false }, query: { embedded: '1' } }
    expect(shouldUsePersistentAppShell(plaza, true)).toBe(true)
    expect(shouldUsePersistentAppShell(plaza, false)).toBe(false)
    expect(shouldUsePersistentAppShell({ ...plaza, query: {} }, true)).toBe(false)
    expect(shouldUsePersistentAppShell({ ...plaza, query: { embedded: '0' } }, true)).toBe(false)
  })

  it('keeps all Library channels together and separates other paths', () => {
    expect(shellRouteKey({ path: '/library/ads', name: 'Library' })).toBe('Library')
    expect(shellRouteKey({ path: '/library', name: 'Library' })).toBe('Library')
    expect(shellRouteKey({ path: '/shop/orders/1', name: 'Order' })).toBe('/shop/orders/1')
  })
})

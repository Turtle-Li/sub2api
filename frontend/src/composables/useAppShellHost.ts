import type { InjectionKey, Ref } from 'vue'
import type { RouteLocationNormalizedLoaded } from 'vue-router'

export const APP_SHELL_HOST_KEY: InjectionKey<{ compact: Ref<boolean> }> = Symbol('app-shell-host')

type ShellRoute = Pick<RouteLocationNormalizedLoaded, 'path' | 'meta' | 'query'>

// These views own their layout even when a signed-in user opens them.
const standalone = new Set([
  '/home', '/login', '/register', '/setup', '/status', '/key-usage',
  '/forgot-password', '/reset-password', '/email-verify', '/teams/join',
  '/payment/result', '/payment/airwallex', '/payment/stripe', '/payment/qrcode',
])

export function shouldUsePersistentAppShell(route: ShellRoute, isAuthenticated: boolean): boolean {
  if (!isAuthenticated || route.meta.desktopConsole === true) return false
  const path = route.path.toLowerCase().replace(/\/+$/, '') || '/'
  if (path === '/model-plaza') return route.query.embedded === '1'
  if (standalone.has(path) || /^\/(legal|auth|oauth)(\/|$)/.test(path)) return false
  return route.meta.requiresAuth === true
}

export function shellRouteKey(route: Pick<RouteLocationNormalizedLoaded, 'name' | 'path'>) {
  return route.name === 'Library' ? 'Library' : route.path
}

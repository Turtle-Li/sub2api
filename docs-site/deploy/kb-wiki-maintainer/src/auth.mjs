import { createHash, timingSafeEqual } from 'node:crypto'

const digest = (value) => createHash('sha256').update(value).digest()

export function validToken(value, expected) {
  return !expected || (typeof value === 'string' && timingSafeEqual(digest(value), digest(expected)))
}

export function authenticated(req, expected) {
  const headers = req.headers
  const bearer = /^Bearer (.+)$/i.exec(headers.authorization)?.[1]
  const cookie = /(?:^|;\s*)wiki_admin_token=([^;]+)/.exec(headers.cookie)?.[1]
  try {
    return validToken(bearer || headers['x-wiki-token'] || decodeURIComponent(cookie || ''), expected)
  } catch {
    return false
  }
}

export function setCookie(res, token) {
  res.setHeader(
    'Set-Cookie',
    `wiki_admin_token=${encodeURIComponent(token)}; Path=/; HttpOnly; SameSite=Strict${token ? '' : '; Max-Age=0'}`,
  )
}

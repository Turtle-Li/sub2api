export interface AnnouncementActionLink {
  label: string
  to: string
}

const INTERNAL_PATH_RE = /^\/(?!\/)[^\s"'<>]*$/

/**
 * Validates that a target href is a safe internal SPA route path (starts with single '/').
 */
export function isSafeInternalAnnouncementPath(href: string | null | undefined): href is string {
  if (!href) return false
  const trimmed = href.trim()
  return INTERNAL_PATH_RE.test(trimmed)
}

/**
 * Extracts a compact plain-text excerpt from Markdown/HTML announcement content
 * for scanning directly inside the top-right Message Center popover.
 */
export function extractAnnouncementPreviewText(content: string | null | undefined, maxLength = 72): string {
  if (!content) return ''
  const plain = content
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/!\[[^\]]*\]\([^)]*\)/g, ' ')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/<[^>]+>/g, ' ')
    .replace(/^#{1,6}\s+/gm, '')
    .replace(/^>\s?/gm, '')
    .replace(/^[-*+]\s+/gm, '')
    .replace(/^\d+\.\s+/gm, '')
    .replace(/[*_~|]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()

  if (!plain) return ''
  if (plain.length <= maxLength) return plain
  return `${plain.slice(0, maxLength - 1).trimEnd()}…`
}

/**
 * Finds the first safe internal SPA link inside Markdown or HTML content so the
 * release card / message item can offer a direct jump CTA (e.g. /teams, /settings/cli).
 */
export function extractPrimaryInternalAction(content: string | null | undefined): AnnouncementActionLink | null {
  if (!content) return null

  const mdLinkRe = /(?<!!)\[([^\]\n]{1,40})\]\(([^)\s]+)\)/g
  let match: RegExpExecArray | null
  while ((match = mdLinkRe.exec(content)) !== null) {
    const label = match[1].trim()
    const href = match[2].trim()
    if (label && isSafeInternalAnnouncementPath(href)) {
      return { label, to: href }
    }
  }

  const htmlLinkRe = /<a\b[^>]*href=["']([^"']+)["'][^>]*>([^<]{1,40})<\/a>/gi
  while ((match = htmlLinkRe.exec(content)) !== null) {
    const href = match[1].trim()
    const label = match[2].replace(/\s+/g, ' ').trim()
    if (label && isSafeInternalAnnouncementPath(href)) {
      return { label, to: href }
    }
  }

  return null
}

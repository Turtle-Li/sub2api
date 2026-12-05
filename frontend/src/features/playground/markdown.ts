import { Marked } from 'marked'
import DOMPurify from 'dompurify'

function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

export function isSafeHttpUrl(raw: string | null | undefined): boolean {
  if (!raw) return false
  const trimmed = raw.trim()
  if (!trimmed) return false
  try {
    const parsed = new URL(trimmed, 'https://placeholder.invalid')
    if (trimmed.startsWith('//')) return false
    return (
      parsed.protocol === 'https:' ||
      parsed.protocol === 'http:' ||
      parsed.protocol === 'mailto:'
    )
  } catch {
    return false
  }
}

function createSafeMarked(): Marked {
  const instance = new Marked({
    gfm: true,
    breaks: true,
  })

  instance.use({
    renderer: {
      // Never allow raw HTML blocks or inline HTML from untrusted LLM output.
      html({ text }) {
        return escapeHtml(text)
      },
      // Block remote images from auto-loading (prevents markdown image exfiltration).
      image({ href, text }) {
        const alt = escapeHtml(text || 'External image')
        if (!isSafeHttpUrl(href)) {
          return `<span class="pg-blocked-img-invalid">[Image blocked: ${alt}]</span>`
        }
        const safeHref = escapeHtml(href)
        return `<span class="pg-blocked-img" role="button" tabindex="0" data-pg-image-url="${safeHref}" data-pg-image-alt="${alt}">` +
          `<span class="pg-blocked-img-badge">IMG</span>` +
          `<span class="pg-blocked-img-label">${alt}</span>` +
          `<span class="pg-blocked-img-action">Click to load</span>` +
          `</span>`
      },
      link({ href, title, tokens }) {
        const body = this.parser.parseInline(tokens)
        if (!isSafeHttpUrl(href)) {
          return body
        }
        const safeHref = escapeHtml(href)
        const titleAttr = title ? ` title="${escapeHtml(title)}"` : ''
        return `<a href="${safeHref}"${titleAttr} target="_blank" rel="noopener noreferrer">${body}</a>`
      },
      code({ text, lang }) {
        const normalizedLang = (lang || 'text').trim().split(/\s+/)[0].replace(/[^a-zA-Z0-9_+-]/g, '') || 'text'
        const encoded = encodeURIComponent(text)
        return (
          `<div class="pg-code-block">` +
          `<div class="pg-code-header">` +
          `<span class="pg-code-lang">${escapeHtml(normalizedLang)}</span>` +
          `<span class="pg-code-copy" role="button" tabindex="0" data-pg-copy-code="${escapeHtml(encoded)}">Copy</span>` +
          `</div>` +
          `<pre><code class="language-${escapeHtml(normalizedLang)}">${escapeHtml(text)}</code></pre>` +
          `</div>`
        )
      },
    },
  })

  return instance
}

const safeMarked = createSafeMarked()

const SANITIZE_CONFIG = {
  USE_PROFILES: { html: true },
  FORBID_TAGS: [
    'style',
    'svg',
    'math',
    'form',
    'input',
    'textarea',
    'select',
    'button',
    'iframe',
    'object',
    'embed',
    'script',
    'img',
    'video',
    'audio',
    'source',
    'link',
    'meta',
    'base',
  ],
  FORBID_ATTR: ['style', 'srcset', 'formaction', 'xlink:href'],
  ADD_ATTR: [
    'target',
    'rel',
    'role',
    'tabindex',
    'data-pg-copy-code',
    'data-pg-image-url',
    'data-pg-image-alt',
  ],
  ALLOW_DATA_ATTR: false,
}

/**
 * Renders untrusted LLM Markdown / Thinking text to strictly sanitized HTML.
 * - Raw HTML tags are escaped, never rendered.
 * - Remote images are never auto-loaded (`<img>` is forbidden by DOMPurify).
 * - Dangerous tags (`style`, `svg`, `math`, `form`, `script`, `iframe`) are stripped.
 */
export function renderSafeMarkdown(markdown: string): string {
  if (!markdown) return ''
  const rawHtml = safeMarked.parse(markdown, { async: false })
  const sanitized = DOMPurify.sanitize(String(rawHtml), SANITIZE_CONFIG)
  return sanitized
}

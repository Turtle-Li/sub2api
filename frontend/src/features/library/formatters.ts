import type { LibraryItem, LibraryTab } from '@/api/library'

export function pickText(item: LibraryItem, ...keys: string[]): string {
  for (const key of keys) {
    const value = item[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return ''
}

export function itemTitle(item: LibraryItem): string {
  return pickText(item, 'title', 'name', 'app') || item.id
}

/**
 * Upstream-style compact card heading:
 * Skills use their crisp project name (e.g. "Impeccable"), while other channels use title/app.
 */
export function cardHeading(item: LibraryItem, tab: LibraryTab): string {
  if (tab === 'skills') {
    return pickText(item, 'name', 'native_name', 'title') || item.id
  }
  if (tab === 'aso') {
    return pickText(item, 'title', 'name', 'app') || item.id
  }
  return pickText(item, 'title', 'app', 'brand', 'name') || item.id
}

const SUMMARY_ENUM_VALUES = new Set(['worth', 'skip', 'maybe', 'optional', 'pass', 'fail', '值得装', '看场景备选', '不建议'])

export function itemSummary(item: LibraryItem): string {
  for (const key of ['verdict', 'oneliner', 'one', 'description', 'sub', 'verdict_note']) {
    const value = item[key]
    if (typeof value !== 'string') continue
    const clean = value.trim()
    if (!clean || SUMMARY_ENUM_VALUES.has(clean.toLowerCase())) continue
    return clean
  }
  return ''
}

export function itemCategory(item: LibraryItem): string {
  return pickText(item, 'cat', 'category', 'track')
}

export function skillCategoryLabel(cat: string): string {
  const map: Record<string, string> = {
    UI: '界面与网页',
    动效: '动效与 3D',
    平面: '平面与品牌',
    视频: '视频创作',
  }
  return map[cat] || cat
}

export function platformLabel(platform: string): string {
  const map: Record<string, string> = {
    tiktok: 'TikTok',
    meta: 'Meta 常青',
    instagram: 'Instagram',
  }
  return map[platform.toLowerCase()] || platform
}

export function trackLabel(track: string): string {
  const map: Record<string, string> = {
    organic: '社媒自然流',
    paid: '常青买量',
  }
  return map[track.toLowerCase()] || track
}

export function toneLabel(tone: string): string {
  const map: Record<string, string> = {
    color: '彩色高饱和',
    dark: '暗黑质感',
    light: '纯净亮白',
  }
  return map[tone.toLowerCase()] || tone
}

export function toNumeric(value: unknown): number | null {
  if (typeof value === 'number' && Number.isFinite(value)) return value
  if (typeof value === 'string') {
    const cleaned = value.replace(/[$,\s+]/g, '')
    if (!cleaned) return null
    const parsed = Number(cleaned)
    if (Number.isFinite(parsed)) return parsed
  }
  return null
}

export function formatCompactCount(value: unknown): string {
  const num = toNumeric(value)
  if (num === null || num <= 0) return ''
  if (num >= 1_000_000) return `${(num / 1_000_000).toFixed(num >= 10_000_000 ? 0 : 1)}M`
  if (num >= 10_000) return `${(num / 10_000).toFixed(num >= 100_000 ? 0 : 1)}万`
  if (num >= 1_000) return `${(num / 1_000).toFixed(1)}k`
  return String(Math.round(num))
}

export function formatStarCount(value: unknown): string {
  const num = toNumeric(value)
  if (num === null || num <= 0) return ''
  if (num >= 1_000_000) return `${(num / 1_000_000).toFixed(1)}M`
  if (num >= 1_000) return `${(num / 1_000).toFixed(num >= 100_000 ? 0 : 1)}k`
  return String(Math.round(num))
}

export function formatUsdMonthly(value: unknown): string {
  const num = toNumeric(value)
  if (num === null || num <= 0) return ''
  if (num >= 1_000_000) return `$${(num / 1_000_000).toFixed(1)}M/月`
  if (num >= 1_000) return `$${Math.round(num / 1_000)}K/月`
  return `$${Math.round(num)}/月`
}

export function formatDuration(value: unknown): string {
  const num = toNumeric(value)
  if (num === null || num <= 0) return ''
  const secs = Math.round(num)
  if (secs < 60) return `${secs}s`
  const mins = Math.floor(secs / 60)
  const rem = secs % 60
  return `${mins}:${String(rem).padStart(2, '0')}`
}

export function formatItemStat(item: LibraryItem, tab: LibraryTab): string {
  if (tab === 'skills') {
    const stars = formatStarCount(item.stars)
    if (stars) return `★ ${stars}`
    if (item.has_ab_video) return '60fps 对照'
    if (item.has_ab_image) return 'ON/OFF 对照'
    return ''
  }

  if (tab === 'ads') {
    const plays = formatCompactCount(item.plays)
    if (plays) return `${plays} 播放`
    const days = toNumeric(item.days)
    if (days && days > 0) return `连投 ${Math.round(days)} 天`
    const likes = formatCompactCount(item.likes)
    if (likes) return `${likes} 赞`
    return pickText(item, 'verdict_note')
  }

  if (tab === 'aso') {
    const rev = formatUsdMonthly(item.rev)
    if (rev) return rev
    const rat = toNumeric(item.rat)
    if (rat && rat > 0) return `★ ${rat.toFixed(1)}`
    return pickText(item, 'dev')
  }

  if (tab === 'playbooks') {
    if (item.fit_tag === 'domestic_direct') return '国内直用'
    if (item.fit_tag === 'cross_channel_method') return '方法论迁移'
    return pickText(item, 'published_date')
  }

  if (tab === 'directions') {
    const grade = pickText(item, 'grade')
    return grade ? `${grade} 级方向` : ''
  }

  return ''
}

export function isRecommendedBadge(item: LibraryItem): boolean {
  const badge = pickText(item, 'badge', 'verdict')
  return badge === '值得装' || badge === 'worth'
}

export function badgeDisplayLabel(item: LibraryItem, tab: LibraryTab): string {
  if (tab === 'skills') {
    const badge = pickText(item, 'badge')
    if (badge === '值得装') return '实测推荐'
    if (badge === '看场景备选') return '按需备选'
    return badge
  }
  if (tab === 'ads') {
    if (item.kind === 'photo') {
      const count = item.slides_count || item.media_urls?.slides?.length || 0
      return count > 0 ? `图文 ${count}P` : '图文'
    }
    const dur = formatDuration(item.dur)
    return dur ? `视频 ${dur}` : '视频'
  }
  if (tab === 'playbooks') {
    if (item.fit_tag === 'domestic_direct') return '国内直用'
    if (item.fit_tag === 'cross_channel_method') return '方法论迁移'
    return pickText(item, 'category')
  }
  if (tab === 'directions') {
    const grade = pickText(item, 'grade')
    return grade ? `${grade} 级` : ''
  }
  return ''
}

export function hasSkillCompareImages(item: LibraryItem): boolean {
  return Boolean(item.media_urls?.on_img && item.media_urls?.off_img)
}

export function hasSkillCompareVideos(item: LibraryItem): boolean {
  return Boolean(item.media_urls?.on_clip && item.media_urls?.off_clip)
}

export function hasSkillCompareMedia(item: LibraryItem): boolean {
  return hasSkillCompareImages(item) || hasSkillCompareVideos(item)
}

export function skillLoopVideo(item: LibraryItem): string {
  const media = item.media_urls ?? {}
  return media.loop || media.on_clip || ''
}

export function adPreviewVideo(item: LibraryItem): string {
  const media = item.media_urls ?? {}
  return media.video || ''
}

export function skillPreviewImage(item: LibraryItem, mode: 'on' | 'off' = 'on'): string {
  const media = item.media_urls ?? {}
  if (mode === 'off') {
    return media.off_img || media.thumb || media.on_img || media.preview_images?.[0] || ''
  }
  return media.thumb || media.on_img || media.preview_images?.[0] || media.off_img || ''
}

export function cardPreviewImage(item: LibraryItem, tab: LibraryTab, skillMode: 'on' | 'off' = 'on'): string {
  const media = item.media_urls ?? {}
  if (tab === 'skills') return skillPreviewImage(item, skillMode)
  if (tab === 'ads') return media.thumb || media.slides?.[0] || media.cover || ''
  if (tab === 'aso') return media.thumbs?.[0] || media.shots?.[0] || media.icon || ''
  if (tab === 'playbooks') return media.cover || media.images?.[0] || media.thumb || ''
  return media.cover || media.thumb || ''
}

export function asoShowcaseThumbs(item: LibraryItem, limit = 3): string[] {
  const media = item.media_urls ?? {}
  const list = media.thumbs?.length ? media.thumbs : media.shots ?? []
  return list.filter(Boolean).slice(0, limit)
}

export function styleTierLabel(tier: string): string {
  const map: Record<string, string> = {
    faceless: '不露脸展示',
    light_pov: '轻实拍 POV',
    talking: '真人口播',
  }
  return map[tier] || tier
}

export function buildQuickAIPrompt(item: LibraryItem, tab: LibraryTab): string {
  const title = itemTitle(item)
  if (tab === 'skills') {
    return [
      `我想使用 TTAPI 实测库中的设计 Skill [${item.id}]（${title}）。`,
      '请先通过已登录的 ttapi CLI 执行：',
      `  ttapi library show ${item.id} --json`,
      '读取它的实测结论、仓库地址与安装方式；如果当前环境支持安装 Skill，请执行：',
      `  ttapi library install ${item.id} --host auto`,
      '如果暂不安装，请直接读取其中的 zero_install_prompt 作为本次设计的风格约束，帮我完成接下来的任务：',
    ].join('\n')
  }
  if (tab === 'ads') {
    return [
      `请参考 TTAPI 灵感库中的爆款广告拆解 [${item.id}]（${title}）。`,
      '请先通过已登录的 ttapi CLI 执行：',
      `  ttapi library show ${item.id} --json`,
      '如需本地读图或素材对照，可执行：',
      `  ttapi library fetch ${item.id} --out ./ref`,
      '请读取它的前 3 秒钩子、镜头节奏与转化结构，然后结合我的产品需求改写适用于国内抖音/小红书的分镜口播脚本：',
    ].join('\n')
  }
  if (tab === 'aso') {
    return [
      `请参考 TTAPI 灵感库中的畅销 App 商店页拆解 [${item.id}]（${title}）。`,
      '请先通过已登录的 ttapi CLI 执行：',
      `  ttapi library show ${item.id} --json`,
      '并执行：',
      `  ttapi library fetch ${item.id} --out ./ref`,
      '读取各屏视觉构图与高转化卖点文案结构，然后结合我的产品规划一套商店页/详情页主图方案：',
    ].join('\n')
  }
  return [
    `请参考 TTAPI 灵感库中的实战拆解 [${item.id}]（${title}）。`,
    '请先通过已登录的 ttapi CLI 执行：',
    `  ttapi library show ${item.id} --json`,
    '读取完整中文正文后，结合我当前的国内业务目标给出可执行落地步骤：',
  ].join('\n')
}

import type { LibraryDetail, LibraryItem, LibraryTab } from '@/api/library'
import {
  LIBRARY_HANDOFF_STORAGE_KEY,
  type LibraryWorkbenchHandoff,
} from '@/features/library/handoff'
import {
  badgeDisplayLabel,
  cardPreviewImage,
  itemCategory,
  itemSummary,
  itemTitle,
} from '@/features/library/formatters'
import type { PlaygroundAttachedLibraryItem } from './types'

export interface LibraryTryoutBlueprint {
  attached: PlaygroundAttachedLibraryItem
  systemPrompt: string
  prompt: string
  defaultVars: Record<string, string>
}

const MAX_SYSTEM_CONTEXT_CHARS = 9000

function clip(text: string | undefined | null, maxLen = MAX_SYSTEM_CONTEXT_CHARS): string {
  const trimmed = (text ?? '').trim()
  if (!trimmed) return ''
  return trimmed.length > maxLen ? `${trimmed.slice(0, maxLen)}\n…` : trimmed
}

function buildReferenceBrief(detail: LibraryDetail): string {
  const title = itemTitle(detail.item)
  const summary = itemSummary(detail.item)
  const category = itemCategory(detail.item)
  const parts: string[] = [
    `参考灵感条目：${title}（${detail.handoff.ref_id || detail.item.id}）`,
  ]
  if (category) parts.push(`分类：${category}`)
  if (summary) parts.push(`核心简介：${summary}`)
  if (detail.handoff.zero_install_prompt) {
    parts.push(`--- 技能/零安装执行规范 ---\n${clip(detail.handoff.zero_install_prompt, 5500)}`)
  } else if (detail.handoff.ai_prompt) {
    parts.push(`--- 官方推荐指令 ---\n${clip(detail.handoff.ai_prompt, 3500)}`)
  }
  if (detail.content_markdown) {
    parts.push(`--- 深度拆解要点 ---\n${clip(detail.content_markdown, 5000)}`)
  }
  return clip(parts.join('\n\n'), MAX_SYSTEM_CONTEXT_CHARS)
}

/**
 * Turns a full Inspiration Library detail payload into an immediately runnable
 * Web Studio blueprint (System Prompt + variable-assisted starter prompt).
 */
export function buildLibraryTryoutBlueprint(detail: LibraryDetail): LibraryTryoutBlueprint {
  const title = itemTitle(detail.item)
  const summary = itemSummary(detail.item)
  const badge = badgeDisplayLabel(detail.item, detail.tab)
  const category = itemCategory(detail.item)
  const thumb = cardPreviewImage(detail.item, detail.tab, 'on')
  const brief = buildReferenceBrief(detail)

  const attached: PlaygroundAttachedLibraryItem = {
    id: String(detail.item.id),
    refId: detail.handoff.ref_id || String(detail.item.id),
    tab: detail.tab,
    title,
    summary,
    badge: badge || undefined,
    category: category || undefined,
    thumb: thumb || undefined,
    recommendsSandbox: detail.tab === 'skills',
  }

  if (detail.tab === 'skills') {
    return {
      attached,
      systemPrompt: [
        '你是资深设计系统与前端创意工程师。请严格吸收下方「灵感库设计技能」的视觉语言、版式节奏、配色与交互细节，直接交付一个单文件可运行的 ```html 代码块（纯内联 CSS 与原生 JS，禁止引用任何外部 CDN 或外链字体/图片），方便用户在右侧安全沙箱立即查看与交互体验。',
        brief,
      ].join('\n\n'),
      prompt: `套用「${title}」这套设计技能风格，为「{{产品名称}}」生成一个高完成度的单页界面原型。核心卖点：{{核心卖点}}。请直接输出单个自包含的 HTML 代码块，包含真实可点击的交互状态。`,
      defaultVars: {
        产品名称: 'Nebula Studio',
        核心卖点: '一句话出高转化页面与多模型实时试跑',
      },
    }
  }

  if (detail.tab === 'ads') {
    return {
      attached,
      systemPrompt: [
        '你是资深海外与国内投放创意总监。请充分借鉴下方「爆款广告创意拆解」的前 3 秒黄金钩子、情绪反转、节奏切分与 CTA 结构，按用户的产品信息输出可直接投拍的改写版脚本（先给核心创意钩子与分镜口播，最后附一段结构化 ```json 脚本，方便用户一键送入生图/视频工坊或无限画布 AI 导演）。',
        brief,
      ].join('\n\n'),
      prompt: `借鉴「${title}」的广告创意钩子与节奏结构，为我的产品「{{你的产品}}」（目标用户：{{目标受众}}）改写一条 25 秒爆款短视频投放脚本，包含前 3 秒钩子、中段反转与结尾转化 CTA。`,
      defaultVars: {
        你的产品: 'AI 声纹配音工具',
        目标受众: '短视频博主与跨境独立站卖家',
      },
    }
  }

  if (detail.tab === 'aso') {
    return {
      attached,
      systemPrompt: [
        '你是头部 App Store / Google Play 增长与 ASO 视觉策划专家。请提炼下方「高转化商店页案例」的首屏卖点排序、视觉层次与标题钩子，为用户产品输出一套完整的 5 屏商店页文案规划，并额外附带一个可直观预览的 5 屏概念卡片 ```html 预览稿，方便用户在右侧沙箱直接看版式效果。',
        brief,
      ].join('\n\n'),
      prompt: `参考「${title}」的商店页叙事与转化结构，为我的应用「{{应用名称}}」（核心功能：{{核心卖点}}）定制 5 屏 App Store 截图主副标题文案与每屏视觉构图建议，并在文末输出一个 5 屏概念预览 HTML。`,
      defaultVars: {
        应用名称: 'FocusFlow 专注笔记',
        核心卖点: '3 秒语音转待办 + 番茄钟自动复盘',
      },
    }
  }

  if (detail.tab === 'playbooks') {
    return {
      attached,
      systemPrompt: [
        '你是实战增长顾问与营销操盘手。请严格结合下方「增长打法手册」的方法论、执行步骤与避坑清单，针对用户当前产品与阶段输出一份可落地的 14 天执行方案（含每日动作、关键指标与第一条可直接发布的样板文案）。',
        brief,
      ].join('\n\n'),
      prompt: `结合「${title}」这套增长打法，为我的产品「{{你的产品}}」（当前阶段：{{当前阶段}}）定制一份可立刻执行的 14 天冷启动/增长实操清单，并直接写出第 1 条可发布内容样稿。`,
      defaultVars: {
        你的产品: '面向设计师的 AI 素材效率插件',
        当前阶段: '刚上线，已有 100 名种子用户',
      },
    }
  }

  // directions
  return {
    attached,
    systemPrompt: [
      '你是独立产品战略顾问与商业分析师。请结合下方「高潜力商业方向拆解」的痛点、切入点与变现模型，围绕用户的优势和目标市场，给出差异化定位、MVP 最小功能清单、定价梯度与 7 天验证实验方案。',
      brief,
    ].join('\n\n'),
    prompt: `基于「${title}」这个商业方向，结合我的条件（{{我的优势与资源}}），帮我评估最小可行产品（MVP）切入点、首版 3 个核心功能、推荐定价策略与 7 天低成本验证计划。`,
    defaultVars: {
      我的优势与资源: '熟悉前端开发与小红书/X 内容运营，一人独立开发',
    },
  }
}

/**
 * Fallback blueprint when entering Playground via staged sessionStorage handoff
 * (without waiting for an extra network round-trip).
 */
export function buildBlueprintFromStagedHandoff(
  handoff: LibraryWorkbenchHandoff
): LibraryTryoutBlueprint {
  const stubItem: LibraryItem = {
    id: handoff.ref_id,
    title: handoff.title,
    media_urls: handoff.reference_image_urls[0]
      ? { thumb: handoff.reference_image_urls[0] }
      : undefined,
  }
  return buildLibraryTryoutBlueprint({
    enabled: true,
    tab: handoff.tab,
    item: stubItem,
    handoff: {
      ref_id: handoff.ref_id,
      ai_prompt: handoff.prompt,
      cli_show: '',
      zero_install_prompt: handoff.tab === 'skills' ? handoff.prompt : undefined,
    },
  })
}

export type DownstreamStudioTarget = 'image-studio' | 'video-studio' | 'creative-canvas'

export function downstreamStudioRoute(target: DownstreamStudioTarget): string {
  switch (target) {
    case 'image-studio':
      return '/image-studio'
    case 'video-studio':
      return '/video-studio'
    case 'creative-canvas':
      return '/creative-canvas'
  }
}

/**
 * Hands off a finished Playground assistant reply into Image Studio, Video Studio,
 * or Creative Canvas (AI Director) via the existing studio handoff channel.
 */
export function stagePlaygroundReplyHandoff(payload: {
  title: string
  content: string
  attachedLibrary?: PlaygroundAttachedLibraryItem | null
}): LibraryWorkbenchHandoff {
  const cleanTitle = (payload.title || 'AI 实验室创意定稿').trim().slice(0, 80)
  const handoff: LibraryWorkbenchHandoff = {
    ref_id: payload.attachedLibrary?.refId || `playground:${Date.now().toString(36)}`,
    title: cleanTitle,
    tab: payload.attachedLibrary?.tab ?? 'ads',
    prompt: payload.content.trim().slice(0, 16_000),
    reference_image_urls: payload.attachedLibrary?.thumb
      ? [payload.attachedLibrary.thumb]
      : [],
    created_at: new Date().toISOString(),
  }
  try {
    if (typeof sessionStorage !== 'undefined') {
      sessionStorage.setItem(LIBRARY_HANDOFF_STORAGE_KEY, JSON.stringify(handoff))
    }
  } catch {
    // Ignore restricted storage mode
  }
  return handoff
}

export function libraryTabLabel(tab: LibraryTab): string {
  switch (tab) {
    case 'skills':
      return '设计技能'
    case 'ads':
      return '广告创意'
    case 'aso':
      return 'ASO 商店页'
    case 'playbooks':
      return '增长打法'
    case 'directions':
      return '商业方向'
  }
}

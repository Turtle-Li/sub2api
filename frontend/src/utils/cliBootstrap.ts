export type CLIAgentFocus = 'all' | 'image' | 'video'

export function getCLISkillUrl(origin?: string): string {
  const raw =
    typeof origin === 'string' && origin.trim()
      ? origin.trim()
      : typeof window !== 'undefined' && window.location?.origin
        ? window.location.origin
        : ''
  const normalized = raw.replace(/\/+$/, '')
  return normalized ? `${normalized}/cli/skill.md` : '/cli/skill.md'
}

export function resolveCLIBrandName(siteName?: string): string {
  const trimmed = typeof siteName === 'string' ? siteName.trim() : ''
  if (!trimmed || /sub2/i.test(trimmed)) {
    return 'TTAPI'
  }
  return trimmed
}

export function buildCLIAgentPrompt(
  skillUrl: string,
  options?: { locale?: string; focus?: CLIAgentFocus; siteName?: string }
): string {
  const isEnglish = options?.locale?.toLowerCase().startsWith('en') ?? false
  const focus = options?.focus ?? 'all'
  const cliName = `${resolveCLIBrandName(options?.siteName)} CLI`

  if (isEnglish) {
    if (focus === 'image') {
      return `Read ${skillUrl} and set up the ${cliName} for me (guide me through installing and browser sign-in if needed), then help me generate images and work with canvases.`
    }
    if (focus === 'video') {
      return `Read ${skillUrl} and set up the ${cliName} for me (guide me through installing and browser sign-in if needed), then help me generate videos and work with canvases.`
    }
    return `Read ${skillUrl} and set up the ${cliName} for me (guide me through installing and browser sign-in if needed), then help me create canvases, images, videos, voiceovers, AI BGM, and custom voices.`
  }

  if (focus === 'image') {
    return `请先阅读 ${skillUrl}，按文档帮我接入 ${cliName}（如未安装或未登录请先引导我完成），之后用它帮我生成图片并处理画布与多模态创作。`
  }
  if (focus === 'video') {
    return `请先阅读 ${skillUrl}，按文档帮我接入 ${cliName}（如未安装或未登录请先引导我完成），之后用它帮我生成视频并处理画布与多模态创作。`
  }
  return `请先阅读 ${skillUrl}，按文档帮我接入 ${cliName}（如未安装或未登录请先引导我完成），之后用它帮我创作画布、生图、生视频、AI 配音、AI 配乐（BGM）和声纹克隆。`
}

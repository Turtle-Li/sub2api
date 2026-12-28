import { describe, expect, it, beforeEach } from 'vitest'
import type { LibraryDetail } from '@/api/library'
import { consumeLibraryWorkbenchHandoff } from '@/features/library/handoff'
import { extractTemplateVariables } from '../artifacts'
import {
  buildBlueprintFromStagedHandoff,
  buildLibraryTryoutBlueprint,
  downstreamStudioRoute,
  stagePlaygroundReplyHandoff,
} from '../libraryBridge'
import { buildProtocolRequest } from '../protocols'
import type { PlaygroundCatalogModel } from '../types'

function makeDetail(tab: LibraryDetail['tab']): LibraryDetail {
  return {
    enabled: true,
    tab,
    item: {
      id: `${tab}:demo-1`,
      title: `Demo ${tab}`,
      one: 'Compact one-liner summary',
      cat: 'UI',
      badge: '值得装',
      media_urls: { on_img: 'https://cdn.example.com/on.png' },
    },
    content_markdown: '## 拆解要点\n\n- 清晰节奏\n- 高对比排版',
    handoff: {
      ref_id: `${tab}:demo-1`,
      ai_prompt: 'Use this item as reference.',
      cli_show: 'ttapi library show demo-1',
      zero_install_prompt: 'Apply obsidian dark design tokens.',
    },
  }
}

describe('libraryBridge & managed wallet protocol routing', () => {
  beforeEach(() => {
    sessionStorage.clear()
  })

  it('builds sandbox-enabled blueprint with template variables for skills', () => {
    const bp = buildLibraryTryoutBlueprint(makeDetail('skills'))
    expect(bp.attached.recommendsSandbox).toBe(true)
    expect(bp.attached.thumb).toBe('https://cdn.example.com/on.png')
    expect(bp.systemPrompt).toContain('Apply obsidian dark design tokens.')
    expect(extractTemplateVariables(bp.prompt)).toEqual(['产品名称', '核心卖点'])
    expect(bp.defaultVars['产品名称']).toBeTruthy()
  })

  it('builds tailored blueprints for ads, aso, playbooks, and directions', () => {
    for (const tab of ['ads', 'aso', 'playbooks', 'directions'] as const) {
      const bp = buildLibraryTryoutBlueprint(makeDetail(tab))
      expect(bp.attached.tab).toBe(tab)
      expect(bp.attached.recommendsSandbox).toBe(false)
      expect(bp.systemPrompt).toContain('拆解要点')
      expect(extractTemplateVariables(bp.prompt).length).toBeGreaterThan(0)
    }
  })

  it('stages Playground assistant replies cleanly for downstream studio handoff', () => {
    const staged = stagePlaygroundReplyHandoff({
      title: '爆款广告改写稿',
      content: '【前 3 秒钩子】你还在逐帧手调口型吗？',
      attachedLibrary: {
        id: 'ads:demo-1',
        refId: 'ads:demo-1',
        tab: 'ads',
        title: 'Demo ads',
        summary: 'summary',
        thumb: 'https://cdn.example.com/ad.jpg',
        recommendsSandbox: false,
      },
    })
    expect(downstreamStudioRoute('image-studio')).toBe('/image-studio')
    expect(downstreamStudioRoute('video-studio')).toBe('/video-studio')
    expect(downstreamStudioRoute('creative-canvas')).toBe('/creative-canvas')

    const consumed = consumeLibraryWorkbenchHandoff()
    expect(consumed).not.toBeNull()
    expect(consumed?.ref_id).toBe(staged.ref_id)
    expect(consumed?.prompt).toContain('前 3 秒钩子')
    expect(consumed?.reference_image_urls).toEqual(['https://cdn.example.com/ad.jpg'])

    const fallbackBp = buildBlueprintFromStagedHandoff(consumed!)
    expect(fallbackBp.attached.title).toBe('爆款广告改写稿')
  })

  it('routes managed wallet invocations to keyless /playground/wallet/v1/responses', () => {
    const model: PlaygroundCatalogModel = {
      name: 'gpt-5.4',
      platform: 'openai',
      supported_protocols: ['openai_responses'],
      default_protocol: 'openai_responses',
      capabilities: {
        supports_thinking: true,
        thinking_mode: 'openai_effort',
        allows_temperature: false,
        allows_top_p: false,
        forbid_temp_and_top_p_together: false,
        forbid_sampling_when_thinking: true,
        supports_prompt_cache: true,
        prompt_cache_mode: 'openai_key',
        min_cache_tokens: 1024,
        is_coding_featured: true,
      },
      pricing: null,
      official_pricing: null,
    }

    const built = buildProtocolRequest({
      keyId: 0,
      model,
      protocol: 'openai_responses',
      sessionId: 'sess_wallet_demo',
      turns: [{ role: 'user', content: 'Hello wallet' }],
      params: {
        systemPrompt: 'Be concise',
        temperature: 0.7,
        topP: null,
        maxTokens: 2048,
        thinkingEnabled: true,
        reasoningEffort: 'medium',
        thinkingBudget: 8192,
        promptCachingEnabled: true,
        cacheTTL: '5m',
      },
      managedWallet: true,
    })

    expect(built.path).toBe('/playground/wallet/v1/responses')
    expect(built.body.model).toBe('gpt-5.4')
    expect(built.body.instructions).toBe('Be concise')
    expect(built.body.stream).toBe(true)
  })
})

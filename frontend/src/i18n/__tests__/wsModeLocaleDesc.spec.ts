import { describe, expect, it } from 'vitest'

import enLocale from '../locales/en'
import zhLocale from '../locales/zh'

const en = enLocale.admin
const zh = zhLocale.admin

describe('OpenAI WS mode locale descriptions', () => {
  it('documents the global v2 router requirement for account WS modes', () => {
    expect(zh.accounts.openai.wsModeDesc).toContain('mode_router_v2_enabled=true')
    expect(en.accounts.openai.wsModeDesc).toContain('mode_router_v2_enabled=true')
  })
})

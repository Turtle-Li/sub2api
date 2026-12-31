import { describe, expect, it } from 'vitest'
import { generatePromptShortTitle } from '../promptTitle'

describe('generatePromptShortTitle', () => {
  it('strips leading quality boilerplate and keeps core subject', () => {
    const title = generatePromptShortTitle(
      '顶级电影级质感，暴雨深夜的紫禁红墙长廊里，玄衣皇子撑油纸伞缓步前行。',
    )
    expect(title).toContain('暴雨深夜的紫禁红墙长廊')
    expect(title).not.toContain('顶级电影级质感')
  })

  it('strips storyboard timecode prefixes', () => {
    const title = generatePromptShortTitle(
      '0到6秒：胖橘猫戴着白色厨师帽在复古中式厨房颠勺炒黄金蛋炒饭，锅气腾腾。',
    )
    expect(title).toContain('胖橘猫戴着白色厨师帽')
    expect(title).not.toContain('0到6秒')
  })

  it('truncates english prompts cleanly without mid-word breaks', () => {
    const title = generatePromptShortTitle(
      'Shot 1: A cyberpunk samurai walking through a neon rain alley in Tokyo at midnight, 4k, ultra detailed',
    )
    expect(title).toContain('cyberpunk samurai')
    expect(title.toLowerCase()).not.toContain('4k')
    expect(title.length).toBeLessThanOrEqual(40)
  })

  it('returns empty string for empty or whitespace prompts', () => {
    expect(generatePromptShortTitle('   \n\t ')).toBe('')
    expect(generatePromptShortTitle(undefined)).toBe('')
  })
})

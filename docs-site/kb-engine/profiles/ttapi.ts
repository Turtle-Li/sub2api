import type { KBProjectProfile } from '../types'

/**
 * TTAPI 知识库项目配置（多知识库复用时，每个新项目只需通过 createKnowledgeBaseProfile 新增一份独立 Profile）
 */
export const TTAPI_KB_PROFILE: KBProjectProfile = {
  kbId: 'ttapi',
  brandName: 'TTAPI',
  docsOrigin: 'https://docs.ttapi.cloud',
  humanSupportContact: 'Turtle_Li',
  humanSupportGuidePath: '/faq/support',
  enableLiveContext: true,
  synonyms: {
    ccs: ['cc switch', 'ccswitch', '一键导入', '导入到 ccs'],
    'cc switch': ['ccs', 'ccswitch', '一键导入'],
    即梦: ['seedance', 'seedream', 'seedance-2.5', 'seedance-2.0'],
    seedance: ['即梦', '首尾帧', '参考图', '视频'],
    可灵: ['kling', 'kling-4.5', 'kling-4.5-ref'],
    kling: ['可灵', 'kling-4.5'],
    查余额: ['key-usage', '剩余额度', '余额', '使用记录'],
    没出图: ['失败', '退款', '预冻结', 'archiving'],
    卡单: ['delivery_delayed', 'archiving', '超时', '自动退款', 'poll_only'],
    不退钱: ['退款', '自动退款', '预冻结', 'hold'],
    赠金: ['bonus_balance', '永久余额', 'permanent_balance', '余额不足'],
    永久余额: ['permanent_balance', '赠金', '余额不足'],
    声音: ['tts', '配音', '声纹', '声纹克隆', '音色'],
    配音: ['tts', '千问', 'gemini', '字符计费', '声纹'],
    配乐: ['bgm', '纯音乐', '备胎池', '防冲突', 'ducking'],
    画布: ['creative canvas', '无限画布', 'ai 导演', '成片导出', 'storyboard'],
    压缩: ['compact', 'compact_not_supported', '长上下文'],
    限流: ['429', '并发', '并发池', '速率限制'],
    认证失败: ['401', 'api key', '密钥无效'],
    无权限: ['403', '分组', '余额', '订阅', 'claude_code_only'],
    太大: ['413', '128 mib', '请求体过大'],
    挂了: ['status', '模型状态', '502', '503', '标黄', '标红'],
    状态页: ['status', '模型状态', '绿灯', '黄灯', '红灯', '健康'],
    返佣: ['affiliate', '推广', '邀请码', '冻结额度'],
    团队: ['team', '钱包路由', 'team_then_personal', '席位', '50 并发', 'tm-'],
    命令行: ['cli', 'ttapi', 'device flow', '设备码', 'install.sh', 'install.ps1'],
    agent: ['skill', 'ttapi-creative', 'claude code', 'codex', 'cursor', 'mcp'],
    省钱: ['prompt caching', '缓存', '5m', '1h', '选型', '性价比'],
    选模型: ['选型', '推荐', '对比', '模型广场'],
  },
  liveIntents: {
    pricing: /(多少钱|价格|售价|单价|费用|计费|倍率|有哪些模型|支持哪些模型|模型列表|每秒多少|每张多少|每百万)/i,
    status: /(挂了|崩了|能用吗|可用吗|服务状态|渠道状态|模型状态|状态页|黄灯|红灯|波动|标黄|标红|502|503|连不上)/i,
    cli: /(cli.*版本|最新版.*cli|ttapi.*版本|怎么安装.*cli|升级.*cli)/i,
  },
  guardrails: {
    strictOffTopicGuard: true,
    domainAnchorPattern:
      /(ttapi|sub2|sub2api|cc\s*switch|ccswitch|ccs|codex|claude|openai|gemini|cherry\s*studio|cursor|cline|roo\s*code|opencode|dify|mcp|playground|seedance|seedream|即梦|可灵|kling|muse|万相|wanx|tts|bgm|声纹|画布|canvas|ai\s*导演|api\s*key|api|密钥|key|token|分组|倍率|永久余额|余额|赠金|订阅|充值|兑换码|商城|订单|发票|退款|冻结|archiving|delivery_delayed|团队|并发|钱包|返佣|邀请码|affiliate|会员|藏卡|签到|模型广场|状态页|标黄|标红|compact|401|403|404|409|413|429|502|503|cli|ttai|device\s*flow|key-usage|人工客服|客服微信|turtle_li|批量生图|batches|缓存|cache|reasoning_effort|思考|流式|报错|错误码|连不上|用不了|扣费|多少钱|价格|模型|生图|画图|出图|生视频|视频生成|首尾帧|参考图|提示词|prompt|配音|工作台|控制台|客户端|账号|登录|注册|密码|额度|账单)/i,
    scopeSummary: '本平台的接入配置、模型计费、创意工作台、CLI、团队与故障排查问题',
    greetingBullets: [
      '客户端接入（CC Switch / Codex / Claude Code / Cursor / MCP）',
      '模型选型、实时价格、创意工作台与 TTAPI CLI 使用',
      '余额/赠金、团队钱包、401/403/429 报错与自动退款',
    ],
    freeChatRedirectUrl: 'https://ttapi.cloud/playground',
    freeChatRedirectLabel: 'TTAPI 控制台 Playground',
    allowedOrigins: [
      'https://docs.ttapi.cloud',
      'https://ttapi.cloud',
      'https://www.turtleligpt.com',
    ],
  },
}

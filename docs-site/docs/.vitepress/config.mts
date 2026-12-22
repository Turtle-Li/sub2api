import { defineConfig } from 'vitepress'

export default defineConfig({
  lang: 'zh-CN',
  title: 'TTAPI 文档中心',
  titleTemplate: ':title · TTAPI 文档中心',
  description: 'TTAPI 官方文档中心：快速接入、模型能力与计费、创意工作台（生图/生视频/无限画布）、TTAPI CLI、团队钱包与常见问题。',
  cleanUrls: true,
  lastUpdated: true,
  appearance: 'dark',

  head: [
    ['link', { rel: 'icon', href: '/media/brand-mark.svg', type: 'image/svg+xml' }],
    ['meta', { name: 'theme-color', content: '#0b0e14' }],
    ['meta', { property: 'og:type', content: 'website' }],
    ['meta', { property: 'og:site_name', content: 'TTAPI 文档中心' }],
    ['meta', { property: 'og:title', content: 'TTAPI 文档中心 · 指南、模型、创意工作台与 CLI' }],
    ['meta', { property: 'og:description', content: '一站式查阅 TTAPI 模型与计费、CC Switch/API/MCP 接入、生图生视频与无限画布创作、TTAPI CLI 及故障排查。' }],
  ],

  sitemap: {
    hostname: 'https://docs.ttapi.cloud',
  },

  markdown: {
    lineNumbers: false,
    image: {
      lazyLoading: true,
    },
    container: {
      tipLabel: '提示',
      warningLabel: '注意',
      dangerLabel: '红线与警告',
      infoLabel: '说明',
      detailsLabel: '展开详情',
    },
  },

  themeConfig: {
    siteTitle: 'TTAPI Docs',
    logo: '/media/brand-mark.svg',

    nav: [
      { text: '快速开始', link: '/guide/quickstart', activeMatch: '^/guide/' },
      { text: '客户端与 API', link: '/integrations/cc-switch', activeMatch: '^/integrations/' },
      { text: '模型与计费', link: '/models/overview', activeMatch: '^/models/' },
      { text: '创意工作台', link: '/studio/creative-canvas', activeMatch: '^/studio/' },
      { text: 'TTAPI CLI', link: '/cli/', activeMatch: '^/cli/' },
      { text: '团队与账户', link: '/account/teams', activeMatch: '^/account/' },
      { text: '常见问题', link: '/faq/', activeMatch: '^/faq/' },
      {
        text: '线上服务',
        items: [
          { text: '模型广场（实时价格）', link: 'https://ttapi.cloud/model-plaza' },
          { text: '模型服务状态', link: 'https://ttapi.cloud/status' },
          { text: '进入控制台', link: 'https://ttapi.cloud/dashboard' },
        ],
      },
    ],

    sidebar: {
      '/guide/': [
        {
          text: '快速开始',
          items: [
            { text: '平台能力总览', link: '/guide/' },
            { text: '3 分钟快速接入', link: '/guide/quickstart' },
            { text: '核心概念：分组、余额与订阅', link: '/guide/concepts' },
            { text: '模型广场与服务状态页指南', link: '/guide/status-and-plaza' },
            { text: '密钥安全与使用边界', link: '/guide/security' },
            { text: '平台重要能力更新日志', link: '/guide/changelog' },
          ],
        },
        {
          text: '下一步推荐',
          items: [
            { text: 'CC Switch 一键导入', link: '/integrations/cc-switch' },
            { text: 'Codex 基础设置与思考等级', link: '/integrations/codex-basic-settings' },
            { text: 'Claude 安装与桌面端配置', link: '/integrations/claude-install-and-setup' },
            { text: '全场景模型选型矩阵', link: '/models/selection-guide' },
            { text: '体验创意工作台与短片配方', link: '/studio/workflow-recipes' },
            { text: '安装 TTAPI CLI 与 Agent Skill', link: '/cli/' },
          ],
        },
      ],

      '/integrations/': [
        {
          text: '客户端与生态接入',
          items: [
            { text: 'CC Switch 一键导入', link: '/integrations/cc-switch' },
            { text: 'Codex 基础设置与思考等级', link: '/integrations/codex-basic-settings' },
            { text: 'Claude 安装与桌面端配置', link: '/integrations/claude-install-and-setup' },
            { text: '主流编程客户端配置', link: '/integrations/coding-clients' },
            { text: 'Cursor / Cline / OpenCode / 工作流', link: '/integrations/third-party-tools' },
            { text: '在线 Playground 对话调试台', link: '/integrations/playground' },
            { text: 'MCP 协议接入（OAuth 2.1）', link: '/integrations/mcp' },
          ],
        },
        {
          text: 'API 协议与高阶实战',
          items: [
            { text: '标准 API 协议与代码示例', link: '/integrations/api-quickstart' },
            { text: '高阶实践：缓存、推理与批量生图', link: '/integrations/advanced-api' },
          ],
        },
      ],

      '/models/': [
        {
          text: '模型手册与计费',
          items: [
            { text: '模型能力总览与实时目录', link: '/models/overview' },
            { text: '全场景模型选型决策矩阵', link: '/models/selection-guide' },
            { text: '对话与编程模型', link: '/models/chat' },
            { text: '图像生成模型', link: '/models/image' },
            { text: '视频生成模型', link: '/models/video' },
            { text: '配音 TTS、声纹与 AI BGM', link: '/models/audio' },
            { text: '计费、冻结与自动退款机制', link: '/models/billing' },
          ],
        },
      ],

      '/studio/': [
        {
          text: '创意工作台指南',
          items: [
            { text: 'Image Studio · 图像创作', link: '/studio/image-studio' },
            { text: 'Video Studio · 视频创作', link: '/studio/video-studio' },
            { text: '数字人口播与对口型指南', link: '/studio/digital-human' },
            { text: '无限画布 · AI 导演与一键成片', link: '/studio/creative-canvas' },
            { text: '三大端到端短片实战配方', link: '/studio/workflow-recipes' },
            { text: '视觉 Prompt 与分镜实战手册', link: '/studio/prompt-playbook' },
          ],
        },
      ],

      '/cli/': [
        {
          text: 'TTAPI CLI 与 Agent 自动化',
          items: [
            { text: 'CLI 简介与一键安装', link: '/cli/' },
            { text: '授权登录与 Agent Skill 托管', link: '/cli/auth-and-skill' },
            { text: 'AI Agent 自动化编排实战', link: '/cli/agent-workflows' },
            { text: '核心命令全集与编排模板', link: '/cli/commands' },
            { text: '诊断排障与资金安全红线', link: '/cli/troubleshooting' },
          ],
        },
      ],

      '/account/': [
        {
          text: '团队与账户管理',
          items: [
            { text: '团队工作区与席位订阅', link: '/account/teams' },
            { text: '统一 API Key 钱包路由与并发', link: '/account/wallet-routing' },
            { text: '账号安全、绑定与独立 Key 查用量', link: '/account/profile-and-security' },
            { text: '充值、兑换码、商城与发票', link: '/account/orders-and-shop' },
            { text: '会员体系、积分藏卡与推广返佣', link: '/account/membership-and-rewards' },
          ],
        },
      ],

      '/faq/': [
        {
          text: '常见问题与排障',
          items: [
            { text: '高频问题速查总览', link: '/faq/' },
            { text: '模型维护、临时下线与波动应对', link: '/faq/service-incidents-and-daily-issues' },
            { text: '对话与编程工具日常问题', link: '/faq/coding-and-chat-daily' },
            { text: '生图、视频、配音与画布问题', link: '/faq/creative-studio-daily' },
            { text: '账号安全、扣费与团队问题', link: '/faq/account-security-and-billing-daily' },
            { text: 'HTTP 错误码与 Compact 排障', link: '/faq/error-codes' },
            { text: '客户端接入、网络与环境 FAQ', link: '/faq/client-and-network' },
            { text: '多模态生成、归档与退款 FAQ', link: '/faq/media-and-billing' },
            { text: '账户余额、团队与返佣 FAQ', link: '/faq/account-and-team' },
            { text: '联系人工客服与排障模板', link: '/faq/support' },
          ],
        },
      ],
    },

    outline: {
      level: [2, 3],
      label: '本页目录',
    },

    docFooter: {
      prev: '上一篇',
      next: '下一篇',
    },

    lastUpdated: {
      text: '最近更新',
      formatOptions: {
        dateStyle: 'medium',
      },
    },

    darkModeSwitchLabel: '外观主题',
    lightModeSwitchTitle: '切换到浅色模式',
    darkModeSwitchTitle: '切换到深色模式',
    sidebarMenuLabel: '文档目录',
    returnToTopLabel: '回到顶部',
    langMenuLabel: '语言',

    search: {
      provider: 'local',
      options: {
        detailedView: true,
        translations: {
          button: {
            buttonText: '搜索文档、模型、报错码…',
            buttonAriaLabel: '搜索文档',
          },
          modal: {
            displayDetails: '显示详细摘要',
            resetButtonTitle: '清空搜索词',
            backButtonTitle: '关闭搜索',
            noResultsText: '未找到匹配内容，换个关键词或错误码试试',
            footer: {
              selectText: '打开',
              selectKeyAriaLabel: '回车确认',
              navigateText: '切换',
              navigateUpKeyAriaLabel: '上一条',
              navigateDownKeyAriaLabel: '下一条',
              closeText: '关闭',
              closeKeyAriaLabel: 'ESC 关闭',
            },
          },
        },
      },
    },

    footer: {
      message: 'TTAPI 官方文档中心',
      copyright: '模型可用性与实时售价以 <a href="https://ttapi.cloud/model-plaza" target="_blank" rel="noopener">模型广场</a> 当前展示为准',
    },
  },
})

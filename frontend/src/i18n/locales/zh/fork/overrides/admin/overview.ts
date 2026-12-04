export default {
  dashboard: {
    actualSpending: "实际消费",
    batchImage: "生图工作台",
    batchImageDesc: "图片创作、批量生成与连续改图",
  },
  groups: {
    imagePricing: {
      description: "配置图片生成能力和 USD 源价格，留空则使用默认价格",
      batchOpenAIHint: "OpenAI/Image 批量生图按单张图片价格全额结算，不使用 Gemini 批量折扣；这里只控制是否允许批量生图。",
      batchPlatformOnlyHint: "批量生图当前仅支持 Gemini 与 OpenAI/Image 分组。",
    },
    videoPricing: {
      description: "配置 Grok 视频生成的 USD 源每秒单价，留空则使用默认每秒价（grok-imagine-video：480p $0.05/s、720p $0.07/s；video-1.5：480p $0.08/s、720p $0.14/s、1080p $0.25/s）",
    },
    explicitPricing: {
      description: "分组级 web_search（每千次）与 Voice realtime / TTS / STT 的 USD 源价格。留空表示未配置。",
      searchPricePer1k: "搜索每千次价格（USD 源）",
    },
    voicePricing: {
      description: "分组级 Voice realtime / TTS / STT 的 USD 源价格。留空表示未配置。",
      audioRealtimePerMin: "Realtime 每分钟价格（USD 源）",
      audioTtsPerMillionChars: "TTS 每百万字符价格（USD 源）",
      audioSttPerHour: "STT 每小时价格（USD 源）",
    },
    webSearchPricing: {
      pricePerCall: "搜索单次价格（USD 源/次）",
    },
    modelAllowlist: {
      hint: "候选模型来自本分组绑定的账号。开启白名单后，未选中的模型不会展示，请求也会返回 404。可手工添加模型 ID 或含 * 的规则。",
      claudeHint: " Claude Code 的标题、摘要和 count_tokens 也受白名单限制，请保留所需的 Haiku 模型。",
      emptyCreate: "新分组尚未绑定账号。可先手工添加，或保存并绑定账号后再选择。",
      notInAccountCatalog: "未列入当前账号目录",
      selectAccountModels: "仅选账号模型",
      loadFailed: "读取账号模型失败，已配置的条目保持不变。",
      customPlaceholder: "输入模型 ID 或通配规则",
    },
  },
}

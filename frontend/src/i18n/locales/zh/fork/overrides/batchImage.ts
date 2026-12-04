export default {
  batchImage: {
    status: {
      submitting: "正在提交上游",
    },
    itemStatus: {
      pending: "等待生成",
      resultAvailable: "结果可读取",
    },
    actions: {
      copyApiGuide: "复制接口说明",
    },
    itemResult: {
      resultAvailable: "结果已在私有 COS，点击后本地读取预览",
      emptyImageOutput: "上游返回了结果，但这条没有图片内容。通常是单条生成失败或被安全策略拦截。",
      safetyBlocked: "未生成：上游内容安全策略拒绝了这条提示词或参考图组合。请修改提示词或参考图后重试。",
    },
    create: {
      selectKeyPlaceholder: "请选择批量生图 API Key",
      noKeysHint: "当前没有可用于批量生图的 API Key。请先创建并绑定已开启批量生图的 Gemini 或 OpenAI/Image 分组。",
      imageSizeHint: "1K 直接交付；2K/4K 会在 1K 源图生成后进入公共超分流程，并按所选档位计费。",
    },
    guide: {
      step1: "1. 选择已开启批量生图的 Gemini 或 OpenAI/Image API Key，模型列表会按该 Key 所属分组可用模型展示。",
      step3: "3. 提交后任务会先排队，明细会展示已提交的 Prompt；图片预览默认不加载，点击后由浏览器从私有 COS 流式查找该图并缓存压缩缩略图。",
      step4: "4. 完成后可以下载 ZIP，ZIP 由浏览器本地生成，图片正文不经过中转服务器；部分失败时可以只重试失败项。",
      apiTitle: "图片接口调用方式",
      apiDesc: "按使用场景选择同步、异步任务或批量任务。下面的示例只使用中转服务地址和你的 API Key。",
    },
    messages: {
      selectApiKey: "请选择可用的批量生图 API Key",
      copiedApiGuide: "已复制图片接口说明",
      noCompatibleAccount: "当前密钥所属分组没有可用的批量生图上游账号。请联系管理员检查分组是否绑定了对应平台的可调度账号，以及账号是否支持所选模型。",
      invalidItems: "Prompt 列表格式不正确，请检查是否为空、是否超过数量限制，以及图片尺寸或宽高比是否受支持。",
      tooManyReferenceImages: "参考图数量超过当前模型限制：Gemini 每条最多 3 或 14 张，gpt-image-* 每条最多 16 张内联参考图，整组最多 1000 张。",
      referenceImagesTooLarge: "参考图总量过大。inline 参考图整组最多 128MB；请复用 shared_reference_images 或拆分任务。Gemini 可按服务能力使用 gs://，gpt-image-* 只接受 inline 数据。",
      tooManyOutputImages: "预计生成张数超过限制：每条最多 4 张，当前分辨率整组最多 {max} 张。",
      archiveClientFailed: "浏览器无法安全读取或解析私有 COS 结果。请检查 COS 跨域配置、短时签名或结果文件完整性。",
    },
  },
}

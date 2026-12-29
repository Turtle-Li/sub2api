export default {
  batchImageGuide: {
    title: '图片批量生成',
    description: '一次提交多条提示词，任务完成后可统一下载图片结果'
  },
  // Home Page
  home: {
    viewOnGithub: '在 GitHub 上查看',
    viewDocs: '查看文档',
    docs: '文档',
    switchToLight: '切换到浅色模式',
    switchToDark: '切换到深色模式',
    dashboard: '控制台',
    login: '登录',
    getStarted: '立即开始',
    goToDashboard: '进入控制台',
    // 新增：面向用户的价值主张
    heroSubtitle: '一个密钥，畅用多个 AI 模型',
    heroDescription: '无需管理多个订阅账号，一站式接入 Claude、GPT、Gemini 等主流 AI 服务',
    tags: {
      subscriptionToApi: '订阅转 API',
      stickySession: '会话保持',
      realtimeBilling: '按量计费'
    },
    // 用户痛点区块
    painPoints: {
      title: '你是否也遇到这些问题？',
      items: {
        expensive: {
          title: '订阅费用高',
          desc: '每个 AI 服务都要单独订阅，每月支出越来越多'
        },
        complex: {
          title: '多账号难管理',
          desc: '不同平台的账号、密钥分散各处，管理起来很麻烦'
        },
        unstable: {
          title: '服务不稳定',
          desc: '单一账号容易触发限制，影响正常使用'
        },
        noControl: {
          title: '用量无法控制',
          desc: '不知道钱花在哪了，也无法限制团队成员的使用'
        }
      }
    },
    // 解决方案区块
    solutions: {
      title: '我们帮你解决',
      subtitle: '简单三步，开始省心使用 AI'
    },
    features: {
      unifiedGateway: '一键接入',
      unifiedGatewayDesc: '获取一个 API 密钥，即可调用所有已接入的 AI 模型，无需分别申请。',
      multiAccount: '稳定可靠',
      multiAccountDesc: '智能调度多个上游账号，自动切换和负载均衡，告别频繁报错。',
      balanceQuota: '用多少付多少',
      balanceQuotaDesc: '按实际使用量计费，支持设置配额上限，团队用量一目了然。'
    },
    // 优势对比
    comparison: {
      title: '为什么选择我们？',
      headers: {
        feature: '对比项',
        official: '官方订阅',
        us: '本平台'
      },
      items: {
        pricing: {
          feature: '付费方式',
          official: '固定月费，用不完也付',
          us: '按量付费，用多少付多少'
        },
        models: {
          feature: '模型选择',
          official: '单一服务商',
          us: '多模型随意切换'
        },
        management: {
          feature: '账号管理',
          official: '每个服务单独管理',
          us: '统一密钥，一站管理'
        },
        stability: {
          feature: '服务稳定性',
          official: '单账号易触发限制',
          us: '多账号池，自动切换'
        },
        control: {
          feature: '用量控制',
          official: '无法限制',
          us: '可设配额、查明细'
        }
      }
    },
    providers: {
      title: '已支持的 AI 模型',
      description: '一个 API，多种选择',
      supported: '已支持',
      soon: '即将推出',
      claude: 'Claude',
      gemini: 'Gemini',
      antigravity: 'Antigravity',
      more: '更多'
    },
    // CTA 区块
    cta: {
      title: '准备好开始了吗？',
      description: '注册即可获得免费试用额度，体验一站式 AI 服务',
      button: '免费注册'
    },
    footer: {
      allRightsReserved: '保留所有权利。'
    },
    ttai: {
      nav: {
        pipeline: '全流程',
        models: '模型系列',
        cases: '作品案例',
        gallery: '画廊',
        library: '灵感实测库',
        cli: 'AI CLI',
        team: '团队协作',
        keyUsage: 'Key 用量查询',
        toggleUiNext: '体验新版',
        toggleUiClassic: '切回旧版'
      },
      pipeline: {
        eyebrow: 'END-TO-END WORKFLOW · 全流程打通',
        title: '不止接口聚合，是一条完整打通的 AI 制片管线',
        desc: '从爆款拆解、角色定妆、多模型生图出片到音色配乐与自动化漫剧，节点间数据直通。',
        trackAria: '切换全流程制片阶段',
        evolving: '演进中',
        upcomingNote: '全自动漫剧流水线测试演进中',
        s1: {
          short: '爆款拆解',
          title: '导入参考短片，秒级拆解逐镜脚本与钩子',
          tagline: '自动提炼开场 3 秒结构、镜头景别与运镜提示词，一键送入无限画布或 CLI 复刻。',
          chain: '参考原片 → 逐镜拆解 → 可编辑分镜脚本',
          cta: '进入爆款拆解'
        },
        s2: {
          short: '画布 & 定妆',
          title: '无限画布多节点编排，锁定角色三视图与画风',
          tagline: 'GPT Image、Gemini Image 与 Seedream 同台出图，角色卡跨镜头保持外貌与服装一致。',
          chain: '分镜脚本 → 角色定妆图 → 一致性首尾帧',
          cta: '打开无限画布'
        },
        s3: {
          short: '影视视频',
          title: '多引擎影视视频协同，480p 试片到 4K 正片直出',
          tagline: 'Seedance 2.6、可灵 4.5 与通义万相 3.0 按需调度，精准绑定首尾帧与物理运镜。',
          chain: '定妆关键帧 → 动态视频渲染 → 1080p/4K 成片',
          cta: '进入视频工坊'
        },
        s4: {
          short: '数字人 & 声乐',
          title: '五档数字人精准对口型，配齐克隆音色与原创 BGM',
          tagline: '¥0.50 复刻专属声线、5–180 秒棚拍级口播直出，再由 Suno V6.1 一键配原创配乐。',
          chain: '克隆音色 → TTS 念白 → 数字人 + Suno BGM',
          cta: '进入数字人工坊'
        },
        s5: {
          short: '漫剧 & CLI',
          title: '全自动 AI 漫剧流水线 & TTAPI CLI 批量渲染',
          tagline: '角色卡与固定声纹驱动整集漫剧全自动生产（内测演进中），并已开放 CLI 脚本批产。',
          chain: '剧本 → 角色锁定 → 多镜成片 → 全自动混音导出',
          cta: '查看角色与资产库'
        }
      },
      seriesGallery: {
        eyebrow: 'MODEL SERIES · 旗舰模型系列',
        title: '旗舰模型系列与实时定价',
        desc: '点击任意系列卡片进入独立详情页，实时试算 480p–4K / 1K–4K 单价并一键复制模型 ID。',
        filterAria: '按模态筛选模型系列',
        tabs: {
          featured: '精选旗舰',
          video: '影视视频',
          digitalHuman: '数字人',
          image: '多模型生图',
          chat: '大语言模型',
          audio: '声音与配乐'
        }
      },
      cases: {
        eyebrow: 'SHOWREEL CASES · 全流程作品展映',
        title: '用真实流动的画面说话，持续扩充全流程案例',
        desc: '每个成片都标明背后打通的模型链条，点击模型标签直达该系列详情页。',
        upcomingPill: '漫剧全自动化 · 即将上线',
        trySimilar: '创作同款',
        comic: {
          cat: 'AI 全自动漫剧演示',
          title: '《雨夜剑客》剧场版质感连续分镜'
        },
        presenter: {
          cat: '棚拍数字人口播',
          title: '蓝调建筑片场 · 创意总监口播正片'
        },
        auto: {
          cat: '汽车商业大片',
          title: '天空之镜盐湖 · 4K 概念超跑 TVC'
        },
        luxury: {
          cat: '高定奢品微距',
          title: '琥珀香水瓶 · 黄金焦散水波光影'
        },
        arch: {
          cat: '文旅建筑短片',
          title: '地中海暖石回廊 · 镜面水池运镜'
        },
        product: {
          cat: '工业产品广告',
          title: '拉丝钛金属耳机 · 逆光玻璃中庭'
        }
      },
      caseLibrary: {
        eyebrow: 'GALLERY · 精选作品画廊',
        title: '真实生成案例',
        desc: '覆盖 AI 漫剧、真人短剧、商业电商与自媒体创意，均由平台模型原生直出并附带音轨，点击任意作品即可播放并复刻同款脚本。',
        filterAria: '按题材筛选首页真实生成案例',
        tabs: {
          all: '全部',
          story: '漫剧 · 短剧',
          commerce: '商业 · 电商',
          social: '自媒体'
        },
        enterGallery: '进入画廊，探索更多',
        previewing: '预览中',
        closeModal: '关闭案例预览',
        specResolution: '分辨率',
        specAudio: '原生音轨',
        specAudioYes: '含原声',
        specSize: '体积',
        promptLabel: '完整时间轴分镜脚本',
        copyPrompt: '复制脚本',
        copied: '已复制',
        tryInStudio: '前往工坊制作同款',
        prevCase: '上一个',
        nextCase: '下一个',
        videoUnavailableTitle: '视频暂时无法加载',
        videoUnavailableDesc: '当前网络加载受阻，可点击下方重试，或直接复制完整分镜脚本前往工坊复刻。',
        retryVideo: '重新加载视频'
      },
      library: {
        eyebrow: 'INSPIRATION LIBRARY',
        title: '实测设计 Skill 与爆款案例库',
        desc: '60fps ON/OFF 设计 Skill 实测、爆款短视频原片与商店页拆解，看中即刻复刻。',
        ctaAuthed: '浏览全部',
        ctaGuest: '浏览全部',
        statSkills: '实测设计 Skill',
        statSkillsSub: '动态 ON/OFF 实测对比',
        statAds: '爆款广告原片',
        statAdsSub: '抖音 / TikTok / Meta 拆解',
        statAso: '商店页 ASO',
        statAsoSub: '高清商店截屏拆解',
        statGuides: '增长实战指南',
        statGuidesSub: '选品、投放与视觉手册'
      },
      hero: {
        kicker: 'TTAPI · END-TO-END AI STUDIO',
        ambientReelTag: 'LIVE SHOWREEL · 全模态电影展映',
        reelSwitcherLabel: '切换实时片源',
        backToShowreel: '返回综合展映',
        titleLine1: '从剧本到成片，',
        titleLine2: '全流程 AI 影像引擎',
        subtitle: '打通大模型、多模型生图、Seedance 影视视频、五档数字人与音色配乐——同一套余额，网页直出与 /v1 网关无缝协同。',
        primaryCta: '立即开始创作',
        modelsCta: '探索模型系列',
        rateVideo: 'Seedance 2.6 · ¥0.18/s 起',
        rateCanvas: '全自动漫剧 · 角色卡驱动',
        rateImage: '五档数字人 · ¥0.12/s 起',
        rateCli: 'GPT / DeepSeek · 0.2× 起',
        cliCta: '接入 AI CLI',
        secondaryCta: '浏览模型广场',
        statusCta: '实时节点状态',
        dockAria: '切换精选视频案例',
        filmstripAria: '切换核心场景预览',
        showcaseBadge: 'Seedance 2.6 · 实测案例',
        caseProductTitle: '概念超跑盐湖广告',
        caseProductSub: 'Seedance 2.6 · 4K 镜面流体运镜',
        caseCinemaTitle: '雨夜未来都市漫剧',
        caseCinemaSub: 'AI 漫剧 · 剧本到连续分镜自动演进',
        caseLuxuryTitle: '蓝调片场数字人口播',
        caseLuxurySub: '五档数字人 · 原生 1080p 自然手势',
        caseAutoTitle: '奢品微距与 CLI 批产',
        caseAutoSub: 'TTAPI CLI · 一句指令自动化成片'
      },
      scenes: {
        cli: {
          tab: 'CLI 批产',
          title: 'TTAPI CLI 全聚合工作台',
          subtitle: '直读本机素材 · 实时报价 · 批量成片',
          prompt: '「发给 Claude Code / Codex / Cursor：用 TTAPI CLI 读取本机素材，先报 Seedance 2.6 与配音实时价格，确认后生成 3 镜短片并导出 MP4」',
          hint: '浏览器或 Linux 短码一次授权，零静态 API Key，支持个人与团队公账结算，随时一键撤销',
          cta: '配置 AI CLI'
        },
        canvas: {
          tab: 'AI 漫剧',
          title: '无限创意画布与全自动漫剧',
          subtitle: '剧本分镜到角色一致成片',
          prompt: '「新海诚光影与赛博雨夜未来都市，银发剑客立于雨湿天台远眺金色云海，电影缓推环绕运镜」',
          hint: '节点式编排串联角色定妆、多镜动态与配乐，漫剧全自动化流水线持续演进中',
          cta: '打开无限画布'
        },
        video: {
          tab: '影视视频',
          title: '影视级视频工作台',
          subtitle: 'Seedance 2.6 · 可灵 4.5 · 万相 3.0',
          prompt: '「镜面盐湖暮色霞光，银灰概念超跑贴水疾驰，电影宽银幕低机位跟拍」',
          hint: '按 480p / 720p / 1080p / 4K 透明按秒实付，首尾帧精准锁定',
          cta: '进入视频工坊'
        },
        image: {
          tab: '高定数字人',
          title: '五档棚拍级数字人口播',
          subtitle: '5–180 秒精准对口型与自然手势',
          prompt: '「蓝调混凝土电影片场，暖色主光勾勒轮廓，自然口播与细腻手势表达」',
          hint: 'Echo 至 Aria 五档覆盖原片无损换嘴到原生 1080p 单图直出',
          cta: '进入数字人工坊'
        },
        audio: {
          tab: '配音与配乐',
          title: '声纹克隆与独享 AI 配乐',
          subtitle: '逐镜合成旁白与团队音色库共享',
          prompt: '「复刻品牌旁白声纹，为 3 段广告词分别合成中文配音，再配一首极简电影感纯音乐 BGM」',
          hint: '内置 Qwen 3.1 TTS、Gemini TTS 与 Suno AI 配乐，个人与团队可共享自定义声纹配额',
          cta: '体验视听编排'
        }
      },
      studios: {
        eyebrow: '全聚合网页工坊',
        title: '网页即工坊 全模态无缝衔接',
        desc: '告别在多个订阅站之间反复搬运素材。登录 TTAPI 即可在网页打开专业工坊，并与 API / CLI 共用同一余额与配额体系。',
        exploreAll: '查看全部模型与倍率',
        canvas: {
          badge: '旗舰工作流 · AI 导演',
          title: '无限创意画布与云端剪辑导出',
          desc: '在一个节点画布里串联剧本拆解、多模型生图、镜头视频、声纹旁白与 AI BGM，直接对齐高潮点渲染并下载成片。',
          cta: '立即打开画布',
          step1: '01 剧本分镜',
          step2: '02 图像定妆',
          step3: '03 视频镜头',
          step4: '04 声纹配音',
          step5: '05 AI 配乐',
          step6: '06 云端 MP4'
        },
        video: {
          title: 'AI 视频与数字人工作台',
          desc: '聚合 Seedance 2.6、Kling 4.5、MiniMax H3、Muse Video 2 与五款数字人口播模型，覆盖文生视频、首尾帧运镜与 5–180s 精准对口型。'
        },
        image: {
          title: '多模型生图与超分',
          desc: '覆盖中文海报排版、多渠道对比出图、连续改图与批量生图任务，兼顾画面质感与成本效率。'
        },
        audio: {
          title: 'AI 配音、声纹与配乐',
          desc: '按字符实时透明报价，支持本机音频复刻专属声纹、团队声纹共享与独享 AI 背景音乐。'
        }
      },
      cli: {
        eyebrow: '核心特色 · TTAPI CLI 全聚合终端工作台',
        title: '把全站创作与开发能力装进你的 AI Agent',
        desc: '告别在多个网页间反复上传素材与切账号。复制一句话发给 Claude Code、Codex、Cursor 或 OpenClaw，即可经 TTAPI CLI 直读本机文件、实时同步全站模型与单价、先报价确认再批量出片，并无缝打通标准 /v1 网关与团队公账。',
        ecosystemLabel: '原生兼容：',
        primaryCta: '前往 AI CLI 配置',
        secondaryCta: 'API 密钥与 MCP',
        terminalAria: '切换 CLI 实景演示场景',
        copyCmd: '复制命令',
        copied: '已复制',
        securityTitle: '零静态 API Key · 权限边界可控',
        securityDesc: '凭证采用短期轮换机制，支持按模块勾选只读或写入权限；终端绝无法改密、管理 API Key 或进入管理后台，随时可在设备管理页一键断开。',
        securityFoot: '本机短期轮换凭证 · 不可改密或进后台 · 随时一键撤销',
        steps: {
          s1Title: '复制一句指令发给你的 Agent',
          s1Desc: '在 AI CLI 页一键复制引导指令发给 Claude Code、Codex 或 Cursor，Agent 自动完成 ttapi 安装、升级与最新模型目录加载。',
          s2Title: '浏览器或 Linux 短码安全授权',
          s2Desc: '本机终端自动走回环回调一次确认；Linux 与远程服务器支持 RFC 8628 10 位人工核对短码，杜绝钓鱼且免存明文 Key。',
          s3Title: '直读本机素材，先报价确认再成片',
          s3Desc: '直接读取本地参考图、分镜稿与声纹样本；执行前自动拉取实时单价清单，确认后再从个人或团队公账扣费。'
        },
        tabs: {
          director: '批量成片',
          image: '生图与比价',
          audio: '声纹与配乐',
          auth: '短码授权 & /v1'
        },
        captions: {
          director: '直读本机分镜与声纹 · 先报价后云端导出 MP4',
          image: '同步最新渠道单价 · 多模型并发出图对比',
          audio: '本机样本复刻声纹 · 支持团队声纹库共享',
          auth: 'RFC 8628 短码零 Key 授权 · 无缝兼容 POST /v1'
        },
        output: {
          directorQuote: '已同步实时单价，展示报价清单并确认走团队公账结算...',
          directorDone: '3 镜视频、逐镜旁白与高潮点对齐 BGM 已合成 → ./dist/final.mp4',
          imageQuote: '已拉取全站生图渠道实时单价，优先匹配限时赠金与主视觉模型...',
          imageDone: '主视觉 2K 海报 + 3 组对比构图已下载至 ./renders/ 目录',
          audioQuote: '已校验团队共享声纹配额，正在上传 ./narrator.wav 复刻专属声纹...',
          audioDone: '团队声纹 team-narrator 已入库，3 段逐镜旁白保存至 ./audio/',
          devicePrompt: '请在浏览器核对 10 位短码 ABCDE-FGHJK 并勾选授权范围',
          deviceApproved: '短期轮换凭证与 /v1 网关均就绪 · 0 个明文静态 Key 落盘'
        },
        summary: {
          mModel: '调度模型',
          mBilling: '计费方式',
          mOutput: '交付产物',
          mAuth: '授权机制',
          mGateway: '兼容协议',
          mControl: '安全治理',
          directorTitle: '全链路自动化成片清单',
          directorBadge: '先报价 · 后扣费',
          directorModel: 'Seedance 2.5 + Qwen + Suno',
          directorBilling: '团队公账 / 个人余额',
          directorOutput: '云端渲染 final.mp4',
          imageTitle: '多渠道生图实时比价',
          imageBadge: '支持限时赠金',
          imageModel: 'GPT Image 2.6 + Seedream',
          imageBilling: '按张透明实时单价',
          imageOutput: '2K 成品 + 多构图草稿',
          audioTitle: '声纹复刻与批量配音',
          audioBadge: '团队声纹共享',
          audioModel: 'Qwen 3.1 TTS + Gemini TTS',
          audioBilling: '按字符实时报价',
          audioOutput: '专属声纹 + 逐镜音频',
          authTitle: '终端安全与开发直连',
          authBadge: '随时一键撤销',
          authMode: '本机回环 / 10位短码',
          authGateway: 'CLI · POST /v1 · MCP',
          authControl: '分模块权限 · 零明文Key'
        },
        pillars: {
          p1Title: '全模态一条龙调度',
          p1Desc: '对话编程、多模型生图、影视视频、声纹配音、独享 BGM 与画布导出，一套 CLI 全部串联。',
          p2Title: '实时目录与透明报价',
          p2Desc: '全站新模型与单价实时同步到终端，执行前清晰展示费用清单，确认后再扣费。',
          p3Title: '零静态 Key 与分权撤销',
          p3Desc: '细粒度勾选账号、画布、图文视频或语音权限，随时在已授权设备列表一键断开。',
          p4Title: '个人与团队公账统付',
          p4Desc: 'CLI 调用自动适配个人钱包或团队公账，完整归档至使用记录与项目成本报表。'
        }
      },
      team: {
        eyebrow: '团队工作区 · 多维成本治理',
        title: '团队公账协作 成本清晰可控',
        desc: '专为 AI 研发小组、内容工作室与企业团队打造。一个团队工作区统一承载公账余额、成员配额、API/CLI 统付、对公发票与共享声纹资产。',
        primaryCta: '进入团队工作区',
        secondaryCta: '用邀请码加入团队',
        features: {
          walletTitle: '统一团队钱包与对公发票',
          walletDesc: '支持公账在线直充与企业对公发票抬头模板，成员共用额度，彻底告别分散垫付与反复报销。',
          attributionTitle: '成员 / Key / 项目多维归因',
          attributionDesc: '灵活配置日/月预算上限，API 网关与 CLI 团队调用统一入账，清晰追踪消耗并一键导出对账 CSV。',
          voicesTitle: '共享声纹库与公开分组即用',
          voicesDesc: '建队即用全部公开按量分组；团队专属自定义声纹与配额全员共享，保障品牌视听风格统一。',
          seatsTitle: '邀请链接建团与企业席位订阅',
          seatsDesc: '通过一次性邀请码快速拉齐成员，也支持企业席位订阅制与兑换码激活，按角色精细控权。'
        },
        preview: {
          workspaceName: '星海 AI 创作研发组',
          workspaceMeta: '团队公账 · API 与 CLI 统付已启用',
          sampleTag: '工作区示意',
          walletLabel: '团队统一公账',
          walletValue: '共享额度池',
          invoiceReady: '支持对公发票',
          billingLaneLabel: '多端统一结算',
          billingLaneValue: '网页 / 网关 / CLI',
          attributionTitle: '预算与项目归因治理',
          exportHint: '支持 CSV 导出',
          row1Name: '短片与视觉创作组',
          row1Scope: '无限画布 · Seedance 2.5 · GPT Image 2.6',
          row1Cap: '月预算可控',
          row2Name: 'Agent 研发工程组',
          row2Scope: 'TTAPI CLI · Claude / Codex · MCP',
          row2Cap: '日预算可控',
          row3Name: '品牌音频与导演组',
          row3Scope: '团队共享声纹 · Qwen 3.1 TTS · Suno',
          row3Cap: '资产共享',
          voicePoolTitle: '团队共享声纹库',
          voicePoolDesc: '成员在画布与 CLI 中可直接复用团队已克隆音色'
        }
      },
      models: {
        eyebrow: '全线前沿模型矩阵',
        title: '全线前沿模型 一站实时同步',
        desc: '无需分别折腾十几个平台账号与订阅。一个 TTAPI 账号打通主流闭源与多模态模型，新模型上线后网页与 CLI 自动同步。',
        plazaBtn: '查看模型广场与实时定价',
        statusBtn: '查看通道健康状态',
        chat: {
          title: '对话与编程',
          desc: '长上下文推理、代码工程与 Agent 调度'
        },
        image: {
          title: '图像创作与超分',
          desc: '中文海报、商业摄影、连续改图与批量出图'
        },
        video: {
          title: '影视与视频生成',
          desc: '文生视频、首尾帧运镜与多镜头成片'
        },
        digitalHuman: {
          title: '数字人口播与对口型',
          desc: '用底片或单张人像制作 5–180 秒口播，支持原生 1080p 输出'
        },
        audio: {
          title: '语音、声纹与配乐',
          desc: '高表现力旁白、自定义声纹复刻与 AI BGM'
        },
        infra: {
          unifiedTitle: '统一余额与多账号调度',
          unifiedDesc: '网页工坊、API 与 CLI 共用余额，多账号池自动容灾与负载均衡',
          sessionTitle: '黏性会话与透明监控',
          sessionDesc: '编程与长对话稳定保持上下文，节点延迟与健康状态公开可查',
          billingTitle: '按量付费与灵活套餐',
          billingDesc: '支持按量透明扣费、周期订阅套餐、兑换码充值与团队公账'
        }
      },
      finalCta: {
        title: '在 TTAPI 开启下一代创作与开发',
        desc: '同一账户余额，直连无限画布、视频与生图工坊、TTAPI CLI 以及团队工作区。',
        primaryGuest: '立即登录 / 注册',
        primaryAuthed: '进入我的工作台',
        secondaryCli: '探索 AI CLI 接入'
      }
    }
  },

  // Key Usage Query Page
  keyUsage: {
    title: 'API Key 用量查询',
    subtitle: '输入您的 API Key 以查看实时消费金额与使用状态',
    placeholder: 'sk-ant-mirror-xxxxxxxxxxxx',
    query: '查询',
    querying: '查询中...',
    privacyNote: '您的 Key 仅在浏览器本地处理，不会被存储',
    dateRange: '统计范围:',
    dateRangeToday: '今日',
    dateRange7d: '7 天',
    dateRange30d: '30 天',
    dateRange90d: '90 天',
    dateRangeCustom: '自定义',
    apply: '应用',
    used: '已使用',
    detailInfo: '详细信息',
    tokenStats: 'Token 统计',
    dailyDetail: '按日明细',
    modelStats: '模型用量统计',
    // Table headers
    date: '日期',
    model: '模型',
    requests: '请求数',
    inputTokens: '输入 Tokens',
    outputTokens: '输出 Tokens',
    cacheCreationTokens: '缓存创建',
    cacheReadTokens: '缓存读取',
    cacheWriteTokens: '缓存写入',
    totalTokens: '总 Tokens',
    cost: '费用',
    // Status
    quotaMode: 'Key 限额模式',
    walletBalance: '钱包余额',
    // Ring card titles
    totalQuota: '总额度',
    limit5h: '5 小时限额',
    limitDaily: '日限额',
    limit7d: '7 天限额',
    limitWeekly: '周限额',
    limitMonthly: '月限额',
    // Detail rows
    remainingQuota: '剩余额度',
    expiresAt: '过期时间',
    todayExpires: '(今日到期)',
    daysLeft: '({days} 天)',
    usedQuota: '已用额度',
    resetNow: '即将重置',
    subscriptionType: '订阅类型',
    billingType: '计费方式',
    subscriptionExpires: '订阅到期',
    // Usage stat cells
    todayRequests: '今日请求',
    todayInputTokens: '今日输入',
    todayOutputTokens: '今日输出',
    todayTokens: '今日 Tokens',
    todayCacheCreation: '今日缓存创建',
    todayCacheRead: '今日缓存读取',
    todayCost: '今日费用',
    rpmTpm: 'RPM / TPM',
    totalRequests: '累计请求',
    totalInputTokens: '累计输入',
    totalOutputTokens: '累计输出',
    totalTokensLabel: '累计 Tokens',
    totalCacheCreation: '累计缓存创建',
    totalCacheRead: '累计缓存读取',
    totalCost: '累计费用',
    avgDuration: '平均耗时',
    // Messages
    enterApiKey: '请输入 API Key',
    querySuccess: '查询成功',
    queryFailed: '查询失败',
    queryFailedRetry: '查询失败，请稍后重试',
    noDailyUsage: '暂无按日用量数据',
  },

  // Setup Wizard
  setup: {
    title: 'Sub2API 安装向导',
    description: '配置您的 Sub2API 实例',
    database: {
      title: '数据库配置',
      description: '连接到您的 PostgreSQL 数据库',
      host: '主机',
      port: '端口',
      username: '用户名',
      password: '密码',
      databaseName: '数据库名称',
      sslMode: 'SSL 模式',
      passwordPlaceholder: '密码',
      ssl: {
        disable: '禁用',
        require: '要求',
        verifyCa: '验证 CA',
        verifyFull: '完全验证'
      }
    },
    redis: {
      title: 'Redis 配置',
      description: '连接到您的 Redis 服务器',
      host: '主机',
      port: '端口',
      username: '用户名（可选）',
      password: '密码（可选）',
      database: '数据库',
      usernamePlaceholder: '默认用户留空',
      passwordPlaceholder: '密码',
      enableTls: '启用 TLS',
      enableTlsHint: '连接 Redis 时使用 TLS（公共 CA 证书）'
    },
    admin: {
      title: '管理员账户',
      description: '创建您的管理员账户',
      email: '邮箱',
      password: '密码',
      confirmPassword: '确认密码',
      passwordPlaceholder: '至少 8 个字符',
      confirmPasswordPlaceholder: '确认密码',
      passwordMismatch: '密码不匹配'
    },
    ready: {
      title: '准备安装',
      description: '检查您的配置并完成安装',
      database: '数据库',
      redis: 'Redis',
      adminEmail: '管理员邮箱'
    },
    status: {
      testing: '测试中...',
      success: '连接成功',
      testConnection: '测试连接',
      installing: '安装中...',
      completeInstallation: '完成安装',
      completed: '安装完成！',
      redirecting: '正在跳转到登录页面...',
      restarting: '服务正在重启，请稍候...',
      timeout: '服务重启时间超出预期，请手动刷新页面。'
    }
  },

  // Common
}

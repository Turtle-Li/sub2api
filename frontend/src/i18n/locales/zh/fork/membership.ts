export default {
  // Shared
  center: '会员中心', adminTitle: '会员管理', title: '会员等级', openCenter: '会员中心', current: '当前等级', nextLevel: '下一等级',
  levels: { 0: '普通', 1: '白银', 2: '黄金', 3: '白金', 4: '钻石', 5: '星耀', 6: '至尊' },
  credits: '{amount} 额度', all: '全部会员等级', retry: '重新加载',
  loadFailed: '未能读取会员信息。',

  // Member view
  historyTotal: '累计充值', actualConcurrency: '生效并发', referenceConcurrency: '等级并发',
  baseConcurrencyInline: '账户基础 {base}',
  effectiveConcurrencyTooltip: '生效并发 {effective}（由会员等级保底，账户基础并发 {base}）',
  editConcurrencyFloorHint: '当前受会员等级保底，实际生效并发为 {effective}（账户基础并发 {base}）。手动设为高于 {effective}（或设为 0 不限制）时优先使用手动值。',
  cloudQuotaLabel: '作品云盘空间', retentionDaysLabel: '作品保留期', retentionDaysValue: '最长 {days} 天',
  untilNext: '距离{title}还差 {amount} 额度', progress: '升级进度', toward: '已累计 {total} / {target}',
  manual: '管理员设定', manualProgress: '当前等级由管理员设定，充值不会改变等级。',
  highest: '已是最高等级。', topPublished: '更高等级暂未开放。', unpublished: '会员升级暂未开放。',
  tierDetails: '等级说明', upgradeAt: '累计充值达到 {amount} 额度', noDetails: '暂无额外说明',
  historyNote: '累计充值按余额入账记录合计，包含充值赠送等入账；消费不会减少累计值。',
  referenceNote: '等级并发为保底并发：实际可用并发取账户并发与当前会员等级并发的较高值；若已手动配置更高并发（或不限制），将优先保留更高值。',
  cloudNote: '作品云盘空间与保留期同时适用于生图与生视频工作台；到期或超出空间上限后将自动从最早的作品开始清理，不会阻断新创作。',

  // Member view: game layer
  badgeLabel: '{title}徽章', questTitle: '升级之路', percentDone: '已完成 {n}%', almost: '即将升级', lockedTier: '待解锁',
  maxedTitle: '满级', topOpenTitle: '已达开放上限', manualTitle: '专属设定',
  levelUpTitle: '升级成功', levelUpText: '恭喜晋升为{title}，新徽章已点亮。', dismiss: '知道了',

  // Admin: test / assign
  selfTest: '管理员测试', selfTestIntro: '把自己的账户指定为任一等级，查看对应页面效果。不会改动余额、充值记录、套餐或账户基础并发；若该等级配置了更高并发，实际生效并发按较高值保底。',
  selfTestReason: '管理员自测', manage: '调整会员等级',
  automaticTitle: '按累计充值应为：{title}', modeAuto: '自动（按累计充值）', modeManual: '手动指定',
  automaticLevel: '按累计充值应为', levelSource: '等级来源', currentReason: '指定原因：{reason}',
  overrideNote: '手动指定后不再随充值自动升降，也不显示升级目标；不改余额、充值记录、套餐或账户基础并发，但若指定等级配置了更高并发，会按较高值保底生效。',
  assignLevel: '指定等级', reason: '原因（仅后台可见）', reasonPlaceholder: '例如：客服补偿', assign: '指定此等级', restore: '恢复自动',
  saved: '已指定等级。', restored: '已恢复自动定级。', saveFailed: '未能确认更改，请刷新核对后再试。',

  // Admin: catalog
  editorTitle: '等级规则', editorIntro: '用户只能看到自己的当前等级和紧接着的下一级。完整的等级、门槛和说明只在这里显示。',
  assignUser: '给用户指定等级', testMine: '测试我的等级',
  tiers: '会员等级', level: '等级', displayName: '名称', threshold: '累计充值门槛', benefitNote: '用户可见说明',
  mediaStorageQuota: '云盘上限 (MB)', mediaRetentionDays: '保留天数', maxCustomVoices: '声纹上限',
  registration: '注册即得', notOpen: '不开放', notSet: '未设置',
  ruleThreshold: '门槛按累计充值计算，须逐级递增；留空表示该等级不开放自动升级。修改后已有用户会按新门槛重新定级，可能升也可能降。',
  ruleConcurrency: '等级并发为保底生效值（仅保高不保低）：对所有新老用户自动按“账户并发与当前等级并发的较高值”生效；手动配置更高并发（或 0 不限制）的用户优先保留原高值，不会覆写账户基础并发记录。',
  ruleCloud: '云盘上限与保留天数作用于生图与生视频作品。超过保留天数或超出云盘上限后，系统将从最早的作品开始自动清理，不阻断新作品生成。',
  ruleCustomVoices: '声纹上限控制单用户可同时持有的个人自定义声纹数量（0–20，留空按默认梯度：Lv.0 为 0 个，Lv.1 为 1 个，Lv.2 为 2 个，Lv.3 为 3 个，Lv.4 为 4 个，Lv.5 为 5 个，Lv.6 为 6 个）。团队共享声纹按团队基础上限（默认 3 个）与团队等级取较高值独立计算。',
  ruleNote: '说明只写已经提供的内容，填写文字不会自动开通任何权限。',
  unsaved: '已修改', draftCount: '{n} 个等级有未发布的修改', noChanges: '没有未发布的修改', published: '会员规则已发布。',
  review: '检查并发布', publish: '确认发布', discardDraft: '撤销修改',
  publishNotice: '发布后，自动等级按新门槛重新计算，新老用户的生效并发也会按“账户并发与当前等级并发取较高值”同步生效；手动指定的等级及高于等级的手动并发保持不变。',
  reloadTitle: '重新加载规则？', discard: '未发布的修改将丢失。',
  catalogLoadFailed: '未能读取会员规则。', catalogSaveFailed: '未能确认发布结果，请重新加载核对后再试。',
  conflict: '另一位管理员已发布新版本。本页修改已保留，但不能覆盖新版本。请核对后重新加载。',
  thresholdError: 'Lv.{level}：门槛须为正数，最多两位小数，不超过 10 亿。', orderError: 'Lv.{level}：门槛须高于所有已开放的较低等级。',
  concurrencyError: 'Lv.{level}：参考并发须为 1 至 10000 的整数，或留空。',
  storageQuotaError: 'Lv.{level}：云盘上限须为 50 至 1048576 的整数（MB），或留空使用默认值。',
  retentionDaysError: 'Lv.{level}：保留天数须为 1 至 3650 的整数，或留空使用默认值。',
  customVoicesError: 'Lv.{level}：声纹上限须为 0 至 20 的整数，或留空使用默认值。',
  nameError: 'Lv.{level}：名称最多 32 个字符。', noteError: 'Lv.{level}：说明最多 160 个字符。',

  // User shell (header): own tier only
  shell: { currentLevel: '当前会员等级：{title}（{level}）' },
}

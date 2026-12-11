const labels = { operational: '运行正常', degraded: '部分异常', down: '服务异常', unknown: '暂不可用', insufficient: '运行正常', observed: '运行正常', errors_observed: '偶发波动', collecting: '运行正常' };
const platforms = { openai: 'GPT', anthropic: 'Claude', deepseek: 'DeepSeek', kimi: 'Kimi', zhipu: 'GLM', minimax: 'MiniMax', gemini: 'Gemini', antigravity: 'Antigravity' };
const platformPriority = ['openai', 'anthropic', 'deepseek', 'kimi', 'minimax', 'zhipu', 'gemini', 'antigravity'];
const platformMarks = { openai: 'O', anthropic: 'A', deepseek: 'D', kimi: 'K', minimax: 'M', zhipu: 'Z', gemini: 'G', antigravity: 'AG' };
/** Reorders presentation only: groups keep their identity and relative order within a platform. */
export function orderStatusGroups(groups) {
  const rank = group => { const index = platformPriority.indexOf(group?.platform); return index < 0 ? platformPriority.length : index; };
  return groups.map((group, index) => ({ group, index })).sort((a, b) => rank(a.group) - rank(b.group) || a.index - b.index).map(entry => entry.group);
}
const validPercent = value => typeof value === 'number' && Number.isFinite(value) && value >= 0 && value <= 100;
const validTime = value => typeof value === 'number' && Number.isFinite(value) && value >= 0;
const percent = value => validPercent(value) ? `${value.toFixed(1)}%` : '—';
const seconds = value => `${(value / 1000).toFixed(1)}s`;

export function statusWindowLabel(status) {
  const minutes = typeof status?.window_minutes === 'number' && Number.isFinite(status.window_minutes) && status.window_minutes > 0 ? status.window_minutes : 180;
  return minutes >= 1440 && minutes % 60 === 0 ? `近 ${minutes / 60} 小时 · 分组表现` : `近 ${minutes} 分钟 · 分组表现`;
}
export function statusDetailText(status, details = statusMetricDetails(status)) {
  if (!status) return '状态暂不可用';
  if (details.some(metric => metric.probe)) return '';
  if (status.request_sample_state === 'stale') return '状态统计暂不可用';
  if (status.request_sample_state === 'ready') return '仅统计有效服务端请求；客户端参数错误不计入异常';
  return '服务运行平稳，持续监测中';
}

export function cacheCapability(status, now = Date.now()) {
  if (status?.shared_probe || status?.probe_cache_verification_version !== 1 || status.probe_cache_verification_window_hours !== 24 || !status.probe_enabled) return null;
  const verified = Date.parse(status.probe_cache_verified_at ?? '');
  return Number.isFinite(verified) && verified <= now && now - verified <= 86400000 ? 'verified' : 'pending';
}
export function quotaNotice(status, now = Date.now()) {
  const observed = Date.parse(status?.pool_quota_observed_at ?? '');
  if (!status || !['limited', 'exhausted'].includes(status.pool_quota_state) || !Number.isFinite(observed) || observed > now + 60000 || now - observed > 90000) return null;
  const reset = Date.parse(status.pool_quota_resets_at ?? '');
  const remaining = Number.isFinite(reset) && reset > observed ? Math.max(0, Math.ceil((reset - now) / 1000)) : null;
  const clock = remaining === null ? null : [Math.floor(remaining / 3600), Math.floor(remaining / 60) % 60, remaining % 60].map(n => String(n).padStart(2, '0')).join(':');
  return { state: status.pool_quota_state, remaining, clock };
}
const quotaText = quota => quota.remaining === null ? '恢复时间待上游确认' : quota.remaining === 0 ? '额度窗口已到，等待检测确认' : '预计部分额度恢复倒计时 ' + quota.clock;
function updateQuotaNotice(notice) {
  const quota = quotaNotice({ pool_quota_state: notice.dataset.state, pool_quota_observed_at: notice.dataset.observed, pool_quota_resets_at: notice.dataset.reset });
  const expired = !quota && !notice.hidden;
  notice.hidden = !quota;
  if (quota) notice.querySelector('[data-quota-countdown]').textContent = quotaText(quota);
  else if (expired) {
    const badge = notice.parentElement.querySelector('.status-state');
    badge.dataset.state = notice.dataset.originalState;
    badge.textContent = labels[notice.dataset.originalState] ?? labels.unknown;
  }
  return expired;
}

export function statusMetricDetails(status) {
  const ready = status?.request_sample_state === 'ready';
  const probeReady = status?.probe_metrics_version === 1 && status.probe_enabled && status.probe_sample_state === 'ready';
  const start = Date.parse(status?.cache_hour_start ?? ''), end = Date.parse(status?.cache_hour_end ?? '');
  const cacheReady = status?.cache_sample_state === 'ready' && status.cache_scope === 'shared_account_pool' && status.cache_statistic === 'best_complete_hour' && status.cache_lookback_hours === 24 && Number.isFinite(start) && start % 3600000 === 0 && end - start === 3600000 && validPercent(status.cache_peak_hour_rate);
  const capability = cacheCapability(status);
  const realSuccess = ready && validPercent(status.request_success_rate);
  const realTime = ready && validTime(status.ttft_p50_ms);
  const probeSuccess = !realSuccess && probeReady && validPercent(status.probe_success_rate);
  const probeTTFT = !status?.shared_probe && !realTime && probeReady && validTime(status.probe_ttft_p50_ms);
  const probeLatency = !status?.shared_probe && !realTime && !probeTTFT && probeReady && validTime(status.probe_latency_p50_ms);
  return [
    { label: cacheReady ? '最佳小时缓存' : '缓存能力', scope: cacheReady ? '同账号池 · 24h' : '本分组 · 检测验证', value: cacheReady ? percent(status.cache_peak_hour_rate) : capability === 'verified' ? '缓存已验证' : capability === 'pending' ? '待验证' : null, probe: false, cacheHour: cacheReady },
    { label: probeSuccess ? '检测成功率' : '请求成功率', scope: probeSuccess ? '可用性检测' : '本分组 · 全模型', value: realSuccess ? percent(status.request_success_rate) : probeSuccess ? percent(status.probe_success_rate) : '—', probe: probeSuccess },
    { label: probeTTFT ? '检测首 Token P50' : probeLatency ? '检测耗时 P50' : '首 Token P50', scope: probeTTFT || probeLatency ? '可用性检测' : '本分组 · 全模型', value: realTime ? seconds(status.ttft_p50_ms) : probeTTFT ? seconds(status.probe_ttft_p50_ms) : probeLatency ? seconds(status.probe_latency_p50_ms) : '—', probe: probeTTFT || probeLatency },
  ];
}
export function statusMetrics(status) { return statusMetricDetails(status).map(metric => metric.value); }
const el = (tag, className, text) => { const node = document.createElement(tag); node.className = className; if (text != null) node.textContent = text; return node; };
const time = date => new Date(date).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' });
export function renderStatusGroup(group) {
  const status = group.availability;
  const card = el('article', 'status-group');
  const heading = el('header', 'status-group-heading');
  const identity = el('div', 'status-identity');
  const mark = el('span', 'status-mark', platformMarks[group.platform] ?? String(group.platform ?? '?').slice(0, 1).toUpperCase()); mark.dataset.platform = group.platform ?? ''; mark.setAttribute('aria-hidden', 'true');
  const title = el('div', 'status-title'); title.append(el('span', 'status-platform-label', platforms[group.platform] ?? group.platform), el('h3', '', group.name));
  identity.append(mark, title);
  const badge = el('span', 'status-state', labels[status?.status] ?? labels.unknown); badge.dataset.state = status?.status ?? 'unknown'; heading.append(identity, badge);
  const quota = quotaNotice(status);
  let notice;
  if (quota) {
    notice = el('div', 'status-quota');
    Object.assign(notice.dataset, { state: quota.state, observed: status.pool_quota_observed_at, reset: status.pool_quota_resets_at ?? '', originalState: status.status ?? 'unknown' });
    const recovery = el('p', '', quotaText(quota)); recovery.dataset.quotaCountdown = '';
    notice.append(el('p', 'status-quota-title', quota.state === 'exhausted' ? '当前账号池额度不足' : '部分账号额度不足'), recovery);
    if (quota.state === 'exhausted') { badge.textContent = '额度不足'; badge.dataset.state = 'quota'; }
  }
  const details = statusMetricDetails(status), metrics = el('dl', 'status-metrics');
  metrics.style.setProperty('--status-metric-count', details.filter(metric => metric.value !== null).length);
  details.forEach((metric, index) => {
    if (metric.value === null) return;
    const item = el('div', ''), title = el('dt', '', metric.label);
    title.append(el('span', 'status-metric-scope', metric.scope));
    const value = el('dd', index === 0 && !metric.cacheHour ? 'status-cache-capability' : '', metric.value);
    item.append(title, value);
    if (index === 0 && metric.cacheHour) {
      value.title = `统计小时：${new Date(status.cache_hour_start).toLocaleString('zh-CN')} – ${new Date(status.cache_hour_end).toLocaleString('zh-CN')}`;
      const date = new Date(status.cache_hour_start).toLocaleDateString('zh-CN', { month: '2-digit', day: '2-digit' });
      item.append(el('span', 'status-cache-hour', `${date} ${time(status.cache_hour_start)}–${time(status.cache_hour_end)}`));
    }
    if (index === 0 && !metric.cacheHour) item.append(el('span', 'status-cache-hour', '近 24h · 缓存能力验证'));
    metrics.append(item);
  });
  const cells = Array.isArray(status?.cells) && status.cells.length > 0 && status.cells.length <= 144 ? status.cells : Array.from({ length: 72 }, () => ({ status: 'unknown', source: 'none' }));
  const slotHeading = el('div', 'status-slot-heading', `近 ${cells.length} 条状态记录`);
  const detail = el('p', 'status-detail', statusDetailText(status, details));
  const slots = el('div', 'status-slots'); slots.style.setProperty('--status-cell-count', cells.length); slots.setAttribute('aria-label', `近 ${cells.length} 条状态记录`);
  for (const [index, cell] of cells.entries()) {
    const label = `${cell.start ? time(cell.start) + ' · ' : ''}${labels[cell.status] ?? labels.unknown}`;
    const button = el('button', ''); button.type = 'button'; button.dataset.state = cell.status; button.setAttribute('aria-label', label); button.title = label;
    button.tabIndex = index === cells.length - 1 ? 0 : -1;
    button.addEventListener('keydown', event => {
      const next = event.key === 'Home' ? 0 : event.key === 'End' ? cells.length - 1 : event.key === 'ArrowLeft' ? Math.max(0, index - 1) : event.key === 'ArrowRight' ? Math.min(cells.length - 1, index + 1) : null;
      if (next === null) return; event.preventDefault(); slots.children[next]?.focus();
    });
    const explain = () => { for (const node of slots.children) node.tabIndex = node === button ? 0 : -1; detail.textContent = label; }; button.addEventListener('focus', explain); button.addEventListener('click', explain); button.addEventListener('mouseenter', explain); slots.append(button);
  }
  const body = el('div', 'status-body'); body.append(el('p', 'status-window', statusWindowLabel(status)), metrics, slotHeading, slots, detail);
  card.append(heading); if (notice) card.append(notice); card.append(body); return card;
}

const summaryState = group => quotaNotice(group.availability)?.state === 'exhausted' ? 'quota' : group.availability?.status ?? 'unknown';
const summaryLabel = state => state === 'quota' ? '额度不足' : labels[state] ?? labels.unknown;
/** Compact hero digest: one neutral dot per published group, using the card's own state labels. */
function renderStatusSummary(root, groups, failed = false) {
  root.hidden = !failed && groups.length === 0;
  const dots = el('span', 'status-summary-dots'); dots.setAttribute('aria-hidden', 'true');
  const counts = new Map();
  for (const group of failed ? [] : groups) {
    const state = summaryState(group);
    const dot = el('i', ''); dot.dataset.state = state; dots.append(dot);
    counts.set(summaryLabel(state), (counts.get(summaryLabel(state)) ?? 0) + 1);
  }
  const text = failed ? '状态暂时无法更新' : `${groups.length} 个公开分组`;
  const breakdown = failed ? '' : [...counts].map(([label, count]) => `${label} ${count}`).join(' · ');
  root.setAttribute('aria-label', ['模型状态', text, breakdown, '查看详情'].filter(Boolean).join(' '));
  root.title = breakdown;
  root.replaceChildren(el('span', 'status-summary-label', '模型状态'), dots, el('span', 'status-summary-text', text), el('span', 'status-summary-arrow', '→'));
}

if (typeof document !== 'undefined') {
  const root = document.querySelector('[data-status-groups]');
  if (root) {
    let groups = [], pending = false, stopped = false;
    const refresh = document.querySelector('[data-status-refresh]'), message = document.querySelector('[data-status-message]');
    const summary = document.querySelector('[data-status-summary]');
    const controller = new AbortController();
    const render = (failed = false) => {
      root.replaceChildren();
      for (const group of groups) root.append(renderStatusGroup(group));
      if (!root.children.length) root.append(el('p', 'status-detail', '暂无已公开状态'));
      if (summary) renderStatusSummary(summary, groups, failed);
    };
    const load = async () => {
      if (pending || stopped || document.hidden) return;
      pending = true; refresh.disabled = true;
      try {
        const response = await fetch('/api/v1/model-status', { cache: 'no-store', signal: controller.signal });
        if (!response.ok) throw new Error('status unavailable');
        const body = await response.json();
        if (body.code !== 0 || !Array.isArray(body.data?.groups)) throw new Error('status unavailable');
        if (stopped) return;
        groups = orderStatusGroups(body.data.groups); message.textContent = '每 60 秒自动刷新'; render();
      } catch {
        if (stopped) return;
        groups = groups.map(group => ({ ...group, availability: null })); message.textContent = '暂时无法更新，旧状态已清除。请刷新重试。'; render(true);
      } finally { pending = false; refresh.disabled = false; }
    };
    refresh.addEventListener('click', load);
    const visible = () => { if (!document.hidden) load(); }; document.addEventListener('visibilitychange', visible);
    const clock = setInterval(() => {
      if (document.hidden) return;
      let summaryChanged = false;
      for (const notice of root.querySelectorAll('.status-quota:not([hidden])')) {
        if (updateQuotaNotice(notice)) summaryChanged = true;
      }
      if (summary && summaryChanged) renderStatusSummary(summary, groups);
    }, 1000);
    const timer = setInterval(load, 60000); window.addEventListener('pagehide', event => { if (event.persisted) return; stopped = true; clearInterval(timer); clearInterval(clock); controller.abort(); document.removeEventListener('visibilitychange', visible); }); load();
  }
}

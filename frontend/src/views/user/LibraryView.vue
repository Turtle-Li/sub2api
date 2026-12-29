<template>
  <AppLayout compact>
    <div class="lib-page">
      <!-- Level 1: Whisper-quiet top channel bar (clearly separated from in-channel category dock) -->
      <div class="lib-topbar">
        <nav class="lib-channels" role="tablist" aria-label="素材库频道">
          <button
            v-for="ch in primaryChannels"
            :key="ch.key"
            type="button"
            role="tab"
            :aria-selected="isChannelActive(ch.key)"
            class="lib-channel-btn"
            :class="{ 'is-active': isChannelActive(ch.key) }"
            @click="switchTab(ch.key)"
          >
            <span class="lib-tab-label" :data-label="ch.label">{{ ch.label }}</span>
            <span
              class="lib-channel-count"
              :class="{
                'is-pending': metaLoading && channelCount(ch.key) <= 0,
                'is-empty': !metaLoading && channelCount(ch.key) <= 0,
              }"
              :aria-hidden="channelCount(ch.key) <= 0 ? 'true' : undefined"
            >{{ channelCount(ch.key) > 0 ? formatChannelCount(channelCount(ch.key)) : '' }}</span>
          </button>
        </nav>

        <div class="lib-topbar-actions">
          <button
            type="button"
            class="lib-cli-trigger"
            :class="{ 'is-open': collectionsOpen }"
            data-test="library-collections-toggle"
            title="管理我的云端收藏夹与灵感合集分享"
            @click="collectionsOpen = true"
          >
            <span>我的合集</span>
            <b v-if="pendingLocalMigrationCount > 0" class="lib-migrate-dot">{{ pendingLocalMigrationCount }}</b>
          </button>
          <button
            type="button"
            class="lib-cli-trigger"
            :class="{ 'is-open': communityOpen }"
            :aria-pressed="communityOpen"
            data-test="library-community-toggle"
            title="浏览社区审核通过的 Skill 或提交原创/GitHub Skill"
            @click="communityOpen = !communityOpen"
          >
            <span>社区 Skill</span>
          </button>
          <button
            type="button"
            class="lib-cli-trigger"
            :class="{ 'is-open': cliBarOpen }"
            title="查看或复制 ttapi library CLI 命令"
            @click="cliBarOpen = !cliBarOpen"
          >
            <span class="lib-cli-prompt">&gt;_</span>
            <span>CLI</span>
          </button>
        </div>
      </div>

      <!-- Collapsible CLI Quick Command Strip -->
      <section v-if="cliBarOpen" class="lib-cli-strip" aria-label="ttapi CLI 快捷命令">
        <div class="lib-cli-strip-copy">
          <code>{{ currentCliSearchCmd }}</code>
        </div>
        <div class="lib-cli-strip-actions">
          <button type="button" class="lib-mini-pill is-solid" @click="copyCliSearch">
            复制检索命令
          </button>
          <button type="button" class="lib-mini-pill" @click="copyText('ttapi library meta --json', '已复制 meta 查询命令')">
            meta
          </button>
        </div>
      </section>

      <!-- Community Skills Section (strictly isolated from official curated catalog) -->
      <LibraryCommunitySection v-if="communityOpen" data-test="library-community-section" />

      <!-- Disabled / Unconfigured Graceful State -->
      <section v-else-if="!metaLoading && meta && !meta.enabled" class="lib-empty-panel">
        <h2>灵感与实测库尚未开启</h2>
        <p>
          当前环境未启用素材库服务。请在服务端配置 <code>LIBRARY_ENABLED=true</code> 及目录/媒体存储地址后刷新页面。
        </p>
      </section>

      <!-- Main Gallery Content -->
      <template v-else>
        <!-- Level 2: Upstream-inspired Sticky Glass Pill Dock (Channel Categories + Search + Filter Popover) -->
        <div ref="dockWrapRef" class="lib-dock-wrap">
          <header class="lib-dock" aria-label="分类与筛选控制坞">
            <div class="lib-dock-tabs-wrap">
              <div class="lib-dock-tabs" role="tablist" aria-label="频道内分类">
                <!-- SKILLS category pills: 全部 / 界面与网页 / 动效与 3D / 平面与品牌 / 视频创作 -->
                <template v-if="activeTab === 'skills'">
                  <button
                    type="button"
                    role="tab"
                    class="lib-dock-tab"
                    :aria-selected="!selectedCat"
                    @click="selectCategory('')"
                  >
                    <span class="lib-tab-label" data-label="全部">全部</span>
                    <span
                      class="lib-n lib-dock-count"
                      :class="{
                        'is-pending': metaLoading && !(meta?.counts?.skills),
                        'is-empty': !metaLoading && !(meta?.counts?.skills),
                      }"
                      :aria-hidden="!(meta?.counts?.skills) ? 'true' : undefined"
                    >{{ meta?.counts?.skills || '' }}</span>
                  </button>
                  <button
                    v-for="cat in orderedSkillCategories"
                    :key="cat"
                    type="button"
                    role="tab"
                    class="lib-dock-tab"
                    :aria-selected="selectedCat === cat"
                    @click="selectCategory(cat)"
                  >
                    <span class="lib-tab-label" :data-label="skillCategoryLabel(cat)">{{ skillCategoryLabel(cat) }}</span>
                    <span
                      class="lib-n lib-dock-count"
                      :class="{
                        'is-pending': metaLoading && facetCount('skills', 'categories', cat) <= 0,
                        'is-empty': !metaLoading && facetCount('skills', 'categories', cat) <= 0,
                      }"
                      :aria-hidden="facetCount('skills', 'categories', cat) <= 0 ? 'true' : undefined"
                    >{{ facetCount('skills', 'categories', cat) > 0 ? facetCount('skills', 'categories', cat) : '' }}</span>
                  </button>
                </template>

                <!-- ADS category pills: 全部 + 社媒自然流/常青买量 + 热门垂类 -->
                <template v-else-if="activeTab === 'ads'">
                  <button
                    type="button"
                    role="tab"
                    class="lib-dock-tab"
                    :aria-selected="!selectedCat && !selectedTrack"
                    @click="selectAdsQuick('', '')"
                  >
                    <span class="lib-tab-label" data-label="全部">全部</span>
                    <span
                      class="lib-n lib-dock-count"
                      :class="{
                        'is-pending': metaLoading && !(meta?.counts?.ads),
                        'is-empty': !metaLoading && !(meta?.counts?.ads),
                      }"
                      :aria-hidden="!(meta?.counts?.ads) ? 'true' : undefined"
                    >{{ meta?.counts?.ads || '' }}</span>
                  </button>
                  <button
                    type="button"
                    role="tab"
                    class="lib-dock-tab"
                    :aria-selected="selectedTrack === 'organic' && !selectedCat"
                    @click="selectAdsQuick('organic', '')"
                  >
                    <span class="lib-tab-label" data-label="社媒自然流">社媒自然流</span>
                    <span
                      class="lib-n lib-dock-count"
                      :class="{
                        'is-pending': metaLoading && facetCount('ads', 'tracks', 'organic') <= 0,
                        'is-empty': !metaLoading && facetCount('ads', 'tracks', 'organic') <= 0,
                      }"
                      :aria-hidden="facetCount('ads', 'tracks', 'organic') <= 0 ? 'true' : undefined"
                    >{{ facetCount('ads', 'tracks', 'organic') > 0 ? facetCount('ads', 'tracks', 'organic') : '' }}</span>
                  </button>
                  <button
                    type="button"
                    role="tab"
                    class="lib-dock-tab"
                    :aria-selected="selectedTrack === 'paid' && !selectedCat"
                    @click="selectAdsQuick('paid', '')"
                  >
                    <span class="lib-tab-label" data-label="常青买量">常青买量</span>
                    <span
                      class="lib-n lib-dock-count"
                      :class="{
                        'is-pending': metaLoading && facetCount('ads', 'tracks', 'paid') <= 0,
                        'is-empty': !metaLoading && facetCount('ads', 'tracks', 'paid') <= 0,
                      }"
                      :aria-hidden="facetCount('ads', 'tracks', 'paid') <= 0 ? 'true' : undefined"
                    >{{ facetCount('ads', 'tracks', 'paid') > 0 ? facetCount('ads', 'tracks', 'paid') : '' }}</span>
                  </button>
                  <span v-if="topDockCategories.length" class="lib-dock-sep" aria-hidden="true" />
                  <button
                    v-for="cat in topDockCategories"
                    :key="cat"
                    type="button"
                    role="tab"
                    class="lib-dock-tab"
                    :aria-selected="selectedCat === cat"
                    @click="selectCategory(cat)"
                  >
                    <span class="lib-tab-label" :data-label="cat">{{ cat }}</span>
                    <span v-if="facetCount('ads', 'categories', cat) > 0" class="lib-n">{{ facetCount('ads', 'categories', cat) }}</span>
                  </button>
                </template>

                <!-- ASO category pills -->
                <template v-else-if="activeTab === 'aso'">
                  <button
                    type="button"
                    role="tab"
                    class="lib-dock-tab"
                    :aria-selected="!selectedCat"
                    @click="selectCategory('')"
                  >
                    <span class="lib-tab-label" data-label="全部">全部</span>
                    <span
                      class="lib-n lib-dock-count"
                      :class="{
                        'is-pending': metaLoading && !(meta?.counts?.aso),
                        'is-empty': !metaLoading && !(meta?.counts?.aso),
                      }"
                      :aria-hidden="!(meta?.counts?.aso) ? 'true' : undefined"
                    >{{ meta?.counts?.aso || '' }}</span>
                  </button>
                  <button
                    v-for="cat in topDockCategories"
                    :key="cat"
                    type="button"
                    role="tab"
                    class="lib-dock-tab"
                    :aria-selected="selectedCat === cat"
                    @click="selectCategory(cat)"
                  >
                    <span class="lib-tab-label" :data-label="cat">{{ cat }}</span>
                    <span v-if="facetCount('aso', 'categories', cat) > 0" class="lib-n">{{ facetCount('aso', 'categories', cat) }}</span>
                  </button>
                </template>

                <!-- PLAYBOOKS & DIRECTIONS category pills -->
                <template v-else>
                  <button
                    type="button"
                    role="tab"
                    class="lib-dock-tab"
                    :aria-selected="activeTab === 'playbooks' && !selectedCat"
                    @click="selectEditorialMode('playbooks', '')"
                  >
                    <span class="lib-tab-label" data-label="实战指南">实战指南</span>
                    <span
                      class="lib-n lib-dock-count"
                      :class="{
                        'is-pending': metaLoading && !(meta?.counts?.playbooks),
                        'is-empty': !metaLoading && !(meta?.counts?.playbooks),
                      }"
                      :aria-hidden="!(meta?.counts?.playbooks) ? 'true' : undefined"
                    >{{ meta?.counts?.playbooks || '' }}</span>
                  </button>
                  <button
                    type="button"
                    role="tab"
                    class="lib-dock-tab"
                    :aria-selected="activeTab === 'directions'"
                    @click="selectEditorialMode('directions', '')"
                  >
                    <span class="lib-tab-label" data-label="方向参考">方向参考</span>
                    <span
                      class="lib-n lib-dock-count"
                      :class="{
                        'is-pending': metaLoading && !(meta?.counts?.directions),
                        'is-empty': !metaLoading && !(meta?.counts?.directions),
                      }"
                      :aria-hidden="!(meta?.counts?.directions) ? 'true' : undefined"
                    >{{ meta?.counts?.directions || '' }}</span>
                  </button>
                  <template v-if="activeTab === 'playbooks' && allCategories.length">
                    <span class="lib-dock-sep" aria-hidden="true" />
                    <button
                      v-for="cat in allCategories"
                      :key="cat"
                      type="button"
                      role="tab"
                      class="lib-dock-tab"
                      :aria-selected="selectedCat === cat"
                      @click="selectCategory(cat)"
                    >
                      <span class="lib-tab-label" :data-label="cat">{{ cat }}</span>
                    </button>
                  </template>
                </template>
              </div>
            </div>

            <div class="lib-dock-right">
              <div class="lib-search" :class="{ 'is-ai-armed': aiSearchMode }">
                <svg class="lib-search-ic" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true">
                  <circle cx="7" cy="7" r="4.6" />
                  <path d="m10.6 10.6 3 3" />
                </svg>
                <input
                  ref="searchInputRef"
                  v-model="searchInput"
                  type="search"
                  class="lib-search-in"
                  aria-label="搜索案例"
                  data-test="library-search-input"
                  :placeholder="aiSearchMode ? '描述想法，回车同时 AI 搜索…' : searchPlaceholder"
                  autocomplete="off"
                  spellcheck="false"
                  @keydown.enter.prevent="commitSearchNow"
                >
                <button
                  v-if="searchInput"
                  type="button"
                  class="lib-search-clr"
                  aria-label="清空搜索"
                  @click="clearSearch"
                >
                  ×
                </button>
                <span class="lib-search-div" aria-hidden="true" />
                <button
                  type="button"
                  class="lib-ai-chip"
                  :class="{ 'is-active': aiSearchMode }"
                  :aria-pressed="aiSearchMode"
                  data-test="library-ai-search-toggle"
                  :title="aiSearchMode ? 'AI 搜索已开启，点击关闭并恢复普通搜索' : '开启 AI 搜索（按量从账户永久余额扣费）'"
                  @click="handleAISearchToggle"
                >
                  <span v-if="aiSearchMode" class="lib-ai-chip-dot" aria-hidden="true" />
                  <svg v-else class="lib-ai-chip-ic" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                    <defs>
                      <linearGradient id="libAiChipGrad" x1="2" y1="2" x2="14" y2="14" gradientUnits="userSpaceOnUse">
                        <stop offset="0%" stop-color="#e2e8f0" />
                        <stop offset="50%" stop-color="#7dd3fc" />
                        <stop offset="100%" stop-color="#c4b5fd" />
                      </linearGradient>
                    </defs>
                    <path
                      class="lib-ai-chip-star"
                      d="M7 1.8c.2 2.85 1.45 4.1 4.3 4.3-2.85.2-4.1 1.45-4.3 4.3-.2-2.85-1.45-4.1-4.3-4.3 2.85-.2 4.1-1.45 4.3-4.3Z"
                    />
                    <path
                      class="lib-ai-chip-sub"
                      d="M12.2 9.4c.12 1.32.68 1.88 2 2-1.32.12-1.88.68-2 2-.12-1.32-.68-1.88-2-2 1.32-.12 1.88-.68 2-2Z"
                    />
                  </svg>
                  <span>AI</span>
                </button>
              </div>

              <button
                type="button"
                class="lib-fbtn lib-fav-toggle"
                :class="{ 'is-fav-active': favoritesOnly }"
                :aria-pressed="favoritesOnly"
                data-test="library-favorites-toggle"
                aria-label="查看当前频道已收藏的灵感"
                title="查看当前频道已收藏的灵感"
                @click="toggleFavoritesOnly"
              >
                <svg class="lib-fav-ic" viewBox="0 0 18 18" fill="none" aria-hidden="true">
                  <path
                    d="M9 2.35l1.92 3.9 4.3.62-3.11 3.03.74 4.28L9 12.16l-3.85 2.02.74-4.28-3.11-3.03 4.3-.62L9 2.35Z"
                    :fill="favoritesOnly ? 'currentColor' : 'none'"
                    stroke="currentColor"
                    stroke-width="1.5"
                    stroke-linejoin="round"
                  />
                </svg>
                <span>收藏</span>
                <b v-if="channelFavoriteCount > 0" class="lib-fbtn-badge">{{ channelFavoriteCount }}</b>
              </button>

              <button
                type="button"
                class="lib-fbtn"
                :class="{ 'has-active': activeFilterCount > 0 }"
                :aria-expanded="filterOpen"
                aria-haspopup="true"
                data-test="library-filter-toggle"
                @click="filterOpen = !filterOpen"
              >
                <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true">
                  <path d="M2.5 4.5h11M4.5 8h7M6.5 11.5h3" />
                </svg>
                <span>{{ aiSearchMode ? '筛选与约束' : '筛选' }}</span>
                <b v-if="activeFilterCount > 0" class="lib-fbtn-badge">{{ activeFilterCount }}</b>
              </button>
            </div>
          </header>

          <!-- Upstream-inspired Popover Filter Panel (.lib-fp) -->
          <div v-if="filterOpen" class="lib-fp" role="dialog" aria-label="多维筛选面板">
            <template v-if="aiSearchMode">
              <div v-for="group in constraintGroups" :key="group.key" class="lib-fp-group">
                <h3>{{ group.label }}</h3>
                <div class="lib-pills" role="group" :aria-label="group.label">
                  <button
                    v-for="[value, label] in group.options"
                    :key="value"
                    type="button"
                    class="lib-pill"
                    :aria-pressed="constraints[group.key].includes(value)"
                    @click="toggleConstraint(constraints[group.key], value)"
                  >{{ label }}</button>
                </div>
              </div>
              <div class="lib-fp-group">
                <button class="lib-mini-pill is-solid" type="button" :disabled="aiLoading" @click="applyAIConstraints">
                  {{ searchInput.trim().length >= 2 ? '按条件 AI 搜索（按量付费）' : '输入需求后按回车搜索' }}
                </button>
              </div>
            </template>
            <!-- SKILLS Filters -->
            <template v-if="activeTab === 'skills'">
              <div class="lib-fp-group">
                <h3>推荐范围</h3>
                <div class="lib-seg" role="group" aria-label="推荐范围">
                  <button
                    type="button"
                    :aria-pressed="!selectedBadge && !abOnly && !hasVideoOnly"
                    @click="setSkillScope('all')"
                  >
                    <span>全部实测</span>
                  </button>
                  <button
                    type="button"
                    :aria-pressed="selectedBadge === '值得装'"
                    @click="setSkillScope('worth')"
                  >
                    <i class="lib-dot-ok" />
                    <span>精选推荐</span>
                    <span v-if="facetCount('skills', 'badges', '值得装') > 0" class="lib-n">{{ facetCount('skills', 'badges', '值得装') }}</span>
                  </button>
                  <button
                    type="button"
                    :aria-pressed="abOnly"
                    @click="toggleAbOnly"
                  >
                    <span>有 ON/OFF 对比</span>
                  </button>
                  <button
                    type="button"
                    :aria-pressed="hasVideoOnly"
                    @click="toggleHasVideo"
                  >
                    <span>含动态片</span>
                  </button>
                </div>
              </div>

              <div v-if="domainTagFacets.length" class="lib-fp-group">
                <h3>适用场景<em>按创作方向筛选</em></h3>
                <div class="lib-pills">
                  <button
                    v-for="tag in domainTagFacets"
                    :key="tag"
                    type="button"
                    class="lib-pill"
                    :aria-pressed="selectedTag === tag"
                    @click="toggleTag(tag)"
                  >
                    <span>{{ tag }}</span>
                    <span v-if="facetCount('skills', 'domain_tags', tag) > 0" class="lib-n">{{ facetCount('skills', 'domain_tags', tag) }}</span>
                  </button>
                </div>
              </div>

              <div class="lib-fp-group">
                <h3>排序方式</h3>
                <div class="lib-seg" role="group" aria-label="排序方式">
                  <button type="button" :aria-pressed="!selectedSort || selectedSort === 'default'" @click="selectSort('')">综合推荐</button>
                  <button type="button" :aria-pressed="selectedSort === 'stars'" @click="selectSort('stars')">GitHub Star 最高</button>
                  <button type="button" :aria-pressed="selectedSort === 'video_first'" @click="selectSort('video_first')">优先 60fps 动效</button>
                </div>
              </div>
            </template>

            <!-- ADS Filters -->
            <template v-else-if="activeTab === 'ads'">
              <div class="lib-fp-group">
                <h3>内容形态 &amp; 来源轨道</h3>
                <div class="lib-pills">
                  <button type="button" class="lib-pill" :aria-pressed="selectedKind === 'video'" @click="toggleKind('video')">
                    <span>视频原片</span>
                    <span v-if="facetCount('ads', 'kinds', 'video') > 0" class="lib-n">{{ facetCount('ads', 'kinds', 'video') }}</span>
                  </button>
                  <button type="button" class="lib-pill" :aria-pressed="selectedKind === 'photo'" @click="toggleKind('photo')">
                    <span>图文轮播</span>
                    <span v-if="facetCount('ads', 'kinds', 'photo') > 0" class="lib-n">{{ facetCount('ads', 'kinds', 'photo') }}</span>
                  </button>
                  <button
                    v-for="plat in platformFacets"
                    :key="plat"
                    type="button"
                    class="lib-pill"
                    :aria-pressed="selectedPlatform === plat"
                    @click="togglePlatform(plat)"
                  >
                    <span>{{ platformLabel(plat) }}</span>
                    <span v-if="facetCount('ads', 'platforms', plat) > 0" class="lib-n">{{ facetCount('ads', 'platforms', plat) }}</span>
                  </button>
                </div>
              </div>

              <div v-if="styleTierFacets.length" class="lib-fp-group">
                <h3>拍摄手法</h3>
                <div class="lib-pills">
                  <button
                    v-for="st in styleTierFacets"
                    :key="st"
                    type="button"
                    class="lib-pill"
                    :aria-pressed="selectedKind === st"
                    @click="toggleKind(st)"
                  >
                    <span>{{ styleTierLabel(st) }}</span>
                    <span v-if="facetCount('ads', 'style_tiers', st) > 0" class="lib-n">{{ facetCount('ads', 'style_tiers', st) }}</span>
                  </button>
                </div>
              </div>

              <div v-if="allCategories.length" class="lib-fp-group">
                <h3>全部行业垂类<em>共 {{ allCategories.length }} 个赛道</em></h3>
                <div class="lib-pills">
                  <button
                    v-for="cat in allCategories"
                    :key="cat"
                    type="button"
                    class="lib-pill"
                    :aria-pressed="selectedCat === cat"
                    @click="selectCategory(selectedCat === cat ? '' : cat)"
                  >
                    <span>{{ cat }}</span>
                    <span v-if="facetCount('ads', 'categories', cat) > 0" class="lib-n">{{ facetCount('ads', 'categories', cat) }}</span>
                  </button>
                </div>
              </div>

              <div class="lib-fp-group">
                <h3>排序方式</h3>
                <div class="lib-seg" role="group" aria-label="排序方式">
                  <button type="button" :aria-pressed="!selectedSort || selectedSort === 'default'" @click="selectSort('')">综合推荐</button>
                  <button type="button" :aria-pressed="selectedSort === 'plays'" @click="selectSort('plays')">播放量最高</button>
                  <button type="button" :aria-pressed="selectedSort === 'days'" @click="selectSort('days')">常青连投最久</button>
                </div>
              </div>
            </template>

            <!-- ASO Filters -->
            <template v-else-if="activeTab === 'aso'">
              <div class="lib-fp-group">
                <h3>商店页视觉色调</h3>
                <div class="lib-seg" role="group" aria-label="视觉色调">
                  <button type="button" :aria-pressed="!selectedTone" @click="selectTone('')">全部色调</button>
                  <button
                    v-for="tone in orderedTones"
                    :key="tone"
                    type="button"
                    :aria-pressed="selectedTone === tone"
                    @click="selectTone(selectedTone === tone ? '' : tone)"
                  >
                    <span>{{ toneLabel(tone) }}</span>
                    <span v-if="facetCount('aso', 'tones', tone) > 0" class="lib-n">{{ facetCount('aso', 'tones', tone) }}</span>
                  </button>
                </div>
              </div>

              <div v-if="allCategories.length" class="lib-fp-group">
                <h3>全部应用赛道<em>共 {{ allCategories.length }} 个品类</em></h3>
                <div class="lib-pills">
                  <button
                    v-for="cat in allCategories"
                    :key="cat"
                    type="button"
                    class="lib-pill"
                    :aria-pressed="selectedCat === cat"
                    @click="selectCategory(selectedCat === cat ? '' : cat)"
                  >
                    <span>{{ cat }}</span>
                    <span v-if="facetCount('aso', 'categories', cat) > 0" class="lib-n">{{ facetCount('aso', 'categories', cat) }}</span>
                  </button>
                </div>
              </div>

              <div class="lib-fp-group">
                <h3>排序方式</h3>
                <div class="lib-seg" role="group" aria-label="排序方式">
                  <button type="button" :aria-pressed="!selectedSort || selectedSort === 'default'" @click="selectSort('')">综合推荐</button>
                  <button type="button" :aria-pressed="selectedSort === 'rev'" @click="selectSort('rev')">月流水最高</button>
                  <button type="button" :aria-pressed="selectedSort === 'dl'" @click="selectSort('dl')">下载最高</button>
                  <button type="button" :aria-pressed="selectedSort === 'rat'" @click="selectSort('rat')">评分最高</button>
                </div>
              </div>
            </template>

            <!-- PLAYBOOKS & DIRECTIONS Filters -->
            <template v-else>
              <div class="lib-fp-group">
                <h3>适用场景</h3>
                <div class="lib-pills">
                  <button
                    type="button"
                    class="lib-pill"
                    :aria-pressed="selectedTag === 'domestic_direct'"
                    @click="toggleTag('domestic_direct')"
                  >
                    国内直用
                  </button>
                  <button
                    type="button"
                    class="lib-pill"
                    :aria-pressed="selectedTag === 'cross_channel_method'"
                    @click="toggleTag('cross_channel_method')"
                  >
                    方法论迁移
                  </button>
                </div>
              </div>

              <div v-if="allCategories.length" class="lib-fp-group">
                <h3>专题分类</h3>
                <div class="lib-pills">
                  <button
                    v-for="cat in allCategories"
                    :key="cat"
                    type="button"
                    class="lib-pill"
                    :aria-pressed="selectedCat === cat"
                    @click="selectCategory(selectedCat === cat ? '' : cat)"
                  >
                    <span>{{ cat }}</span>
                    <span v-if="facetCount(activeTab, 'categories', cat) > 0" class="lib-n">{{ facetCount(activeTab, 'categories', cat) }}</span>
                  </button>
                </div>
              </div>
            </template>

            <div class="lib-fp-foot">
              <span>{{ listLoading && !items.length ? '筛选中…' : `当前命中 ${total} 条` }}</span>
              <button v-if="hasAnyFilter" type="button" class="lib-fp-reset" @click="clearAllFilters">
                清除筛选
              </button>
            </div>
          </div>
        </div>

        <!-- AI Search Balance Confirmation Dialog -->
        <Teleport to="body">
          <div
            v-if="aiConfirmOpen"
            class="lib-ai-modal-backdrop"
            role="presentation"
            data-test="library-ai-confirm-backdrop"
            @mousedown="onAIConfirmBackdropMouseDown"
            @click="onAIConfirmBackdropClick"
          >
            <div
              class="lib-ai-modal"
              role="dialog"
              aria-modal="true"
              aria-label="开启 AI 搜索确认"
              data-test="library-ai-confirm"
              @mousedown.stop
              @click.stop
            >
              <div class="lib-ai-modal-head">
                <span class="lib-ai-modal-ic" aria-hidden="true">
                  <svg viewBox="0 0 28 28" fill="none">
                    <defs>
                      <linearGradient id="libAiModalGrad" x1="3" y1="3" x2="25" y2="25" gradientUnits="userSpaceOnUse">
                        <stop offset="0%" stop-color="#6ee7b7" />
                        <stop offset="55%" stop-color="#38bdf8" />
                        <stop offset="100%" stop-color="#a78bfa" />
                      </linearGradient>
                    </defs>
                    <circle cx="12.5" cy="12.5" r="7.4" stroke="url(#libAiModalGrad)" stroke-width="1.8" />
                    <path d="M18.1 18.1L23.4 23.4" stroke="url(#libAiModalGrad)" stroke-width="2" stroke-linecap="round" />
                    <path
                      d="M12.5 7.7c.2 2.9 1.4 4.1 4.3 4.3-2.9.2-4.1 1.4-4.3 4.3-.2-2.9-1.4-4.1-4.3-4.3 2.9-.2 4.1-1.4 4.3-4.3Z"
                      fill="url(#libAiModalGrad)"
                    />
                    <path
                      d="M21.8 4.2c.1 1.25.65 1.8 1.9 1.9-1.25.1-1.8.65-1.9 1.9-.1-1.25-.65-1.8-1.9-1.9 1.25-.1 1.8-.65 1.9-1.9Z"
                      fill="#6ee7b7"
                    />
                  </svg>
                </span>
                <div class="lib-ai-modal-titles">
                  <h3>开启 AI 搜索</h3>
                  <span>自然语言理解 · 跨全库精准匹配</span>
                </div>
              </div>
              <p class="lib-ai-modal-desc">
                开启后，在搜索框输入想法并按<strong>回车</strong>，将调用 AI 理解自然语言并在当前筛选范围（或全库）内精准匹配案例；未按回车或关闭时保持普通免费搜索。
              </p>
              <p class="lib-ai-modal-note">
                费用与 AI 导演一致，按实际用量从<strong>账户永久余额</strong>扣除（单次通常不到 1 分钱）；余额不足时自动切回免费智能匹配。本机确认一次后将自动记住，后续点击 AI 按钮即可直接开关。
              </p>
              <div class="lib-ai-modal-actions">
                <button
                  type="button"
                  class="lib-ai-confirm-btn"
                  data-test="library-ai-confirm-cancel"
                  @click="aiConfirmOpen = false"
                >
                  取消
                </button>
                <button
                  type="button"
                  class="lib-ai-confirm-btn is-primary"
                  data-test="library-ai-confirm-accept"
                  @click="confirmEnableAISearch"
                >
                  确认开启
                </button>
              </div>
            </div>
          </div>
        </Teleport>

        <!-- Active Filter Chips Strip (Whisper-quiet, only visible when filters or search are active) -->
        <div v-if="activeFilterChips.length" class="lib-act" aria-label="生效中的筛选条件">
          <button
            v-for="chip in activeFilterChips"
            :key="chip.key"
            type="button"
            class="lib-act-chip"
            @click="chip.remove()"
          >
            <span>{{ chip.label }}</span>
            <span class="lib-act-x" aria-hidden="true">×</span>
          </button>
          <button type="button" class="lib-act-clear" @click="clearAllFilters">清除全部</button>
          <span v-if="!aiViewActive" class="lib-act-total">共 {{ total }} 条</span>
        </div>

        <!-- Minimal AI Search Result Status Strip (Only visible once user actually runs AI search) -->
        <div
          v-if="aiViewActive"
          class="lib-ai-bar"
          data-test="library-ai-search-bar"
          aria-live="polite"
        >
          <button
            type="button"
            class="lib-ai-back"
            data-test="library-ai-back"
            @click="exitAISearchResults"
          >
            <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M10 3.5L5.5 8 10 12.5" />
            </svg>
            <span>返回全部</span>
          </button>

          <span class="lib-ai-bar-sep" aria-hidden="true" />

          <div class="lib-ai-bar-info">
            <span v-if="aiLoading" class="lib-ai-bar-loading">
              <span class="lib-spinner" aria-hidden="true" />
              <span>AI 正在{{ hasStructuredFilters ? '当前筛选范围内' : '' }}匹配相关案例…</span>
            </span>
            <template v-else-if="aiResult">
              <span class="lib-ai-bar-tag">
                {{ aiResult.mode === 'ai_rerank' ? 'AI 搜索' : '智能匹配' }}
              </span>
              <span v-if="aiResult.filtered" class="lib-ai-bar-scope">当前筛选范围内</span>
              <span class="lib-ai-bar-summary">{{ aiResult.summary }}</span>
              <span v-if="aiCostLabel" class="lib-ai-bar-cost" data-test="library-ai-cost">{{ aiCostLabel }}</span>
              <span v-if="aiResult.billing_note" class="lib-ai-bar-note" data-test="library-ai-billing-note">
                {{ aiResult.billing_note }}
              </span>
            </template>
            <span v-else-if="aiError" class="lib-ai-bar-err">{{ aiError }}</span>
          </div>

          <div class="lib-ai-bar-actions">
            <div v-if="!hasStructuredFilters && !aiLoading" class="lib-ai-scope-seg" role="group" aria-label="AI 搜索范围">
              <button
                type="button"
                class="lib-ai-scope-opt"
                :class="{ 'is-active': aiScope === 'all' }"
                @click="switchAIScope('all')"
              >
                全库
              </button>
              <button
                type="button"
                class="lib-ai-scope-opt"
                :class="{ 'is-active': aiScope === 'current' }"
                @click="switchAIScope('current')"
              >
                当前频道
              </button>
            </div>
            <button
              type="button"
              class="lib-ai-reset"
              data-test="library-ai-reset"
              @click="resetAllSearchAndFilters"
            >
              重置
            </button>
          </div>
        </div>

        <div v-if="aiResult && !aiLoading && !aiError" class="lib-result-actions">
          <span v-for="value in aiResult.applied_constraints" :key="value">{{ constraintLabel(value) }}</span>
          <button
            v-if="(aiResult.compare_ids?.length ?? 0) >= 2"
            type="button"
            class="lib-mini-pill is-solid"
            data-test="library-compare-recommendations"
            @click="compareRecommendations"
          >一键打开对比看板</button>
        </div>
        <LibraryExcludedBanner
          :warnings="aiViewActive ? (aiLoading || aiError ? [] : aiResult?.excluded_warnings ?? []) : searchWarnings"
          :picked="pickedIds"
          @open-item="openDetail"
          @add-compare="toggleCompare($event, 'skills')"
        />

        <!-- AI Search Native Gallery View (Reuses standard full-size gallery cards) -->
        <template v-if="aiViewActive">
          <section v-if="aiError" class="lib-empty-panel">
            <h2>AI 搜索暂时不可用</h2>
            <p>{{ aiError }}</p>
            <div class="lib-empty-actions">
              <button type="button" class="lib-mini-pill is-solid" @click="runAISearchNow">
                重试
              </button>
              <button type="button" class="lib-mini-pill" @click="exitAISearchResults">
                返回全部
              </button>
            </div>
          </section>

          <section v-else-if="aiLoading" aria-label="AI 正在搜索" class="lib-skel-wrap">
            <div class="lib-skills-grid">
              <div v-for="n in 6" :key="n" class="lib-skel-item">
                <div class="lib-skel-box" />
                <i class="w-45" />
                <i class="w-90" />
                <i class="w-72" />
              </div>
            </div>
          </section>

          <section v-else-if="aiResult && !aiResult.items.length" class="lib-empty-panel" data-test="library-ai-empty">
            <h2>{{ aiResult.filtered ? '当前筛选范围内未找到匹配案例' : '未找到直接匹配的案例' }}</h2>
            <p>{{ aiResult.summary || '可放宽筛选条件，或换个说法重新搜索。' }}</p>
            <div class="lib-empty-actions">
              <button v-if="hasStructuredFilters" type="button" class="lib-mini-pill is-solid" @click="clearFiltersAndRerunAI">
                清除筛选并重搜
              </button>
              <button type="button" class="lib-mini-pill" @click="resetAllSearchAndFilters">
                返回全部作品
              </button>
            </div>
          </section>

          <section
            v-else-if="aiResult && aiResult.items.length"
            class="lib-skills-grid"
            data-test="library-ai-results-grid"
            aria-label="AI 搜索结果画廊"
          >
            <article
              v-for="(rec, idx) in aiResult.items"
              :key="`ai-${rec.tab}-${rec.item.id}`"
              class="lib-cd"
              :data-test="`library-ai-card-${rec.item.id}`"
            >
              <div class="lib-tw" @click="handleSelectRecommendedItem(rec.item.id, rec.tab)">
                <div v-if="rec.tab === 'aso'" class="lib-aso-row lib-ai-aso-row">
                  <div
                    v-for="(shot, sIdx) in asoShowcaseThumbs(rec.item).slice(0, 3)"
                    :key="`${rec.item.id}-s-${sIdx}`"
                    class="lib-aso-phone"
                  >
                    <LibraryMedia :src="shot" :alt="`${cardHeading(rec.item, 'aso')} ${sIdx + 1}`" fit="cover" position="top center" />
                  </div>
                </div>
                <LibraryLiveTile
                  v-else
                  :poster="cardPreviewImage(rec.item, rec.tab)"
                  :video-src="rec.tab === 'skills' ? skillLoopVideo(rec.item) : rec.tab === 'ads' ? adPreviewVideo(rec.item) : ''"
                  :alt="cardHeading(rec.item, rec.tab)"
                  :mode="rec.tab === 'skills' ? 'viewport' : 'hover'"
                  fit="cover"
                  :position="rec.tab === 'ads' ? 'center 22%' : 'top center'"
                  :eager="idx < 6"
                />
                <span v-if="aiScope === 'all' && !aiResult.filtered" class="lib-ai-card-ch">
                  {{ aiTabLabel(rec.tab) }}
                </span>
                <button
                  type="button"
                  class="lib-card-fav"
                  :class="{ 'is-active': isFavorite(rec.item.id) }"
                  :aria-pressed="isFavorite(rec.item.id)"
                  :aria-label="isFavorite(rec.item.id) ? '取消收藏' : '加入收藏'"
                  :title="isFavorite(rec.item.id) ? '取消收藏' : '加入个人灵感收藏'"
                  :data-test="`card-fav-${rec.item.id}`"
                  @click.stop="handleToggleFavorite(rec.item.id)"
                >
                  {{ isFavorite(rec.item.id) ? '★' : '☆' }}
                </button>
              </div>

              <div class="lib-meta">
                <div class="lib-meta-head">
                  <h3 class="lib-meta-title" @click="handleSelectRecommendedItem(rec.item.id, rec.tab)">
                    <span class="lib-name">{{ cardHeading(rec.item, rec.tab) }}</span>
                    <span v-if="rec.tab === 'skills' && isRecommendedBadge(rec.item)" class="lib-dot-rec" title="精选推荐" aria-label="精选推荐" />
                    <small v-if="formatItemStat(rec.item, rec.tab)" class="lib-stars">
                      {{ formatItemStat(rec.item, rec.tab) }}
                    </small>
                  </h3>
                  <div class="lib-meta-actions">
                    <button
                      type="button"
                      class="lib-ab-btn"
                      @click.stop="handleSelectRecommendedItem(rec.item.id, rec.tab)"
                    >
                      <svg v-if="rec.tab === 'skills' && hasSkillCompareMedia(rec.item)" class="lib-ab-ic" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
                        <rect x="2" y="3" width="12" height="10" rx="2" />
                        <path d="M8 3v10" />
                      </svg>
                      <span>{{ rec.tab === 'skills' && hasSkillCompareMedia(rec.item) ? '看对比' : '看详情' }}</span>
                    </button>
                    <button
                      type="button"
                      class="lib-copy-ic-btn"
                      title="一键复制给 AI 使用"
                      :aria-label="`复制 ${cardHeading(rec.item, rec.tab)} 给 AI`"
                      @click.stop="quickCopyAI(rec.item, rec.tab)"
                    >
                      <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                        <rect x="5.5" y="5.5" width="8" height="8" rx="1.8" />
                        <path d="M10.5 5.3V4.4a1.8 1.8 0 0 0-1.8-1.8H4.4a1.8 1.8 0 0 0-1.8 1.8v4.3a1.8 1.8 0 0 0 1.8 1.8h.9" />
                      </svg>
                    </button>
                  </div>
                </div>
                <div v-if="rec.card_tier || rec.flags?.length" class="lib-rec-data">
                  <strong v-if="rec.card_tier">官方 {{ rec.card_tier }} 级</strong>
                  <span v-for="flag in rec.flags" :key="flag">{{ flag }}</span>
                </div>
                <p class="lib-meta-desc">{{ rec.reason }}</p>
                <p v-if="rec.constraint_warnings?.length || rec.avoid_note" class="lib-rec-caution">
                  {{ rec.constraint_warnings?.join(' · ') || '避坑提醒 · ' + rec.avoid_note }}
                </p>
                <p v-if="rec.how_to_use" class="lib-ai-card-tip">{{ rec.how_to_use }}</p>
              </div>
            </article>
          </section>
        </template>

        <!-- Regular Gallery View -->
        <template v-else>
          <!-- Error State -->
          <section v-if="listError && !items.length" class="lib-empty-panel">
            <h2>加载素材列表失败</h2>
            <p>{{ listError }}</p>
            <button type="button" class="lib-mini-pill is-solid" @click="fetchItems(1, false)">
              重试加载
            </button>
          </section>

        <!-- Loading Skeletons matching each channel geometry -->
        <section v-else-if="(listLoading || !hasLoadedList) && !items.length" aria-label="正在加载素材" class="lib-skel-wrap">
          <div v-if="activeTab === 'ads'" class="lib-ads-grid">
            <div v-for="n in 10" :key="n" class="lib-skel-item is-ad">
              <div class="lib-skel-box" />
              <i class="w-45" />
              <i class="w-80" />
            </div>
          </div>
          <div v-else-if="activeTab === 'aso'" class="lib-aso-grid">
            <div v-for="n in 6" :key="n" class="lib-skel-item is-aso">
              <div class="lib-skel-box" />
              <i class="w-45" />
              <i class="w-80" />
            </div>
          </div>
          <div v-else class="lib-skills-grid">
            <div v-for="n in 9" :key="n" class="lib-skel-item">
              <div class="lib-skel-box" />
              <i class="w-45" />
              <i class="w-90" />
              <i class="w-72" />
            </div>
          </div>
        </section>

        <!-- Empty Filtered Result -->
        <section v-else-if="favoritesOnly && !favoritesHydrating && !displayedItems.length" class="lib-empty-panel" data-test="library-favorites-empty">
          <h2>当前频道还没有收藏</h2>
          <p>逛图库时点卡片右上角的 ☆ 星标即可加入个人待用池，方便批量做图、拍同款或装 Skill。</p>
          <button type="button" class="lib-mini-pill is-solid" @click="favoritesOnly = false">
            返回全部作品
          </button>
        </section>

        <section v-else-if="hasLoadedList && !listLoading && !favoritesHydrating && !displayedItems.length" class="lib-empty-panel">
          <h2>没有匹配的素材</h2>
          <p>换一个关键词，或者清除当前筛选条件浏览全部实测作品。</p>
          <button type="button" class="lib-mini-pill is-solid" @click="clearAllFilters">
            清除筛选
          </button>
        </section>

        <!-- CHANNEL 1: SKILLS — Upstream 1:1 Gallery (3-col / 4-col wide, live looping MP4, crisp name + star + 看对比 + verdict) -->
        <section v-else-if="activeTab === 'skills'" class="lib-skills-grid" aria-label="设计 Skill 实测画廊">
          <article
            v-for="(item, idx) in displayedItems"
            :key="`skills-${item.id}`"
            class="lib-cd"
          >
            <div class="lib-tw" @click="openDetail(item.id)">
              <LibraryLiveTile
                :poster="cardPreviewImage(item, 'skills')"
                :video-src="skillLoopVideo(item)"
                :alt="cardHeading(item, 'skills')"
                mode="viewport"
                fit="cover"
                position="top center"
                :eager="idx < 8"
              />
              <button
                type="button"
                class="lib-card-fav"
                :class="{ 'is-active': isFavorite(item.id) }"
                :aria-pressed="isFavorite(item.id)"
                :aria-label="isFavorite(item.id) ? '取消收藏' : '加入收藏'"
                :title="isFavorite(item.id) ? '取消收藏' : '加入个人灵感收藏'"
                :data-test="`card-fav-${item.id}`"
                @click.stop="handleToggleFavorite(item.id)"
              >
                {{ isFavorite(item.id) ? '★' : '☆' }}
              </button>
            </div>

            <div class="lib-meta" @click="openDetail(item.id)">
              <div class="lib-meta-head">
                <h3 class="lib-meta-title">
                  <span class="lib-name">{{ cardHeading(item, 'skills') }}</span>
                  <i v-if="isRecommendedBadge(item)" class="lib-fd" title="实测精选" />
                  <small v-if="formatStarCount(item.stars)" class="lib-stars" :title="item.repo ? `GitHub Stars · ${item.repo}` : 'GitHub Stars'">
                    <span class="lib-star-ic" aria-hidden="true">★</span>{{ formatStarCount(item.stars) }}
                  </small>
                </h3>

                <div class="lib-meta-actions" @click.stop>
                  <button
                    type="button"
                    class="lib-pick-btn"
                    :aria-pressed="pickedIds.includes(item.id)"
                    :disabled="pickedIds.length >= 6 && !pickedIds.includes(item.id)"
                    :aria-label="`${pickedIds.includes(item.id) ? '移出对比' : '加入对比'} ${cardHeading(item, 'skills')}`"
                    @click="toggleCompare(item, 'skills')"
                  >{{ pickedIds.includes(item.id) ? '已选' : '+ 对比' }}</button>
                  <button
                    type="button"
                    class="lib-ab-btn"
                    :aria-label="`查看 ${cardHeading(item, 'skills')} 的对比实测`"
                    @click="openDetail(item.id)"
                  >
                    <svg v-if="hasSkillCompareMedia(item)" class="lib-ab-ic" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true">
                      <rect x="2" y="3" width="12" height="10" rx="2" />
                      <path d="M8 3v10" />
                    </svg>
                    <span>{{ hasSkillCompareMedia(item) ? '看对比' : '看详情' }}</span>
                  </button>
                  <button
                    v-if="playgroundEnabled"
                    type="button"
                    class="lib-copy-ic-btn"
                    title="在 AI 实验室网页试跑"
                    :aria-label="`在网页工坊试跑 ${cardHeading(item, 'skills')}`"
                    data-test="card-try-playground-btn"
                    @click="quickTryInPlayground(item, 'skills')"
                  >
                    <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <path d="M5 3.6l7.2 4.4L5 12.4V3.6z" />
                    </svg>
                  </button>
                  <button
                    type="button"
                    class="lib-copy-ic-btn"
                    title="一键复制给 AI 使用"
                    :aria-label="`复制 ${cardHeading(item, 'skills')} 给 AI`"
                    @click="quickCopyAI(item, 'skills')"
                  >
                    <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <rect x="5.5" y="5.5" width="8" height="8" rx="1.8" />
                      <path d="M10.5 5.3V4.4a1.8 1.8 0 0 0-1.8-1.8H4.4a1.8 1.8 0 0 0-1.8 1.8v4.3a1.8 1.8 0 0 0 1.8 1.8h.9" />
                    </svg>
                  </button>
                </div>
              </div>

              <p v-if="itemSummary(item)" class="lib-meta-desc">
                {{ itemSummary(item) }}
              </p>
            </div>
          </article>
        </section>

        <!-- CHANNEL 2: ADS — Clean 9:16 Vertical Cards with hover MP4 preview & crisp metadata below -->
        <section v-else-if="activeTab === 'ads'" class="lib-ads-grid" aria-label="爆款广告视觉墙">
          <article
            v-for="(item, idx) in displayedItems"
            :key="`ads-${item.id}`"
            class="lib-cd lib-ad-cd"
          >
            <div class="lib-tw is-portrait" @click="openDetail(item.id)">
              <LibraryLiveTile
                :poster="cardPreviewImage(item, 'ads')"
                :video-src="adPreviewVideo(item)"
                :alt="cardHeading(item, 'ads')"
                mode="hover"
                fit="cover"
                position="center"
                :eager="idx < 8"
              />
              <span v-if="badgeDisplayLabel(item, 'ads')" class="lib-corner-pill">
                {{ badgeDisplayLabel(item, 'ads') }}
              </span>
              <button
                type="button"
                class="lib-card-fav"
                :class="{ 'is-active': isFavorite(item.id) }"
                :aria-pressed="isFavorite(item.id)"
                :aria-label="isFavorite(item.id) ? '取消收藏' : '加入收藏'"
                :data-test="`card-fav-${item.id}`"
                @click.stop="handleToggleFavorite(item.id)"
              >
                {{ isFavorite(item.id) ? '★' : '☆' }}
              </button>
            </div>

            <div class="lib-meta" @click="openDetail(item.id)">
              <div class="lib-ad-subline">
                <span v-if="formatItemStat(item, 'ads')" class="lib-ad-metric">{{ formatItemStat(item, 'ads') }}</span>
                <span v-if="item.platform" class="lib-ad-tag">{{ platformLabel(item.platform) }}</span>
                <span v-if="item.style_tier" class="lib-ad-tag">{{ styleTierLabel(item.style_tier) }}</span>
              </div>
              <h3 class="lib-ad-heading">{{ cardHeading(item, 'ads') }}</h3>
              <p v-if="itemSummary(item)" class="lib-meta-desc is-2line">{{ itemSummary(item) }}</p>
            </div>
          </article>
        </section>

        <!-- CHANNEL 3: ASO — 3-Phone Showcase Stage -->
        <section v-else-if="activeTab === 'aso'" class="lib-aso-grid" aria-label="畅销 App 商店页三连屏展台">
          <article
            v-for="item in displayedItems"
            :key="`aso-${item.id}`"
            class="lib-cd lib-aso-cd"
          >
            <div class="lib-tw is-aso" @click="openDetail(item.id)">
              <div v-if="asoShowcaseThumbs(item).length" class="lib-phone-trio">
                <div
                  v-for="(thumb, idx) in asoShowcaseThumbs(item)"
                  :key="thumb"
                  class="lib-phone-slot"
                  :class="`is-slot-${idx}`"
                >
                  <LibraryMedia :src="thumb" :alt="`${cardHeading(item, 'aso')} 第 ${idx + 1} 屏`" fit="cover" position="top center" />
                </div>
              </div>
              <div v-else class="lib-phone-empty">暂无商店页截屏</div>
              <button
                type="button"
                class="lib-card-fav"
                :class="{ 'is-active': isFavorite(item.id) }"
                :aria-pressed="isFavorite(item.id)"
                :aria-label="isFavorite(item.id) ? '取消收藏' : '加入收藏'"
                :data-test="`card-fav-${item.id}`"
                @click.stop="handleToggleFavorite(item.id)"
              >
                {{ isFavorite(item.id) ? '★' : '☆' }}
              </button>
            </div>

            <div class="lib-meta" @click="openDetail(item.id)">
              <div class="lib-aso-head">
                <div v-if="item.media_urls?.icon" class="lib-aso-icon">
                  <LibraryMedia :src="item.media_urls.icon" :alt="cardHeading(item, 'aso')" fit="cover" position="center" />
                </div>
                <div class="lib-aso-titles">
                  <h3 class="lib-meta-title">
                    <span class="lib-name">{{ cardHeading(item, 'aso') }}</span>
                    <small v-if="formatItemStat(item, 'aso')" class="lib-stars">{{ formatItemStat(item, 'aso') }}</small>
                  </h3>
                  <span class="lib-aso-cat">
                    {{ itemCategory(item) || 'App Store' }}
                    <template v-if="item.tone"> · {{ toneLabel(item.tone) }}</template>
                  </span>
                </div>
                <button
                  type="button"
                  class="lib-ab-btn"
                  @click.stop="openDetail(item.id)"
                >
                  看原图
                </button>
              </div>
              <p v-if="itemSummary(item)" class="lib-meta-desc is-2line">{{ itemSummary(item) }}</p>
            </div>
          </article>
        </section>

        <!-- CHANNEL 4: PLAYBOOKS & DIRECTIONS -->
        <section v-else class="lib-skills-grid" aria-label="增长指南与赛道方向">
          <article
            v-for="item in displayedItems"
            :key="`${activeTab}-${item.id}`"
            class="lib-cd"
          >
            <div class="lib-tw" @click="openDetail(item.id)">
              <LibraryMedia
                :src="cardPreviewImage(item, activeTab)"
                :alt="cardHeading(item, activeTab)"
                fit="cover"
                position="center"
              />
              <button
                type="button"
                class="lib-card-fav"
                :class="{ 'is-active': isFavorite(item.id) }"
                :aria-pressed="isFavorite(item.id)"
                :aria-label="isFavorite(item.id) ? '取消收藏' : '加入收藏'"
                :data-test="`card-fav-${item.id}`"
                @click.stop="handleToggleFavorite(item.id)"
              >
                {{ isFavorite(item.id) ? '★' : '☆' }}
              </button>
            </div>

            <div class="lib-meta" @click="openDetail(item.id)">
              <div class="lib-ad-subline">
                <span v-if="itemCategory(item)" class="lib-ad-metric">{{ itemCategory(item) }}</span>
                <span v-if="badgeDisplayLabel(item, activeTab)" class="lib-ad-tag">{{ badgeDisplayLabel(item, activeTab) }}</span>
                <span v-if="item.published_date" class="lib-ad-tag">{{ item.published_date }}</span>
              </div>
              <h3 class="lib-ad-heading">{{ cardHeading(item, activeTab) }}</h3>
              <p v-if="itemSummary(item)" class="lib-meta-desc">{{ itemSummary(item) }}</p>
            </div>
          </article>
        </section>

          <!-- Infinite Scroll Sentinel (Zero manual "Load More" click required) -->
          <div v-if="!favoritesOnly" ref="sentinelRef" class="lib-sentinel" aria-live="polite">
            <div v-if="listLoading && items.length" class="lib-loading-more">
              <span class="lib-spinner" aria-hidden="true" />
              <span>正在加载更多作品…</span>
            </div>
            <div v-else-if="listError && items.length" class="lib-load-err">
              <span>加载更多失败</span>
              <button type="button" class="lib-fp-reset" @click="loadMore">重试</button>
            </div>
            <span v-else-if="items.length && !hasMore" class="lib-end-note">
              已展示全部 {{ items.length }} 条
            </span>
          </div>
        </template>
      </template>

      <!-- Detail Modal: Split-View ON/OFF Slider / 60fps Sync / Lightbox / Reader / AI & Workbench Handoff -->
      <div v-if="!detailOpen && !boardOpen && (picked.length || compareError)" class="lib-compare-bar">
        <template v-if="compareError">
          <span role="status">{{ compareError }}</span>
          <button type="button" @click="restorePicks(route.query.pick)">重试</button>
        </template>
        <button v-else type="button" data-test="library-open-compare" @click="boardOpen = true">
          打开对比看板 · {{ picked.length }}/6
        </button>
        <button type="button" @click="clearCompare">清空对比</button>
      </div>
      <LibraryCollectionsDrawer
        :open="collectionsOpen"
        :item-id="detailOpen ? activeDetailId : undefined"
        @close="collectionsOpen = false"
      />
      <LibraryCompareBoard
        v-if="boardOpen && picked.length && !detailOpen"
        :items="picked"
        @close="boardOpen = false"
        @remove="removeCompare"
        @clear="clearCompare"
        @open-item="openDetail"
      />
      <LibraryDetailModal
        :open="detailOpen"
        :loading="detailLoading"
        :error="detailError"
        :detail="activeDetail"
        :favorited="activeDetail ? isFavorite(activeDetail.item.id) : false"
        :in-compare="pickedIds.includes(activeDetailId)"
        :compare-full="picked.length >= 6"
        @toggle-compare="activeDetail && toggleCompare(activeDetail.item, activeDetail.tab)"
        @close="closeDetail"
        @retry="retryDetail"
        @handoff-workbench="handleWorkbenchHandoff"
        @toggle-favorite="handleToggleFavorite"
        @copy-text="copyText"
      />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeMount, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import {
  batchGetLibraryItems,
  listLibraryExcludedSkills,
  type LibraryBatchItem,
  type LibraryExcludedWarning,
  getLibraryItem,
  getLibraryMeta,
  listLibraryItems,
  recommendLibraryItems,
  type LibraryDetail,
  type LibraryItem,
  type LibraryMeta,
  type LibraryPage,
  type LibraryRecommendResult,
  type LibrarySort,
  type LibraryTab,
} from '@/api/library'
import { getActivePinia } from 'pinia'
import { useClipboard } from '@/composables/useClipboard'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { useLibraryFavorites } from '@/features/library/favorites'
import { useAuthStore } from '@/stores/auth'
import {
  cacheLibraryList, cacheLibraryMeta, clearLibraryListCache, libraryCacheGeneration,
  libraryListKey, readLibraryList, readLibraryMeta,
} from '@/features/library/listCache'
import LibraryMedia from '@/features/library/LibraryMedia.vue'
import LibraryLiveTile from '@/features/library/LibraryLiveTile.vue'
import LibraryDetailModal from '@/features/library/LibraryDetailModal.vue'
import LibraryCompareBoard from '@/features/library/LibraryCompareBoard.vue'
import LibraryExcludedBanner from '@/features/library/LibraryExcludedBanner.vue'
import LibraryCollectionsDrawer from '@/features/library/LibraryCollectionsDrawer.vue'
import LibraryCommunitySection from '@/features/library/LibraryCommunitySection.vue'
import { stageLibraryWorkbenchHandoff } from '@/features/library/handoff'
import {
  adPreviewVideo,
  asoShowcaseThumbs,
  badgeDisplayLabel,
  buildQuickAIPrompt,
  cardHeading,
  cardPreviewImage,
  formatItemStat,
  formatStarCount,
  hasSkillCompareMedia,
  isRecommendedBadge,
  itemCategory,
  itemSummary,
  platformLabel,
  skillCategoryLabel,
  skillLoopVideo,
  styleTierLabel,
  toneLabel,
  trackLabel,
} from '@/features/library/formatters'

const VALID_TABS: LibraryTab[] = ['skills', 'ads', 'aso', 'playbooks', 'directions']
const SKILL_CAT_ORDER = ['UI', '动效', '平面', '视频']
const TONE_ORDER = ['color', 'dark', 'light']

const primaryChannels: Array<{ key: LibraryTab; label: string }> = [
  { key: 'skills', label: '设计 Skill 库' },
  { key: 'ads', label: '视频推广 & 爆款广告' },
  { key: 'aso', label: '商店页设计 & ASO' },
  { key: 'playbooks', label: '实战指南 & 方向' },
]

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const { copyToClipboard } = useClipboard()

function resolveTabFromRoute(raw: unknown): LibraryTab {
  const val = String(raw ?? '').trim().toLowerCase() as LibraryTab
  return VALID_TABS.includes(val) ? val : 'skills'
}

const activeTab = ref<LibraryTab>(resolveTabFromRoute(route.params.tab))
const searchInput = ref(typeof route.query.q === 'string' ? route.query.q : '')
const committedQuery = ref(searchInput.value.trim())
const selectedCat = ref(typeof route.query.cat === 'string' ? route.query.cat : '')
const selectedBadge = ref(typeof route.query.badge === 'string' ? route.query.badge : '')
const selectedKind = ref(typeof route.query.kind === 'string' ? route.query.kind : '')
const selectedTag = ref(typeof route.query.tag === 'string' ? route.query.tag : '')
const selectedPlatform = ref(typeof route.query.platform === 'string' ? route.query.platform : '')
const selectedTrack = ref(typeof route.query.track === 'string' ? route.query.track : '')
const selectedTone = ref(typeof route.query.tone === 'string' ? route.query.tone : '')
const selectedSort = ref<LibrarySort>((typeof route.query.sort === 'string' ? route.query.sort : '') as LibrarySort)
const abOnly = ref(route.query.ab === '1')
const hasVideoOnly = ref(route.query.video === '1')

const AI_SEARCH_CONFIRMED_KEY = 'ttapi:library-ai-search-confirmed:v1'
const AI_TAB_LABELS: Record<LibraryTab, string> = {
  skills: 'Skill',
  ads: '广告',
  aso: 'ASO',
  playbooks: '指南',
  directions: '方向',
}

const filterOpen = ref(false)
const aiSearchMode = ref(false)
const constraintGroups = [
  { key: 'stack', label: '技术栈', options: [['vue', 'Vue'], ['react', 'React'], ['tailwind', 'Tailwind'], ['swift', 'Swift'], ['python', 'Python']] },
  { key: 'exclude_flags', label: '约束排除', options: [['paid-api', '免付费 API'], ['gpu', '免 GPU'], ['macos-only', '不限 macOS']] },
] as const
const constraints = ref<{ stack: string[]; exclude_flags: string[] }>({ stack: [], exclude_flags: [] })

function toggleConstraint(list: string[], value: string) {
  const index = list.indexOf(value)
  if (index === -1) list.push(value)
  else list.splice(index, 1)
}

function constraintLabel(value: string) {
  const [kind, key] = value.split(':')
  if (kind === 'exclude' && key === 'api-key') return '免 API Key'
  for (const group of constraintGroups) {
    const option = group.options.find(([id]) => id === key)
    if (option) return option[1]
  }
  return kind === 'exclude' ? '排除 ' + key : value
}

function applyAIConstraints() {
  filterOpen.value = false
  if (searchInput.value.trim().length >= 2) void runAISearchNow()
  else searchInputRef.value?.focus()
}
const aiConfirmOpen = ref(false)
let aiConfirmBackdropMouseDown = false

function onAIConfirmBackdropMouseDown(event: MouseEvent) {
  aiConfirmBackdropMouseDown = event.target === event.currentTarget
}

function onAIConfirmBackdropClick(event: MouseEvent) {
  if (aiConfirmBackdropMouseDown && event.target === event.currentTarget) {
    aiConfirmOpen.value = false
  }
  aiConfirmBackdropMouseDown = false
}
const aiScope = ref<'all' | 'current'>('all')
const aiLoading = ref(false)
const aiError = ref('')
const aiResult = ref<LibraryRecommendResult | null>(null)
let aiAbort: AbortController | null = null
let aiReqSeq = 0

const hasStructuredFilters = computed(() =>
  Boolean(
    selectedCat.value ||
      selectedBadge.value ||
      selectedKind.value ||
      selectedTag.value ||
      selectedPlatform.value ||
      selectedTrack.value ||
      selectedTone.value ||
      abOnly.value ||
      hasVideoOnly.value
  )
)

const aiViewActive = computed(() => aiLoading.value || Boolean(aiError.value) || aiResult.value !== null)

const aiCostLabel = computed(() => {
  const res = aiResult.value
  if (!res || res.mode !== 'ai_rerank') return ''
  const cost = Number(res.actual_cost ?? 0)
  if (!Number.isFinite(cost) || cost <= 0) return ''
  const symbol = (res.currency || 'USD').toUpperCase() === 'CNY' ? '¥' : '$'
  const formatted = cost < 0.01 ? cost.toFixed(4) : cost.toFixed(3)
  return `本次消耗 ${symbol}${formatted}`
})

function aiTabLabel(tab: LibraryTab): string {
  return AI_TAB_LABELS[tab] || tab
}

function isAISearchBillingConfirmed(): boolean {
  try {
    if (typeof window === 'undefined') return false
    if (window.localStorage?.getItem(AI_SEARCH_CONFIRMED_KEY) === '1') return true
    if (window.sessionStorage?.getItem(AI_SEARCH_CONFIRMED_KEY) === '1') {
      window.localStorage?.setItem(AI_SEARCH_CONFIRMED_KEY, '1')
      return true
    }
    return false
  } catch {
    return false
  }
}

function exitAISearchResults() {
  aiAbort?.abort()
  aiAbort = null
  aiReqSeq += 1
  aiLoading.value = false
  aiError.value = ''
  aiResult.value = null
}

function handleAISearchToggle() {
  if (aiSearchMode.value) {
    disableAISearch()
    return
  }
  filterOpen.value = false
  if (isAISearchBillingConfirmed()) {
    aiSearchMode.value = true
    aiConfirmOpen.value = false
    void nextTick(() => searchInputRef.value?.focus())
    if (searchInput.value.trim().length >= 2) {
      void runAISearchNow()
    }
    return
  }
  aiConfirmOpen.value = !aiConfirmOpen.value
}

function confirmEnableAISearch() {
  try {
    window.localStorage?.setItem(AI_SEARCH_CONFIRMED_KEY, '1')
  } catch {
    // Ignore storage failures in restricted browsing contexts.
  }
  aiConfirmOpen.value = false
  aiSearchMode.value = true
  void nextTick(() => searchInputRef.value?.focus())
  if (searchInput.value.trim().length >= 2) {
    void runAISearchNow()
  }
}

function disableAISearch() {
  constraints.value = { stack: [], exclude_flags: [] }
  aiSearchMode.value = false
  aiConfirmOpen.value = false
  exitAISearchResults()
}

async function runAISearchNow() {
  const clean = searchInput.value.trim()
  if (clean.length < 2) return
  aiAbort?.abort()
  const controller = new AbortController()
  aiAbort = controller
  const seq = ++aiReqSeq
  aiLoading.value = true
  aiError.value = ''

  const scopedToFilters = hasStructuredFilters.value
  const targetTab: 'all' | LibraryTab = scopedToFilters || aiScope.value === 'current' ? activeTab.value : 'all'

  try {
    const res = await recommendLibraryItems(
      {
        idea: clean,
        tab: targetTab,
        limit: 9,
        use_ai: true,
        stack: constraints.value.stack.length ? [...constraints.value.stack] : undefined,
        exclude_flags: constraints.value.exclude_flags.length ? [...constraints.value.exclude_flags] : undefined,
        cat: selectedCat.value || undefined,
        badge: selectedBadge.value || undefined,
        kind: selectedKind.value || undefined,
        tag: selectedTag.value || undefined,
        platform: selectedPlatform.value || undefined,
        track: selectedTrack.value || undefined,
        tone: selectedTone.value || undefined,
        ab_only: activeTab.value === 'skills' && abOnly.value ? true : undefined,
        has_video: hasVideoOnly.value ? true : undefined,
      },
      controller.signal
    )
    if (seq !== aiReqSeq || controller.signal.aborted) return
    aiResult.value = res
  } catch (err: unknown) {
    if (seq !== aiReqSeq || controller.signal.aborted) return
    const status = (err as { response?: { status?: number } })?.response?.status
    if (status === 429) {
      aiError.value = 'AI 搜索请求过于频繁，请稍后再试。'
    } else {
      aiError.value = err instanceof Error ? err.message : 'AI 搜索暂时不可用，请稍后重试。'
    }
  } finally {
    if (seq === aiReqSeq) {
      aiLoading.value = false
    }
  }
}

function switchAIScope(next: 'all' | 'current') {
  if (aiScope.value === next) return
  aiScope.value = next
  if (searchInput.value.trim().length >= 2) {
    void runAISearchNow()
  }
}

function clearFiltersAndRerunAI() {
  constraints.value = { stack: [], exclude_flags: [] }
  resetChannelFilters()
  syncUrl()
  void fetchItems(1, false)
  void runAISearchNow()
}

function resetAllSearchAndFilters() {
  exitAISearchResults()
  clearAllFilters()
}

function handleSelectRecommendedItem(id: string, tab: LibraryTab) {
  if (tab && tab !== activeTab.value) {
    activeTab.value = tab
    resetChannelFilters()
    void fetchItems(1, false)
  }
  void openDetail(id)
}
const cliBarOpen = ref(false)
const dockWrapRef = ref<HTMLElement | null>(null)
const searchInputRef = ref<HTMLInputElement | null>(null)
const sentinelRef = ref<HTMLElement | null>(null)

const meta = ref<LibraryMeta | null>(null)
const metaLoading = ref(true)

const items = ref<LibraryItem[]>([])
const total = ref(0)
const page = ref(1)
const hasMore = ref(false)
const listLoading = ref(true)
const hasLoadedList = ref(false)
const listError = ref('')
const preconnectedOrigins = new Set<string>()

function ensureMediaPreconnect(candidateUrl?: string) {
  if (typeof document === 'undefined' || !candidateUrl) return
  try {
    const parsed = new URL(candidateUrl, window.location.origin)
    if (parsed.origin === window.location.origin) return
    if (parsed.protocol !== 'https:' && parsed.protocol !== 'http:') return
    if (preconnectedOrigins.has(parsed.origin)) return
    preconnectedOrigins.add(parsed.origin)

    const existing = document.head.querySelector(`link[rel="preconnect"][href="${parsed.origin}"]`)
    if (!existing) {
      const link = document.createElement('link')
      link.rel = 'preconnect'
      link.href = parsed.origin
      link.crossOrigin = 'anonymous'
      document.head.appendChild(link)
    }
  } catch {
    // Ignore malformed media URLs
  }
}

// Personal favorites shelf (cloud-synced with localStorage migration + cross-page hydration)
const { favoriteIds, isFavorite, toggleFavorite, pendingLocalMigrationCount } = useLibraryFavorites()
const collectionsOpen = ref(false)
const communityOpen = ref(false)
watch(
  () => route.query.community,
  (id) => {
    if (typeof id === 'string' && id.startsWith('cskill:')) {
      communityOpen.value = true
    }
  },
  { immediate: true },
)
const favoritesOnly = ref(false)
const favoritesHydrating = ref(false)
const hydratedFavoriteMap = ref<Record<string, LibraryItem>>({})

const TAB_ID_PREFIX: Record<LibraryTab, string> = {
  skills: 'skill:',
  ads: 'ad:',
  aso: 'aso:',
  playbooks: 'guide:',
  directions: 'dir:',
}

const channelFavoriteIds = computed(() => {
  const prefix = TAB_ID_PREFIX[activeTab.value]
  return favoriteIds.value.filter((id) => id.startsWith(prefix))
})

const channelFavoriteCount = computed(() => channelFavoriteIds.value.length)

const displayedItems = computed<LibraryItem[]>(() => {
  if (!favoritesOnly.value) return items.value
  const loadedById = new Map<string, LibraryItem>()
  for (const it of items.value) loadedById.set(it.id, it)
  const out: LibraryItem[] = []
  for (const id of channelFavoriteIds.value) {
    const found = loadedById.get(id) ?? hydratedFavoriteMap.value[id]
    if (found) out.push(found)
  }
  return out
})

async function hydrateMissingFavorites() {
  const loadedIds = new Set(items.value.map((it) => it.id))
  const missing = channelFavoriteIds.value
    .filter((id) => !loadedIds.has(id) && !hydratedFavoriteMap.value[id])
    .slice(0, 24)
  if (!missing.length) return
  favoritesHydrating.value = true
  try {
    const results = await Promise.allSettled(missing.map((id) => getLibraryItem(id)))
    const nextMap = { ...hydratedFavoriteMap.value }
    for (const result of results) {
      if (result.status === 'fulfilled' && result.value?.item?.id) {
        nextMap[result.value.item.id] = result.value.item
      }
    }
    hydratedFavoriteMap.value = nextMap
  } finally {
    favoritesHydrating.value = false
  }
}

function toggleFavoritesOnly() {
  favoritesOnly.value = !favoritesOnly.value
  if (favoritesOnly.value) {
    filterOpen.value = false
    void hydrateMissingFavorites()
  }
}

function handleToggleFavorite(id: string) {
  toggleFavorite(id)
}

// Detail modal state
const detailOpen = ref(false)
const detailLoading = ref(false)
const detailError = ref('')
const activeDetailId = ref('')
const activeDetail = ref<LibraryDetail | null>(null)

const picked = ref<LibraryBatchItem[]>([])
const pickedIds = computed(() => picked.value.map(entry => entry.item.id))
const boardOpen = ref(false)
const compareError = ref('')
const pickQuery = ref('')
let pickAbort: AbortController | undefined

function updatePicks(entries: LibraryBatchItem[], open = boardOpen.value) {
  pickAbort?.abort()
  compareError.value = ''
  picked.value = entries.slice(0, 6)
  boardOpen.value = open && picked.value.length > 0
  pickQuery.value = pickedIds.value.join(',')
  syncUrl()
}

function removeCompare(id: string) {
  updatePicks(picked.value.filter(entry => entry.item.id !== id))
}

function clearCompare() {
  updatePicks([])
}

function toggleCompare(item: LibraryItem, tab: LibraryTab) {
  if (pickedIds.value.includes(item.id)) removeCompare(item.id)
  else if (picked.value.length < 6) updatePicks([...picked.value, { tab, item }])
}

function compareRecommendations() {
  const result = aiResult.value
  if (!result?.compare_ids) return
  const entries = result.compare_ids.flatMap(id => {
    const pick = result.items.find(entry => entry.item.id === id)
    return pick ? [{ tab: pick.tab, item: pick.item }] : []
  })
  updatePicks(entries, true)
}

async function restorePicks(raw: unknown) {
  const ids = typeof raw === 'string'
    ? [...new Set(raw.split(',').map(id => id.trim()).filter(id => /^(skill|ad|aso|guide|dir):[A-Za-z0-9._-]{1,128}$/.test(id)))].slice(0, 6)
    : []
  pickAbort?.abort()
  pickQuery.value = ids.join(',')
  compareError.value = ''
  if (pickQuery.value === pickedIds.value.join(',')) return
  picked.value = []
  boardOpen.value = false
  if (!ids.length) return
  const controller = new AbortController()
  pickAbort = controller
  try {
    const result = await batchGetLibraryItems(ids, controller.signal)
    if (controller.signal.aborted) return
    picked.value = result.items
    boardOpen.value = picked.value.length >= 2
    if (result.not_found_ids?.length) {
      pickQuery.value = pickedIds.value.join(',')
      syncUrl()
    }
  } catch {
    if (!controller.signal.aborted) compareError.value = '对比条目加载失败'
  }
}

watch(() => route.query.pick, restorePicks, { immediate: true })

const searchWarnings = ref<LibraryExcludedWarning[]>([])
const warningCache = new Map<string, { until: number; items: LibraryExcludedWarning[] }>()
watch(
  [() => auth.user?.id, () => activeTab.value === 'skills' && !aiViewActive.value && !favoritesOnly.value
    ? committedQuery.value.toLowerCase() : ''] as const,
  async ([userId, q], _, onCleanup) => {
    searchWarnings.value = []
    if (!userId || q.length < 2) return
    const cacheKey = JSON.stringify([userId, q])
    const cached = warningCache.get(cacheKey)
    if (cached && cached.until > Date.now()) {
      searchWarnings.value = cached.items
      return
    }
    const controller = new AbortController()
    const { signal } = controller
    onCleanup(() => controller.abort())
    try {
      const { items } = await listLibraryExcludedSkills(q, signal)
      if (signal.aborted) return
      searchWarnings.value = items
      const alternativeIds = [...new Set(items.flatMap(w => w.alternative_slugs ?? []))]
        .filter(slug => /^[A-Za-z0-9._-]{1,128}$/.test(slug)).slice(0, 12).map(slug => 'skill:' + slug)
      let warnings: LibraryExcludedWarning[] = items
      if (alternativeIds.length) {
        const batch = await batchGetLibraryItems(alternativeIds, signal)
        if (signal.aborted) return
        warnings = items.map(w => ({
          ...w,
          alternatives: batch.items.filter(({ item }) => w.alternative_slugs?.includes(item.slug || item.id.slice(6)))
            .slice(0, 3).map(({ item }) => item),
        }))
      }
      searchWarnings.value = warnings
      const oldest = warningCache.keys().next().value
      if (warningCache.size >= 24 && oldest) warningCache.delete(oldest)
      warningCache.set(cacheKey, { items: warnings, until: Date.now() + 60_000 })
    } catch {
      // Warnings are supplementary. Keep any loaded reasons even if alternatives fail.
    }
  },
  { immediate: true },
)

let listAbort: AbortController | null = null
let detailAbort: AbortController | null = null
let listReqSeq = 0
let detailReqSeq = 0
let searchTimer: ReturnType<typeof setTimeout> | null = null
let sentinelObserver: IntersectionObserver | null = null
let syncingRouteInternally = false

const pageSize = computed(() => {
  if (activeTab.value === 'ads') return 25
  if (activeTab.value === 'aso') return 18
  return 24
})

const searchPlaceholder = computed(() => {
  if (activeTab.value === 'skills') return '搜索 Skill、UI 风格、动效、品牌…'
  if (activeTab.value === 'ads') return '搜索爆款广告、App、钩子…'
  if (activeTab.value === 'aso') return '搜索畅销 App、商店页风格…'
  return '搜索实战指南、方法论、赛道…'
})

function facetCount(tab: LibraryTab, group: string, value: string): number {
  return meta.value?.facet_counts?.[tab]?.[group]?.[value] ?? 0
}

const allCategories = computed(() => {
  return meta.value?.facets?.[activeTab.value]?.categories ?? []
})

const orderedSkillCategories = computed(() => {
  const available = meta.value?.facets?.skills?.categories ?? []
  if (!available.length) return SKILL_CAT_ORDER
  const ordered = SKILL_CAT_ORDER.filter((cat) => available.includes(cat))
  for (const extra of available) {
    if (!ordered.includes(extra)) ordered.push(extra)
  }
  return ordered
})

const topDockCategories = computed(() => {
  const cats = allCategories.value
  return cats.slice(0, activeTab.value === 'ads' ? 4 : 7)
})

const domainTagFacets = computed(() => {
  return meta.value?.facets?.[activeTab.value]?.domain_tags ?? []
})

const platformFacets = computed(() => {
  const fromMeta = meta.value?.facets?.ads?.platforms ?? []
  return fromMeta.length ? fromMeta : ['tiktok', 'meta', 'instagram']
})

const styleTierFacets = computed(() => {
  const fromMeta = meta.value?.facets?.ads?.style_tiers ?? []
  return fromMeta.length ? fromMeta : ['talking', 'faceless', 'light_pov']
})

const orderedTones = computed(() => {
  const fromMeta = meta.value?.facets?.aso?.tones ?? []
  if (!fromMeta.length) return TONE_ORDER
  return TONE_ORDER.filter((t) => fromMeta.includes(t))
})

const sortLabelMap: Record<string, string> = {
  stars: '按 Star 最高',
  video_first: '优先 60fps 动效',
  plays: '按播放最高',
  days: '按常青连投最久',
  rev: '按月流水最高',
  dl: '按下载最高',
  rat: '按评分最高',
}

// Count of advanced filters living inside the popover
const activeFilterCount = computed(() => {
  let count = aiSearchMode.value ? constraints.value.stack.length + constraints.value.exclude_flags.length : 0
  if (selectedBadge.value) count += 1
  if (abOnly.value) count += 1
  if (hasVideoOnly.value) count += 1
  if (selectedTag.value) count += 1
  if (selectedKind.value) count += 1
  if (selectedPlatform.value) count += 1
  if (selectedTone.value) count += 1
  if (selectedSort.value && selectedSort.value !== 'default') count += 1
  return count
})

const hasAnyFilter = computed(() => {
  return Boolean(
    committedQuery.value ||
    selectedCat.value ||
    selectedTrack.value ||
    activeFilterCount.value > 0
  )
})

const activeFilterChips = computed<Array<{ key: string; label: string; remove: () => void }>>(() => {
  const chips: Array<{ key: string; label: string; remove: () => void }> = []
  if (committedQuery.value) {
    chips.push({ key: 'q', label: `搜索：${committedQuery.value}`, remove: () => clearSearch() })
  }
  if (selectedCat.value) {
    const label = activeTab.value === 'skills' ? skillCategoryLabel(selectedCat.value) : selectedCat.value
    chips.push({ key: 'cat', label: `分类：${label}`, remove: () => selectCategory('') })
  }
  if (selectedTrack.value) {
    chips.push({ key: 'track', label: trackLabel(selectedTrack.value), remove: () => selectAdsQuick('', selectedCat.value) })
  }
  if (selectedBadge.value) {
    chips.push({ key: 'badge', label: selectedBadge.value === '值得装' ? '精选推荐' : selectedBadge.value, remove: () => setSkillScope('all') })
  }
  if (abOnly.value) {
    chips.push({ key: 'ab', label: '有 ON/OFF 对比', remove: () => toggleAbOnly() })
  }
  if (hasVideoOnly.value) {
    chips.push({ key: 'vid', label: '含动态循环片', remove: () => toggleHasVideo() })
  }
  if (selectedPlatform.value) {
    chips.push({ key: 'platform', label: platformLabel(selectedPlatform.value), remove: () => togglePlatform(selectedPlatform.value) })
  }
  if (selectedKind.value) {
    const kindText = selectedKind.value === 'video' ? '视频原片' : selectedKind.value === 'photo' ? '图文轮播' : styleTierLabel(selectedKind.value)
    chips.push({ key: 'kind', label: kindText, remove: () => toggleKind(selectedKind.value) })
  }
  if (selectedTone.value) {
    chips.push({ key: 'tone', label: toneLabel(selectedTone.value), remove: () => selectTone('') })
  }
  if (selectedTag.value) {
    const tagText = selectedTag.value === 'domestic_direct' ? '国内直用' : selectedTag.value === 'cross_channel_method' ? '方法论迁移' : selectedTag.value
    chips.push({ key: 'tag', label: tagText, remove: () => toggleTag(selectedTag.value) })
  }
  if (selectedSort.value && selectedSort.value !== 'default') {
    chips.push({ key: 'sort', label: sortLabelMap[selectedSort.value] || selectedSort.value, remove: () => selectSort('') })
  }
  return chips
})

const currentCliSearchCmd = computed(() => {
  const parts = ['ttapi library search']
  if (committedQuery.value) parts.push(JSON.stringify(committedQuery.value))
  parts.push(`--tab ${activeTab.value}`)
  if (selectedCat.value) parts.push(`--cat ${JSON.stringify(selectedCat.value)}`)
  if (selectedBadge.value === '值得装') parts.push('--worth')
  if (abOnly.value && activeTab.value === 'skills') parts.push('--ab')
  parts.push('--json')
  return parts.join(' ')
})

function isChannelActive(key: LibraryTab): boolean {
  if (key === 'playbooks') {
    return activeTab.value === 'playbooks' || activeTab.value === 'directions'
  }
  return activeTab.value === key
}

function channelCount(key: LibraryTab): number {
  if (!meta.value?.counts) return 0
  if (key === 'playbooks') {
    return (meta.value.counts.playbooks ?? 0) + (meta.value.counts.directions ?? 0)
  }
  return meta.value.counts[key] ?? 0
}

function formatChannelCount(num: number): string {
  return num.toLocaleString('en-US')
}

function syncUrl(extraItemId?: string | null) {
  const nextQuery: Record<string, string> = {}
  if (committedQuery.value) nextQuery.q = committedQuery.value
  if (selectedCat.value) nextQuery.cat = selectedCat.value
  if (selectedBadge.value) nextQuery.badge = selectedBadge.value
  if (selectedKind.value) nextQuery.kind = selectedKind.value
  if (selectedTag.value) nextQuery.tag = selectedTag.value
  if (selectedPlatform.value) nextQuery.platform = selectedPlatform.value
  if (selectedTrack.value) nextQuery.track = selectedTrack.value
  if (selectedTone.value) nextQuery.tone = selectedTone.value
  if (selectedSort.value && selectedSort.value !== 'default') nextQuery.sort = selectedSort.value
  if (abOnly.value) nextQuery.ab = '1'
  if (hasVideoOnly.value) nextQuery.video = '1'

  const itemId = extraItemId === undefined ? (detailOpen.value ? activeDetailId.value : '') : (extraItemId ?? '')
  if (itemId) nextQuery.item = itemId
  if (pickQuery.value) nextQuery.pick = pickQuery.value

  syncingRouteInternally = true
  void router.replace({
    name: 'Library',
    params: { tab: activeTab.value },
    query: nextQuery,
  }).finally(() => {
    syncingRouteInternally = false
  })
}

let metaReqSeq = 0

async function fetchMeta() {
  const seq = ++metaReqSeq
  const generation = libraryCacheGeneration()
  const userId = auth.user?.id
  const cached = userId ? readLibraryMeta(userId) : undefined
  meta.value = cached ?? null
  metaLoading.value = !cached
  try {
    const res = await getLibraryMeta()
    if (seq !== metaReqSeq || generation !== libraryCacheGeneration()) return
    if (!res.enabled) {
      clearLibraryListCache()
      listAbort?.abort()
      items.value = []
    } else if (userId) cacheLibraryMeta(userId, res)
    if (!cached || JSON.stringify(cached) !== JSON.stringify(res)) meta.value = res
    ensureMediaPreconnect(res.media_base_url)
  } catch {
    if (seq === metaReqSeq && !cached && !meta.value) meta.value = { enabled: true, counts: {} }
  } finally {
    if (seq === metaReqSeq) metaLoading.value = false
  }
}

function showPage(result: LibraryPage) {
  items.value = result.items
  total.value = result.total
  page.value = result.page
  hasMore.value = result.has_more
  hasLoadedList.value = true
}

async function fetchItems(targetPage = 1, append = false) {
  if (meta.value && !meta.value.enabled) {
    listLoading.value = false
    hasLoadedList.value = true
    return
  }

  const seq = ++listReqSeq
  listAbort?.abort()
  const generation = libraryCacheGeneration()
  const userId = auth.user?.id
  const params = {
    tab: activeTab.value,
    q: committedQuery.value || undefined,
    cat: selectedCat.value || undefined,
    badge: selectedBadge.value || undefined,
    kind: selectedKind.value || undefined,
    tag: selectedTag.value || undefined,
    platform: selectedPlatform.value || undefined,
    track: selectedTrack.value || undefined,
    tone: selectedTone.value || undefined,
    sort: selectedSort.value || undefined,
    ab_only: activeTab.value === 'skills' ? abOnly.value : undefined,
    has_video: hasVideoOnly.value || undefined,
    page: targetPage,
    page_size: pageSize.value,
  }
  const key = userId ? libraryListKey(userId, params) : ''
  const previous = key ? readLibraryList(key) : undefined
  const cached = !append && targetPage === 1 ? previous : undefined
  listError.value = ''
  if (cached) {
    showPage(cached.page)
    listLoading.value = false
    if (!cached.stale) return
  } else {
    if (!append) {
      items.value = []
      page.value = 1
      hasMore.value = false
    }
    listLoading.value = true
  }

  const controller = new AbortController()
  listAbort = controller
  try {
    const res = await listLibraryItems(params, controller.signal)
    if (seq !== listReqSeq || generation !== libraryCacheGeneration()) return
    // An unchanged first page also validates the already appended tail.
    if (cached && JSON.stringify(cached.firstPage) === JSON.stringify(res)) {
      cacheLibraryList(key, cached.page, cached.firstPage)
      return
    }

    if (res.media_base_url) {
      ensureMediaPreconnect(res.media_base_url)
    } else if (res.items.length > 0) {
      const firstMedia = res.items[0]?.media_urls
      ensureMediaPreconnect(firstMedia?.loop || firstMedia?.thumb || firstMedia?.video || firstMedia?.cover)
    }

    if (!res.enabled) {
      clearLibraryListCache()
      meta.value = { ...(meta.value ?? { counts: {} }), enabled: false }
      items.value = []
      total.value = 0
      hasMore.value = false
      hasLoadedList.value = true
      return
    }

    let result = res
    if (append) {
      const seen = new Set(items.value.map((it) => it.id))
      const merged = [...items.value]
      for (const nextItem of res.items) {
        if (!seen.has(nextItem.id)) {
          seen.add(nextItem.id)
          merged.push(nextItem)
        }
      }
      result = { ...res, items: merged }
    }
    showPage(result)
    if (key) cacheLibraryList(key, result, append ? previous?.firstPage : res)
  } catch (err: unknown) {
    if (cached || seq !== listReqSeq || generation !== libraryCacheGeneration()) return
    if ((err as { name?: string })?.name === 'CanceledError' || (err as { code?: string })?.code === 'ERR_CANCELED') {
      return
    }
    listError.value = err instanceof Error ? err.message : '请求素材列表失败，请稍后重试'
    hasLoadedList.value = true
  } finally {
    if (seq === listReqSeq) {
      listLoading.value = false
    }
  }
}

function resetChannelFilters() {
  selectedCat.value = ''
  selectedBadge.value = ''
  selectedKind.value = ''
  selectedTag.value = ''
  selectedPlatform.value = ''
  selectedTrack.value = ''
  selectedTone.value = ''
  selectedSort.value = ''
  abOnly.value = false
  hasVideoOnly.value = false
}

function switchTab(nextTab: LibraryTab) {
  const wasCommunity = communityOpen.value
  communityOpen.value = false
  if (activeTab.value === nextTab && !wasCommunity) return
  if (activeTab.value === nextTab && wasCommunity) {
    if (route.query.community) {
      syncUrl()
    }
    return
  }
  exitAISearchResults()
  filterOpen.value = false
  favoritesOnly.value = false
  activeTab.value = nextTab
  resetChannelFilters()
  syncUrl()
  void fetchItems(1, false)
}

function selectEditorialMode(nextTab: 'playbooks' | 'directions', cat: string) {
  exitAISearchResults()
  activeTab.value = nextTab
  resetChannelFilters()
  selectedCat.value = cat
  syncUrl()
  void fetchItems(1, false)
}

function selectCategory(cat: string) {
  if (selectedCat.value === cat) return
  selectedCat.value = cat
  syncUrl()
  void fetchItems(1, false)
}

function selectAdsQuick(track: string, cat: string) {
  selectedTrack.value = track
  selectedCat.value = cat
  syncUrl()
  void fetchItems(1, false)
}

function setSkillScope(scope: 'all' | 'worth') {
  if (scope === 'all') {
    selectedBadge.value = ''
    abOnly.value = false
    hasVideoOnly.value = false
  } else {
    selectedBadge.value = selectedBadge.value === '值得装' ? '' : '值得装'
  }
  syncUrl()
  void fetchItems(1, false)
}

function toggleAbOnly() {
  abOnly.value = !abOnly.value
  syncUrl()
  void fetchItems(1, false)
}

function toggleHasVideo() {
  hasVideoOnly.value = !hasVideoOnly.value
  syncUrl()
  void fetchItems(1, false)
}

function toggleTag(tag: string) {
  selectedTag.value = selectedTag.value === tag ? '' : tag
  syncUrl()
  void fetchItems(1, false)
}

function toggleKind(kind: string) {
  selectedKind.value = selectedKind.value === kind ? '' : kind
  syncUrl()
  void fetchItems(1, false)
}

function togglePlatform(platform: string) {
  selectedPlatform.value = selectedPlatform.value === platform ? '' : platform
  syncUrl()
  void fetchItems(1, false)
}

function selectTone(tone: string) {
  selectedTone.value = tone
  syncUrl()
  void fetchItems(1, false)
}

function selectSort(sort: LibrarySort) {
  selectedSort.value = sort
  syncUrl()
  void fetchItems(1, false)
}

function clearAllFilters() {
  constraints.value = { stack: [], exclude_flags: [] }
  exitAISearchResults()
  searchInput.value = ''
  committedQuery.value = ''
  favoritesOnly.value = false
  resetChannelFilters()
  filterOpen.value = false
  syncUrl()
  void fetchItems(1, false)
}

function commitSearchNow() {
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
  const next = searchInput.value.trim()
  if (aiSearchMode.value && next.length >= 2) {
    void runAISearchNow()
    return
  }
  if (!next && aiViewActive.value) {
    exitAISearchResults()
  }
  if (next !== committedQuery.value) {
    committedQuery.value = next
    syncUrl()
    void fetchItems(1, false)
  }
}

function clearSearch() {
  searchInput.value = ''
  exitAISearchResults()
  if (committedQuery.value) {
    committedQuery.value = ''
    syncUrl()
    void fetchItems(1, false)
  }
}

function loadMore() {
  if (listLoading.value || !hasMore.value) return
  void fetchItems(page.value + 1, true)
}

async function openDetail(id: string, updateRoute = true) {
  if (!id) return
  const seq = ++detailReqSeq
  activeDetailId.value = id
  detailOpen.value = true
  detailLoading.value = true
  detailError.value = ''
  activeDetail.value = null
  if (updateRoute) syncUrl(id)

  detailAbort?.abort()
  const controller = new AbortController()
  detailAbort = controller

  try {
    const res = await getLibraryItem(id, controller.signal)
    if (seq !== detailReqSeq) return
    activeDetail.value = res
  } catch (err: unknown) {
    if (seq !== detailReqSeq) return
    if ((err as { name?: string })?.name === 'CanceledError' || (err as { code?: string })?.code === 'ERR_CANCELED') {
      return
    }
    detailError.value = err instanceof Error ? err.message : '加载素材详情失败'
  } finally {
    if (seq === detailReqSeq) {
      detailLoading.value = false
    }
  }
}

function closeDetail() {
  detailReqSeq += 1
  detailAbort?.abort()
  detailOpen.value = false
  activeDetailId.value = ''
  activeDetail.value = null
  detailError.value = ''
  syncUrl(null)
}

function retryDetail() {
  if (activeDetailId.value) {
    void openDetail(activeDetailId.value, false)
  }
}

function handleWorkbenchHandoff(targetRoute: string) {
  if (!activeDetail.value) return
  const detail = activeDetail.value
  const staged = stageLibraryWorkbenchHandoff(detail)
  closeDetail()
  const query: Record<string, string> = { from_library: staged.ref_id }
  if (targetRoute === '/playground') {
    query.library_tab = detail.tab
    query.library_id = String(detail.item.id)
  }
  void router.push({
    path: targetRoute,
    query,
  })
}

const playgroundEnabled = computed(() =>
  Boolean(getActivePinia() && isFeatureFlagEnabled(FeatureFlags.playground))
)

function quickTryInPlayground(item: LibraryItem, tab: LibraryTab) {
  void router.push({
    path: '/playground',
    query: {
      library_tab: tab,
      library_id: String(item.id),
    },
  })
}

function copyText(text: string, message: string) {
  void copyToClipboard(text, message)
}

function copyCliSearch() {
  void copyToClipboard(currentCliSearchCmd.value, '已复制 ttapi library 检索命令')
}

function quickCopyAI(item: LibraryItem, tab: LibraryTab) {
  const prompt = buildQuickAIPrompt(item, tab)
  void copyToClipboard(prompt, `已复制「${cardHeading(item, tab)}」给 AI 的完整指令`)
}

function handleGlobalKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    if (aiConfirmOpen.value) {
      aiConfirmOpen.value = false
      return
    }
    if (filterOpen.value) {
      filterOpen.value = false
      return
    }
  }
  if (event.key === '/' && !detailOpen.value && !boardOpen.value && !collectionsOpen.value && !communityOpen.value) {
    const target = event.target as HTMLElement | null
    const tag = target?.tagName?.toLowerCase()
    if (tag === 'input' || tag === 'textarea' || target?.isContentEditable) return
    event.preventDefault()
    searchInputRef.value?.focus()
  }
}

function handleOutsideClick(event: MouseEvent) {
  if (!filterOpen.value) return
  const target = event.target as Node | null
  if (dockWrapRef.value && target && !dockWrapRef.value.contains(target)) {
    filterOpen.value = false
  }
}

function setupInfiniteScroll() {
  sentinelObserver?.disconnect()
  if (typeof IntersectionObserver === 'undefined' || !sentinelRef.value) return
  sentinelObserver = new IntersectionObserver(
    (entries) => {
      if (entries.some((e) => e.isIntersecting) && hasMore.value && !listLoading.value && !listError.value) {
        loadMore()
      }
    },
    { rootMargin: '1200px 0px 1400px 0px', threshold: 0 }
  )
  sentinelObserver.observe(sentinelRef.value)
}

watch(searchInput, (value) => {
  if (searchTimer) clearTimeout(searchTimer)
  const trimmed = value.trim()
  if (!trimmed && aiViewActive.value) {
    exitAISearchResults()
  }
  if (aiViewActive.value) return
  searchTimer = setTimeout(() => {
    if (trimmed === committedQuery.value) return
    committedQuery.value = trimmed
    syncUrl()
    void fetchItems(1, false)
  }, 260)
})

watch(
  () => route.params.tab,
  (nextParam) => {
    if (syncingRouteInternally) return
    const resolved = resolveTabFromRoute(nextParam)
    if (resolved !== activeTab.value) {
      activeTab.value = resolved
      resetChannelFilters()
      void fetchItems(1, false)
    }
  }
)

watch(
  () => route.query.item,
  (nextItem) => {
    const id = typeof nextItem === 'string' ? nextItem.trim() : ''
    if (id && id !== activeDetailId.value) {
      void openDetail(id, false)
    } else if (!id && detailOpen.value) {
      detailOpen.value = false
      activeDetailId.value = ''
      activeDetail.value = null
    }
  }
)

watch(sentinelRef, () => {
  setupInfiniteScroll()
})

async function loadLibrary() {
  const initialItem = typeof route.query.item === 'string' ? route.query.item.trim() : ''
  const generation = libraryCacheGeneration()
  await Promise.all([fetchMeta(), fetchItems()])
  if (generation === libraryCacheGeneration() && !listAbort?.signal.aborted && meta.value?.enabled !== false && initialItem) {
    void openDetail(initialItem, false)
  }
}

watch(() => auth.user?.id, id => {
  warningCache.clear()
  searchWarnings.value = []
  pickAbort?.abort()
  picked.value = []
  boardOpen.value = false
  if (id) void restorePicks(route.query.pick)
  ++metaReqSeq
  ++listReqSeq
  listAbort?.abort()
  items.value = []
  meta.value = null
  total.value = 0
  hasMore.value = false
  if (id) void loadLibrary()
})

onBeforeMount(loadLibrary)
onMounted(() => {
  document.addEventListener('keydown', handleGlobalKeydown)
  document.addEventListener('mousedown', handleOutsideClick)
  setupInfiniteScroll()
})

onBeforeUnmount(() => {
  pickAbort?.abort()
  ++listReqSeq
  ++metaReqSeq
  document.removeEventListener('keydown', handleGlobalKeydown)
  document.removeEventListener('mousedown', handleOutsideClick)
  sentinelObserver?.disconnect()
  sentinelObserver = null
  if (searchTimer) clearTimeout(searchTimer)
  listAbort?.abort()
  detailAbort?.abort()
  aiAbort?.abort()
})
</script>

<style scoped>
.lib-compare-bar {
  position: fixed;
  left: 50%;
  bottom: max(20px, env(safe-area-inset-bottom));
  transform: translateX(-50%);
  z-index: 35;
  display: flex;
  align-items: center;
  gap: 6px;
  width: max-content;
  max-width: calc(100vw - 24px);
  padding: 6px;
  border-radius: 16px;
  background: var(--lib-sheet);
  color: var(--lib-ink);
  border: 1px solid var(--lib-line-s);
  box-shadow: var(--lib-pop-sh);
  font-size: 13px;
}
.lib-compare-bar button { padding: 9px 14px; border-radius: 11px; font-weight: 550; }
.lib-compare-bar button:first-child { background: var(--lib-pri); color: var(--lib-pri-ink); }
.lib-compare-bar button:hover { opacity: .82; }
.lib-result-actions, .lib-rec-data { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; }
.lib-result-actions:not(:empty) { margin: 10px 0 16px; }
.lib-result-actions button { margin-left: auto; }
.lib-result-actions span, .lib-rec-data span, .lib-rec-data strong {
  font-size: 12px;
  border-radius: 6px;
  padding: 3px 7px;
  background: var(--lib-fill);
}
.lib-rec-caution { font-size: 13px; line-height: 1.55; color: color-mix(in srgb, var(--lib-ink) 58%, #e88d16); }
.lib-pick-btn[aria-pressed='true'] { color: var(--lib-pri-ink); background: var(--lib-pri); }
.lib-pick-btn:disabled { opacity: .6; cursor: not-allowed; }

/* Upstream-faithful gallery palette (Dark default aligned with Style A shell, warm editorial paper in Light mode) */
.lib-page {
  --lib-ink: #f4f4f6;
  --lib-ink2: #a1a1aa;
  --lib-ink3: #71717a;
  --lib-line: rgba(255, 255, 255, 0.09);
  --lib-line-s: rgba(255, 255, 255, 0.16);
  --lib-line-hi: rgba(255, 255, 255, 0.24);
  --lib-pri: #ffffff;
  --lib-pri-ink: #09090b;
  --lib-fill: rgba(255, 255, 255, 0.055);
  --lib-fill-2: rgba(255, 255, 255, 0.11);
  --lib-stage: #17171c;
  --lib-sheet: #141418;
  --lib-sheet-line: rgba(255, 255, 255, 0.13);
  --lib-glass: rgba(17, 17, 21, 0.84);
  --lib-glass-line: rgba(255, 255, 255, 0.09);
  --lib-glass-sh: inset 0 1px 0 rgba(255, 255, 255, 0.05), 0 12px 30px -18px rgba(0, 0, 0, 0.88);
  --lib-field: rgba(0, 0, 0, 0.34);
  --lib-field-f: rgba(0, 0, 0, 0.52);
  --lib-tile-ring: rgba(255, 255, 255, 0.1);
  --lib-tile-sh: 0 1px 2px rgba(0, 0, 0, 0.4);
  --lib-tile-sh-h: 0 2px 4px rgba(0, 0, 0, 0.4), 0 26px 48px -24px rgba(0, 0, 0, 0.9);
  --lib-pop-sh: inset 0 1px 0 rgba(255, 255, 255, 0.06), 0 28px 66px -20px #000;
  --lib-skel: linear-gradient(100deg, #141419 30%, #1d1d24 50%, #141419 70%);
  --lib-mono: ui-monospace, 'SF Mono', SFMono-Regular, Menlo, Consolas, monospace;
  --lib-ease: cubic-bezier(0.2, 0.7, 0.2, 1);

  width: 100%;
  max-width: 1320px;
  margin: 0 auto;
  padding: 2px 20px 64px;
  color: var(--lib-ink);
  font-feature-settings: 'cv02', 'cv03', 'cv04', 'cv11';
  -webkit-font-smoothing: antialiased;
}

:global([data-user-theme='light']) .lib-page {
  --lib-ink: #121211;
  --lib-ink2: #4a4945;
  --lib-ink3: #84827b;
  --lib-line: #e5e2d9;
  --lib-line-s: #d4d0c5;
  --lib-line-hi: #bfbaad;
  --lib-pri: #121211;
  --lib-pri-ink: #ffffff;
  --lib-fill: rgba(18, 18, 17, 0.045);
  --lib-fill-2: rgba(18, 18, 17, 0.09);
  --lib-stage: #efede6;
  --lib-sheet: #ffffff;
  --lib-sheet-line: rgba(18, 18, 17, 0.09);
  --lib-glass: rgba(250, 249, 245, 0.88);
  --lib-glass-line: rgba(18, 18, 17, 0.09);
  --lib-glass-sh: inset 0 1px 0 rgba(255, 255, 255, 0.9), 0 1px 2px rgba(18, 18, 17, 0.04), 0 12px 28px -20px rgba(18, 18, 17, 0.28);
  --lib-field: rgba(255, 255, 255, 0.88);
  --lib-field-f: #ffffff;
  --lib-tile-ring: rgba(18, 18, 17, 0.08);
  --lib-tile-sh: 0 1px 2px rgba(18, 18, 17, 0.04);
  --lib-tile-sh-h: 0 2px 4px rgba(18, 18, 17, 0.05), 0 26px 48px -24px rgba(18, 18, 17, 0.36);
  --lib-pop-sh: 0 24px 60px -20px rgba(18, 18, 17, 0.32), 0 2px 8px -2px rgba(18, 18, 17, 0.08);
  --lib-skel: linear-gradient(100deg, #f1efe8 30%, #f8f6f1 50%, #f1efe8 70%);
}

/* Level 1: Whisper-quiet top channel underline nav */
.lib-topbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  border-bottom: 1px solid var(--lib-line);
  margin-bottom: 16px;
}

.lib-channels {
  display: flex;
  align-items: center;
  gap: 22px;
  overflow-x: auto;
  scrollbar-width: none;
}

.lib-channels::-webkit-scrollbar {
  display: none;
}

.lib-channel-btn {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 7px;
  height: 42px;
  padding: 0 2px;
  border: 0;
  background: transparent;
  color: var(--lib-ink3);
  font-size: 14px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  transition: color 0.16s ease;
}

/* Reserve exact bold label width so active/inactive switching never shifts neighbors */
.lib-tab-label {
  display: inline-grid;
  align-items: center;
}

.lib-tab-label::after {
  content: attr(data-label);
  font-weight: 600;
  height: 0;
  overflow: hidden;
  visibility: hidden;
  pointer-events: none;
  user-select: none;
}

.lib-channel-btn:hover {
  color: var(--lib-ink2);
}

.lib-channel-btn.is-active {
  color: var(--lib-ink);
  font-weight: 600;
}

.lib-channel-btn.is-active::after {
  content: '';
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  height: 2px;
  border-radius: 2px;
  background: var(--lib-ink);
}

/* Fixed-width count slot prevents horizontal layout shift when async meta arrives */
.lib-channel-count {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 44px;
  min-width: 44px;
  height: 18px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--lib-fill);
  font-family: var(--lib-mono);
  font-size: 11px;
  font-weight: 500;
  line-height: 1;
  color: var(--lib-ink3);
  font-variant-numeric: tabular-nums;
  transition: opacity 0.2s ease, background-color 0.18s ease, color 0.18s ease;
}

.lib-channel-btn.is-active .lib-channel-count {
  background: var(--lib-fill-2);
  color: var(--lib-ink2);
}

.lib-channel-count.is-pending {
  opacity: 0.52;
}

.lib-channel-count.is-empty {
  visibility: hidden;
  opacity: 0;
}

.lib-topbar-actions {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.lib-migrate-dot {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 16px;
  height: 16px;
  padding: 0 4px;
  border-radius: 999px;
  background: #e88d16;
  color: #fff;
  font-size: 10px;
  font-weight: 700;
  line-height: 1;
}

.lib-cli-trigger {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 10px;
  border-radius: 999px;
  border: 1px solid var(--lib-line);
  background: transparent;
  color: var(--lib-ink2);
  font-family: var(--lib-mono);
  font-size: 11.5px;
  font-weight: 500;
  cursor: pointer;
  transition: border-color 0.16s ease, color 0.16s ease, background 0.16s ease;
}

.lib-cli-trigger:hover,
.lib-cli-trigger.is-open {
  color: var(--lib-ink);
  border-color: var(--lib-line-hi);
  background: var(--lib-fill);
}

.lib-cli-prompt {
  color: #10a36c;
  font-weight: 700;
}

.lib-cli-strip {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 14px;
  padding: 9px 14px;
  border-radius: 12px;
  border: 1px solid var(--lib-line);
  background: var(--lib-sheet);
}

.lib-cli-strip-copy code {
  font-family: var(--lib-mono);
  font-size: 12px;
  color: var(--lib-ink);
}

.lib-cli-strip-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.lib-mini-pill {
  height: 30px;
  padding: 0 12px;
  border-radius: 999px;
  border: 1px solid var(--lib-line-s);
  background: var(--lib-fill);
  color: var(--lib-ink);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.lib-mini-pill.is-solid {
  background: var(--lib-pri);
  color: var(--lib-pri-ink);
  border-color: transparent;
}

/* Level 2: Upstream-faithful Sticky Floating Glass Dock */
.lib-dock-wrap {
  position: sticky;
  top: calc(var(--us-header-height, 64px) + 8px);
  z-index: 20;
}

.lib-dock {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px;
  border-radius: 999px;
  background: var(--lib-glass);
  backdrop-filter: blur(10px) saturate(150%);
  -webkit-backdrop-filter: blur(10px) saturate(150%);
  border: 1px solid var(--lib-glass-line);
  box-shadow: var(--lib-glass-sh);
}

.lib-dock-tabs-wrap {
  flex: 1;
  min-width: 0;
  border-radius: 999px;
  overflow: hidden;
}

.lib-dock-tabs {
  display: flex;
  align-items: center;
  gap: 2px;
  overflow-x: auto;
  scrollbar-width: none;
  scroll-behavior: smooth;
}

.lib-dock-tabs::-webkit-scrollbar {
  display: none;
}

.lib-dock-tab {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 36px;
  padding: 0 13px;
  border-radius: 999px;
  border: 0;
  background: transparent;
  color: var(--lib-ink2);
  font-size: 13px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  transition: color 0.16s ease, background 0.16s ease;
}

.lib-dock-tab:hover {
  color: var(--lib-ink);
  background: var(--lib-fill);
}

.lib-dock-tab[aria-selected='true'] {
  background: var(--lib-pri);
  color: var(--lib-pri-ink);
  font-weight: 600;
}

.lib-n {
  font-family: var(--lib-mono);
  font-size: 10.5px;
  font-weight: 500;
  color: var(--lib-ink3);
  font-variant-numeric: tabular-nums;
}

/* Fixed-width count slot inside dock category tabs prevents pill expansion on meta hydration */
.lib-dock-count {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  min-width: 34px;
  height: 18px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--lib-fill);
  line-height: 1;
  transition: opacity 0.2s ease, background-color 0.18s ease, color 0.18s ease;
}

.lib-dock-count.is-pending {
  opacity: 0.45;
}

.lib-dock-count.is-empty {
  visibility: hidden;
  opacity: 0;
}

.lib-dock-tab[aria-selected='true'] .lib-dock-count {
  background: rgba(9, 9, 11, 0.09);
}

:global([data-user-theme='light']) .lib-dock-tab[aria-selected='true'] .lib-dock-count {
  background: rgba(255, 255, 255, 0.16);
}

.lib-dock-tab[aria-selected='true'] .lib-n,
.lib-pill[aria-pressed='true'] .lib-n,
.lib-seg button[aria-pressed='true'] .lib-n {
  color: inherit;
  opacity: 0.72;
}

.lib-dock-sep {
  flex: none;
  width: 1px;
  height: 16px;
  margin: 0 4px;
  background: var(--lib-line-s);
}

.lib-dock-right {
  flex: none;
  display: flex;
  align-items: center;
  gap: 8px;
}

/* Search Pill with embedded precision AI hairline micro-chip */
.lib-search {
  position: relative;
  display: flex;
  align-items: center;
  width: 264px;
  height: 36px;
  padding-right: 6px;
  border-radius: 999px;
  background: var(--lib-field);
  box-shadow: inset 0 0 0 1px var(--lib-line);
  transition: box-shadow 0.18s ease, background 0.18s ease, width 0.2s var(--lib-ease);
}

.lib-search:focus-within {
  width: 304px;
  background: var(--lib-field-f);
  box-shadow: inset 0 0 0 1px var(--lib-line-hi);
}

.lib-search.is-ai-armed {
  width: 304px;
  background: rgba(15, 34, 40, 0.72);
  box-shadow:
    inset 0 0 0 1px rgba(45, 212, 191, 0.72),
    0 0 0 3px rgba(45, 212, 191, 0.14);
}

.lib-search.is-ai-armed .lib-search-ic {
  color: #2dd4bf;
}

:global(html:not(.dark)) .lib-search.is-ai-armed {
  background: rgba(240, 253, 250, 0.92);
  box-shadow:
    inset 0 0 0 1px rgba(13, 148, 136, 0.65),
    0 0 0 3px rgba(20, 184, 166, 0.14);
}

:global(html:not(.dark)) .lib-search.is-ai-armed .lib-search-ic {
  color: #0d9488;
}

.lib-search-ic {
  position: absolute;
  left: 12px;
  width: 14px;
  height: 14px;
  color: var(--lib-ink3);
  pointer-events: none;
}

.lib-search-in {
  flex: 1;
  min-width: 0;
  height: 100%;
  padding: 0 6px 0 33px;
  border: 0;
  background: transparent;
  color: var(--lib-ink);
  font-size: 13px;
  outline: none;
}

.lib-search-in::placeholder {
  color: var(--lib-ink3);
}

.lib-search-in::-webkit-search-cancel-button {
  -webkit-appearance: none;
}

.lib-search-clr {
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  margin-right: 4px;
  border-radius: 999px;
  border: 0;
  background: var(--lib-fill-2);
  color: var(--lib-ink2);
  font-size: 13px;
  line-height: 1;
  cursor: pointer;
}

.lib-search-clr:hover {
  color: var(--lib-ink);
}

.lib-search-div {
  flex-shrink: 0;
  width: 1px;
  height: 14px;
  margin: 0 5px 0 2px;
  background: var(--lib-line);
  opacity: 0.9;
}

/* Precision hairline micro-pill inside search bar (zero bulky solid block) */
.lib-ai-chip {
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 24px;
  padding: 0 8px 0 7px;
  border-radius: 999px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--lib-ink3);
  font-size: 11.5px;
  font-weight: 500;
  letter-spacing: 0.01em;
  line-height: 1;
  cursor: pointer;
  transition: color 0.18s ease, background 0.18s ease, border-color 0.18s ease, box-shadow 0.18s ease;
}

.lib-ai-chip:hover {
  color: var(--lib-ink);
  background: var(--lib-fill);
}

.lib-ai-chip-ic {
  width: 12px;
  height: 12px;
  flex-shrink: 0;
}

.lib-ai-chip-star {
  fill: none;
  stroke: currentColor;
  stroke-width: 1.35;
  stroke-linejoin: round;
  transition: fill 0.18s ease, stroke 0.18s ease;
}

.lib-ai-chip-sub {
  fill: currentColor;
  opacity: 0.65;
}

.lib-ai-chip-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #042f2e;
  box-shadow: 0 0 0 2px rgba(4, 47, 46, 0.22);
  flex-shrink: 0;
}

.lib-ai-chip.is-active {
  padding: 0 9px 0 8px;
  color: #042f2e;
  font-weight: 700;
  border: 1px solid rgba(94, 234, 212, 0.9);
  background: linear-gradient(135deg, #2dd4bf 0%, #38bdf8 100%);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.42),
    0 2px 10px -2px rgba(45, 212, 191, 0.55);
}

.lib-ai-chip.is-active:hover {
  color: #042f2e;
  filter: brightness(1.06);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.5),
    0 2px 14px -1px rgba(45, 212, 191, 0.7);
}

.lib-ai-chip.is-active .lib-ai-chip-star {
  fill: #042f2e;
  stroke: none;
}

.lib-ai-chip.is-active .lib-ai-chip-sub {
  fill: #042f2e;
  opacity: 0.9;
}

:global(html:not(.dark)) .lib-ai-chip-dot {
  background: #ffffff;
  box-shadow: 0 0 0 2px rgba(255, 255, 255, 0.35);
}

:global(html:not(.dark)) .lib-ai-chip.is-active {
  color: #ffffff;
  border-color: transparent;
  background: linear-gradient(135deg, #0d9488 0%, #2563eb 100%);
  box-shadow: 0 2px 10px -2px rgba(13, 148, 136, 0.45);
}

:global(html:not(.dark)) .lib-ai-chip.is-active:hover {
  color: #ffffff;
}

:global(html:not(.dark)) .lib-ai-chip.is-active .lib-ai-chip-star {
  fill: #ffffff;
}

:global(html:not(.dark)) .lib-ai-chip.is-active .lib-ai-chip-sub {
  fill: #ffffff;
}

/* Filter Popover Trigger */
.lib-fbtn {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  height: 36px;
  padding: 0 14px 0 12px;
  border-radius: 999px;
  border: 0;
  background: var(--lib-field);
  box-shadow: inset 0 0 0 1px var(--lib-line);
  color: var(--lib-ink2);
  font-size: 13px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  transition: color 0.16s ease, box-shadow 0.16s ease;
}

.lib-fbtn svg {
  width: 14px;
  height: 14px;
}

.lib-fbtn:hover,
.lib-fbtn[aria-expanded='true'] {
  color: var(--lib-ink);
  box-shadow: inset 0 0 0 1px var(--lib-line-hi);
}

.lib-fbtn-badge {
  min-width: 17px;
  height: 17px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--lib-pri);
  color: var(--lib-pri-ink);
  font-family: var(--lib-mono);
  font-size: 10.5px;
  font-weight: 600;
  line-height: 17px;
  text-align: center;
}

/* Upstream-faithful Multi-facet Filter Popover (.lib-fp) */
.lib-fp {
  position: absolute;
  top: calc(100% + 10px);
  right: 0;
  z-index: 45;
  width: min(500px, calc(100vw - 32px));
  max-height: min(74vh, 600px);
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 18px 20px 16px;
  border-radius: 22px;
  background: var(--lib-sheet);
  border: 1px solid var(--lib-sheet-line);
  box-shadow: var(--lib-pop-sh);
  animation: lib-fp-in 0.22s var(--lib-ease) both;
}

@keyframes lib-fp-in {
  from {
    opacity: 0;
    transform: translateY(-6px) scale(0.985);
  }
}

.lib-fp-group + .lib-fp-group {
  margin-top: 16px;
}

.lib-fp-group h3 {
  margin: 0 0 9px;
  font-size: 12px;
  font-weight: 500;
  color: var(--lib-ink3);
}

.lib-fp-group h3 em {
  font-style: normal;
  margin-left: 6px;
  opacity: 0.78;
}

.lib-seg {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  padding: 3px;
  border-radius: 12px;
  background: var(--lib-fill);
}

.lib-seg button {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 30px;
  padding: 0 11px;
  border-radius: 9px;
  border: 0;
  background: transparent;
  color: var(--lib-ink2);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: background 0.16s ease, color 0.16s ease;
}

.lib-seg button:hover {
  color: var(--lib-ink);
}

.lib-seg button[aria-pressed='true'] {
  background: var(--lib-pri);
  color: var(--lib-pri-ink);
  font-weight: 600;
}

.lib-dot-ok {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #10a36c;
}

.lib-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.lib-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 30px;
  padding: 0 12px;
  border-radius: 999px;
  border: 0;
  background: var(--lib-fill);
  color: var(--lib-ink2);
  font-size: 12.5px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  transition: background 0.16s ease, color 0.16s ease;
}

.lib-pill:hover {
  background: var(--lib-fill-2);
  color: var(--lib-ink);
}

.lib-pill[aria-pressed='true'] {
  background: var(--lib-pri);
  color: var(--lib-pri-ink);
  font-weight: 600;
}

.lib-fp-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-top: 18px;
  padding-top: 13px;
  border-top: 1px solid var(--lib-line);
  font-size: 12.5px;
  color: var(--lib-ink3);
  font-variant-numeric: tabular-nums;
}

.lib-fp-reset {
  border: 0;
  background: transparent;
  color: var(--lib-ink2);
  font-size: 12.5px;
  font-weight: 500;
  text-decoration: underline;
  text-underline-offset: 3px;
  text-decoration-color: var(--lib-line-hi);
  cursor: pointer;
}

.lib-fp-reset:hover {
  color: var(--lib-ink);
}

/* Active Filters Strip */
.lib-act {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 14px 4px 0;
  font-size: 12.5px;
  color: var(--lib-ink3);
}

.lib-act-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 26px;
  padding: 0 9px 0 11px;
  border-radius: 999px;
  border: 0;
  background: var(--lib-fill);
  color: var(--lib-ink);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
}

.lib-act-chip:hover {
  background: var(--lib-fill-2);
}

.lib-act-x {
  color: var(--lib-ink3);
  font-size: 13px;
}

.lib-act-clear {
  border: 0;
  background: transparent;
  color: var(--lib-ink2);
  font-size: 12px;
  text-decoration: underline;
  text-underline-offset: 3px;
  cursor: pointer;
}

.lib-act-total {
  margin-left: auto;
  font-family: var(--lib-mono);
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
}

/* ── Upstream-faithful Gallery Grids ── */
.lib-skills-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 38px 24px;
  padding: 24px 0 24px;
}

@media (min-width: 1560px) {
  .lib-skills-grid {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}

@media (max-width: 980px) {
  .lib-skills-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 30px 18px;
  }
}

@media (max-width: 620px) {
  .lib-skills-grid {
    grid-template-columns: minmax(0, 1fr);
    gap: 28px;
  }
}

.lib-ads-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 30px 18px;
  padding: 24px 0 24px;
}

@media (min-width: 1480px) {
  .lib-ads-grid {
    grid-template-columns: repeat(5, minmax(0, 1fr));
  }
}

@media (max-width: 1040px) {
  .lib-ads-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}

@media (max-width: 640px) {
  .lib-ads-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 22px 12px;
  }
}

.lib-aso-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 36px 22px;
  padding: 24px 0 24px;
}

@media (max-width: 1040px) {
  .lib-aso-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 640px) {
  .lib-aso-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}

/* ── Upstream Card Anatomy ── */
.lib-cd {
  position: relative;
  min-width: 0;
  display: flex;
  flex-direction: column;
}

.lib-tw {
  position: relative;
  aspect-ratio: 16 / 10;
  border-radius: 14px;
  overflow: hidden;
  background: var(--lib-stage);
  box-shadow: 0 0 0 1px var(--lib-tile-ring), var(--lib-tile-sh);
  cursor: pointer;
  isolation: isolate;
  transition: transform 0.36s var(--lib-ease), box-shadow 0.36s var(--lib-ease);
}

.lib-tw.is-portrait {
  aspect-ratio: 9 / 15.2;
}

.lib-tw.is-aso {
  aspect-ratio: 16 / 10.6;
  padding: 14px 12px 0;
  display: flex;
  align-items: flex-end;
  justify-content: center;
  background: radial-gradient(80% 70% at 50% 0%, rgba(129, 140, 248, 0.14), transparent 72%), var(--lib-stage);
}

@media (hover: hover) {
  .lib-cd:hover .lib-tw {
    transform: translateY(-3px);
    box-shadow: 0 0 0 1px var(--lib-tile-ring), var(--lib-tile-sh-h);
  }
}

/* Subtle bottom-right badge on Ads tiles only */
.lib-corner-pill {
  position: absolute;
  right: 9px;
  bottom: 9px;
  z-index: 2;
  padding: 2px 8px;
  border-radius: 999px;
  background: rgba(12, 12, 16, 0.72);
  color: #ffffff;
  font-family: var(--lib-mono);
  font-size: 11px;
  font-weight: 500;
  backdrop-filter: blur(6px);
  pointer-events: none;
}

/* Upstream Card Meta Block (.meta) */
.lib-meta {
  padding: 13px 2px 0;
  cursor: pointer;
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.lib-meta-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.lib-meta-title {
  margin: 0;
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
  font-size: 15.5px;
  font-weight: 620;
  letter-spacing: -0.02em;
  color: var(--lib-ink);
}

.lib-name {
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

@media (hover: hover) {
  .lib-cd:hover .lib-name {
    text-decoration: underline;
    text-decoration-thickness: 1px;
    text-underline-offset: 3px;
    text-decoration-color: var(--lib-line-s);
  }
}

.lib-fd {
  flex: none;
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: #10a36c;
}

.lib-stars {
  flex: none;
  font-family: var(--lib-mono);
  font-size: 11.5px;
  font-weight: 500;
  color: var(--lib-ink3);
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
  letter-spacing: 0.01em;
}

.lib-star-ic {
  margin-right: 2px;
  font-size: 10.5px;
  opacity: 0.85;
}

.lib-meta-actions {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.lib-ab-btn, .lib-pick-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 9px;
  border-radius: 8px;
  border: 0;
  background: var(--lib-fill);
  color: var(--lib-ink2);
  font-size: 12px;
  font-weight: 500;
  letter-spacing: 0.02em;
  white-space: nowrap;
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease;
}

.lib-ab-btn:hover, .lib-pick-btn:hover {
  background: var(--lib-fill-2);
  color: var(--lib-ink);
}

.lib-ab-ic {
  width: 13px;
  height: 13px;
  opacity: 0.85;
}

.lib-copy-ic-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 8px;
  border: 0;
  background: transparent;
  color: var(--lib-ink3);
  cursor: pointer;
  transition: background 0.15s ease, color 0.15s ease;
}

.lib-copy-ic-btn:hover {
  background: var(--lib-fill);
  color: var(--lib-ink);
}

.lib-copy-ic-btn svg {
  width: 14px;
  height: 14px;
}

.lib-meta-desc {
  margin: 0;
  font-size: 13.5px;
  line-height: 1.58;
  color: var(--lib-ink2);
  text-wrap: pretty;
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.lib-meta-desc.is-2line {
  -webkit-line-clamp: 2;
  font-size: 12.5px;
  line-height: 1.5;
}

/* Ads / Playbooks subline */
.lib-ad-subline {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 11.5px;
  color: var(--lib-ink3);
}

.lib-ad-metric {
  font-family: var(--lib-mono);
  font-weight: 600;
  color: var(--lib-ink);
  font-variant-numeric: tabular-nums;
}

.lib-ad-tag {
  padding: 1px 6px;
  border-radius: 5px;
  background: var(--lib-fill);
  color: var(--lib-ink2);
  font-size: 11px;
}

.lib-ad-heading {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
  line-height: 1.4;
  letter-spacing: -0.01em;
  color: var(--lib-ink);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

/* ASO 3-Phone Trio */
.lib-phone-trio {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
  width: 100%;
  height: 100%;
  align-items: end;
}

.lib-phone-slot {
  height: 92%;
  border-radius: 11px 11px 0 0;
  overflow: hidden;
  border: 1px solid var(--lib-tile-ring);
  border-bottom: 0;
  box-shadow: 0 8px 20px -12px rgba(0, 0, 0, 0.55);
  transition: transform 0.28s var(--lib-ease);
}

.lib-phone-slot.is-slot-1 {
  height: 100%;
}

.lib-aso-cd:hover .lib-phone-slot.is-slot-0 {
  transform: translateY(-2px);
}

.lib-aso-cd:hover .lib-phone-slot.is-slot-1 {
  transform: translateY(-5px);
}

.lib-aso-cd:hover .lib-phone-slot.is-slot-2 {
  transform: translateY(-2px);
}

.lib-phone-empty {
  width: 100%;
  height: 100%;
  display: grid;
  place-items: center;
  font-size: 12px;
  color: var(--lib-ink3);
}

.lib-aso-head {
  display: flex;
  align-items: center;
  gap: 10px;
}

.lib-aso-icon {
  flex: none;
  width: 34px;
  height: 34px;
  border-radius: 9px;
  overflow: hidden;
  border: 1px solid var(--lib-line);
}

.lib-aso-titles {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.lib-aso-cat {
  font-size: 12px;
  color: var(--lib-ink3);
}

/* Skeletons */
.lib-skel-item {
  display: flex;
  flex-direction: column;
}

.lib-skel-box {
  aspect-ratio: 16 / 10;
  border-radius: 14px;
  background: var(--lib-skel);
  background-size: 200% 100%;
  box-shadow: 0 0 0 1px var(--lib-line);
  animation: lib-skel-run 1.5s linear infinite;
}

.lib-skel-item.is-ad .lib-skel-box {
  aspect-ratio: 9 / 15.2;
}

.lib-skel-item.is-aso .lib-skel-box {
  aspect-ratio: 16 / 10.6;
}

.lib-skel-item i {
  display: block;
  height: 11px;
  margin-top: 9px;
  border-radius: 6px;
  background: var(--lib-skel);
  background-size: 200% 100%;
  animation: lib-skel-run 1.5s linear infinite;
}

.lib-skel-item i.w-45 {
  width: 45%;
  height: 14px;
  margin-top: 14px;
}

.lib-skel-item i.w-72 {
  width: 72%;
}

.lib-skel-item i.w-80 {
  width: 80%;
}

.lib-skel-item i.w-90 {
  width: 92%;
}

@keyframes lib-skel-run {
  to {
    background-position: -200% 0;
  }
}

/* Empty & Error Panels */
.lib-empty-panel {
  padding: 72px 20px 88px;
  text-align: center;
  color: var(--lib-ink2);
}

.lib-empty-panel h2 {
  margin: 0 0 8px;
  font-size: 17px;
  font-weight: 600;
  color: var(--lib-ink);
}

.lib-empty-panel p {
  margin: 0 0 18px;
  font-size: 13.5px;
  color: var(--lib-ink3);
}

/* Infinite Scroll Sentinel */
.lib-sentinel {
  min-height: 54px;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 12px 0 24px;
  font-size: 12.5px;
  color: var(--lib-ink3);
  font-variant-numeric: tabular-nums;
}

.lib-loading-more,
.lib-load-err {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.lib-spinner {
  width: 14px;
  height: 14px;
  border-radius: 50%;
  border: 2px solid var(--lib-line-s);
  border-top-color: var(--lib-ink);
  animation: lib-spin 0.7s linear infinite;
}

@keyframes lib-spin {
  to {
    transform: rotate(360deg);
  }
}

.lib-end-note {
  opacity: 0.75;
}

/* Responsive dock tweaks */
@media (max-width: 820px) {
  .lib-page {
    padding: 0 12px 48px;
  }

  .lib-dock {
    flex-wrap: wrap;
    border-radius: 20px;
    padding: 8px;
  }

  .lib-dock-tabs-wrap {
    flex-basis: 100%;
  }

  .lib-dock-right {
    width: 100%;
  }

  .lib-search,
  .lib-search:focus-within {
    flex: 1;
    min-width: 0;
    width: auto;
  }
}

@media (max-width: 520px) {
  .lib-fbtn { padding: 0 10px; gap: 4px; }
  .lib-fav-toggle span { display: none; }
}

.lib-fav-ic {
  width: 14px;
  height: 14px;
  flex-shrink: 0;
}

/* Minimal Single-Line AI Search Status Bar above Native Gallery */
.lib-ai-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 12px;
  margin-top: 14px;
  padding: 6px 2px 2px;
  font-size: 12.5px;
  color: var(--lib-ink2);
}

.lib-ai-back {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 11px 0 8px;
  border-radius: 999px;
  border: 1px solid var(--lib-line);
  background: var(--lib-field);
  color: var(--lib-ink);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: border-color 0.15s ease, background 0.15s ease;
}

.lib-ai-back svg {
  width: 13px;
  height: 13px;
}

.lib-ai-back:hover {
  border-color: var(--lib-line-hi);
  background: var(--lib-fill-2);
}

.lib-ai-bar-sep {
  width: 1px;
  height: 14px;
  background: var(--lib-line);
}

.lib-ai-bar-info {
  flex: 1;
  min-width: 220px;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.lib-ai-bar-loading {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  color: var(--lib-ink2);
}

.lib-ai-bar-tag {
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--lib-fill-2);
  color: var(--lib-ink);
  font-size: 11px;
  font-weight: 600;
}

.lib-ai-bar-scope {
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid var(--lib-line);
  color: var(--lib-ink2);
  font-size: 11px;
}

.lib-ai-bar-summary {
  color: var(--lib-ink2);
  line-height: 1.45;
}

.lib-ai-bar-cost {
  font-family: var(--lib-mono);
  font-size: 11px;
  color: var(--lib-ink3);
}

.lib-ai-bar-note {
  font-size: 11.5px;
  color: #fbbf24;
}

.lib-ai-bar-err {
  color: #fca5a5;
}

.lib-ai-bar-actions {
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}

.lib-ai-scope-seg {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 2px;
  border-radius: 999px;
  background: var(--lib-fill);
}

.lib-ai-scope-opt {
  border: 0;
  background: transparent;
  color: var(--lib-ink3);
  padding: 3px 9px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 500;
  cursor: pointer;
  transition: color 0.15s ease, background 0.15s ease;
}

.lib-ai-scope-opt.is-active {
  background: var(--lib-fill-2);
  color: var(--lib-ink);
}

.lib-ai-reset {
  border: 0;
  background: transparent;
  color: var(--lib-ink3);
  font-size: 12px;
  text-decoration: underline;
  text-underline-offset: 3px;
  cursor: pointer;
}

.lib-ai-reset:hover {
  color: var(--lib-ink);
}

.lib-empty-actions {
  display: flex;
  justify-content: center;
  gap: 10px;
  margin-top: 14px;
}

.lib-ai-card-ch {
  position: absolute;
  left: 10px;
  top: 10px;
  z-index: 3;
  padding: 2px 8px;
  border-radius: 999px;
  background: rgba(11, 14, 22, 0.7);
  border: 1px solid rgba(255, 255, 255, 0.14);
  color: #eef1f8;
  font-size: 10.5px;
  font-weight: 500;
  backdrop-filter: blur(8px);
}

.lib-ai-aso-row {
  height: 100%;
  padding: 10px;
  background: var(--lib-field);
}

.lib-ai-card-tip {
  margin: 4px 0 0;
  font-size: 12px;
  line-height: 1.5;
  color: var(--lib-ink3);
}

/* Centered AI Search Balance Confirmation Dialog */
.lib-ai-modal-backdrop {
  position: fixed;
  inset: 0;
  z-index: 120;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
  background: rgba(6, 8, 14, 0.62);
  backdrop-filter: blur(6px);
}

.lib-ai-modal {
  width: min(440px, 100%);
  padding: 22px 24px 20px;
  border-radius: 18px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: #151926;
  color: #eef1f8;
  box-shadow: 0 28px 64px -20px rgba(0, 0, 0, 0.72);
}

:global(html:not(.dark)) .lib-ai-modal {
  border-color: rgba(15, 23, 42, 0.12);
  background: #ffffff;
  color: #0f172a;
  box-shadow: 0 24px 56px -18px rgba(15, 23, 42, 0.25);
}

.lib-ai-modal-head {
  display: flex;
  align-items: center;
  gap: 12px;
}

.lib-ai-modal-ic {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  flex-shrink: 0;
  border-radius: 12px;
  border: 1px solid rgba(52, 211, 153, 0.3);
  background:
    radial-gradient(circle at 25% 20%, rgba(52, 211, 153, 0.24), transparent 65%),
    radial-gradient(circle at 80% 85%, rgba(139, 92, 246, 0.22), transparent 65%),
    rgba(255, 255, 255, 0.04);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.18),
    0 10px 24px -10px rgba(16, 185, 129, 0.45);
}

.lib-ai-modal-ic svg {
  width: 24px;
  height: 24px;
}

:global(html:not(.dark)) .lib-ai-modal-ic {
  border-color: rgba(16, 185, 129, 0.28);
  background: linear-gradient(135deg, rgba(16, 185, 129, 0.12), rgba(56, 189, 248, 0.12));
  box-shadow: 0 8px 18px -10px rgba(16, 185, 129, 0.35);
}

.lib-ai-modal-titles {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.lib-ai-modal-head h3 {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  letter-spacing: -0.015em;
}

.lib-ai-modal-titles span {
  font-size: 12px;
  color: #8b95ab;
}

.lib-ai-modal-desc,
.lib-ai-modal-note {
  margin: 12px 0 0;
  font-size: 13px;
  line-height: 1.62;
  color: #a9b3c7;
}

.lib-ai-modal-note {
  margin-top: 10px;
  padding: 10px 12px;
  border-radius: 11px;
  border: 1px solid rgba(255, 255, 255, 0.08);
  background: rgba(255, 255, 255, 0.035);
  font-size: 12.5px;
}

.lib-ai-modal-desc strong,
.lib-ai-modal-note strong {
  color: #ffffff;
  font-weight: 600;
}

:global(html:not(.dark)) .lib-ai-modal-desc,
:global(html:not(.dark)) .lib-ai-modal-note {
  color: #475569;
}

:global(html:not(.dark)) .lib-ai-modal-note {
  border-color: rgba(15, 23, 42, 0.08);
  background: #f8fafc;
}

:global(html:not(.dark)) .lib-ai-modal-desc strong,
:global(html:not(.dark)) .lib-ai-modal-note strong {
  color: #0f172a;
}

.lib-ai-modal-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 18px;
}

.lib-ai-confirm-btn {
  height: 34px;
  padding: 0 16px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: transparent;
  color: #cbd5e1;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.15s ease;
}

.lib-ai-confirm-btn:hover {
  border-color: rgba(255, 255, 255, 0.28);
  color: #ffffff;
}

.lib-ai-confirm-btn.is-primary {
  border-color: transparent;
  background: #ffffff;
  color: #0e1118;
  font-weight: 600;
}

:global(html:not(.dark)) .lib-ai-confirm-btn {
  border-color: rgba(15, 23, 42, 0.16);
  color: #334155;
}

:global(html:not(.dark)) .lib-ai-confirm-btn.is-primary {
  background: #0f172a;
  color: #ffffff;
}

/* Personal Favorites Star Button on Cards + Dock Toggle */
.lib-card-fav {
  position: absolute;
  top: 10px;
  right: 10px;
  z-index: 4;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.22);
  background: rgba(11, 14, 22, 0.62);
  color: rgba(255, 255, 255, 0.88);
  font-size: 14px;
  line-height: 1;
  backdrop-filter: blur(8px);
  opacity: 0;
  transform: translateY(-2px);
  cursor: pointer;
  transition: opacity 0.16s ease, transform 0.16s ease, background-color 0.16s ease, border-color 0.16s ease, color 0.16s ease;
}

.lib-tw:hover .lib-card-fav,
.lib-card-fav:focus-visible,
.lib-card-fav.is-active {
  opacity: 1;
  transform: translateY(0);
}

.lib-card-fav:hover {
  border-color: rgba(251, 191, 36, 0.55);
  background: rgba(11, 14, 22, 0.82);
  color: #fbbf24;
}

.lib-card-fav.is-active {
  border-color: rgba(251, 191, 36, 0.55);
  background: rgba(251, 191, 36, 0.18);
  color: #fbbf24;
}

.lib-fav-toggle.is-fav-active {
  border-color: rgba(251, 191, 36, 0.55);
  background: rgba(251, 191, 36, 0.14);
  color: #fbbf24;
}

.lib-fav-toggle.is-fav-active .lib-fbtn-badge {
  background: #fbbf24;
  color: #11131a;
}
</style>

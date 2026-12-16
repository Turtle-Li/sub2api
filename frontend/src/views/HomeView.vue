<template>
  <!-- Custom Home Content: Full Page Mode -->
  <div v-if="hasHomeContent" class="min-h-screen">
    <!-- iframe mode -->
    <iframe
      v-if="isHomeContentUrl"
      :src="homeContent.trim()"
      class="h-screen w-full border-0"
      allowfullscreen
    ></iframe>
    <!-- HTML mode - SECURITY: homeContent is admin-only setting, XSS risk is acceptable -->
    <div v-else v-html="homeContent"></div>
  </div>

  <!-- Compact Home Page -->
  <div
    v-else-if="compactHomeEnabled"
    data-testid="compact-home"
    class="relative flex min-h-screen flex-col overflow-hidden bg-gray-50 text-gray-900 dark:bg-[#131620] dark:text-white"
  >
    <div
      aria-hidden="true"
      class="pointer-events-none absolute left-1/2 top-0 h-[420px] w-[760px] -translate-x-1/2 rounded-full opacity-0 blur-3xl dark:opacity-100"
      style="background: radial-gradient(circle, rgba(139, 92, 246, 0.2), rgba(56, 189, 248, 0.08) 55%, transparent 75%)"
    ></div>

    <header class="relative z-20 border-b border-gray-200/80 bg-white/80 px-4 py-4 backdrop-blur-md sm:px-6 dark:border-white/[0.08] dark:bg-[#131620]/75">
      <nav class="mx-auto flex max-w-6xl flex-wrap items-center justify-between gap-3 sm:gap-4">
        <div class="flex min-w-0 flex-1 items-center gap-3">
          <img
            :src="siteLogo || BRAND_MEDIA.brandMark"
            alt="Logo"
            class="h-9 w-9 shrink-0 rounded-xl object-contain"
          />
          <span class="min-w-0 truncate text-base font-semibold tracking-tight">{{ siteName }}</span>
        </div>
        <div class="flex max-w-full shrink-0 flex-wrap items-center justify-end gap-2">
          <LocaleSwitcher />
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl text-gray-500 transition-colors hover:bg-gray-100 dark:text-slate-400 dark:hover:bg-white/[0.06] dark:hover:text-white"
            :title="t('home.viewDocs')"
          >
            <Icon name="book" size="md" />
          </a>
          <router-link
            v-if="showModelPlazaEntry"
            to="/model-plaza"
            class="flex h-10 shrink-0 items-center gap-1.5 rounded-xl px-3 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-slate-300 dark:hover:bg-white/[0.06] dark:hover:text-white"
            :title="t('nav.modelPlaza')"
          >
            <Icon name="grid" size="md" />
            <span class="hidden sm:inline">{{ t('nav.modelPlaza') }}</span>
          </router-link>
          <router-link to="/status" class="flex h-10 shrink-0 items-center rounded-xl px-3 text-sm text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-slate-300 dark:hover:bg-white/[0.06] dark:hover:text-white">{{ t('nav.channelStatus') }}</router-link>
          <button
            class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl text-gray-500 transition-colors hover:bg-gray-100 dark:text-slate-400 dark:hover:bg-white/[0.06] dark:hover:text-white"
            :title="isDark ? t('home.switchToLight') : t('home.switchToDark')"
            @click="toggleTheme"
          >
            <Icon v-if="isDark" name="sun" size="md" />
            <Icon v-else name="moon" size="md" />
          </button>
          <router-link
            :to="isAuthenticated ? dashboardPath : '/login'"
            class="inline-flex min-h-10 shrink-0 items-center justify-center rounded-full bg-gray-900 px-5 py-2 text-sm font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200"
          >
            {{ isAuthenticated ? t('home.dashboard') : t('home.login') }}
          </router-link>
        </div>
      </nav>
    </header>

    <main class="relative z-10 flex min-w-0 flex-1 items-center justify-center px-4 py-16 sm:px-6">
      <div class="min-w-0 max-w-2xl text-center">
        <div class="mx-auto mb-7 flex h-20 w-20 items-center justify-center rounded-3xl border border-gray-200/80 bg-white p-3 shadow-lg dark:border-white/[0.1] dark:bg-white/[0.04]">
          <img
            :src="siteLogo || BRAND_MEDIA.brandMark"
            alt="Logo"
            class="h-full w-full object-contain"
          />
        </div>
        <h1 class="[overflow-wrap:anywhere] text-4xl font-bold tracking-tight md:text-5xl">{{ siteName }}</h1>
        <p class="mt-4 whitespace-pre-wrap [overflow-wrap:anywhere] text-base leading-relaxed text-gray-600 dark:text-slate-400">{{ siteSubtitle }}</p>
        <router-link
          :to="isAuthenticated ? dashboardPath : '/login'"
          class="mt-8 inline-flex min-h-11 items-center justify-center gap-2 rounded-full bg-gray-900 px-7 py-3 text-sm font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200"
        >
          <span>{{ isAuthenticated ? t('home.goToDashboard') : t('home.login') }}</span>
          <Icon name="arrowRight" size="sm" />
        </router-link>
      </div>
    </main>

    <footer class="relative z-10 min-w-0 border-t border-gray-200/80 px-4 py-5 text-center text-sm text-gray-500 [overflow-wrap:anywhere] sm:px-6 dark:border-white/[0.08] dark:text-slate-500">
      &copy; {{ currentYear }} {{ siteName }}
    </footer>
  </div>

  <!-- Default Home Page -->
  <div
    v-else
    class="relative flex min-h-screen flex-col overflow-hidden bg-gray-50 text-gray-900 dark:bg-[#131620] dark:text-white"
  >
    <!-- Ambient Gallery Backdrop -->
    <div class="pointer-events-none absolute inset-0 overflow-hidden" aria-hidden="true">
      <img
        :src="BRAND_MEDIA.dashboardHeroBackdrop"
        alt=""
        class="h-[640px] w-full object-cover opacity-0 transition-opacity duration-700 dark:opacity-30"
      />
      <div class="absolute inset-0 hidden bg-gradient-to-b from-[#131620]/25 via-[#131620]/75 to-[#131620] dark:block"></div>
      <div
        class="absolute -right-32 -top-36 h-[460px] w-[460px] rounded-full blur-3xl"
        style="background: radial-gradient(circle, rgba(139, 92, 246, 0.22), transparent 70%)"
      ></div>
      <div
        class="absolute -left-32 top-1/3 h-[420px] w-[420px] rounded-full blur-3xl"
        style="background: radial-gradient(circle, rgba(56, 189, 248, 0.14), transparent 70%)"
      ></div>
    </div>

    <!-- Floating Glass Header -->
    <header class="relative z-20 px-4 py-4 sm:px-6">
      <nav class="mx-auto flex max-w-6xl items-center justify-between rounded-full border border-gray-200/80 bg-white/80 px-4 py-2.5 shadow-sm backdrop-blur-xl dark:border-white/[0.09] dark:bg-[#1a1f2d]/80">
        <!-- Logo -->
        <div class="flex items-center gap-2.5">
          <div class="flex h-9 w-9 items-center justify-center overflow-hidden rounded-xl border border-gray-200/80 bg-white p-1 dark:border-white/[0.1] dark:bg-white/[0.05]">
            <img :src="siteLogo || BRAND_MEDIA.brandMark" alt="Logo" class="h-full w-full object-contain" />
          </div>
          <span class="hidden text-sm font-semibold tracking-tight text-gray-900 dark:text-white sm:inline">{{ siteName }}</span>
        </div>

        <!-- Nav Actions -->
        <div class="flex items-center gap-1.5 sm:gap-2">
          <!-- Model Plaza Link -->
          <router-link
            v-if="showModelPlazaEntry"
            to="/model-plaza"
            class="inline-flex items-center gap-1.5 rounded-full px-3 py-1.5 text-xs font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:text-slate-300 dark:hover:bg-white/[0.07] dark:hover:text-white"
            :title="t('nav.modelPlaza')"
          >
            <Icon name="grid" size="sm" />
            <span class="hidden sm:inline">{{ t('nav.modelPlaza') }}</span>
          </router-link>

          <!-- Doc Link -->
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="rounded-full p-2 text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-800 dark:text-slate-400 dark:hover:bg-white/[0.07] dark:hover:text-white"
            :title="t('home.viewDocs')"
          >
            <Icon name="book" size="sm" />
          </a>

          <!-- Language Switcher -->
          <LocaleSwitcher />

          <!-- UI Version Toggle (Classic <-> Next) -->
          <button
            type="button"
            data-test="home-ui-version-toggle"
            @click="handleToggleUiVersion"
            class="hidden items-center gap-1.5 rounded-full border px-3 py-1.5 text-xs font-medium transition-colors sm:inline-flex"
            :class="
              isNextUi
                ? 'border-gray-200 bg-white/80 text-gray-700 hover:bg-gray-100 dark:border-white/[0.12] dark:bg-white/[0.06] dark:text-[#d5dce8] dark:hover:bg-white/[0.12] dark:hover:text-white'
                : 'border-violet-500/30 bg-violet-50 text-violet-700 hover:bg-violet-100 dark:border-violet-400/35 dark:bg-violet-500/15 dark:text-violet-200 dark:hover:bg-violet-500/25'
            "
          >
            <span v-if="!isNextUi" class="h-1.5 w-1.5 rounded-full bg-violet-500 dark:bg-violet-300" />
            <span>{{ isNextUi ? (isEnLocale ? 'Classic UI' : '切回旧版') : (isEnLocale ? 'Try New UI' : '体验新版') }}</span>
          </button>

          <!-- Theme Toggle (Classic UI only; Next UI uses unified studio dark) -->
          <button
            v-if="!isNextUi"
            @click="toggleTheme"
            class="rounded-full p-2 text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-800 dark:text-slate-400 dark:hover:bg-white/[0.07] dark:hover:text-white"
            :title="isDark ? t('home.switchToLight') : t('home.switchToDark')"
          >
            <Icon v-if="isDark" name="sun" size="sm" />
            <Icon v-else name="moon" size="sm" />
          </button>

          <!-- Login / Dashboard Button -->
          <router-link
            v-if="isAuthenticated"
            :to="dashboardPath"
            class="inline-flex items-center gap-1.5 rounded-full bg-gray-900 py-1.5 pl-1.5 pr-3.5 text-xs font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200"
          >
            <span
              class="flex h-5 w-5 items-center justify-center rounded-full bg-gradient-to-br from-violet-500 to-sky-500 text-[10px] font-semibold text-white"
            >
              {{ userInitial }}
            </span>
            <span>{{ t('home.dashboard') }}</span>
            <svg
              class="h-3 w-3 opacity-70"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
              stroke-width="2"
            >
              <path
                stroke-linecap="round"
                stroke-linejoin="round"
                d="M4.5 19.5l15-15m0 0H8.25m11.25 0v11.25"
              />
            </svg>
          </router-link>
          <router-link
            v-else
            to="/login"
            class="inline-flex items-center rounded-full bg-gray-900 px-4 py-1.5 text-xs font-semibold text-white transition-colors hover:bg-gray-800 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200"
          >
            {{ t('home.login') }}
          </router-link>
        </div>
      </nav>
    </header>

    <!-- Main Content -->
    <main class="relative z-10 flex-1 px-6 pb-20 pt-12 sm:pt-16">
      <div class="mx-auto max-w-6xl">
        <!-- Hero Section -->
        <div class="mb-16 flex flex-col items-center justify-between gap-12 lg:flex-row lg:gap-16">
          <!-- Left: Editorial Copy -->
          <div class="flex-1 text-center lg:text-left">
            <div class="mb-5 inline-flex items-center gap-2 rounded-full border border-violet-500/25 bg-violet-500/10 px-3.5 py-1 text-xs font-medium text-violet-700 dark:text-violet-300">
              <span class="h-1.5 w-1.5 rounded-full bg-violet-400"></span>
              <span>Claude · OpenAI · Gemini · CLI</span>
            </div>

            <h1
              class="mb-5 text-4xl font-bold tracking-tight text-gray-900 dark:text-white md:text-5xl lg:text-[56px] lg:leading-[1.08]"
            >
              {{ siteName }}
            </h1>
            <p class="mx-auto mb-8 max-w-xl text-balance text-base leading-relaxed text-gray-600 dark:text-slate-300 md:text-lg lg:mx-0">
              {{ siteSubtitle }}
            </p>

            <!-- CTA Actions -->
            <div class="flex flex-wrap items-center justify-center gap-3 lg:justify-start">
              <router-link
                :to="isAuthenticated ? dashboardPath : '/login'"
                class="inline-flex items-center gap-2 rounded-full bg-gray-900 px-7 py-3.5 text-sm font-semibold text-white transition-all hover:bg-gray-800 dark:bg-white dark:text-[#07080c] dark:hover:bg-slate-200"
              >
                <span>{{ isAuthenticated ? t('home.goToDashboard') : t('home.getStarted') }}</span>
                <Icon name="arrowRight" size="sm" :stroke-width="2" />
              </router-link>

              <router-link
                v-if="showModelPlazaEntry"
                to="/model-plaza"
                class="inline-flex items-center gap-2 rounded-full border border-gray-300 bg-white/80 px-6 py-3.5 text-sm font-medium text-gray-800 backdrop-blur-sm transition-colors hover:bg-gray-100 dark:border-white/[0.14] dark:bg-white/[0.04] dark:text-slate-100 dark:hover:bg-white/[0.09]"
              >
                <Icon name="grid" size="sm" />
                <span>{{ t('nav.modelPlaza') }}</span>
              </router-link>
            </div>

            <!-- Subtle Capability Pills -->
            <div class="mt-9 flex flex-wrap items-center justify-center gap-2.5 lg:justify-start">
              <div
                class="inline-flex items-center gap-2 rounded-full border border-gray-200/80 bg-white/80 px-3.5 py-1.5 text-xs font-medium text-gray-700 backdrop-blur-sm dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-slate-300"
              >
                <Icon name="swap" size="xs" class="text-violet-500 dark:text-violet-400" />
                <span>{{ t('home.tags.subscriptionToApi') }}</span>
              </div>
              <div
                class="inline-flex items-center gap-2 rounded-full border border-gray-200/80 bg-white/80 px-3.5 py-1.5 text-xs font-medium text-gray-700 backdrop-blur-sm dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-slate-300"
              >
                <Icon name="shield" size="xs" class="text-sky-500 dark:text-sky-400" />
                <span>{{ t('home.tags.stickySession') }}</span>
              </div>
              <div
                class="inline-flex items-center gap-2 rounded-full border border-gray-200/80 bg-white/80 px-3.5 py-1.5 text-xs font-medium text-gray-700 backdrop-blur-sm dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-slate-300"
              >
                <Icon name="chart" size="xs" class="text-emerald-500 dark:text-emerald-400" />
                <span>{{ t('home.tags.realtimeBilling') }}</span>
              </div>
            </div>
          </div>

          <!-- Right: Terminal Stage -->
          <div class="flex flex-1 justify-center lg:justify-end">
            <div class="terminal-container">
              <div class="terminal-window">
                <!-- Window header -->
                <div class="terminal-header">
                  <div class="terminal-buttons">
                    <span class="btn-close"></span>
                    <span class="btn-minimize"></span>
                    <span class="btn-maximize"></span>
                  </div>
                  <span class="terminal-title">api-gateway · live</span>
                </div>
                <!-- Terminal content -->
                <div class="terminal-body">
                  <div class="code-line line-1">
                    <span class="code-prompt">$</span>
                    <span class="code-cmd">curl</span>
                    <span class="code-flag">-X POST</span>
                    <span class="code-url">/v1/messages</span>
                  </div>
                  <div class="code-line line-2">
                    <span class="code-comment"># Routing to upstream...</span>
                  </div>
                  <div class="code-line line-3">
                    <span class="code-success">200 OK</span>
                    <span class="code-response">{ "content": "Hello!" }</span>
                  </div>
                  <div class="code-line line-4">
                    <span class="code-prompt">$</span>
                    <span class="cursor"></span>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>

        <!-- Features Bento Grid -->
        <div class="mb-20 grid gap-5 md:grid-cols-3">
          <!-- Feature 1: Unified Gateway -->
          <div
            class="group rounded-3xl border border-gray-200/80 bg-white/90 p-7 backdrop-blur-md transition-all duration-300 hover:-translate-y-0.5 hover:border-gray-300 dark:border-white/[0.08] dark:bg-[#1b202e]/85 dark:hover:border-white/[0.16]"
          >
            <div
              class="mb-5 flex h-11 w-11 items-center justify-center rounded-2xl border border-sky-500/20 bg-sky-500/10 text-sky-600 dark:text-sky-300"
            >
              <Icon name="server" size="md" />
            </div>
            <h3 class="mb-2 text-lg font-semibold tracking-tight text-gray-900 dark:text-white">
              {{ t('home.features.unifiedGateway') }}
            </h3>
            <p class="text-sm leading-relaxed text-gray-600 dark:text-slate-400">
              {{ t('home.features.unifiedGatewayDesc') }}
            </p>
          </div>

          <!-- Feature 2: Account Pool -->
          <div
            class="group rounded-3xl border border-gray-200/80 bg-white/90 p-7 backdrop-blur-md transition-all duration-300 hover:-translate-y-0.5 hover:border-gray-300 dark:border-white/[0.08] dark:bg-[#1b202e]/85 dark:hover:border-white/[0.16]"
          >
            <div
              class="mb-5 flex h-11 w-11 items-center justify-center rounded-2xl border border-violet-500/20 bg-violet-500/10 text-violet-600 dark:text-violet-300"
            >
              <svg
                class="h-5 w-5"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
                stroke-width="1.6"
              >
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  d="M18 18.72a9.094 9.094 0 003.741-.479 3 3 0 00-4.682-2.72m.94 3.198l.001.031c0 .225-.012.447-.037.666A11.944 11.944 0 0112 21c-2.17 0-4.207-.576-5.963-1.584A6.062 6.062 0 016 18.719m12 0a5.971 5.971 0 00-.941-3.197m0 0A5.995 5.995 0 0012 12.75a5.995 5.995 0 00-5.058 2.772m0 0a3 3 0 00-4.681 2.72 8.986 8.986 0 003.74.477m.94-3.197a5.971 5.971 0 00-.94 3.197M15 6.75a3 3 0 11-6 0 3 3 0 016 0zm6 3a2.25 2.25 0 11-4.5 0 2.25 2.25 0 014.5 0zm-13.5 0a2.25 2.25 0 11-4.5 0 2.25 2.25 0 014.5 0z"
                />
              </svg>
            </div>
            <h3 class="mb-2 text-lg font-semibold tracking-tight text-gray-900 dark:text-white">
              {{ t('home.features.multiAccount') }}
            </h3>
            <p class="text-sm leading-relaxed text-gray-600 dark:text-slate-400">
              {{ t('home.features.multiAccountDesc') }}
            </p>
          </div>

          <!-- Feature 3: Billing & Quota -->
          <div
            class="group rounded-3xl border border-gray-200/80 bg-white/90 p-7 backdrop-blur-md transition-all duration-300 hover:-translate-y-0.5 hover:border-gray-300 dark:border-white/[0.08] dark:bg-[#1b202e]/85 dark:hover:border-white/[0.16]"
          >
            <div
              class="mb-5 flex h-11 w-11 items-center justify-center rounded-2xl border border-emerald-500/20 bg-emerald-500/10 text-emerald-600 dark:text-emerald-300"
            >
              <svg
                class="h-5 w-5"
                fill="none"
                viewBox="0 0 24 24"
                stroke="currentColor"
                stroke-width="1.6"
              >
                <path
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  d="M2.25 18.75a60.07 60.07 0 0115.797 2.101c.727.198 1.453-.342 1.453-1.096V18.75M3.75 4.5v.75A.75.75 0 013 6h-.75m0 0v-.375c0-.621.504-1.125 1.125-1.125H20.25M2.25 6v9m18-10.5v.75c0 .414.336.75.75.75h.75m-1.5-1.5h.375c.621 0 1.125.504 1.125 1.125v9.75c0 .621-.504 1.125-1.125 1.125h-.375m1.5-1.5H21a.75.75 0 00-.75.75v.75m0 0H3.75m0 0h-.375a1.125 1.125 0 01-1.125-1.125V15m1.5 1.5v-.75A.75.75 0 003 15h-.75M15 10.5a3 3 0 11-6 0 3 3 0 016 0zm3 0h.008v.008H18V10.5zm-12 0h.008v.008H6V10.5z"
                />
              </svg>
            </div>
            <h3 class="mb-2 text-lg font-semibold tracking-tight text-gray-900 dark:text-white">
              {{ t('home.features.balanceQuota') }}
            </h3>
            <p class="text-sm leading-relaxed text-gray-600 dark:text-slate-400">
              {{ t('home.features.balanceQuotaDesc') }}
            </p>
          </div>
        </div>

        <!-- Supported Providers -->
        <div class="mb-8 text-center">
          <h2 class="mb-2.5 text-2xl font-semibold tracking-tight text-gray-900 dark:text-white sm:text-3xl">
            {{ t('home.providers.title') }}
          </h2>
          <p class="text-sm text-gray-600 dark:text-slate-400">
            {{ t('home.providers.description') }}
          </p>
        </div>

        <div class="mb-10 flex flex-wrap items-center justify-center gap-3.5">
          <!-- Claude -->
          <div
            class="flex items-center gap-2.5 rounded-2xl border border-gray-200/80 bg-white/90 px-5 py-3 backdrop-blur-sm dark:border-white/[0.09] dark:bg-[#1b202e]/90"
          >
            <div class="flex h-8 w-8 items-center justify-center rounded-xl bg-gradient-to-br from-orange-400 to-amber-500">
              <span class="text-xs font-bold text-white">C</span>
            </div>
            <span class="text-sm font-medium text-gray-800 dark:text-slate-100">{{ t('home.providers.claude') }}</span>
            <span class="rounded-full bg-emerald-500/15 px-2 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-300">{{ t('home.providers.supported') }}</span>
          </div>
          <!-- GPT -->
          <div
            class="flex items-center gap-2.5 rounded-2xl border border-gray-200/80 bg-white/90 px-5 py-3 backdrop-blur-sm dark:border-white/[0.09] dark:bg-[#1b202e]/90"
          >
            <div class="flex h-8 w-8 items-center justify-center rounded-xl bg-gradient-to-br from-emerald-500 to-teal-600">
              <span class="text-xs font-bold text-white">G</span>
            </div>
            <span class="text-sm font-medium text-gray-800 dark:text-slate-100">GPT</span>
            <span class="rounded-full bg-emerald-500/15 px-2 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-300">{{ t('home.providers.supported') }}</span>
          </div>
          <!-- Gemini -->
          <div
            class="flex items-center gap-2.5 rounded-2xl border border-gray-200/80 bg-white/90 px-5 py-3 backdrop-blur-sm dark:border-white/[0.09] dark:bg-[#1b202e]/90"
          >
            <div class="flex h-8 w-8 items-center justify-center rounded-xl bg-gradient-to-br from-sky-500 to-indigo-600">
              <span class="text-xs font-bold text-white">G</span>
            </div>
            <span class="text-sm font-medium text-gray-800 dark:text-slate-100">{{ t('home.providers.gemini') }}</span>
            <span class="rounded-full bg-emerald-500/15 px-2 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-300">{{ t('home.providers.supported') }}</span>
          </div>
          <!-- Antigravity -->
          <div
            class="flex items-center gap-2.5 rounded-2xl border border-gray-200/80 bg-white/90 px-5 py-3 backdrop-blur-sm dark:border-white/[0.09] dark:bg-[#1b202e]/90"
          >
            <div class="flex h-8 w-8 items-center justify-center rounded-xl bg-gradient-to-br from-violet-500 to-fuchsia-600">
              <span class="text-xs font-bold text-white">A</span>
            </div>
            <span class="text-sm font-medium text-gray-800 dark:text-slate-100">{{ t('home.providers.antigravity') }}</span>
            <span class="rounded-full bg-emerald-500/15 px-2 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-300">{{ t('home.providers.supported') }}</span>
          </div>
          <!-- More -->
          <div
            class="flex items-center gap-2.5 rounded-2xl border border-dashed border-gray-300/80 bg-white/50 px-5 py-3 opacity-75 backdrop-blur-sm dark:border-white/[0.12] dark:bg-white/[0.02]"
          >
            <div class="flex h-8 w-8 items-center justify-center rounded-xl bg-gray-200 text-gray-600 dark:bg-white/[0.08] dark:text-slate-300">
              <span class="text-xs font-bold">+</span>
            </div>
            <span class="text-sm font-medium text-gray-700 dark:text-slate-300">{{ t('home.providers.more') }}</span>
            <span class="rounded-full bg-gray-100 px-2 py-0.5 text-[10px] font-medium text-gray-500 dark:bg-white/[0.06] dark:text-slate-400">{{ t('home.providers.soon') }}</span>
          </div>
        </div>
      </div>
    </main>

    <!-- Footer -->
    <footer class="relative z-10 border-t border-gray-200/70 px-6 py-7 dark:border-white/[0.07]">
      <div
        class="mx-auto flex max-w-6xl flex-col items-center justify-between gap-4 text-center sm:flex-row sm:text-left"
      >
        <p class="text-xs text-gray-500 dark:text-slate-500">
          &copy; {{ currentYear }} {{ siteName }}. {{ t('home.footer.allRightsReserved') }}
        </p>
        <div class="flex items-center gap-5">
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="text-xs text-gray-500 transition-colors hover:text-gray-800 dark:text-slate-400 dark:hover:text-white"
          >
            {{ t('home.docs') }}
          </a>
          <a
            :href="githubUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="text-xs text-gray-500 transition-colors hover:text-gray-800 dark:text-slate-400 dark:hover:text-white"
          >
            GitHub
          </a>
        </div>
      </div>
    </footer>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore, useAppStore } from '@/stores'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import Icon from '@/components/icons/Icon.vue'
import { sanitizeUrl } from '@/utils/url'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { BRAND_MEDIA } from '@/config/brandMedia'
import { useUserUiVersion } from '@/composables/useUserUiVersion'

const { t, locale } = useI18n()
const { isNextUi, toggleUserUiVersion } = useUserUiVersion()
const isEnLocale = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))

const authStore = useAuthStore()
const appStore = useAppStore()

// Site settings - directly from appStore (already initialized from injected config)
const siteName = computed(() => appStore.cachedPublicSettings?.site_name || appStore.siteName || 'Sub2API')
const siteLogo = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.site_logo || appStore.siteLogo || '', { allowRelative: true, allowDataUrl: true }))
const siteSubtitle = computed(() => appStore.cachedPublicSettings?.site_subtitle || 'AI API Gateway Platform')
const docUrl = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.doc_url || appStore.docUrl || ''))
const homeContent = computed(() => appStore.cachedPublicSettings?.home_content || '')
const hasHomeContent = computed(() => homeContent.value.trim().length > 0)
const compactHomeEnabled = computed(() => appStore.cachedPublicSettings?.compact_home_enabled === true)
const modelPlazaEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.modelPlaza))

// Check if homeContent is a URL (for iframe display)
const isHomeContentUrl = computed(() => {
  const content = homeContent.value.trim()
  return content.startsWith('http://') || content.startsWith('https://')
})

// Theme
const isDark = ref(document.documentElement.classList.contains('dark'))

// GitHub URL
const githubUrl = 'https://github.com/Wei-Shaw/sub2api'

// Auth state
const isAuthenticated = computed(() => authStore.isAuthenticated)
const modelPlazaRequiresAuth = computed(
  () => appStore.cachedPublicSettings?.model_plaza_require_auth === true,
)
const showModelPlazaEntry = computed(
  () => modelPlazaEnabled.value && (isAuthenticated.value || !modelPlazaRequiresAuth.value),
)
const isAdmin = computed(() => authStore.isAdmin)
const dashboardPath = computed(() => isAdmin.value ? '/admin/dashboard' : '/dashboard')
const userInitial = computed(() => {
  const user = authStore.user
  if (!user || !user.email) return ''
  return user.email.charAt(0).toUpperCase()
})

// Current year for footer
const currentYear = computed(() => new Date().getFullYear())

// Toggle theme
function toggleTheme() {
  isDark.value = !isDark.value
  document.documentElement.classList.toggle('dark', isDark.value)
  localStorage.setItem('theme', isDark.value ? 'dark' : 'light')
}

// Toggle UI version and sync dark mode indicator
function handleToggleUiVersion() {
  toggleUserUiVersion()
  isDark.value = document.documentElement.classList.contains('dark')
}

// Initialize theme — Next UI uses unified studio dark; Classic UI honors saved/system preference
function initTheme() {
  const savedTheme = localStorage.getItem('theme')
  if (isNextUi.value) {
    isDark.value = true
    document.documentElement.classList.add('dark')
    return
  }
  const preferDark =
    savedTheme === 'dark' ||
    (!savedTheme && typeof window.matchMedia === 'function' && window.matchMedia('(prefers-color-scheme: dark)').matches)
  isDark.value = preferDark
  document.documentElement.classList.toggle('dark', preferDark)
}

onMounted(() => {
  initTheme()

  // Check auth state
  authStore.checkAuth()

  // Ensure public settings are loaded (will use cache if already loaded from injected config)
  if (!appStore.publicSettingsLoaded) {
    appStore.fetchPublicSettings()
  }
})
</script>

<style scoped>
/* Terminal Container */
.terminal-container {
  position: relative;
  display: inline-block;
}

/* Terminal Window */
.terminal-window {
  width: 440px;
  max-width: 100%;
  background: linear-gradient(160deg, rgba(31, 37, 54, 0.96) 0%, rgba(21, 25, 37, 0.98) 100%);
  border-radius: 22px;
  box-shadow:
    0 28px 60px -20px rgba(0, 0, 0, 0.72),
    0 0 0 1px rgba(255, 255, 255, 0.1),
    0 0 48px -12px rgba(139, 92, 246, 0.25),
    inset 0 1px 0 rgba(255, 255, 255, 0.08);
  overflow: hidden;
  transition: transform 0.3s ease, box-shadow 0.3s ease;
}

.terminal-window:hover {
  transform: translateY(-3px);
  box-shadow:
    0 32px 64px -20px rgba(0, 0, 0, 0.8),
    0 0 0 1px rgba(167, 139, 250, 0.28),
    0 0 56px -10px rgba(139, 92, 246, 0.32),
    inset 0 1px 0 rgba(255, 255, 255, 0.12);
}

/* Terminal Header */
.terminal-header {
  display: flex;
  align-items: center;
  padding: 13px 18px;
  background: rgba(255, 255, 255, 0.03);
  border-bottom: 1px solid rgba(255, 255, 255, 0.07);
}

.terminal-buttons {
  display: flex;
  gap: 8px;
}

.terminal-buttons span {
  width: 12px;
  height: 12px;
  border-radius: 50%;
}

.btn-close {
  background: #ef4444;
}
.btn-minimize {
  background: #eab308;
}
.btn-maximize {
  background: #22c55e;
}

.terminal-title {
  flex: 1;
  text-align: center;
  font-size: 12px;
  font-family: ui-monospace, monospace;
  color: #64748b;
  margin-right: 52px;
}

/* Terminal Body */
.terminal-body {
  padding: 20px 24px;
  font-family: ui-monospace, 'Fira Code', monospace;
  font-size: 14px;
  line-height: 2;
}

.code-line {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  opacity: 0;
  animation: line-appear 0.5s ease forwards;
}

.line-1 {
  animation-delay: 0.3s;
}
.line-2 {
  animation-delay: 1s;
}
.line-3 {
  animation-delay: 1.8s;
}
.line-4 {
  animation-delay: 2.5s;
}

@keyframes line-appear {
  from {
    opacity: 0;
    transform: translateY(5px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

.code-prompt {
  color: #22c55e;
  font-weight: bold;
}
.code-cmd {
  color: #38bdf8;
}
.code-flag {
  color: #a78bfa;
}
.code-url {
  color: #14b8a6;
}
.code-comment {
  color: #64748b;
  font-style: italic;
}
.code-success {
  color: #22c55e;
  background: rgba(34, 197, 94, 0.15);
  padding: 2px 8px;
  border-radius: 4px;
  font-weight: 600;
}
.code-response {
  color: #fbbf24;
}

/* Blinking Cursor */
.cursor {
  display: inline-block;
  width: 8px;
  height: 16px;
  background: #22c55e;
  animation: blink 1s step-end infinite;
}

@keyframes blink {
  0%,
  50% {
    opacity: 1;
  }
  51%,
  100% {
    opacity: 0;
  }
}

/* Dark mode adjustments */
:deep(.dark) .terminal-window {
  box-shadow:
    0 28px 60px -20px rgba(0, 0, 0, 0.78),
    0 0 0 1px rgba(167, 139, 250, 0.22),
    0 0 54px -10px rgba(139, 92, 246, 0.28),
    inset 0 1px 0 rgba(255, 255, 255, 0.1);
}
</style>

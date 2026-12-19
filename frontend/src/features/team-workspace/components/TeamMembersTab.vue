<template>
  <div class="space-y-6">
    <!-- Members Card -->
    <div class="overflow-hidden rounded-2xl border border-gray-200/80 bg-white shadow-sm dark:border-dark-700 dark:bg-dark-800">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-100 px-5 py-4 dark:border-dark-700">
        <div>
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.members.title') }}</h3>
          <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
            {{ members.length }} {{ t('team.roles.member') }} ·
            {{ isEnLocale ? `Team Pool ${teamEffectiveConcurrency || '∞'} · New Member Default 5` : `团队总池 ${teamEffectiveConcurrency || '不限'} · 新成员默认 5 并发` }}
          </p>
        </div>
        <div class="flex items-center gap-2">
          <button
            v-if="isSeatMode && isManager"
            type="button"
            class="btn btn-secondary btn-sm"
            data-test="members-manage-seats-btn"
            @click="emit('manage-seats')"
          >
            {{ t('team.subscription.assignSeatBtn') }}
          </button>
          <button type="button" class="btn btn-secondary btn-sm" @click="emit('refresh')">
            {{ t('team.common.refresh') }}
          </button>
          <div
            v-if="isManager"
            class="group/invite relative inline-flex"
            :class="{ 'cursor-not-allowed': !canCreateInvite }"
          >
            <button
              type="button"
              class="btn btn-sm"
              :class="canCreateInvite
                ? 'btn-primary'
                : 'pointer-events-none bg-gray-200 text-gray-500 shadow-none disabled:opacity-100 dark:bg-dark-700 dark:text-gray-400'"
              :disabled="!canCreateInvite"
              data-test="members-invite-btn"
              @click="openInviteModal"
            >
              {{ t('team.members.inviteBtn') }}
            </button>
            <div
              v-if="writesEnabled && team.status !== 'active'"
              role="tooltip"
              class="pointer-events-none absolute bottom-full right-0 z-50 mb-2 whitespace-nowrap rounded-lg bg-gray-900 px-2.5 py-1.5 text-xs font-medium text-white opacity-0 shadow-lg transition-opacity duration-150 group-hover/invite:opacity-100 dark:bg-dark-600"
            >
              {{ t('team.members.inviteInactiveTooltip') }}
            </div>
          </div>
        </div>
      </div>

      <div class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-3">{{ t('team.members.memberCol') }}</th>
              <th class="px-4 py-3">{{ t('team.common.role') }}</th>
              <th class="px-4 py-3">{{ t('team.common.status') }}</th>
              <th v-if="isSeatMode" class="px-4 py-3 min-w-[180px]">{{ t('team.subscription.seatNoCol') }} / 额度</th>
              <th class="px-4 py-3 min-w-[220px]">{{ t('team.members.budgetCol') }}</th>
              <th class="px-4 py-3">{{ t('team.members.limitsCol') }}</th>
              <th v-if="isManager" class="px-5 py-3 text-right">{{ t('team.common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-if="members.length === 0">
              <td :colspan="(isManager ? 6 : 5) + (isSeatMode ? 1 : 0)" class="px-5 py-8 text-center text-xs text-gray-400">
                {{ t('team.common.noData') }}
              </td>
            </tr>
            <tr v-for="m in sortedMembers" :key="m.user_id" class="transition-colors hover:bg-gray-50/70 dark:hover:bg-dark-700/30">
              <td class="whitespace-nowrap px-5 py-3.5">
                <div class="flex items-center gap-3">
                  <div
                    class="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl text-xs font-semibold"
                    :class="m.role === 'owner'
                      ? 'bg-violet-100 text-violet-700 dark:bg-violet-500/20 dark:text-violet-300'
                      : m.role === 'admin'
                        ? 'bg-sky-100 text-sky-700 dark:bg-sky-500/20 dark:text-sky-300'
                        : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-200'"
                  >
                    {{ memberAvatarLetter(m) }}
                  </div>
                  <div class="min-w-0">
                    <div class="flex items-center gap-1.5">
                      <p class="font-medium text-gray-900 dark:text-white">{{ m.username || `#${m.user_id}` }}</p>
                      <span
                        v-if="currentUserId && m.user_id === currentUserId"
                        data-test="member-self-badge"
                        class="inline-flex rounded-md bg-violet-50 px-1.5 py-0.5 text-[10px] font-medium text-violet-700 dark:bg-violet-500/20 dark:text-violet-300"
                      >
                        {{ isEnLocale ? 'You' : '我' }}
                      </span>
                    </div>
                    <p class="text-xs text-gray-500 dark:text-gray-400">{{ m.email || `UID ${m.user_id}` }}</p>
                  </div>
                </div>
              </td>
              <td class="whitespace-nowrap px-4 py-3.5">
                <span class="inline-flex rounded-full px-2.5 py-0.5 text-xs font-medium" :class="roleBadgeClass(m.role)">
                  {{ t(`team.roles.${m.role}`) }}
                </span>
              </td>
              <td class="whitespace-nowrap px-4 py-3.5">
                <span class="inline-flex rounded-full px-2.5 py-0.5 text-xs font-medium" :class="statusBadgeClass(m.status)">
                  {{ t(`team.status.${m.status}`) }}
                </span>
              </td>
              <td v-if="isSeatMode" class="px-4 py-3.5 text-xs tabular-nums">
                <span v-if="isPeerRedacted(m)" class="text-xs text-gray-400 dark:text-gray-500">
                  {{ isEnLocale ? 'Private' : '仅本人/管理员可见' }}
                </span>
                <template v-else-if="memberSeat(m)">
                  <div class="flex items-center gap-1.5">
                    <span class="inline-flex rounded-md bg-indigo-50 px-1.5 py-0.5 font-mono text-[11px] font-semibold text-indigo-700 dark:bg-indigo-950/40 dark:text-indigo-300">
                      #{{ memberSeat(m)!.seat_no }}
                    </span>
                    <span class="font-medium text-gray-900 dark:text-white">
                      {{ formatDecimalCredit(memberSeat(m)!.remaining_amount, subCurrency) }}
                    </span>
                    <span class="text-gray-400">
                      / {{ formatDecimalCredit(memberSeat(m)!.quota_limit, subCurrency) }}
                    </span>
                  </div>
                  <p class="mt-1 text-[11px] text-gray-400">
                    到期 {{ formatDateTime(memberSeat(m)!.expires_at) }}
                  </p>
                </template>
                <span v-else class="inline-flex rounded-full bg-gray-100 px-2 py-0.5 text-[11px] text-gray-500 dark:bg-dark-700 dark:text-gray-400">
                  {{ t('team.subscription.seatUnassignedLabel') }}
                </span>
              </td>
              <td class="px-4 py-3.5 space-y-2">
                <span v-if="isPeerRedacted(m)" class="text-xs text-gray-400 dark:text-gray-500">
                  {{ isEnLocale ? 'Private' : '仅本人/管理员可见' }}
                </span>
                <div v-else-if="m.wallet_enabled === false" data-test="member-wallet-disabled-cell" class="space-y-1">
                  <span class="inline-flex items-center rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-600 dark:bg-dark-700 dark:text-gray-300">
                    {{ t('team.members.walletDisabledBadge') }}
                  </span>
                  <p class="text-[11px] text-gray-400 dark:text-gray-500">
                    {{ t('team.members.walletDisabledDesc') }}
                  </p>
                </div>
                <template v-else>
                  <BudgetProgressBar
                    :label="t('team.common.daily')"
                    :spent="m.daily_spent"
                    :cap="m.daily_budget_cap"
                    :alert-threshold-pct="m.alert_threshold_pct"
                  />
                  <BudgetProgressBar
                    :label="t('team.common.monthly')"
                    :spent="m.monthly_spent"
                    :cap="m.monthly_budget_cap"
                    :alert-threshold-pct="m.alert_threshold_pct"
                  />
                </template>
              </td>
              <td class="whitespace-nowrap px-4 py-3.5 text-xs text-gray-600 tabular-nums dark:text-gray-300">
                <span v-if="isPeerRedacted(m)" class="text-xs text-gray-400 dark:text-gray-500">
                  {{ isEnLocale ? 'Private' : '仅本人/管理员可见' }}
                </span>
                <template v-else>
                  <div class="flex items-center gap-1.5">
                    <span class="font-semibold text-gray-900 dark:text-white">
                      {{
                        memberEffectiveConcurrency(m) > 0
                          ? (isEnLocale ? `Eff ${memberEffectiveConcurrency(m)}` : `生效并发 ${memberEffectiveConcurrency(m)}`)
                          : (isEnLocale ? 'Shared Pool' : '共享团队总池')
                      }}
                    </span>
                    <span
                      v-if="isPersonalFloorBoosting(m)"
                      class="rounded-full bg-violet-50 px-1.5 py-0.5 text-[10px] font-medium text-violet-700 dark:bg-violet-500/20 dark:text-violet-300"
                      :title="isEnLocale ? 'Personal concurrency is higher than team allocation' : '个人有效并发高于团队配额，已按较高值生效'"
                    >
                      {{ isEnLocale ? 'Personal Floor' : '按个人较高值' }}
                    </span>
                  </div>
                  <div class="mt-0.5 text-[11px] text-gray-500 dark:text-gray-400">
                    {{ isEnLocale ? 'Team' : '团队配额' }} {{ m.concurrency_limit > 0 ? m.concurrency_limit : (isEnLocale ? 'Pool' : '共享池') }}
                    · {{ isEnLocale ? 'Personal' : '个人' }} {{ m.personal_effective_concurrency || '—' }}
                  </div>
                  <div class="mt-0.5 text-[11px] text-gray-400">
                    RPM {{ m.rpm_limit || t('team.common.unlimited') }} · Keys {{ m.max_api_keys || t('team.common.unlimited') }}
                  </div>
                </template>
              </td>
              <td v-if="isManager" class="whitespace-nowrap px-5 py-3.5 text-right">
                <div v-if="canManageMember(m)" class="inline-flex items-center justify-end gap-1.5">
                  <button
                    type="button"
                    class="btn btn-secondary btn-xs"
                    :disabled="!writesEnabled"
                    @click="openPolicyModal(m)"
                  >
                    {{ t('team.members.editPolicy') }}
                  </button>
                  <button
                    v-if="m.status === 'active'"
                    type="button"
                    class="btn btn-xs border border-amber-300 bg-amber-50 text-amber-700 hover:bg-amber-100 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-300"
                    :disabled="!writesEnabled"
                    @click="confirmAction = { type: 'freeze', member: m }"
                  >
                    {{ t('team.members.freeze') }}
                  </button>
                  <button
                    v-if="m.status === 'suspended'"
                    type="button"
                    class="btn btn-secondary btn-xs"
                    :disabled="!writesEnabled"
                    @click="handleUnfreeze(m)"
                  >
                    {{ t('team.members.unfreeze') }}
                  </button>
                  <button
                    v-if="m.status !== 'removed'"
                    type="button"
                    class="btn btn-xs border border-red-300 bg-red-50 text-red-700 hover:bg-red-100 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300"
                    :disabled="!writesEnabled"
                    @click="confirmAction = { type: 'remove', member: m }"
                  >
                    {{ t('team.members.remove') }}
                  </button>
                </div>
                <span v-else class="text-xs text-gray-400">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Invitations Section (Managers only) -->
    <div v-if="isManager" class="rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
      <div class="flex items-center justify-between border-b border-gray-100 px-5 py-4 dark:border-dark-700">
        <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('team.members.invitationsTitle') }}</h3>
        <button type="button" class="btn btn-secondary btn-xs" @click="loadInvitations">
          {{ t('team.common.refresh') }}
        </button>
      </div>
      <div class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-100 text-sm dark:divide-dark-700">
          <thead class="bg-gray-50/70 text-left text-xs font-medium text-gray-500 dark:bg-dark-900/40 dark:text-gray-400">
            <tr>
              <th class="px-5 py-3">ID / 类型</th>
              <th class="px-4 py-3">{{ t('team.members.targetEmail') }}</th>
              <th class="px-4 py-3">{{ t('team.common.role') }}</th>
              <th class="px-4 py-3">{{ t('team.members.inviteWalletCol') }}</th>
              <th class="px-4 py-3">使用次数</th>
              <th class="px-4 py-3">{{ t('team.common.status') }}</th>
              <th class="px-4 py-3">过期时间</th>
              <th class="px-5 py-3 text-right">{{ t('team.common.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
            <tr v-if="invitations.length === 0">
              <td colspan="8" class="px-5 py-6 text-center text-xs text-gray-400">{{ t('team.common.noData') }}</td>
            </tr>
            <tr v-for="inv in invitations" :key="inv.id">
              <td class="px-5 py-3 text-xs">
                <span class="font-medium text-gray-900 dark:text-white">#{{ inv.id }}</span>
                <span class="ml-1.5 text-gray-500">{{ inv.invite_type === 'email' ? '邮箱直邀' : '邀请链接' }}</span>
              </td>
              <td class="px-4 py-3 text-xs text-gray-600 dark:text-gray-300">{{ inv.target_email || '—' }}</td>
              <td class="px-4 py-3 text-xs">{{ t(`team.roles.${inv.role}`) }}</td>
              <td class="px-4 py-3 text-xs">
                <span
                  v-if="inv.default_wallet_enabled === false"
                  class="inline-flex rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-600 dark:bg-dark-700 dark:text-gray-300"
                >
                  {{ t('team.members.inviteWalletTagDisabled') }}
                </span>
                <div v-else class="flex flex-wrap items-center gap-1.5">
                  <span class="inline-flex rounded-full bg-violet-50 px-2 py-0.5 text-[11px] font-medium text-violet-700 dark:bg-violet-500/15 dark:text-violet-300">
                    {{ t('team.members.inviteWalletTagEnabled') }}
                  </span>
                  <span class="text-[11px] tabular-nums text-gray-500 dark:text-gray-400">
                    {{ formatInviteWalletBudget(inv) }}
                  </span>
                </div>
              </td>
              <td class="px-4 py-3 text-xs tabular-nums">{{ inv.used_count }} / {{ inv.max_uses }}</td>
              <td class="px-4 py-3">
                <span class="inline-flex rounded-full px-2 py-0.5 text-xs font-medium" :class="statusBadgeClass(inv.status)">
                  {{ t(`team.status.${inv.status}`) }}
                </span>
              </td>
              <td class="px-4 py-3 text-xs text-gray-500 tabular-nums">{{ formatDateTime(inv.expires_at) }}</td>
              <td class="px-5 py-3 text-right">
                <button
                  v-if="inv.status === 'active'"
                  type="button"
                  class="btn btn-secondary btn-xs text-red-600 dark:text-red-400"
                  :disabled="!writesEnabled"
                  @click="handleRevokeInvitation(inv.id)"
                >
                  {{ t('team.members.revokeInvite') }}
                </button>
                <span v-else class="text-xs text-gray-400">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- Edit Member Policy Modal -->
    <BaseDialog :show="!!editingMember" :title="t('team.members.policyModalTitle')" width="wide" @close="editingMember = null">
      <form v-if="editingMember" id="member-policy-form" class="space-y-4" @submit.prevent="submitPolicy">
        <div class="rounded-lg bg-gray-50 px-3 py-2 text-xs text-gray-600 dark:bg-dark-900/60 dark:text-gray-300">
          {{ editingMember.username || `#${editingMember.user_id}` }} ({{ editingMember.email }})
        </div>
        <!-- Team Wallet Permission Switch -->
        <div
          class="rounded-xl border px-3.5 py-3 transition"
          :class="policyForm.wallet_enabled
            ? 'border-gray-200 bg-gray-50/60 dark:border-dark-600 dark:bg-dark-900/50'
            : 'border-amber-200/80 bg-amber-50/60 dark:border-amber-500/30 dark:bg-amber-950/20'"
        >
          <div class="flex items-center justify-between gap-3">
            <div class="min-w-0">
              <p class="text-xs font-semibold text-gray-900 dark:text-white">
                {{ t('team.members.walletEnabledLabel') }}
              </p>
              <p
                class="mt-0.5 text-[11px] leading-4"
                :class="policyForm.wallet_enabled ? 'text-gray-500 dark:text-gray-400' : 'text-amber-700 dark:text-amber-300'"
              >
                {{ policyForm.wallet_enabled ? t('team.members.walletEnabledHint') : t('team.members.walletDisabledHint') }}
              </p>
            </div>
            <button
              type="button"
              role="switch"
              data-test="member-policy-wallet-enabled-toggle"
              :aria-checked="policyForm.wallet_enabled"
              class="relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500/40"
              :class="policyForm.wallet_enabled ? 'bg-primary-600' : 'bg-gray-300 dark:bg-dark-600'"
              @click="policyForm.wallet_enabled = !policyForm.wallet_enabled"
            >
              <span
                class="pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out"
                :class="policyForm.wallet_enabled ? 'translate-x-4' : 'translate-x-0'"
              />
            </button>
          </div>
        </div>
        <div v-if="isOwner" class="grid gap-4 sm:grid-cols-2">
          <div>
            <label class="input-label">{{ t('team.common.role') }}</label>
            <select v-model="policyForm.role" class="input mt-1 w-full">
              <option value="member">{{ t('team.roles.member') }}</option>
              <option value="admin">{{ t('team.roles.admin') }}</option>
            </select>
          </div>
          <div>
            <label class="input-label">{{ t('team.members.maxKeys') }}</label>
            <input v-model.number="policyForm.max_api_keys" type="number" min="0" class="input mt-1 w-full" />
          </div>
        </div>
        <div class="grid gap-4 sm:grid-cols-3" :class="!policyForm.wallet_enabled ? 'opacity-55' : ''">
          <div>
            <label class="input-label">{{ t('team.common.dailyCap') }}</label>
            <input v-model.number="policyForm.daily_budget_cap" type="number" step="0.01" min="0" :disabled="!policyForm.wallet_enabled" class="input mt-1 w-full" />
          </div>
          <div>
            <label class="input-label">{{ t('team.common.monthlyCap') }}</label>
            <input v-model.number="policyForm.monthly_budget_cap" type="number" step="0.01" min="0" :disabled="!policyForm.wallet_enabled" class="input mt-1 w-full" />
          </div>
          <div>
            <label class="input-label">{{ t('team.members.alertThreshold') }}</label>
            <input v-model.number="policyForm.alert_threshold_pct" type="number" min="0" max="100" :disabled="!policyForm.wallet_enabled" class="input mt-1 w-full" />
          </div>
        </div>
        <div class="grid gap-4 sm:grid-cols-3">
          <div>
            <label class="input-label">
              {{ isEnLocale ? 'Team Concurrency Cap (0 = Shared Pool)' : '团队并发上限（0=共享总池）' }}
            </label>
            <input v-model.number="policyForm.concurrency_limit" type="number" min="0" class="input mt-1 w-full" />
          </div>
          <div>
            <label class="input-label">{{ isEnLocale ? 'RPM Limit (0 = Unlimited)' : 'RPM 上限（0=不限）' }}</label>
            <input v-model.number="policyForm.rpm_limit" type="number" min="0" class="input mt-1 w-full" />
          </div>
          <div v-if="!isOwner">
            <label class="input-label">{{ t('team.members.maxKeys') }}</label>
            <input v-model.number="policyForm.max_api_keys" type="number" min="0" class="input mt-1 w-full" />
          </div>
        </div>
        <div
          data-test="member-concurrency-preview"
          class="rounded-xl border border-violet-200/70 bg-violet-50/60 px-3.5 py-2.5 text-xs text-violet-900 dark:border-violet-500/25 dark:bg-violet-500/10 dark:text-violet-200"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="font-medium">
              {{ isEnLocale ? 'Effective Team Concurrency Preview' : '团队计费生效并发预览' }}：
              <strong class="tabular-nums">
                {{
                  previewEffectiveConcurrency > 0
                    ? previewEffectiveConcurrency
                    : (isEnLocale ? 'Shared Team Pool' : '共享团队总池')
                }}
              </strong>
            </span>
            <span class="text-[11px] opacity-85 tabular-nums">
              {{
                isEnLocale
                  ? `max(Allocation ${policyForm.concurrency_limit || 'Pool'}, Personal ${editingMember.personal_effective_concurrency || '—'}) · Team Pool ${teamEffectiveConcurrency || '∞'}`
                  : `max(团队配额 ${policyForm.concurrency_limit || '共享池'}, 个人有效并发 ${editingMember.personal_effective_concurrency || '—'}) · 总池 ${teamEffectiveConcurrency || '不限'}`
              }}
            </span>
          </div>
          <p class="mt-1 text-[11px] opacity-80">
            {{
              isEnLocale
                ? 'New members default to 5. Requests billed to the member’s personal wallet never consume team concurrency.'
                : '新成员默认分配 5 并发，可按需调高或设为 0 共享总池；成员使用个人钱包时，团队并发不参与计算。'
            }}
          </p>
        </div>
        <div v-if="availableGroups.length > 0">
          <label class="input-label">{{ t('team.members.allowedGroupsHint') }}</label>
          <div class="mt-2 flex flex-wrap gap-2">
            <label
              v-for="g in availableGroups"
              :key="g.id"
              class="inline-flex cursor-pointer items-center gap-1.5 rounded-lg border border-gray-200 px-2.5 py-1 text-xs dark:border-dark-600"
            >
              <input v-model="policyForm.allowed_group_ids" type="checkbox" :value="g.id" />
              <span>{{ g.name }}</span>
            </label>
          </div>
        </div>
        <div>
          <label class="input-label">{{ t('team.members.allowedModelsHint') }}</label>
          <textarea v-model="policyForm.allowed_models_text" rows="2" class="input mt-1 w-full font-mono text-xs" placeholder="claude-sonnet-4-5, gpt-5" />
        </div>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="editingMember = null">{{ t('team.common.cancel') }}</button>
          <button type="submit" form="member-policy-form" class="btn btn-primary" :disabled="submittingPolicy">
            {{ submittingPolicy ? t('team.common.saving') : t('team.common.save') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- Create Invitation Modal -->
    <BaseDialog :show="showInviteModal" :title="t('team.members.createInviteTitle')" width="normal" @close="showInviteModal = false">
      <form id="team-invite-form" class="space-y-4" @submit.prevent="submitInvitation">
        <!-- Invitation Mode Cards -->
        <div class="grid gap-2.5 sm:grid-cols-2">
          <button
            type="button"
            data-test="invite-mode-link"
            class="rounded-xl border p-3 text-left transition"
            :class="inviteForm.invite_type === 'link'
              ? 'border-primary-500 bg-primary-50/70 ring-1 ring-primary-500/30 dark:border-primary-400 dark:bg-primary-950/30'
              : 'border-gray-200 hover:border-gray-300 dark:border-dark-600 dark:hover:border-dark-500'"
            @click="inviteForm.invite_type = 'link'"
          >
            <p class="text-xs font-semibold text-gray-900 dark:text-white">{{ t('team.members.inviteModeLinkTitle') }}</p>
            <p class="mt-1 text-[11px] leading-4 text-gray-500 dark:text-gray-400">{{ t('team.members.inviteModeLinkDesc') }}</p>
          </button>
          <button
            type="button"
            data-test="invite-mode-email"
            class="rounded-xl border p-3 text-left transition"
            :class="inviteForm.invite_type === 'email'
              ? 'border-primary-500 bg-primary-50/70 ring-1 ring-primary-500/30 dark:border-primary-400 dark:bg-primary-950/30'
              : 'border-gray-200 hover:border-gray-300 dark:border-dark-600 dark:hover:border-dark-500'"
            @click="inviteForm.invite_type = 'email'"
          >
            <p class="text-xs font-semibold text-gray-900 dark:text-white">{{ t('team.members.inviteModeEmailTitle') }}</p>
            <p class="mt-1 text-[11px] leading-4 text-gray-500 dark:text-gray-400">{{ t('team.members.inviteModeEmailDesc') }}</p>
          </button>
        </div>

        <div v-if="inviteForm.invite_type === 'email'">
          <label class="input-label">{{ t('team.members.targetEmail') }}</label>
          <input v-model.trim="inviteForm.target_email" type="email" required class="input mt-1 w-full" placeholder="member@company.com" />
        </div>
        <div v-if="inviteForm.invite_type === 'email' && isOwner">
          <label class="input-label">{{ t('team.common.role') }}</label>
          <select v-model="inviteForm.role" class="input mt-1 w-full">
            <option value="member">{{ t('team.roles.member') }}</option>
            <option value="admin">{{ t('team.roles.admin') }}</option>
          </select>
        </div>

        <!-- Seat Limit Presets (Link Mode: default single-use = 1, optional group seats) -->
        <div v-if="inviteForm.invite_type === 'link'">
          <label class="input-label">{{ t('team.members.maxUsesLabel') }}</label>
          <div class="mt-1.5 flex flex-wrap gap-1.5">
            <button
              v-for="preset in MAX_USES_PRESETS"
              :key="preset"
              type="button"
              :data-test="`invite-uses-preset-${preset}`"
              class="rounded-lg border px-2.5 py-1.5 text-xs font-medium transition"
              :class="!customMaxUses && inviteForm.max_uses === preset
                ? 'border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-400 dark:bg-primary-950/50 dark:text-primary-300'
                : 'border-gray-200 text-gray-600 hover:bg-gray-50 dark:border-dark-600 dark:text-gray-300 dark:hover:bg-dark-700'"
              @click="selectMaxUsesPreset(preset)"
            >
              {{ preset === 1 ? t('team.members.maxUsesSingle') : t('team.members.maxUsesN', { count: preset }) }}
            </button>
            <button
              type="button"
              class="rounded-lg border px-2.5 py-1.5 text-xs font-medium transition"
              :class="customMaxUses
                ? 'border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-400 dark:bg-primary-950/50 dark:text-primary-300'
                : 'border-gray-200 text-gray-600 hover:bg-gray-50 dark:border-dark-600 dark:text-gray-300 dark:hover:bg-dark-700'"
              @click="customMaxUses = true"
            >
              {{ t('team.members.maxUsesCustom') }}
            </button>
          </div>
          <input
            v-if="customMaxUses"
            v-model.number="inviteForm.max_uses"
            type="number"
            min="1"
            max="100"
            class="input mt-2 w-full"
            :placeholder="t('team.members.maxUses')"
          />
          <p class="mt-1 text-[11px] leading-4 text-gray-400 dark:text-gray-500">
            {{ t('team.members.maxUsesHint') }}
          </p>
        </div>

        <!-- Expiration Presets -->
        <div>
          <label class="input-label">{{ t('team.members.expiresPresetLabel') }}</label>
          <div class="mt-1.5 flex flex-wrap gap-1.5">
            <button
              v-for="preset in EXPIRES_PRESETS"
              :key="preset.hours"
              type="button"
              :data-test="`invite-expires-preset-${preset.hours}`"
              class="rounded-lg border px-2.5 py-1.5 text-xs font-medium transition"
              :class="!customExpires && inviteForm.expires_in_hours === preset.hours
                ? 'border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-400 dark:bg-primary-950/50 dark:text-primary-300'
                : 'border-gray-200 text-gray-600 hover:bg-gray-50 dark:border-dark-600 dark:text-gray-300 dark:hover:bg-dark-700'"
              @click="selectExpiresPreset(preset.hours)"
            >
              {{ t(preset.labelKey) }}
            </button>
            <button
              type="button"
              class="rounded-lg border px-2.5 py-1.5 text-xs font-medium transition"
              :class="customExpires
                ? 'border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-400 dark:bg-primary-950/50 dark:text-primary-300'
                : 'border-gray-200 text-gray-600 hover:bg-gray-50 dark:border-dark-600 dark:text-gray-300 dark:hover:bg-dark-700'"
              @click="customExpires = true"
            >
              {{ t('team.members.maxUsesCustom') }}
            </button>
          </div>
          <input
            v-if="customExpires"
            v-model.number="inviteForm.expires_in_hours"
            type="number"
            min="1"
            max="720"
            class="input mt-2 w-full"
            :placeholder="t('team.members.expiresInHours')"
          />
        </div>

        <!-- Team Wallet Preset for Invited Members -->
        <div
          class="space-y-3 rounded-xl border px-3.5 py-3 transition"
          :class="inviteForm.default_wallet_enabled
            ? 'border-gray-200 bg-gray-50/50 dark:border-dark-600 dark:bg-dark-900/40'
            : 'border-amber-200/80 bg-amber-50/60 dark:border-amber-500/30 dark:bg-amber-950/20'"
        >
          <div class="flex items-center justify-between gap-3">
            <div class="min-w-0">
              <p class="text-xs font-semibold text-gray-900 dark:text-white">
                {{ t('team.members.inviteWalletEnabledLabel') }}
              </p>
              <p
                class="mt-0.5 text-[11px] leading-4"
                :class="inviteForm.default_wallet_enabled ? 'text-gray-500 dark:text-gray-400' : 'text-amber-700 dark:text-amber-300'"
              >
                {{ inviteForm.default_wallet_enabled ? t('team.members.inviteWalletEnabledHint') : t('team.members.inviteWalletDisabledHint') }}
              </p>
            </div>
            <button
              type="button"
              role="switch"
              data-test="invite-default-wallet-enabled-toggle"
              :aria-checked="inviteForm.default_wallet_enabled"
              class="relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500/40"
              :class="inviteForm.default_wallet_enabled ? 'bg-primary-600' : 'bg-gray-300 dark:bg-dark-600'"
              @click="inviteForm.default_wallet_enabled = !inviteForm.default_wallet_enabled"
            >
              <span
                class="pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out"
                :class="inviteForm.default_wallet_enabled ? 'translate-x-4' : 'translate-x-0'"
              />
            </button>
          </div>
          <div v-if="inviteForm.default_wallet_enabled" data-test="invite-default-budget-fields" class="grid gap-4 border-t border-gray-200/70 pt-3 dark:border-dark-600/80 sm:grid-cols-2">
            <div>
              <label class="input-label">{{ t('team.members.defaultDailyCap') }}</label>
              <input v-model.number="inviteForm.default_daily_cap" type="number" min="0" step="0.01" class="input mt-1 w-full" />
            </div>
            <div>
              <label class="input-label">{{ t('team.members.defaultMonthlyCap') }}</label>
              <input v-model.number="inviteForm.default_monthly_cap" type="number" min="0" step="0.01" class="input mt-1 w-full" />
            </div>
          </div>
        </div>

        <p class="rounded-lg bg-gray-50 px-3 py-2 text-[11px] leading-4 text-gray-500 dark:bg-dark-900/60 dark:text-gray-400">
          {{ t('team.members.noEmailSentNote') }}
        </p>
      </form>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="showInviteModal = false">{{ t('team.common.cancel') }}</button>
          <button type="submit" form="team-invite-form" class="btn btn-primary" :disabled="submittingInvite">
            {{ submittingInvite ? t('team.common.saving') : t('team.common.create') }}
          </button>
        </div>
      </template>
    </BaseDialog>

    <!-- One-time Created Invite Secret Modal -->
    <BaseDialog :show="!!createdInvite" :title="t('team.members.inviteCreatedTitle')" width="normal" @close="createdInvite = null">
      <div v-if="createdInvite" class="space-y-4">
        <div class="flex flex-wrap items-center gap-2">
          <span class="inline-flex rounded-full bg-primary-50 px-2.5 py-0.5 text-xs font-medium text-primary-700 dark:bg-primary-950/50 dark:text-primary-300">
            {{ createdInviteSummary }}
          </span>
          <span
            v-if="createdInvite.target_email"
            class="inline-flex rounded-full bg-gray-100 px-2.5 py-0.5 text-xs text-gray-600 dark:bg-dark-700 dark:text-gray-300"
          >
            {{ createdInvite.target_email }}
          </span>
        </div>
        <p class="text-xs leading-5 text-amber-700 dark:text-amber-300">{{ t('team.members.inviteCreatedHint') }}</p>
        <div class="rounded-lg border border-gray-200 bg-gray-50 p-3 font-mono text-xs break-all dark:border-dark-600 dark:bg-dark-900">
          {{ createdInviteUrl }}
        </div>
        <div class="flex flex-wrap gap-2">
          <button type="button" class="btn btn-primary btn-sm" @click="copyText(createdInviteMessage)">
            {{ t('team.members.copyInviteMessage') }}
          </button>
          <button type="button" class="btn btn-secondary btn-sm" @click="copyText(createdInviteUrl)">
            {{ t('team.members.copyInviteLink') }}
          </button>
          <button type="button" class="btn btn-secondary btn-sm" @click="copyText(createdInvite.token)">
            {{ t('team.members.copyTokenOnly') }}
          </button>
        </div>
      </div>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="createdInvite = null">{{ t('team.common.close') }}</button>
      </template>
    </BaseDialog>

    <!-- Confirm Freeze / Remove Dialog -->
    <BaseDialog :show="!!confirmAction" :title="confirmAction?.type === 'freeze' ? t('team.members.freeze') : t('team.members.remove')" width="normal" @close="confirmAction = null">
      <p v-if="confirmAction" class="text-sm text-gray-700 dark:text-gray-200">
        {{
          confirmAction.type === 'freeze'
            ? t('team.members.freezeConfirm', { name: confirmAction.member.username || confirmAction.member.email })
            : t('team.members.removeConfirm', { name: confirmAction.member.username || confirmAction.member.email })
        }}
      </p>
      <template #footer>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn btn-secondary" @click="confirmAction = null">{{ t('team.common.cancel') }}</button>
          <button
            type="button"
            class="btn bg-red-600 text-white hover:bg-red-700"
            :disabled="processingAction"
            @click="executeConfirmAction"
          >
            {{ t('team.common.confirm') }}
          </button>
        </div>
      </template>
    </BaseDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { teamAPI } from '@/api/team'
import { useAppStore } from '@/stores/app'
import type {
  Team,
  TeamAvailableGroup,
  TeamInvitation,
  TeamInvitationCreated,
  TeamMember,
  TeamMemberPatchRequest,
  TeamSubscriptionSeat,
  TeamSubscriptionView,
} from '@/types/team'
import BudgetProgressBar from './BudgetProgressBar.vue'
import {
  buildInviteShareMessage,
  buildInviteShareUrl,
  extractTeamErrorMessage,
  formatDateTime,
  formatDecimalCredit,
  isTeamManagerRole,
  isTeamOwnerRole,
  parseCsvTokens,
} from '../utils'

const MAX_USES_PRESETS = [1, 5, 10, 20] as const
const EXPIRES_PRESETS = [
  { hours: 24, labelKey: 'team.members.expires24h' },
  { hours: 72, labelKey: 'team.members.expires72h' },
  { hours: 168, labelKey: 'team.members.expires7d' },
  { hours: 720, labelKey: 'team.members.expires30d' },
] as const

const props = defineProps<{
  team: Team
  members: TeamMember[]
  currentUserId?: number
  availableGroups: TeamAvailableGroup[]
  subscription?: TeamSubscriptionView | null
  writesEnabled: boolean
  openInviteNonce?: number
}>()

const emit = defineEmits<{
  (event: 'refresh'): void
  (event: 'manage-seats'): void
}>()

const { t, locale } = useI18n()
const isEnLocale = computed(() => String(locale?.value || '').toLowerCase().startsWith('en'))
const appStore = useAppStore()

const isManager = computed(() => isTeamManagerRole(props.team.role))
const isOwner = computed(() => isTeamOwnerRole(props.team.role))

const ROLE_DISPLAY_ORDER: Record<string, number> = { owner: 0, admin: 1, member: 2 }
const sortedMembers = computed(() =>
  [...props.members].sort((a, b) => {
    const rankDiff = (ROLE_DISPLAY_ORDER[a.role] ?? 9) - (ROLE_DISPLAY_ORDER[b.role] ?? 9)
    if (rankDiff !== 0) return rankDiff
    return a.user_id - b.user_id
  })
)

function isPeerRedacted(m: TeamMember): boolean {
  if (isManager.value) return false
  if (m.details_redacted === true) return true
  return Boolean(props.currentUserId && m.user_id !== props.currentUserId)
}
const teamEffectiveConcurrency = computed(() => props.team.effective_concurrency ?? props.team.concurrency ?? 0)
const canCreateInvite = computed(() => isManager.value && props.writesEnabled && props.team.status === 'active')
const isSeatMode = computed(
  () => (props.subscription?.billing_mode || props.team.billing_mode) === 'seat_subscription'
)
const subCurrency = computed(
  () => props.subscription?.currency || props.team.subscription_summary?.currency || 'USD'
)
const seatByUserId = computed(() => {
  const map = new Map<number, TeamSubscriptionSeat>()
  for (const s of props.subscription?.seats || []) {
    if (s.assigned_user_id != null) {
      map.set(s.assigned_user_id, s)
    }
  }
  return map
})

function memberSeat(m: TeamMember): TeamSubscriptionSeat | null {
  return m.seat || seatByUserId.value.get(m.user_id) || null
}

function memberAvatarLetter(m: TeamMember): string {
  const src = (m.username || m.email || String(m.user_id)).trim()
  return src ? src.charAt(0).toUpperCase() : '#'
}

function memberEffectiveConcurrency(m: TeamMember): number {
  if (typeof m.effective_team_concurrency === 'number') return m.effective_team_concurrency
  if (m.concurrency_limit <= 0) return 0
  return Math.max(m.concurrency_limit, m.personal_effective_concurrency || 0)
}

function isPersonalFloorBoosting(m: TeamMember): boolean {
  return m.concurrency_limit > 0 && (m.personal_effective_concurrency || 0) > m.concurrency_limit
}

const invitations = ref<TeamInvitation[]>([])
const editingMember = ref<TeamMember | null>(null)
const submittingPolicy = ref(false)
const showInviteModal = ref(false)
const submittingInvite = ref(false)
const createdInvite = ref<TeamInvitationCreated | null>(null)
const customMaxUses = ref(false)
const customExpires = ref(false)
const confirmAction = ref<{ type: 'freeze' | 'remove'; member: TeamMember } | null>(null)
const processingAction = ref(false)

const policyForm = reactive({
  role: 'member' as 'admin' | 'member',
  wallet_enabled: true,
  daily_budget_cap: 0,
  monthly_budget_cap: 0,
  alert_threshold_pct: 80,
  concurrency_limit: 0,
  rpm_limit: 0,
  max_api_keys: 10,
  allowed_group_ids: [] as number[],
  allowed_models_text: '',
})

const previewEffectiveConcurrency = computed(() => {
  const allocated = Number(policyForm.concurrency_limit) || 0
  if (allocated <= 0) return 0
  const personal = editingMember.value?.personal_effective_concurrency || 0
  return Math.max(allocated, personal)
})

const inviteForm = reactive({
  invite_type: 'link' as 'email' | 'link',
  target_email: '',
  role: 'member' as 'admin' | 'member',
  max_uses: 1,
  expires_in_hours: 24,
  default_wallet_enabled: true,
  default_daily_cap: 0,
  default_monthly_cap: 0,
})

const createdInviteUrl = computed(() => (createdInvite.value?.token ? buildInviteShareUrl(createdInvite.value.token) : ''))
const createdInviteSummary = computed(() => {
  if (!createdInvite.value) return ''
  const usesText =
    createdInvite.value.invite_type === 'email' || createdInvite.value.max_uses <= 1
      ? t('team.members.inviteSingleUseTag')
      : t('team.members.inviteMultiUseTag', { count: createdInvite.value.max_uses })
  return t('team.members.inviteSummaryMeta', {
    uses: usesText,
    time: formatDateTime(createdInvite.value.expires_at),
  })
})
const createdInviteMessage = computed(() => {
  if (!createdInvite.value) return ''
  return buildInviteShareMessage({
    teamName: props.team.name,
    url: createdInviteUrl.value,
    expiresAt: createdInvite.value.expires_at,
    maxUses: createdInvite.value.max_uses,
    targetEmail: createdInvite.value.target_email || undefined,
    locale: locale.value,
  })
})

function selectMaxUsesPreset(preset: number) {
  customMaxUses.value = false
  inviteForm.max_uses = preset
}

function selectExpiresPreset(hours: number) {
  customExpires.value = false
  inviteForm.expires_in_hours = hours
}

function canManageMember(m: TeamMember): boolean {
  if (m.role === 'owner') return false
  if (isOwner.value) return true
  if (props.team.role === 'admin') return m.role === 'member'
  return false
}

function roleBadgeClass(role: string): string {
  if (role === 'owner') return 'bg-purple-50 text-purple-700 dark:bg-purple-950/40 dark:text-purple-300'
  if (role === 'admin') return 'bg-blue-50 text-blue-700 dark:bg-blue-950/40 dark:text-blue-300'
  return 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
}

function statusBadgeClass(status: string): string {
  if (status === 'active') return 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300'
  if (status === 'suspended') return 'bg-amber-50 text-amber-700 dark:bg-amber-950/40 dark:text-amber-300'
  return 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'
}

async function loadInvitations() {
  if (!isManager.value) return
  try {
    invitations.value = await teamAPI.listInvitations(props.team.id, { limit: 100 })
  } catch {
    invitations.value = []
  }
}

function formatInviteWalletBudget(inv: TeamInvitation): string {
  const daily = Number(inv.default_daily_cap) || 0
  const monthly = Number(inv.default_monthly_cap) || 0
  if (daily <= 0 && monthly <= 0) {
    return t('team.members.inviteWalletUnlimited')
  }
  const parts: string[] = []
  if (daily > 0) parts.push(`${t('team.common.daily')} $${daily}`)
  if (monthly > 0) parts.push(`${t('team.common.monthly')} $${monthly}`)
  return parts.join(' / ')
}

function openPolicyModal(m: TeamMember) {
  editingMember.value = m
  policyForm.role = m.role === 'admin' ? 'admin' : 'member'
  policyForm.wallet_enabled = m.wallet_enabled !== false
  policyForm.daily_budget_cap = m.daily_budget_cap
  policyForm.monthly_budget_cap = m.monthly_budget_cap
  policyForm.alert_threshold_pct = m.alert_threshold_pct
  policyForm.concurrency_limit = m.concurrency_limit
  policyForm.rpm_limit = m.rpm_limit
  policyForm.max_api_keys = m.max_api_keys
  policyForm.allowed_group_ids = [...(m.allowed_group_ids || [])]
  policyForm.allowed_models_text = (m.allowed_models || []).join(', ')
}

async function submitPolicy() {
  if (!editingMember.value) return
  submittingPolicy.value = true
  try {
    const payload: TeamMemberPatchRequest = {
      wallet_enabled: Boolean(policyForm.wallet_enabled),
      daily_budget_cap: Number(policyForm.daily_budget_cap) || 0,
      monthly_budget_cap: Number(policyForm.monthly_budget_cap) || 0,
      alert_threshold_pct: Number(policyForm.alert_threshold_pct) || 0,
      concurrency_limit: Number(policyForm.concurrency_limit) || 0,
      rpm_limit: Number(policyForm.rpm_limit) || 0,
      max_api_keys: Number(policyForm.max_api_keys) || 0,
      allowed_group_ids: [...policyForm.allowed_group_ids],
      allowed_models: parseCsvTokens(policyForm.allowed_models_text),
    }
    if (isOwner.value) {
      payload.role = policyForm.role
    }
    await teamAPI.updateMember(props.team.id, editingMember.value.user_id, payload)
    appStore.showSuccess(t('team.common.save'))
    editingMember.value = null
    emit('refresh')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingPolicy.value = false
  }
}

async function handleUnfreeze(m: TeamMember) {
  try {
    await teamAPI.unfreezeMember(props.team.id, m.user_id)
    appStore.showSuccess(t('team.members.unfrozenSuccess'))
    emit('refresh')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  }
}

async function executeConfirmAction() {
  if (!confirmAction.value) return
  processingAction.value = true
  try {
    if (confirmAction.value.type === 'freeze') {
      await teamAPI.freezeMember(props.team.id, confirmAction.value.member.user_id)
      appStore.showSuccess(t('team.members.frozenSuccess'))
    } else {
      await teamAPI.removeMember(props.team.id, confirmAction.value.member.user_id)
      appStore.showSuccess(t('team.members.removedSuccess'))
    }
    confirmAction.value = null
    emit('refresh')
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    processingAction.value = false
  }
}

function openInviteModal() {
  if (!canCreateInvite.value) return
  inviteForm.invite_type = 'link'
  inviteForm.target_email = ''
  inviteForm.role = 'member'
  inviteForm.max_uses = 1
  inviteForm.expires_in_hours = 24
  inviteForm.default_wallet_enabled = true
  inviteForm.default_daily_cap = 0
  inviteForm.default_monthly_cap = 0
  customMaxUses.value = false
  customExpires.value = false
  showInviteModal.value = true
}

async function submitInvitation() {
  submittingInvite.value = true
  try {
    const isLink = inviteForm.invite_type === 'link'
    const allowWallet = Boolean(inviteForm.default_wallet_enabled)
    const created = await teamAPI.createInvitation(props.team.id, {
      invite_type: inviteForm.invite_type,
      target_email: isLink ? undefined : inviteForm.target_email,
      role: isLink ? 'member' : isOwner.value ? inviteForm.role : 'member',
      max_uses: isLink ? Math.max(1, Math.min(100, Number(inviteForm.max_uses) || 1)) : 1,
      expires_in_hours: Math.max(1, Math.min(720, Number(inviteForm.expires_in_hours) || 24)),
      default_wallet_enabled: allowWallet,
      default_daily_cap: allowWallet ? (Number(inviteForm.default_daily_cap) || 0) : 0,
      default_monthly_cap: allowWallet ? (Number(inviteForm.default_monthly_cap) || 0) : 0,
    })
    showInviteModal.value = false
    createdInvite.value = created
    await loadInvitations()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  } finally {
    submittingInvite.value = false
  }
}

async function handleRevokeInvitation(invitationId: number) {
  try {
    await teamAPI.revokeInvitation(props.team.id, invitationId)
    appStore.showSuccess(t('team.members.revokedInvite'))
    await loadInvitations()
  } catch (err) {
    appStore.showError(extractTeamErrorMessage(err))
  }
}

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    appStore.showSuccess(t('team.common.copied'))
  } catch {
    appStore.showError('复制失败，请手动复制')
  }
}

watch(
  () => [props.team.id, props.team.role],
  () => {
    void loadInvitations()
  },
  { immediate: true }
)

watch(
  () => props.openInviteNonce,
  (next) => {
    if (next && next > 0) {
      openInviteModal()
    }
  },
  { immediate: true }
)
</script>

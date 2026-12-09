<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <div class="flex flex-wrap items-start justify-between gap-3">
          <AccountTableFilters
            class="flex-1"
            v-model:search-query="searchQuery"
            v-model:filters="filters"
            :groups="groups"
          />
          <div class="flex items-center gap-2 text-xs sm:pt-2">
            <span class="badge badge-primary">{{ t('admin.accounts.mock.sampleData') }}</span>
            <p class="text-gray-500 dark:text-gray-400" role="status">
              {{ t('admin.accounts.mock.resultCount', { count: filteredAccounts.length }) }}
            </p>
          </div>
        </div>
      </template>

      <template #table>
        <DataTable
          class="mock-account-table"
          :columns="columns"
          :data="filteredAccounts"
          row-key="id"
          column-width-storage-key="admin-platform-sample-widths-v1"
          :sticky-first-column="false"
          :cell-tooltip="false"
        >
          <template #cell-name="{ row }">
            <div class="flex flex-col gap-1 whitespace-nowrap text-xs text-gray-500 dark:text-gray-400">
              <span class="text-sm font-medium text-gray-900 dark:text-white">{{ row.name }}</span>
              <span>{{ t('admin.accounts.mock.poolAge', { days: daysInPool(row.created_at) }) }}</span>
            </div>
          </template>
          <template #cell-platform="{ row }">
            <div class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
              <PlatformIcon :platform="row.platform" :class="platformIconClass(row.platform)" size="xs" aria-hidden="true" />
              <span>{{ platformLabel(row.platform) }}</span>
            </div>
          </template>
          <template #cell-type="{ row }">
            <span class="badge badge-primary">{{ t(row.type === 'oauth' ? 'admin.accounts.oauthType' : 'admin.accounts.apiKey') }}</span>
          </template>
          <template #cell-current_concurrency="{ row }">
            <AccountCapacityCell :account="row" />
          </template>
          <template #cell-status="{ row }">
            <AccountStatusIndicator :account="row" class="mock-account-status" />
          </template>
          <template #cell-schedulable="{ row }">
            <button
              type="button"
              role="switch"
              :aria-checked="row.schedulable"
              :aria-label="`#${row.id} ${t('admin.accounts.schedulable')}`"
              :title="t(row.schedulable ? 'admin.accounts.schedulableEnabled' : 'admin.accounts.schedulableDisabled')"
              class="relative inline-flex h-5 w-9 rounded-full border-2 border-transparent transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-500"
              :class="row.schedulable ? 'bg-teal-500' : 'bg-gray-300 dark:bg-gray-600'"
              @click="row.schedulable = !row.schedulable"
            >
              <span class="h-4 w-4 rounded-full bg-white shadow-sm transition-transform" :class="row.schedulable ? 'translate-x-4' : 'translate-x-0'" />
            </button>
          </template>
          <template #cell-groups="{ row }">
            <GroupBadge
              v-for="group in groups.filter(group => row.group_ids?.includes(group.id))"
              :key="group.id"
              :name="group.name"
              :platform="group.platform"
              :show-rate="false"
            />
          </template>
          <template #cell-usage="{ row }">
            <div class="flex flex-col gap-1 py-2 leading-tight">
              <UsageProgressBar
                v-for="window in usageWindows(row.id)"
                :key="window.label"
                :label="window.label"
                :color="window.color"
                :utilization="window.utilization"
                :resets-at="window.resets_at"
                :window-stats="window.window_stats"
              />
              <p v-if="!usageWindows(row.id).length" class="flex flex-wrap items-center gap-1 text-[10px] text-gray-500 dark:text-gray-400">
                <span>{{ t('admin.accounts.mock.dailyUsage') }}</span>
                <span>{{ formatDailyUsage(row.id) }}</span>
              </p>
              <div v-if="row.platform === 'anthropic'" class="space-y-0.5 pt-1 text-[10px] text-gray-500 dark:text-gray-400">
                <p>{{ t('admin.accounts.mock.coupon') }}</p>
                <p>{{ t('admin.accounts.mock.sessionReset') }}</p>
              </div>
              <p class="text-[10px] text-gray-500 dark:text-gray-400">{{ t('admin.accounts.mock.checkedAt', { time: formatDateTimeToMinute(usageById[row.id]?.updated_at) }) }}</p>
            </div>
          </template>
          <template #cell-last_used_at="{ row }">
            <time :datetime="row.last_used_at" :title="formatDateTimeToMinute(row.last_used_at)" class="whitespace-nowrap text-xs text-gray-500 dark:text-gray-400">
              {{ formatRelativeTime(row.last_used_at) }}
            </time>
          </template>
          <template #cell-actions="{ row }">
            <button type="button" class="rounded px-2 py-1 text-xs font-medium text-primary-600 hover:bg-primary-50 dark:text-primary-400 dark:hover:bg-primary-900/30" @click="selectedAccount = row">
              {{ t('admin.accounts.mock.details') }}
            </button>
          </template>
        </DataTable>
      </template>
    </TablePageLayout>

    <BaseDialog v-if="selectedAccount" :show="true" :title="t('admin.accounts.mock.accountDetails', { id: selectedAccount.id })" width="narrow" @close="selectedAccount = null">
      <div class="space-y-3 text-sm text-gray-600 dark:text-gray-300">
        <PlatformTypeBadge :platform="selectedAccount.platform" :type="selectedAccount.type" />
        <AccountStatusIndicator :account="selectedAccount" />
        <UsageProgressBar
          v-for="window in usageWindows(selectedAccount.id)"
          :key="window.label"
          :label="window.label"
          :color="window.color"
          :utilization="window.utilization"
          :resets-at="window.resets_at"
          :window-stats="window.window_stats"
        />
        <p v-if="!usageWindows(selectedAccount.id).length">
          {{ t('admin.accounts.mock.dailyUsage') }} · {{ formatDailyUsage(selectedAccount.id) }}
        </p>
      </div>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AccountCapacityCell from '@/components/account/AccountCapacityCell.vue'
import AccountStatusIndicator from '@/components/account/AccountStatusIndicator.vue'
import UsageProgressBar from '@/components/account/UsageProgressBar.vue'
import AccountTableFilters from '@/components/admin/account/AccountTableFilters.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import DataTable from '@/components/common/DataTable.vue'
import GroupBadge from '@/components/common/GroupBadge.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import PlatformTypeBadge from '@/components/common/PlatformTypeBadge.vue'
import type { Column } from '@/components/common/types'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import type { Account } from '@/types'
import { accountMatchesFilters, type AccountTableQueryFilters } from '@/utils/accountTableFilters'
import { formatCompactNumber, formatDateTimeToMinute, formatRelativeTime } from '@/utils/format'
import { createMockAccountPool } from '@/utils/mockAccounts'
import { platformIconClass, platformLabel } from '@/utils/platformColors'

const { t } = useI18n()
const previewNow = Date.now()
const { accounts: initialAccounts, groups, usageById, dailyStatsById } = createMockAccountPool(previewNow)
const accounts = ref(initialAccounts)
const searchQuery = ref('')
const filters = ref<AccountTableQueryFilters>({ platform: '', status: '', group: '', type: '', privacy_mode: '' })
const selectedAccount = ref<Account | null>(null)
const filteredAccounts = computed(() => accounts.value.filter(account =>
  accountMatchesFilters(account, { ...filters.value, search: searchQuery.value })
))

const daysInPool = (createdAt: string) => Math.floor((previewNow - Date.parse(createdAt)) / 86_400_000)
const windowsById = new Map(initialAccounts.map(({ id }) => {
  const usage = usageById[id]
  return [id, [
    ...(usage?.five_hour ? [{ ...usage.five_hour, label: '5h', color: 'indigo' as const }] : []),
    ...(usage?.seven_day ? [{ ...usage.seven_day, label: '7d', color: 'emerald' as const }] : []),
    ...(usage?.thirty_day ? [{ ...usage.thirty_day, label: '30d', color: 'indigo' as const }] : []),
    ...(usage?.gemini_pro_daily ? [{ ...usage.gemini_pro_daily, label: 'Pro', color: 'indigo' as const }] : []),
    ...(usage?.gemini_flash_daily ? [{ ...usage.gemini_flash_daily, label: 'Flash', color: 'emerald' as const }] : [])
  ]] as const
}))
const usageWindows = (id: number) => windowsById.get(id) ?? []
const formatDailyUsage = (id: number) => {
  const stats = dailyStatsById[id]
  return stats ? `${formatCompactNumber(stats.requests)} req · ${formatCompactNumber(stats.tokens)} tokens` : '—'
}

const columns = computed<Column[]>(() => [
  { key: 'name', label: t('admin.accounts.columns.name'), sortable: true, width: 124 },
  { key: 'platform', label: t('admin.accounts.columns.platform'), width: 110 },
  { key: 'type', label: t('admin.accounts.columns.type'), width: 74 },
  { key: 'current_concurrency', label: t('admin.accounts.columns.capacity'), width: 92 },
  { key: 'status', label: t('admin.accounts.columns.status'), width: 128 },
  { key: 'schedulable', label: t('admin.accounts.columns.schedulable'), sortable: true, width: 85 },
  { key: 'groups', label: t('admin.accounts.columns.groups'), width: 220 },
  { key: 'usage', label: t('admin.accounts.columns.usageWindows'), width: 184 },
  { key: 'last_used_at', label: t('admin.accounts.columns.lastUsed'), sortable: true, width: 116 },
  { key: 'actions', label: t('admin.accounts.columns.actions'), width: 83 }
])
</script>

<style scoped>
/* 仅收紧示例号池的列内边距，给账号类型、分组徽标和用量窗口留足空间。 */
.mock-account-table :deep(.sticky-header-cell),
.mock-account-table :deep(.datatable-cell) {
  padding-inline: 12px;
}

.mock-account-status {
  flex-direction: column;
  align-items: flex-start;
  gap: 0.25rem;
}
</style>

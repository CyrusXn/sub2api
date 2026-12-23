<template>
  <AppLayout>
    <main class="mx-auto w-full max-w-[1480px] space-y-6 px-4 py-5 sm:px-6">
      <header class="flex flex-col gap-3 border-b border-gray-200 pb-4 dark:border-dark-700 sm:flex-row sm:items-end sm:justify-between">
        <!-- 页面标题已由 AppLayout 外层统一展示，这里只保留余额中心快捷入口。 -->
        <RouterLink to="/admin/accounts" class="btn btn-secondary self-start sm:self-auto">
          <Icon name="server" size="sm" />{{ t('admin.balanceCenter.accountCenter') }}
        </RouterLink>
      </header>

      <GeminiInteractionReview />

      <section v-if="settingsReady" class="flex flex-col gap-3 border-y border-gray-200 bg-gray-50 px-3 py-3 dark:border-dark-700 dark:bg-dark-800 sm:flex-row sm:items-end sm:justify-between">
        <div class="flex items-center gap-3">
          <Icon name="bell" size="sm" class="text-gray-500 dark:text-gray-400" />
          <div>
            <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.balanceCenter.alertSettings') }}</h2>
            <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.balanceCenter.alertThresholdRule') }}</span>
          </div>
        </div>
        <div class="flex flex-wrap items-end gap-4">
          <label class="flex h-10 items-center gap-2 text-sm font-medium text-gray-700 dark:text-gray-200">
            <Toggle v-model="alertSettings.email_enabled" data-test="balance-email-enabled" />
            <span>{{ t('admin.balanceCenter.emailAlert') }}</span>
          </label>
          <label class="w-36">
            <span class="mb-1 block text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.balanceCenter.lowBalanceThreshold') }}</span>
            <input v-model.number="alertSettings.low_balance_threshold" data-test="low-balance-threshold" type="number" min="0" step="0.01" inputmode="decimal" class="input h-10 w-full" />
          </label>
          <label class="w-56 max-w-full">
            <span class="mb-1 block text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.balanceCenter.emailRecipient') }}</span>
            <input v-model.trim="alertSettings.email_recipient" data-test="balance-email-recipient" type="email" class="input h-10 w-full" :placeholder="t('admin.balanceCenter.emailRecipientFallback')" />
          </label>
          <button type="button" data-test="save-alert-settings" class="btn btn-primary h-10" :disabled="settingsSaving" @click="saveAlertSettings">
            <Icon name="check" size="sm" />{{ t('common.save') }}
          </button>
        </div>
      </section>

      <!-- 现金校正和订阅资产独立维护，原充值录入流程保持不变。 -->
      <BalanceCenterAssets />

      <nav class="border-b border-gray-200 dark:border-dark-700" role="tablist" :aria-label="t('admin.balanceCenter.title')">
        <div class="flex gap-6">
          <button
            type="button"
            role="tab"
            data-test="tab-add-recharge"
            class="border-b-2 px-1 pb-3 text-sm font-semibold transition-colors"
            :class="activeTab === 'add' ? activeTabClass : inactiveTabClass"
            :aria-selected="activeTab === 'add'"
            @click="switchTab('add')"
          >
            {{ t('admin.balanceCenter.addRecharge') }}
          </button>
          <button
            type="button"
            role="tab"
            data-test="tab-recharge-records"
            class="border-b-2 px-1 pb-3 text-sm font-semibold transition-colors"
            :class="activeTab === 'records' ? activeTabClass : inactiveTabClass"
            :aria-selected="activeTab === 'records'"
            @click="switchTab('records')"
          >
            {{ t('admin.balanceCenter.recordsTitle') }}
          </button>
        </div>
      </nav>

      <section v-if="activeTab === 'add'" class="space-y-3" aria-labelledby="recharge-entry-title">
        <div class="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
          <div>
            <h2 id="recharge-entry-title" class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.balanceCenter.addRecharge') }}</h2>
            <p v-if="rechargeSuggestion" data-test="recharge-suggestion" class="mt-1 max-w-2xl text-xs text-amber-700 dark:text-amber-300">
              {{ t(rechargeSuggestion.zquant ? 'admin.balanceCenter.reminder.zquantSuggestion' : 'admin.balanceCenter.reminder.suggestion', rechargeSuggestion) }}
            </p>
          </div>
          <form class="flex items-end gap-2" @submit.prevent="createSite">
            <input v-model="newSiteName" class="input h-10 w-32" :placeholder="t('admin.balanceCenter.siteName')" />
            <input v-model="newSiteURL" class="input h-10 w-56" placeholder="https://example.com" />
            <button type="submit" class="btn btn-secondary h-10" :title="t('admin.balanceCenter.addSite')"><Icon name="plus" size="sm" /></button>
          </form>
          <div class="flex w-full items-end gap-2 sm:w-auto">
            <label class="min-w-0 flex-1 sm:w-64 sm:flex-none">
              <span class="mb-1 block text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.balanceCenter.rechargeAt') }}</span>
              <input v-model="rechargeTime" data-test="recharge-time" type="datetime-local" step="1" class="input w-full" />
            </label>
            <button type="button" data-test="recharge-time-now" class="btn btn-secondary h-10 shrink-0" @click="resetRechargeTime">
              {{ t('admin.balanceCenter.backToNow') }}
            </button>
          </div>
        </div>

        <div class="overflow-hidden border-y border-gray-200 dark:border-dark-700">
          <div class="hidden grid-cols-[minmax(160px,1fr)_minmax(180px,1.4fr)_minmax(170px,0.8fr)] gap-4 bg-gray-50 px-3 py-2 text-xs font-medium text-gray-500 dark:bg-dark-800 dark:text-gray-400 sm:grid">
            <span>{{ t('admin.balanceCenter.siteName') }}</span>
            <span>{{ t('admin.balanceCenter.domain') }}</span>
            <span>{{ t('admin.balanceCenter.amount') }}</span>
          </div>
          <div data-test="recharge-list-scroll" class="max-h-[58vh] overflow-y-auto">
            <div
              v-for="site in sortedSites"
              :key="site.id"
              data-test="site-recharge-row"
              class="grid gap-2 border-t border-gray-100 px-3 py-3 first:border-t-0 odd:bg-gray-50 even:bg-white dark:border-dark-700 dark:odd:bg-dark-800 dark:even:bg-dark-900 sm:grid-cols-[minmax(160px,1fr)_minmax(180px,1.4fr)_minmax(170px,0.8fr)] sm:items-center sm:gap-4"
            >
              <div class="min-w-0">
                <span class="font-medium text-gray-900 dark:text-gray-100">{{ site.display_name || site.name }}</span>
                <button type="button" class="btn btn-ghost ml-1 h-7 w-7 p-0" :title="t('admin.balanceCenter.renameSite')" @click="renameSite(site)"><Icon name="edit" size="sm" /></button>
                <span class="ml-2 text-xs text-gray-400 sm:hidden">{{ site.normalized_domain }}</span>
              </div>
              <span class="hidden truncate text-sm text-gray-500 dark:text-gray-400 sm:block">{{ site.normalized_domain }}</span>
              <div class="flex items-center gap-2">
                <input
                  v-model="amounts[site.id]"
                  :ref="el => setRechargeInput(site.id, el)"
                  :data-test="`recharge-amount-${site.id}`"
                  type="text"
                  inputmode="decimal"
                  class="input min-w-0 flex-1"
                  :placeholder="t('admin.balanceCenter.amountPlaceholder')"
                  @keyup.enter="addRecharge(site)"
                  @input="autoFilledAmounts.delete(site.id)"
                />
                <button type="button" class="btn btn-primary h-10 w-10 shrink-0 p-0" :title="t('admin.balanceCenter.addRecharge')" :disabled="busySiteID === site.id" @click="addRecharge(site)">
                  <Icon name="plus" size="sm" />
                </button>
              </div>
            </div>
            <div v-if="!sitesLoading && sortedSites.length === 0" class="px-3 py-10 text-center text-sm text-gray-500 dark:text-gray-400">
              {{ t('admin.balanceCenter.noSites') }}
            </div>
          </div>
        </div>
      </section>

      <section v-else class="space-y-4" aria-labelledby="recharge-records-title">
        <div class="flex flex-col gap-3 border-b border-gray-200 pb-3 dark:border-dark-700 lg:flex-row lg:items-end lg:justify-between">
          <div class="flex items-end gap-5">
            <div>
              <span class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.balanceCenter.totalAmount') }}</span>
              <div data-test="total-amount" class="mt-1 text-2xl font-semibold text-gray-900 dark:text-white">¥{{ money(summary.total_amount) }}</div>
            </div>
            <div class="pb-1 text-sm text-gray-500 dark:text-gray-400">{{ summary.total }} {{ t('admin.balanceCenter.records') }}</div>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <span class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.balanceCenter.timeRange') }}:</span>
            <DateRangePicker
              class="lg:[&_.date-picker-dropdown]:left-auto lg:[&_.date-picker-dropdown]:right-0"
              :start-date="startDate"
              :end-date="endDate"
              :show-time="true"
              @change="applyRange"
            />
            <button data-test="range-all" type="button" class="btn btn-secondary" :aria-pressed="!startDate" @click="showAllRecords">
              {{ t('admin.balanceCenter.ranges.all') }}
            </button>
          </div>
        </div>

        <div class="flex items-center justify-between gap-3">
          <h2 id="recharge-records-title" class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.balanceCenter.recordsTitle') }}</h2>
          <div class="inline-flex h-9 overflow-hidden rounded border border-gray-300 dark:border-dark-600" role="group" :aria-label="t('admin.balanceCenter.dimension')">
            <button data-test="dimension-time" type="button" class="px-3 text-sm" :class="dimension === 'time' ? selectedButtonClass : normalButtonClass" @click="dimension = 'time'">
              <Icon name="clock" size="sm" class="mr-1 inline-block" />{{ t('admin.balanceCenter.byTime') }}
            </button>
            <button data-test="dimension-site" type="button" class="px-3 text-sm" :class="dimension === 'site' ? selectedButtonClass : normalButtonClass" @click="dimension = 'site'">
              <Icon name="server" size="sm" class="mr-1 inline-block" />{{ t('admin.balanceCenter.bySite') }}
            </button>
          </div>
        </div>

        <div v-if="dimension === 'time'" class="overflow-x-auto border-y border-gray-200 dark:border-dark-700">
          <table class="w-full min-w-[680px] text-sm">
            <thead class="bg-gray-50 text-left text-xs font-medium text-gray-500 dark:bg-dark-800 dark:text-gray-400">
              <tr><th class="px-3 py-2">{{ t('admin.balanceCenter.rechargeAt') }}</th><th class="px-3 py-2">{{ t('admin.balanceCenter.siteName') }}</th><th class="px-3 py-2 text-right">{{ t('admin.balanceCenter.amount') }}</th><th class="w-14 px-3 py-2"></th></tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
              <tr v-for="item in summary.items" :key="item.id" class="text-gray-700 odd:bg-gray-50 even:bg-white dark:text-gray-200 dark:odd:bg-dark-800 dark:even:bg-dark-900">
                <td class="whitespace-nowrap px-3 py-3">{{ rechargeDate(item) }}</td>
                <td class="px-3 py-3">{{ rechargeSiteName(item) }}</td>
                <td class="px-3 py-3 text-right font-medium">¥{{ money(item.amount) }}</td>
                <td class="px-3 py-2 text-right"><button type="button" class="btn btn-ghost h-8 w-8 p-0 text-red-600" :data-test="`delete-recharge-${item.id}`" :title="t('admin.balanceCenter.delete')" @click="removeRecharge(item)"><Icon name="trash" size="sm" /></button></td>
              </tr>
              <tr v-if="!recordsLoading && summary.items.length === 0"><td colspan="4" class="px-3 py-10 text-center text-gray-500 dark:text-gray-400">{{ t('admin.balanceCenter.noRecords') }}</td></tr>
            </tbody>
          </table>
          <Pagination v-if="summary.total > summary.page_size" :page="summary.page" :page-size="summary.page_size" :total="summary.total" @update:page="changePage" @update:page-size="changePageSize" />
        </div>

        <div v-else class="divide-y divide-gray-200 border-y border-gray-200 dark:divide-dark-700 dark:border-dark-700">
          <div v-for="site in sortedSummarySites" :key="siteKey(site.site_id)" data-test="site-summary-row" class="odd:bg-white even:bg-gray-50 dark:odd:bg-dark-900 dark:even:bg-dark-800">
            <button type="button" class="grid w-full grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-4 px-3 py-3 text-left hover:bg-gray-50 dark:hover:bg-dark-800" :data-test="`expand-site-${siteKey(site.site_id)}`" @click="toggleSite(site.site_id)">
              <span class="truncate font-medium text-gray-900 dark:text-gray-100"><Icon :name="expandedSites.has(siteKey(site.site_id)) ? 'chevronDown' : 'chevronRight'" size="sm" class="mr-2 inline-block" />{{ site.site_name }}</span>
              <span class="text-sm text-gray-500 dark:text-gray-400">{{ site.record_count }} {{ t('admin.balanceCenter.records') }}</span>
              <span class="min-w-24 text-right font-semibold text-gray-900 dark:text-white">¥{{ money(site.total_amount) }}</span>
            </button>
            <div v-if="expandedSites.has(siteKey(site.site_id))" class="border-t border-gray-100 dark:border-dark-700">
              <div v-for="item in site.items" :key="item.id" data-test="site-history-item" class="flex items-center justify-between gap-4 px-3 py-2 pl-10 text-sm odd:bg-gray-50 even:bg-white dark:odd:bg-dark-800 dark:even:bg-dark-900">
                <span class="text-gray-500 dark:text-gray-400">{{ rechargeDate(item) }}</span>
                <span class="font-medium text-gray-800 dark:text-gray-100">¥{{ money(item.amount) }}</span>
              </div>
            </div>
          </div>
          <div v-if="!recordsLoading && summary.sites.length === 0" class="px-3 py-10 text-center text-sm text-gray-500 dark:text-gray-400">{{ t('admin.balanceCenter.noRecords') }}</div>
        </div>
      </section>
    </main>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { adminAPI } from '@/api/admin'
import type { BalanceCenterListParams, BalanceCenterRechargeEvent, BalanceCenterRechargeSummary, BalanceCenterSettings, BalanceCenterSite } from '@/api/admin/balanceCenter'
import AppLayout from '@/components/layout/AppLayout.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import Pagination from '@/components/common/Pagination.vue'
import Icon from '@/components/icons/Icon.vue'
import Toggle from '@/components/common/Toggle.vue'
import BalanceCenterAssets from '@/components/admin/balance/BalanceCenterAssets.vue'
import GeminiInteractionReview from '@/components/admin/GeminiInteractionReview.vue'
import { useAppStore } from '@/stores/app'
import { formatDateTime } from '@/utils/format'

type Dimension = 'time' | 'site'
type ActiveTab = 'add' | 'records'

const { t } = useI18n()
const route = useRoute()
const app = useAppStore()
const sites = ref<BalanceCenterSite[]>([])
const currentUpstreamScales = ref<Map<string, number>>(new Map())
const amounts = reactive<Record<number, string>>({})
const entryReady = ref(false)
const rechargeInputs = new Map<number, HTMLInputElement>()
const autoFilledAmounts = new Map<number, string>()
const rechargeSuggestion = ref<{ delta: number; currency: string; scale: number; zquant: boolean }>()
const activeTab = ref<ActiveTab>('add')
const sitesLoading = ref(false)
const recordsLoading = ref(false)
const settingsReady = ref(false)
const settingsSaving = ref(false)
const busySiteID = ref<number>()
const dimension = ref<Dimension>('time')
const initialRangeEnd = new Date()
const startDate = ref(toLocalSecond(new Date(initialRangeEnd.getTime() - 24 * 60 * 60 * 1000)))
const endDate = ref(toLocalSecond(initialRangeEnd))
const rechargeTime = ref(toLocalSecond(new Date()))
const newSiteName = ref('')
const newSiteURL = ref('')
const expandedSites = ref(new Set<string>())
const selectedButtonClass = 'bg-gray-900 text-white dark:bg-gray-100 dark:text-gray-900'
const normalButtonClass = 'bg-white text-gray-600 hover:bg-gray-50 dark:bg-dark-800 dark:text-gray-300 dark:hover:bg-dark-700'
const activeTabClass = 'border-primary-600 text-primary-700 dark:border-primary-400 dark:text-primary-300'
const inactiveTabClass = 'border-transparent text-gray-500 hover:border-gray-300 hover:text-gray-800 dark:text-gray-400 dark:hover:text-gray-200'
const summary = reactive<BalanceCenterRechargeSummary>({ total_amount: 0, items: [], sites: [], total: 0, page: 1, page_size: 20 })
const alertSettings = reactive<BalanceCenterSettings>({ enabled: false, event_probe_enabled: false, email_enabled: false, low_balance_threshold: 5 })

const sortedSites = computed(() => [...sites.value]
  .filter((site) => currentUpstreamScales.value.has(site.normalized_domain.trim().toLowerCase()))
  .sort((left, right) => {
    const totalDifference = (right.historical_recharge_total ?? 0) - (left.historical_recharge_total ?? 0)
    return totalDifference || left.normalized_domain.localeCompare(right.normalized_domain)
  }))
const sortedSummarySites = computed(() => [...summary.sites].sort((left, right) => {
  const totalDifference = right.total_amount - left.total_amount
  return totalDifference || left.site_name.localeCompare(right.site_name)
}))

function setRechargeInput(siteID: number, element: unknown) {
  if (element instanceof HTMLInputElement) rechargeInputs.set(siteID, element)
  else rechargeInputs.delete(siteID)
}

function focusRecharge(siteID: number) {
  const input = rechargeInputs.get(siteID)
  input?.scrollIntoView?.({ block: 'center', behavior: 'smooth' })
  input?.focus({ preventScroll: true })
  input?.select()
}

watch([() => route.query, entryReady], async ([query, ready], _previous, onCleanup) => {
  let cancelled = false
  onCleanup(() => { cancelled = true })
  rechargeSuggestion.value = undefined
  if (!ready || typeof query.recharge_host !== 'string' || typeof query.recharge_delta !== 'string') return
  const delta = Number(query.recharge_delta)
  if (!Number.isFinite(delta) || delta < 1 - 1e-9 || delta > Number.MAX_SAFE_INTEGER) return
  const host = query.recharge_host.trim().toLowerCase().replace(/\.$/, '')
  // HBY 以原站充值流水为准，余额提醒不再预填充值金额。
  if (host === 'hubway.cc' || host === 'z.hubway.cc') return
  const site = sortedSites.value.find(candidate => candidate.normalized_domain.trim().toLowerCase() === host)
  if (!site) return
  const configuredScale = currentUpstreamScales.value.get(host) ?? 1
  const scale = Number.isFinite(configuredScale) && configuredScale > 0 ? configuredScale : 1
  const convertedDelta = delta * scale
  if (!Number.isFinite(convertedDelta) || convertedDelta <= 0 || convertedDelta > Number.MAX_SAFE_INTEGER) return
  activeTab.value = 'add'
  const canPrefill = !amounts[site.id] || autoFilledAmounts.get(site.id) === String(amounts[site.id])
  // 与自动审核一致：用含赠送的到账额匹配净增，但预填的是实付档位。
  const zquant = host === 'sub2api.zquant.site'
  const suggestion = String(zquant
    ? [10, 20, 50, 100, 200, 500, 1000, 2000, 5000].find(tier =>
        convertedDelta <= tier * (tier >= 50 ? 1.01 : 1) + 1e-9
      ) ?? Math.round(convertedDelta / 1.01 * 100) / 100
    : [1, 5, 10, 20, 50, 100, 200, 300, 500].find(amount => amount >= convertedDelta) ?? Math.ceil(convertedDelta / 100) * 100)
  if (canPrefill) {
    amounts[site.id] = suggestion
    autoFilledAmounts.set(site.id, suggestion)
    rechargeSuggestion.value = { delta, currency: typeof query.recharge_currency === 'string' ? query.recharge_currency.slice(0, 12) : '', scale, zquant }
  }
  await nextTick()
  if (cancelled) return
  focusRecharge(site.id)
}, { immediate: true })

function toLocalSecond(value: Date) {
  const pad = (input: number) => String(input).padStart(2, '0')
  return `${value.getFullYear()}-${pad(value.getMonth() + 1)}-${pad(value.getDate())}T${pad(value.getHours())}:${pad(value.getMinutes())}:${pad(value.getSeconds())}`
}

function resetRechargeTime() {
  rechargeTime.value = toLocalSecond(new Date())
}

function requestParams(): BalanceCenterListParams {
  const params: BalanceCenterListParams = { page: summary.page, page_size: summary.page_size }
  if (startDate.value && endDate.value) {
    params.start_time = new Date(startDate.value).toISOString()
    // 充值接口结束时间含端点，纳入结束秒内的全部微秒记录。
    params.end_time = new Date(endDate.value).toISOString().replace('.000Z', '.999999Z')
  }
  return params
}

async function loadSummary() {
  recordsLoading.value = true
  try {
    Object.assign(summary, await adminAPI.balanceCenter.rechargeSummary(requestParams()))
  } catch (error) {
    notifyError(error)
  } finally {
    recordsLoading.value = false
  }
}

async function initial() {
  sitesLoading.value = true
  try {
    sites.value = await adminAPI.balanceCenter.sites()
  } catch (error) {
    notifyError(error)
  }

  try {
    const upstreamSites = await adminAPI.accounts.listUpstreamSites({ include_history: false })
    currentUpstreamScales.value = new Map(upstreamSites.map((site) => [site.host.trim().toLowerCase(), site.recharge_conversion_scale ?? 1]))
  } catch (error) {
    currentUpstreamScales.value = new Map()
    notifyError(error)
  } finally {
    sitesLoading.value = false
    entryReady.value = true
  }

  try {
    Object.assign(alertSettings, await adminAPI.balanceCenter.getSettings())
    settingsReady.value = true
  } catch (error) {
    notifyError(error)
  }
}

async function saveAlertSettings() {
  const thresholdInput = String(alertSettings.low_balance_threshold).trim()
  const threshold = Number(thresholdInput)
  if (thresholdInput === '' || !Number.isFinite(threshold) || threshold < 0) {
    app.showError(t('admin.balanceCenter.invalidLowBalanceThreshold'))
    return
  }
  settingsSaving.value = true
  try {
    const updated = await adminAPI.balanceCenter.updateSettings({
      // 邮件开启时同步打开采集，避免只保存可见开关而保留隐藏禁用状态。
      ...alertSettings,
      enabled: alertSettings.enabled || alertSettings.email_enabled,
      event_probe_enabled: alertSettings.event_probe_enabled || alertSettings.email_enabled,
      low_balance_threshold: threshold
    })
    Object.assign(alertSettings, updated)
    app.showSuccess(t('admin.balanceCenter.alertSettingsSaved'))
  } catch (error) {
    notifyError(error)
  } finally {
    settingsSaving.value = false
  }
}

async function createSite() {
  const name = newSiteName.value.trim()
  const baseURL = newSiteURL.value.trim()
  if (!name || !baseURL) return
  try {
    const site = await adminAPI.balanceCenter.createSite({ name, base_url: baseURL })
    sites.value.push(site)
    newSiteName.value = ''
    newSiteURL.value = ''
    app.showSuccess(t('admin.balanceCenter.siteAdded'))
  } catch (error) {
    notifyError(error)
  }
}

async function renameSite(site: BalanceCenterSite) {
  const currentName = site.display_name || site.name
  const name = window.prompt(t('admin.balanceCenter.renameSite'), currentName)?.trim()
  if (!name || name === currentName) return
  try {
    await adminAPI.balanceCenter.renameSite(site.id, name)
    site.name = name
    site.display_name = name
    await loadSummary()
    app.showSuccess(t('admin.balanceCenter.renameSite'))
  } catch (error) {
    notifyError(error)
  }
}

// 充值记录只在管理员主动打开对应 Tab 时查询，避免进入页面就发起无关请求。
async function switchTab(tab: ActiveTab) {
  if (activeTab.value === tab) return
  activeTab.value = tab
  if (tab === 'records') await loadSummary()
}

async function addRecharge(site: BalanceCenterSite) {
  const input = String(amounts[site.id] ?? '').trim()
  if (!/^(?:\d+(?:\.\d*)?|\.\d+)$/.test(input)) return
  const amount = Number(input)
  if (!Number.isFinite(amount) || amount <= 0) return
  const occurredAt = new Date(rechargeTime.value)
  if (Number.isNaN(occurredAt.getTime())) return
  busySiteID.value = site.id
  try {
    await adminAPI.balanceCenter.createRechargeEvent({
      source: 'manual',
      source_key: `manual-${site.id}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
      site_id: site.id,
      amount,
      currency: 'CNY',
      occurred_at: occurredAt.toISOString(),
      note: '',
      record_type: 'recharge'
    })
    amounts[site.id] = ''
    autoFilledAmounts.delete(site.id)
    rechargeSuggestion.value = undefined
    site.historical_recharge_total = (site.historical_recharge_total ?? 0) + amount
    app.showSuccess(t('admin.balanceCenter.rechargeAdded'))
  } catch (error) {
    notifyError(error)
  } finally {
    busySiteID.value = undefined
  }
}

async function removeRecharge(item: BalanceCenterRechargeEvent) {
  if (!item.id || !window.confirm(t('admin.balanceCenter.deleteConfirm'))) return
  try {
    await adminAPI.balanceCenter.deleteRechargeEvent(item.id)
    await loadSummary()
  } catch (error) {
    notifyError(error)
  }
}

async function applyRange(range: { startDate: string; endDate: string }) {
  const start = new Date(range.startDate).getTime()
  const end = new Date(range.endDate).getTime()
  if (!Number.isFinite(start) || !Number.isFinite(end) || start > end) {
    app.showError(t('admin.balanceCenter.invalidTimeRange'))
    return
  }
  startDate.value = range.startDate
  endDate.value = range.endDate
  summary.page = 1
  await loadSummary()
}

async function showAllRecords() {
  startDate.value = ''
  endDate.value = ''
  summary.page = 1
  await loadSummary()
}

function changePage(page: number) {
  summary.page = page
  void loadSummary()
}

function changePageSize(pageSize: number) {
  summary.page = 1
  summary.page_size = pageSize
  void loadSummary()
}

function siteKey(siteID?: number) {
  return siteID == null ? 'unassigned' : String(siteID)
}

function toggleSite(siteID?: number) {
  const key = siteKey(siteID)
  const next = new Set(expandedSites.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  expandedSites.value = next
}

function rechargeSiteName(item: BalanceCenterRechargeEvent) {
  if (item.site_id != null) {
    const site = sites.value.find(candidate => candidate.id === item.site_id)
    return site?.display_name || site?.name || t('admin.balanceCenter.unassignedSite')
  }
  return item.site_label || t('admin.balanceCenter.unassignedSite')
}

function money(value?: number) {
  return Number(value ?? 0).toFixed(2)
}

function rechargeDate(item: BalanceCenterRechargeEvent) {
  // 期初累计没有真实逐笔日期，数据库时间仅用于稳定排序，不能作为充值日期展示。
  return item.source === 'legacy_opening' ? t('admin.balanceCenter.unknownRechargeDate') : formatDateTime(item.occurred_at)
}

function notifyError(error: unknown) {
  app.showError(error instanceof Error ? error.message : String((error as { message?: string })?.message || error))
}

onMounted(initial)
</script>

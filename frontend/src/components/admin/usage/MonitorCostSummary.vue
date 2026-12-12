<template>
  <section class="card space-y-3 p-4" aria-labelledby="monitor-cost-heading">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 id="monitor-cost-heading" class="font-semibold text-gray-900 dark:text-white">{{ tr('监控消耗', 'Monitoring cost') }}</h2>
      <div class="flex items-center gap-2">
        <div class="w-52">
          <Select v-model="sources" :options="options" multiple :searchable="true" :aria-label="tr('监控请求类型', 'Monitoring request types')" />
        </div>
        <button type="button" class="btn btn-secondary" :disabled="loading || !sources.length" @click="load">{{ tr('刷新', 'Refresh') }}</button>
      </div>
    </div>
    <p class="text-xs text-gray-500 dark:text-gray-400">{{ tr('按上方时间范围统计，仅包含主动发送的探针和智力检测。金额按上游返回的用量和已知单价估算，站内额度按人民币计；被动监控不计入。旧记录不回填，样本通常保留约 8 天。', 'Uses the date range above and includes only actively sent probes and reasoning checks. Costs are estimated from upstream usage and known rates, in CNY-equivalent credits. Passive monitoring is excluded, historical costs are not backfilled, and samples are normally retained for about 8 days.') }}</p>
    <p v-if="loading" class="text-sm text-gray-500" role="status">{{ tr('正在统计…', 'Calculating…') }}</p>
    <p v-else-if="failed" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ tr('监控消耗读取失败，请重试。', 'Could not load monitoring cost. Try again.') }}</p>
    <p v-else-if="!sources.length" class="text-sm text-gray-500">{{ tr('请选择至少一种监控请求。', 'Select at least one monitoring request type.') }}</p>
    <div v-else-if="summary" class="grid gap-3 sm:grid-cols-3">
      <div v-for="row in summary.sources" :key="row.source" class="rounded-lg bg-gray-50 p-3 dark:bg-dark-800">
        <div class="text-sm font-medium">{{ label(row.source) }}</div>
        <div class="mt-1 text-lg font-semibold tabular-nums">{{ format(row.estimated_cost) }}</div>
        <div class="text-xs text-gray-500 dark:text-gray-400">{{ tr('请求次数', 'Attempts') }}：{{ row.attempts }} · {{ tr('未核算', 'Unpriced') }}：{{ row.unpriced_attempts }}</div>
      </div>
      <div class="rounded-lg bg-primary-50 p-3 dark:bg-primary-900/20">
        <div class="text-sm font-medium">{{ tr('已核算合计', 'Priced subtotal') }}</div>
        <div class="mt-1 text-lg font-semibold tabular-nums">{{ format(summary.total_estimated_cost) }}</div>
        <div v-if="summary.total_estimated_cost == null" class="text-xs text-gray-500 dark:text-gray-400">{{ tr('区间内没有可计价记录', 'No priced records in this range') }}</div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getPublicGroupMonitorCost, type MonitorCostSource, type MonitorCostSummary } from '@/api/publicGroupMonitor'
import Select from '@/components/common/Select.vue'

const props = defineProps<{ startDate: string; endDate: string }>()
const { locale } = useI18n()
const tr = (zh: string, en: string) => locale.value.startsWith('zh') ? zh : en
const label = (source: MonitorCostSource) => source === 'probe' ? tr('探针请求', 'Probe requests') : tr('智力检测', 'Reasoning checks')
const choices: MonitorCostSource[] = ['probe', 'quiz']
const options = computed(() => choices.map(value => ({ value, label: label(value) })))
const sources = ref<MonitorCostSource[]>([...choices])
const summary = ref<MonitorCostSummary>()
const loading = ref(false)
const failed = ref(false)
let request: AbortController | undefined

const format = (value: number | null) => value == null ? '—' : `¥${new Intl.NumberFormat(locale.value, { maximumSignificantDigits: 8 }).format(value)}`

function boundary(value: string, end = false) {
  const dateOnly = !value.includes('T')
  const date = new Date(dateOnly ? `${value}T00:00:00` : value)
  if (end && dateOnly) date.setDate(date.getDate() + 1)
  if (end && !dateOnly) date.setTime(date.getTime() + 1000)
  return date.toISOString()
}

async function load() {
  request?.abort()
  summary.value = undefined
  failed.value = false
  loading.value = false
  if (!sources.value.length || !props.startDate || !props.endDate) return
  const current = new AbortController()
  request = current
  loading.value = true
  try {
    const data = await getPublicGroupMonitorCost(boundary(props.startDate), boundary(props.endDate, true), sources.value, current.signal)
    if (!current.signal.aborted) summary.value = data
  } catch {
    if (!current.signal.aborted) failed.value = true
  } finally {
    if (request === current) loading.value = false
  }
}

watch([() => props.startDate, () => props.endDate, sources], load, { immediate: true })
onUnmounted(() => request?.abort())
</script>

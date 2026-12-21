<template>
  <section class="rounded-xl bg-gray-50 p-6 dark:bg-dark-900" data-testid="failover-diagnostics">
    <h3 class="text-sm font-black tracking-wider text-gray-900 dark:text-white">{{ t(`${base}.title`) }}</h3>
    <p class="mt-2 text-xs text-gray-500 dark:text-gray-400">
      {{ t(`${base}.${!raw ? 'noData' : record ? 'notice' : 'invalid'}`) }}
    </p>
    <p v-if="truncated" class="mt-2 text-xs font-medium text-amber-700 dark:text-amber-300">
      {{ t(`${base}.truncated`) }}
    </p>

    <div v-if="raw" class="mt-4 space-y-2">
      <div v-if="attempts || total !== undefined" class="flex flex-wrap gap-3 text-xs font-semibold text-gray-600 dark:text-gray-300">
        <span v-if="attempts">{{ label('attempts', attempts.length) }}</span>
        <span v-if="total !== undefined">{{ label('total', total) }}</span>
      </div>
      <div
        v-for="row in rows" :key="row.id"
        class="overflow-hidden rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800"
      >
        <button
          type="button" class="flex w-full items-center justify-between gap-3 px-4 py-3 text-left text-xs hover:bg-primary-50 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary-500 dark:hover:bg-dark-700"
          :aria-expanded="!!limits[row.id]" :data-testid="`failover-diagnostics-toggle-${row.id}`"
          @click="toggle(row.id)"
        >
          <span class="min-w-0 break-words">
            <span class="font-bold text-gray-900 dark:text-white">{{ row.title }}</span>
            <span v-if="row.summary" class="mt-1 block break-all leading-5 text-gray-600 dark:text-gray-300">{{ row.summary }}</span>
          </span>
          <span class="flex shrink-0 items-center gap-1 font-semibold text-primary-700 dark:text-primary-300">
            {{ limits[row.id] ? t('common.collapse') : t('common.expand') }}
            <Icon :name="limits[row.id] ? 'chevronDown' : 'chevronRight'" size="xs" />
          </span>
        </button>
        <div v-if="limits[row.id]" class="border-t border-gray-100 dark:border-dark-700">
          <pre class="max-h-96 overflow-auto whitespace-pre-wrap break-all p-4 text-xs text-gray-800 dark:text-gray-100" data-testid="failover-diagnostics-json"><code>{{ row.text.slice(0, limits[row.id]) }}</code></pre>
          <button
            v-if="row.text.length > limits[row.id]" type="button" data-testid="diagnostics-more"
            class="w-full px-4 py-2 text-xs font-semibold text-primary-700 hover:bg-primary-50 dark:text-primary-300 dark:hover:bg-dark-700"
            @click="limits[row.id] += pageSize"
          >{{ t(`${base}.more`, { shown: limits[row.id], total: row.text.length }) }}</button>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

type Fields = Record<string, unknown>
const props = defineProps<{ failoverDiagnostics?: string | null }>()
const { t } = useI18n()
const base = 'admin.ops.errorDetail.failoverDiagnostics'
const pageSize = 8192
const limits = ref<Record<string, number>>({})
watch(() => props.failoverDiagnostics, () => { limits.value = {} })

function toggle(id: string) {
  limits.value[id] = limits.value[id] ? 0 : pageSize
}

function fields(value: unknown): Fields {
  return value && typeof value === 'object' && !Array.isArray(value) ? value as Fields : {}
}

const raw = computed(() => {
  const text = props.failoverDiagnostics?.trim() || ''
  return text === 'null' || /^\{\s*\}$/.test(text) ? '' : text
})
const record = computed(() => {
  if (!raw.value) return null
  try {
    const value: unknown = JSON.parse(raw.value)
    return value && typeof value === 'object' && !Array.isArray(value) ? value as Fields : null
  } catch {
    return null
  }
})
const attempts = computed<unknown[] | null>(() => Array.isArray(record.value?.attempts) ? record.value.attempts : null)
const total = computed(() => fields(record.value?.outcome).attempt_count)
const truncated = computed(() => {
  if (typeof total.value === 'number' && attempts.value && total.value > attempts.value.length) return true
  const pending: unknown[] = [record.value]
  while (pending.length) {
    const item = pending.pop()
    if (!item || typeof item !== 'object') continue
    for (const [key, value] of Object.entries(item)) {
      if (/(^|_)truncated$/.test(key) && value === true) return true
      if (key === 'truncated_fields' && Array.isArray(value) && value.length) return true
      if (value && typeof value === 'object') pending.push(value)
    }
  }
  return false
})

// 摘要只显示短标识和数量，避免把提示词、工具结果等长正文直接铺到弹窗中。
function short(value: unknown): string {
  if (typeof value === 'number') return String(value)
  if (typeof value !== 'string') return ''
  return value.length > 96 ? `${value.slice(0, 96)}…` : value
}

function label(key: string, value: unknown) {
  const text = short(value)
  return text ? `${t(`${base}.${key}`)}: ${text}` : ''
}

function snapshotSummary(snapshot: Fields) {
  const body = fields(snapshot.body ?? snapshot)
  const history = fields(snapshot.history)
  const input = body.input ?? body.messages
  const types = Object.entries(fields(snapshot.item_types))
  // 快照可能只保留输入末尾，优先使用采集端的计数，不把缺失的统计当成零。
  function count(pattern: RegExp) {
    if (!types.length && Array.isArray(input)) {
      return input.filter(item => pattern.test(short(fields(item).type))).length || undefined
    }
    return types.reduce((sum, [key, n]) => pattern.test(key) && typeof n === 'number' ? sum + n : sum, 0) || undefined
  }
  const unscanned = snapshot.truncated === true && !snapshot.body && !snapshot.model && !types.length
  return [
    short(snapshot.model ?? body.model),
    unscanned ? '' : label('inputs', typeof snapshot.context === 'number' ? snapshot.context : Array.isArray(input) ? input.length : snapshot.input_count),
    unscanned ? '' : label('tools', snapshot.tool_count ?? (Array.isArray(body.tools) ? body.tools.length : undefined)),
    label('calls', snapshot.tool_call_count ?? count(/_call$/)),
    label('results', snapshot.tool_result_count ?? count(/_call_output$|^tool_search_output$/)),
    snapshot.encrypted_count ? label('encrypted', snapshot.encrypted_count) : '',
    snapshot.reference_count ? label('references', snapshot.reference_count) : '',
    label('scanned', history.scanned), label('paired', history.paired),
    history.pending_calls ? label('pending', history.pending_calls) : '',
    history.unmatched_results ? label('unmatched', history.unmatched_results) : '',
    history.duplicate_calls ? label('duplicate', history.duplicate_calls) : '',
    history.missing_call_ids ? label('missingIds', history.missing_call_ids) : '',
    history.incomplete ? t(`${base}.incomplete`) : ''
  ]
}

function outputLabels(snapshot: Fields) {
  const flag = (key: string, value: unknown) => typeof value === 'boolean' ? label(key, t(value ? 'common.yes' : 'common.no')) : ''
  const state = fields(snapshot.transport_state)
  return [flag('output', snapshot.real_output), flag('written', snapshot.client_output_written),
    flag('authPresent', state.auth_present), flag('authChanged', state.auth_changed),
    flag('turnPresent', state.turn_present), flag('turnChanged', state.turn_changed),
    flag('sessionChanged', state.session_changed)]
}

function attemptSummary(attempt: Fields) {
  const action = short(attempt.action)
  const accountId = short(attempt.account_id)
  const http = short(attempt.http_status)
  const status = short(attempt.status ?? attempt.upstream_status_code ?? attempt.status_code)
  const paths = attempt.changed_paths
  const error = fields(attempt.error)
  const changes = Array.isArray(paths) ? paths.slice(0, 4).map(short).join(', ') + (paths.length > 4 ? '…' : '') : paths
  return [
    action === 'initial' ? t(`${base}.initial`) : action === 'switch_account' ? t(`${base}.switch`)
      : action === 'same_account_retry' ? t(`${base}.retry`) : action,
    short(attempt.account_name), accountId && `#${accountId}`, short(attempt.transport), short(attempt.mode),
    http && `HTTP ${http}`, status && status !== http ? `${t('admin.ops.errorDetail.status')}: ${status}` : '',
    short(error.code), label('param', error.param), short(attempt.reason),
    attempt.turn_state_isolated === true ? t(`${base}.isolated`) : '',
    Array.isArray(attempt.history_changed) ? label('changedItems', attempt.history_changed.map(short).join(', ')) : '',
    label('changed', changes), label('stop', attempt.stop_reason), ...outputLabels(attempt),
    ...snapshotSummary(attempt)
  ]
}

function row(id: string, title: string, data: unknown, summary: string[] = []) {
  // 仅在展开时格式化；异常嵌套无法格式化时仍可查看收到的原文。
  let formatted: string | undefined
  return {
    id, title, summary: summary.filter(Boolean).join(' · '),
    get text(): string {
      if (formatted !== undefined) return formatted
      try {
        formatted = id === 'raw' ? raw.value : JSON.stringify(data, null, 2)
      } catch {
        formatted = raw.value
      }
      return formatted
    }
  }
}

const rows = computed(() => {
  const data = record.value
  if (!data) return [row('raw', t(`${base}.raw`), raw.value)]
  const result = []
  if (data.request != null) {
    result.push(row('request', t(`${base}.request`), data.request, snapshotSummary(fields(data.request))))
  }
  attempts.value?.forEach((attempt, index) => {
    const entry = fields(attempt)
    const sequence = short(entry.sequence) || index + 1
    result.push(row(`attempt-${index}`, t(`${base}.attempt`, { index: sequence }), attempt, attemptSummary(entry)))
  })
  if (data.outcome != null) {
    const outcome = fields(data.outcome)
    result.push(row('outcome', t(`${base}.outcome`), data.outcome, [
      short(outcome.status ?? outcome.status_code), label('stop', outcome.stop_reason),
      ...outputLabels(outcome)
    ]))
  }
  result.push(row('full', t(`${base}.full`), data))
  return result
})
</script>

<template>
  <component :is="auth.isAuthenticated ? AppLayout : 'div'" class="min-h-screen bg-slate-50 dark:bg-dark-950">
    <PlazaNavBar v-if="!auth.isAuthenticated" />
    <main class="mx-auto max-w-[100rem] px-4 py-6 sm:px-6 lg:py-9" :aria-busy="loading">
      <header class="mb-6 overflow-hidden rounded-3xl border border-teal-100 bg-gradient-to-br from-teal-50 via-white to-slate-50 px-5 py-6 dark:border-teal-900/60 dark:from-teal-950/60 dark:via-dark-900 dark:to-dark-900 sm:px-8 sm:py-8">
        <div class="flex flex-wrap items-center justify-between gap-4">
          <div>
            <RouterLink v-if="!auth.isAuthenticated" to="/" class="text-sm font-semibold text-teal-700 dark:text-teal-300">{{ tr('← 返回首页', '← Home') }}</RouterLink>
            <h1 class="mt-2 text-3xl font-bold tracking-tight text-slate-950 dark:text-white">{{ tr('渠道状态', 'Channel status') }}</h1>
            <p class="mt-2 text-sm text-slate-600 dark:text-slate-300">{{ tr('公开分组 · 文字模型 · 每分钟汇总真实请求', 'Public groups · Text models · Live traffic aggregated every minute') }}</p>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <div class="flex rounded-lg border border-slate-200 bg-white p-1 dark:border-dark-700 dark:bg-dark-800" :aria-label="tr('时间范围', 'Time range')">
              <button v-for="item in ranges" :key="item" type="button" :aria-pressed="range === item" class="rounded-md px-3 py-1.5 text-sm font-semibold" :class="range === item ? 'bg-teal-100 text-teal-800 dark:bg-teal-900 dark:text-teal-100' : 'text-slate-600 dark:text-slate-300'" @click="range = item">{{ item }}</button>
            </div>
            <button type="button" class="btn btn-secondary" :disabled="loading" @click="load">{{ tr('刷新', 'Refresh') }}</button>
          </div>
        </div>
        <div class="mt-5 flex flex-wrap gap-x-5 gap-y-2 text-xs text-slate-600 dark:text-slate-300">
          <span v-for="status in statuses" :key="status" class="inline-flex items-center gap-2"><i class="h-2.5 w-2.5 rounded-full" :class="tone[status]" aria-hidden="true" />{{ statusLabel(status) }}</span>
        </div>
      </header>
      <div v-if="failure" class="card flex flex-wrap items-center justify-between gap-3 p-4 text-sm text-amber-800 dark:text-amber-300">
        <p role="status">{{ failure === 'notAvailableHere'
          ? tr('当前环境尚未提供公开渠道监控，暂时无法查看实测状态。可先到模型广场查看公开分组和价格。', 'Public monitoring is not available in this environment. See the model catalog for public groups and pricing.')
          : tr('渠道状态刷新失败，请稍后重试。', 'Could not refresh channel status. Please retry.') }}</p>
        <RouterLink v-if="failure === 'notAvailableHere'" to="/model-factory" class="btn btn-secondary gap-1.5 whitespace-nowrap">
          {{ tr('查看模型广场', 'Open model catalog') }} <Icon name="chevronRight" size="sm" aria-hidden="true" />
        </RouterLink>
      </div>
      <p v-else-if="!cards.length" role="status" class="card p-4 text-sm text-slate-500 dark:text-slate-300">{{ loading ? tr('正在读取渠道状态…', 'Loading status…') : tr('当前没有可展示的公开文字分组。', 'No public text groups to display.') }}</p>
      <div v-if="cards.length" class="grid gap-5 lg:grid-cols-[12rem_minmax(0,1fr)]">
        <aside class="flex flex-wrap content-start gap-2 lg:block lg:space-y-1.5" :aria-label="tr('按供应商筛选', 'Filter by provider')">
          <button v-for="provider in monitorProviders" :key="provider" type="button" class="flex items-center gap-3 rounded-xl border px-3 py-2.5 text-left text-sm font-semibold lg:w-full lg:justify-between" :aria-pressed="selected === provider" :class="selected === provider ? 'border-teal-200 bg-teal-50 text-teal-800 dark:border-teal-900 dark:bg-teal-950 dark:text-teal-200' : 'border-transparent text-slate-600 hover:bg-white dark:text-slate-300 dark:hover:bg-dark-800'" @click="selected = provider">
            {{ provider ? providerLabel(provider) : tr('全部供应商', 'All providers') }}
            <span class="rounded bg-slate-100 px-1.5 text-xs tabular-nums dark:bg-dark-800">{{ cards.filter(card => !provider || card.provider === provider).length }}</span>
          </button>
        </aside>
        <section class="grid min-w-0 gap-4 sm:grid-cols-2 xl:grid-cols-3" :aria-label="tr('分组健康', 'Group health')">
          <p v-if="!visibleCards.length" class="card col-span-full self-start p-4 text-sm text-slate-500 dark:text-slate-300">{{ tr('该供应商暂无公开文字分组。', 'No public text groups for this provider.') }}</p>
          <article v-for="card in visibleCards" :key="card.id" class="flex min-w-0 flex-col rounded-2xl border border-slate-200 bg-white p-4 shadow-sm dark:border-dark-700 dark:bg-dark-900 sm:p-5">
            <div class="flex flex-wrap items-start justify-between gap-2">
              <div class="min-w-0">
                <h2 class="break-words font-bold text-slate-900 dark:text-white">{{ card.name }}</h2>
                <p class="mt-1 break-words text-xs text-slate-500 dark:text-slate-400">{{ providerLabel(card.provider) }}</p>
              </div>
              <span v-if="card.health && card.health.status !== 'unknown'" class="inline-flex items-center gap-1.5 rounded-full bg-slate-50 px-2 py-1 text-xs font-semibold text-slate-700 dark:bg-dark-800 dark:text-slate-200"><i class="h-2 w-2 rounded-full" :class="tone[card.health.status]" aria-hidden="true" />{{ statusLabel(card.health.status) }}</span>
            </div>
            <dl class="my-5 grid grid-cols-2 gap-2">
              <div><dt class="text-xs text-slate-500 dark:text-slate-400">{{ tr('首字', 'First token') }}</dt><dd class="mt-1 text-2xl font-bold tabular-nums text-slate-950 dark:text-white">{{ card.latest_traffic?.latency_ms == null ? '—' : `${(card.latest_traffic.latency_ms / 1000).toFixed(2)} s` }}</dd></div>
              <div><dt class="text-xs text-slate-500 dark:text-slate-400">{{ tr('倍率', 'Multiplier') }}</dt><dd class="mt-1 text-2xl font-bold tabular-nums text-slate-950 dark:text-white">{{ card.rate_multiplier }}×</dd></div>
            </dl>
            <div class="mt-auto border-t border-slate-100 pt-3 dark:border-dark-700">
              <div class="flex justify-between gap-2 text-xs font-semibold text-slate-600 dark:text-slate-300"><span>{{ tr('监控记录', 'Health history') }} · {{ displayedRange }}</span></div>
              <div class="mt-2 flex h-7 items-end gap-1" :aria-label="tr('历史采样', 'Sample timeline')">
                <button v-for="(point, idx) in monitorTimeline(card.timeline, through, rangeMs[displayedRange], 24, auth.isAdmin)" :key="idx" type="button" :disabled="!auth.isAdmin || !point" class="monitor-segment h-full min-w-0 flex-1 rounded-sm focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-indigo-500" :class="point ? tone[point.status] : 'bg-slate-100 dark:bg-dark-700'" :aria-label="point ? `${formatTime(point.checked_at)} · ${sourceLabel(point.source)} · ${statusLabel(point.status)}` : tr('未观测', 'Not observed')" @click="point && openDetail(card, point)" />
              </div>
            </div>
            <div v-if="card.quiz" class="mt-4 rounded-xl border border-sky-100 bg-sky-50/70 px-3 py-2.5 dark:border-sky-900 dark:bg-sky-950/40">
              <div class="flex justify-between gap-2 text-xs font-semibold text-slate-700 dark:text-slate-200"><span>{{ tr('智力检测', 'Reasoning check') }}</span><span class="text-slate-500 dark:text-slate-400">{{ tr('糖果题 · 最近 24 次', 'Candy puzzle · Latest 24 checks') }}</span></div>
              <div class="mt-2 flex h-5 items-end gap-1">
                <button v-for="(point, idx) in quizBars(card.quiz)" :key="idx" type="button" :disabled="!auth.isAdmin || !point" class="monitor-segment min-w-0 flex-1 rounded-sm focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-indigo-500" :class="point ? ['h-full', tone[point.status]] : 'h-1 bg-sky-100 dark:bg-dark-700'" :aria-label="point ? `${formatTime(point.checked_at)} · ${quizLabel(point.status)}` : tr('暂无检测', 'No check')" @click="point && openDetail(card, point)" />
              </div>
            </div>
          </article>
        </section>
      </div>
    </main>
    <Teleport to="body">
      <div v-if="detailOpen" class="fixed inset-0 z-[120] flex items-center justify-center bg-black/50 p-4" role="presentation" @click.self="closeDetail">
        <section class="max-h-[85vh] w-full max-w-3xl overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-2xl dark:border-dark-700 dark:bg-dark-900" role="dialog" aria-modal="true" :aria-label="tr('监控记录详情', 'Monitor record details')">
          <header class="flex items-center justify-between border-b border-slate-200 px-5 py-4 dark:border-dark-700">
            <div><h2 class="text-lg font-bold text-slate-900 dark:text-white">{{ tr('监控记录详情', 'Monitor record details') }}</h2><p v-if="selectedPoint" class="mt-1 text-sm text-slate-500">{{ selectedCard?.name }} · {{ formatTime(selectedPoint.checked_at) }} · {{ sourceLabel(selectedPoint.source) }} · {{ statusLabel(selectedPoint.status) }}</p></div>
            <button type="button" class="rounded-lg px-3 py-1.5 text-sm font-semibold text-slate-600 focus-visible:outline focus-visible:outline-2 focus-visible:outline-indigo-500 dark:text-slate-300" @click="closeDetail">{{ tr('关闭', 'Close') }}</button>
          </header>
          <div class="max-h-[65vh] overflow-auto p-5">
            <p v-if="detailLoading" role="status" class="text-sm text-slate-500">{{ tr('正在读取详情…', 'Loading details…') }}</p>
            <p v-else-if="detailError" role="alert" class="text-sm text-red-600">{{ tr('读取详情失败，请刷新后重试。', 'Could not load details. Refresh and try again.') }}</p>
            <template v-else-if="detail">
            <p v-if="detail.point.source === 'traffic'" class="mb-4 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs leading-5 text-amber-900 dark:border-amber-900/70 dark:bg-amber-950/40 dark:text-amber-200">{{ tr('监控颜色只按服务端首字（实际写出并 Flush 的时间）判断。使用记录可能显示上游或客户端首字；成功请求若没有服务端首字数据，监控会显示黄色，不会用其他计时口径代替。', 'Monitor colors use only the server first packet (written and flushed). Usage records may show upstream or client timing; successful requests without server timing are yellow, and other timing sources are not substituted.') }}</p>
            <dl v-if="detail.point.source !== 'traffic'" class="grid gap-3 sm:grid-cols-2">
              <div>
                <dt class="text-xs text-slate-500">{{ tr('检测结果', 'Result') }}</dt>
                <dd v-if="detail.point.source === 'quiz'" class="mt-1 font-semibold" :class="detail.correct_answer ? 'text-emerald-600' : 'text-red-600'">{{ detail.correct_answer ? tr('回答正确：21', 'Correct: 21') : tr('回答错误或未获得有效答案', 'Incorrect or no valid answer') }}</dd>
                <dd v-else class="mt-1 font-semibold">{{ statusLabel(selectedPoint?.status ?? 'unknown') }}<span v-if="detail.point.first_packet_ms != null"> · {{ detail.point.first_packet_ms }} ms</span></dd>
              </div>
              <div v-if="detail.point.account_id || detail.point.source === 'quiz'">
                <dt class="text-xs text-slate-500">{{ detail.point.source === 'probe' && detail.point.status === 'error' ? tr('最后尝试账号', 'Last account tried') : tr('调用账号', 'Account') }}</dt>
                <dd class="mt-1 font-semibold text-slate-900 dark:text-white">{{ accountLabel(detail.point) }}</dd>
              </div>
              <div class="sm:col-span-2">
                <dt class="text-xs text-slate-500">{{ tr('模型 / 检测时间', 'Model / checked at') }}</dt>
                <dd class="mt-1 text-slate-800 dark:text-slate-200">{{ detail.point.model }} · {{ formatTime(detail.point.created_at) }}</dd>
              </div>
              <div v-if="detail.point.source === 'quiz'" class="sm:col-span-2">
                <dt class="text-xs text-slate-500">{{ tr('模型回答', 'Model response') }}</dt>
                <dd class="mt-1 whitespace-pre-wrap break-words rounded-lg bg-slate-50 p-3 text-sm dark:bg-dark-800">{{ detail.point.result_text || tr('没有收到文本回复', 'No text response received') }}</dd>
              </div>
            </dl>
            <p v-if="detail.point.source === 'probe' && detail.point.message && (!detail.records.length || detail.point.status === 'unknown')" class="mt-3 break-words text-sm text-slate-600 dark:text-slate-300">{{ detail.point.message }}</p>
            <template v-if="detail.point.source !== 'quiz'">
              <h3 v-if="detail.point.source === 'probe'" class="mb-2 mt-4 text-sm font-semibold">{{ tr('探针账号尝试（按顺序）', 'Probe account attempts (in order)') }}</h3>
              <p v-if="!detail.records.length" class="text-sm text-slate-500">{{ detail.point.source === 'probe' ? tr('该探针没有保存逐次尝试明细。', 'No per-attempt details were recorded for this probe.') : tr('该分钟没有可显示的明细记录。', 'No request details are available for this minute.') }}</p>
              <div v-else class="space-y-3">
                <article v-for="(record, idx) in detail.records" :key="`${record.created_at}-${idx}`" class="rounded-xl border border-slate-200 p-3 dark:border-dark-700">
                  <div class="flex flex-wrap items-center justify-between gap-2">
                    <strong :class="record.status === 'error' ? 'text-red-600' : record.status === 'unknown' ? 'text-slate-500' : 'text-emerald-600'">{{ recordLabel(record, idx) }}</strong>
                    <time class="text-xs text-slate-500">{{ formatTime(record.created_at) }}</time>
                  </div>
                  <p class="mt-1 break-words text-sm text-slate-700 dark:text-slate-200">{{ tr('账号', 'Account') }}：{{ accountLabel(record) }} · {{ record.model }}<span v-if="record.phase"> · {{ phaseLabel(record.phase) }}</span></p>
                  <p v-if="record.source === 'traffic' && record.status !== 'error'" class="mt-1 text-xs text-slate-500">{{ tr('监控首字（服务端 Flush）', 'Monitor first packet (server Flush)') }}：{{ formatMs(record.first_packet_ms) }} · {{ tr('上游首字', 'Upstream first token') }}：{{ formatMs(record.first_token_ms) }} · {{ tr('客户端首字', 'Client first packet') }}：{{ formatMs(record.client_first_packet_ms) }}</p>
                  <p v-else-if="record.first_packet_ms != null" class="mt-1 text-xs text-slate-500">{{ tr('上游首字', 'Upstream first token') }}：{{ formatMs(record.first_packet_ms) }}</p>
                  <p v-if="record.message" class="mt-1 break-words text-xs" :class="record.status === 'error' ? 'text-red-600' : 'text-slate-500'">{{ record.message }}</p>
                  <p v-else-if="record.status === 'error'" class="mt-1 text-xs text-slate-500">{{ tr('该记录没有保存更多报错信息。', 'No further error details were recorded.') }}</p>
                  <ol v-if="record.attempts?.length" class="mt-2 space-y-1 border-l border-slate-200 pl-3 text-xs text-slate-600 dark:border-dark-700 dark:text-slate-300" :aria-label="tr('真实请求的失败账号尝试', 'Failed account attempts in the live request')">
                    <li v-for="(attempt, n) in record.attempts" :key="n" class="break-words">
                      {{ tr(`尝试 ${n + 1}`, `Attempt ${n + 1}`) }} · {{ accountLabel(attempt) }}<span v-if="attempt.phase"> · {{ phaseLabel(attempt.phase) }}</span><span v-if="attempt.message" class="text-red-600"> · {{ attempt.message }}</span>
                    </li>
                  </ol>
                </article>
              </div>
              <p v-if="detail.truncated" class="mt-3 text-xs text-slate-500">{{ tr('仅显示该分钟最近 200 条记录。', 'Showing only the latest 200 records for this minute.') }}</p>
            </template>
            </template>
          </div>
        </section>
      </div>
    </Teleport>
  </component>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getPublicGroupMonitorDetail, listPublicGroupMonitor, type GroupHealth, type GroupMonitorPoint, type MonitorRange, type PublicGroupMonitorCard, type PublicGroupMonitorDetail, type PublicGroupMonitorDetailRow } from '@/api/publicGroupMonitor'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import PlazaNavBar from '@/components/modelPlaza/PlazaNavBar.vue'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { monitorTimeline } from './publicGroupMonitorTimeline'
import { monitorProviders, orderMonitorCards } from './publicGroupMonitorOrder'

const { locale } = useI18n()
const tr = (zh: string, en: string) => locale.value.startsWith('zh') ? zh : en
const auth = useAuthStore()
const app = useAppStore()
const ranges: MonitorRange[] = ['3h', '24h', '3d', '7d']
const rangeMs: Record<MonitorRange, number> = { '3h': 10_800_000, '24h': 86_400_000, '3d': 259_200_000, '7d': 604_800_000 }
const range = ref<MonitorRange>('3h')
const displayedRange = ref<MonitorRange>('3h')
const statuses: GroupHealth[] = ['operational', 'degraded', 'error']
const tone: Record<GroupHealth, string> = { operational: 'bg-emerald-500', degraded: 'bg-amber-400', error: 'bg-red-500', unknown: 'bg-slate-300 dark:bg-slate-600' }
const statusLabel = (status: GroupHealth) => ({ operational: tr('健康', 'Healthy'), degraded: tr('延迟', 'Slow'), error: tr('错误', 'Error'), unknown: tr('未完成', 'Incomplete') })[status]
const sourceLabel = (source: GroupMonitorPoint['source']) => ({ traffic: tr('真实使用记录', 'Live usage records'), probe: tr('主动探针', 'Active probe'), quiz: tr('智力检测', 'Reasoning check') })[source]
const formatMs = (value?: number | null) => value == null ? '—' : `${value} ms`
const phaseLabel = (phase: string) => ({ routing: tr('路由阶段', 'Routing'), scheduler: tr('调度阶段', 'Scheduling'), account_auth: tr('账号认证', 'Account authentication'), upstream: tr('上游阶段', 'Upstream'), internal: tr('内部阶段', 'Internal'), network: tr('网络阶段', 'Network') })[phase] ?? phase
function accountLabel(row: PublicGroupMonitorDetailRow) {
  if (row.account_name) return `${row.account_name}${row.account_id ? ` (#${row.account_id})` : ''}`
  if (row.account_id) return tr(`账号 #${row.account_id}（名称未留存）`, `Account #${row.account_id} (name unavailable)`)
  if (row.attempts?.length) return tr('终态未记录账号，见下方尝试', 'No final account recorded; see attempts below')
  if (row.phase === 'routing' || row.phase === 'scheduler') return tr('未分配账号', 'No account assigned')
  return tr('未记录账号', 'Account not recorded')
}
function recordLabel(row: PublicGroupMonitorDetailRow, index: number) {
  if (row.source === 'probe') {
    const result = row.status === 'error' ? tr('失败', 'Failed') : row.status === 'unknown' ? tr('未完成', 'Incomplete') : tr('成功', 'Succeeded')
    return tr(`尝试 ${index + 1} · ${result}`, `Attempt ${index + 1} · ${result}`)
  }
  if (row.status === 'error') return tr('失败请求', 'Failed request')
  return row.account_id && row.attempts?.some(attempt => attempt.account_id !== row.account_id) ? tr('成功请求（切号后）', 'Successful request (after failover)') : tr('成功请求', 'Successful request')
}
const quizLabel = (status: GroupHealth) => status === 'operational' ? tr('正确', 'Correct') : status === 'error' ? tr('未通过', 'Failed') : tr('暂无有效检测', 'Not checked')
const providerLabel = (provider: string) => ({ openai: 'OpenAI', anthropic: 'Claude', gemini: 'Gemini', grok: 'Grok', domestic: tr('国模', 'Chinese models'), composite: tr('混合分组', 'Composite') })[provider] ?? provider
const formatTime = (value: string) => new Intl.DateTimeFormat(locale.value, { timeZone: 'Asia/Shanghai', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(new Date(value))
const cards = ref<PublicGroupMonitorCard[]>([])
const detailOpen = ref(false)
const detailLoading = ref(false)
const detailError = ref(false)
const detail = ref<PublicGroupMonitorDetail>()
const selectedCard = ref<PublicGroupMonitorCard>()
const selectedPoint = ref<GroupMonitorPoint>()
const selected = ref('')
const visibleCards = computed(() => orderMonitorCards(cards.value, selected.value))
const loading = ref(true)
const failure = ref<'notAvailableHere' | 'loadFailed'>()
const through = ref(Date.now())
let request: AbortController | undefined
let detailRequest: AbortController | undefined
let timer: number

function quizBars(points: GroupMonitorPoint[]) {
  return [...Array<undefined>(Math.max(0, 24 - points.length)).fill(undefined), ...points.slice(0, 24).reverse()]
}

async function openDetail(card: PublicGroupMonitorCard, point: GroupMonitorPoint) {
  if (!auth.isAdmin) return
  detailRequest?.abort()
  const current = new AbortController()
  detailRequest = current
  selectedCard.value = card
  selectedPoint.value = point
  detailOpen.value = true
  detail.value = undefined
  detailError.value = false
  detailLoading.value = true
  try {
    const data = await getPublicGroupMonitorDetail(card.id, point, current.signal)
    if (!current.signal.aborted) detail.value = data
  } catch {
    if (!current.signal.aborted) detailError.value = true
  } finally {
    if (detailRequest === current) detailLoading.value = false
  }
}
function closeDetail() {
  detailRequest?.abort()
  detailOpen.value = false
  detail.value = undefined
}
function handleEscape(event: KeyboardEvent) {
  if (detailOpen.value && event.key === 'Escape') closeDetail()
}

async function load() {
  request?.abort()
  const current = new AbortController()
  const selectedRange = range.value
  request = current
  loading.value = true
  try {
    const items = await listPublicGroupMonitor(selectedRange, current.signal, auth.isAdmin)
    if (current.signal.aborted) return
    cards.value = items
    through.value = Date.now()
    displayedRange.value = selectedRange
    failure.value = undefined
  } catch (err) {
    if (current.signal.aborted) return
    if ((err as { status?: number } | undefined)?.status === 404) {
      cards.value = []
      failure.value = 'notAvailableHere'
    } else failure.value = 'loadFailed'
  } finally {
    if (request === current) loading.value = false
  }
}
watch(range, load)
watch(() => auth.isAdmin, () => {
  closeDetail()
  cards.value = []
  void load()
})
onMounted(() => {
  void app.fetchPublicSettings()
  void load()
  document.addEventListener('keydown', handleEscape)
  timer = window.setInterval(() => { if (!loading.value && !document.hidden) void load() }, 60_000)
})
onUnmounted(() => {
  request?.abort()
  detailRequest?.abort()
  document.removeEventListener('keydown', handleEscape)
  window.clearInterval(timer)
})
</script>

<style scoped>
.monitor-segment { transition: none; }
.monitor-segment:hover { filter: none; transform: none; box-shadow: none; }
</style>

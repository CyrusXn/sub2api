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
              <div v-if="card.health" class="mt-2 flex h-7 items-end gap-1" :aria-label="tr('历史采样', 'Sample timeline')">
                <span v-for="({ point, carried }, idx) in timelineBars(card.timeline, card.last_signal)" :key="idx" class="min-w-0 flex-1 rounded-sm" :class="point ? ['h-full', tone[point.status]] : 'h-full bg-slate-100 dark:bg-dark-700'" :title="point ? `${carried ? tr('沿用状态', 'Carried forward') + ' · ' : ''}${formatTime(point.checked_at)} · ${statusLabel(point.status)} · ${sourceLabel(point)}` : undefined" />
              </div>
            </div>
            <div v-if="card.quiz" class="mt-4 rounded-xl border border-sky-100 bg-sky-50/70 px-3 py-2.5 dark:border-sky-900 dark:bg-sky-950/40">
              <div class="flex justify-between gap-2 text-xs font-semibold text-slate-700 dark:text-slate-200"><span>{{ tr('智力检测', 'Reasoning check') }}</span><span class="text-slate-500 dark:text-slate-400">{{ tr('糖果题 · 最近 24 次', 'Candy puzzle · Latest 24 checks') }}</span></div>
              <div class="mt-2 flex h-5 items-end gap-1">
                <span v-for="(point, idx) in quizBars(card.quiz)" :key="idx" class="min-w-0 flex-1 rounded-sm" :class="point ? ['h-full', tone[point.status]] : 'h-1 bg-sky-100 dark:bg-dark-700'" :title="point ? `${formatTime(point.checked_at)} · ${quizLabel(point.status)}` : tr('暂无检测', 'No check')" />
              </div>
            </div>
          </article>
        </section>
      </div>
    </main>
  </component>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { listPublicGroupMonitor, type GroupHealth, type GroupMonitorPoint, type MonitorRange, type PublicGroupMonitorCard } from '@/api/publicGroupMonitor'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import PlazaNavBar from '@/components/modelPlaza/PlazaNavBar.vue'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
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
const statusLabel = (status: GroupHealth) => ({ operational: tr('健康', 'Healthy'), degraded: tr('延迟', 'Slow'), error: tr('错误', 'Error'), unknown: '—' })[status]
const quizLabel = (status: GroupHealth) => status === 'operational' ? tr('正确', 'Correct') : status === 'error' ? tr('未通过', 'Failed') : tr('暂无有效检测', 'Not checked')
const sourceLabel = (point: GroupMonitorPoint) => point.source === 'traffic' ? tr('真实请求', 'Live traffic') : tr('补充探针', 'Catch-up probe')
const providerLabel = (provider: string) => ({ openai: 'OpenAI', anthropic: 'Claude', gemini: 'Gemini', grok: 'Grok', domestic: tr('国模', 'Chinese models'), composite: tr('混合分组', 'Composite') })[provider] ?? provider
const formatTime = (value: string) => new Intl.DateTimeFormat(locale.value, { timeZone: 'Asia/Shanghai', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(new Date(value))
const cards = ref<PublicGroupMonitorCard[]>([])
const selected = ref('')
const visibleCards = computed(() => orderMonitorCards(cards.value, selected.value))
const loading = ref(true)
const failure = ref<'notAvailableHere' | 'loadFailed'>()
const through = ref(Date.now())
let request: AbortController | undefined
let timer: number

function timelineBars(points: GroupMonitorPoint[], latest?: GroupMonitorPoint | null) {
  const slots: (GroupMonitorPoint | undefined)[] = Array.from({ length: 24 })
  const span = rangeMs[displayedRange.value]
  for (const point of points) {
    if (point.status === 'unknown') continue
    const elapsed = Date.parse(point.checked_at) - (through.value - span)
    if (elapsed < 0) continue
    const idx = Math.min(23, Math.floor(elapsed / span * 24))
    // 接口按时间倒序，保留每段最新状态。
    slots[idx] ??= point
  }
  // 空闲时段沿用同一分组时间上下一次实测；尾端尚无后继，沿用最近一次实测。
  const carry = [...slots].reverse().find(Boolean) ?? latest ?? undefined
  return slots.map((point, idx) => {
    if (point) return { point, carried: false }
    return { point: slots.slice(idx + 1).find(Boolean) ?? carry, carried: true }
  })
}

function quizBars(points: GroupMonitorPoint[]) {
  return [...Array<undefined>(Math.max(0, 24 - points.length)).fill(undefined), ...points.slice(0, 24).reverse()]
}

async function load() {
  request?.abort()
  const current = new AbortController()
  const selectedRange = range.value
  request = current
  loading.value = true
  try {
    const items = await listPublicGroupMonitor(selectedRange, current.signal)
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
onMounted(() => {
  void app.fetchPublicSettings()
  void load()
  timer = window.setInterval(() => { if (!loading.value && !document.hidden) void load() }, 60_000)
})
onUnmounted(() => { request?.abort(); window.clearInterval(timer) })
</script>

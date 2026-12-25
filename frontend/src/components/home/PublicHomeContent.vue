<template>
  <main class="mx-auto w-full max-w-7xl flex-1 px-4 pb-12 pt-6 sm:px-8 sm:pt-9">
    <section class="home-intro relative isolate overflow-hidden rounded-2xl bg-slate-950 px-5 py-6 text-white sm:px-8 sm:py-8">
      <div class="grid items-center gap-5" :class="{ 'lg:grid-cols-[minmax(0,1fr)_minmax(19rem,0.55fr)]': canClaimTrial }">
        <div>
          <p class="mb-3 text-xs font-semibold tracking-widest text-indigo-200">{{ siteName }} <span class="mx-1 text-indigo-400">/</span> {{ t('home.publicCatalog.eyebrow') }}</p>
          <div class="max-w-2xl">
            <h1 class="text-2xl font-bold tracking-tight sm:text-4xl">{{ t('home.publicCatalog.headline') }}</h1>
            <p class="mt-2 text-sm leading-relaxed text-slate-300 sm:text-base">{{ t('home.publicCatalog.intro') }}</p>
          </div>
          <router-link
            :to="dashboardPath"
            class="btn btn-primary mt-5 min-h-11 px-5 py-2 text-base font-bold"
          >
            {{ t('home.goToDashboard') }} <Icon name="chevronRight" size="md" aria-hidden="true" />
          </router-link>
          <div class="mt-4 flex flex-wrap gap-2">
            <a href="#home-models" class="home-intro-link" @click="highlightPanel">{{ t('home.publicCatalog.modelsTitle') }} <Icon name="chevronDown" size="sm" aria-hidden="true" /></a>
            <a href="#home-announcements" class="home-intro-link" @click="highlightPanel">{{ t('home.publicCatalog.newsTitle') }} <Icon name="chevronDown" size="sm" aria-hidden="true" /></a>
            <a href="#home-guide" class="home-intro-link" @click="highlightPanel">{{ t('home.publicCatalog.guideTitle') }} <Icon name="chevronDown" size="sm" aria-hidden="true" /></a>
          </div>
        </div>
        <section v-if="canClaimTrial" id="home-trial" data-testid="home-trial" aria-labelledby="home-trial-title" class="home-trial relative min-w-0 overflow-hidden rounded-xl border p-4 text-indigo-50 sm:p-5">
          <svg class="home-trial-sweep" aria-hidden="true" focusable="false">
            <rect x="1.25" y="1.25" rx="10" pathLength="100" />
          </svg>
          <h2 id="home-trial-title" class="flex items-center gap-2 text-lg font-bold">
            <span class="grid h-8 w-8 shrink-0 place-items-center rounded-lg bg-amber-200/15 text-amber-200">
              <Icon name="gift" size="md" aria-hidden="true" />
            </span>
            {{ t('home.publicCatalog.trialTitle') }}
          </h2>
          <p class="mt-2 text-sm leading-relaxed text-indigo-100/85">{{ t('home.publicCatalog.trialNotice') }}</p>
          <p class="mt-1 text-sm leading-relaxed">
            {{ t('home.publicCatalog.trialContactPrefix') }}
            <strong class="font-mono text-base font-bold text-amber-100 select-all">{{ t('auth.wechatGroupContactId') }}</strong>{{ t('home.publicCatalog.trialContactSuffix') }}
          </p>
          <div class="mt-3 flex flex-wrap gap-2">
            <button type="button" class="min-h-9 rounded-lg bg-amber-200 px-3 text-sm font-bold text-slate-950 hover:bg-amber-100 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-amber-100" @click="openTrialSupport">
              {{ t('support.claimTrial') }}
            </button>
            <button type="button" class="inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-indigo-300/35 px-3 text-sm font-semibold hover:bg-white/10 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-amber-100" @click="copyToClipboard(t('auth.wechatGroupContactId'))">
              <Icon name="copy" size="sm" aria-hidden="true" /> {{ t('home.publicCatalog.copyWeChat') }}
            </button>
          </div>
        </section>
      </div>
    </section>

    <div class="mt-5 grid items-start gap-5 lg:grid-cols-[minmax(0,1fr)_minmax(19rem,0.44fr)]">
      <section id="home-models" tabindex="-1" data-testid="home-models" aria-labelledby="home-models-title" class="home-panel min-w-0 overflow-hidden">
        <div class="p-4 sm:p-5">
          <div class="flex flex-wrap items-start justify-between gap-x-3 gap-y-2">
            <div>
              <h2 id="home-models-title" class="text-lg font-bold">{{ t('home.publicCatalog.modelsTitle') }}</h2>
              <p class="mt-1 text-sm text-slate-600 dark:text-dark-300">{{ t('home.publicCatalog.priceHint') }}</p>
            </div>
            <div class="flex flex-wrap gap-2">
              <router-link v-if="showChannelStatus" to="/channel-status" class="public-home-action public-home-action--violet">
                {{ t('nav.channelStatus') }} <Icon name="chevronRight" size="sm" aria-hidden="true" />
              </router-link>
              <router-link to="/model-factory" class="public-home-action public-home-action--blue">
                {{ t('home.publicCatalog.fullPricing') }} <Icon name="chevronRight" size="sm" aria-hidden="true" />
              </router-link>
            </div>
          </div>
          <ModelBillingNotice class="mt-3" />
          <div class="mt-4 flex items-center gap-2">
            <label class="relative min-w-0 flex-1 sm:max-w-xs">
              <span class="sr-only">{{ t('home.publicCatalog.search') }}</span>
              <Icon name="search" size="sm" class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-slate-500 dark:text-dark-300" aria-hidden="true" />
              <input v-model="query" type="search" class="input w-full pl-9 text-sm" :placeholder="t('home.publicCatalog.search')" />
            </label>
            <button
              type="button" class="btn btn-secondary shrink-0 px-2.5"
              :aria-label="t('home.publicCatalog.refresh')" :title="t('home.publicCatalog.refresh')"
              :disabled="catalogState === 'loading'" @click="loadCatalog"
            ><Icon name="refresh" size="md" aria-hidden="true" /></button>
          </div>
        </div>

        <p v-if="catalogState !== 'ready' || !filteredRows.length" role="status" class="border-t border-slate-100 px-5 py-8 text-center text-sm text-slate-600 dark:border-dark-800 dark:text-dark-300">
          {{ t(catalogState === 'loading' ? 'common.loading' : catalogState === 'error' ? 'modelPlaza.loadFailed' : query.trim() ? 'home.publicCatalog.noMatches' : 'home.publicCatalog.noModels') }}
        </p>
        <template v-else>
          <table class="w-full table-fixed text-left text-sm">
            <thead class="border-y border-slate-200 bg-slate-50 text-xs text-slate-600 dark:border-dark-700 dark:bg-dark-800/60 dark:text-dark-300">
              <tr>
                <th scope="col" class="w-[42%] py-2.5 pl-4 pr-2 sm:pl-5">{{ t('home.publicCatalog.model') }}</th>
                <th scope="col" class="w-[33%] px-2 py-2.5">{{ t('home.publicCatalog.price') }}</th>
                <th scope="col" class="w-[25%] py-2.5 pl-1 pr-3 sm:pr-5">{{ t('home.publicCatalog.status') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-slate-100 dark:divide-dark-800">
              <tr v-for="{ model, group, price, key } in pagedRows" :key="key">
                <td class="py-3 pl-4 pr-2 align-top sm:pl-5">
                  <code class="block font-semibold leading-snug [overflow-wrap:anywhere]">{{ model.name }}</code>
                  <span class="mt-1 block text-xs leading-snug text-slate-600 [overflow-wrap:anywhere] dark:text-dark-300">
                    {{ platformLabel(model.platform) }} · {{ group.name }}<template v-if="group.subscription_type === 'subscription'"> · {{ t('home.publicCatalog.subscription') }}</template>
                  </span>
                </td>
                <td class="px-2 py-3 align-top">
                  <template v-if="price?.kind === 'token'">
                    <span class="flex flex-wrap gap-x-2 gap-y-0.5 text-xs leading-snug">
                      <span v-if="price.input" class="[overflow-wrap:anywhere]">{{ t('modelPlaza.table.input') }} <strong class="font-mono">{{ price.input }}</strong></span>
                      <span v-if="price.output" class="[overflow-wrap:anywhere]">{{ t('modelPlaza.table.output') }} <strong class="font-mono">{{ price.output }}</strong></span>
                    </span>
                    <span class="mt-1 block text-xs leading-snug text-slate-600 dark:text-dark-300">
                      {{ t('home.publicCatalog.perMillion') }}<template v-if="price.tiered"> · {{ t('home.publicCatalog.baseTier') }}</template>
                    </span>
                  </template>
                  <template v-else-if="price?.kind === 'request'">
                    <span class="font-mono text-xs font-semibold">{{ price.amount }}</span>
                    <span class="mt-1 block text-xs leading-snug text-slate-600 dark:text-dark-300">
                      {{ t(price.image ? 'home.publicCatalog.perImage' : 'home.publicCatalog.perRequest') }}<template v-if="price.varies"> · {{ t('home.publicCatalog.from') }}</template>
                    </span>
                  </template>
                  <span v-else class="text-xs text-slate-600 dark:text-dark-300">{{ t('home.publicCatalog.noPrice') }}</span>
                </td>
                <td class="py-3 pl-1 pr-3 align-top sm:pr-5">
                  <span class="inline-flex max-w-full items-start gap-1.5 rounded-md px-1.5 py-1 text-xs font-medium leading-tight [overflow-wrap:anywhere] sm:px-2" :class="statusAppearance[statusKey(model)]">
                    <span class="my-0.5 h-1.5 w-1.5 shrink-0 rounded-full bg-current" aria-hidden="true"></span>
                    {{ t(`home.publicCatalog.${statusKey(model)}`) }}
                  </span>
                </td>
              </tr>
            </tbody>
          </table>
          <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 border-t border-slate-200 px-4 py-2.5 text-xs text-slate-600 dark:border-dark-800 dark:text-dark-300 sm:px-5">
            <span aria-live="polite">{{ t('home.publicCatalog.results', { start: start + 1, end: start + pagedRows.length, total: filteredRows.length }) }}</span>
            <div v-if="lastPage > 1" class="flex items-center gap-1.5">
              <button type="button" class="btn btn-secondary h-8 w-8 p-0" :disabled="page === 1" :aria-label="t('home.publicCatalog.previous')" @click="page--">
                <Icon name="chevronLeft" size="sm" aria-hidden="true" />
              </button>
              <button type="button" class="btn btn-secondary h-8 w-8 p-0" :disabled="page === lastPage" :aria-label="t('home.publicCatalog.next')" @click="page++">
                <Icon name="chevronRight" size="sm" aria-hidden="true" />
              </button>
            </div>
          </div>
        </template>
        <p class="border-t border-slate-100 px-4 py-3 text-xs leading-relaxed text-slate-600 dark:border-dark-800 dark:text-dark-300 sm:px-5">
          {{ t('home.publicCatalog.statusHint') }}
        </p>
      </section>

      <aside class="grid min-w-0 gap-5 md:grid-cols-2 lg:grid-cols-1">
        <section id="home-announcements" tabindex="-1" data-testid="home-announcements" aria-labelledby="home-news-title" class="home-panel min-w-0 p-4 sm:p-5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 id="home-news-title" class="flex items-center gap-2 text-base font-bold">
              <Icon name="bell" size="md" class="home-link" aria-hidden="true" /> {{ t('home.publicCatalog.newsTitle') }}
            </h2>
            <button type="button" data-testid="home-all-announcements" class="public-home-action public-home-action--blue" aria-haspopup="dialog" @click="openAllAnnouncements">
              {{ t('home.publicCatalog.viewAllNews') }} <Icon name="chevronRight" size="sm" aria-hidden="true" />
            </button>
          </div>
          <p v-if="newsState !== 'ready' || !announcements.length" role="status" class="mt-3 text-sm leading-relaxed text-slate-600 dark:text-dark-300">
            {{ t(newsState === 'loading' ? 'common.loading' : newsState === 'error' ? 'home.publicCatalog.newsFailed' : 'home.publicCatalog.newsEmpty') }}
          </p>
          <button v-if="newsState === 'error'" type="button" class="home-link mt-2 text-sm font-semibold hover:underline" @click="loadAnnouncements">{{ t('home.publicCatalog.retry') }}</button>
          <ul v-if="newsState === 'ready' && announcements.length" class="mt-2 divide-y divide-slate-100 dark:divide-dark-800">
            <li v-for="item in announcements" :key="item.id">
              <button type="button" class="group flex w-full items-center gap-2 py-2.5 text-left" @click="selectedAnnouncement = item">
                <span class="min-w-0 flex-1">
                  <span class="block text-sm font-medium [overflow-wrap:anywhere] group-hover:underline">{{ item.title }}</span>
                  <time :datetime="item.published_at" class="mt-0.5 block text-xs text-slate-600 dark:text-dark-300">{{ newsDate(item.published_at) }}</time>
                </span>
                <Icon name="chevronRight" size="sm" class="home-link shrink-0" aria-hidden="true" />
              </button>
            </li>
          </ul>
        </section>

        <section id="home-guide" tabindex="-1" aria-labelledby="home-guide-title" class="home-panel min-w-0 p-4 sm:p-5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 id="home-guide-title" class="flex items-center gap-2 text-base font-bold">
              <Icon name="book" size="md" class="home-link" aria-hidden="true" /> {{ t('home.publicCatalog.guideTitle') }}
            </h2>
            <a v-if="docUrl" :href="docUrl" target="_blank" rel="noopener noreferrer" class="public-home-action public-home-action--violet">
              {{ t('home.publicCatalog.openManual') }} <Icon name="chevronRight" size="sm" aria-hidden="true" />
            </a>
          </div>
          <ol class="mt-3 list-decimal space-y-1 pl-5 text-sm leading-relaxed text-slate-600 marker:font-semibold marker:text-indigo-700 dark:text-dark-300 dark:marker:text-indigo-300">
            <li>{{ t('home.publicCatalog.stepKey') }}</li>
            <li>{{ t('home.publicCatalog.stepConnect') }}</li>
            <li>{{ t('home.publicCatalog.stepModel') }}</li>
          </ol>
          <div v-if="apiBaseUrl" class="mt-3 rounded-lg border border-slate-200 bg-slate-50 px-2.5 py-2 dark:border-dark-700 dark:bg-dark-950/50">
            <p class="text-[11px] font-semibold text-slate-600 dark:text-dark-300">{{ t('home.publicCatalog.apiAddress') }}</p>
            <div class="mt-0.5 flex items-center gap-1">
              <code class="flex-1 text-xs [overflow-wrap:anywhere]">{{ apiBaseUrl }}</code>
              <button type="button" class="home-link shrink-0 rounded p-1" :aria-label="t('common.copy')" :title="t('common.copy')" @click="copyToClipboard(apiBaseUrl)">
                <Icon name="copy" size="sm" aria-hidden="true" />
              </button>
            </div>
          </div>
        </section>
      </aside>
    </div>

    <BaseDialog :show="showAllAnnouncements || selectedAnnouncement !== null" :title="selectedAnnouncement?.title ?? t('home.publicCatalog.allNewsTitle')" width="wide" @close="closeAnnouncements">
      <template v-if="selectedAnnouncement">
        <button v-if="showAllAnnouncements" ref="backToAnnouncements" type="button" data-testid="home-back-to-announcements" class="public-home-action public-home-action--blue mb-4" @click="backToAllAnnouncements">
          <Icon name="chevronLeft" size="sm" aria-hidden="true" /> {{ t('home.publicCatalog.backToNews') }}
        </button>
        <time :datetime="selectedAnnouncement.published_at" class="mb-4 block text-sm text-slate-600 dark:text-dark-300">{{ newsDate(selectedAnnouncement.published_at) }}</time>
        <div class="markdown-body min-w-0 [overflow-wrap:anywhere]" v-html="announcementBody"></div>
      </template>
      <template v-else-if="showAllAnnouncements">
        <p v-if="allNewsState !== 'ready' || !allAnnouncements.length" role="status" class="text-sm text-slate-600 dark:text-dark-300">
          {{ t(allNewsState === 'loading' ? 'common.loading' : allNewsState === 'error' ? 'home.publicCatalog.newsFailed' : 'home.publicCatalog.newsEmpty') }}
        </p>
        <button v-if="allNewsState === 'error'" type="button" class="home-link mt-2 text-sm font-semibold hover:underline" @click="openAllAnnouncements">{{ t('home.publicCatalog.retry') }}</button>
        <ul v-if="allNewsState === 'ready'" ref="allNewsList" class="divide-y divide-slate-100 dark:divide-dark-800">
          <li v-for="item in allAnnouncements" :key="item.id">
            <button type="button" :data-announcement-id="item.id" class="group flex w-full items-center gap-2 rounded px-2 py-3 text-left hover:bg-slate-50 dark:hover:bg-dark-800" @click="openAnnouncementFromList(item)">
              <span class="min-w-0 flex-1">
                <span class="block text-sm font-semibold [overflow-wrap:anywhere] group-hover:underline">{{ item.title }}</span>
                <time :datetime="item.published_at" class="mt-0.5 block text-xs text-slate-600 dark:text-dark-300">{{ newsDate(item.published_at) }}</time>
              </span>
              <Icon name="chevronRight" size="sm" class="home-link shrink-0" aria-hidden="true" />
            </button>
          </li>
        </ul>
      </template>
    </BaseDialog>
  </main>
</template>

<script setup lang="ts">
import { computed, inject, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore } from '@/stores'
import { isSidebarPageHidden, resolvePersonalVisibility } from '@/utils/sidebarMenu'
import { listPublic, type PublicAnnouncement } from '@/api/announcements'
import { getModelFactory } from '@/api/modelFactory'
import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import ModelBillingNotice from '@/components/modelPlaza/ModelBillingNotice.vue'
import { useClipboard } from '@/composables/useClipboard'
import { renderAnnouncementMarkdown } from '@/utils/announcementMarkdown'
import { platformLabel } from '@/utils/platformColors'
import { formatScaled, resolveIntervalPrices } from '@/utils/pricing'
import '@/styles/announcement-markdown.css'
import { openTrialSupport } from '@/components/support/notifications'
import { trialEligibilityKey } from '@/components/support/trialEligibility'
import { BILLING_MODE_IMAGE, BILLING_MODE_TOKEN, BILLING_MODE_VIDEO } from '@/constants/channel'

defineProps<{ siteName: string; docUrl: string; apiBaseUrl: string; dashboardPath: string }>()

const { t, locale } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const showChannelStatus = computed(() => !isSidebarPageHidden('/channel-status', resolvePersonalVisibility(appStore.cachedPublicSettings?.sidebar_personal_visibility), authStore.isAdmin ? 'admin' : 'user'))
const { copyToClipboard } = useClipboard()
const canClaimTrial = inject(trialEligibilityKey, undefined)?.canClaim ?? true

type LoadState = 'loading' | 'ready' | 'error'
const requestScope = new AbortController()
const catalogState = ref<LoadState>('loading')
const newsState = ref<LoadState>('loading')
const allNewsState = ref<LoadState>('loading')
const groups = ref<ModelPlazaGroup[]>([])
const announcements = ref<PublicAnnouncement[]>([])
const allAnnouncements = ref<PublicAnnouncement[]>([])
const showAllAnnouncements = ref(false)
const allNewsList = ref<HTMLElement | null>(null)
const backToAnnouncements = ref<HTMLButtonElement | null>(null)
const selectedAnnouncement = ref<PublicAnnouncement | null>(null)
const announcementBody = computed(() => selectedAnnouncement.value ? renderAnnouncementMarkdown(selectedAnnouncement.value.content) : '')
const newsFormatter = computed(() => new Intl.DateTimeFormat(locale?.value, { dateStyle: 'medium' }))

function newsDate(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '' : newsFormatter.value.format(date)
}

let highlightedPanel: HTMLElement | null = null
let highlightTimer: ReturnType<typeof setTimeout> | undefined

function clearPanelHighlight() {
  clearTimeout(highlightTimer)
  highlightedPanel?.classList.remove('home-panel-highlight')
  highlightedPanel = null
}

function highlightPanel(event: MouseEvent) {
  if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return
  const link = event.currentTarget as HTMLAnchorElement
  const target = link.closest('main')?.querySelector<HTMLElement>(link.hash)
  if (!target) return
  const replay = target === highlightedPanel
  clearPanelHighlight()
  // 保留原生锚点定位；连续点击同一个入口时重新播放高亮。
  if (replay) void target.offsetWidth
  target.classList.add('home-panel-highlight')
  highlightedPanel = target
  highlightTimer = setTimeout(clearPanelHighlight, 2200)
}

async function loadCatalog() {
  catalogState.value = 'loading'
  try {
    const data = await getModelFactory({ signal: requestScope.signal })
    if (requestScope.signal.aborted) return
    groups.value = data.groups
    catalogState.value = 'ready'
  } catch {
    if (!requestScope.signal.aborted) catalogState.value = 'error'
  }
}

async function loadAnnouncements() {
  newsState.value = 'loading'
  try {
    const data = await listPublic({ signal: requestScope.signal })
    if (requestScope.signal.aborted) return
    announcements.value = data
    newsState.value = 'ready'
  } catch {
    if (!requestScope.signal.aborted) newsState.value = 'error'
  }
}

async function openAllAnnouncements() {
  showAllAnnouncements.value = true
  allNewsState.value = 'loading'
  try {
    const data = await listPublic({ all: true, signal: requestScope.signal })
    if (requestScope.signal.aborted) return
    allAnnouncements.value = data
    allNewsState.value = 'ready'
  } catch {
    if (!requestScope.signal.aborted) allNewsState.value = 'error'
  }
}

async function openAnnouncementFromList(item: PublicAnnouncement) {
  selectedAnnouncement.value = item
  await nextTick()
  backToAnnouncements.value?.focus()
}

async function backToAllAnnouncements() {
  const id = selectedAnnouncement.value?.id
  selectedAnnouncement.value = null
  await nextTick()
  allNewsList.value?.querySelector<HTMLButtonElement>(`[data-announcement-id="${id}"]`)?.focus()
}

function closeAnnouncements() {
  selectedAnnouncement.value = null
  showAllAnnouncements.value = false
}

onMounted(() => {
  void loadCatalog()
  void loadAnnouncements()
})
onUnmounted(() => {
  requestScope.abort()
  clearPanelHighlight()
})

const statusAppearance = {
  schedulable: 'bg-emerald-50 text-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-300',
  unavailable: 'bg-amber-50 text-amber-900 dark:bg-amber-950/60 dark:text-amber-200',
  unknown: 'bg-slate-100 text-slate-700 dark:bg-dark-800 dark:text-dark-200'
}

function statusKey(model: PlazaModel) {
  return model.availability === 'schedulable' || model.availability === 'unavailable' ? model.availability : 'unknown'
}

function summarizePrice(model: PlazaModel, group: ModelPlazaGroup) {
  const pricing = model.pricing
  if (!pricing) return null
  const intervals = pricing.intervals ?? []

  if (!pricing.billing_mode || pricing.billing_mode === BILLING_MODE_TOKEN) {
    const baseTier = intervals.reduce<(typeof intervals)[number] | undefined>(
      (lowest, tier) => (!lowest || tier.min_tokens < lowest.min_tokens) ? tier : lowest, undefined
    )
    const base = baseTier ? resolveIntervalPrices(baseTier, pricing) : pricing
    const input = base.input_price == null ? null : formatScaled(base.input_price * group.rate_multiplier, 1_000_000)
    const output = base.output_price == null ? null : formatScaled(base.output_price * group.rate_multiplier, 1_000_000)
    return input || output ? { kind: 'token' as const, input, output, tiered: intervals.length > 1 } : null
  }

  const image = pricing.billing_mode === BILLING_MODE_IMAGE
  const video = pricing.billing_mode === BILLING_MODE_VIDEO
  const rate = image && group.image_rate_independent ? group.image_rate_multiplier
    : video && group.video_rate_independent ? Math.max(0, group.video_rate_multiplier) : group.rate_multiplier
  const prices = intervals.flatMap(tier => tier.per_request_price == null ? [] : [tier.per_request_price])
  if (!prices.length && pricing.per_request_price != null) prices.push(pricing.per_request_price)
  if (!prices.length) return null
  const lowest = Math.min(...prices)
  return { kind: 'request' as const, amount: formatScaled(lowest * rate, 1), varies: prices.some(value => value !== lowest), image }
}

const query = ref('')
const page = ref(1)
const pageSize = 5
const rows = computed(() => groups.value.flatMap(group => group.models.map(model => ({
  model, group,
  key: `${group.id}:${model.platform}:${model.name}`,
  price: summarizePrice(model, group)
}))))
const filteredRows = computed(() => {
  const term = query.value.trim().toLowerCase()
  if (!term) return rows.value
  return rows.value.filter(({ model, group }) => `${model.name} ${model.platform} ${platformLabel(model.platform)} ${group.name}`.toLowerCase().includes(term))
})
const lastPage = computed(() => Math.max(1, Math.ceil(filteredRows.value.length / pageSize)))
const start = computed(() => (page.value - 1) * pageSize)
const pagedRows = computed(() => filteredRows.value.slice(start.value, start.value + pageSize))

watch(query, () => { page.value = 1 })
watch(lastPage, (last) => { page.value = Math.min(page.value, last) })
</script>

<style scoped>
.home-intro {
  background-image: radial-gradient(ellipse at 100% 10%, rgb(77 71 176 / 58%), transparent 65%);
}
.home-intro::after {
  content: '';
  position: absolute;
  inset: 0;
  z-index: -1;
  background-image: radial-gradient(circle, rgb(199 210 254 / 30%) 1px, transparent 1.4px);
  background-size: 16px 16px;
  mask-image: linear-gradient(105deg, transparent 45%, #000 100%);
}
.home-trial {
  border-color: rgb(252 211 77 / 58%);
  background:
    radial-gradient(ellipse at 0 0, rgb(251 191 36 / 16%), transparent 65%),
    linear-gradient(135deg, #252342, #111827 76%);
  box-shadow: 0 0 22px rgb(251 191 36 / 12%);
}
.home-trial-sweep {
  display: none;
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  pointer-events: none;
}
@media (prefers-reduced-motion: no-preference) {
  .home-trial-sweep {
    display: block;
  }
  .home-trial-sweep rect {
    width: calc(100% - 2.5px);
    height: calc(100% - 2.5px);
    fill: none;
    stroke: #fef3c7;
    stroke-width: 2px;
    stroke-linecap: round;
    /* 按完整周长循环，卡片大小变化时高光仍绕四边一整圈。 */
    stroke-dasharray: 9 91;
    animation: trial-edge-sweep 5s linear infinite;
  }
  @keyframes trial-edge-sweep {
    from { stroke-dashoffset: 0; }
    to { stroke-dashoffset: -100; }
  }
}
.home-panel {
  @apply scroll-mt-5 rounded-xl border border-slate-200 bg-white dark:border-dark-800 dark:bg-dark-900;
  --home-panel-glow: #818cf8;
}

:global(.dark) .home-panel {
  --home-panel-glow: #a5b4fc;
}

.home-panel-highlight {
  box-shadow: 0 0 0 2px var(--home-panel-glow);
}

@media (prefers-reduced-motion: no-preference) {
  .home-panel-highlight {
    animation: home-panel-highlight 1.1s ease-out 2;
  }
  @keyframes home-panel-highlight {
    from { box-shadow: 0 0 0 3px var(--home-panel-glow); }
    to { box-shadow: 0 0 0 5px transparent; }
  }
}
.home-intro-link {
  @apply inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-indigo-200/30 bg-white/10 px-3 py-1.5 text-sm font-semibold text-indigo-50 hover:border-indigo-200/60 hover:bg-white/20 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-indigo-200;
}

.home-link {
  @apply text-indigo-800 hover:text-indigo-950 dark:text-indigo-300 dark:hover:text-indigo-200;
}
</style>

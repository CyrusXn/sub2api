<script setup lang="ts">
import './supportControls.css'
import { computed, inject, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useAppStore } from '@/stores/app'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import SupportComposerExtras from './SupportComposerExtras.vue'
import SupportMessages from './SupportMessages.vue'
import SupportNotificationButton from './SupportNotificationButton.vue'
import SupportTrialDialog from './SupportTrialDialog.vue'
import { SupportError, visitorSupport, type SupportDetail, type SupportMessage } from '@/api/support'
import { newStaffMessageIDs, notifySupport, readSupportValue, supportChatEvent, supportEvent, writeSupportValue } from './notifications'
import { beginTrialIntent, consumeTrialIntent, handleSendEnter, unreadBadge } from './interactions'
import { useSupportImage } from './useSupportImage'
import { useSupportMessageDraft } from './useSupportMessageDraft'
import { useSupportLauncherDrag } from './useSupportLauncherDrag'
import { createTrialEligibility, trialEligibilityKey } from './trialEligibility'

const props = defineProps<{ showLauncher: boolean; docUrl?: string; userId?: number; visitorName?: string }>()
const { t } = useI18n()
const router = useRouter()
const appStore = useAppStore()
const { canClaim, refresh: refreshTrialEligibility, resolve: resolveTrialEligibility } = inject(trialEligibilityKey, undefined) ?? createTrialEligibility(() => props.userId)
const open = ref(false)
const { launcher, launcherStyle, holding, dragging, startDrag, moveDrag, endDrag, preventDragClick } =
  useSupportLauncherDrag<HTMLButtonElement>(computed(() => `support:visitor-position:${props.userId ?? 'guest'}`))
function openLauncher(event: MouseEvent) {
  preventDragClick(event)
  if (event.defaultPrevented) return
  openChat()
}
function openChat() {
  if (!props.showLauncher) return
  if (parkedUnread.value && parkedHuman.value && !human.value) {
    if (busy.value) { deferredLauncher = true; return }
    openHuman()
  }
  open.value = true
}
const trial = ref(false)
const tokenKey = props.userId ? `token:${props.userId}` : 'token'
const token = ref(readSupportValue(tokenKey))
const parkedHuman = ref(readSupportValue(`${tokenKey}:human`))
const detail = ref<SupportDetail>()
const status = ref<Awaited<ReturnType<typeof visitorSupport.status>>>()
const message = ref('')
const pending = ref<{ body: string; images?: File[] }>()
const recentImage = ref<{ id: number; files: File[] }>()
const { images, imageInvalid, paste, remove, clear: clearImages } = useSupportImage()
const { composer, quote, draftError, clearQuote, cite, sendBody, reedit, reedited, cancelReedit, takeDraft } = useSupportMessageDraft(message, images, () => token.value)
function reeditMessage(original: SupportMessage) {
  const current = token.value
  if (busy.value || !current) return
  void reedit(original, index => visitorSupport.image(current, original.id, index))
}
async function recallMessage(original: SupportMessage) {
  const current = token.value
  if (busy.value || !current || original.role !== 'visitor' || original.recalled) return
  busy.value = true
  revision++
  error.value = ''
  try {
    await visitorSupport.recall(current, original.id)
    if (mounted && token.value === current && detail.value) {
      const snapshot = detail.value
      detail.value = { ...snapshot, messages: snapshot.messages.map(item => item.id === original.id ? { ...item, recalled: true } : item) }
    }
  } catch {
    if (mounted && token.value === current) error.value = 'recallFailed'
  } finally { busy.value = false }
}
const quickQuestions = ['gpt', 'claude', 'pricing', 'connect', 'trial'] as const
function useQuickQuestion(key: typeof quickQuestions[number]) {
  void perform('message', t(`support.quickQuestions.${key}`))
}
const error = ref('')
const busy = ref(false)
const aiRequest = ref<AbortController>()
let restoreUnsentAI: (() => void) | undefined
const loaded = ref(false)
const unread = ref(0)
const parkedUnread = ref(0)
const unreadCount = computed(() => unread.value + parkedUnread.value)
const openingParkedHuman = ref(false)
const human = computed(() => detail.value ? detail.value.mode === 'human' : openingParkedHuman.value)
const responding = computed(() => pending.value && !human.value && status.value?.ai_enabled ? 'thinking' : undefined)
const clearedInPage = ref<Record<number, number>>({})
const clearTarget = ref<{ id: number; through: number }>()
const confirmImageHandoff = ref(false)
const historyLoading = computed(() => !!token.value && !loaded.value)
const visibleMessages = computed(() => {
  const value = detail.value
  if (!value) return []
  const through = clearedThrough(value.id)
  return value.messages.filter(item => item.role !== 'system' && item.id > through)
})
const latestAIId = computed(() => human.value ? undefined : [...visibleMessages.value].reverse().find(item => item.role === 'assistant')?.id)
const canClearHistory = computed(() => !busy.value && !historyLoading.value && visibleMessages.value.length > 0)
const imageNeedsHandoff = computed(() => !human.value && images.value.length > 0)
let seenInPage: { conversation: number; message: number } | undefined
const confirmedStaffIds = new Map<number, number>()
const sendingReceipts = new Set<number>()
let poll: ReturnType<typeof setInterval> | undefined
let polling = false
let mounted = false
let revision = 0
let deferredLauncher = false
watch(busy, value => {
  if (value || !deferredLauncher) return
  deferredLauncher = false
  if (!props.showLauncher) return
  if (parkedUnread.value && parkedHuman.value && !human.value) openHuman()
  open.value = true
})

function isReadingConversation() {
  return open.value && document.visibilityState === 'visible' && document.hasFocus()
}

function clearedThrough(id: number) {
  return Math.max(clearedInPage.value[id] || 0, Number(readSupportValue(`visitor-cleared:${id}`)) || 0)
}

function openClearHistory() {
  if (!detail.value || !canClearHistory.value) return
  // 以打开确认框时的历史为界，保留确认期间新到的回复，不更换会话。
  clearTarget.value = { id: detail.value.id, through: Math.max(...visibleMessages.value.map(item => item.id)) }
}

function clearHistory() {
  const target = clearTarget.value
  clearTarget.value = undefined
  if (!open.value || !target || target.id !== detail.value?.id || !canClearHistory.value) return
  const through = Math.max(target.through, clearedThrough(target.id))
  clearedInPage.value[target.id] = through
  writeSupportValue(`visitor-cleared:${target.id}`, String(through))
  unread.value = newStaffMessageIDs(detail.value.messages, seenThrough(target.id), isReadingConversation()).length
}

function seenThrough(id: number) {
  return Math.max(clearedThrough(id), seenInPage?.conversation === id ? seenInPage.message : 0, Number(readSupportValue(`visitor-seen:${id}`)) || 0)
}

function apply(value: SupportDetail) {
  detail.value = value
  openingParkedHuman.value = false
  const seen = seenThrough(value.id)
  const visible = isReadingConversation()
  const unseen = newStaffMessageIDs(value.messages, seen, visible)
  const fresh = unseen.at(-1)
  if (fresh) {
    notifySupport(`visitor:${value.id}:${fresh}`, t('support.title'), t('support.newReply'))
  }
  unread.value = unseen.length
  if (visible) acknowledge()
}

function acknowledge() {
  if (detail.value && isReadingConversation()) {
    const last = newStaffMessageIDs(detail.value.messages, seenThrough(detail.value.id)).at(-1)
    if (last) {
      seenInPage = { conversation: detail.value.id, message: last }
      writeSupportValue(`visitor-seen:${detail.value.id}`, String(last))
    }
    unread.value = 0
    const current = detail.value
    const staffId = Math.max(0, ...visibleMessages.value.filter(item => item.role === 'staff').map(item => item.id))
    if (current.mode === 'human' && token.value && staffId > (confirmedStaffIds.get(current.id) ?? 0) && !sendingReceipts.has(current.id)) {
      sendingReceipts.add(current.id)
      // 只回执当前显示的人工历史，不使用本地已读或清空聊天记录的游标。
      void visitorSupport.markRead(token.value, staffId).then(() => {
        confirmedStaffIds.set(current.id, staffId)
      }).catch(() => {
        // 回执失败不打断聊天；下次打开或轮询时重试。
      }).finally(() => sendingReceipts.delete(current.id))
    }
  }
}

async function sync(showError = false) {
  if (!mounted || busy.value || polling) return
  const current = token.value
  const parked = parkedHuman.value
  if (!open.value && !current && !parked) return
  const wasOpen = open.value
  const version = revision
  polling = true
  try {
    await Promise.all([
      wasOpen ? visitorSupport.status().then(value => { if (mounted) status.value = value }).catch(err => {
        if (mounted && open.value && revision === version && err instanceof SupportError && err.status === 404) {
          status.value = undefined
          error.value = 'notAvailableHere'
        }
      }) : undefined,
      current ? visitorSupport.detail(current).then(value => {
        if (mounted && current === token.value && revision === version) {
          apply(value)
          loaded.value = true
        }
      }) : undefined,
      parked ? visitorSupport.detail(parked).then(value => {
        if (!mounted || parked !== parkedHuman.value) return
        const unseen = newStaffMessageIDs(value.messages, seenThrough(value.id))
        const fresh = unseen.at(-1)
        parkedUnread.value = unseen.length
        if (fresh) notifySupport(`visitor:${value.id}:${fresh}`, t('support.title'), t('support.newReply'))
      }).catch(err => {
        if (mounted && parked === parkedHuman.value && err instanceof SupportError && err.conversationExpired) setParked('')
      }) : undefined,
    ])
  } catch (err) {
    if (!mounted || current !== token.value || revision !== version) return
    if (err instanceof SupportError && err.conversationExpired) {
      restart()
      error.value = 'expired'
    } else if (showError) error.value = supportErrorKey(err)
  } finally {
    polling = false
    if ((!wasOpen && open.value) || current !== token.value) void sync(open.value)
  }
}

async function tokenForWrite(signal?: AbortSignal) {
  signal?.throwIfAborted()
  if (token.value) return token.value
  const result = await (props.userId ? visitorSupport.createAuthenticated(signal) : visitorSupport.create(signal))
  signal?.throwIfAborted()
  token.value = result.token
  writeSupportValue(tokenKey, result.token)
  return result.token
}

function supportErrorKey(err: unknown) {
  if (!(err instanceof SupportError)) return 'unavailable'
  if (err.reason === 'SUPPORT_AI_CONTENT_RESTRICTED') return 'restrictedQuestion'
  if (err.conversationExpired) return 'expired'
  if (err.status === 404) return 'notAvailableHere'
  if (err.status === 429) return 'rateLimited'
  if (err.status === 409) return 'full'
  return 'unavailable'
}

function stopAI() {
  if (!aiRequest.value) return
  aiRequest.value.abort()
  aiRequest.value = undefined
  restoreUnsentAI?.()
  restoreUnsentAI = undefined
  revision++
  pending.value = undefined
  busy.value = false
  // 问题可能已入库，只重读历史，不重发，也不锁住输入框等待刷新。
  if (token.value) {
    loaded.value = true
    void sync()
  }
}

async function perform(action: 'message' | 'general', quickText?: string) {
  if (busy.value || historyLoading.value || confirmImageHandoff.value) return
  if (action === 'message' && quickText == null && imageNeedsHandoff.value) {
    confirmImageHandoff.value = true
    return
  }
  const attachments = action === 'message' && quickText == null && human.value ? [...images.value] : []
  const body = action === 'message' ? sendBody((quickText ?? message.value).trim(), quickText == null) : ''
  if (action === 'message' && !body && !attachments.length) return
  if (body.length > 1600) { draftError.value = 'messageTooLong'; return }
  cancelReedit()
  busy.value = true
  revision++
  error.value = ''
  const writingToHuman = human.value
  const restoreDraft = action === 'message' && quickText == null ? takeDraft(clearImages) : undefined
  if (action === 'message') pending.value = { body, images: attachments }
  const previousToken = token.value
  let writing = false
  let refreshAfterFailure = false
  const allowAI = !writingToHuman && status.value?.ai_enabled === true
  const request = action === 'message' && !writingToHuman ? new AbortController() : undefined
  if (request) {
    aiRequest.value = request
    restoreUnsentAI = restoreDraft
  }
  const signal = request?.signal
  const write = (current: string) => action === 'message' ? (attachments.length ? visitorSupport.sendImage(current, attachments, body) :
    signal ? visitorSupport.send(current, body, allowAI, signal) : visitorSupport.send(current, body, allowAI)) :
    visitorSupport.handoff(current, 'general', '')
  try {
    // 人工接待使用新的会话；已存在的 AI 对话停在原处。
    if (action === 'general' && previousToken && !writingToHuman) {
      writeSupportValue(`${tokenKey}:ai`, previousToken)
      restart()
    }
    let current = await tokenForWrite(signal)
    signal?.throwIfAborted()
    let value: SupportDetail
    try {
      writing = true
      if (request) restoreUnsentAI = undefined
      value = await write(current)
    } catch (err) {
      // 只在服务端确认没有写入旧会话时重试；不把人工消息悄悄转给助手。
      if (!mounted || signal?.aborted || !previousToken || (action === 'message' && detail.value?.mode !== 'assistant') || !(err instanceof SupportError && err.conversationExpired)) throw err
      restart()
      current = await tokenForWrite(signal)
      signal?.throwIfAborted()
      value = await write(current)
    }
    if (!mounted || signal?.aborted || current !== token.value) return
    if (attachments.length && value.sent_image_id) recentImage.value = { id: value.sent_image_id, files: attachments }
    apply(value)
    loaded.value = true
  } catch (err) {
    if (!mounted || signal?.aborted) return
    restoreDraft?.()
    if (action === 'general' && previousToken && !writingToHuman) {
      if (mounted) restoreConversation(previousToken, true)
      writeSupportValue(`${tokenKey}:ai`, '')
    } else if (err instanceof SupportError && err.conversationExpired) restart()
    refreshAfterFailure = action === 'message' && writing && (!(err instanceof SupportError) || err.status >= 500)
    error.value = refreshAfterFailure ? 'sendFailed' : attachments.length && err instanceof SupportError && [400, 409, 413].includes(err.status) ? 'imageFailed' : supportErrorKey(err)
  } finally {
    if (!request || aiRequest.value === request) {
      aiRequest.value = undefined
      restoreUnsentAI = undefined
      pending.value = undefined
      busy.value = false
      if (mounted && token.value && (!loaded.value || refreshAfterFailure)) void sync()
    }
  }
}

function setParked(value: string) {
  parkedHuman.value = value
  parkedUnread.value = 0
  writeSupportValue(`${tokenKey}:human`, value)
}

function restoreConversation(value: string, keepDraft = false, isHuman = false) {
  restart()
  openingParkedHuman.value = isHuman
  token.value = value
  writeSupportValue(tokenKey, value)
  if (!keepDraft) { message.value = ''; clearImages() }
  if (value) { loaded.value = false; void sync(true) }
}

function openHuman() {
  if (busy.value) return
  if (!parkedHuman.value) { void perform('general'); return }
  writeSupportValue(`${tokenKey}:ai`, token.value)
  const parked = parkedHuman.value
  setParked('')
  restoreConversation(parked, imageNeedsHandoff.value, true)
}

function acceptImageHandoff() {
  confirmImageHandoff.value = false
  if (open.value && imageNeedsHandoff.value) openHuman()
}

function openAssistant() {
  setParked(token.value)
  restoreConversation(readSupportValue(`${tokenKey}:ai`))
  writeSupportValue(`${tokenKey}:ai`, '')
}

async function openTrial() {
  if (props.userId) {
    await refreshTrialEligibility()
    if (!mounted || !canClaim.value) return
    open.value = false
    trial.value = true
    return
  }
  open.value = false
  beginTrialIntent()
  appStore.showWarning(t('support.signInToClaim'))
  void router.push('/login')
}
function syncVisible() { if (document.visibilityState === 'visible') { acknowledge(); void sync(true) } }
function restart() {
  revision++
  loaded.value = false
  openingParkedHuman.value = false
  seenInPage = undefined
  recentImage.value = undefined
  token.value = ''; writeSupportValue(tokenKey, ''); detail.value = undefined; error.value = ''; unread.value = 0
}
watch(open, value => {
  if (value) { acknowledge(); void sync(true); void refreshTrialEligibility() }
  else {
    clearTarget.value = undefined
    confirmImageHandoff.value = false
  }
})
watch(() => props.showLauncher, value => { if (!value) open.value = false })
onMounted(() => {
  mounted = true
  if (props.userId && consumeTrialIntent()) void openTrial()
  window.addEventListener(supportEvent, openTrial)
  window.addEventListener(supportChatEvent, openChat)
  window.addEventListener('focus', syncVisible)
  document.addEventListener('visibilitychange', syncVisible)
  poll = setInterval(() => void sync(), 12000)
  void sync()
})
onUnmounted(() => {
  mounted = false
  aiRequest.value?.abort()
  clearInterval(poll)
  window.removeEventListener(supportEvent, openTrial)
  window.removeEventListener(supportChatEvent, openChat)
  window.removeEventListener('focus', syncVisible)
  document.removeEventListener('visibilitychange', syncVisible)
})
</script>

<template>
  <Teleport to="body">
    <button v-if="props.showLauncher" ref="launcher" type="button" aria-haspopup="dialog" :aria-expanded="open"
      :aria-label="unreadCount ? `${t('support.title')} · ${t('support.unreadMessages', { count: unreadCount })}` : t('support.title')"
      class="support-launcher fixed bottom-5 right-4 z-30 inline-flex h-12 min-w-12 touch-none select-none items-center justify-center gap-2 rounded-full px-2.5 text-sm font-bold focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-indigo-500 dark:focus-visible:outline-indigo-300 sm:bottom-6 sm:right-6 sm:px-4"
      :class="[dragging ? 'cursor-grabbing' : 'cursor-grab', { 'support-launcher-held': holding }]" :style="launcherStyle"
      @pointerdown="startDrag" @pointermove="moveDrag" @pointerup="endDrag" @pointercancel="endDrag" @lostpointercapture="endDrag" @click="openLauncher">
      <span class="support-launcher-track" aria-hidden="true" />
      <Icon name="chat" size="lg" aria-hidden="true" />
      <span class="hidden sm:inline">{{ t('support.title') }}</span>
      <span v-if="unreadCount" aria-hidden="true" class="support-unread-badge -right-1 -top-1 ring-2 ring-white dark:ring-dark-800">{{ unreadBadge(unreadCount) }}</span>
    </button>
  </Teleport>

  <BaseDialog :show="open" width="wide" :title="t(human ? 'support.humanMode' : 'support.title')" @close="open = false">
    <div class="flex h-[min(calc(95dvh-5.5rem),48rem)] flex-col gap-2 sm:h-[min(calc(90dvh-6.5rem),48rem)]">
      <div class="shrink-0 rounded-xl bg-indigo-50 px-3 py-2 text-sm leading-6 text-indigo-950 dark:bg-indigo-950/50 dark:text-indigo-100">
        <p class="flex flex-wrap items-center gap-x-2 font-bold">
          <span class="h-2 w-2 rounded-full" :class="status?.human_open ? 'bg-emerald-500' : 'bg-amber-500'" aria-hidden="true"></span>
          {{ t(status ? status.human_open ? 'support.onDuty' : 'support.offDuty' : 'support.hoursLabel') }}
          <span class="text-xs font-normal">{{ t('support.hours') }}</span>
        </p>
        <p v-if="status?.human_open === false" class="mt-1 text-sm font-semibold">{{ t('support.wechatAfterHours') }} <strong class="inline-block select-all rounded bg-[#FDE68A] px-1.5 font-mono text-amber-950">{{ t('auth.wechatGroupContactId') }}</strong></p>
      </div>
      <p v-if="!human && status?.ai_enabled === false" role="status" class="text-xs text-indigo-800 dark:text-indigo-200">{{ t('support.aiDisabled') }}</p>
      <div class="flex shrink-0 flex-wrap gap-1.5 text-xs font-semibold min-[480px]:flex-nowrap">
        <button v-if="!human" type="button" class="btn btn-primary support-nav-button" :disabled="busy || (!!token && !loaded)" @click="openHuman">
          {{ t('support.handoff') }}<span v-if="parkedUnread" class="!absolute right-1 top-1 h-1.5 w-1.5 rounded-full bg-amber-400" :aria-label="t('support.new')" />
        </button>
        <button v-else type="button" class="btn btn-primary support-nav-button" :disabled="busy" @click="openAssistant">{{ t('support.backToAI') }}</button>
        <RouterLink to="/model-factory" class="support-nav-button bg-indigo-100 text-indigo-900 hover:bg-indigo-200 dark:bg-indigo-900 dark:text-indigo-100 dark:hover:bg-indigo-800" @click="open = false">{{ t('modelFactory.title') }} <Icon name="chevronRight" size="sm" aria-hidden="true" /></RouterLink>
        <a v-if="docUrl" :href="docUrl" class="support-nav-button bg-indigo-100 text-indigo-900 hover:bg-indigo-200 dark:bg-indigo-900 dark:text-indigo-100 dark:hover:bg-indigo-800" target="_blank" rel="noopener noreferrer">{{ t('home.publicCatalog.manual') }} <Icon name="chevronRight" size="sm" aria-hidden="true" /></a>
        <button v-if="canClaim" type="button" class="support-nav-button !basis-auto bg-amber-200 font-bold text-amber-950 hover:bg-amber-300" :disabled="busy" @click="openTrial">{{ t('support.claimTrial') }}</button>
      </div>
      <SupportMessages :messages="visibleMessages" :conversation-id="detail?.id" :token="token" :human="human" :pending="pending" :recent-image="recentImage" :reedited="reedited" :responding="responding" :visitor-name="visitorName" :actions-disabled="busy || !loaded"
        :can-claim="canClaim" :manual-url="docUrl" class="flex-1 !min-h-28 rounded-xl border border-slate-200 dark:border-dark-700" @cite="cite($event, t('support.imageAlt'))" @reedit="reeditMessage" @recall="recallMessage" @navigate="open = false" @handoff="openHuman" @trial="openTrial">
        <template #after-message="{ message: item }">
          <div v-if="item.id === latestAIId" data-support-ai-note class="mt-1.5 max-w-[90%] rounded-lg border border-amber-200 bg-amber-50 px-2.5 py-1.5 text-xs leading-5 text-amber-950 dark:border-amber-700/60 dark:bg-amber-950/40 dark:text-amber-200">
            <i18n-t keypath="support.aiReplyNotice" tag="span" scope="global">
              <template #handoff><button type="button" class="support-chat-link" :disabled="busy || historyLoading" @click="openHuman">{{ t('support.aiReplyHandoff') }}</button></template>
            </i18n-t>
          </div>
        </template>
        <template #empty>
          <p v-if="historyLoading && !error" role="status" class="text-xs text-slate-500 dark:text-dark-300">{{ t('support.loading') }}</p>
          <div v-else-if="!historyLoading && !busy" class="mt-auto flex flex-col items-start gap-2" role="group" :aria-label="t('support.recommended')">
            <p class="pl-0.5 text-xs font-medium text-slate-500 dark:text-dark-300">{{ t('support.recommended') }}</p>
            <button v-for="key in quickQuestions" :key="key" :data-quick-question="key" type="button"
              class="max-w-full rounded-xl border border-slate-200 px-3 py-1.5 text-left text-sm leading-5 text-slate-800 transition-colors hover:border-indigo-300 hover:bg-indigo-50 hover:text-indigo-900 focus-visible:outline focus-visible:outline-2 focus-visible:outline-indigo-500 dark:border-dark-600 dark:text-dark-100 dark:hover:border-indigo-600 dark:hover:bg-indigo-950/50 dark:hover:text-indigo-100"
              @click="useQuickQuestion(key)">{{ t(`support.quickQuestions.${key}`) }}</button>
          </div>
        </template>
      </SupportMessages>
      <p v-if="error" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ t(`support.errors.${error}`) }} <button v-if="error === 'full'" type="button" class="underline" @click="restart">{{ t('support.restart') }}</button></p>
      <form class="shrink-0 space-y-2" @submit.prevent="perform('message')">
        <p class="text-xs leading-5 text-slate-500 dark:text-dark-300">{{ t(human ? 'support.humanPrivacy' : status?.ai_enabled ? 'support.aiPrivacy' : 'support.helpPrivacy') }}</p>
        <div class="rounded-xl border border-slate-200 bg-white focus-within:border-indigo-500 focus-within:ring-2 focus-within:ring-indigo-500/30 dark:border-dark-700 dark:bg-dark-900">
          <SupportComposerExtras :quote="quote" :images="images" :disabled="busy" @remove="remove" @clear-quote="clearQuote" />
          <textarea ref="composer" v-model="message" rows="2" maxlength="1600" class="input block min-h-12 resize-y !border-0 !bg-transparent !shadow-none !ring-0" aria-describedby="support-send-shortcuts" :aria-label="t('support.writeMessage')" :placeholder="t('support.writeMessageWithImage')" :readonly="busy || historyLoading" @paste="!busy && !historyLoading && paste($event)" @keydown.enter="handleSendEnter($event, () => perform('message'))" />
        </div>
        <p v-if="draftError" role="alert" class="text-xs text-red-700 dark:text-red-300">{{ t(`support.${draftError}`) }}</p>
        <p v-if="imageInvalid" role="alert" class="text-xs text-red-700 dark:text-red-300">{{ t('support.pasteImageInvalid') }}</p>
        <p v-if="imageNeedsHandoff" class="text-xs font-medium text-amber-800 dark:text-amber-300"><i18n-t keypath="support.imageNeedsHandoff" scope="global">
          <template #handoff><button type="button" data-support-image-handoff class="support-chat-link" :disabled="busy || historyLoading" @click="openHuman">{{ t('support.handoff') }}</button></template>
        </i18n-t></p>
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div class="space-y-1">
            <p id="support-send-shortcuts" class="text-slate-500 dark:text-dark-300">{{ t('support.sendShortcuts') }}</p>
            <SupportNotificationButton />
          </div>
          <div class="ml-auto flex items-center gap-2">
            <button type="button" class="btn btn-danger !px-3" :disabled="!canClearHistory" @click="openClearHistory">{{ t('support.clearHistory') }}</button>
            <button v-if="aiRequest" type="button" data-support-stop class="btn btn-danger" @click="stopAI">{{ t('support.stop') }}</button>
            <button v-else type="submit" class="btn btn-primary" :disabled="busy || historyLoading || (!message.trim() && !images.length)">{{ t('support.send') }}</button>
          </div>
        </div>
      </form>
    </div>
  </BaseDialog>
  <ConfirmDialog :show="!!clearTarget" :title="t('support.clearHistory')" :message="t('support.clearHistoryWarning')" :confirm-text="t('support.confirmClearHistory')" danger @cancel="clearTarget = undefined" @confirm="clearHistory" />
  <ConfirmDialog :show="confirmImageHandoff" :title="t('support.imageHandoffTitle')" :message="t('support.imageHandoffMessage')" :confirm-text="t('support.handoff')" @cancel="confirmImageHandoff = false" @confirm="acceptImageHandoff" />
  <SupportTrialDialog v-if="trial" @close="trial = false" @ineligible="resolveTrialEligibility" />
</template>

<style scoped>
.support-launcher {
  --launcher-track: #fff;
  --launcher-fill: linear-gradient(105deg, #e2eff8, #e9e3f7 50%, #e2e8f7);
  --launcher-inner-border: linear-gradient(125deg, #b39cec, #b4e4f7 40%, #a4cef5 65%, #b7a2ed);
  isolation: isolate;
  border: 2px solid #8dcbdc;
  color: #4255ae;
  box-shadow: 0 7px 16px rgb(44 44 107 / 22%);
}

.dark .support-launcher {
  --launcher-track: #d5e1ff;
  --launcher-fill: linear-gradient(105deg, #1f3b51, #352b55 60%, #293757);
  --launcher-inner-border: linear-gradient(125deg, #8e73d1, #649ddd 55%, #9d85e0);
  border-color: #659cba;
  color: #e1dcff;
  box-shadow: 0 7px 16px rgb(10 10 25 / 45%);
}

.support-launcher::before,
.support-launcher-track {
  position: absolute;
  border-radius: inherit;
  pointer-events: none;
}

.support-launcher::before {
  content: '';
  z-index: -1;
  inset: 4px;
  border: 2px solid transparent;
  background: var(--launcher-fill) padding-box, var(--launcher-inner-border) border-box;
}

.support-launcher:hover::before {
  filter: brightness(1.06);
}

/* 不透明的内框和按钮底色盖住轨道，只露出内外框之间的白色窄环。 */
.support-launcher-track {
  inset: 0;
  z-index: -2;
  overflow: hidden;
  background: var(--launcher-track);
}

.support-launcher-track::before {
  content: '';
  position: absolute;
  top: 50%;
  left: 50%;
  width: 110%;
  aspect-ratio: 1;
  background: conic-gradient(transparent 55%, #baa4ff 72%, #7979ef 86%, #73d4f5 92%, transparent 100%);
  transform: translate(-50%, -50%);
  animation: support-launcher-sweep 3.6s linear infinite;
}

.support-launcher:not(:hover, :focus-visible, [aria-expanded='true'], .support-launcher-held) {
  transform-origin: center bottom;
  animation: support-launcher-jelly 3s linear infinite;
}

@keyframes support-launcher-sweep {
  to { transform: translate(-50%, -50%) rotate(1turn); }
}

@keyframes support-launcher-jelly {
  0%, 62%, 100% { transform: none; }
  68% { transform: scale(1.025, 0.96); }
  79% { transform: translateY(-5px) scale(0.98, 1.035); }
  90% { transform: scale(1.025, 0.96); }
}

@media (prefers-reduced-motion: reduce) {
  .support-launcher:not(:hover, :focus-visible, [aria-expanded='true'], .support-launcher-held) { animation: none; }
  .support-launcher-track::before { display: none; }
}

.support-nav-button {
  @apply relative inline-flex min-h-9 flex-[1_0_5.5rem] items-center justify-center gap-1 rounded-lg px-2 py-1 text-center text-xs font-semibold leading-tight transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-indigo-500 disabled:cursor-not-allowed disabled:opacity-50;
}
</style>

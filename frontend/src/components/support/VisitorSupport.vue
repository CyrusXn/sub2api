<script setup lang="ts">
import { computed, inject, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useAppStore } from '@/stores/app'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import SupportDraftImage from './SupportDraftImage.vue'
import SupportImagePicker from './SupportImagePicker.vue'
import SupportMessages from './SupportMessages.vue'
import SupportNotificationButton from './SupportNotificationButton.vue'
import SupportTrialDialog from './SupportTrialDialog.vue'
import { SupportError, visitorSupport, type SupportDetail } from '@/api/support'
import { newStaffMessageIDs, notifySupport, readSupportValue, supportEvent, writeSupportValue } from './notifications'
import { beginTrialIntent, consumeTrialIntent, handleSendEnter } from './interactions'
import { useSupportImage } from './useSupportImage'
import { createTrialEligibility, trialEligibilityKey } from './trialEligibility'

const props = defineProps<{ showLauncher: boolean; docUrl?: string; userId?: number }>()
const { t } = useI18n()
const router = useRouter()
const appStore = useAppStore()
const { canClaim, refresh: refreshTrialEligibility, resolve: resolveTrialEligibility } = inject(trialEligibilityKey, undefined) ?? createTrialEligibility(() => props.userId)
const open = ref(false)
const trial = ref(false)
const tokenKey = props.userId ? `token:${props.userId}` : 'token'
const token = ref(readSupportValue(tokenKey))
const parkedHuman = ref(readSupportValue(`${tokenKey}:human`))
const detail = ref<SupportDetail>()
const status = ref<Awaited<ReturnType<typeof visitorSupport.status>>>()
const message = ref('')
const pending = ref<{ body: string; image?: File }>()
const recentImage = ref<{ id: number; file: File }>()
const { image, imageInvalid, choose, paste, clear: clearImage } = useSupportImage()
const quickQuestions = ['gpt', 'claude', 'pricing', 'connect', 'trial'] as const
function useQuickQuestion(key: typeof quickQuestions[number]) {
  void perform('message', t(`support.quickQuestions.${key}`))
}
const error = ref('')
const busy = ref(false)
const loaded = ref(false)
const unread = ref(false)
const parkedUnread = ref(false)
const human = computed(() => detail.value?.mode === 'human')
const responding = computed(() => {
  if (pending.value) return !human.value && status.value?.ai_enabled ? 'thinking' : undefined
  if (human.value && detail.value?.needs_reply && detail.value.messages.at(-1)?.role === 'visitor') return 'waitingForStaff'
})
let seenInPage: { conversation: number; message: number } | undefined
let poll: ReturnType<typeof setInterval> | undefined
let polling = false
let mounted = false
let revision = 0

function isReadingConversation() {
  return open.value && document.visibilityState === 'visible' && document.hasFocus()
}

function apply(value: SupportDetail) {
  detail.value = value
  const seenKey = `visitor-seen:${value.id}`
  const seen = Math.max(seenInPage?.conversation === value.id ? seenInPage.message : 0, Number(readSupportValue(seenKey)) || 0)
  const visible = isReadingConversation()
  const fresh = newStaffMessageIDs(value.messages, seen, visible).at(-1)
  if (fresh) {
    notifySupport(`visitor:${value.id}:${fresh}`, t('support.title'), t('support.newReply'))
  }
  unread.value = !!fresh
  if (visible) acknowledge()
}

function acknowledge() {
  if (detail.value && isReadingConversation()) {
    const last = newStaffMessageIDs(detail.value.messages, 0).at(-1)
    if (last) {
      seenInPage = { conversation: detail.value.id, message: last }
      writeSupportValue(`visitor-seen:${detail.value.id}`, String(last))
    }
    unread.value = false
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
        const fresh = newStaffMessageIDs(value.messages, Number(readSupportValue(`visitor-seen:${value.id}`)) || 0).at(-1)
        parkedUnread.value = !!fresh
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

async function tokenForWrite() {
  if (token.value) return token.value
  const result = await (props.userId ? visitorSupport.createAuthenticated() : visitorSupport.create())
  token.value = result.token
  writeSupportValue(tokenKey, result.token)
  return result.token
}

function supportErrorKey(err: unknown) {
  if (!(err instanceof SupportError)) return 'unavailable'
  if (err.conversationExpired) return 'expired'
  if (err.status === 404) return 'notAvailableHere'
  if (err.status === 429) return 'rateLimited'
  if (err.status === 409) return 'full'
  return 'unavailable'
}

async function perform(action: 'message' | 'general', quickText?: string) {
  const attachment = action === 'message' && quickText == null && human.value ? image.value : undefined
  const body = (quickText ?? message.value).trim()
  if (busy.value || (token.value && !loaded.value) || (action === 'message' && !body && !attachment)) return
  busy.value = true
  revision++
  error.value = ''
  const writingToHuman = human.value
  if (action === 'message') pending.value = { body, image: attachment }
  const previousToken = token.value
  let writing = false
  let refreshAfterFailure = false
  const allowAI = !writingToHuman && status.value?.ai_enabled === true
  const write = (current: string) => action === 'message' ? (attachment ? visitorSupport.sendImage(current, attachment, body) : visitorSupport.send(current, body, allowAI)) :
    visitorSupport.handoff(current, 'general', '')
  try {
    // 人工接待使用新的会话；已存在的 AI 对话停在原处。
    if (action === 'general' && previousToken && !writingToHuman) {
      writeSupportValue(`${tokenKey}:ai`, previousToken)
      restart()
    }
    let current = await tokenForWrite()
    let value: SupportDetail
    try {
      writing = true
      value = await write(current)
    } catch (err) {
      // 只在服务端确认没有写入旧会话时重试；不把人工消息悄悄转给助手。
      if (!mounted || !previousToken || (action === 'message' && detail.value?.mode !== 'assistant') || !(err instanceof SupportError && err.conversationExpired)) throw err
      restart()
      current = await tokenForWrite()
      value = await write(current)
    }
    if (!mounted || current !== token.value) return
    if (attachment && value.sent_image_id) recentImage.value = { id: value.sent_image_id, file: attachment }
    apply(value)
    loaded.value = true
    if (action === 'message' && quickText == null) { message.value = ''; clearImage() }
  } catch (err) {
    if (action === 'general' && previousToken && !writingToHuman) {
      if (mounted) restoreConversation(previousToken, true)
      writeSupportValue(`${tokenKey}:ai`, '')
    } else if (err instanceof SupportError && err.conversationExpired) restart()
    refreshAfterFailure = action === 'message' && writing && (!(err instanceof SupportError) || err.status >= 500)
    error.value = refreshAfterFailure ? 'sendFailed' : attachment && err instanceof SupportError && [400, 409, 413].includes(err.status) ? 'imageFailed' : supportErrorKey(err)
  } finally {
    pending.value = undefined
    busy.value = false
    if (mounted && token.value && (!loaded.value || refreshAfterFailure)) void sync()
  }
}

function setParked(value: string) {
  parkedHuman.value = value
  parkedUnread.value = false
  writeSupportValue(`${tokenKey}:human`, value)
}

function restoreConversation(value: string, keepDraft = false) {
  restart()
  token.value = value
  writeSupportValue(tokenKey, value)
  if (!keepDraft) { message.value = ''; clearImage() }
  if (value) { loaded.value = false; void sync(true) }
}

function openHuman() {
  if (!parkedHuman.value) { void perform('general'); return }
  writeSupportValue(`${tokenKey}:ai`, token.value)
  const parked = parkedHuman.value
  setParked('')
  restoreConversation(parked)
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
  seenInPage = undefined
  recentImage.value = undefined
  token.value = ''; writeSupportValue(tokenKey, ''); detail.value = undefined; error.value = ''; unread.value = false
}
watch(open, value => { if (value) { acknowledge(); void sync(true); void refreshTrialEligibility() } })
watch(() => props.showLauncher, value => { if (!value) open.value = false })
onMounted(() => {
  mounted = true
  if (props.userId && consumeTrialIntent()) void openTrial()
  window.addEventListener(supportEvent, openTrial)
  window.addEventListener('focus', syncVisible)
  document.addEventListener('visibilitychange', syncVisible)
  poll = setInterval(() => void sync(), 12000)
  void sync()
})
onUnmounted(() => {
  mounted = false
  clearInterval(poll)
  window.removeEventListener(supportEvent, openTrial)
  window.removeEventListener('focus', syncVisible)
  document.removeEventListener('visibilitychange', syncVisible)
})
</script>

<template>
  <Teleport to="body">
    <button v-if="props.showLauncher" type="button" aria-haspopup="dialog" :aria-expanded="open" :aria-label="unread || parkedUnread ? `${t('support.title')} · ${t('support.new')}` : t('support.title')" class="support-launcher fixed bottom-5 right-4 z-30 inline-flex h-12 min-w-12 items-center justify-center gap-2 rounded-full px-2.5 text-sm font-bold focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-indigo-500 dark:focus-visible:outline-indigo-300 sm:bottom-6 sm:right-6 sm:px-4" @click="open = true">
      <span class="support-launcher-track" aria-hidden="true" />
      <Icon name="chat" size="lg" aria-hidden="true" />
      <span class="hidden sm:inline">{{ t('support.title') }}</span>
      <span v-if="unread || parkedUnread" aria-hidden="true" class="absolute right-1 top-1 h-3 w-3 rounded-full border-2 border-white bg-amber-300" />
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
        <p v-if="!status?.human_open" class="mt-1 text-sm font-semibold">{{ t('support.wechatAfterHours') }} <strong class="inline-block select-all rounded bg-[#FDE68A] px-1.5 font-mono text-amber-950">{{ t('auth.wechatGroupContactId') }}</strong></p>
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
      <SupportMessages :messages="detail?.messages || []" :conversation-id="detail?.id" :token="token" :human="human" :pending="pending" :recent-image="recentImage" :responding="responding" class="flex-1 !min-h-28 rounded-xl border border-slate-200 dark:border-dark-700" />
      <p v-if="error" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ t(`support.errors.${error}`) }} <button v-if="error === 'full'" type="button" class="underline" @click="restart">{{ t('support.restart') }}</button></p>
      <form class="shrink-0 space-y-2" @submit.prevent="perform('message')">
        <div class="flex flex-wrap gap-x-3 gap-y-1 sm:justify-between" role="group" :aria-label="t('support.quickQuestionsLabel')">
          <button v-for="key in quickQuestions" :key="key" :data-quick-question="key" type="button" class="support-quick-link" :disabled="busy || (!!token && !loaded)" @click="useQuickQuestion(key)">{{ t(`support.quickQuestions.${key}`) }}</button>
        </div>
        <p class="text-xs leading-5 text-slate-500 dark:text-dark-300">{{ t(human ? 'support.humanPrivacy' : status?.ai_enabled ? 'support.aiPrivacy' : 'support.helpPrivacy') }}</p>
        <div class="rounded-xl border border-slate-200 bg-white focus-within:border-indigo-500 focus-within:ring-2 focus-within:ring-indigo-500/30 dark:border-dark-700 dark:bg-dark-900">
          <SupportDraftImage v-if="human && image && !pending?.image" :image="image" :disabled="busy" @clear="clearImage" />
          <textarea v-model="message" rows="2" maxlength="1600" class="input block min-h-12 resize-y !border-0 !bg-transparent !shadow-none !ring-0" aria-describedby="support-send-shortcuts" :aria-label="t('support.writeMessage')" :placeholder="t('support.writeMessage')" :readonly="busy || (!!token && !loaded)" @paste="human && !busy && paste($event)" @keydown.enter="handleSendEnter($event, () => perform('message'))" />
        </div>
        <SupportImagePicker v-if="human" :invalid="imageInvalid" :disabled="busy || !loaded" @choose="choose" />
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div class="space-y-1">
            <p id="support-send-shortcuts" class="text-slate-500 dark:text-dark-300">{{ t('support.sendShortcuts') }}</p>
            <SupportNotificationButton />
          </div>
          <button type="submit" class="btn btn-primary" :disabled="busy || (!!token && !loaded) || (!message.trim() && !image)">{{ t(busy ? 'support.sending' : 'support.send') }}</button>
        </div>
      </form>
      <p v-if="token && !loaded" role="status" class="text-xs">{{ t('support.loading') }}</p>
    </div>
  </BaseDialog>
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

.support-launcher:not(:hover, :focus-visible, [aria-expanded='true']) {
  transform-origin: center bottom;
  animation: support-launcher-jelly 3s ease-in-out infinite;
}

@keyframes support-launcher-sweep {
  to { transform: translate(-50%, -50%) rotate(1turn); }
}

@keyframes support-launcher-jelly {
  0%, 91%, 100% { transform: none; }
  92.5% { transform: scale(1.045, 0.93); }
  95% { transform: translateY(-5px) scale(0.97, 1.055); }
  97.5% { transform: scale(1.025, 0.97); }
}

@media (prefers-reduced-motion: reduce) {
  .support-launcher:not(:hover, :focus-visible, [aria-expanded='true']) { animation: none; }
  .support-launcher-track::before { display: none; }
}

.support-nav-button {
  @apply relative inline-flex min-h-9 flex-[1_0_5.5rem] items-center justify-center gap-1 rounded-lg px-2 py-1 text-center text-xs font-semibold leading-tight transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-indigo-500 disabled:cursor-not-allowed disabled:opacity-50;
}
.support-quick-link {
  @apply text-xs font-semibold text-indigo-700 underline underline-offset-4 hover:text-indigo-900 disabled:opacity-50 dark:text-indigo-300 dark:hover:text-indigo-100;
}
</style>

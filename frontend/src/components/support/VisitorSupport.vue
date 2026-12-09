<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useAppStore } from '@/stores/app'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import SupportMessages from './SupportMessages.vue'
import SupportNotificationButton from './SupportNotificationButton.vue'
import SupportTrialDialog from './SupportTrialDialog.vue'
import { SupportError, visitorSupport, type SupportDetail } from '@/api/support'
import { newStaffMessageIDs, notifySupport, readSupportValue, supportEvent, writeSupportValue } from './notifications'
import { beginTrialIntent, consumeTrialIntent, handleSendEnter } from './interactions'

const props = defineProps<{ showLauncher: boolean; docUrl?: string; userId?: number }>()
const { t } = useI18n()
const router = useRouter()
const appStore = useAppStore()
const open = ref(false)
const trial = ref(false)
const tokenKey = props.userId ? `token:${props.userId}` : 'token'
const token = ref(readSupportValue(tokenKey))
const parkedHuman = ref(readSupportValue(`${tokenKey}:human`))
const detail = ref<SupportDetail>()
const status = ref<Awaited<ReturnType<typeof visitorSupport.status>>>()
const message = ref('')
const error = ref('')
const busy = ref(false)
const loaded = ref(false)
const unread = ref(false)
const parkedUnread = ref(false)
const human = computed(() => detail.value?.mode === 'human')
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

async function perform(action: 'message' | 'general') {
  if (busy.value || (token.value && !loaded.value) || (action === 'message' && !message.value.trim())) return
  busy.value = true
  revision++
  error.value = ''
  const writingToHuman = human.value
  const previousToken = token.value
  const body = message.value.trim()
  const allowAI = !writingToHuman && status.value?.ai_enabled === true
  const write = (current: string) => action === 'message' ? visitorSupport.send(current, body, allowAI) :
    visitorSupport.handoff(current, 'general', '')
  try {
    let current = await tokenForWrite()
    let value: SupportDetail
    try {
      value = await write(current)
    } catch (err) {
      // 只在服务端确认没有写入旧会话时重试；不把人工消息悄悄转给助手。
      if (!mounted || !previousToken || (action === 'message' && detail.value?.mode !== 'assistant') || !(err instanceof SupportError && err.conversationExpired)) throw err
      restart()
      current = await tokenForWrite()
      value = await write(current)
    }
    if (!mounted || current !== token.value) return
    apply(value)
    loaded.value = true
    if (action === 'message') message.value = ''
  } catch (err) {
    if (err instanceof SupportError && err.conversationExpired) restart()
    error.value = supportErrorKey(err)
  } finally { busy.value = false }
}

function setParked(value: string) {
  parkedHuman.value = value
  parkedUnread.value = false
  writeSupportValue(`${tokenKey}:human`, value)
}

function restoreConversation(value: string) {
  restart()
  token.value = value
  writeSupportValue(tokenKey, value)
  message.value = ''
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

function openTrial() {
  open.value = false
  if (props.userId) { trial.value = true; return }
  beginTrialIntent()
  appStore.showWarning(t('support.signInToClaim'))
  void router.push('/login')
}
function syncVisible() { if (document.visibilityState === 'visible') { acknowledge(); void sync(true) } }
function restart() {
  revision++
  seenInPage = undefined
  token.value = ''; writeSupportValue(tokenKey, ''); detail.value = undefined; error.value = ''; unread.value = false
}
watch(open, value => { if (value) { acknowledge(); void sync(true) } })
watch(() => props.showLauncher, value => { if (!value) open.value = false })
onMounted(() => {
  mounted = true
  if (props.userId && consumeTrialIntent()) trial.value = true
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
    <button v-if="props.showLauncher" type="button" aria-haspopup="dialog" :aria-expanded="open" :aria-label="unread || parkedUnread ? `${t('support.title')} · ${t('support.new')}` : t('support.title')" class="fixed bottom-5 right-4 z-30 inline-flex h-12 min-w-12 items-center justify-center gap-2 rounded-full bg-teal-800 px-3 text-sm font-bold text-white shadow-lg shadow-teal-950/25 ring-1 ring-white/30 hover:bg-teal-700 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-teal-600 sm:bottom-6 sm:right-6 sm:px-4" @click="open = true">
      <Icon name="chat" size="lg" aria-hidden="true" />
      <span class="hidden sm:inline">{{ t('support.title') }}</span>
      <span v-if="unread || parkedUnread" aria-hidden="true" class="absolute right-0 top-0 h-3 w-3 rounded-full border-2 border-white bg-amber-300" />
    </button>
  </Teleport>

  <BaseDialog :show="open" :title="t(human ? 'support.humanMode' : 'support.title')" @close="open = false">
    <div class="space-y-3">
      <div class="rounded-xl bg-teal-50 px-3.5 py-3 text-sm leading-6 text-teal-950 dark:bg-teal-950/50 dark:text-teal-100">
        <p class="flex flex-wrap items-center gap-x-2 font-bold">
          <span class="h-2 w-2 rounded-full" :class="status?.human_open ? 'bg-emerald-500' : 'bg-amber-500'" aria-hidden="true"></span>
          {{ t(status ? status.human_open ? 'support.onDuty' : 'support.offDuty' : 'support.hoursLabel') }}
          <span class="text-xs font-normal">{{ t('support.hours') }}</span>
        </p>
        <p v-if="!status?.human_open" class="mt-1 text-sm font-semibold">{{ t('support.wechatAfterHours') }} <strong class="select-all rounded bg-white/70 px-1.5 py-0.5 font-mono dark:bg-teal-900">{{ t('auth.wechatGroupContactId') }}</strong></p>
      </div>
      <div class="flex flex-nowrap gap-1.5 overflow-x-auto pb-1 text-xs font-semibold">
        <button v-if="!human" type="button" class="shrink-0 whitespace-nowrap rounded-lg bg-teal-700 px-2 py-2 text-white hover:bg-teal-800 dark:bg-teal-400 dark:text-teal-950" :disabled="busy || (!!token && !loaded)" @click="openHuman">
          {{ t(parkedHuman || status?.human_open ? 'support.handoff' : 'support.leaveMessage') }}<span v-if="parkedUnread" class="ml-1" :aria-label="t('support.new')">●</span>
        </button>
        <button v-else type="button" class="shrink-0 whitespace-nowrap rounded-lg bg-teal-700 px-2 py-2 text-white hover:bg-teal-800 dark:bg-teal-400 dark:text-teal-950" :disabled="busy" @click="openAssistant">{{ t('support.backToAI') }}</button>
        <RouterLink to="/model-factory" class="inline-flex shrink-0 items-center gap-0.5 whitespace-nowrap rounded-lg bg-indigo-100 px-2 py-2 text-indigo-900 hover:bg-indigo-200 dark:bg-indigo-900 dark:text-indigo-100" @click="open = false">{{ t('modelFactory.title') }} <Icon name="chevronRight" size="sm" aria-hidden="true" /></RouterLink>
        <a v-if="docUrl" :href="docUrl" class="inline-flex shrink-0 items-center gap-0.5 whitespace-nowrap rounded-lg bg-sky-100 px-2 py-2 text-sky-900 hover:bg-sky-200 dark:bg-sky-900 dark:text-sky-100" target="_blank" rel="noopener noreferrer">{{ t('home.publicCatalog.manual') }} <Icon name="chevronRight" size="sm" aria-hidden="true" /></a>
        <button type="button" class="shrink-0 whitespace-nowrap rounded-lg bg-amber-200 px-2 py-2 font-bold text-amber-950 hover:bg-amber-300" :disabled="busy" @click="openTrial">{{ t('support.claimTrial') }}</button>
      </div>
      <SupportMessages :messages="detail?.messages || []" :conversation-id="detail?.id" class="h-[clamp(8rem,32dvh,19rem)] rounded-xl border border-slate-200 dark:border-dark-700" />
      <p v-if="error" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ t(`support.errors.${error}`) }} <button v-if="error === 'full'" type="button" class="underline" @click="restart">{{ t('support.restart') }}</button></p>
      <form class="space-y-2" @submit.prevent="perform('message')">
        <p class="text-xs leading-5 text-slate-500 dark:text-dark-300">{{ t(human ? 'support.humanPrivacy' : status?.ai_enabled ? 'support.aiPrivacy' : 'support.helpPrivacy') }}</p>
        <textarea v-model="message" rows="2" maxlength="1600" class="input min-h-12 resize-y" aria-describedby="support-send-shortcuts" :aria-label="t('support.writeMessage')" :placeholder="t('support.writeMessage')" :readonly="busy || (!!token && !loaded)" @keydown.enter="handleSendEnter($event, () => perform('message'))" />
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div class="space-y-1">
            <p id="support-send-shortcuts" class="text-slate-500 dark:text-dark-300">{{ t('support.sendShortcuts') }}</p>
            <SupportNotificationButton />
          </div>
          <button type="submit" class="btn btn-primary" :disabled="busy || (!!token && !loaded) || !message.trim()">{{ t(busy ? 'support.sending' : 'support.send') }}</button>
        </div>
      </form>
      <p v-if="token && !loaded" role="status" class="text-xs">{{ t('support.loading') }}</p>
    </div>
  </BaseDialog>
  <SupportTrialDialog v-if="trial" @close="trial = false" />
</template>

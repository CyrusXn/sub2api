<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import SupportMessages from './SupportMessages.vue'
import SupportNotificationButton from './SupportNotificationButton.vue'
import { SupportError, visitorSupport, type SupportDetail } from '@/api/support'
import { newStaffMessageIDs, notifySupport, readSupportValue, supportEvent, writeSupportValue } from './notifications'

const props = defineProps<{ showLauncher: boolean; docUrl?: string }>()
const { t } = useI18n()
const open = ref(false)
const trial = ref(false)
const token = ref(readSupportValue('token'))
const detail = ref<SupportDetail>()
const status = ref<Awaited<ReturnType<typeof visitorSupport.status>>>()
const message = ref('')
const contact = ref('')
const error = ref('')
const busy = ref(false)
const loaded = ref(false)
const unread = ref(false)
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
  if (!open.value && !current) return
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
        if (mounted && current === token.value && revision === version) apply(value)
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
    loaded.value = true
    if (!wasOpen && open.value) void sync(true)
  }
}

async function tokenForWrite() {
  if (token.value) return token.value
  const result = await visitorSupport.create()
  token.value = result.token
  writeSupportValue('token', result.token)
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

async function perform(action: 'message' | 'general' | 'trial') {
  if (busy.value || (action === 'message' && !message.value.trim()) || (action === 'trial' && !contact.value.trim())) return
  busy.value = true
  revision++
  error.value = ''
  const writingToHuman = human.value
  const previousToken = token.value
  const body = message.value.trim()
  const contactValue = action === 'trial' ? contact.value.trim() : ''
  const allowAI = !writingToHuman && status.value?.ai_enabled === true
  const write = (current: string) => action === 'message' ? visitorSupport.send(current, body, allowAI) :
    visitorSupport.handoff(current, action, contactValue)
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
    if (action === 'message') message.value = ''
    if (action === 'trial') { contact.value = ''; trial.value = false }
  } catch (err) {
    if (err instanceof SupportError && err.conversationExpired) restart()
    error.value = supportErrorKey(err)
  } finally { busy.value = false }
}

function onMessageEnter(event: KeyboardEvent) {
  if (event.shiftKey || event.isComposing || event.keyCode === 229) return
  event.preventDefault()
  if (!event.repeat) void perform('message')
}

function openTrial() { trial.value = detail.value?.kind !== 'trial'; open.value = true }
function syncVisible() { if (document.visibilityState === 'visible') { acknowledge(); void sync(true) } }
function restart() {
  revision++
  seenInPage = undefined
  token.value = ''; writeSupportValue('token', ''); detail.value = undefined; error.value = ''; unread.value = false
}
watch(open, value => { if (value) { acknowledge(); void sync(true) } })
watch(() => props.showLauncher, value => { if (!value) open.value = false })
onMounted(() => {
  mounted = true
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
    <button v-if="props.showLauncher" type="button" aria-haspopup="dialog" :aria-expanded="open" :aria-label="unread ? `${t('support.title')} · ${t('support.new')}` : t('support.title')" class="fixed bottom-5 right-4 z-30 inline-flex h-12 min-w-12 items-center justify-center gap-2 rounded-full bg-teal-800 px-3 text-sm font-bold text-white shadow-lg shadow-teal-950/25 ring-1 ring-white/30 hover:bg-teal-700 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-teal-600 sm:bottom-6 sm:right-6 sm:px-4" @click="open = true">
      <Icon name="chat" size="lg" aria-hidden="true" />
      <span class="hidden sm:inline">{{ t('support.title') }}</span>
      <span v-if="unread" aria-hidden="true" class="absolute right-0 top-0 h-3 w-3 rounded-full border-2 border-white bg-amber-300" />
    </button>
  </Teleport>

  <BaseDialog :show="open" :title="t('support.title')" @close="open = false">
    <div class="space-y-3">
      <div class="rounded-xl bg-teal-50 px-3.5 py-3 text-sm leading-6 text-teal-950 dark:bg-teal-950/50 dark:text-teal-100">
        <p class="flex flex-wrap items-center gap-x-2 font-bold">
          <span class="h-2 w-2 rounded-full" :class="status?.human_open ? 'bg-emerald-500' : 'bg-amber-500'" aria-hidden="true"></span>
          {{ t(status ? status.human_open ? 'support.onDuty' : 'support.offDuty' : 'support.hoursLabel') }}
          <span class="text-xs font-normal">{{ t('support.hours') }}</span>
        </p>
        <p v-if="!status?.human_open" class="mt-1 text-sm font-semibold">{{ t('support.wechatAfterHours') }} <strong class="select-all rounded bg-white/70 px-1.5 py-0.5 font-mono dark:bg-teal-900">{{ t('auth.wechatGroupContactId') }}</strong></p>
      </div>
      <div class="flex flex-wrap gap-2">
        <button v-if="!human" type="button" class="btn btn-secondary text-xs" :disabled="busy" @click="perform('general')">{{ t(status?.human_open ? 'support.handoff' : 'support.leaveMessage') }}</button>
        <span v-else class="inline-flex items-center rounded-lg bg-slate-100 px-2.5 py-1 text-xs font-semibold dark:bg-dark-700">{{ t('support.humanMode') }}</span>
        <button v-if="!trial && detail?.kind !== 'trial'" type="button" class="rounded-lg bg-amber-100 px-3 py-1.5 text-xs font-bold text-amber-950 hover:bg-amber-200" :disabled="busy" @click="trial = true">{{ t('support.claimTrial') }}</button>
      </div>
      <div v-if="!human" class="flex flex-wrap gap-2">
        <RouterLink to="/model-factory" class="btn btn-secondary gap-1.5 text-xs" @click="open = false">{{ t('modelFactory.title') }} <Icon name="chevronRight" size="sm" aria-hidden="true" /></RouterLink>
        <a v-if="docUrl" :href="docUrl" class="btn btn-secondary gap-1.5 text-xs" target="_blank" rel="noopener noreferrer">{{ t('home.publicCatalog.manual') }} <Icon name="chevronRight" size="sm" aria-hidden="true" /></a>
      </div>
      <form v-if="trial" class="space-y-2 rounded-xl border border-amber-300 bg-amber-50/60 p-3 dark:border-amber-700 dark:bg-amber-950/20" @submit.prevent="perform('trial')">
        <label for="support-contact" class="text-sm font-bold">{{ t('support.contactLabel') }}</label>
        <p id="support-contact-note" class="text-xs leading-5 text-slate-600 dark:text-dark-200">{{ t('support.contactNote') }}</p>
        <input id="support-contact" v-model="contact" aria-describedby="support-contact-note" class="input" maxlength="100" autocomplete="off" :placeholder="t('support.contactPlaceholder')" required />
        <div class="flex gap-2">
          <button type="submit" class="btn btn-primary text-xs" :disabled="busy || !contact.trim()">{{ t('support.submitTrial') }}</button>
          <button type="button" class="btn btn-secondary text-xs" :disabled="busy" @click="trial = false; contact = ''">{{ t('common.cancel') }}</button>
        </div>
      </form>
      <SupportMessages :messages="detail?.messages || []" :conversation-id="detail?.id" class="h-[clamp(8rem,32dvh,19rem)] rounded-xl border border-slate-200 dark:border-dark-700" />
      <p v-if="error" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ t(`support.errors.${error}`) }} <button v-if="error === 'full'" type="button" class="underline" @click="restart">{{ t('support.restart') }}</button></p>
      <form class="space-y-2" @submit.prevent="perform('message')">
        <p class="text-xs leading-5 text-slate-500 dark:text-dark-300">{{ t(human ? 'support.humanPrivacy' : status?.ai_enabled ? 'support.aiPrivacy' : 'support.helpPrivacy') }}</p>
        <textarea v-model="message" rows="2" maxlength="1600" class="input min-h-12 resize-y" aria-describedby="support-send-shortcuts" :aria-label="t('support.writeMessage')" :placeholder="t('support.writeMessage')" :readonly="busy" @keydown.enter="onMessageEnter" />
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div class="space-y-1">
            <p id="support-send-shortcuts" class="text-slate-500 dark:text-dark-300">{{ t('support.sendShortcuts') }}</p>
            <SupportNotificationButton />
          </div>
          <button type="submit" class="btn btn-primary" :disabled="busy || !message.trim()">{{ t(busy ? 'support.sending' : 'support.send') }}</button>
        </div>
      </form>
      <p v-if="token && !loaded" role="status" class="text-xs">{{ t('support.loading') }}</p>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import '@/components/support/supportControls.css'
import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import SupportComposerExtras from '@/components/support/SupportComposerExtras.vue'
import Icon from '@/components/icons/Icon.vue'
import SupportAIConfigDialog from '@/components/support/SupportAIConfigDialog.vue'
import SupportQuickRepliesDialog from '@/components/support/SupportQuickRepliesDialog.vue'
import { useSupportImage } from '@/components/support/useSupportImage'
import { useSupportMessageDraft } from '@/components/support/useSupportMessageDraft'
import SupportMessages from '@/components/support/SupportMessages.vue'
import SupportNotificationButton from '@/components/support/SupportNotificationButton.vue'
import { formatSupportTitle, handleSendEnter, unreadBadge } from '@/components/support/interactions'
import { adminSupport, type SupportConversation, type SupportDetail, type SupportMessage, type SupportQuickReply } from '@/api/support'

const { t, locale } = useI18n()
const showAIConfig = ref(false)
const items = ref<SupportConversation[]>([])
const current = ref<number>()
const detail = ref<SupportDetail>()
const draft = ref('')
const pending = ref<{ body: string; image?: File }>()
const recentImage = ref<{ id: number; file: File }>()
const { images, imageInvalid, paste, remove, clear: clearImages } = useSupportImage()
const { composer, quote, draftError, clearQuote, cite, sendBody, reedit, cancelReedit } = useSupportMessageDraft(draft, images, () => current.value)
function reeditMessage(original: SupportMessage) {
  const id = detail.value?.id
  if (busy.value || !id) return
  void reedit(original, () => adminSupport.image(id, original.id))
}
const defaultQuickReplies = ['greeting', 'details', 'checking', 'trialReceived', 'resolved'] as const
const quickReplies = ref<SupportQuickReply[]>([])
const showQuickReplies = ref(false)
const quickError = ref(false)
async function loadQuickReplies(edit = false) {
  quickError.value = false
  try {
    quickReplies.value = await adminSupport.quickReplies() ?? defaultQuickReplies.map(key => ({
      label: t(`support.quickReplies.${key}.label`), body: t(`support.quickReplies.${key}.body`),
    }))
    if (edit && active) showQuickReplies.value = true
  } catch { if (active) quickError.value = true }
}
const offset = ref(0)
const hasMore = ref(false)
const ready = ref(false)
const busy = ref(false)
const error = ref('')
const replyError = ref('')
let active = false
let syncing = false
let detailRequest = 0
let inboxRequest = 0
let poll: ReturnType<typeof setInterval> | undefined
const readThrough = new Map<number, number>()
const pendingRead = new Set<number>()

const title = (item: SupportConversation) => formatSupportTitle(item, id => t('support.visitorLabel', { id }))
function unread(item: SupportConversation) {
  return item.latest_visitor_id <= (readThrough.get(item.id) || 0) ? 0 : item.unread_count || 0
}

async function acknowledge() {
  const item = detail.value
  if (!active || !item || item.id !== current.value || !unread(item) || pendingRead.has(item.id) || document.visibilityState !== 'visible' || !document.hasFocus()) return
  pendingRead.add(item.id)
  try {
    await adminSupport.markRead(item.id, item.latest_visitor_id)
    if (active) {
      readThrough.set(item.id, item.latest_visitor_id)
      items.value = [...items.value]
      void loadInbox()
    }
  } catch { /* 保留未读，下次同步重试。 */ }
  finally { pendingRead.delete(item.id) }
}

const formatDate = (date: string) => new Intl.DateTimeFormat(locale.value, {
  month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit', timeZone: 'Asia/Shanghai',
}).format(new Date(date))

async function loadInbox(pageOffset = offset.value) {
  const seq = ++inboxRequest
  try {
    const result = await adminSupport.inbox(pageOffset)
    if (!active || seq !== inboxRequest) return
    items.value = result.items
    hasMore.value = result.has_more
    offset.value = pageOffset
    error.value = ''
  } catch { if (active && seq === inboxRequest) error.value = 'unavailable' }
  finally { if (active && seq === inboxRequest) ready.value = true }
}

async function loadDetail(id: number, silent = false) {
  const seq = ++detailRequest
  try {
    const result = await adminSupport.detail(id)
    if (active && current.value === id && seq === detailRequest && !busy.value) {
      detail.value = result
      if (replyError.value === 'unavailable') replyError.value = ''
      void acknowledge()
    }
  } catch { if (!silent && active && current.value === id && seq === detailRequest) replyError.value = 'unavailable' }
}
function select(id: number) {
  if (current.value === id || busy.value) return
  current.value = id
  detail.value = undefined
  draft.value = ''
  recentImage.value = undefined
  clearImages()
  replyError.value = ''
  void loadDetail(id)
}
async function recallMessage(original: SupportMessage) {
  const item = detail.value
  if (!item || busy.value || original.role !== 'staff' || original.recalled) return
  busy.value = true
  detailRequest++
  replyError.value = ''
  try {
    await adminSupport.recall(item.id, original.id)
    if (active && current.value === item.id) {
      detail.value = { ...item, messages: item.messages.map(message => message.id === original.id ? { ...message, recalled: true } : message) }
    }
  } catch {
    if (active && current.value === item.id) replyError.value = 'recallFailed'
  } finally { busy.value = false }
}
async function reply(quickText?: string) {
  const item = detail.value
  const text = sendBody((quickText ?? draft.value).trim(), quickText == null)
  const attachments = quickText == null ? [...images.value] : []
  let attachment = attachments[0]
  if (!item || (!text && !attachment) || busy.value) return
  if (text.length > 1600) { draftError.value = 'messageTooLong'; return }
  cancelReedit()
  busy.value = true
  pending.value = { body: text, image: attachment }
  detailRequest++
  replyError.value = ''
  let refreshAfterFailure = false
  try {
    let updated = attachment ? await adminSupport.sendImage(item.id, attachment, text, item.latest_visitor_id) :
      await adminSupport.reply(item.id, text, item.latest_visitor_id)
    if (!active) return
    function accept(result: SupportDetail, file?: File) {
      if (file && result.sent_image_id) recentImage.value = { id: result.sent_image_id, file }
      detail.value = result
      if (file) remove(0)
    }
    accept(updated, attachment)
    if (quickText == null) {
      draft.value = ''
      clearQuote()
      // 沿用最新会话游标逐张发送，避免并发覆盖未读状态；失败的图片仍留在草稿中。
      for (const file of attachments.slice(1)) {
        attachment = file
        pending.value = { body: '', image: file }
        updated = await adminSupport.sendImage(item.id, file, '', updated.latest_visitor_id)
        if (!active) return
        accept(updated, file)
      }
      clearImages()
    }
  } catch (err) {
    const status = (err as { status?: number })?.status
    if (active) {
      replyError.value = status === 409 ? 'changed' : attachment && (status === 400 || status === 413) ? 'imageFailed' : 'sendFailed'
      refreshAfterFailure = status === 409 || !status || status >= 500
    }
  } finally {
    pending.value = undefined
    busy.value = false
    if (active) void loadInbox()
    if (refreshAfterFailure) void loadDetail(item.id, true)
  }
}
async function sync() {
  if (!active || syncing || busy.value) return
  syncing = true
  try { await Promise.all([loadInbox(), current.value ? loadDetail(current.value) : undefined]) }
  finally { syncing = false }
}
function syncVisible() { if (document.visibilityState === 'visible') void sync() }
onMounted(() => {
  active = true
  void loadQuickReplies()
  void sync()
  poll = setInterval(() => void sync(), 5000)
  window.addEventListener('focus', syncVisible)
  document.addEventListener('visibilitychange', syncVisible)
})
onUnmounted(() => {
  active = false
  clearInterval(poll)
  window.removeEventListener('focus', syncVisible)
  document.removeEventListener('visibilitychange', syncVisible)
})
</script>

<template>
  <AppLayout viewport-fit>
    <div class="flex min-h-0 flex-1 flex-col gap-3">
      <header class="flex shrink-0 flex-wrap items-end justify-between gap-3">
        <div>
          <h1 class="text-2xl font-bold text-slate-900 dark:text-white">{{ t('support.adminTitle') }}</h1>
          <p class="mt-1 text-sm text-slate-600 dark:text-dark-200">{{ t('support.adminDescription') }}</p>
        </div>
        <div class="flex flex-wrap items-center gap-3 text-xs">
          <SupportNotificationButton />
          <button type="button" class="btn btn-primary" @click="showAIConfig = true">
            <Icon name="cog" size="sm" />{{ t('support.aiConfig.title') }}
          </button>
        </div>
      </header>
      <SupportQuickRepliesDialog v-if="showQuickReplies" :items="quickReplies" @close="showQuickReplies = false" @saved="quickReplies = $event; showQuickReplies = false" />
      <SupportAIConfigDialog v-if="showAIConfig" @close="showAIConfig = false" />
      <div class="support-workbench grid min-h-0 flex-1 gap-4 md:grid-cols-[minmax(14rem,0.36fr)_minmax(0,1fr)]">
        <section class="card flex min-h-0 flex-col overflow-hidden" :aria-label="t('support.inbox')">
          <header class="shrink-0 border-b border-slate-200 px-4 py-3 text-sm font-bold dark:border-dark-700">{{ t('support.inbox') }}</header>
          <p v-if="error" role="alert" class="p-4 text-sm text-red-700 dark:text-red-300">{{ t(`support.errors.${error}`) }}</p>
          <p v-else-if="!items.length" class="p-4 text-sm text-slate-500 dark:text-dark-300">{{ t(ready ? 'support.noConversations' : 'support.loading') }}</p>
          <ul class="support-inbox-list min-h-0 flex-1 divide-y divide-slate-100 overflow-y-auto dark:divide-dark-800">
            <li v-for="item in items" :key="item.id">
              <button type="button" :aria-pressed="item.id === current" :disabled="busy" class="relative block w-full space-y-1 px-4 py-3 text-left text-sm hover:bg-indigo-50 dark:hover:bg-indigo-950/40" :class="item.id === current ? 'bg-indigo-50 dark:bg-indigo-950/40' : ''" @click="select(item.id)">
                <span class="block truncate font-semibold" :class="unread(item) ? 'pr-9' : ''" :title="title(item)">{{ title(item) }}</span>
                <span v-if="unread(item)" class="support-unread-badge right-3 top-2" :aria-label="t('support.unreadMessages', { count: unread(item) })">{{ unreadBadge(unread(item)) }}</span>
                <span class="block text-xs text-slate-500 dark:text-dark-300">{{ t(item.kind === 'trial' ? 'support.trialKind' : 'support.generalKind') }} · {{ formatDate(item.updated_at) }}</span>
              </button>
            </li>
          </ul>
          <div v-if="offset || hasMore" class="flex shrink-0 gap-2 px-4 py-2 text-xs">
            <button type="button" class="btn btn-secondary" :disabled="offset === 0" @click="loadInbox(Math.max(0, offset - 50))">{{ t('support.prev') }}</button>
            <button type="button" class="btn btn-secondary" :disabled="!hasMore" @click="loadInbox(offset + 50)">{{ t('support.next') }}</button>
          </div>
        </section>
        <section class="card flex min-h-0 min-w-0 flex-col overflow-hidden" :aria-label="t('support.messages')">
          <template v-if="detail">
            <header class="shrink-0 space-y-1 border-b border-slate-200 px-4 py-3 dark:border-dark-700">
              <h2 class="break-all font-bold">{{ title(detail) }}</h2>
              <p v-if="detail.contact" class="break-all text-sm">{{ t('support.contactLabel') }}：<span class="select-all font-mono">{{ detail.contact }}</span></p>
            </header>
            <SupportMessages human :messages="detail.messages" :conversation-id="detail.id" :pending="pending" :recent-image="recentImage" :visitor-name="detail.username?.trim() || detail.account" :actions-disabled="busy" :visitor-read-staff-id="detail.visitor_read_staff_id" staff
              class="support-history flex-1" @cite="cite($event, t('support.imageAlt'))" @reedit="reeditMessage" @recall="recallMessage" />
          </template>
          <p v-else class="flex-1 p-6 text-sm text-slate-500 dark:text-dark-300">{{ t(replyError ? `support.errors.${replyError}` : current ? 'support.loading' : 'support.selectConversation') }}</p>
          <form class="shrink-0 space-y-2 border-t border-slate-200 px-4 py-3 dark:border-dark-700" @submit.prevent="reply()">
            <div class="flex items-start justify-between gap-3">
              <div class="flex max-h-16 min-w-0 flex-wrap items-center gap-x-3 gap-y-1 overflow-y-auto px-1 py-1.5" role="group" :aria-label="t('support.quickRepliesLabel')">
                <span class="text-xs font-semibold text-slate-500 dark:text-dark-200">{{ t('support.quickRepliesLabel') }}</span>
                <template v-if="detail">
                  <button v-for="(item, idx) in quickReplies" :key="idx" type="button" class="support-quick-link break-all" :disabled="busy" @click="reply(item.body)">{{ item.label }}</button>
                </template>
              </div>
              <button type="button" class="btn shrink-0 bg-indigo-100 !px-2.5 !py-1.5 !text-xs text-indigo-900 hover:bg-indigo-200 dark:bg-indigo-900 dark:text-indigo-100 dark:hover:bg-indigo-800" @click="loadQuickReplies(true)">{{ t('support.editQuickReplies') }}</button>
            </div>
            <p v-if="quickError" role="alert" class="text-xs text-red-700 dark:text-red-300">{{ t('support.quickRepliesFailed') }}</p>
            <template v-if="detail">
              <div class="rounded-xl border border-slate-200 bg-white focus-within:border-indigo-500 focus-within:ring-2 focus-within:ring-indigo-500/30 dark:border-dark-700 dark:bg-dark-900">
                <SupportComposerExtras :quote="quote" :images="pending?.image ? [] : images" :disabled="busy" @remove="remove" @clear-quote="clearQuote" />
                <textarea ref="composer" v-model="draft" class="input block resize-none !border-0 !bg-transparent !shadow-none !ring-0" rows="2" maxlength="1600" :aria-label="t('support.writeReply')" :placeholder="t('support.writeReplyWithImage')" :readonly="busy" @paste="!busy && paste($event)" @keydown.enter="handleSendEnter($event, reply)" />
              </div>
              <p v-if="draftError" role="alert" class="text-xs text-red-700 dark:text-red-300">{{ t(`support.${draftError}`) }}</p>
              <p v-if="replyError" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ t(`support.errors.${replyError}`) }}</p>
              <p v-if="imageInvalid" role="alert" class="text-xs text-red-700 dark:text-red-300">{{ t('support.pasteImageInvalid') }}</p>
              <div class="flex items-center justify-between gap-x-3">
                <p class="text-xs text-slate-500 dark:text-dark-300">{{ t('support.sendShortcuts') }}</p>
                <button type="submit" class="btn btn-primary shrink-0" :disabled="busy || (!draft.trim() && !images.length)">{{ t('support.sendReply') }}</button>
              </div>
            </template>
          </form>
        </section>
      </div>
    </div>
  </AppLayout>
</template>

<style scoped>
.support-inbox-list { max-height: 14rem; }
.support-history { height: clamp(8rem, 40dvh, 24rem); }
@media (min-width: 768px) and (min-height: 560px) {
  .support-workbench { grid-template-rows: minmax(0, 1fr); }
  .support-inbox-list { max-height: none; }
  .support-history { height: auto; }
}
</style>

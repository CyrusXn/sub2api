<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SupportMessage } from '@/api/support'
import SupportImage from './SupportImage.vue'
import SupportMessageText from './SupportMessageText.vue'
import { supportImageCount, supportMessageBody } from './useSupportMessageDraft'

const props = defineProps<{
  messages: SupportMessage[]; staff?: boolean; conversationId?: number; token?: string; human?: boolean
  pending?: { body: string; images?: File[] }
  recentImage?: { id: number; files: File[] }
  reedited?: Set<number>
  responding?: 'thinking' | 'waitingForStaff'
  visitorName?: string; actionsDisabled?: boolean
  visitorReadStaffId?: number; canClaim?: boolean; manualUrl?: string
}>()
const emit = defineEmits<{ cite: [message: SupportMessage]; reedit: [message: SupportMessage]; recall: [message: SupportMessage]; navigate: []; handoff: []; trial: [] }>()
const { t } = useI18n()
const list = ref<HTMLElement>()
const actions = ref<{ message: SupportMessage; anchor: HTMLElement; hover: boolean }>()
const menu = ref<HTMLElement>()
const menuPosition = ref({ left: '0px', top: '0px' })
let hoverClose: ReturnType<typeof setTimeout> | undefined
const owned = (message: SupportMessage) => message.role === (props.staff ? 'staff' : 'visitor')
const recalled = (message: SupportMessage) => !!message.recalled
const ownBubble = 'rounded-tr-sm bg-[#E0E7FF] text-indigo-950'
function keepActions() { clearTimeout(hoverClose) }
function leaveActions() {
  keepActions()
  if (actions.value?.hover) hoverClose = setTimeout(() => closeActions(), 180)
}
function hoverActions(event: PointerEvent, message: SupportMessage) {
  if (event.pointerType === 'mouse') void showActions(event, message, true)
}
onBeforeUnmount(keepActions)
const hasContent = computed(() => props.messages.some(message => message.role !== 'system' && (!recalled(message) || (props.staff && message.role === 'visitor'))))
function sender(role: SupportMessage['role']) {
  return (role === 'visitor' && props.visitorName) || t(`support.roles.${role}`)
}
function closeActions(restoreFocus = false) {
  keepActions()
  if (restoreFocus) actions.value?.anchor.focus()
  actions.value = undefined
}
async function showActions(event: MouseEvent | KeyboardEvent, message: SupportMessage, hover = false) {
  if (props.actionsDisabled) return
  keepActions()
  event.preventDefault()
  const anchor = event.currentTarget as HTMLElement
  const box = anchor.getBoundingClientRect()
  const x = 'clientX' in event && event.button === 2 ? event.clientX : box.left
  const y = 'clientY' in event && event.button === 2 ? event.clientY : box.bottom
  const action = { message, anchor, hover }
  actions.value = action
  await nextTick()
  if (!menu.value || actions.value?.anchor !== anchor || actions.value?.message.id !== message.id) return
  menuPosition.value = {
    left: `${Math.max(8, Math.min(x, window.innerWidth - menu.value.offsetWidth - 8))}px`,
    top: `${Math.max(8, Math.min(y, window.innerHeight - menu.value.offsetHeight - 8))}px`,
  }
  if (!hover) menu.value.querySelector('button')?.focus({ preventScroll: true })
}
watch(() => props.conversationId, () => closeActions())
watch(() => props.actionsDisabled, disabled => { if (disabled) closeActions() })
watch(() => props.messages, messages => {
  if (actions.value && !messages.some(item => item.id === actions.value?.message.id && item.recalled === actions.value?.message.recalled)) closeActions()
})
watch(actions, (action, _, onCleanup) => {
  if (!action) return
  const outside = (event: PointerEvent) => { if (!menu.value?.contains(event.target as Node) && !action.anchor.contains(event.target as Node)) closeActions() }
  const escape = (event: KeyboardEvent) => {
    if (event.key !== 'Escape') return
    event.stopPropagation()
    closeActions(true)
  }
  const resize = () => closeActions()
  document.addEventListener('pointerdown', outside)
  document.addEventListener('keydown', escape, true)
  window.addEventListener('resize', resize)
  onCleanup(() => {
    document.removeEventListener('pointerdown', outside)
    document.removeEventListener('keydown', escape, true)
    window.removeEventListener('resize', resize)
  })
})
watch([() => props.conversationId, () => props.messages.at(-1)?.id, () => props.pending, () => props.responding], ([current, , pending], previous) => {
  const target = list.value
  if (!target || pending || previous?.[2] || current !== previous?.[0] || target.scrollHeight - target.scrollTop - target.clientHeight < 100) {
    void nextTick(() => {
      if (list.value) list.value.scrollTop = props.messages.length || props.pending || props.responding ? list.value.scrollHeight : 0
    })
  }
}, { immediate: true })
</script>

<template>
  <div ref="list" role="log" aria-live="polite" :aria-label="t('support.messages')" class="flex min-h-0 flex-col gap-3 overflow-y-auto px-3 py-4 sm:px-4" @scroll="closeActions()">
    <div v-for="message in messages" :key="message.id" class="flex shrink-0 flex-col" :class="owned(message) ? 'items-end' : 'items-start'">
      <div v-if="recalled(message) && !(staff && message.role === 'visitor')" class="self-center text-center text-xs text-slate-500 dark:text-dark-300">
        {{ t('support.messageRecalled') }}
        <button v-if="owned(message) && !reedited?.has(message.id)" type="button" class="support-quick-link ml-1" :disabled="actionsDisabled" @click="emit('reedit', message)">{{ t('support.reeditMessage') }}</button>
      </div>
      <template v-else>
        <span class="mb-1 max-w-full break-all text-xs text-slate-500 dark:text-dark-300">{{ sender(message.role) }}</span>
        <div class="flex max-w-[90%] items-end gap-2">
          <span v-if="staff && message.role === 'staff' && visitorReadStaffId != null" data-support-receipt class="mb-1 shrink-0 whitespace-nowrap text-xs text-slate-600 dark:text-dark-200">{{ t(message.id <= visitorReadStaffId ? 'support.visitorRead' : 'support.visitorUnread') }}</span>
          <div tabindex="0" class="flex min-w-0 flex-col gap-2 rounded-2xl px-3 py-2 text-sm leading-6" :class="owned(message) ? ownBubble : 'rounded-tl-sm bg-slate-100 text-slate-900 dark:bg-dark-700 dark:text-dark-100'"
          @contextmenu="showActions($event, message)" @keydown.shift.f10.self="showActions($event, message)" @keydown.context-menu.self="showActions($event, message)">
            <SupportMessageText :body="supportMessageBody(message)" :own="owned(message)" :assistant="message.role === 'assistant' && !staff && !human" :actions-disabled="actionsDisabled" :can-claim="canClaim" :manual-url="manualUrl" @navigate="emit('navigate')" @handoff="emit('handoff')" @trial="emit('trial')">
              <div v-if="supportImageCount(message)" class="flex min-w-0 flex-wrap gap-2">
                <SupportImage v-for="index in supportImageCount(message)" :key="index" :message-id="message.id" :image-index="index - 1" :conversation-id="conversationId" :staff="staff" :token="token" :local="recentImage?.id === message.id ? recentImage.files[index - 1] : undefined" />
              </div>
            </SupportMessageText>
            <span v-if="recalled(message)" data-support-recalled-tag class="self-end text-xs text-slate-600 dark:text-dark-300">{{ t('support.recalledTag') }}</span>
          </div>
          <button type="button" data-support-more :aria-label="t('support.messageActions')" :aria-expanded="actions?.message.id === message.id" :disabled="actionsDisabled" class="grid size-6 shrink-0 place-items-center rounded-md text-slate-500 hover:bg-indigo-50 hover:text-indigo-800 focus-visible:outline focus-visible:outline-indigo-500 disabled:opacity-40 dark:text-dark-200 dark:hover:bg-dark-700"
            @pointerenter="hoverActions($event, message)" @pointerleave="leaveActions" @click="showActions($event, message)">
            <svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="currentColor"><circle cx="3" cy="8" r="1.3"/><circle cx="8" cy="8" r="1.3"/><circle cx="13" cy="8" r="1.3"/></svg>
          </button>
        </div>
      </template>
      <slot name="after-message" :message="message" />
    </div>
    <div v-if="pending" data-support-pending class="flex shrink-0 flex-col items-end">
      <span class="mb-1 max-w-full break-all text-xs text-slate-500 dark:text-dark-300">{{ sender(staff ? 'staff' : 'visitor') }}</span>
      <div class="flex max-w-[90%] flex-col gap-2 rounded-2xl px-3 py-2 text-sm leading-6" :class="ownBubble">
        <SupportMessageText :body="pending.body" own>
          <div v-if="pending.images?.length" class="flex min-w-0 flex-wrap gap-2">
            <SupportImage v-for="(file, index) in pending.images" :key="index" :message-id="0" :local="file" />
          </div>
        </SupportMessageText>
      </div>
    </div>
    <slot v-if="!hasContent && !pending && !responding" name="empty">
      <p v-if="!staff" class="text-sm leading-6 text-slate-600 dark:text-dark-200">{{ t(human ? 'support.humanWelcome' : 'support.welcome') }}</p>
    </slot>
    <div v-if="responding" data-support-responding class="flex shrink-0 items-center gap-2 text-xs text-slate-500 dark:text-dark-300">
      <span v-if="responding === 'thinking'" aria-hidden="true" class="flex gap-1 text-indigo-500 dark:text-indigo-300">
        <span v-for="index in 3" :key="index" class="support-thinking-dot h-1 w-1 rounded-full bg-current motion-reduce:animate-none" :style="{ animationDelay: `${(index - 1) * 130}ms` }" />
      </span>
      {{ t(`support.${responding}`) }}
    </div>
    <Teleport to="body">
      <div v-if="actions" ref="menu" data-support-message-actions :style="menuPosition" @pointerenter="keepActions" @pointerleave="leaveActions" class="fixed z-[55] grid min-w-24 gap-1 rounded-lg border border-slate-200 bg-white p-1 text-sm shadow-lg dark:border-dark-700 dark:bg-dark-800">
        <button type="button" class="rounded px-3 py-1.5 text-left hover:bg-indigo-50 focus:bg-indigo-50 dark:hover:bg-dark-700 dark:focus:bg-dark-700" @click="emit('cite', actions.message); closeActions()">{{ t('support.quoteMessage') }}</button>
        <button v-if="conversationId && owned(actions.message) && !recalled(actions.message)" type="button" class="rounded px-3 py-1.5 text-left text-red-700 hover:bg-red-50 focus:bg-red-50 dark:text-red-300 dark:hover:bg-dark-700 dark:focus:bg-dark-700" @click="emit('recall', actions.message); closeActions()">{{ t('support.recallMessage') }}</button>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.support-thinking-dot { animation: support-thinking 1.1s ease-in-out infinite; }
@keyframes support-thinking {
  0%, 70%, 100% { opacity: .45; transform: translateY(0); }
  35% { opacity: 1; transform: translateY(-3px); }
}
@media (prefers-reduced-motion: reduce) {
  .support-thinking-dot { animation: none; }
}
</style>

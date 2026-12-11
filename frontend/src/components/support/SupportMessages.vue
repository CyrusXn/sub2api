<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SupportMessage } from '@/api/support'
import SupportImage from './SupportImage.vue'

const props = defineProps<{
  messages: SupportMessage[]; staff?: boolean; conversationId?: number; token?: string; human?: boolean
  pending?: { body: string; image?: File }
  recentImage?: { id: number; file: File }
  responding?: 'thinking' | 'waitingForStaff'
}>()
const { t } = useI18n()
const list = ref<HTMLElement>()
watch([() => props.conversationId, () => props.messages.at(-1)?.id, () => props.pending, () => props.responding], ([current, , pending], previous) => {
  const target = list.value
  if (!target || pending || previous?.[2] || current !== previous?.[0] || target.scrollHeight - target.scrollTop - target.clientHeight < 100) {
    void nextTick(() => { if (list.value) list.value.scrollTop = list.value.scrollHeight })
  }
}, { immediate: true })
</script>

<template>
  <div ref="list" role="log" aria-live="polite" :aria-label="t('support.messages')" class="min-h-0 space-y-3 overflow-y-auto px-3 py-4 sm:px-4">
    <p v-if="!messages.length && !pending" class="text-sm leading-6 text-slate-600 dark:text-dark-200">{{ t(human ? 'support.humanWelcome' : 'support.welcome') }}</p>
    <div v-for="message in messages" :key="message.id" class="flex flex-col" :class="(staff ? message.role === 'staff' : message.role === 'visitor') ? 'items-end' : 'items-start'">
      <span class="mb-1 text-xs text-slate-500 dark:text-dark-300">{{ t(`support.roles.${message.role}`) }}</span>
      <div class="flex max-w-[90%] flex-col gap-2 rounded-2xl px-3 py-2 text-sm leading-6" :class="(staff ? message.role === 'staff' : message.role === 'visitor') ? 'rounded-tr-sm bg-indigo-700 text-white dark:bg-indigo-500' : 'rounded-tl-sm bg-slate-100 text-slate-900 dark:bg-dark-700 dark:text-dark-100'">
        <SupportImage v-if="message.has_image" :message-id="message.id" :conversation-id="conversationId" :staff="staff" :token="token" :local="recentImage?.id === message.id ? recentImage.file : undefined" />
        <p v-if="!message.has_image || (message.body && message.body !== '[图片]')" class="whitespace-pre-wrap break-words [overflow-wrap:anywhere]">{{ message.body }}</p>
      </div>
    </div>
    <div v-if="pending" data-support-pending class="flex flex-col items-end">
      <div class="flex max-w-[90%] flex-col gap-1.5 rounded-2xl rounded-tr-sm bg-indigo-700 px-3 py-2 text-sm leading-6 text-white dark:bg-indigo-500">
        <SupportImage v-if="pending.image" :message-id="0" :local="pending.image" />
        <p v-if="pending.body" class="whitespace-pre-wrap break-words [overflow-wrap:anywhere]">{{ pending.body }}</p>
      </div>
      <span class="mt-1 text-xs text-slate-500 dark:text-dark-300">{{ t(pending.image ? 'support.sendingImage' : 'support.sendingMessage') }}</span>
    </div>
    <div v-if="responding" data-support-responding class="flex items-center gap-2 text-xs text-slate-500 dark:text-dark-300">
      <span v-if="responding === 'thinking'" aria-hidden="true" class="flex gap-1 text-indigo-500 dark:text-indigo-300">
        <span v-for="index in 3" :key="index" class="support-thinking-dot h-1 w-1 rounded-full bg-current motion-reduce:animate-none" :style="{ animationDelay: `${(index - 1) * 130}ms` }" />
      </span>
      {{ t(`support.${responding}`) }}
    </div>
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

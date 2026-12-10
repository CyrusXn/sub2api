<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SupportMessage } from '@/api/support'
import SupportImage from './SupportImage.vue'

const props = defineProps<{ messages: SupportMessage[]; staff?: boolean; conversationId?: number; token?: string; human?: boolean }>()
const { t } = useI18n()
const list = ref<HTMLElement>()
watch([() => props.conversationId, () => props.messages.at(-1)?.id], ([current], previous) => {
  const target = list.value
  if (!target || current !== previous?.[0] || target.scrollHeight - target.scrollTop - target.clientHeight < 100) {
    void nextTick(() => { if (list.value) list.value.scrollTop = list.value.scrollHeight })
  }
}, { immediate: true })
</script>

<template>
  <div ref="list" role="log" aria-live="polite" :aria-label="t('support.messages')" class="min-h-0 space-y-3 overflow-y-auto px-3 py-4 sm:px-4">
    <p v-if="!messages.length" class="text-sm leading-6 text-slate-600 dark:text-dark-200">{{ t(human ? 'support.humanWelcome' : 'support.welcome') }}</p>
    <div v-for="message in messages" :key="message.id" class="flex flex-col" :class="(staff ? message.role === 'staff' : message.role === 'visitor') ? 'items-end' : 'items-start'">
      <span class="mb-1 text-xs text-slate-500 dark:text-dark-300">{{ t(`support.roles.${message.role}`) }}</span>
      <div class="flex max-w-[90%] flex-col gap-2 rounded-2xl px-3 py-2 text-sm leading-6" :class="(staff ? message.role === 'staff' : message.role === 'visitor') ? 'rounded-tr-sm bg-indigo-700 text-white dark:bg-indigo-500' : 'rounded-tl-sm bg-slate-100 text-slate-900 dark:bg-dark-700 dark:text-dark-100'">
        <p v-if="!message.has_image || (message.body && message.body !== '[图片]')" class="whitespace-pre-wrap break-words [overflow-wrap:anywhere]">{{ message.body }}</p>
        <SupportImage v-if="message.has_image" :message-id="message.id" :conversation-id="conversationId" :staff="staff" :token="token" />
      </div>
    </div>
  </div>
</template>

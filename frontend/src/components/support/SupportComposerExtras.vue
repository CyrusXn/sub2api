<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import SupportDraftImage from './SupportDraftImage.vue'

defineProps<{ quote: string; images: File[]; disabled: boolean }>()
defineEmits<{ clearQuote: []; remove: [index: number] }>()
const { t } = useI18n()
</script>

<template>
  <div v-if="quote" class="mx-3 mt-2 flex min-w-0 items-center gap-2 rounded border-l-2 border-indigo-400 bg-indigo-50 px-2 py-1 text-xs text-indigo-900 dark:bg-indigo-950/50 dark:text-indigo-100">
    <p class="flex-1 truncate" :title="quote">{{ quote }}</p>
    <button type="button" class="support-quick-link shrink-0" :disabled="disabled" @click="$emit('clearQuote')">{{ t('support.cancelQuote') }}</button>
  </div>
  <div v-if="images.length" class="flex min-w-0 gap-3 overflow-x-auto px-3 pb-1 pt-2" :aria-label="t('support.draftImages')">
    <SupportDraftImage v-for="(image, index) in images" :key="index" :image="image" :disabled="disabled" @clear="$emit('remove', index)" />
  </div>
</template>

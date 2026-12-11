<script setup lang="ts">
import { useI18n } from 'vue-i18n'
defineProps<{ invalid: boolean; disabled: boolean }>()
defineEmits<{ choose: [event: Event] }>()
const { t } = useI18n()
</script>
<template>
  <div class="flex items-center gap-2 text-xs">
    <label class="btn btn-secondary shrink-0 cursor-pointer !px-2.5 !py-1.5 focus-within:ring-2 focus-within:ring-indigo-500" :class="disabled && 'pointer-events-none opacity-50'">
      {{ t('support.chooseImage') }}
      <input type="file" accept="image/png,image/jpeg" multiple class="sr-only" :disabled="disabled" @change="$emit('choose', $event)" />
    </label>
    <span :role="invalid ? 'alert' : undefined" :class="invalid ? 'text-red-700 dark:text-red-300' : 'text-slate-500 dark:text-dark-300'">{{ t('support.imageHint') }}</span>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
defineProps<{ image?: File; invalid: boolean; disabled: boolean }>()
defineEmits<{ choose: [event: Event]; clear: [] }>()
const { t } = useI18n()
</script>
<template>
  <div class="flex flex-wrap items-center gap-2 text-xs">
    <label class="btn btn-secondary cursor-pointer focus-within:ring-2 focus-within:ring-indigo-500" :class="disabled && 'pointer-events-none opacity-50'">
      {{ t('support.chooseImage') }}
      <input type="file" accept="image/png,image/jpeg" class="sr-only" :disabled="disabled" @change="$emit('choose', $event)" />
    </label>
    <span v-if="image" class="max-w-44 truncate" :title="image.name">{{ image.name || t('support.imageAlt') }}</span>
    <button v-if="image" type="button" class="text-indigo-700 underline dark:text-indigo-300" :disabled="disabled" @click="$emit('clear')">{{ t('support.removeImage') }}</button>
    <span v-if="invalid" role="alert" class="text-red-700 dark:text-red-300">{{ t('support.imageHint') }}</span>
    <span v-else-if="!image" class="text-slate-500 dark:text-dark-300">{{ t('support.imageHint') }}</span>
  </div>
</template>

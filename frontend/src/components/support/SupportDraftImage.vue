<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useSupportImagePreview } from './useSupportImage'
const props = defineProps<{ image: File; disabled: boolean }>()
defineEmits<{ clear: [] }>()
const { t } = useI18n()
const preview = useSupportImagePreview(() => props.image)
</script>

<template>
  <div class="flex items-start gap-2 px-3 pt-2">
    <img v-if="preview" :src="preview" :alt="t('support.imageAlt')" class="h-14 max-w-28 rounded-md object-contain" />
    <button type="button" class="text-xs text-indigo-700 underline dark:text-indigo-300" :disabled="disabled" @click="$emit('clear')">{{ t('support.removeImage') }}</button>
  </div>
</template>

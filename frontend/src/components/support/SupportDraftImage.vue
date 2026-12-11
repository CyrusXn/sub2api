<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { useSupportImagePreview } from './useSupportImage'
import SupportImagePreview from './SupportImagePreview.vue'
const props = defineProps<{ image: File; disabled: boolean }>()
defineEmits<{ clear: [] }>()
const { t } = useI18n()
const preview = useSupportImagePreview(() => props.image)
</script>

<template>
  <div class="group relative shrink-0">
    <SupportImagePreview v-if="preview" :src="preview" thumbnail-class="block h-14 max-w-24 rounded-md object-contain" />
    <button type="button" class="support-image-remove absolute -right-1 -top-1 grid h-5 w-5 place-items-center rounded-full bg-neutral-500 text-white focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-indigo-500"
      :aria-label="t('support.removeImage')" :disabled="disabled" @click="$emit('clear')"><Icon name="x" size="xs" :stroke-width="1.75" aria-hidden="true" /></button>
  </div>
</template>

<style scoped>
@media (hover: hover) and (pointer: fine) {
  .support-image-remove:not(:focus-visible) { opacity: 0; }
  .group:hover .support-image-remove, .group:focus-within .support-image-remove { opacity: 1; }
}
</style>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'

const props = defineProps<{ src: string; thumbnailClass: string }>()
defineEmits<{ error: [] }>()
const { t } = useI18n()
const open = ref(false)
const opened = ref(false)
function show() { opened.value = true; open.value = true }
watch(() => props.src, () => { open.value = false })
</script>

<template>
  <button type="button" class="block w-fit max-w-full cursor-zoom-in rounded-lg focus-visible:outline focus-visible:outline-2 focus-visible:outline-indigo-500"
    :aria-label="t('support.openImage')" @click="show">
    <img :src="src" :alt="t('support.imageAlt')" :class="thumbnailClass" @error="$emit('error')" />
  </button>
  <BaseDialog v-if="opened" :show="open" width="full" :z-index="60" close-on-click-outside :title="t('support.imageAlt')" @close="open = false">
    <img :src="src" :alt="t('support.imageAlt')" class="mx-auto block max-h-[75dvh] max-w-full object-contain" />
  </BaseDialog>
</template>

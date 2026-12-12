<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminSupport, visitorSupport } from '@/api/support'
import { useSupportImagePreview } from './useSupportImage'
import SupportImagePreview from './SupportImagePreview.vue'
const props = withDefaults(defineProps<{ messageId: number; imageIndex?: number; conversationId?: number; token?: string; staff?: boolean; local?: File }>(), { imageIndex: 0 })
const { t } = useI18n()
const preview = useSupportImagePreview(() => props.local)
const url = ref('')
const failed = ref(false)
const visible = ref(false)
const target = ref<HTMLElement>()
watch(target, (el, _, onCleanup) => {
  if (!el) return
  if (typeof IntersectionObserver === 'undefined') { visible.value = true; return }
  const observer = new IntersectionObserver(entries => {
    if (entries.some(entry => entry.isIntersecting)) { visible.value = true; observer.disconnect() }
  }, { rootMargin: '100px' })
  observer.observe(el)
  onCleanup(() => observer.disconnect())
})
watch([visible, () => props.token, () => props.conversationId, () => props.messageId, () => props.imageIndex, () => props.local], async ([show, token, id, message, index, local], _, onCleanup) => {
  if (url.value) URL.revokeObjectURL(url.value)
  url.value = ''
  failed.value = false
  if (local || !show || (!token && !(props.staff && id))) return
  let cancelled = false
  onCleanup(() => { cancelled = true })
  try {
    const blob = props.staff && id ? await adminSupport.image(id, message, index) : await visitorSupport.image(token!, message, index)
    if (!cancelled) {
      if (!blob.type.startsWith('image/') || !blob.size) throw new Error('Invalid support image response')
      url.value = URL.createObjectURL(blob)
    }
  } catch { if (!cancelled) failed.value = true }
}, { immediate: true })
onBeforeUnmount(() => { if (url.value) URL.revokeObjectURL(url.value) })
</script>
<template>
  <div ref="target" class="flex h-24 min-w-0 max-w-full items-center">
    <SupportImagePreview v-if="(preview || url) && !failed" :src="preview || url" thumbnail-class="block max-h-24 max-w-[min(100%,12rem)] rounded-lg object-contain" @error="failed = true" />
    <span v-else class="text-xs opacity-80">{{ t(failed ? 'support.imageLoadFailed' : 'support.loading') }}</span>
  </div>
</template>

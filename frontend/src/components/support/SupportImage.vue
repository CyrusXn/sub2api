<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminSupport, visitorSupport } from '@/api/support'
const props = defineProps<{ messageId: number; conversationId?: number; token?: string; staff?: boolean }>()
const { t } = useI18n()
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
watch([visible, () => props.token, () => props.conversationId, () => props.messageId], async ([show, token, id, message], _, onCleanup) => {
  if (url.value) URL.revokeObjectURL(url.value)
  url.value = ''
  failed.value = false
  if (!show || (!token && !(props.staff && id))) return
  let cancelled = false
  onCleanup(() => { cancelled = true })
  try {
    const blob = props.staff && id ? await adminSupport.image(id, message) : await visitorSupport.image(token!, message)
    if (!cancelled) {
      if (!blob.type.startsWith('image/') || !blob.size) throw new Error('Invalid support image response')
      url.value = URL.createObjectURL(blob)
    }
  } catch { if (!cancelled) failed.value = true }
}, { immediate: true })
onBeforeUnmount(() => { if (url.value) URL.revokeObjectURL(url.value) })
</script>
<template>
  <div ref="target" class="min-h-5 min-w-0">
    <a v-if="url && !failed" :href="url" target="_blank" rel="noopener noreferrer" class="block w-fit max-w-full" :aria-label="t('support.openImage')">
      <img :src="url" :alt="t('support.imageAlt')" class="block max-h-72 max-w-full rounded-xl object-contain" @error="failed = true" />
    </a>
    <span v-else class="text-xs opacity-80">{{ t(failed ? 'support.imageLoadFailed' : 'support.loading') }}</span>
  </div>
</template>

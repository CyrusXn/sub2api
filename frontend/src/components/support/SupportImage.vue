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
    if (!cancelled) url.value = URL.createObjectURL(blob)
  } catch { if (!cancelled) failed.value = true }
}, { immediate: true })
onBeforeUnmount(() => { if (url.value) URL.revokeObjectURL(url.value) })
</script>
<template>
  <div ref="target" class="mt-1 min-h-5 max-w-[90%]">
    <a v-if="url" :href="url" target="_blank" rel="noopener noreferrer" class="block" :aria-label="t('support.openImage')">
      <img :src="url" :alt="t('support.imageAlt')" class="max-h-72 max-w-full rounded-xl object-contain" />
    </a>
    <span v-else class="text-xs text-slate-500 dark:text-dark-300">{{ t(failed ? 'support.imageLoadFailed' : 'support.imageAlt') }}</span>
  </div>
</template>

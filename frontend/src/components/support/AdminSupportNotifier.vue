<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminSupport } from '@/api/support'
import Icon from '@/components/icons/Icon.vue'
import { newAdminVisitorMessageIDs, notifySupport } from './notifications'
import { unreadBadge } from './interactions'
import { useSupportLauncherDrag } from './useSupportLauncherDrag'

const props = defineProps<{ adminId: number; showLauncher?: boolean; offsetLauncher?: boolean }>()
const { t } = useI18n()
const unreadCount = ref(0)
const { launcher, launcherStyle, dragging, startDrag, moveDrag, endDrag, preventDragClick, keepInViewport } =
  useSupportLauncherDrag<HTMLAnchorElement>(computed(() => `support:workbench-position:${props.adminId}`))
watch(unreadCount, keepInViewport, { flush: 'post' })
let poll: ReturnType<typeof setInterval> | undefined
let active = false
let busy = false
let initialized = false
const seenVisitorIDs = new Map<number, number>()
function pollWhenActive() {
  if (document.visibilityState === 'visible') void check()
}
async function check() {
  if (!active || busy) return
  busy = true
  const adminId = props.adminId
  try {
    const { items } = await adminSupport.unread()
    if (!active || adminId !== props.adminId) return
    unreadCount.value = items.reduce((total, item) => total + (item.unread_count ?? 0), 0)
    const notices = newAdminVisitorMessageIDs(items, adminId, seenVisitorIDs, !initialized)
    initialized = true
    for (const key of notices) {
      if (await notifySupport(key, t('support.adminTitle'), t('support.newVisitor'))) {
        const [, , conversationId, visitorMessageId] = key.split(':').map(Number)
        seenVisitorIDs.set(conversationId, Math.max(seenVisitorIDs.get(conversationId) || 0, visitorMessageId))
      }
    }
  } catch (error) {
    if (import.meta.env.DEV) console.debug('[Support notifications] Unread poll failed', error)
  }
  finally { busy = false }
}
onMounted(() => {
  active = true
  poll = setInterval(() => void check(), 4000)
  void check()
  window.addEventListener('focus', pollWhenActive)
  document.addEventListener('visibilitychange', pollWhenActive)
})
onUnmounted(() => {
  active = false
  clearInterval(poll)
  window.removeEventListener('focus', pollWhenActive)
  document.removeEventListener('visibilitychange', pollWhenActive)
})
</script>

<template>
  <Teleport to="body">
    <RouterLink v-if="showLauncher" to="/admin/support" custom v-slot="{ href, navigate }">
      <a ref="launcher" :href="href" :draggable="false" class="btn btn-primary fixed right-4 z-30 !h-12 !min-w-12 touch-none select-none gap-2 !rounded-full !px-3 !py-0 shadow-lg shadow-indigo-950/25 sm:right-6 sm:!px-4"
        :class="[offsetLauncher ? 'bottom-20 sm:bottom-[5.25rem]' : 'bottom-5 sm:bottom-6', dragging ? 'cursor-grabbing' : 'cursor-grab']"
        :style="launcherStyle"
        :aria-label="unreadCount ? `${t('support.adminTitle')} · ${t('support.unreadMessages', { count: unreadCount })}` : t('support.adminTitle')"
        @pointerdown="startDrag" @pointermove="moveDrag" @pointerup="endDrag" @pointercancel="endDrag" @lostpointercapture="endDrag" @click="preventDragClick($event); navigate($event)">
      <Icon name="chat" size="lg" aria-hidden="true" />
      <span class="hidden sm:inline">{{ t('support.adminTitle') }}</span>
      <span v-if="unreadCount" aria-hidden="true" class="rounded-full bg-amber-200 px-1.5 py-0.5 text-xs font-bold text-amber-950">{{ unreadBadge(unreadCount) }}</span>
      </a>
    </RouterLink>
  </Teleport>
</template>

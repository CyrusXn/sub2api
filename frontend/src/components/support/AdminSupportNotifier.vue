<script setup lang="ts">
import { onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminSupport } from '@/api/support'
import { newAdminVisitorMessageIDs, notifySupport } from './notifications'

const props = defineProps<{ adminId: number }>()
const { t } = useI18n()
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

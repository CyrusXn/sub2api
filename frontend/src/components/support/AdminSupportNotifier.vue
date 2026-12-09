<script setup lang="ts">
import { onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminSupport } from '@/api/support'
import { adminSupportNoticeKeys, notifySupport } from './notifications'

const props = defineProps<{ adminId: number }>()
const { t } = useI18n()
let poll: ReturnType<typeof setInterval> | undefined
let active = false
let busy = false
async function check() {
  if (!active || busy || typeof Notification === 'undefined' || Notification.permission !== 'granted') return
  busy = true
  const adminId = props.adminId
  try {
    const { items } = await adminSupport.inbox()
    if (!active || adminId !== props.adminId) return
    for (const key of adminSupportNoticeKeys(adminId, items)) {
      notifySupport(key, t('support.adminTitle'), t('support.newVisitor'))
    }
  } catch { /* 后台轮询异常不打扰管理员的其他操作。 */ }
  finally { busy = false }
}
onMounted(() => {
  active = true
  poll = setInterval(() => void check(), 15000)
  void check()
})
onUnmounted(() => { active = false; clearInterval(poll) })
</script>

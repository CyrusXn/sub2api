<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'
import { useAnnouncementStore, useAppStore, useAuthStore } from '@/stores'
import { showBrowserNotification } from '@/components/support/notifications'
import { deliverAnnouncementNotices, deliverBalanceNotices, type DesktopBalanceSnapshot, type DesktopNoticeKind, type DesktopNoticeState } from './desktopNotices'

const props = defineProps<{ userId: number }>()
const { t } = useI18n()
const router = useRouter()
const announcementStore = useAnnouncementStore()
const app = useAppStore()
const auth = useAuthStore()
const storageKey = `desktop-notices:v1:${props.userId}`
const controller = new AbortController()
let state: DesktopNoticeState = { stage: 0, epoch: null, rejections: 0, announcements: null }
let busy = false
let timer: ReturnType<typeof setInterval>
let announcementsAt = 0

function canNotify() {
  return !controller.signal.aborted && auth.isAuthenticated && auth.user?.id === props.userId &&
    typeof Notification !== 'undefined' && Notification.permission === 'granted'
}

async function show(kind: DesktopNoticeKind, key: string, title?: string) {
  if (!canNotify()) return false
  const strong = kind === 'rejection' || kind === 'insufficient'
  const titleChars = Array.from(title?.replace(/\s+/g, ' ').trim() ?? '')
  const headline = titleChars.length > 26 ? `${titleChars.slice(0, 25).join('')}…` : titleChars.join('')
  try {
    await showBrowserNotification(t(`desktopNotices.${kind}.title`), {
      body: t(`desktopNotices.${kind}.body`, { title: headline }),
      tag: `${storageKey}:${kind}:${key}`,
      ...(strong ? { requireInteraction: true, silent: false } : {}),
    }, kind === 'announcement' ? undefined : () => {
      if (!canNotify()) return
      const settings = app.cachedPublicSettings
      void router.push(settings?.payment_enabled && !settings.payment_balance_disabled ? '/purchase' : '/redeem')
    })
    return true
  } catch {
    return false
  }
}

async function poll() {
  if (!canNotify() || busy) return
  busy = true
  try {
    const start = Date.now()
    const [balance, hasAnnouncements] = await Promise.all([
      apiClient.get<DesktopBalanceSnapshot>('/user/desktop-balance-notice', { signal: controller.signal }).then(r => r.data, () => null),
      start - announcementsAt >= 60_000 ? announcementStore.fetchAnnouncements(true) : Promise.resolve(false),
    ])
    if (hasAnnouncements) announcementsAt = start
    const deliver = async () => {
      if (!canNotify()) return
      // 与本账号的其他本站页签共用游标；不拿锁等待网络。
      try {
        const saved = localStorage.getItem(storageKey)
        if (saved) state = JSON.parse(saved) as DesktopNoticeState
      } catch { /* 存储不可用时仍使用本页游标。 */ }
      if (balance && start >= (state.balanceCheckedAt ?? 0)) {
        state.balanceCheckedAt = start
        await deliverBalanceNotices(state, balance, show)
      }
      if (hasAnnouncements && canNotify()) await deliverAnnouncementNotices(state, announcementStore.announcements, show)
      try { localStorage.setItem(storageKey, JSON.stringify(state)) } catch { /* 不阻断桌面提醒。 */ }
    }
    if (navigator.locks?.request) await navigator.locks.request(storageKey, deliver)
    else await deliver()
  } finally {
    busy = false
  }
}

function refresh() { void poll() }
function refreshWhenVisible() { if (document.visibilityState === 'visible') refresh() }
onMounted(() => {
  refresh()
  timer = setInterval(refresh, 15_000)
  window.addEventListener('focus', refresh)
  document.addEventListener('visibilitychange', refreshWhenVisible)
  window.addEventListener('sub2api:desktop-permission', refresh)
})
onBeforeUnmount(() => {
  controller.abort()
  clearInterval(timer)
  window.removeEventListener('focus', refresh)
  document.removeEventListener('visibilitychange', refreshWhenVisible)
  window.removeEventListener('sub2api:desktop-permission', refresh)
})
</script>

<template></template>

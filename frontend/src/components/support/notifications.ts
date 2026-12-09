import type { SupportConversation, SupportMessage } from '@/api/support'

export const supportEvent = 'sub2api:open-support'
export function openTrialSupport() { window.dispatchEvent(new Event(supportEvent)) }

export function readSupportValue(key: string) {
  try { return localStorage.getItem(`support:${key}`) || '' } catch { return '' }
}
export function writeSupportValue(key: string, value: string) {
  try {
    if (value) localStorage.setItem(`support:${key}`, value)
    else localStorage.removeItem(`support:${key}`)
  } catch { /* 隐私模式下仍允许使用当前页面的客服。 */ }
}

export function newStaffMessageIDs(messages: Pick<SupportMessage, 'id' | 'role'>[], cursor: number, conversationVisible = false) {
  if (conversationVisible) return []
  return messages.filter(item => item.role === 'staff' && item.id > cursor).map(item => item.id)
}

export function adminSupportNoticeKeys(adminId: number, items: Pick<SupportConversation, 'id' | 'latest_visitor_id' | 'needs_reply'>[]) {
  return items.filter(item => item.needs_reply && item.latest_visitor_id > 0)
    .map(item => `admin:${adminId}:${item.id}:${item.latest_visitor_id}`)
}

type ShowNotification = (title: string, options: NotificationOptions) => unknown
const inMemory = new Map<string, number>()
export async function deliverSupportNotice(key: string, title: string, body: string, show: ShowNotification) {
  const position = key.lastIndexOf(':')
  const channel = `notified:${key.slice(0, position)}`
  const id = Number(key.slice(position + 1))
  const deliver = () => {
    const previous = Math.max(inMemory.get(channel) || 0, Number(readSupportValue(channel)) || 0)
    if (id <= previous) return
    show(title, { body, tag: `support:${key}` })
    inMemory.set(channel, id)
    writeSupportValue(channel, String(id))
  }
  // 多个标签页同时收到时，拿锁再读共享游标；不支持锁的浏览器仍使用相同通知 tag。
  if (navigator.locks?.request) await navigator.locks.request(`support:${channel}`, deliver)
  else deliver()
}

export function notifySupport(key: string, title: string, body: string) {
  if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
    void deliverSupportNotice(key, title, body, (name, options) => new Notification(name, options)).catch(() => {})
  }
}

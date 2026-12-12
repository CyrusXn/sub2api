import type { SupportConversation, SupportMessage } from '@/api/support'

export const supportEvent = 'sub2api:open-support'
export function openTrialSupport() { window.dispatchEvent(new Event(supportEvent)) }
export const supportChatEvent = 'sub2api:open-support-chat'
export function openOnlineSupport() { window.dispatchEvent(new Event(supportChatEvent)) }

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

type AdminUnreadConversation = Pick<SupportConversation, 'id' | 'latest_visitor_id'> & Partial<Pick<SupportConversation, 'unread_count'>>

// 未读接口首轮仅建基线；后续以访客消息 ID 为准，不依赖 needs_reply（管理员打开或回复后它会变化）。
export function newAdminVisitorMessageIDs(
  items: AdminUnreadConversation[],
  adminId: number,
  seen: Map<number, number>,
  initialize = false,
) {
  const notices: string[] = []
  for (const item of items) {
    if (initialize) {
      seen.set(item.id, Math.max(seen.get(item.id) || 0, item.latest_visitor_id))
      continue
    }
    const isUnread = item.unread_count === undefined || item.unread_count > 0
    if (isUnread && item.latest_visitor_id > (seen.get(item.id) || 0)) {
      notices.push(`admin:${adminId}:${item.id}:${item.latest_visitor_id}`)
    }
  }
  return notices
}

type ShowNotification = (title: string, options: NotificationOptions) => unknown | Promise<unknown>
const inMemory = new Map<string, number>()
export async function deliverSupportNotice(key: string, title: string, body: string, show: ShowNotification) {
  const position = key.lastIndexOf(':')
  const channel = `notified:${key.slice(0, position)}`
  const id = Number(key.slice(position + 1))
  const deliver = async () => {
    const previous = Math.max(inMemory.get(channel) || 0, Number(readSupportValue(channel)) || 0)
    if (id <= previous) return true
    try {
      await show(title, { body, tag: `support:${key}` })
    } catch (error) {
      debugNotificationError('Display failed', error)
      throw error
    }
    inMemory.set(channel, id)
    writeSupportValue(channel, String(id))
    return true
  }
  // 多个标签页同时收到时，拿锁再读共享游标；不支持锁的浏览器仍使用相同通知 tag。
  if (navigator.locks?.request) return navigator.locks.request(`support:${channel}`, deliver)
  return deliver()
}

function debugNotificationError(action: string, error: unknown) {
  if (import.meta.env.DEV) console.debug(`[Support notifications] ${action}`, error)
}

export async function requestSupportNotificationPermission(): Promise<NotificationPermission | 'unsupported'> {
  if (typeof Notification === 'undefined' || typeof Notification.requestPermission !== 'function') return 'unsupported'
  if (Notification.permission !== 'default') return Notification.permission
  try {
    return await Notification.requestPermission()
  } catch (error) {
    debugNotificationError('Permission request failed', error)
    return Notification.permission
  }
}

export async function showBrowserNotification(name: string, options: NotificationOptions, onClick?: () => void) {
  if (!onClick) {
    let registration: ServiceWorkerRegistration | undefined
    try {
      registration = await navigator.serviceWorker?.getRegistration?.()
    } catch (error) {
      debugNotificationError('Service worker lookup failed', error)
    }
    if (registration?.showNotification) {
      try {
        await registration.showNotification(name, options)
        return
      } catch (error) {
        debugNotificationError('Service worker display failed', error)
      }
    }
  }
  const notification = new Notification(name, options)
  if (onClick) notification.onclick = () => {
    notification.close()
    window.focus()
    onClick()
  }
}

export async function notifySupport(key: string, title: string, body: string): Promise<boolean> {
  if (typeof Notification === 'undefined' || Notification.permission !== 'granted') return false
  try {
    return await deliverSupportNotice(key, title, body, showBrowserNotification)
  } catch (error) {
    debugNotificationError('Notification delivery failed', error)
    return false
  }
}

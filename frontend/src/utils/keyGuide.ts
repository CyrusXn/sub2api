import type { User } from '@/types'

const month = 30 * 24 * 60 * 60 * 1000
const pendingKey = (id: number) => `key-guide:pending:${id}`

// 只记录成功登录，不把网页刷新、令牌续期或 API 调用当作一次新登录。
export function noteGuideLogin(user: User, returning?: boolean, now = Date.now()) {
  if (user.role !== 'user') return
  const key = `key-guide:login:${user.id}`
  const previous = Number(localStorage.getItem(key))
  const age = now - Date.parse(user.created_at)
  const newlyRegistered = age >= 0 && age < 24 * 60 * 60 * 1000
  if (returning ?? (previous ? now - previous >= month : newlyRegistered)) {
    sessionStorage.setItem(pendingKey(user.id), '1')
  } else {
    consumeGuide(user.id)
  }
  localStorage.setItem(key, String(now))
}

export function guidePending(id: number) {
  return sessionStorage.getItem(pendingKey(id)) === '1'
}

export function consumeGuide(id: number) {
  sessionStorage.removeItem(pendingKey(id))
}

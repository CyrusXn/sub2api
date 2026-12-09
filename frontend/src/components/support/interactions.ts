const trialIntentKey = 'support:trial-intent'
let trialIntent = 0

export function beginTrialIntent() {
  trialIntent = Date.now()
  try { sessionStorage.setItem(trialIntentKey, String(trialIntent)) } catch { /* 当前标签页仍可完成申领。 */ }
}

export function consumeTrialIntent() {
  let startedAt = trialIntent
  trialIntent = 0
  try {
    startedAt = Math.max(startedAt, Number(sessionStorage.getItem(trialIntentKey)) || 0)
    sessionStorage.removeItem(trialIntentKey)
  } catch { /* 无持久存储时使用内存记录。 */ }
  return startedAt > 0 && Date.now() - startedAt < 30 * 60 * 1000
}

export type ContactType = 'qq' | 'wechat'
export function contactIsValid(type: ContactType, value: string) {
  return (type === 'qq' ? /^[1-9][0-9]{4,9}$/ : /^[A-Za-z][A-Za-z0-9_-]{5,19}$/).test(value.trim())
}

export function formatSupportTitle(item: { id: number; account?: string; username?: string }, visitor: (id: number) => string) {
  const name = item.account ? `${item.account}${item.username ? `（${item.username}）` : ''}` : visitor(item.id)
  return `#${item.id}：${name}`
}

export function unreadBadge(count = 0) {
  return count <= 0 ? '' : count > 99 ? '99+' : String(count)
}

export function handleSendEnter(event: KeyboardEvent, send: () => void) {
  if (event.shiftKey || event.isComposing || event.keyCode === 229) return
  event.preventDefault()
  if (!event.repeat) send()
}

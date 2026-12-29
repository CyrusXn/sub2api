import { isMonitorAlertAnnouncement } from '@/utils/announcement'

export type DesktopNoticeKind = 'low10' | 'low5' | 'insufficient' | 'rejection' | 'announcement'

export interface DesktopBalanceSnapshot {
  stage: 0 | 1 | 2 | 3
  epoch: string
  rejections: number
}

export interface DesktopNoticeState {
  stage: DesktopBalanceSnapshot['stage']
  epoch: string | null
  rejections: number
  announcements: number[] | null
  balanceCheckedAt?: number
  balanceInitialized?: boolean
}

type ShowNotice = (kind: DesktopNoticeKind, key: string, title?: string) => Promise<boolean>

export async function deliverBalanceNotices(state: DesktopNoticeState, snapshot: DesktopBalanceSnapshot, show: ShowNotice) {
  // 初次打开只提示当前档位；已观察到的下降可一次跨过多个档位。
  if (snapshot.stage === 0) state.stage = 0
  const first = state.balanceInitialized ? state.stage + 1 : snapshot.stage
  if (snapshot.stage === 0 || state.stage >= snapshot.stage) state.balanceInitialized = true
  for (let stage = first; stage > 0 && stage <= snapshot.stage; stage++) {
    const kind = stage === 1 ? 'low10' : stage === 2 ? 'low5' : 'insufficient'
    if (!await show(kind, kind)) break
    state.stage = stage as DesktopBalanceSnapshot['stage']
    state.balanceInitialized = true
  }

  if (state.epoch !== snapshot.epoch) {
    // 启用时不补发历史请求；Redis 计数换代后仍提醒当前会话的新请求。
    state.rejections = state.epoch === null ? snapshot.rejections : 0
    state.epoch = snapshot.epoch
  }
  // 一条拒绝对应一个不同的通知 tag。单轮分批，防止大量并发阻塞页面；下轮接着处理。
  const end = Math.min(snapshot.rejections, state.rejections + 50)
  while (state.rejections < end) {
    const next = state.rejections + 1
    if (!await show('rejection', `${snapshot.epoch}:${next}`)) break
    state.rejections = next
  }
}

export async function deliverAnnouncementNotices(
  state: DesktopNoticeState,
  items: { id: number; title: string }[],
  show: ShowNotice,
) {
  if (state.announcements === null) {
    state.announcements = items.filter(item => !isMonitorAlertAnnouncement(item)).map(({ id }) => id)
    return
  }
  const seen = new Set(state.announcements)
  for (const item of items) {
    if (seen.has(item.id) || isMonitorAlertAnnouncement(item)) continue
    if (await show('announcement', String(item.id), item.title)) {
      state.announcements.push(item.id)
      seen.add(item.id)
    }
  }
}

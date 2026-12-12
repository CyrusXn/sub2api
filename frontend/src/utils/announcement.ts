import type { UserAnnouncement } from '@/types'

// 监控告警复用 announcements 存储；用后端固定标题前缀识别，避免它们混入普通公告展示。
export function isMonitorAlertAnnouncement(item: Pick<UserAnnouncement, 'title'>): boolean {
  return item.title.startsWith('渠道监控告警：')
}

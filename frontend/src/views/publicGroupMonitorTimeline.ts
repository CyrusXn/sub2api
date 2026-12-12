import type { GroupMonitorPoint } from '@/api/publicGroupMonitor'

export function monitorTimeline(points: GroupMonitorPoint[], through: number, span: number, count = 24) {
  const from = through - span
  const slots: (GroupMonitorPoint | undefined)[] = Array.from({ length: count })
  let previous: GroupMonitorPoint | undefined
  for (const point of points) {
    const time = Date.parse(point.checked_at)
    if (!Number.isFinite(time) || time > through || point.status === 'unknown') continue
    if (time < from) {
      if (!previous || time > Date.parse(previous.checked_at)) previous = point
      continue
    }
    const i = Math.min(count - 1, Math.floor((time - from) * count / span))
    const existing = slots[i]
    if (!existing || time > Date.parse(existing.checked_at) ||
      (time === Date.parse(existing.checked_at) && point.source === 'traffic')) slots[i] = point
  }
  return slots.map(point => (previous = point ?? previous))
}

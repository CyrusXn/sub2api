import { expect, it } from 'vitest'
import { monitorTimeline } from '../publicGroupMonitorTimeline'
import type { GroupMonitorPoint } from '@/api/publicGroupMonitor'

const point = (minute: number, status: GroupMonitorPoint['status']): GroupMonitorPoint => ({
  source: 'traffic', status, latency_ms: null, checked_at: new Date(minute * 60_000).toISOString(),
})

it('只向后沿用已发生的样本，不把后续故障涂到之前的时间段', () => {
  const anchor = point(0, 'operational')
  const failure = point(5, 'error')
  const recovery = point(8, 'operational')
  const bars = monitorTimeline([recovery, failure, anchor], 10 * 60_000, 9 * 60_000, 9)
  expect(bars).toEqual([anchor, anchor, anchor, anchor, failure, failure, failure, recovery, recovery])
  expect(monitorTimeline([failure], 10 * 60_000, 9 * 60_000, 9)[0]).toBeUndefined()
})

it('未完成的探针只在管理员看到的对应格显示，不覆盖已知状态或向后延续', () => {
  const anchor = point(1, 'operational')
  const incomplete = { ...point(2, 'unknown'), source: 'probe' } as const
  expect(monitorTimeline([anchor, incomplete], 4 * 60_000, 3 * 60_000, 3, true)).toEqual([anchor, incomplete, anchor])
  expect(monitorTimeline([anchor, incomplete], 4 * 60_000, 3 * 60_000, 3)).toEqual([anchor, anchor, anchor])
})

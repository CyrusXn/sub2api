import { describe, expect, it, vi } from 'vitest'
import { deliverBalanceNotices, deliverAnnouncementNotices, type DesktopNoticeState } from './desktopNotices'

function state(): DesktopNoticeState { return { stage: 0, epoch: null, rejections: 0, announcements: null } }

describe('desktop notices', () => {
  it('sends each observed balance stage once, then re-arms after recovery to the normal range', async () => {
    const s = state()
    const show = vi.fn().mockResolvedValue(true)
    for (const stage of [0, 1, 1, 2, 1, 2, 3, 3, 0, 1] as const) {
      await deliverBalanceNotices(s, { stage, epoch: '', rejections: 0 }, show)
    }
    expect(show.mock.calls.map(([kind]) => kind)).toEqual(['low10', 'low5', 'insufficient', 'low10'])
  })

  it('does not merge rejected requests or replay the initial snapshot; retries a failed display', async () => {
    const s = state()
    const show = vi.fn().mockResolvedValue(true)
    await deliverBalanceNotices(s, { stage: 3, epoch: 'a', rejections: 100 }, show)
    expect(show.mock.calls.map(([kind]) => kind)).toEqual(['insufficient'])
    show.mockClear().mockResolvedValueOnce(false)
    await deliverBalanceNotices(s, { stage: 3, epoch: 'a', rejections: 103 }, show)
    expect(s.rejections).toBe(100)
    await deliverBalanceNotices(s, { stage: 3, epoch: 'a', rejections: 103 }, show)
    await deliverBalanceNotices(s, { stage: 3, epoch: 'a', rejections: 103 }, show)
    await deliverBalanceNotices(s, { stage: 3, epoch: 'b', rejections: 1 }, show)
    expect(show.mock.calls.map(([, key]) => key)).toEqual(['a:101', 'a:101', 'a:102', 'a:103', 'b:1'])
  })

  it('preserves all crossed stages after observing a healthy balance', async () => {
    const s = state()
    const show = vi.fn().mockResolvedValue(true)
    await deliverBalanceNotices(s, { stage: 0, epoch: '', rejections: 0 }, show)
    await deliverBalanceNotices(s, { stage: 3, epoch: '', rejections: 0 }, show)
    expect(show.mock.calls.map(([kind]) => kind)).toEqual(['low10', 'low5', 'insufficient'])
  })

  it('ignores announcements already visible at setup, and delivers new visible announcements only once', async () => {
    const s = state()
    const a = { id: 1, title: '旧公告' }
    const b = { id: 2, title: '新公告' }
    const c = { id: 3, title: '先在站内读到的新公告', read_at: 'now' }
    const show = vi.fn().mockResolvedValue(true)
    await deliverAnnouncementNotices(s, [a], show)
    await deliverAnnouncementNotices(s, [a, c, b], show)
    await deliverAnnouncementNotices(s, [a, c, { ...b, title: '已修改' }], show)
    expect(show).toHaveBeenCalledTimes(2)
    expect(show).toHaveBeenCalledWith('announcement', '2', '新公告')
    expect(show).toHaveBeenCalledWith('announcement', '3', '先在站内读到的新公告')
  })
})

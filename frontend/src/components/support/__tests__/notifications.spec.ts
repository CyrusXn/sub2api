import { beforeEach, describe, expect, it, vi } from 'vitest'
import { adminSupportNoticeKeys, deliverSupportNotice, newStaffMessageIDs } from '../notifications'

describe('客服通知', () => {
  beforeEach(() => localStorage.clear())

  it('只识别游标后的人工回复，不提醒用户自己的消息或历史 AI 回复', () => {
    expect(newStaffMessageIDs([
      { id: 2, role: 'staff' }, { id: 3, role: 'visitor' }, { id: 4, role: 'assistant' }, { id: 5, role: 'staff' },
    ], 2)).toEqual([5])
  })

  it('按每个待回复会话生成独立通知游标', () => {
    expect(adminSupportNoticeKeys(7, [
      { id: 10, latest_visitor_id: 90, needs_reply: true },
      { id: 11, latest_visitor_id: 30, needs_reply: true },
      { id: 12, latest_visitor_id: 120, needs_reply: false },
    ])).toEqual(['admin:7:10:90', 'admin:7:11:30'])
  })

  it('访客已在前台查看会话时不发桌面提醒', () => {
    expect(newStaffMessageIDs([{ id: 6, role: 'staff' }], 0, true)).toEqual([])
  })

  it('通知不重复且正文不使用用户消息', async () => {
    const show = vi.fn()
    await deliverSupportNotice('visitor:5', '客服', '你有一条新回复', show)
    await deliverSupportNotice('visitor:5', '客服', '你有一条新回复', show)
    expect(show).toHaveBeenCalledTimes(1)
    expect(show).toHaveBeenCalledWith('客服', { body: '你有一条新回复', tag: 'support:visitor:5' })
  })
})

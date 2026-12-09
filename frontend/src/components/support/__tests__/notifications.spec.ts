import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  adminSupportNoticeKeys,
  deliverSupportNotice,
  newAdminVisitorMessageIDs,
  newStaffMessageIDs,
  requestSupportNotificationPermission,
} from '../notifications'

describe('客服通知', () => {
  beforeEach(() => localStorage.clear())

  it('仅在浏览器处于默认状态时自动请求权限，并返回当前结果', async () => {
    const requestPermission = vi.fn().mockResolvedValue('granted')
    Object.defineProperty(globalThis, 'Notification', { configurable: true, value: { permission: 'default', requestPermission } })
    await expect(requestSupportNotificationPermission()).resolves.toBe('granted')
    expect(requestPermission).toHaveBeenCalledOnce()

    requestPermission.mockClear()
    Object.defineProperty(globalThis, 'Notification', { configurable: true, value: { permission: 'denied', requestPermission } })
    await expect(requestSupportNotificationPermission()).resolves.toBe('denied')
    expect(requestPermission).not.toHaveBeenCalled()
  })

  it('浏览器不支持通知或权限调用失败时安全返回并保留诊断信息', async () => {
    const debug = vi.spyOn(console, 'debug').mockImplementation(() => {})
    Object.defineProperty(globalThis, 'Notification', { configurable: true, value: undefined })
    await expect(requestSupportNotificationPermission()).resolves.toBe('unsupported')

    const cause = new Error('permission unavailable')
    Object.defineProperty(globalThis, 'Notification', { configurable: true, value: { permission: 'default', requestPermission: vi.fn().mockRejectedValue(cause) } })
    await expect(requestSupportNotificationPermission()).resolves.toBe('default')
    expect(debug).toHaveBeenCalledWith('[Support notifications] Permission request failed', cause)
  })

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

  it('建立首轮未读基线且游标随读取保留，只提醒新增访客消息', () => {
    const seen = new Map<number, number>()
    expect(newAdminVisitorMessageIDs([
      { id: 10, latest_visitor_id: 90, unread_count: 2, needs_reply: false },
      { id: 11, latest_visitor_id: 30, unread_count: 1, needs_reply: true },
    ], 7, seen, true)).toEqual([])

    // 会话 10 已读后从未读列表消失；再次轮询时即使 needs_reply 已翻转也不能重报旧消息。
    expect(newAdminVisitorMessageIDs([
      { id: 11, latest_visitor_id: 30, unread_count: 0, needs_reply: false },
    ], 7, seen)).toEqual([])
    expect(newAdminVisitorMessageIDs([
      { id: 10, latest_visitor_id: 91, unread_count: 1, needs_reply: false },
      { id: 11, latest_visitor_id: 31, unread_count: 1, needs_reply: false },
    ], 7, seen)).toEqual(['admin:7:10:91', 'admin:7:11:31'])
  })

  it('兼容仅返回未读会话且没有未读数量字段的接口', () => {
    const seen = new Map<number, number>()
    const unread = [{ id: 12, latest_visitor_id: 120, needs_reply: false }]
    expect(newAdminVisitorMessageIDs(unread, 7, seen, true)).toEqual([])
    expect(newAdminVisitorMessageIDs([{ ...unread[0], latest_visitor_id: 121 }], 7, seen)).toEqual(['admin:7:12:121'])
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

  it('通知展示失败时不推进去重游标，且保留错误诊断', async () => {
    const cause = new Error('display failed')
    const debug = vi.spyOn(console, 'debug').mockImplementation(() => {})
    await expect(deliverSupportNotice('visitor:88', '客服', '有新回复', () => { throw cause })).rejects.toBe(cause)
    const show = vi.fn()
    await deliverSupportNotice('visitor:88', '客服', '有新回复', show)
    expect(show).toHaveBeenCalledOnce()
    expect(debug).toHaveBeenCalledWith('[Support notifications] Display failed', cause)
  })

  it('等待异步展示完成后才推进跨调用去重游标', async () => {
    let finishDisplay!: () => void
    const show = vi.fn(() => new Promise<void>((resolve) => { finishDisplay = resolve }))
    const delivery = deliverSupportNotice('admin:7:10:92', '客服', '有新消息', show)
    await Promise.resolve()
    expect(show).toHaveBeenCalledOnce()
    expect(readSupportCursor('notified:admin:7:10')).toBe('')

    finishDisplay()
    await expect(delivery).resolves.toBe(true)
    expect(readSupportCursor('notified:admin:7:10')).toBe('92')
  })
})

function readSupportCursor(channel: string) {
  return localStorage.getItem(`support:${channel}`) || ''
}

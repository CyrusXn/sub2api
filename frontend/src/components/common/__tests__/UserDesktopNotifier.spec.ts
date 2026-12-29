import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import UserDesktopNotifier from '../UserDesktopNotifier.vue'

const { get, fetchAnnouncements, announcements, notify, auth, push } = vi.hoisted(() => ({
  auth: { isAdmin: false, isAuthenticated: true, user: { id: 42 } },
  push: vi.fn(),
  get: vi.fn(),
  fetchAnnouncements: vi.fn(),
  announcements: [] as { id: number; title: string }[],
  notify: vi.fn(),
}))

vi.mock('@/api/client', () => ({ apiClient: { get } }))
vi.mock('@/stores', () => ({
  useAuthStore: () => auth,
  useAppStore: () => ({}),
  useAnnouncementStore: () => ({ fetchAnnouncements, announcements }),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
  auth.isAdmin = false
  announcements.length = 0
  localStorage.removeItem('desktop-notices:v1:42')
  localStorage.removeItem('desktop-notices:v1:42:upstream')
  fetchAnnouncements.mockResolvedValue(true)
  vi.stubGlobal('Notification', class {
    static permission = 'granted'
    close() {}
    constructor(title: string, options: NotificationOptions) { notify(title, options) }
  })
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  localStorage.removeItem('desktop-notices:v1:42')
  localStorage.removeItem('desktop-notices:v1:42:upstream')
})

it('把每条新拒绝分别提交给浏览器，并且只提醒一次新公告', async () => {
  get.mockResolvedValueOnce({ data: { stage: 3, epoch: 'batch', rejections: 2 } })
    .mockResolvedValue({ data: { stage: 3, epoch: 'batch', rejections: 4 } })
  mount(UserDesktopNotifier, { props: { userId: 42 } })
  await flushPromises()
  expect(get.mock.calls.map(([path]) => path)).toEqual(['/user/desktop-balance-notice'])
  expect(notify.mock.calls.map(([title]) => title)).toEqual(['desktopNotices.insufficient.title'])
  notify.mockClear()

  await vi.advanceTimersByTimeAsync(15_000)
  expect(notify.mock.calls).toEqual([3, 4].map(id => [
    'desktopNotices.rejection.title',
    { body: 'desktopNotices.rejection.body', tag: `desktop-notices:v1:42:rejection:batch:${id}`, requireInteraction: true, silent: false },
  ]))

  notify.mockClear()
  announcements.push({ id: 7, title: '新公告' })
  await vi.advanceTimersByTimeAsync(105_000)
  expect(notify.mock.calls).toEqual([['desktopNotices.announcement.title', {
    body: 'desktopNotices.announcement.body', tag: 'desktop-notices:v1:42:announcement:7',
  }]])
})

const alertPath = '/admin/balance-center/desktop-alerts'

it('管理员不弹渠道监控公告，按游标显示上游余额及倍率，不重放历史或邮件镜像', async () => {
  auth.isAdmin = true
  const alerts = [
    { id: 8, kind: 'low_balance', title: '『甲』余额不足，当前余额3.00', body: '' },
    { id: 9, kind: 'multiplier_changed', title: '『乙』倍率变化', body: '0.1 → 0.2' },
    { id: 10, kind: 'upstream_balance_empty', title: '『丙』余额不足，当前余额未知', body: '' },
    { id: 11, kind: 'email_mirror', title: '邮件镜像', body: '' },
  ]
  get.mockImplementation(async (path, config) => {
    if (path !== alertPath) return { data: null }
    return { data: config.params.after === undefined ? { cursor: 7, items: [] } : { cursor: 11, items: alerts } }
  })
  const wrapper = mount(UserDesktopNotifier, { props: { userId: 42 } })
  await flushPromises()
  expect(notify).not.toHaveBeenCalled()
  announcements.push({ id: 11, title: '渠道监控告警：【GPT】011 plus' }, { id: 12, title: '关于渠道监控告警：说明' })
  await vi.advanceTimersByTimeAsync(60_000)
  expect(notify.mock.calls.map(([, options]) => options.body)).toEqual([
    '『甲』余额不足，当前余额3.00', '『乙』倍率变化 0.1 → 0.2', '『丙』余额不足，当前余额未知', 'desktopNotices.announcement.body',
  ])
  expect(announcements).toHaveLength(2)
  wrapper.unmount()
  mount(UserDesktopNotifier, { props: { userId: 42 } })
  await flushPromises()
  expect(get.mock.calls.filter(([path]) => path === alertPath).at(-1)?.[1].params.after).toBe(11)
  expect(notify).toHaveBeenCalledTimes(4)
})

it('上游通知显示失败不越过该条，失去管理员权限后不再读取', async () => {
  auth.isAdmin = true
  const after: (number | undefined)[] = []
  get.mockImplementation(async (path, config) => {
    if (path !== alertPath) return { data: null }
    const cursor = config.params.after
    after.push(cursor)
    return { data: cursor === undefined ? { cursor: 0, items: [] } : {
      cursor: 1, items: [{ id: 1, kind: 'multiplier_changed', title: '倍率变化', body: '0.2 → 0.1' }],
    } }
  })
  notify.mockImplementationOnce(() => { throw new Error('显示失败') })
  mount(UserDesktopNotifier, { props: { userId: 42 } })
  await flushPromises()
  await vi.advanceTimersByTimeAsync(45_000)
  auth.isAdmin = false
  await vi.advanceTimersByTimeAsync(15_000)
  expect(after).toEqual([undefined, 0, 0, 1])
  expect(notify).toHaveBeenCalledTimes(2)
})

it('两个页签同时拿到同一批告警只显示一遍，点击按类型打开管理页', async () => {
  auth.isAdmin = true
  localStorage.setItem('desktop-notices:v1:42:upstream', '4')
  const notifications: { onclick?: () => void }[] = []
  vi.stubGlobal('Notification', class {
    static permission = 'granted'
    onclick?: () => void
    close() {}
    constructor() { notifications.push(this) }
  })
  vi.stubGlobal('focus', vi.fn())
  let pending = Promise.resolve()
  vi.stubGlobal('navigator', { locks: { request: (_key: string, run: () => Promise<void>) => {
    pending = pending.then(run)
    return pending
  } } })
  get.mockImplementation(async path => ({ data: path === alertPath ? { cursor: 6, items: [
    { id: 5, kind: 'low_balance', title: '余额不足', body: '' },
    { id: 6, kind: 'multiplier_changed', title: '倍率变化', body: '0.2 → 0.1' },
  ] } : null }))
  mount(UserDesktopNotifier, { props: { userId: 42 } })
  mount(UserDesktopNotifier, { props: { userId: 42 } })
  await flushPromises()
  expect(notifications).toHaveLength(2)
  notifications.forEach(item => item.onclick?.())
  expect(push.mock.calls).toEqual([['/admin/balance-center'], ['/admin/accounts']])
  auth.isAdmin = false
  notifications[0].onclick?.()
  expect(push).toHaveBeenCalledTimes(2)
})

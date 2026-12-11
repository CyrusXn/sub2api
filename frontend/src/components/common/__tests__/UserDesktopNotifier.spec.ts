import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import UserDesktopNotifier from '../UserDesktopNotifier.vue'

const { get, fetchAnnouncements, announcements, notify } = vi.hoisted(() => ({
  get: vi.fn(),
  fetchAnnouncements: vi.fn(),
  announcements: [] as { id: number; title: string }[],
  notify: vi.fn(),
}))

vi.mock('@/api/client', () => ({ apiClient: { get } }))
vi.mock('@/stores', () => ({
  useAuthStore: () => ({ isAuthenticated: true, user: { id: 42 } }),
  useAppStore: () => ({}),
  useAnnouncementStore: () => ({ fetchAnnouncements, announcements }),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
  announcements.length = 0
  localStorage.removeItem('desktop-notices:v1:42')
  fetchAnnouncements.mockResolvedValue(true)
  vi.stubGlobal('Notification', class {
    static permission = 'granted'
    constructor(title: string, options: NotificationOptions) { notify(title, options) }
  })
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  localStorage.removeItem('desktop-notices:v1:42')
})

it('把每条新拒绝分别提交给浏览器，并且只提醒一次新公告', async () => {
  get.mockResolvedValueOnce({ data: { stage: 3, epoch: 'batch', rejections: 2 } })
    .mockResolvedValue({ data: { stage: 3, epoch: 'batch', rejections: 4 } })
  mount(UserDesktopNotifier, { props: { userId: 42 } })
  await flushPromises()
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

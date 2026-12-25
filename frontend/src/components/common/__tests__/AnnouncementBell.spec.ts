import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { i18n, loadLocaleMessages } from '@/i18n'
import AnnouncementBell from '../AnnouncementBell.vue'
import { useAnnouncementStore } from '@/stores/announcements'

const { list, markRead, showError, showSuccess, auth } = vi.hoisted(() => ({ list: vi.fn(), markRead: vi.fn(), showError: vi.fn(), showSuccess: vi.fn(), auth: { isAdmin: false } }))
vi.mock('@/api', () => ({ announcementsAPI: { list, markRead } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/utils/format', () => ({ formatRelativeTime: () => 'now', formatRelativeWithDateTime: () => 'now' }))
enableAutoUnmount(afterEach)
beforeEach(async () => {
  await loadLocaleMessages('zh')
  i18n.global.locale.value = 'zh'
  setActivePinia(createPinia())
  auth.isAdmin = false
  vi.clearAllMocks()
  vi.spyOn(console, 'error').mockImplementation(() => {})
  useAnnouncementStore().announcements = [{ id: 1, title: 'Notice', content: 'Details', notify_mode: 'silent', created_at: '2026-09-30', updated_at: '2026-09-30' }]
})
afterEach(() => { vi.restoreAllMocks(); document.body.style.overflow = '' })

function mountBell() {
  return mount(AnnouncementBell, { global: { plugins: [i18n], stubs: { Teleport: true, Transition: true, Icon: true } } })
}

describe('announcement read confirmation', () => {
  it('点击新窗口体验链接时保留公告列表，不同时打开详情或标记已读', async () => {
    useAnnouncementStore().announcements[0].content = '[**▶ 点击体验《魔眼》完整交互版**](https://api.xnkaixin.eu.cc/demos/magic-eye.html)'
    const wrapper = mountBell()
    await wrapper.get('button').trigger('click')
    const link = wrapper.get('.markdown-body a')
    expect(link.attributes('target')).toBe('_blank')
    link.element.addEventListener('click', event => event.preventDefault(), { once: true })
    await link.get('strong').trigger('click')
    expect(wrapper.find('[data-testid="announcement-detail-dialog"]').exists()).toBe(false)
    expect(markRead).not.toHaveBeenCalled()
  })

  it.each([
    ['zh', '公告', '监控告警', '暂无监控告警', '目前没有渠道监控告警'],
    ['en', 'Announcements', 'Monitoring alerts', 'No monitoring alerts', 'There are no channel monitoring alerts at this time'],
  ] as const)('renders actual %s notification labels and empty state', async (locale, notices, alerts, empty, description) => {
    auth.isAdmin = true
    await loadLocaleMessages(locale)
    i18n.global.locale.value = locale
    useAnnouncementStore().announcements = []
    const wrapper = mountBell()
    await wrapper.get('button').trigger('click')
    expect(wrapper.findAll('[role="tab"]').map(tab => tab.text())).toEqual([notices, alerts])
    await wrapper.get('[data-testid="notification-tab-monitor"]').trigger('click')
    const panel = wrapper.get('[role="tabpanel"]')
    expect(panel.text()).toContain(empty)
    expect(panel.text()).toContain(description)
    expect(panel.text()).not.toContain('announcements.')
  })

  it('shows monitoring alerts in a separate administrator tab', async () => {
    auth.isAdmin = true
    const store = useAnnouncementStore()
    const notice = store.announcements[0]
    const alert = { ...notice, id: 2, title: '渠道监控告警：文本分组' }
    list.mockResolvedValueOnce([notice, alert])
    markRead.mockResolvedValue(undefined)
    await store.fetchAnnouncements()
    const wrapper = mountBell()
    await wrapper.get('button').trigger('click')
    expect(wrapper.get('[role="tabpanel"]').text()).toContain(notice.title)
    expect(wrapper.get('[role="tabpanel"]').text()).not.toContain(alert.title)
    await wrapper.get('[data-testid="notification-tab-monitor"]').trigger('click')
    expect(wrapper.get('[role="tabpanel"]').text()).toContain(alert.title)
    await wrapper.get('[data-testid="announcement-mark-all-read"]').trigger('click')
    await flushPromises()
    expect(markRead.mock.calls).toEqual([[alert.id]])
    expect(store.unreadCount).toBe(1)
  })

  it('does not render tabs or monitoring alerts and marks only ordinary notices as read', async () => {
    const store = useAnnouncementStore()
    const notice = store.announcements[0]
    const alert = { ...notice, id: 2, title: '渠道监控告警：文本分组' }
    list.mockResolvedValueOnce([notice, alert])
    markRead.mockResolvedValue(undefined)
    await store.fetchAnnouncements()
    const wrapper = mountBell()
    const titles = () => wrapper.findAll('[data-testid="announcement-timeline-item"] h3').map(item => item.text())

    await wrapper.get('button').trigger('click')
    expect(wrapper.find('[role="tablist"], [role="tab"], [role="tabpanel"]').exists()).toBe(false)
    expect(titles()).toEqual([notice.title])
    expect(store.unreadCount).toBe(1)
    await wrapper.get('[data-testid="announcement-mark-all-read"]').trigger('click')
    await flushPromises()

    expect(markRead.mock.calls).toEqual([[notice.id]])
    expect(store.unreadCount).toBe(0)
  })

  it('shows all announcements as a wide newest-first timeline when opened from the top bell', async () => {
    const store = useAnnouncementStore()
    list.mockResolvedValueOnce([
      { id: 1, title: 'Older notice', content: 'Older content', notify_mode: 'silent', created_at: '2026-09-29T00:00:00Z', updated_at: '2026-09-29T00:00:00Z' },
      { id: 2, title: 'Newer notice', content: 'Newer content', notify_mode: 'silent', created_at: '2026-09-30T00:00:00Z', updated_at: '2026-09-30T00:00:00Z' },
    ])
    await store.fetchAnnouncements()
    const wrapper = mountBell()

    await wrapper.get('button').trigger('click')

    const items = wrapper.findAll('[data-testid="announcement-timeline-item"]')
    expect(items.map(item => item.find('h3').text())).toEqual(['Newer notice', 'Older notice'])
    expect(wrapper.text()).toContain('Newer content')
    expect(wrapper.find('[data-testid="announcement-center-dialog"]').classes()).toContain('max-w-[1280px]')
    expect(wrapper.find('[data-testid="announcement-center-close"]').classes()).toContain('btn-primary')
  })

  it('keeps a failed read confirmation open and only reports success after retry', async () => {
    markRead.mockRejectedValue(new Error('offline'))
    const wrapper = mountBell()
    await wrapper.get('button').trigger('click')
    await wrapper.get('.group.relative').trigger('click')
    await flushPromises()
    const confirm = () => wrapper.findAll('button').find(button => button.text() === '标记已读')!
    await confirm().trigger('click')
    await flushPromises()
    expect(markRead).toHaveBeenCalledTimes(2)
    expect(showSuccess).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalled()
    expect(wrapper.find('.markdown-body').exists()).toBe(true)
    markRead.mockResolvedValue(undefined)
    await confirm().trigger('click')
    await flushPromises()
    expect(showSuccess).toHaveBeenCalledWith('已标记为已读')
    expect(wrapper.find('[data-testid="announcement-detail-dialog"]').exists()).toBe(false)
    expect(useAnnouncementStore().unreadCount).toBe(0)
  })
})

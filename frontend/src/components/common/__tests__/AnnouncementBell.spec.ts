import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import AnnouncementBell from '../AnnouncementBell.vue'
import { useAnnouncementStore } from '@/stores/announcements'

const { markRead, showError, showSuccess } = vi.hoisted(() => ({ markRead: vi.fn(), showError: vi.fn(), showSuccess: vi.fn() }))
vi.mock('@/api', () => ({ announcementsAPI: { markRead } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/utils/format', () => ({ formatRelativeTime: () => 'now', formatRelativeWithDateTime: () => 'now' }))
enableAutoUnmount(afterEach)
beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  vi.spyOn(console, 'error').mockImplementation(() => {})
  useAnnouncementStore().announcements = [{ id: 1, title: 'Notice', content: 'Details', notify_mode: 'silent', created_at: '2026-09-30', updated_at: '2026-09-30' }]
})
afterEach(() => { vi.restoreAllMocks(); document.body.style.overflow = '' })

describe('announcement read confirmation', () => {
  it('separates historical monitoring alerts and marks only the active tab as read', async () => {
    const store = useAnnouncementStore()
    const notice = store.announcements[0]
    const alert = { ...notice, id: 2, title: '渠道监控告警：文本分组' }
    store.announcements = [notice, alert]
    markRead.mockResolvedValue(undefined)
    const wrapper = mount(AnnouncementBell, { global: { stubs: { Teleport: true, Transition: true, Icon: true } } })
    const titles = () => wrapper.findAll('[data-testid="announcement-timeline-item"] h3').map(item => item.text())

    await wrapper.get('button').trigger('click')
    expect(titles()).toEqual([notice.title])
    await wrapper.get('[data-testid="notification-tab-monitor"]').trigger('click')
    expect(titles()).toEqual([alert.title])
    await wrapper.get('[data-testid="announcement-mark-tab-read"]').trigger('click')
    await flushPromises()

    expect(markRead.mock.calls).toEqual([[alert.id]])
    expect(store.announcements[0].read_at).toBeFalsy()
    expect(store.announcements[1].read_at).toBeTruthy()
    expect(store.unreadCount).toBe(1)
    await wrapper.get('[data-testid="notification-tab-announcements"]').trigger('click')
    expect(titles()).toEqual([notice.title])
  })

  it('shows all announcements as a wide newest-first timeline when opened from the top bell', async () => {
    const store = useAnnouncementStore()
    store.announcements = [
      { id: 1, title: 'Older notice', content: 'Older content', notify_mode: 'silent', created_at: '2026-09-29T00:00:00Z', updated_at: '2026-09-29T00:00:00Z' },
      { id: 2, title: 'Newer notice', content: 'Newer content', notify_mode: 'silent', created_at: '2026-09-30T00:00:00Z', updated_at: '2026-09-30T00:00:00Z' },
    ]
    const wrapper = mount(AnnouncementBell, { global: { stubs: { Teleport: true, Transition: true, Icon: true } } })

    await wrapper.get('button').trigger('click')

    const items = wrapper.findAll('[data-testid="announcement-timeline-item"]')
    expect(items.map(item => item.find('h3').text())).toEqual(['Newer notice', 'Older notice'])
    expect(wrapper.text()).toContain('Newer content')
    expect(wrapper.find('[data-testid="announcement-center-dialog"]').classes()).toContain('max-w-[1280px]')
    expect(wrapper.find('[data-testid="announcement-center-close"]').classes()).toContain('btn-primary')
  })

  it('keeps a failed read confirmation open and only reports success after retry', async () => {
    markRead.mockRejectedValue(new Error('offline'))
    const wrapper = mount(AnnouncementBell, { global: { stubs: { Teleport: true, Transition: true, Icon: true } } })
    await wrapper.get('button').trigger('click')
    await wrapper.get('.group.relative').trigger('click')
    await flushPromises()
    const confirm = () => wrapper.findAll('button').find(button => button.text() === 'announcements.markRead')!
    await confirm().trigger('click')
    await flushPromises()
    expect(markRead).toHaveBeenCalledTimes(2)
    expect(showSuccess).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalled()
    expect(wrapper.find('.markdown-body').exists()).toBe(true)
    markRead.mockResolvedValue(undefined)
    await confirm().trigger('click')
    await flushPromises()
    expect(showSuccess).toHaveBeenCalledWith('announcements.markedAsRead')
    expect(wrapper.find('[data-testid="announcement-detail-dialog"]').exists()).toBe(false)
    expect(useAnnouncementStore().unreadCount).toBe(0)
  })
})

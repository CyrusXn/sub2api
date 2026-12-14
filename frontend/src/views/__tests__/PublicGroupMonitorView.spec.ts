import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import PublicGroupMonitorView from '../PublicGroupMonitorView.vue'

const { list, detail } = vi.hoisted(() => ({ list: vi.fn(), detail: vi.fn() }))
vi.mock('@/api/publicGroupMonitor', () => ({ listPublicGroupMonitor: list, getPublicGroupMonitorDetail: detail }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isAdmin: true, isAuthenticated: true }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ fetchPublicSettings: vi.fn() }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/components/modelPlaza/PlazaNavBar.vue', () => ({ default: { template: '<div />' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: { value: 'zh-CN' } }) }))
enableAutoUnmount(afterEach)

describe('渠道监控详情', () => {
  it('管理员按 Escape 关闭详情并取消仍在进行的请求', async () => {
    const point = { source: 'traffic', status: 'operational', latency_ms: 500, checked_at: new Date(Date.now() - 60_000).toISOString() }
    list.mockResolvedValue([{ id: 1, name: 'GPT', provider: 'openai', rate_multiplier: 1, health: point, timeline: [point] }])
    detail.mockReturnValue(new Promise(() => {}))
    const wrapper = mount(PublicGroupMonitorView, { global: { stubs: { Teleport: true, RouterLink: true } } })
    await flushPromises()
    await wrapper.get('.monitor-segment:not([disabled])').trigger('click')
    expect(list.mock.calls[0][2]).toBe(true)
    expect(wrapper.find('[role="dialog"]').exists()).toBe(true)
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(detail.mock.calls[0][2].aborted).toBe(true)
  })
})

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
  it.each(['probe', 'traffic'] as const)('区分 %s 并展示具体失败账号与报错，不把切号恢复后的请求写成失败', async source => {
    const point = { source, status: 'operational', latency_ms: 500, checked_at: new Date(Date.now() - 60_000).toISOString() }
    const success = { source, status: 'operational', model: 'gpt-6.1-terra', account_id: 2, account_name: '龙元', created_at: point.checked_at }
    const failure = { ...success, status: 'error', account_id: 1, account_name: '派大星', message: 'HTTP 429 · 上游额度不足' }
    list.mockResolvedValue([{ id: 1, name: 'GPT', provider: 'openai', rate_multiplier: 1, health: point, timeline: [point] }])
    detail.mockResolvedValueOnce({ point: success, records: source === 'probe' ? [failure, success] : [{ ...success, attempts: [failure] }], correct_answer: false, truncated: false })
    const wrapper = mount(PublicGroupMonitorView, { global: { stubs: { Teleport: true, RouterLink: true } } })
    await flushPromises()
    await wrapper.get('.monitor-segment:not([disabled])').trigger('click')
    await flushPromises()
    const text = wrapper.get('[role="dialog"]').text()
    expect(text).toContain(source === 'probe' ? '主动探针' : '真实使用记录')
    expect(text).toContain('派大星 (#1)')
    expect(text).toContain('龙元 (#2)')
    expect(text).toContain(failure.message)
    expect(text).toContain(source === 'probe' ? '尝试 2 · 成功' : '成功请求（切号后）')
  })

  it('管理员按 Escape 关闭详情并取消仍在进行的请求', async () => {
    const point = { source: 'traffic', status: 'operational', latency_ms: 500, checked_at: new Date(Date.now() - 60_000).toISOString() }
    list.mockResolvedValue([{ id: 1, name: 'GPT', provider: 'openai', rate_multiplier: 1, health: point, timeline: [point] }])
    detail.mockReturnValue(new Promise(() => {}))
    const wrapper = mount(PublicGroupMonitorView, { global: { stubs: { Teleport: true, RouterLink: true } } })
    await flushPromises()
    await wrapper.get('.monitor-segment:not([disabled])').trigger('click')
    expect(list).toHaveBeenLastCalledWith('3h', expect.any(AbortSignal), true)
    expect(wrapper.find('[role="dialog"]').exists()).toBe(true)
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(detail.mock.lastCall?.[2].aborted).toBe(true)
  })
})

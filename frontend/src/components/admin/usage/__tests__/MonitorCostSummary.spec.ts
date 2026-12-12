import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { expect, it, vi } from 'vitest'
import { getPublicGroupMonitorCost } from '@/api/publicGroupMonitor'
import Select from '@/components/common/Select.vue'
import MonitorCostSummary from '../MonitorCostSummary.vue'

vi.mock('@/api/publicGroupMonitor', () => ({ getPublicGroupMonitorCost: vi.fn() }))

it('按使用记录的日期统计选中的主动请求，不把未知费用显示为零', async () => {
  const request = vi.mocked(getPublicGroupMonitorCost)
  request.mockImplementation(async (start, end, sources) => ({
    start,
    end,
    sources: sources.map(source => ({ source, attempts: 1, priced_attempts: 0, unpriced_attempts: 1, estimated_cost: null })),
    total_estimated_cost: null,
  }))
  const wrapper = mount(MonitorCostSummary, {
    props: { startDate: '2026-12-11', endDate: '2026-12-11' },
    global: { plugins: [createI18n({ legacy: false, locale: 'zh' })], stubs: { Select: true } },
  })
  await flushPromises()
  expect(request).toHaveBeenLastCalledWith(
    new Date(2026, 11, 11).toISOString(), new Date(2026, 11, 12).toISOString(), ['probe', 'quiz'], expect.any(AbortSignal),
  )
  expect(wrapper.text()).toContain('未核算：1')
  expect(wrapper.text()).toContain('—')
  expect(wrapper.text()).not.toContain('¥0')
  wrapper.getComponent(Select).vm.$emit('update:modelValue', ['quiz'])
  await flushPromises()
  expect(request.mock.lastCall?.[2]).toEqual(['quiz'])
  await wrapper.setProps({ startDate: '2026-12-10' })
  expect(request.mock.lastCall?.[0]).toBe(new Date(2026, 11, 10).toISOString())
  wrapper.getComponent(Select).vm.$emit('update:modelValue', [])
  await flushPromises()
  expect(request).toHaveBeenCalledTimes(3)
  expect(wrapper.text()).toContain('请选择至少一种监控请求')
  wrapper.unmount()
})

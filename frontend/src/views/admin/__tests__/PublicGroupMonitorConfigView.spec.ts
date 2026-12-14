import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import PublicGroupMonitorConfigView from '../PublicGroupMonitorConfigView.vue'

const { list, save, batch, routeLeave, listPriority, savePriority } = vi.hoisted(() => ({ list: vi.fn(), save: vi.fn(), batch: vi.fn(), routeLeave: vi.fn(), listPriority: vi.fn(), savePriority: vi.fn() }))
vi.mock('@/api/publicGroupMonitor', () => ({ listGroupMonitorConfig: list, saveGroupMonitorConfig: save, saveGroupMonitorConfigs: batch, listGroupMonitorProbePriority: listPriority, saveGroupMonitorProbePriority: savePriority }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('vue-router', () => ({ onBeforeRouteLeave: routeLeave }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: { value: 'zh' }, t: (key: string) => key }) }))

enableAutoUnmount(afterEach)
const models = [{ model: 'model-a', platform: 'openai', available: true, unit_price: 1 }]
const row = (group_id: number, name: string, provider = 'openai') => ({
  group_id, name, provider, models, enabled: true, model: '', platform: '', idle_minutes: 60,
  quiz_minutes: 30, quiz_model: 'model-a', quiz_platform: 'openai',
})
const SelectStub = defineComponent({
  props: ['modelValue', 'options', 'disabled'], emits: ['update:modelValue'],
  template: '<select :value="modelValue" :disabled="disabled" @change="$emit(\'update:modelValue\', $event.target.value)"><option v-for="option in options" :value="option.value">{{ option.label }}</option></select>',
})
const setup = async () => {
  const wrapper = mount(PublicGroupMonitorConfigView, { global: { stubs: {
    Select: SelectStub, RouterLink: true,
    BaseDialog: { props: ['show'], template: '<section v-if="show"><slot /><slot name="footer" /></section>' },
  } } })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.resetAllMocks()
  list.mockResolvedValue([row(1, 'Gamma'), row(2, 'Gamma Plus'), row(3, 'Delta', 'gemini')])
  save.mockResolvedValue(undefined)
  batch.mockResolvedValue(undefined)
  listPriority.mockResolvedValue({})
  savePriority.mockResolvedValue(undefined)
})

describe('渠道监控配置', () => {
  it('按平台调整优先顺序，自动保存并展示服务端的选型结果', async () => {
    const model = (id: string) => ({ model: id, platform: 'openai', available: true, unit_price: 1 })
    const terra = model('gpt-6.1-terra'), sol = model('gpt-6.2-sol')
    const group = { ...row(1, 'GPT'), models: [terra, sol], auto_probe: terra }
    list.mockResolvedValueOnce([group]).mockResolvedValue([ { ...group, auto_probe: sol } ])
    listPriority.mockResolvedValue({ openai: [terra.model] })
    const wrapper = await setup()
    await wrapper.get('[aria-label="添加优先模型"]').setValue(sol.model)
    await flushPromises()
    expect(savePriority).toHaveBeenCalledWith('openai', [terra.model, sol.model])
    await wrapper.get('[aria-label="上移 gpt-6.2-sol"]').trigger('click')
    await flushPromises()
    expect(savePriority).toHaveBeenLastCalledWith('openai', [sol.model, terra.model])
    expect(wrapper.get('article').text()).toContain('自动选型 · gpt-6.2-sol')
    await wrapper.get('[aria-label="移除 gpt-6.2-sol"]').trigger('click')
    await flushPromises()
    await wrapper.get('[aria-label="移除 gpt-6.1-terra"]').trigger('click')
    await flushPromises()
    expect(savePriority).toHaveBeenLastCalledWith('openai', [])
    expect(save).not.toHaveBeenCalled()
  })
  it('串行保存连续修改，离开页面前等最新配置写入', async () => {
    let release!: () => void
    save.mockImplementationOnce(() => new Promise<void>(resolve => { release = resolve }))
    const wrapper = await setup()
    const input = wrapper.get('article input[min="10"]')
    await input.setValue('70')
    await input.setValue('80')
    expect(save.mock.calls.map(([config]) => config.idle_minutes)).toEqual([70])
    const leave = routeLeave.mock.calls[0][0]()
    release()
    await expect(leave).resolves.toBe(true)
    expect(save.mock.calls.map(([config]) => config.idle_minutes)).toEqual([70, 80])
  })

  it('名称和平台组合筛选，批量留空时只关闭选中分组的智力检测', async () => {
    const wrapper = await setup()
    await wrapper.get('input[type="search"]').setValue('gamma')
    expect(wrapper.findAll('article')).toHaveLength(2)
    await wrapper.get('[aria-label="按平台筛选"]').setValue('gemini')
    expect(wrapper.findAll('article')).toHaveLength(0)
    await wrapper.get('[aria-label="按平台筛选"]').setValue('openai')
    await wrapper.get('header input[type="checkbox"]').setValue(true)
    await wrapper.findAll('button').find(button => button.text() === '批量编辑')!.trigger('click')
    await wrapper.get('section input[type="checkbox"]').setValue(true)
    await wrapper.findAll('button').find(button => button.text() === '应用并保存')!.trigger('click')
    await flushPromises()
    expect(batch).toHaveBeenCalledWith([1, 2].map(group_id => expect.objectContaining({ group_id, idle_minutes: 60, quiz_minutes: 0, quiz_model: 'model-a' })))
    expect(save).not.toHaveBeenCalled()
  })
})

import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { adminSupport } from '@/api/support'
import SupportAIConfigDialog from '../SupportAIConfigDialog.vue'
import support from '@/i18n/locales/zh/support'

vi.mock('@/api/support', () => ({ adminSupport: { aiConfig: vi.fn(), saveAIConfig: vi.fn() } }))

const config = {
  base_url: 'https://ai.xnkaixin.eu.cc/', model: 'gpt-6.1-terra',
  reasoning_effort: 'medium' as const, api_key_configured: true,
}

function render() {
  return mount(SupportAIConfigDialog, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { support, common: { cancel: '取消', save: '保存' } } } })],
      stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' }, Select: true },
    },
  })
}

describe('AI 客服配置', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    vi.mocked(adminSupport.aiConfig).mockResolvedValue(config)
    vi.mocked(adminSupport.saveAIConfig).mockResolvedValue(config)
  })

  it('不回填密钥，滑杆更改后留空保存已有密钥', async () => {
    const wrapper = render()
    await flushPromises()
    const key = wrapper.get<HTMLInputElement>('input[type="password"]')
    expect(key.element.value).toBe('')
    await wrapper.get('input[type="range"]').setValue('3')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(adminSupport.saveAIConfig).toHaveBeenCalledWith({
      base_url: config.base_url, model: config.model, reasoning_effort: 'high',
    })
  })

  it('显式勾选后才提交移除密钥', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.get('input[type="checkbox"]').setValue(true)
    expect(wrapper.get<HTMLInputElement>('input[type="password"]').element.disabled).toBe(true)
    await wrapper.get('form').trigger('submit')
    expect(adminSupport.saveAIConfig).toHaveBeenCalledWith(expect.objectContaining({ clear_api_key: true }))
  })
})

import { mount, flushPromises } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import SupportMessages from '../SupportMessages.vue'
import { adminSupport, visitorSupport, type SupportMessage } from '@/api/support'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/support', () => ({ adminSupport: { image: vi.fn() }, visitorSupport: { image: vi.fn() } }))

afterEach(() => vi.unstubAllGlobals())

describe('support message attachments', () => {
  it.each([true, false])('renders text and an authenticated image in one bubble (staff: %s)', async staff => {
    vi.stubGlobal('IntersectionObserver', undefined)
    const objectURL = Object.assign(class extends URL {}, { createObjectURL: vi.fn(() => 'blob:test'), revokeObjectURL: vi.fn() })
    vi.stubGlobal('URL', objectURL)
    const blob = new Blob(['fixture'], { type: 'image/jpeg' })
    vi.mocked(adminSupport.image).mockResolvedValue(blob)
    vi.mocked(visitorSupport.image).mockResolvedValue(blob)
    const messages: SupportMessage[] = [
      { id: 1, role: 'visitor', body: '这是截图', has_image: true, created_at: '' },
      { id: 2, role: 'staff', body: '[图片]', has_image: true, created_at: '' },
      { id: 3, role: 'visitor', body: '[图片]', created_at: '' },
    ]
    const wrapper = mount(SupportMessages, { props: { staff, conversationId: 10, token: staff ? undefined : 'fixture', messages } })
    await flushPromises()
    expect(wrapper.findAll('p').map(p => p.text())).toEqual(['这是截图', '[图片]'])
    const text = wrapper.get('p')
    const bubble = text.element.parentElement!
    expect(bubble.querySelector('img')?.getAttribute('src')).toBe('blob:test')
    expect(wrapper.findAll('img')).toHaveLength(2)
    if (staff) expect(adminSupport.image).toHaveBeenCalledWith(10, 1)
    else expect(visitorSupport.image).toHaveBeenCalledWith('fixture', 1)
    await wrapper.get('img').trigger('error')
    expect(bubble.textContent).toContain('support.imageLoadFailed')
    wrapper.unmount()
    expect(objectURL.revokeObjectURL).toHaveBeenCalled()
  })
})

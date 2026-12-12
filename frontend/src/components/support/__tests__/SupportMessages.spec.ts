import { mount, flushPromises } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import SupportMessages from '../SupportMessages.vue'
import { adminSupport, visitorSupport, type SupportMessage } from '@/api/support'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/support', () => ({ adminSupport: { image: vi.fn() }, visitorSupport: { image: vi.fn() } }))

afterEach(() => vi.unstubAllGlobals())

describe('support message attachments', () => {
  it('展示登录名，访客撤回后管理端仍保留内容，重新编辑携带原消息', async () => {
    const message: SupportMessage = { id: 40, role: 'visitor', body: '原始消息', has_image: true, created_at: 'fixture' }
    const options = { global: { stubs: { Teleport: true, SupportImage: true } } }
    const visitor = mount(SupportMessages, { ...options, props: { conversationId: 99, messages: [message], visitorName: '登录昵称' } })
    try {
      expect(visitor.text()).toContain('登录昵称')
      await visitor.get('[data-support-more]').trigger('pointerenter', { pointerType: 'mouse' })
      const buttons = visitor.get('[data-support-message-actions]').findAll('button')
      await buttons[0].trigger('click')
      expect(visitor.emitted('cite')).toEqual([[message]])
      await visitor.get('[tabindex="0"]').trigger('contextmenu', { button: 2 })
      await visitor.get('[data-support-message-actions]').findAll('button')[1].trigger('click')
      expect(visitor.emitted('recall')).toEqual([[message]])
      const recalled = { ...message, recalled: true }
      await visitor.setProps({ messages: [recalled] })
      expect(visitor.text()).toContain('support.messageRecalled')
      expect(visitor.text()).not.toContain('原始消息')
      expect(visitor.html()).toContain('support.welcome')
      await visitor.get('button').trigger('click')
      expect(visitor.emitted('reedit')).toEqual([[recalled]])
      const admin = mount(SupportMessages, { ...options, props: { conversationId: 99, messages: [recalled], staff: true } })
      try {
        expect(admin.text()).toContain('原始消息')
        expect(admin.get('[data-support-recalled-tag]').text()).toBe('support.recalledTag')
        await admin.get('[tabindex="0"]').trigger('contextmenu', { button: 2 })
        expect(admin.get('[data-support-message-actions]').findAll('button')).toHaveLength(1)
      } finally { admin.unmount() }
    } finally { visitor.unmount() }
  })

  it.each([true, false])('引用在已发送及待确认消息中使用同样的引用块（管理端：%s）', staff => {
    const body = '> 引用第一行\n> 引用第二行\n\n新的答复'
    const messages: SupportMessage[] = [{ id: 3, role: staff ? 'staff' : 'visitor', body, created_at: '' }]
    const wrapper = mount(SupportMessages, { props: { staff, messages, pending: { body } } })
    try {
      expect(wrapper.findAll('blockquote').map(node => node.text())).toEqual(['引用第一行\n引用第二行', '引用第一行\n引用第二行'])
      expect(wrapper.findAll('p').map(node => node.text())).toEqual(['新的答复', '新的答复'])
      expect(wrapper.text()).not.toContain('support.sendingMessage')
    } finally { wrapper.unmount() }
  })

  it.each([true, false])('renders text and an authenticated image in one bubble (staff: %s)', async staff => {
    vi.stubGlobal('IntersectionObserver', undefined)
    const objectURL = Object.assign(class extends URL {}, { createObjectURL: vi.fn(() => 'blob:test'), revokeObjectURL: vi.fn() })
    vi.stubGlobal('URL', objectURL)
    const blob = new Blob(['fixture'], { type: 'image/jpeg' })
    vi.mocked(adminSupport.image).mockResolvedValue(blob)
    vi.mocked(visitorSupport.image).mockResolvedValue(blob)
    const messages: SupportMessage[] = [
      { id: 1, role: 'visitor', body: '> 引用\n\n这是截图', has_image: true, image_count: 2, created_at: '' },
      { id: 2, role: 'staff', body: '[图片]', has_image: true, created_at: '' },
      { id: 3, role: 'visitor', body: '[图片]', created_at: '' },
    ]
    const wrapper = mount(SupportMessages, { props: { staff, conversationId: 10, token: staff ? undefined : 'fixture', messages } })
    await flushPromises()
    expect(wrapper.findAll('p').map(p => p.text())).toEqual(['这是截图', '[图片]'])
    const text = wrapper.get('p')
    const bubble = text.element.parentElement!
    expect(bubble.querySelector('img')?.getAttribute('src')).toBe('blob:test')
    expect(wrapper.findAll('img')).toHaveLength(3)
    expect(bubble.firstElementChild?.tagName).toBe('BLOCKQUOTE')
    expect(bubble.lastElementChild?.tagName).toBe('P')
    if (staff) expect(adminSupport.image).toHaveBeenCalledWith(10, 1, 1)
    else expect(visitorSupport.image).toHaveBeenCalledWith('fixture', 1, 1)
    await wrapper.get('img').trigger('error')
    expect(bubble.textContent).toContain('support.imageLoadFailed')
    wrapper.unmount()
    expect(objectURL.revokeObjectURL).toHaveBeenCalled()
  })
})

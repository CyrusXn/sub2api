import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/locales/en/support'
import zh from '@/i18n/locales/zh/support'
import VisitorSupport from '../VisitorSupport.vue'
import { notifySupport, openTrialSupport } from '../notifications'
import { SupportError, visitorSupport, type SupportDetail } from '@/api/support'

vi.mock('@/api/support', async importOriginal => ({
  ...await importOriginal<typeof import('@/api/support')>(),
  visitorSupport: { status: vi.fn(), create: vi.fn(), detail: vi.fn(), send: vi.fn(), handoff: vi.fn() },
}))

vi.mock('../notifications', async importOriginal => ({
  ...await importOriginal<typeof import('../notifications')>(),
  notifySupport: vi.fn(),
}))

const baseDetail: SupportDetail = {
  id: 1, kind: 'general', mode: 'assistant', needs_reply: false, latest_visitor_id: 1,
  updated_at: '2026-12-08T01:00:00Z', messages: [],
}

function mountSupport() {
  return mount(VisitorSupport, {
    props: { showLauncher: true },
    global: {
      plugins: [createI18n({ legacy: false, missingWarn: false, fallbackWarn: false })],
      stubs: {
        Teleport: true,
        BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /></div>' },
        RouterLink: RouterLinkStub,
      },
    },
  })
}

describe('游客客服', () => {
  beforeEach(() => {
    localStorage.clear()
    vi.resetAllMocks()
    vi.mocked(visitorSupport.status).mockResolvedValue({ ai_enabled: true, human_open: false })
    vi.mocked(visitorSupport.create).mockResolvedValue({ token: 'visitor-test-session' })
    vi.mocked(visitorSupport.detail).mockResolvedValue(baseDetail)
    vi.mocked(visitorSupport.send).mockResolvedValue(baseDetail)
  })

  it.each([['zh', zh], ['en', en]] as const)('%s 申领表单使用真实翻译并保留邮箱示例', async (locale, support) => {
    const wrapper = mount(VisitorSupport, {
      attachTo: document.body,
      props: { showLauncher: true },
      global: {
        plugins: [createI18n({ legacy: false, locale, messages: { [locale]: { support } }, missingWarn: false, fallbackWarn: false })],
        stubs: { RouterLink: RouterLinkStub },
      },
    })
    try {
      openTrialSupport()
      await flushPromises()
      const input = document.querySelector('[role="dialog"] #support-contact')
      expect(input).not.toBeNull()
      expect(input?.getAttribute('placeholder')).toMatch(/123456@qq\.com$/)
      expect(input?.hasAttribute('required')).toBe(true)
    } finally { wrapper.unmount() }
  })

  it('从首页直接进入体验额度表单，只向人工申领接口提交联系方式', async () => {
    const wrapper = mountSupport()
    try {
      openTrialSupport()
      await flushPromises()
      expect(wrapper.text()).toContain('support.wechatAfterHours')
      expect(wrapper.text()).toContain('support.contactNote')
      await wrapper.get('#support-contact').setValue('QQ test-contact')
      vi.mocked(visitorSupport.handoff).mockResolvedValue({ ...baseDetail, mode: 'human', kind: 'trial' })
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(visitorSupport.handoff).toHaveBeenCalledWith('visitor-test-session', 'trial', 'QQ test-contact')
      expect(visitorSupport.send).not.toHaveBeenCalled()
      expect(wrapper.find('#support-contact').exists()).toBe(false)
      expect(wrapper.text()).toContain('support.humanMode')
    } finally { wrapper.unmount() }
  })

  it('非接待时段引导微信，站内留言不要求留资也不发给 AI', async () => {
    const wrapper = mountSupport()
    try {
      await wrapper.get('button').trigger('click')
      await flushPromises()
      vi.mocked(visitorSupport.handoff).mockResolvedValue({ ...baseDetail, mode: 'human' })
      expect(wrapper.text()).toContain('support.wechatAfterHours')
      expect(wrapper.text()).not.toContain('support.handoff')
      await wrapper.findAll('button').find(button => button.text() === 'support.leaveMessage')!.trigger('click')
      await flushPromises()
      expect(visitorSupport.handoff).toHaveBeenCalledWith('visitor-test-session', 'general', '')
      expect(wrapper.find('#support-contact').exists()).toBe(false)
      await wrapper.get('textarea').setValue('需要人工处理')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(visitorSupport.send).toHaveBeenCalledWith('visitor-test-session', '需要人工处理', false)
    } finally { wrapper.unmount() }
  })

  it('客服窗口虽已打开但失去桌面焦点时提醒人工新回复', async () => {
    localStorage.setItem('support:token', 'visitor-test-session')
    const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(false)
    const wrapper = mountSupport()
    try {
      await flushPromises()
      vi.mocked(visitorSupport.detail).mockResolvedValue({ ...baseDetail, mode: 'human', messages: [
        { id: 3, role: 'staff', body: '已回复', created_at: baseDetail.updated_at },
      ] })
      await wrapper.get('button').trigger('click')
      await flushPromises()
      expect(notifySupport).toHaveBeenCalledWith('visitor:1:3', 'support.title', 'support.newReply')
    } finally { wrapper.unmount(); focus.mockRestore() }
  })

  it('回车发送首条消息，Shift+Enter 和输入法确认不发送', async () => {
    const wrapper = mountSupport()
    try {
      await wrapper.get('button').trigger('click')
      await flushPromises()
      const input = wrapper.get('textarea')
      await input.setValue('如何接入？')
      await input.trigger('keydown', { key: 'Enter', shiftKey: true })
      await input.trigger('keydown', { key: 'Enter', isComposing: true })
      expect(visitorSupport.create).not.toHaveBeenCalled()
      await input.trigger('keydown', { key: 'Enter' })
      await flushPromises()
      expect(visitorSupport.create).toHaveBeenCalledTimes(1)
      expect(visitorSupport.send).toHaveBeenCalledTimes(1)
      expect(visitorSupport.send).toHaveBeenCalledWith('visitor-test-session', '如何接入？', true)
      expect(input.element.value).toBe('')
    } finally { wrapper.unmount() }
  })

  it('客服接口 404 不冒充旧会话过期，也不清空草稿或重试写请求', async () => {
    localStorage.setItem('support:token', 'old-credential')
    vi.mocked(visitorSupport.status).mockRejectedValue(new SupportError(404))
    vi.mocked(visitorSupport.detail).mockRejectedValue(new SupportError(404))
    vi.mocked(visitorSupport.send).mockRejectedValue(new SupportError(404))
    const wrapper = mountSupport()
    try {
      await wrapper.get('button').trigger('click')
      await flushPromises()
      const input = wrapper.get('textarea')
      await input.setValue('保留草稿')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(wrapper.get('[role="alert"]').text()).toBe('support.errors.notAvailableHere')
      expect(input.element.value).toBe('保留草稿')
      expect(localStorage.getItem('support:token')).toBe('old-credential')
      expect(visitorSupport.create).not.toHaveBeenCalled()
      expect(visitorSupport.send).toHaveBeenCalledTimes(1)
    } finally { wrapper.unmount() }
  })

  it('服务端确认旧会话不存在且未写入时，只新建一次并发送草稿', async () => {
    localStorage.setItem('support:token', 'old-credential')
    vi.mocked(visitorSupport.send).mockRejectedValueOnce(new SupportError(404, 'SUPPORT_CONVERSATION_EXPIRED'))
    const wrapper = mountSupport()
    try {
      await flushPromises()
      await wrapper.get('button').trigger('click')
      await flushPromises()
      await wrapper.get('textarea').setValue('继续咨询')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(visitorSupport.send).toHaveBeenNthCalledWith(1, 'old-credential', '继续咨询', true)
      expect(visitorSupport.create).toHaveBeenCalledTimes(1)
      expect(visitorSupport.send).toHaveBeenNthCalledWith(2, 'visitor-test-session', '继续咨询', true)
      expect(wrapper.get('textarea').element.value).toBe('')
    } finally { wrapper.unmount() }
  })

  it('发送中不重复提交，网络失败保留草稿且不自动重发', async () => {
    let fail!: (error: Error) => void
    vi.mocked(visitorSupport.send).mockReturnValueOnce(new Promise((_, reject) => { fail = reject }))
    const wrapper = mountSupport()
    try {
      await wrapper.get('button').trigger('click')
      await flushPromises()
      const input = wrapper.get('textarea')
      await input.setValue('请问怎么使用？')
      await input.trigger('keydown', { key: 'Enter' })
      await flushPromises()
      await input.trigger('keydown', { key: 'Enter' })
      await wrapper.get('form').trigger('submit')
      expect(visitorSupport.send).toHaveBeenCalledTimes(1)
      fail(new Error('timeout'))
      await flushPromises()
      expect(wrapper.get('[role="alert"]').text()).toBe('support.errors.unavailable')
      expect(input.element.value).toBe('请问怎么使用？')
      expect(visitorSupport.send).toHaveBeenCalledTimes(1)
    } finally { wrapper.unmount() }
  })
})

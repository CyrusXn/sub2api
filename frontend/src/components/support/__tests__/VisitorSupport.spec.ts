import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/locales/en/support'
import zh from '@/i18n/locales/zh/support'
import VisitorSupport from '../VisitorSupport.vue'
import { notifySupport, openTrialSupport } from '../notifications'
import { beginTrialIntent } from '../interactions'
import { SupportError, visitorSupport, type SupportDetail } from '@/api/support'

vi.mock('@/api/support', async importOriginal => ({
  ...await importOriginal<typeof import('@/api/support')>(),
  visitorSupport: { status: vi.fn(), create: vi.fn(), detail: vi.fn(), send: vi.fn(), sendImage: vi.fn(), image: vi.fn(), handoff: vi.fn(), trialEligibility: vi.fn(), submitTrial: vi.fn(), createAuthenticated: vi.fn() },
}))

vi.mock('../notifications', async importOriginal => ({
  ...await importOriginal<typeof import('../notifications')>(),
  notifySupport: vi.fn(),
}))

const baseDetail: SupportDetail = {
  id: 1, kind: 'general', mode: 'assistant', needs_reply: false, latest_visitor_id: 1,
  updated_at: '2026-12-08T01:00:00Z', messages: [],
}

function testRouter() {
  return createRouter({ history: createMemoryHistory(), routes: ['/', '/login'].map(path => ({ path, component: { template: '<div />' } })) })
}

function mountSupport(userId?: number, router = testRouter()) {
  return mount(VisitorSupport, {
    props: { showLauncher: true, userId },
    global: {
      plugins: [createPinia(), router, createI18n({ legacy: false, missingWarn: false, fallbackWarn: false })],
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
    sessionStorage.clear()
    vi.resetAllMocks()
    vi.mocked(visitorSupport.status).mockResolvedValue({ ai_enabled: true, human_open: false })
    vi.mocked(visitorSupport.create).mockResolvedValue({ token: 'visitor-test-session' })
    vi.mocked(visitorSupport.detail).mockResolvedValue(baseDetail)
    vi.mocked(visitorSupport.send).mockResolvedValue(baseDetail)
    vi.mocked(visitorSupport.trialEligibility).mockResolvedValue({ eligibility: 'eligible' })
  })

  it('在线客服入口默认显示独立的流光夹层，点按仍打开客服弹窗', async () => {
    const wrapper = mountSupport()
    try {
      const launcher = wrapper.get('button[aria-haspopup="dialog"]')
      expect(launcher.get('.support-launcher-track').attributes('aria-hidden')).toBe('true')
      expect(launcher.classes()).toContain('support-launcher')
      expect(launcher.classes()).not.toContain('btn-primary')
      expect(launcher.attributes('aria-expanded')).toBe('false')
      await launcher.trigger('click')
      await flushPromises()
      expect(wrapper.get('textarea').exists()).toBe(true)
      expect(wrapper.get('button[aria-haspopup="dialog"]').attributes('aria-expanded')).toBe('true')
    } finally { wrapper.unmount() }
  })

  it('点击快捷问题立即发送，不覆盖草稿', async () => {
    const wrapper = mountSupport()
    try {
      await wrapper.get('button').trigger('click')
      await flushPromises()
      await wrapper.get('textarea').setValue('保留草稿')
      await wrapper.get('[data-quick-question="gpt"]').trigger('click')
      await flushPromises()
      expect(wrapper.get('textarea').element.value).toBe('保留草稿')
      expect(visitorSupport.send).toHaveBeenCalledWith('visitor-test-session', 'support.quickQuestions.gpt', true)
    } finally { wrapper.unmount() }
  })

  it('在 AI HTTP 回复前显示右侧气泡与思考状态，成功后只保留服务端消息', async () => {
    const sent = { id: 2, role: 'visitor' as const, body: '测试乐观发送', created_at: baseDetail.updated_at }
    const answer = { ...sent, id: 3, role: 'assistant' as const, body: '实际答复' }
    let finish!: (value: SupportDetail) => void
    vi.mocked(visitorSupport.send).mockReturnValue(new Promise(resolve => { finish = resolve }))
    const wrapper = mountSupport()
    try {
      await wrapper.get('button').trigger('click')
      await flushPromises()
      await wrapper.get('textarea').setValue(sent.body)
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(wrapper.get('[data-support-pending]').classes()).toContain('items-end')
      expect(wrapper.get('[data-support-pending]').text()).toContain(sent.body)
      expect(wrapper.get('[data-support-responding]').text()).toContain('support.thinking')
      finish({ ...baseDetail, messages: [sent, answer] })
      await flushPromises()
      expect(wrapper.find('[data-support-pending]').exists()).toBe(false)
      expect(wrapper.find('[data-support-responding]').exists()).toBe(false)
      expect(wrapper.get('[role="log"]').text().split(sent.body)).toHaveLength(2)
      expect(wrapper.get('[role="log"]').text()).toContain(answer.body)
    } finally { wrapper.unmount() }
  })

  it.each(['recharged', 'already_applied'] as const)('申领状态为 %s 时不显示入口，也不在登录回跳时展示表单', async (eligibility) => {
    beginTrialIntent()
    vi.mocked(visitorSupport.trialEligibility).mockResolvedValue({ eligibility })
    const wrapper = mountSupport(42)
    try {
      await flushPromises()
      expect(wrapper.find('#support-contact').exists()).toBe(false)
      await wrapper.get('button').trigger('click')
      await flushPromises()
      expect(wrapper.text()).not.toContain('support.claimTrial')
    } finally { wrapper.unmount() }
  })

  it.each([['zh', zh], ['en', en]] as const)('%s 申领表单使用真实翻译并默认选择 QQ', async (locale, support) => {
    const wrapper = mount(VisitorSupport, {
      attachTo: document.body,
      props: { showLauncher: true, userId: 42 },
      global: {
        plugins: [createPinia(), testRouter(), createI18n({ legacy: false, locale, messages: { [locale]: { support } }, missingWarn: false, fallbackWarn: false })],
        stubs: { RouterLink: RouterLinkStub },
      },
    })
    try {
      openTrialSupport()
      await flushPromises()
      const input = document.querySelector('[role="dialog"] #support-contact')
      expect(input).not.toBeNull()
      expect(input?.getAttribute('placeholder')).toBe('123456')
      expect(input?.hasAttribute('required')).toBe(true)
    } finally { wrapper.unmount() }
  })

  it('未登录申领后转登录，且仅当先点过领取时才打开一次独立弹窗', async () => {
    const router = testRouter()
    const guest = mountSupport(undefined, router)
    openTrialSupport()
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/login')
    expect(guest.find('#support-contact').exists()).toBe(false)
    guest.unmount()
    const signedIn = mountSupport(42)
    try {
      await flushPromises()
      expect(signedIn.text()).toContain('support.contactNote')
      expect(signedIn.find('textarea').exists()).toBe(false)
      expect(signedIn.text()).not.toContain('support.wechatAfterHours')
    } finally { signedIn.unmount() }
    const direct = mountSupport(42)
    try { expect(direct.find('#support-contact').exists()).toBe(false) }
    finally { direct.unmount() }
  })

  it('独立申领只提交经过类型验证的联系方式，不写入普通对话', async () => {
    const wrapper = mountSupport(42)
    try {
      openTrialSupport()
      await flushPromises()
      await wrapper.get('#support-contact').setValue('1@qq.com')
      await wrapper.get('form').trigger('submit')
      expect(visitorSupport.submitTrial).not.toHaveBeenCalled()
      await wrapper.get('input[value="wechat"]').setValue(true)
      await wrapper.get('#support-contact').setValue('Example_123')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(visitorSupport.submitTrial).toHaveBeenCalledWith('wechat', 'Example_123')
      expect(visitorSupport.send).not.toHaveBeenCalled()
      expect(visitorSupport.handoff).not.toHaveBeenCalled()
      expect(wrapper.text()).toContain('support.trialSubmitted')
      wrapper.getComponent({ name: 'SupportTrialDialog' }).vm.$emit('close')
      await flushPromises()
      openTrialSupport()
      await flushPromises()
      expect(wrapper.find('#support-contact').exists()).toBe(false)
    } finally { wrapper.unmount() }
  })

  it.each([
    ['SUPPORT_TRIAL_ALREADY_APPLIED', 'support.trialAlreadyApplied'],
    ['SUPPORT_TRIAL_RECHARGED', 'support.trialRecharged'],
  ])('提交时服务端返回 %s 后不再展示申领表单', async (reason, message) => {
    vi.mocked(visitorSupport.submitTrial).mockRejectedValue({ status: 409, reason })
    const wrapper = mountSupport(42)
    try {
      openTrialSupport()
      await flushPromises()
      await wrapper.get('#support-contact').setValue('123456')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(wrapper.text()).toContain(message)
      expect(wrapper.find('#support-contact').exists()).toBe(false)
      wrapper.getComponent({ name: 'SupportTrialDialog' }).vm.$emit('close')
      await wrapper.get('button').trigger('click')
      await flushPromises()
      expect(wrapper.text()).not.toContain('support.claimTrial')
    } finally { wrapper.unmount() }
  })

  it('非接待时段仍显示转人工，转接不发送访客消息，也不要求留资', async () => {
    const wrapper = mountSupport()
    try {
      await wrapper.get('button').trigger('click')
      await flushPromises()
      vi.mocked(visitorSupport.handoff).mockResolvedValue({ ...baseDetail, mode: 'human' })
      expect(wrapper.text()).toContain('support.wechatAfterHours')
      expect(wrapper.text()).not.toContain('support.leaveMessage')
      await wrapper.findAll('button').find(button => button.text() === 'support.handoff')!.trigger('click')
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

  it('恢复会话失败时不猜测客服模式，也不把消息发给 AI', async () => {
    localStorage.setItem('support:token', 'old-credential')
    vi.mocked(visitorSupport.detail).mockRejectedValue(new SupportError(502))
    const wrapper = mountSupport()
    try {
      await wrapper.get('button').trigger('click')
      await flushPromises()
      expect(wrapper.get('textarea').attributes('readonly')).toBeDefined()
      await wrapper.get('form').trigger('submit')
      expect(visitorSupport.send).not.toHaveBeenCalled()
    } finally { wrapper.unmount() }
  })

  it('从人工返回 AI 再进入人工时恢复原人工会话', async () => {
    localStorage.setItem('support:token', 'human-session')
    vi.mocked(visitorSupport.detail).mockImplementation(async token => token === 'human-session'
      ? { ...baseDetail, mode: 'human' }
      : { ...baseDetail, id: 2 })
    const wrapper = mountSupport()
    const choose = async (label: string) => {
      await wrapper.findAll('button').find(button => button.text() === label)!.trigger('click')
      await flushPromises()
    }
    try {
      await wrapper.get('button').trigger('click')
      await flushPromises()
      await choose('support.backToAI')
      expect(localStorage.getItem('support:token:human')).toBe('human-session')
      await wrapper.get('textarea').setValue('普通咨询')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(visitorSupport.send).toHaveBeenCalledWith('visitor-test-session', '普通咨询', true)
      await choose('support.handoff')
      expect(localStorage.getItem('support:token')).toBe('human-session')
      expect(visitorSupport.handoff).not.toHaveBeenCalled()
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
      expect(wrapper.get('[role="alert"]').text()).toBe('support.errors.sendFailed')
      expect(input.element.value).toBe('请问怎么使用？')
      expect(visitorSupport.send).toHaveBeenCalledTimes(1)
    } finally { wrapper.unmount() }
  })
})

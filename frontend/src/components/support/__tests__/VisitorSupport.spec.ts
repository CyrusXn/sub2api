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
  visitorSupport: { status: vi.fn(), create: vi.fn(), detail: vi.fn(), markRead: vi.fn(), recall: vi.fn(), send: vi.fn(), sendImage: vi.fn(), image: vi.fn(), handoff: vi.fn(), trialEligibility: vi.fn(), submitTrial: vi.fn(), createAuthenticated: vi.fn() },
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
      plugins: [createPinia(), router, createI18n({ legacy: false, locale: 'zh', messages: { zh: { support: {
        aiReplyNotice: zh.aiReplyNotice, aiReplyHandoff: zh.aiReplyHandoff, imageNeedsHandoff: zh.imageNeedsHandoff,
      } } }, missingWarn: false, fallbackWarn: false })],
      stubs: {
        Teleport: true,
        BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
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
    vi.mocked(visitorSupport.markRead).mockResolvedValue({ acknowledged: true })
    vi.mocked(visitorSupport.recall).mockResolvedValue({ recalled: true })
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

  it('只统计未读的人工消息，不把消息 ID 的间隔算作未读；打开会话后清零', async () => {
    localStorage.setItem('support:token', 'visitor-test-session')
    localStorage.setItem('support:visitor-seen:1', '3')
    const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    vi.mocked(visitorSupport.detail).mockResolvedValue({ ...baseDetail, mode: 'human', needs_reply: true, messages: [
      { id: 3, role: 'staff', body: '已读', created_at: baseDetail.updated_at },
      { id: 12, role: 'staff', body: '未读一', created_at: baseDetail.updated_at },
      { id: 40, role: 'staff', body: '未读二', created_at: baseDetail.updated_at },
      { id: 41, role: 'visitor', body: '访客消息不计入未读', created_at: baseDetail.updated_at },
    ] })
    const wrapper = mountSupport()
    try {
      await flushPromises()
      const launcher = wrapper.get('button[aria-haspopup="dialog"]')
      expect(launcher.get('.support-unread-badge').text()).toBe('2')
      await launcher.trigger('click')
      await flushPromises()
      expect(localStorage.getItem('support:visitor-seen:1')).toBe('40')
      expect(wrapper.find('.support-unread-badge').exists()).toBe(false)
      expect(wrapper.find('[data-support-responding]').exists()).toBe(false)
    } finally { wrapper.unmount(); focus.mockRestore(); visibility.mockRestore() }
  })

  it('AI 会话开在前台时，点击未读角标恢复已有人工会话，不发起新的转接', async () => {
    localStorage.setItem('support:token', 'assistant-session')
    localStorage.setItem('support:token:human', 'staff-session')
    vi.mocked(visitorSupport.detail).mockImplementation(async token => token === 'staff-session' ? {
      ...baseDetail, id: 2, mode: 'human', messages: [
        { id: 18, role: 'staff', body: '人工已回复', created_at: baseDetail.updated_at },
      ],
    } : baseDetail)
    const wrapper = mountSupport()
    try {
      await flushPromises()
      const launcher = wrapper.get('button[aria-haspopup="dialog"]')
      expect(launcher.get('.support-unread-badge').text()).toBe('1')
      await launcher.trigger('click')
      await flushPromises()
      expect(wrapper.get('[role="log"]').text()).toContain('人工已回复')
      expect(visitorSupport.handoff).not.toHaveBeenCalled()
      expect(localStorage.getItem('support:token:ai')).toBe('assistant-session')
    } finally { wrapper.unmount() }
  })

  it('多图一次发送，发送立即清空，失败后恢复全部草稿', async () => {
    localStorage.setItem('support:token', 'staff-session')
    const detail: SupportDetail = { ...baseDetail, mode: 'human' }
    vi.mocked(visitorSupport.detail).mockResolvedValue(detail)
    let fail!: (error: Error) => void
    vi.mocked(visitorSupport.sendImage).mockImplementationOnce(() => new Promise((_, reject) => { fail = reject }))
    const wrapper = mountSupport()
    try {
      await flushPromises()
      await wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
      await flushPromises()
      expect(wrapper.find('input[type="file"]').exists()).toBe(false)
      const a = new File(['a'], 'a.png', { type: 'image/png' })
      const b = new File(['b'], 'b.png', { type: 'image/png' })
      const c = new File(['c'], 'c.png', { type: 'image/png' })
      const event = new Event('paste', { bubbles: true, cancelable: true })
      Object.defineProperty(event, 'clipboardData', { value: {
        items: [a, b, c].map(file => ({ kind: 'file', type: file.type, getAsFile: () => file })), getData: () => '',
      } })
      wrapper.get('textarea').element.dispatchEvent(event)
      await wrapper.get('textarea').setValue('图片说明')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(vi.mocked(visitorSupport.sendImage).mock.calls).toEqual([['staff-session', [a, b, c], '图片说明']])
      expect(wrapper.get('textarea').element.value).toBe('')
      expect(wrapper.findAll('[aria-label="support.removeImage"]')).toHaveLength(0)
      fail(new SupportError(413))
      await flushPromises()
      expect(wrapper.get('textarea').element.value).toBe('图片说明')
      expect(wrapper.findAll('[aria-label="support.removeImage"]')).toHaveLength(3)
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
      expect(visitorSupport.send).toHaveBeenCalledWith('visitor-test-session', 'support.quickQuestions.gpt', true, expect.any(AbortSignal))
    } finally { wrapper.unmount() }
  })

  it.each(['assistant', 'human'] as const)('只有空的 %s 会话显示推荐，系统提示不算消息', async mode => {
    const system = { id: 7, role: 'system' as const, body: '系统会话提示', created_at: baseDetail.updated_at }
    const visitor = { ...system, id: 8, role: 'visitor' as const, body: '实际问题' }
    const session = { ...baseDetail, mode, messages: [system] }
    localStorage.setItem('support:token', 'visitor-test-session')
    vi.mocked(visitorSupport.detail).mockResolvedValue(session)
    vi.mocked(visitorSupport.send).mockResolvedValue({ ...session, messages: [system, visitor] })
    const wrapper = mountSupport()
    try {
      await wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
      await flushPromises()
      expect(wrapper.get('[role="log"]').text()).not.toContain(system.body)
      await wrapper.get('[data-quick-question="gpt"]').trigger('click')
      await flushPromises()
      expect(visitorSupport.send).toHaveBeenCalledWith('visitor-test-session', 'support.quickQuestions.gpt', ...(mode === 'assistant' ? [true, expect.any(AbortSignal)] : [false]))
      expect(wrapper.find('[data-quick-question]').exists()).toBe(false)
      expect(wrapper.get('[role="log"]').text()).toContain(visitor.body)
    } finally { wrapper.unmount() }
  })

  it('清空仅隐藏当前会话的旧消息，取消不生效，刷新后仍可接收新回复', async () => {
    const staff = { id: 25, role: 'staff' as const, body: '人工旧回复', created_at: baseDetail.updated_at }
    const answer = { ...staff, id: 12, role: 'assistant' as const, body: 'AI 答复' }
    const human = { ...baseDetail, id: 2, mode: 'human' as const, messages: [staff] }
    localStorage.setItem('support:token', 'staff-session')
    localStorage.setItem('support:token:ai', 'assistant-session')
    vi.mocked(visitorSupport.detail).mockImplementation(async token => token === 'staff-session' ? { ...human, messages: [...human.messages] } : { ...baseDetail, messages: [answer] })
    const wrapper = mountSupport()
    try {
      await wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
      await flushPromises()
      const click = async (label: string) => wrapper.findAll('button').find(button => button.text() === label)!.trigger('click')
      await click('support.clearHistory')
      await click('common.cancel')
      expect(wrapper.get('[role="log"]').text()).toContain(staff.body)
      await click('support.clearHistory')
      await click('support.confirmClearHistory')
      expect(wrapper.get('[role="log"]').text()).not.toContain(staff.body)
      expect(wrapper.find('[data-quick-question]').exists()).toBe(true)
      expect(human.messages).toEqual([staff])
      expect(visitorSupport.send).not.toHaveBeenCalled()
      expect(localStorage.getItem('support:token')).toBe('staff-session')
      await click('support.backToAI')
      await flushPromises()
      expect(wrapper.get('[role="log"]').text()).toContain(answer.body)
      expect(wrapper.find('.support-unread-badge').exists()).toBe(false)
      await click('support.handoff')
      await flushPromises()
    } finally { wrapper.unmount() }
    const reopened = mountSupport()
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    try {
      await reopened.get('button[aria-haspopup="dialog"]').trigger('click')
      await flushPromises()
      expect(reopened.find('[data-quick-question]').exists()).toBe(true)
      const reply = { ...staff, id: 28, body: '人工新回复' }
      human.messages.push(reply)
      window.dispatchEvent(new Event('focus'))
      await flushPromises()
      expect(reopened.get('[role="log"]').text()).toContain(reply.body)
      expect(reopened.get('[role="log"]').text()).not.toContain(staff.body)
    } finally { reopened.unmount(); visibility.mockRestore() }
  })

  it('停止 AI 请求会中止信号并恢复编辑，迟到的回复不会覆盖会话', async () => {
    let finish!: (value: SupportDetail) => void
    vi.mocked(visitorSupport.send).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountSupport()
    try {
      await wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
      await flushPromises()
      await wrapper.get('textarea').setValue('需要停止的问题')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      const signal = vi.mocked(visitorSupport.send).mock.calls[0][3]!
      expect(signal.aborted).toBe(false)
      const stop = wrapper.get('[data-support-stop]')
      expect(stop.text()).toBe('support.stop')
      await stop.trigger('click')
      expect(signal.aborted).toBe(true)
      expect(wrapper.find('[data-support-responding]').exists()).toBe(false)
      expect(wrapper.get('textarea').attributes('readonly')).toBeUndefined()
      finish({ ...baseDetail, messages: [{ id: 3, role: 'assistant', body: '迟到的回复', created_at: baseDetail.updated_at }] })
      await flushPromises()
      expect(wrapper.get('[role="log"]').text()).not.toContain('迟到的回复')
    } finally { wrapper.unmount() }
  })

  it('首次建会话时停止不会保留迟到的凭证或发送问题', async () => {
    let finish!: (value: { token: string }) => void
    vi.mocked(visitorSupport.create).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountSupport()
    try {
      await wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
      await flushPromises()
      await wrapper.get('textarea').setValue('等待创建会话')
      await wrapper.get('form').trigger('submit')
      await wrapper.get('[data-support-stop]').trigger('click')
      expect(vi.mocked(visitorSupport.create).mock.calls[0][0]?.aborted).toBe(true)
      finish({ token: 'aborted-session' })
      await flushPromises()
      expect(localStorage.getItem('support:token')).toBeNull()
      expect(visitorSupport.send).not.toHaveBeenCalled()
      expect(wrapper.get('textarea').element.value).toBe('等待创建会话')
    } finally { wrapper.unmount() }
  })

  it.each(['[data-support-ai-note] button', '[data-support-message-handoff]'])('最新 AI 警示和正文内的链接都能直接转人工：%s', async (selector) => {
    localStorage.setItem('support:token', 'visitor-test-session')
    vi.mocked(visitorSupport.detail).mockResolvedValue({ ...baseDetail, messages: [
      { id: 3, role: 'assistant', body: '请查看 /model-factory', created_at: baseDetail.updated_at },
      { id: 4, role: 'assistant', body: '请查阅模型广场，或点击“转人工”。', created_at: baseDetail.updated_at },
    ] })
    vi.mocked(visitorSupport.handoff).mockResolvedValue({ ...baseDetail, mode: 'human' })
    const wrapper = mountSupport()
    try {
      await wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
      await flushPromises()
      const log = wrapper.get('[role="log"]')
      expect(log.text()).not.toContain('/model-factory')
      expect(log.findAllComponents(RouterLinkStub).map(link => link.props('to'))).toEqual(['/model-factory', '/model-factory'])
      const notices = log.findAll('[data-support-ai-note]')
      expect(notices).toHaveLength(1)
      expect(notices[0].element.parentElement?.textContent).toContain('请查阅')
      expect(notices[0].findAll('button').map(button => button.text())).toEqual(['请转人工'])
      expect(log.get('[data-support-message-handoff]').classes()).toContain('support-chat-link')
      await log.get(selector).trigger('click')
      await flushPromises()
      expect(visitorSupport.handoff).toHaveBeenCalledTimes(1)
      expect(visitorSupport.send).not.toHaveBeenCalled()
    } finally { wrapper.unmount() }
  })

  it('用户撤回唯一一条消息后仍能看到为你推荐', async () => {
    localStorage.setItem('support:token', 'visitor-test-session')
    vi.mocked(visitorSupport.detail).mockResolvedValue({ ...baseDetail, messages: [
      { id: 2, role: 'visitor', body: '唯一的消息', created_at: baseDetail.updated_at },
    ] })
    const wrapper = mountSupport()
    try {
      await wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
      await flushPromises()
      const log = wrapper.get('[role="log"]')
      expect(log.find('[data-quick-question]').exists()).toBe(false)
      await log.get('[tabindex="0"]').trigger('contextmenu')
      await log.get('[data-support-message-actions]').findAll('button')[1].trigger('click')
      expect(log.text()).toContain('support.messageRecalled')
      expect(log.get('[data-quick-question]').isVisible()).toBe(true)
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
      expect(wrapper.get('[data-support-pending]').text()).not.toContain('support.sendingMessage')
      expect(wrapper.get('[data-support-responding]').text()).toContain('support.thinking')
      finish({ ...baseDetail, messages: [sent, answer] })
      await flushPromises()
      expect(wrapper.find('[data-support-pending]').exists()).toBe(false)
      expect(wrapper.find('[data-support-responding]').exists()).toBe(false)
      expect(wrapper.get('[role="log"]').text().split(sent.body)).toHaveLength(2)
      expect(wrapper.get('[role="log"]').text()).toContain(answer.body)
    } finally { wrapper.unmount() }
  })

  it('接待时不显示微信号，AI 里的图片草稿转人工后才发送', async () => {
    vi.mocked(visitorSupport.status).mockResolvedValue({ ai_enabled: true, human_open: true })
    const human = { ...baseDetail, mode: 'human' as const }
    vi.mocked(visitorSupport.handoff).mockResolvedValue(human)
    vi.mocked(visitorSupport.sendImage).mockResolvedValue(human)
    const wrapper = mountSupport()
    try {
      await wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
      await flushPromises()
      expect(wrapper.text()).not.toContain('auth.wechatGroupContactId')
      const file = new File(['fixture'], 'capture.png', { type: 'image/png' })
      const event = new Event('paste', { bubbles: true, cancelable: true })
      Object.defineProperty(event, 'clipboardData', { value: { items: [], files: [file], getData: () => '' } })
      wrapper.get('textarea').element.dispatchEvent(event)
      await wrapper.get('textarea').setValue('排查截图')
      expect(wrapper.get('[aria-label="support.removeImage"]').exists()).toBe(true)
      await wrapper.get('form').trigger('submit')
      expect(visitorSupport.send).not.toHaveBeenCalled()
      expect(visitorSupport.sendImage).not.toHaveBeenCalled()
      expect(wrapper.text()).toContain('support.imageHandoffMessage')
      expect(visitorSupport.handoff).not.toHaveBeenCalled()
      await wrapper.findAll('button').filter(button => button.text() === 'support.handoff').at(-1)!.trigger('click')
      await flushPromises()
      expect(wrapper.get('textarea').element.value).toBe('排查截图')
      expect(visitorSupport.sendImage).not.toHaveBeenCalled()
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(visitorSupport.sendImage).toHaveBeenCalledWith('visitor-test-session', [file], '排查截图')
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
      expect(visitorSupport.send).toHaveBeenCalledWith('visitor-test-session', '如何接入？', true, expect.any(AbortSignal))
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
      expect(visitorSupport.send).toHaveBeenCalledWith('visitor-test-session', '普通咨询', true, expect.any(AbortSignal))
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
      expect(visitorSupport.send).toHaveBeenNthCalledWith(1, 'old-credential', '继续咨询', true, expect.any(AbortSignal))
      expect(visitorSupport.create).toHaveBeenCalledTimes(1)
      expect(visitorSupport.send).toHaveBeenNthCalledWith(2, 'visitor-test-session', '继续咨询', true, expect.any(AbortSignal))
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

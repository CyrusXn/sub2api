import { describe, expect, it, vi } from 'vitest'
import * as support from '../interactions'

const { beginTrialIntent, consumeTrialIntent, contactIsValid, formatSupportTitle, unreadBadge, handleSendEnter } = support

describe('客服交互', () => {
  it('只消费主动申领留下的同标签页意图，且只打开一次', () => {
    sessionStorage.clear()
    expect(consumeTrialIntent()).toBe(false)
    beginTrialIntent()
    expect(consumeTrialIntent()).toBe(true)
    expect(consumeTrialIntent()).toBe(false)
  })
  it('仅接受对应类型的 QQ 或微信号', () => {
    expect(contactIsValid('qq', '123456')).toBe(true)
    expect(contactIsValid('qq', '123456@qq.com')).toBe(false)
    expect(contactIsValid('qq', '13800138000')).toBe(false)
    expect(contactIsValid('wechat', 'qwert_1')).toBe(true)
    expect(contactIsValid('wechat', '123456')).toBe(false)
  })
  it('区分账号、用户名和游客，并将 100 条限制显示为 99+', () => {
    const visitor = (id: number) => `游客${id}`
    expect(formatSupportTitle({ id: 12 }, visitor)).toBe('#12：游客12')
    expect(formatSupportTitle({ id: 12, account: 'a@test.example' }, visitor)).toBe('#12：a@test.example')
    expect(formatSupportTitle({ id: 12, account: 'a@test.example', username: '小明' }, visitor)).toBe('#12：a@test.example（小明）')
    expect([0, 1, 99, 100].map(unreadBadge)).toEqual(['', '1', '99', '99+'])
  })
  it('Enter 发送，输入法确认、Shift+Enter、按住 Enter 不重复发送', () => {
    const send = vi.fn()
    for (const props of [{ shiftKey: true }, { isComposing: true }, { repeat: true }, {}]) {
      handleSendEnter(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true, ...props }), send)
    }
    expect(send).toHaveBeenCalledTimes(1)
  })
})

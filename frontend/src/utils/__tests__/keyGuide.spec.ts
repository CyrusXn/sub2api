import { beforeEach, describe, expect, it } from 'vitest'
import { getUserSteps } from '@/components/Guide/steps'
import type { User } from '@/types'
import { consumeGuide, guidePending, noteGuideLogin } from '../keyGuide'

const now = Date.parse('2026-12-22T00:00:00Z')
const month = 30 * 86400000
const user = { id: 12, role: 'user', created_at: new Date(now).toISOString() } as User

describe('密钥新人指引', () => {
  beforeEach(() => {
    localStorage.clear()
    sessionStorage.clear()
  })
  it('注册后只提示一次，刷新不重复，也不影响其他账号', () => {
    noteGuideLogin(user, true, now)
    expect(guidePending(user.id)).toBe(true)
    expect(guidePending(13)).toBe(false)
    consumeGuide(user.id)
    expect(guidePending(user.id)).toBe(false)
    noteGuideLogin(user, false, now + 1000)
    expect(guidePending(user.id)).toBe(false)
  })
  it('以明确的服务端登录状态为准，近期登录清除旧标记', () => {
    noteGuideLogin(user, true, now)
    noteGuideLogin(user, false, now + month)
    expect(guidePending(user.id)).toBe(false)
    noteGuideLogin(user, true, now + month + 1)
    expect(guidePending(user.id)).toBe(true)
  })
  it.each([month - 1, month, month + 1])('第三方登录按上次成功登录间隔兜底：%d', interval => {
    noteGuideLogin(user, undefined, now)
    expect(guidePending(user.id)).toBe(true)
    consumeGuide(user.id)
    noteGuideLogin(user, undefined, now + interval)
    expect(guidePending(user.id)).toBe(interval >= month)
  })
  it('管理员不触发用户引导，老用户首次换设备不误判为新注册', () => {
    noteGuideLogin({ ...user, role: 'admin' }, true, now)
    noteGuideLogin(user, undefined, now + month)
    expect(guidePending(user.id)).toBe(false)
  })
  it('创建、两种模式、确认、复制和使用按顺序出现', () => {
    const steps = getUserSteps(key => key)
    expect(steps.map(step => step.element)).toEqual([undefined, ...[
      'keys-create-btn', 'key-form-name', 'route-smart', 'route-manual', 'route-cross-model', 'key-form-group',
      'key-form-submit', 'copy-key', 'use-key'
    ].map(id => `[data-tour="${id}"]`)])
  })
})

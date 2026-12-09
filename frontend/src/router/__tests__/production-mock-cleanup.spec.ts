import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import zhDashboard from '@/i18n/locales/zh/dashboard'
import enDashboard from '@/i18n/locales/en/dashboard'
import zhCommon from '@/i18n/locales/zh/common'
import enCommon from '@/i18n/locales/en/common'
import { listPlatformIds } from '@/constants/platformCatalog'
import { createMockAccountPool } from '@/utils/mockAccounts'

const sourcePath = (path: string) => resolve(process.cwd(), 'src', path)

describe('模拟账号页面与正式账号分离', () => {
  it('恢复管理员入口，不复用正式账号列表', () => {
    const router = readFileSync(sourcePath('router/index.ts'), 'utf8')
    const sidebar = readFileSync(sourcePath('components/layout/AppSidebar.vue'), 'utf8')
    expect(router).toMatch(/path: '\/admin\/mock-accounts',[\s\S]*?MockAccountsView\.vue[\s\S]*?requiresAuth: true,\s*requiresAdmin: true/)
    expect(sidebar).toContain('/admin/mock-accounts')
    expect(router).toMatch(/name: 'AdminMockAccounts',[\s\S]*?titleKey: 'nav\.mockAccounts'/)
    expect(zhCommon.nav.mockAccounts).toBe('全平台号池')
    expect(enCommon.nav.mockAccounts).toBe('All-Platform Account Pool')
  })

  it('独立页面不引用业务 API 或真实用量查询组件', () => {
    const view = sourcePath('views/admin/MockAccountsView.vue')
    expect(existsSync(view)).toBe(true)
    const source = readFileSync(view, 'utf8')
    expect(source).not.toMatch(/@\/api|AccountUsageCell/)
  })

  it('为每个站内平台提供独立的样例分组和无凭据账号', () => {
    const { accounts, groups, usageById, dailyStatsById } = createMockAccountPool(1_800_000_000_000)
    expect(new Set(accounts.map(({ platform }) => platform))).toEqual(new Set(listPlatformIds()))
    expect(new Set(accounts.map(({ id }) => id)).size).toBe(accounts.length)
    expect(new Set(groups.map(({ id }) => id)).size).toBe(groups.length)
    for (const account of accounts) {
      expect(account).not.toHaveProperty('credentials')
      expect(groups.find(group => group.id === account.group_ids?.[0])?.platform).toBe(account.platform)
      expect(usageById[account.id]).toBeDefined()
      expect(dailyStatsById[account.id].requests).toBeGreaterThan(0)
    }
    expect(accounts.filter(account => account.platform === 'anthropic').every(account => account.type === 'oauth')).toBe(true)
  })

  it('GPT、Gemini 和 Grok 展示不同的用量窗口', () => {
    const { accounts, usageById } = createMockAccountPool()
    const firstUsage = (platform: string) => usageById[accounts.find(account => account.platform === platform)!.id]
    expect(firstUsage('openai').five_hour).not.toBeNull()
    expect(firstUsage('gemini').gemini_flash_daily).toBeDefined()
    expect(firstUsage('gemini').five_hour).toBeNull()
    expect(firstUsage('grok').thirty_day).toBeDefined()
    expect(firstUsage('grok').five_hour).toBeNull()
  })

  it('中文使用记录的延迟标签显示为首字', () => {
    expect(zhDashboard.usage.latencyFirstToken).toBe('首字')
    expect(enDashboard.usage.latencyFirstToken).toBe('Packet')
  })
})

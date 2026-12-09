import { describe, expect, it } from 'vitest'
import { accountMatchesFilters } from '../accountTableFilters'
import { createMockAccountPool, mockAccountGroup } from '../mockAccounts'

describe('全平台号池账号筛选', () => {
  const { accounts, groups, usageById } = createMockAccountPool()
  const select = (filters: Parameters<typeof accountMatchesFilters>[1]) =>
    accounts.filter(account => accountMatchesFilters(account, filters))

  it('组合筛选平台、分组、类型、状态与账号名称', () => {
    expect(select({ platform: 'anthropic', group: String(mockAccountGroup.id), type: 'oauth', status: 'active', search: ' CC-MAX #8234 ' }).map(account => account.id)).toEqual([8234])
    const geminiGroup = groups.find(group => group.platform === 'gemini')!
    expect(select({ platform: 'gemini', group: String(geminiGroup.id), type: 'apikey', search: 'gemini' })).not.toHaveLength(0)
    expect(select({ platform: 'openai', group: String(geminiGroup.id) })).toEqual([])
    expect(select({ group: 'ungrouped' })).toEqual([])
  })

  it('按真实调度字段和 Privacy 元数据筛选', () => {
    expect(select({ platform: 'anthropic', status: 'unschedulable' }).map(account => account.id)).toEqual([8249])
    expect(select({ privacy_mode: '__unset__' })).toHaveLength(accounts.length)
    expect(select({ privacy_mode: 'training_off' })).toEqual([])
    expect(accountMatchesFilters({ ...accounts[0], schedulable: false }, { status: 'active' })).toBe(false)
  })

  it('用量独立于账号记录，并沿用首版窗口字段', () => {
    const account = accounts[0]
    expect(account.group_ids).toEqual([mockAccountGroup.id])
    expect(account).not.toHaveProperty('credentials')
    expect(account).not.toHaveProperty('usage5h')
    expect(usageById[account.id]).toMatchObject({
      updated_at: expect.any(String),
      five_hour: { utilization: 56, resets_at: expect.any(String), remaining_seconds: 4620, window_stats: { requests: 916 } },
      seven_day: { utilization: 93 },
      seven_day_sonnet: null
    })
  })
})

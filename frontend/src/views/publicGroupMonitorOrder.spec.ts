import { describe, expect, it } from 'vitest'
import type { GroupHealth, PublicGroupMonitorCard } from '@/api/publicGroupMonitor'
import { monitorProviders, orderMonitorCards } from './publicGroupMonitorOrder'

function card(id: number, rate_multiplier: number, status?: GroupHealth, provider = 'openai'): PublicGroupMonitorCard {
  return { id, rate_multiplier, provider, name: String(id), timeline: [], health: status ? { status, source: 'traffic', latency_ms: null, checked_at: '' } : null }
}

const cards = [card(1, 0.01), card(2, 0.1, 'error'), card(3, 0.2, 'operational', 'domestic'), card(4, 0.3, 'operational'), card(5, 0.2, 'degraded'), card(6, 0.2, 'operational')]

describe('渠道分组排序', () => {
  it('供应商分类固定，全部按实测状态和倍率排序', () => {
    expect(monitorProviders).toEqual(['', 'openai', 'anthropic', 'gemini', 'grok', 'domestic'])
    expect(orderMonitorCards(cards, '').map(c => c.id)).toEqual([3, 6, 4, 5, 2, 1])
  })
  it('独立分类只按倍率排序，同倍率按 ID', () => {
    expect(orderMonitorCards(cards, 'openai').map(c => c.id)).toEqual([1, 2, 5, 6, 4])
    expect(orderMonitorCards(cards, 'domestic').map(c => c.id)).toEqual([3])
  })
})

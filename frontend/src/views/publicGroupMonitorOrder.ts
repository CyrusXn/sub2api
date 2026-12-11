import type { GroupHealth, PublicGroupMonitorCard } from '@/api/publicGroupMonitor'

export const monitorProviders = ['', 'openai', 'anthropic', 'gemini', 'grok', 'domestic'] as const

const healthOrder: Record<GroupHealth, number> = { operational: 0, degraded: 1, error: 2, unknown: 3 }

export function orderMonitorCards(cards: PublicGroupMonitorCard[], provider: string) {
  return cards.filter(card => !provider || card.provider === provider).sort((a, b) => {
    const byHealth = provider ? 0 : healthOrder[a.health?.status ?? 'unknown'] - healthOrder[b.health?.status ?? 'unknown']
    return byHealth || a.rate_multiplier - b.rate_multiplier || a.id - b.id
  })
}

import type { GroupPlatform } from '@/types'
import { compareModelVersions } from './testModelDefaults'

export type KeyGroupProvider = 'anthropic' | 'openai' | 'domestic' | 'other'

export const KEY_GROUP_PROVIDERS = ['anthropic', 'openai', 'domestic', 'other'] as const

// Classify by the configured upstream platform, never by a group's display name.
const PROVIDER_BY_PLATFORM: Record<GroupPlatform, KeyGroupProvider> = {
  anthropic: 'anthropic',
  openai: 'openai',
  kimi: 'domestic',
  zhipu: 'domestic',
  deepseek: 'domestic',
  minimax: 'domestic',
  gemini: 'other',
  grok: 'other',
  antigravity: 'other',
  composite: 'other',
  opencode_go: 'other',
  typesafe: 'other',
  command_code: 'other',
  cline: 'other',
  ollama_cloud: 'other'
}

export function getKeyGroupProvider(platform: GroupPlatform): KeyGroupProvider {
  return PROVIDER_BY_PLATFORM[platform] ?? 'other'
}

// Collections use representative provider marks rather than an invented brand logo.
export const KEY_GROUP_PROVIDER_ICONS: Record<KeyGroupProvider, GroupPlatform[]> = {
  anthropic: ['anthropic'],
  openai: ['openai'],
  domestic: ['deepseek', 'kimi'],
  other: ['gemini', 'grok']
}

// 目录没有可靠的发布日期，先比较数值版本，再按同代系列和快照后缀排列。
export function compareKeyModels(a: string, b: string): number {
  const tier = (name: string) => /\b(astra|opus)\b/i.test(name) ? 0 : /\b(sol|sonnet)\b/i.test(name) ? 1 : 2
  return compareModelVersions(a, b) || tier(a) - tier(b) || b.localeCompare(a, 'en', { numeric: true })
}

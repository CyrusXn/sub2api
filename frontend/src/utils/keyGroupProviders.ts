import type { GroupPlatform } from '@/types'
import { getPlatformSpec, listPlatformIds } from '@/constants/platformCatalog'
import { compareModelVersions } from './testModelDefaults'

export type KeyGroupProvider = GroupPlatform | 'domestic' | 'other'

export function listKeyGroupProviders(): GroupPlatform[] {
  return [...listPlatformIds(), 'composite']
}

// 旧聚合筛选展开为独立卡片，避免编辑历史密钥时静默丢失平台限制。
export function expandKeyGroupProviders(providers: readonly KeyGroupProvider[]): GroupPlatform[] {
  return [...new Set(providers.flatMap(provider => {
    if (provider !== 'domestic' && provider !== 'other') return [provider]
    return listKeyGroupProviders().filter(platform => {
      if (platform === 'anthropic' || platform === 'openai') return false
      const domestic = !!getPlatformSpec(platform)?.cn_provider
      return provider === 'domestic' ? domestic : !domestic
    })
  }))]
}

// 目录没有可靠的发布日期，先比较数值版本，再按同代系列和快照后缀排列。
export function compareKeyModels(a: string, b: string): number {
  const tier = (name: string) => /\b(astra|opus)\b/i.test(name) ? 0 : /\b(sol|sonnet)\b/i.test(name) ? 1 : 2
  return compareModelVersions(a, b) || tier(a) - tier(b) || b.localeCompare(a, 'en', { numeric: true })
}

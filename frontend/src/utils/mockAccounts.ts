import { listPlatforms } from '@/constants/platformCatalog'
import type { Account, AccountUsageInfo, Group, UsageProgress, WindowStats } from '@/types'

// 本地分组标识不读取正式库，列表和筛选都通过 Account.group_ids 关联。
export const mockAccountGroup: Pick<Group, 'id' | 'name' | 'platform'> = {
  id: 1,
  name: '【cc】max-带思考链可蒸馏',
  platform: 'anthropic'
}

export function createMockAccountPool(now = Date.now()) {
  const HOUR = 3_600_000
  const at = (hours: number) => new Date(now + hours * HOUR).toISOString()
  const usageById: Record<number, AccountUsageInfo> = {}
  const dailyStatsById: Record<number, WindowStats> = {}
  const progress = (utilization: number, resetHours: number, stats?: WindowStats): UsageProgress => ({
    utilization,
    resets_at: at(resetHours),
    remaining_seconds: Math.round(resetHours * 3600),
    ...(stats && { window_stats: stats })
  })
  // 固定样例覆盖截图中的常规、满会话、高用量和停调场景，刷新页面不会随机改变样例。
  const seeds = [
    { id: 8234, days: 8, slots: 1, sessions: 22, rpm: 5, five: 56, week: 93, weekHours: 137, req: 916, tokens: 103.5, cost: 48.36 },
    { id: 8280, days: 2, slots: 2, sessions: 19, rpm: 7, five: 27, week: 69, weekHours: 144, req: 478, tokens: 66.3, cost: 24.18 },
    { id: 8272, days: 2, slots: 2, sessions: 21, rpm: 11, five: 41, week: 69, weekHours: 146, req: 839, tokens: 102.7, cost: 42.67 },
    { id: 8261, days: 3, slots: 3, sessions: 17, rpm: 9, five: 65, week: 82, weekHours: 114, req: 471, tokens: 65.1, cost: 29.52 },
    { id: 8258, days: 4, slots: 1, sessions: 8, rpm: 3, five: 19, week: 48, weekHours: 93, req: 256, tokens: 32.8, cost: 13.54 },
    { id: 8249, days: 5, slots: 0, sessions: 3, rpm: 0, five: 12, week: 34, weekHours: 74, req: 119, tokens: 18.2, cost: 7.81, paused: true },
    { id: 8228, days: 9, slots: 2, sessions: 22, rpm: 14, five: 91, week: 97, weekHours: 36, req: 752, tokens: 95.4, cost: 39.06 },
    { id: 8216, days: 11, slots: 0, sessions: 5, rpm: 1, five: 8, week: 21, weekHours: 27, req: 97, tokens: 10.4, cost: 4.52 },
    { id: 8209, days: 12, slots: 1, sessions: 12, rpm: 4, five: 39, week: 62, weekHours: 18, req: 386, tokens: 48.5, cost: 21.46 }
  ]

  const accounts = seeds.map<Account>((seed, index) => ({
    id: seed.id,
    name: `CC-Max #${seed.id}`,
    platform: 'anthropic',
    type: 'oauth',
    proxy_id: null,
    concurrency: 3,
    current_concurrency: seed.slots,
    max_sessions: 22,
    active_sessions: seed.sessions,
    base_rpm: 15,
    current_rpm: seed.rpm,
    priority: 1,
    status: 'active',
    error_message: null,
    last_used_at: at(seed.paused ? -25 : -(index + 1) / 60),
    expires_at: null,
    auto_pause_on_expired: false,
    created_at: at(-24 * seed.days),
    updated_at: at(0),
    group_ids: [mockAccountGroup.id],
    schedulable: !seed.paused,
    rate_limited_at: null,
    rate_limit_reset_at: null,
    overload_until: null,
    temp_unschedulable_until: null,
    temp_unschedulable_reason: null,
    session_window_start: null,
    session_window_end: null,
    session_window_status: null,
    extra: seed.paused ? undefined : {
      model_rate_limits: {
        'claude-fable-5': { rate_limited_at: at(-1), rate_limit_reset_at: at(seed.weekHours) }
      }
    }
  }))

  // 首版账号用量是独立接口对象，不属于账号列表字段。
  seeds.forEach((seed, index) => {
    const stats = { requests: seed.req, tokens: Math.round(seed.tokens * 1_000_000), cost: seed.cost }
    dailyStatsById[seed.id] = stats
    usageById[seed.id] = {
      updated_at: at(-(index + 1) / 30),
      five_hour: progress(seed.five, 1 + index % 4 + 17 / 60, stats),
      seven_day: progress(seed.week, seed.weekHours),
      seven_day_sonnet: null
    }
  })

  const groups = [mockAccountGroup]
  // 复用站内平台目录，避免示例页漏掉新登记的供应商；组合分组不是独立账号平台。
  for (const { id: platform, display_name } of listPlatforms()) {
    if (platform === 'anthropic') continue
    const name = platform === 'openai' ? 'GPT / Codex' : display_name
    const group = { id: groups.length + 1, platform, name }
    groups.push(group)
    for (let index = 0; index < 3; index++) {
      const id = 9000 + group.id * 10 + index
      const type = (platform === 'openai' || platform === 'grok' || platform === 'antigravity') && index < 2 ? 'oauth' : 'apikey'
      const rateLimited = index === 2 && (platform === 'gemini' || platform === 'grok')
      const concurrency = 2 + group.id % 4
      const sample = seeds[(group.id + index * 2) % seeds.length]
      accounts.push({
        id,
        name: `${name} #${id}`,
        platform,
        type,
        proxy_id: null,
        concurrency,
        current_concurrency: index === 0 ? concurrency - 1 : 0,
        priority: index + 1,
        status: 'active',
        error_message: null,
        last_used_at: at(index === 0 ? -group.id / 60 : -index * 2),
        expires_at: null,
        auto_pause_on_expired: false,
        created_at: at(-24 * sample.days),
        updated_at: at(0),
        group_ids: [group.id],
        schedulable: index !== 2 || rateLimited,
        rate_limited_at: rateLimited ? at(-1 / 60) : null,
        rate_limit_reset_at: rateLimited ? at(1 / 4) : null,
        overload_until: null,
        temp_unschedulable_until: null,
        temp_unschedulable_reason: null,
        session_window_start: null,
        session_window_end: null,
        session_window_status: null
      })
      const stats = { requests: sample.req, tokens: Math.round(sample.tokens * 1_000_000), cost: sample.cost }
      dailyStatsById[id] = stats
      usageById[id] = {
        updated_at: at(-(index + 1) / 60),
        five_hour: platform === 'openai' && type === 'oauth' ? progress(sample.five, 2 + index, stats) : null,
        seven_day: (platform === 'openai' || platform === 'grok') && type === 'oauth' ? progress(sample.week, sample.weekHours) : null,
        seven_day_sonnet: null,
        ...(platform === 'gemini' && {
          gemini_pro_daily: progress(sample.five, 12, stats),
          gemini_flash_daily: progress(sample.week, 12)
        }),
        ...(platform === 'grok' && type === 'oauth' && { thirty_day: progress(sample.five, 240, stats) })
      }
    }
  }

  return { accounts, groups, usageById, dailyStatsById }
}

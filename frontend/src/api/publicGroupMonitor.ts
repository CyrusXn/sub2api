import { apiClient } from './client'

export type GroupHealth = 'operational' | 'degraded' | 'error' | 'unknown'
export type MonitorRange = '3h' | '24h' | '3d' | '7d'
export interface GroupMonitorPoint {
  source: 'traffic' | 'probe' | 'quiz'
  status: GroupHealth
  latency_ms: number | null
  checked_at: string
}
export interface PublicGroupMonitorCard {
  id: number
  name: string
  provider: string
  rate_multiplier: number
  health: GroupMonitorPoint | null
  latest_traffic?: GroupMonitorPoint | null
  last_signal?: GroupMonitorPoint | null
  timeline: GroupMonitorPoint[]
  quiz?: GroupMonitorPoint[]
}
export interface GroupMonitorConfig {
  group_id: number
  enabled: boolean
  model: string
  platform: string
  idle_minutes: number
  quiz_minutes: number
  quiz_model: string
  quiz_platform: string
}
export interface GroupMonitorConfigRow extends GroupMonitorConfig {
  name: string
  provider: string
  models: { model: string; platform: string; available: boolean; unit_price: number | null }[]
}

export async function listPublicGroupMonitor(range: MonitorRange, signal: AbortSignal) {
  const { data } = await apiClient.get<{ items: PublicGroupMonitorCard[] }>('/public-group-monitor', { params: { range }, signal })
  return data.items
}
export async function listGroupMonitorConfig() {
  const { data } = await apiClient.get<{ items: GroupMonitorConfigRow[] }>('/admin/public-group-monitor')
  return data.items
}
export async function saveGroupMonitorConfig(config: GroupMonitorConfig) {
  await apiClient.put('/admin/public-group-monitor', config)
}
export async function saveGroupMonitorConfigs(items: GroupMonitorConfig[]) {
  await apiClient.put('/admin/public-group-monitor/batch', { items })
}

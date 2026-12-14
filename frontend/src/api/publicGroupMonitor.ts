import { apiClient } from './client'

export type GroupHealth = 'operational' | 'degraded' | 'error' | 'unknown'
export type MonitorRange = '3h' | '24h' | '3d' | '7d'
export interface GroupMonitorPoint {
  source: 'traffic' | 'probe' | 'quiz'
  status: GroupHealth
  latency_ms: number | null
  checked_at: string
}
export interface PublicGroupMonitorDetailRow {
  source: 'traffic' | 'probe' | 'quiz'
  created_at: string
  status: string
  model: string
  account_name?: string
  account_id?: number
  result_text?: string
  first_packet_ms?: number | null
  first_token_ms?: number | null
  client_first_packet_ms?: number | null
  message?: string
  phase?: string
  attempts?: PublicGroupMonitorDetailRow[]
}
export interface PublicGroupMonitorDetail {
  point: PublicGroupMonitorDetailRow
  records: PublicGroupMonitorDetailRow[]
  correct_answer: boolean
  truncated: boolean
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
  auto_probe?: { model: string; platform: string }
  models: { model: string; platform: string; available: boolean; unit_price: number | null }[]
}

export async function listPublicGroupMonitor(range: MonitorRange, signal: AbortSignal, admin = false) {
  const endpoint = admin ? '/admin/public-group-monitor/cards' : '/public-group-monitor'
  const { data } = await apiClient.get<{ items: PublicGroupMonitorCard[] }>(endpoint, { params: { range }, signal })
  return data.items
}
export async function getPublicGroupMonitorDetail(groupId: number, point: GroupMonitorPoint, signal: AbortSignal) {
  const { data } = await apiClient.get<PublicGroupMonitorDetail>(`/admin/public-group-monitor/${groupId}/detail`, {
    params: { source: point.source, checked_at: point.checked_at }, signal,
  })
  return data
}
export async function listGroupMonitorConfig() {
  const { data } = await apiClient.get<{ items: GroupMonitorConfigRow[] }>('/admin/public-group-monitor')
  return data.items
}

export type GroupMonitorProbePriority = Record<string, string[]>
export async function listGroupMonitorProbePriority() {
  const { data } = await apiClient.get<{ items: GroupMonitorProbePriority }>('/admin/public-group-monitor/probe-priority')
  return data.items
}
export async function saveGroupMonitorProbePriority(platform: string, models: string[]) {
  await apiClient.put('/admin/public-group-monitor/probe-priority', { platform, models })
}

export type MonitorCostSource = 'probe' | 'quiz'
export interface MonitorCostSummary {
  sources: {
    source: MonitorCostSource
    attempts: number
    priced_attempts: number
    unpriced_attempts: number
    estimated_cost: number | null
  }[]
  total_estimated_cost: number | null
}
export async function getPublicGroupMonitorCost(start: string, end: string, sources: MonitorCostSource[], signal: AbortSignal) {
  const { data } = await apiClient.get<MonitorCostSummary>('/admin/public-group-monitor/cost', {
    params: { start, end, source: sources.join(',') }, signal,
  })
  return data
}
export async function saveGroupMonitorConfig(config: GroupMonitorConfig) {
  await apiClient.put('/admin/public-group-monitor', config)
}
export async function saveGroupMonitorConfigs(items: GroupMonitorConfig[]) {
  await apiClient.put('/admin/public-group-monitor/batch', { items })
}

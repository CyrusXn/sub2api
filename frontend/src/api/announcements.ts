/**
 * User Announcements API endpoints
 */

import { apiClient } from './client'
import type { UserAnnouncement } from '@/types'

export interface PublicAnnouncement {
  id: number
  title: string
  content: string
  published_at: string
}

export async function listPublic(options?: { signal?: AbortSignal; all?: boolean }): Promise<PublicAnnouncement[]> {
  const { data } = await apiClient.get<PublicAnnouncement[]>('/public-announcements', {
    signal: options?.signal,
    params: options?.all ? { all: 1 } : undefined
  })
  return data
}

export async function list(unreadOnly: boolean = false): Promise<UserAnnouncement[]> {
  const { data } = await apiClient.get<UserAnnouncement[]>('/announcements', {
    params: unreadOnly ? { unread_only: 1 } : {}
  })
  return data
}

export async function markRead(id: number): Promise<{ message: string }> {
  const { data } = await apiClient.post<{ message: string }>(`/announcements/${id}/read`)
  return data
}

const announcementsAPI = {
  list,
  markRead
}

export default announcementsAPI


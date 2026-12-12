import { apiClient } from './client'
import { buildApiUrl } from './url'

export interface SupportMessage {
  id: number
  role: 'visitor' | 'assistant' | 'system' | 'staff'
  body: string
  created_at: string
  has_image?: boolean
  image_count?: number
  recalled?: boolean
}
export interface SupportConversation {
  id: number
  mode: 'assistant' | 'human'
  kind: 'general' | 'trial'
  contact?: string
  needs_reply: boolean
  unread_count?: number
  account?: string
  username?: string
  latest_visitor_id: number
  updated_at: string
}
export interface SupportDetail extends SupportConversation { messages: SupportMessage[]; sent_image_id?: number; visitor_read_staff_id?: number }
interface SupportStatus { human_open: boolean; ai_enabled: boolean }
export type TrialEligibility = 'eligible' | 'already_applied' | 'recharged'
export class SupportError extends Error {
  constructor(public readonly status: number, public readonly reason?: string) { super(`Support request failed (${status})`) }

  get conversationExpired() { return this.status === 404 && this.reason === 'SUPPORT_CONVERSATION_EXPIRED' }
}

// 游客会话凭证不使用登录拦截器，不触发登录刷新，也不会被登录令牌覆盖。
async function publicRequest<T>(path: string, token?: string, body?: object, binary = false, signal?: AbortSignal): Promise<T> {
  signal?.throwIfAborted()
  const controller = new AbortController()
  const abort = () => controller.abort(signal?.reason)
  signal?.addEventListener('abort', abort, { once: true })
  const timeout = setTimeout(() => controller.abort(), 45000)
  const multipart = body instanceof FormData
  try {
    const res = await fetch(buildApiUrl(`/support${path}`), {
      method: body ? 'POST' : 'GET',
      credentials: 'omit',
      redirect: 'error',
      cache: 'no-store',
      signal: controller.signal,
      headers: {
        ...(body && !multipart ? { 'Content-Type': 'application/json' } : {}),
        ...(token ? { Authorization: `Support ${token}` } : {}),
      },
      body: multipart ? body : body ? JSON.stringify(body) : undefined,
    })
    if (!res.ok) {
      const payload = [400, 404].includes(res.status) ? await res.json().catch(() => null) : null
      throw new SupportError(res.status, payload?.reason)
    }
    if (binary) return await res.blob() as T
    const payload = await res.json()
    if (payload?.code !== 0 || !payload.data) throw new SupportError(502)
    return payload.data as T
  } finally {
    clearTimeout(timeout)
    signal?.removeEventListener('abort', abort)
  }
}

export const visitorSupport = {
  status: () => publicRequest<SupportStatus>('/status'),
  create: (signal?: AbortSignal) => publicRequest<{ token: string }>('/conversations', undefined, {}, false, signal),
  createAuthenticated: async (signal?: AbortSignal) => (await apiClient.post<{ token: string }>('/support/conversations/authenticated', undefined, { signal })).data,
  trialEligibility: async () => (await apiClient.get<{ eligibility: TrialEligibility }>('/support/trial/eligibility')).data,
  submitTrial: async (contact_type: 'qq' | 'wechat', contact: string) => {
    await apiClient.post('/support/trial', { contact_type, contact })
  },
  detail: (token: string) => publicRequest<SupportDetail>('/conversation', token),
  markRead: (token: string, latest_staff_id: number) => publicRequest<{ acknowledged: true }>('/conversation/read', token, { latest_staff_id }),
  recall: (token: string, id: number) => publicRequest<{ recalled: true }>(`/conversation/messages/${id}/recall`, token, {}),
  send: (token: string, body: string, allow_ai: boolean, signal?: AbortSignal) => publicRequest<SupportDetail>('/conversation/messages', token, { body, allow_ai }, false, signal),
  sendImage: async (token: string, images: File[], body: string) => publicRequest<SupportDetail>('/conversation/images', token, await imageForm(images, body)),
  image: (token: string, id: number, index = 0) => publicRequest<Blob>(`/conversation/images/${id}?index=${index}`, token, undefined, true),
  handoff: (token: string, kind: SupportConversation['kind'], contact = '') =>
    publicRequest<SupportDetail>('/conversation/handoff', token, { kind, contact }),
}

const adminPath = '/admin/support/conversations'
const aiConfigPath = '/admin/support/ai-config'
const quickRepliesPath = '/admin/support/quick-replies'
export interface SupportQuickReply { label: string; body: string }
async function imageForm(images: File[], body: string, cursor?: number) {
  const form = new FormData()
  for (const image of images) form.append(images.length === 1 ? 'image' : 'images', await compactSupportImage(image), 'support-image')
  form.append('body', body)
  if (cursor != null) form.append('latest_visitor_id', String(cursor))
  return form
}

// 大截图先在浏览器压小，减少上传；服务端仍会独立校验、清理图片。
async function compactSupportImage(image: File): Promise<Blob> {
  if (image.size <= 512 * 1024 || typeof createImageBitmap !== 'function') return image
  try {
    const bitmap = await createImageBitmap(image)
    try {
      const scale = Math.min(1, 2048 / Math.max(bitmap.width, bitmap.height))
      const canvas = document.createElement('canvas')
      canvas.width = Math.max(1, Math.round(bitmap.width * scale))
      canvas.height = Math.max(1, Math.round(bitmap.height * scale))
      const context = canvas.getContext('2d', { alpha: false })
      if (!context) return image
      context.fillStyle = '#fff'
      context.fillRect(0, 0, canvas.width, canvas.height)
      context.drawImage(bitmap, 0, 0, canvas.width, canvas.height)
      const compact = await new Promise<Blob | null>(resolve => canvas.toBlob(resolve, 'image/jpeg', 0.88))
      return compact && compact.size < image.size ? compact : image
    } finally { bitmap.close() }
  } catch { return image }
}
export type SupportReasoningEffort = '' | 'none' | 'low' | 'medium' | 'high' | 'xhigh' | 'max'
export interface SupportAIConfig {
  base_url: string
  model: string
  reasoning_effort: SupportReasoningEffort
  api_key_configured: boolean
}
type SupportAIConfigUpdate = Omit<SupportAIConfig, 'api_key_configured'> & { api_key?: string; clear_api_key?: boolean }
export const adminSupport = {
  quickReplies: async () => (await apiClient.get<{ items: SupportQuickReply[] | null }>(quickRepliesPath)).data.items,
  saveQuickReplies: async (items: SupportQuickReply[]) => (await apiClient.put<{ items: SupportQuickReply[] }>(quickRepliesPath, { items })).data.items,
  sendImage: async (id: number, images: File[], body: string, cursor: number) =>
    (await apiClient.post<SupportDetail>(`${adminPath}/${id}/images`, await imageForm(images, body, cursor), { headers: { 'Content-Type': undefined } })).data,
  image: async (id: number, message: number, index = 0) => {
    const res = await apiClient.get(`${adminPath}/${id}/images/${message}?index=${index}`, { responseType: 'blob' })
    return res.data as Blob
  },
  aiConfig: async () => (await apiClient.get<SupportAIConfig>(aiConfigPath)).data,
  saveAIConfig: async (config: SupportAIConfigUpdate) => (await apiClient.put<SupportAIConfig>(aiConfigPath, config)).data,
  inbox: async (offset = 0) => (await apiClient.get<{ items: SupportConversation[]; has_more: boolean }>(adminPath, { params: { offset } })).data,
  detail: async (id: number) => (await apiClient.get<SupportDetail>(`${adminPath}/${id}`)).data,
  unread: async () => (await apiClient.get<{ items: SupportConversation[] }>(`${adminPath}/unread`)).data,
  markRead: async (id: number, latest_visitor_id: number) => {
    await apiClient.post(`${adminPath}/${id}/read`, { latest_visitor_id })
  },
  recall: async (id: number, message: number) => {
    await apiClient.post(`${adminPath}/${id}/messages/${message}/recall`)
  },
  reply: async (id: number, body: string, latest_visitor_id: number) =>
    (await apiClient.post<SupportDetail>(`${adminPath}/${id}/reply`, { body, latest_visitor_id })).data,
}
